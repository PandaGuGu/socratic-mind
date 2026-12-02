package com.socraticmind.app.alert;

import com.socraticmind.common.alert.AlertDelivery;
import com.socraticmind.common.alert.AlertNotice;
import com.socraticmind.common.alert.AlertNotifier;
import com.socraticmind.common.alert.AlertSendResult;
import com.socraticmind.common.alert.CrisisAlert;
import com.socraticmind.common.alert.CrisisAlertStore;
import com.socraticmind.common.support.Ids;
import com.socraticmind.session.CbtSession;
import com.socraticmind.session.CbtSessionStore;
import com.socraticmind.session.CbtTurnEvent;
import com.socraticmind.session.CrisisCard;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Service;

import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.time.Instant;
import java.util.HexFormat;
import java.util.List;
import java.util.Optional;

/**
 * 危机告警的编排：什么时候告警、告警发给谁、发过没有、失败了怎么办。
 *
 * 三条边界，写在类上免得后面被"顺手"改掉：
 * 1. **告警只发指针**。值班的人收到的是"哪一段会话、哪条规则、什么时候"，
 *    不是聊天原文——原文只有后台有权限的人能看（见 InternalController.canReadContent）。
 * 2. **通知联系人必须用户先授权**。授权记录在会话上（contact_consent_at）：
 *    账号页的预授权只在开新会话时复制一次，卡片上取消即撤回；改号码也会撤回。
 *    没有授权时系统只回显、不发送。这是"触发"与"替用户决定"的分界线。
 * 3. **失败要留痕，不能静默**。通道没配 = SKIPPED，HTTP 失败 = FAILED + 原因，
 *    后台能看到每一次尝试；重试有上限，避免死通道拖住每一轮对话。
 */
@Service
public class CrisisAlertService {

    private static final Logger log = LoggerFactory.getLogger(CrisisAlertService.class);

    /** 同一条告警、同一个收件人，最多试三次。之后交给值班的人处理，不再自动重试。 */
    private static final int MAX_ATTEMPTS = 3;

    private final CbtSessionStore sessions;
    private final CrisisAlertStore alerts;
    private final AlertNotifier notifier;
    private final boolean contactEnabled;

    public CrisisAlertService(CbtSessionStore sessions, CrisisAlertStore alerts, AlertNotifier notifier,
                              @Value("${psych.alert.contact-enabled:true}") boolean contactEnabled) {
        this.sessions = sessions;
        this.alerts = alerts;
        this.notifier = notifier;
        this.contactEnabled = contactEnabled;
    }

    /**
     * 每轮之后看一眼会话状态：命中 hold 就告警，命中 review 就进人工复核。
     *
     * 放在控制器调用流程之后，而不是塞进 CbtFlow：流程只负责"停不停"，
     * "通知谁"是应用层的事。屋里流程与门外对话共用这一套，不会出现"房间里会通知、门外不会"。
     * 量表里的第 9 题走的是另一条通道（AssessmentRun 的安全状态 + 后台量表页），
     * 那张表没有会话 id，硬并进来会让告警的归属说不清。
     */
    public void observe(String sessionId) {
        sessions.find(sessionId).ifPresent(this::observe);
    }

    public void observe(CbtSession session) {
        if ("hold".equals(session.safetyStatus())) {
            raiseHold(session);
        } else if ("review".equals(session.safetyStatus())) {
            raiseReview(session);
        }
    }

    public CrisisAlert raiseHold(CbtSession session) {
        return raise(session, CrisisAlert.HOLD, true);
    }

    public CrisisAlert raiseReview(CbtSession session) {
        return raise(session, CrisisAlert.REVIEW, false);
    }

    private CrisisAlert raise(CbtSession session, String kind, boolean autoNotifyContact) {
        String rule = lastRule(session);
        CrisisAlert alert = alerts.saveIfAbsent(CrisisAlert.open(
                Ids.of("al"), session.id(), session.userId(), session.accountId(),
                kind, rule, session.safetyReason(), Instant.now()));

        // 给值班的人：一条指针，不含原文。没配通道也留一行 SKIPPED，后台看得到。
        dispatch(alert, new AlertNotice(AlertNotice.CRISIS_ALERT, alert.id(), alert.sessionId(),
                        alert.kind(), alert.rule(), alert.createdAt(), null, null, null, null),
                AlertDelivery.AUTO, notifier.targetKey(), notifier.targetMasked());

        if (CrisisAlert.HOLD.equals(kind) && autoNotifyContact && contactEnabled && session.contactNotifiable()) {
            notifyContact(session, alert, AlertDelivery.AUTO);
        }
        return alert;
    }

    /**
     * 通知用户自己留的联系人。
     *
     * AUTO 由"用户此前勾过授权"触发，USER 由卡片上的按钮触发；
     * 两者共用幂等键，但审计上分开记——前者是系统执行用户的预先授权，
     * 后者是当事人当场按下，含义不同。
     */
    public Notified notifyContact(CbtSession session, String trigger) {
        // 旧会话（告警表还没有这一条）不能在这里顺手补一条带自动通知的：
        // 用户刚按下按钮时 consent 已被写入，再走 AUTO 会让对方收到两条。
        CrisisAlert alert = alerts.findBySessionAndKind(session.id(), CrisisAlert.HOLD)
                .orElseGet(() -> raise(session, CrisisAlert.HOLD, false));
        return notifyContact(session, alert, trigger);
    }

