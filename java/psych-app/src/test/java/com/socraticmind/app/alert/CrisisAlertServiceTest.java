package com.socraticmind.app.alert;

import com.socraticmind.common.alert.AlertDelivery;
import com.socraticmind.common.alert.AlertNotice;
import com.socraticmind.common.alert.AlertNotifier;
import com.socraticmind.common.alert.AlertSendResult;
import com.socraticmind.common.alert.CrisisAlert;
import com.socraticmind.infrastructure.store.InMemoryCbtSessionStore;
import com.socraticmind.infrastructure.store.InMemoryCrisisAlertStore;
import com.socraticmind.session.CbtSession;
import com.socraticmind.session.CbtStage;
import org.junit.jupiter.api.Test;

import java.time.Instant;
import java.util.ArrayList;
import java.util.List;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * 告警编排的验收：什么时候发、发给谁、发几次、失败怎么留痕。
 *
 * 这里用假通道而不是 HTTP 桩：要验证的是"决定"，不是网络。
 * 真实 webhook 的签名与超时由 WebhookAlertNotifier 自己的测试覆盖。
 */
class CrisisAlertServiceTest {

    private final InMemoryCbtSessionStore sessions = new InMemoryCbtSessionStore();
    private final InMemoryCrisisAlertStore alerts = new InMemoryCrisisAlertStore();
    private final FakeNotifier notifier = new FakeNotifier();
    private final CrisisAlertService service =
            new CrisisAlertService(sessions, alerts, notifier, true);

    private CbtSession held() {
        CbtSession s = new CbtSession("cbt_hold", "t", "u-1");
        s.setStage(CbtStage.COGNITIVE_EXTRACTION);
        s.setSafetyStatus("hold");
        s.setSafetyReason("命中安全规则：self_harm，已暂停并给出求助渠道");
        s.setAutomaticThought("我明天就不想活了");
        sessions.save(s);
        return s;
    }

    @Test
    void holdRaisesExactlyOneAlertAndOneStaffDelivery() {
        CbtSession s = held();

        service.observe(s);
        service.observe(s);

        assertEquals(1, alerts.findRecent(10).size(), "同一段会话的同一等级只告警一次");
        List<AlertDelivery> deliveries = alerts.findDeliveries(
                alerts.findBySessionAndKind(s.id(), CrisisAlert.HOLD).orElseThrow().id());
        assertEquals(1, deliveries.size());
        assertTrue(deliveries.get(0).sent());
        assertEquals(1, notifier.sent.size(), "重复轮次不重复打扰值班的人");
    }

    @Test
    void staffNoticeContainsPointerNotTranscript() {
        CbtSession s = held();
        service.observe(s);

        AlertNotice notice = notifier.sent.get(0);
        assertEquals(AlertNotice.CRISIS_ALERT, notice.event());
        assertEquals(s.id(), notice.sessionId());
        assertFalse(notice.message() != null && notice.message().contains("我明天就不想活了"),
                "给值班系统的通知不能带上用户原话");
    }

    @Test
    void contactIsNotNotifiedWithoutConsent() {
        CbtSession s = held();
        s.setContact("小周", "13800001111", "室友");
        // 没勾授权
        service.observe(s);

        assertEquals(1, notifier.sent.size(), "只发值班告警，不给联系人发");
        assertTrue(alerts.findDeliveries(
                alerts.findBySessionAndKind(s.id(), CrisisAlert.HOLD).orElseThrow().id())
                .stream().noneMatch(d -> AlertDelivery.AUTO.equals(d.trigger())
                        && d.targetMasked() != null && d.targetMasked().contains("****")));
    }

    @Test
    void consentTurnsAutoNotificationOn() {
        CbtSession s = held();
        s.setContact("小周", "13800001111", "室友");
        s.setContactConsent(Instant.now());
        service.observe(s);

        assertEquals(2, notifier.sent.size(), "值班 + 联系人各一条");
        AlertNotice contact = notifier.sent.stream()
                .filter(n -> n.toContact()).findFirst().orElseThrow();
        assertEquals("小周", contact.contactName());
        assertFalse(contact.message().contains("我明天就不想活了"),
                "发给联系人的通知不能泄露会话原文");
        assertTrue(contact.message().contains("心理自助练习"), "只说自己是谁、为什么来");
    }

