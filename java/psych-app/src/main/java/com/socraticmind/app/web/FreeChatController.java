package com.socraticmind.app.web;

import com.socraticmind.agent.config.RuntimeLimitsStore;
import com.socraticmind.agent.free.FreeChatFlow;
import com.socraticmind.app.alert.CrisisAlertService;
import com.socraticmind.app.security.UserTokenService;
import com.socraticmind.app.web.support.ConflictException;
import com.socraticmind.app.web.support.NotFoundException;
import com.socraticmind.app.web.support.RateLimitPort;
import com.socraticmind.app.web.support.TooManyRequestsException;
import com.socraticmind.app.web.support.UnauthorizedException;
import com.socraticmind.common.port.AccountStore;
import com.socraticmind.session.CbtMessage;
import com.socraticmind.session.CbtSession;
import com.socraticmind.session.CbtSessionStore;
import com.socraticmind.session.CbtStage;
import com.socraticmind.session.CrisisCard;
import jakarta.validation.Valid;
import jakarta.validation.constraints.NotBlank;
import jakarta.validation.constraints.Size;
import org.springframework.http.ResponseEntity;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PathVariable;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestBody;
import org.springframework.web.bind.annotation.RequestHeader;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RequestParam;
import org.springframework.web.bind.annotation.RestController;

import java.time.Duration;
import java.util.List;

/**
 * 门外：没有步骤的直接对聊。
 *
 * 和 {@code /api/cbt/sessions} 是两条并行的入口，不是它的子路径：
 * 那边每一次请求都在推动一个状态机，这边只有"我说了一句、它回了一句"。
 * 身份、限流、归属校验三件事沿用同一套做法（令牌 + 每设备每分钟上限 + 不属于你就 404）。
 */
@RestController
@RequestMapping("/api/free")
public class FreeChatController {

    public static final String USER_TOKEN_HEADER = "X-User-Token";

    private static final int ABSOLUTE_MESSAGE_CEILING = com.socraticmind.common.support.Limits.ABSOLUTE_MESSAGE_CEILING;

    private final FreeChatFlow flow;
    private final CbtSessionStore store;
    private final UserTokenService tokens;
    private final AccountStore accounts;
    private final RateLimitPort limiter;
    private final RuntimeLimitsStore limits;
    private final CrisisAlertService alerts;

    public FreeChatController(FreeChatFlow flow, CbtSessionStore store, UserTokenService tokens,
                              AccountStore accounts, RateLimitPort limiter, RuntimeLimitsStore limits,
                              CrisisAlertService alerts) {
        this.flow = flow;
        this.store = store;
        this.tokens = tokens;
        this.accounts = accounts;
        this.limiter = limiter;
        this.limits = limits;
        this.alerts = alerts;
    }

    public record SayRequest(
            @NotBlank @Size(max = ABSOLUTE_MESSAGE_CEILING, message = "超出系统允许的最大长度")
            String message,
            @Size(max = 64) String clientMessageId
    ) {
    }

    public record MessageView(String role, String content, String at) {
        static MessageView of(CbtMessage m) {
            return new MessageView(m.role(), m.content(), m.at() == null ? null : m.at().toString());
        }
    }

    public record FreeView(
            String sessionId,
            String reply,
            String status,
            String safetyStatus,
            CrisisCard crisis,
            String model,
            List<MessageView> messages
    ) {
        static FreeView of(FreeChatFlow.FreeTurn t) {
            return of(t, 0);
        }

        /**
         * lastN > 0 时只带最近几条。
         *
         * 说一句就回整段历史，是 O(n²)：聊到第 200 句时，每轮的响应体都是前 199 句的复制。
         * 一次往返真正新增的只有"我说的"和"它回的"两条，其余在 GET 里取。
         */
        static FreeView of(FreeChatFlow.FreeTurn t, int lastN) {
            List<CbtMessage> all = t.messages();
            List<CbtMessage> tail = (lastN <= 0 || all.size() <= lastN)
                    ? all
                    : all.subList(all.size() - lastN, all.size());
            return new FreeView(t.sessionId(), t.reply(), t.status(), t.safetyStatus(),
                    t.crisis(), t.model(), tail.stream().map(MessageView::of).toList());
        }
    }