    private Notified notifyContact(CbtSession session, CrisisAlert alert, String trigger) {
        String phone = session.contactPhone();
        if (phone == null || phone.isBlank()) {
            return new Notified(alert.id(), AlertDelivery.SKIPPED, notifier.channel(), null,
                    0, "还没有可以通知的联系人", Instant.now());
        }
        String message = CrisisCard.of(session, session.safetyReason(), List.of()).notice();
        AlertNotice notice = new AlertNotice(AlertNotice.CONTACT_NOTIFY, alert.id(), alert.sessionId(),
                alert.kind(), alert.rule(), Instant.now(),
                session.contactName(), session.contactRelation(), phone, message);
        AlertDelivery delivery = dispatch(alert, notice, trigger,
                contactTarget(phone), mask(phone));
        return new Notified(alert.id(), delivery.status(), delivery.channel(), delivery.targetMasked(),
                delivery.attempts(), delivery.lastError(), delivery.updatedAt());
    }

    /**
     * 落一行投递再发。顺序不能反：先发后记，进程在发送途中挂掉就查无此事；
     * 先记后发，最坏情况是留下一条 PENDING，后台一眼看得出"这次没走完"。
     */
    private AlertDelivery dispatch(CrisisAlert alert, AlertNotice notice, String trigger,
                                   String targetKey, String targetMasked) {
        Optional<AlertDelivery> existing = alerts.findDelivery(alert.id(), notifier.channel(),
                targetKey, trigger);
        if (existing.isPresent()) {
            AlertDelivery d = existing.get();
            if (d.sent() || d.attempts() >= MAX_ATTEMPTS) return d;
            // 通道仍然没配：上一轮的 SKIPPED 已经说明问题，不必每轮再记一次尝试。
            if (AlertDelivery.SKIPPED.equals(d.status()) && !notifier.available()) return d;
        }

        AlertDelivery delivery = existing.orElseGet(() -> AlertDelivery.pending(
                Ids.of("dl"), alert.id(), notifier.channel(), targetKey, targetMasked, trigger, Instant.now()));
        if (existing.isEmpty() && !alerts.saveDelivery(delivery)) {
            // 另一个并发请求先落了同一行：读回它的状态，不再发第二次。
            return alerts.findDelivery(alert.id(), notifier.channel(), targetKey, trigger).orElse(delivery);
        }

        if (!notifier.available()) {
            AlertDelivery skipped = delivery.attempted(AlertDelivery.SKIPPED,
                    "未配置告警通道（psych.alert.webhook-url）", Instant.now());
            alerts.updateDelivery(skipped);
            return skipped;
        }

        AlertSendResult result;
        try {
            result = notifier.send(notice);
        } catch (RuntimeException e) {
            result = AlertSendResult.failed(e.getClass().getSimpleName());
        }
        AlertDelivery done = delivery.attempted(result.status(), result.error(), Instant.now());
        alerts.updateDelivery(done);
        if (done.sent()) {
            log.info("告警已投递 alert={} trigger={} target={}", alert.id(), trigger, targetMasked);
        } else {
            log.warn("告警投递未成功 alert={} trigger={} status={} error={}",
                    alert.id(), trigger, done.status(), done.lastError());
        }
        return done;
    }

    public void ack(String sessionId, String by) {
        alerts.findBySessionAndKind(sessionId, CrisisAlert.HOLD)
                .filter(CrisisAlert::open)
                .ifPresent(a -> alerts.ack(a.id(), by, Instant.now()));
        alerts.findBySessionAndKind(sessionId, CrisisAlert.REVIEW)
                .filter(CrisisAlert::open)
                .ifPresent(a -> alerts.ack(a.id(), by, Instant.now()));
    }

    public List<AlertView> recent(int limit) {
        return alerts.findRecent(limit).stream()
                .map(a -> new AlertView(a, alerts.findDeliveries(a.id())))
                .toList();
    }

    private static String lastRule(CbtSession session) {
        List<CbtTurnEvent> trace = session.trace();
        for (int i = trace.size() - 1; i >= 0; i--) {
            if (trace.get(i).safetyRule() != null) return trace.get(i).safetyRule();
        }
        return null;
    }

    /** 收件人是联系人时，目标摘要按号码算：同一条告警发给不同的人，是两条投递。 */
    private static String contactTarget(String phone) {
        try {
            MessageDigest md = MessageDigest.getInstance("SHA-256");
            return HexFormat.of().formatHex(md.digest(("contact:" + phone).getBytes(StandardCharsets.UTF_8)));
        } catch (Exception e) {
            throw new IllegalStateException("SHA-256 不可用", e);
        }
    }

    private static String mask(String phone) {
        return phone.length() >= 7
                ? phone.substring(0, 3) + "****" + phone.substring(phone.length() - 2)
                : phone;
    }

    public record Notified(String alertId, String status, String channel, String target,
                           int attempts, String error, Instant at) {
        public boolean sent() {
            return AlertDelivery.SENT.equals(status);
        }
    }

    public record AlertView(CrisisAlert alert, List<AlertDelivery> deliveries) {
    }
}