    @Test
    void userPressingNotifyIsIdempotent() {
        CbtSession s = held();
        s.setContact("小周", "13800001111", "室友");
        service.observe(s);
        int before = notifier.sent.size();

        CrisisAlertService.Notified first = service.notifyContact(s, AlertDelivery.USER);
        CrisisAlertService.Notified second = service.notifyContact(s, AlertDelivery.USER);

        assertEquals(AlertDelivery.SENT, first.status());
        assertEquals(AlertDelivery.SENT, second.status());
        assertEquals(before + 1, notifier.sent.size(), "重复按下不会让对方收到第二条");
    }

    @Test
    void withoutPhoneTheOutcomeIsSkippedNotFakeSuccess() {
        CbtSession s = held();
        service.observe(s);

        CrisisAlertService.Notified n = service.notifyContact(s, AlertDelivery.USER);
        assertEquals(AlertDelivery.SKIPPED, n.status());
        assertEquals("还没有可以通知的联系人", n.error());
    }

    /**
     * 升级前就停在 hold 的会话没有告警行：用户按下按钮时要补一条告警，
     * 但不能顺手再走一次 AUTO——那一刻 consent 刚写入，会让联系人收到两条。
     */
    @Test
    void notifyingOnAnOldSessionDoesNotDoubleSend() {
        CbtSession s = held();
        s.setContact("小周", "13800001111", "室友");
        s.setContactConsent(Instant.now());

        service.notifyContact(s, AlertDelivery.USER);

        long toContact = notifier.sent.stream().filter(AlertNotice::toContact).count();
        assertEquals(1, toContact, "补告警不能变成第二次通知");
        assertEquals(AlertDelivery.SENT, service.notifyContact(s, AlertDelivery.USER).status());
        assertEquals(1, notifier.sent.stream().filter(AlertNotice::toContact).count());
    }

    @Test
    void channelFailureIsRecordedAndBounded() {
        notifier.fail = true;
        CbtSession s = held();
        service.observe(s);
        service.observe(s);
        service.observe(s);
        service.observe(s);

        AlertDelivery d = alerts.findDeliveries(
                        alerts.findBySessionAndKind(s.id(), CrisisAlert.HOLD).orElseThrow().id())
                .stream().filter(x -> AlertDelivery.AUTO.equals(x.trigger())).findFirst().orElseThrow();
        assertEquals(AlertDelivery.FAILED, d.status());
        assertEquals(3, d.attempts(), "失败最多重试三次，之后交给值班的人");
        assertEquals(3, notifier.sent.size());
    }

    @Test
    void unconfiguredChannelLeavesASkippedRow() {
        notifier.available = false;
        CbtSession s = held();
        service.observe(s);

        AlertDelivery d = alerts.findDeliveries(
                        alerts.findBySessionAndKind(s.id(), CrisisAlert.HOLD).orElseThrow().id())
                .stream().findFirst().orElseThrow();
        assertEquals(AlertDelivery.SKIPPED, d.status());
        assertTrue(d.lastError().contains("webhook-url"));
    }

    @Test
    void ackClosesTheAlertButKeepsTheRecord() {
        CbtSession s = held();
        service.observe(s);

        service.ack(s.id(), "值班小周");

        CrisisAlert a = alerts.findBySessionAndKind(s.id(), CrisisAlert.HOLD).orElseThrow();
        assertEquals(CrisisAlert.ACKED, a.status());
        assertEquals("值班小周", a.ackedBy());
        assertEquals(1, alerts.findRecent(10).size(), "处理过不等于消失");
    }

    @Test
    void normalTurnRaisesNothing() {
        CbtSession s = new CbtSession("cbt_ok", "t", "u-2");
        s.setStage(CbtStage.COGNITIVE_REVIEW);
        service.observe(s);
        assertTrue(alerts.findRecent(10).isEmpty());
        assertTrue(notifier.sent.isEmpty());
    }

    /** 假通道：记录收到的通知，可切换"成功 / 失败 / 未配置"。 */
    private static final class FakeNotifier implements AlertNotifier {
        final List<AlertNotice> sent = new ArrayList<>();
        boolean available = true;
        boolean fail;

        @Override
        public String channel() {
            return "webhook";
        }

        @Override
        public boolean available() {
            return available;
        }

        @Override
        public String targetKey() {
            return "endpoint-hash";
        }

        @Override
        public String targetMasked() {
            return "hooks.example.com";
        }

        @Override
        public AlertSendResult send(AlertNotice notice) {
            sent.add(notice);
            return fail ? AlertSendResult.failed("HTTP 500") : AlertSendResult.sent();
        }
    }
}