    /**
     * 走到门外。带令牌时按令牌认人；第一次来的设备在这里领一枚。
     * 已经在门外的人再点一次门，回到上一段对话，而不是又开一段。
     */
    @PostMapping("/start")
    public ResponseEntity<FreeView> start(
            @RequestHeader(value = USER_TOKEN_HEADER, required = false) String token) {
        UserTokenService.Identity identity = tokens.verifyIdentity(token).orElse(null);
        boolean fresh = identity == null;
        if (fresh) identity = UserTokenService.Identity.device(tokens.newUserId());
        else checkAccount(identity);

        var existing = flow.resume(identity.userId(), identity.accountId());
        if (existing.isEmpty()) {
            FreeView created = FreeView.of(flow.start(identity.userId(), identity.accountId()));
            return ResponseEntity.ok()
                    .header(USER_TOKEN_HEADER, fresh ? tokens.issue(identity.userId()) : token)
                    .body(created);
        }
        return ResponseEntity.ok()
                .header(USER_TOKEN_HEADER, fresh ? tokens.issue(identity.userId()) : token)
                .body(FreeView.of(existing.get()));
    }

    @PostMapping("/{id}/messages")
    public FreeView say(@PathVariable String id,
                        @RequestHeader(value = USER_TOKEN_HEADER, required = false) String token,
                        @Valid @RequestBody SayRequest request) {
        UserTokenService.Identity who = identity(token);
        CbtSession session = owned(id, who);
        // 暂停之后不再接话。以前这里会收下这句话、什么也不回（历史里也查不到），
        // 等于把用户刚打出的一段吞掉。明确 409，前端据此提示"重新开一段"。
        if ("hold".equals(session.safetyStatus())) {
            throw new ConflictException("这一段已经停了。需要重新走到门外，才能再说下一句");
        }
        if (!limiter.allow("free:" + who.userId(), limits.get().freePerMinute(), Duration.ofMinutes(1))) {
            throw new TooManyRequestsException("说得有点快，缓一下再继续");
        }
        FreeChatFlow.FreeTurn turn = flow.say(id, request.message());
        // 门外与屋里共用同一套告警：不能因为"没有步骤"就少一条通知。
        if ("hold".equals(turn.safetyStatus()) || "review".equals(turn.safetyStatus())) {
            alerts.observe(id);
        }
        return FreeView.of(turn, 2);
    }

    /**
     * 明确"开一段新的"。
     *
     * <p>与 {@link #start} 的区别只在语义：start 会接着上一段（点门回来接着聊），
     * new 一定新开。以前没有这个区分，于是"想换个话题"只能把旧的那段聊到停——
     * 而停下来要靠触发安全规则，这显然不对。
     */
    @PostMapping("/new")
    public ResponseEntity<FreeView> create(
            @RequestHeader(value = USER_TOKEN_HEADER, required = false) String token) {
        UserTokenService.Identity identity = tokens.verifyIdentity(token).orElse(null);
        boolean fresh = identity == null;
        if (fresh) identity = UserTokenService.Identity.device(tokens.newUserId());
        else checkAccount(identity);

        FreeView created = FreeView.of(flow.start(identity.userId(), identity.accountId()));
        return ResponseEntity.ok()
                .header(USER_TOKEN_HEADER, fresh ? tokens.issue(identity.userId()) : token)
                .body(created);
    }

    /** 刷新页面后接着上一段：没有就返回 404，前端照常从"走到门外"开始。 */
    @GetMapping("/current")
    public ResponseEntity<FreeView> current(
            @RequestHeader(value = USER_TOKEN_HEADER, required = false) String token) {
        UserTokenService.Identity who = identity(token);
        return flow.resume(who.userId(), who.accountId())
                .map(t -> ResponseEntity.ok(FreeView.of(t)))
                .orElseGet(() -> ResponseEntity.notFound().build());
    }

    @GetMapping("/{id}")
    public FreeView get(@PathVariable String id,
                        @RequestHeader(value = USER_TOKEN_HEADER, required = false) String token) {
        UserTokenService.Identity who = identity(token);
        owned(id, who);
        CbtSession session = store.find(id).orElseThrow(() -> new NotFoundException("这段对话不存在"));
        return new FreeView(session.id(), null, FreeChatFlow.STATUS_OPEN, session.safetyStatus(),
                null, null, session.messages().stream().map(MessageView::of).toList());
    }

    /** 门外的一段对话在列表里长什么样。 */
    public record ThreadView(String id, String title, String preview, int turns,
                             String status, String updatedAt) {
    }

    /**
     * 门外记录：这一段说过的话。
     *
     * <p>标题取**第一句我说的话**，不是模型总结的——总结会随模型版本漂移，
     * 而"我当时是怎么开口的"是这段对话最可辨认的东西。
     *
     * <p>只列 {@code stage = FREE} 的会话：屋里那五步不是"门外记录"，
     * 混进来会让人以为门外也能接着走流程。
     */
    @GetMapping("/sessions")
    public List<ThreadView> sessions(
            @RequestHeader(value = USER_TOKEN_HEADER, required = false) String token,
            @RequestParam(defaultValue = "30") int limit) {
        UserTokenService.Identity who = identity(token);
        int capped = Math.min(Math.max(limit, 1), 100);

        return store.findVisible(who.userId(), who.accountId()).stream()
                .filter(s -> s.stage() == CbtStage.FREE)
                .sorted((a, b) -> {
                    var left = a.updatedAt() == null ? a.createdAt() : a.updatedAt();
                    var right = b.updatedAt() == null ? b.createdAt() : b.updatedAt();
                    return right == null ? -1 : (left == null ? 1 : right.compareTo(left));
                })
                .limit(capped)
                .map(s -> {
                    List<CbtMessage> messages = s.messages();
                    String title = messages.stream()
                            .filter(m -> "user".equals(m.role()))
                            .map(CbtMessage::content)
                            .filter(c -> c != null && !c.isBlank())
                            .findFirst()
                            .map(c -> c.length() > 28 ? c.substring(0, 28) + "…" : c)
                            .orElse("（还没说话）");
                    String last = messages.isEmpty() ? "" : messages.get(messages.size() - 1).content();
                    String preview = last == null ? "" : (last.length() > 42 ? last.substring(0, 42) + "…" : last);
                    var at = s.updatedAt() == null ? s.createdAt() : s.updatedAt();
                    return new ThreadView(s.id(), title, preview, messages.size() / 2,
                            "hold".equals(s.safetyStatus()) ? "hold" : "open",
                            at == null ? null : at.toString());
                })
                .toList();
    }

    private UserTokenService.Identity identity(String token) {
        UserTokenService.Identity who = tokens.verifyIdentity(token)
                .orElseThrow(() -> new UnauthorizedException("缺少或无效的身份令牌"));
        checkAccount(who);
        return who;
    }

    private void checkAccount(UserTokenService.Identity who) {
        if (!who.hasAccount()) return;
        var account = accounts.findById(who.accountId());
        if (account.isEmpty()) throw new UnauthorizedException("账号已注销，令牌随之失效");
        if (account.get().tokenEpoch() != who.epoch()) {
            throw new UnauthorizedException("登录状态已失效，请重新登录");
        }
    }

    /** 不是你的，一律当作不存在：404 不会泄露"这个 id 真的存在"。 */
    private CbtSession owned(String sessionId, UserTokenService.Identity who) {
        CbtSession session = store.find(sessionId)
                .orElseThrow(() -> new NotFoundException("这段对话不存在"));
        if (session.stage() != CbtStage.FREE) {
            throw new NotFoundException("这段对话不存在");
        }
        boolean visible = who.hasAccount()
                ? who.accountId().equals(session.accountId())
                : who.userId().equals(session.userId());
        if (!visible) throw new NotFoundException("这段对话不存在");
        return session;
    }
}
