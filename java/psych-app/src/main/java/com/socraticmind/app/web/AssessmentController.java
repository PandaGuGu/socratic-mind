package com.socraticmind.app.web;

import com.socraticmind.app.assessment.AssessmentService;
import com.socraticmind.app.assessment.InstrumentCatalog;
import com.socraticmind.app.security.UserTokenService;
import com.socraticmind.app.web.support.UnauthorizedException;
import com.socraticmind.common.assessment.AssessmentAnswer;
import com.socraticmind.common.assessment.AssessmentRun;
import com.socraticmind.common.assessment.Instrument;
import com.socraticmind.common.port.AccountStore;

import jakarta.validation.Valid;
import jakarta.validation.constraints.Max;
import jakarta.validation.constraints.Min;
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

import java.time.Instant;
import java.util.List;

/**
 * 自评量表接口：列量表、开一轮、逐题作答、提交、读回。
 *
 * <p>三处刻意的"不下发"：
 * <ul>
 *   <li>分档阈值不下发——页面只需要知道"选哪一档"，把 5/10/15/20 交给前端，
 *       等于把"多少分算中度"变成可被改写的展示逻辑；</li>
 *   <li>不返回结论句——{@code bandLabel} 是"中度"两个字，不是"你有中度抑郁"；</li>
 *   <li>第 9 题的回答不单独高亮——安全状态用 {@code safetyStatus} 表达，
 *       由前端走统一转介流程，而不是在这一页弹一个"检测到你自伤"。</li>
 * </ul>
 *
 * <p>身份与会话域共用一套令牌与归属规则（{@link UserTokenService}）：
 * 不属于你的施测一律 404，不用 403，避免把"这个 id 存在"变成可探测信息。
 */
@RestController
@RequestMapping("/api/assessments")
public class AssessmentController {

    public static final String USER_TOKEN_HEADER = "X-User-Token";

    private static final int MAX_PAGE = 50;

    private final AssessmentService assessments;
    private final InstrumentCatalog catalog;
    private final UserTokenService tokens;
    private final AccountStore accounts;
    private final com.socraticmind.app.assessment.AssessmentShareService shares;
    private final com.socraticmind.app.assessment.AssessmentReportService reports;

    public AssessmentController(AssessmentService assessments, InstrumentCatalog catalog,
                                UserTokenService tokens, AccountStore accounts,
                                com.socraticmind.app.assessment.AssessmentShareService shares,
                                com.socraticmind.app.assessment.AssessmentReportService reports) {
        this.assessments = assessments;
        this.catalog = catalog;
        this.tokens = tokens;
        this.accounts = accounts;
        this.shares = shares;
        this.reports = reports;
    }

    /** 用途只影响"前后测怎么配对"，不影响计分。 */
    public record OpenRequest(@Size(max = 48) String instrument, @Size(max = 16) String purpose) {
    }

    public record AnswerRequest(
            @NotBlank @Size(max = 32) String linkId,
            @Min(0) int ordinal,
            @Size(max = 2000) String rawAnswer,
            @Size(max = 500) String evidenceSpan,
            @Size(max = 16) String source
    ) {
    }

    public record OptionView(int ordinal, String label) {
    }

    public record ItemView(String linkId, String text, boolean required, List<OptionView> options) {
    }

    public record InstrumentView(String code, String version, String title, String source,
                                 int itemCount, int maxTotal, List<ItemView> items) {
    }

    public record AnswerView(String linkId, int ordinal, String label, String source, String answeredAt) {
    }

    public record RunView(String runId, String instrument, String instrumentTitle, String instrumentVersion,
                          String purpose, String status, boolean editable, Integer total, Integer maxTotal,
                          String bandCode, String bandLabel, String bandRange, String bandEvidence,
                          String safetyStatus,
                          String startedAt, String submittedAt, String expiresAt,
                          List<AnswerView> answers) {
    }

    @GetMapping("/instruments")
    public List<InstrumentView> instruments() {
        return catalog.list().stream().map(AssessmentController::toView).toList();
    }

    @PostMapping("/runs")
    public ResponseEntity<RunView> open(
            @RequestHeader(value = USER_TOKEN_HEADER, required = false) String token,
            @Valid @RequestBody(required = false) OpenRequest request) {
        Who who = who(token, true);
        OpenRequest body = request == null ? new OpenRequest(null, null) : request;
        AssessmentService.RunView view = assessments.open(who.identity().userId(),
                who.identity().accountId(), body.instrument(), body.purpose());
        ResponseEntity.BodyBuilder builder = ResponseEntity.ok();
        // 没有令牌的第一次调用：服务端签发一枚设备令牌，随响应头返回，之后所有请求都带它。
        if (who.fresh()) builder.header(USER_TOKEN_HEADER, who.token());
        return builder.body(toView(view));
    }

    @PostMapping("/runs/{id}/answers")
    public RunView answer(@RequestHeader(value = USER_TOKEN_HEADER, required = false) String token,
                          @PathVariable String id,
                          @Valid @RequestBody AnswerRequest request) {
        Who who = who(token, false);
        return toView(assessments.answer(id, who.identity().userId(), who.identity().accountId(),
                request.linkId(), request.ordinal(), request.rawAnswer(), request.evidenceSpan(),
                request.source()));
    }

    @PostMapping("/runs/{id}/submit")
    public RunView submit(@RequestHeader(value = USER_TOKEN_HEADER, required = false) String token,
                          @PathVariable String id) {
        Who who = who(token, false);
        return toView(assessments.submit(id, who.identity().userId(), who.identity().accountId()));
    }

    @GetMapping("/runs/{id}")
    public RunView get(@RequestHeader(value = USER_TOKEN_HEADER, required = false) String token,
                       @PathVariable String id) {
        Who who = who(token, false);
        return toView(assessments.get(id, who.identity().userId(), who.identity().accountId()));
    }

    @GetMapping("/runs")
    public List<RunView> runs(@RequestHeader(value = USER_TOKEN_HEADER, required = false) String token,
                              @RequestParam(defaultValue = "20") int limit) {
        Who who = who(token, false);
        int capped = Math.min(Math.max(limit, 1), MAX_PAGE);
        return assessments.list(who.identity().userId(), capped).stream()
                .map(run -> assessments.get(run.id(), who.identity().userId(), who.identity().accountId()))
                .map(AssessmentController::toView)
                .toList();
    }

    public record ShareRequest(Integer ttlHours) {
    }

    /** 自由描述：只返回"听起来像哪一档"，不落库、不替代用户确认。 */
    public record InterpretRequest(@NotBlank @Size(max = 32) String linkId,
                                   @NotBlank @Size(max = 200) String text) {
    }

    public record TrendPoint(String date, int total, int max) {
    }

    public record Trend(String from, String to, List<TrendPoint> points,
                        List<com.socraticmind.app.assessment.AssessmentReportService.MoodDay> mood) {
    }

    /** 独立的情绪自评：不依附任何一次会话。 */
    public record MoodRequest(@Min(0) @Max(10) int score) {
    }

    /**
     * 记一次"此刻的状态"。
     *
     * <p>从房间搬过来的动作：之前在对话里顺手点，现在集中在量表模块点。
     * 与量表分开存（{@code mood_check}），因为它是单条目、无分档、不进报告结论。
     */
    @PostMapping("/mood")
    public java.util.Map<String, Object> mood(
            @RequestHeader(value = USER_TOKEN_HEADER, required = false) String token,
            @Valid @RequestBody MoodRequest request) {
        Who who = who(token, false);
        assessments.recordMood(who.identity().userId(), who.identity().accountId(), request.score());
        return java.util.Map.of("score", request.score());
    }

    /**
     * 量表总分的跨会话轨迹，给房间的"窗外"叠在情绪曲线上用。
     *
     * <p>只返回**已提交**的施测：没提交的是半成品，画到图上等于把"答到一半"当成一次测量。
     * 每条带上自己那一版量表的满分，因为不同版本的满分可能不同，前端要各自归一化。
     */
    @GetMapping("/trend")
    public Trend trend(@RequestHeader(value = USER_TOKEN_HEADER, required = false) String token,
                       @RequestParam(defaultValue = "30") int days) {
        Who who = who(token, false);
        int span = Math.min(Math.max(days, 1), 180);
        java.time.ZoneId zone = java.time.ZoneId.systemDefault();
        java.time.LocalDate today = java.time.LocalDate.now(zone);
        java.time.LocalDate start = today.minusDays(span - 1L);

        List<TrendPoint> points = new java.util.ArrayList<>();
        for (AssessmentRun run : assessments.list(who.identity().userId(), 60)) {
            if (!run.submitted() || run.totalScore() == null || run.submittedAt() == null) continue;
            java.time.LocalDate day = run.submittedAt().atZone(zone).toLocalDate();
            if (day.isBefore(start) || day.isAfter(today)) continue;
            int max = catalog.find(run.instrumentCode(), run.instrumentVersion())
                    .map(Instrument::maxTotal).orElse(0);
            if (max <= 0) continue;
            points.add(new TrendPoint(day.toString(), run.totalScore(), max));
        }
        points.sort(java.util.Comparator.comparing(TrendPoint::date));
        return new Trend(start.toString(), today.toString(), points,
                reports.moodDaily(who.identity().userId(), who.identity().accountId(), span));
    }

    @PostMapping("/runs/{id}/interpret")
    public com.socraticmind.app.assessment.AnswerInterpreter.Interpretation interpret(
            @RequestHeader(value = USER_TOKEN_HEADER, required = false) String token,
            @PathVariable String id,
            @Valid @RequestBody InterpretRequest request) {
        Who who = who(token, false);
        return assessments.interpret(id, who.identity().userId(), who.identity().accountId(),
                request.linkId(), request.text());
    }
    public record ShareView(String token, String path, String expiresAt) {
    }

    /**
     * 生成一份一次性报告链接。
     *
     * <p>只有提交过的施测才能分享：未提交的是一份半成品，
     * 把它给出去等于让别人替你做决定。
     */
    @PostMapping("/runs/{id}/share")
    public ShareView share(@RequestHeader(value = USER_TOKEN_HEADER, required = false) String token,
                           @PathVariable String id,
                           @RequestBody(required = false) ShareRequest request) {
        Who who = who(token, false);
        AssessmentService.RunView view = assessments.get(id, who.identity().userId(), who.identity().accountId());
        if (!view.run().submitted()) {
            throw new com.socraticmind.app.web.support.ConflictException("先提交，再生成报告");
        }
        var created = shares.create(id, who.identity().userId(), request == null ? null : request.ttlHours());
        return new ShareView(created.token(), "/report/?t=" + created.token(), created.expiresAt().toString());
    }

    /** 撤回这条施测的所有未使用链接。 */
    @org.springframework.web.bind.annotation.DeleteMapping("/runs/{id}/share")
    public java.util.Map<String, Integer> revokeShare(
            @RequestHeader(value = USER_TOKEN_HEADER, required = false) String token,
            @PathVariable String id) {
        Who who = who(token, false);
        assessments.get(id, who.identity().userId(), who.identity().accountId());
        return java.util.Map.of("revoked", shares.revoke(id, who.identity().userId()));
    }

    /* ---------------- 视图 ---------------- */

    private static InstrumentView toView(Instrument instrument) {
        List<OptionView> options = instrument.answerOptions().stream()
                .map(o -> new OptionView(o.ordinal(), o.label()))
                .toList();
        List<ItemView> items = instrument.items().stream()
                .map(i -> new ItemView(i.linkId(), i.text(), i.required(), options))
                .toList();
        return new InstrumentView(instrument.code(), instrument.version(), instrument.title(),
                instrument.source(), instrument.items().size(), instrument.maxTotal(), items);
    }

    private static RunView toView(AssessmentService.RunView view) {
        AssessmentRun run = view.run();
        List<AnswerView> answers = view.answers().stream().map(a -> new AnswerView(
                a.linkId(), a.ordinal(), label(view.instrument(), a.ordinal()), a.source(),
                a.answeredAt() == null ? null : a.answeredAt().toString())).toList();
        return new RunView(run.id(), run.instrumentCode(), view.instrument() == null ? run.instrumentCode()
                : view.instrument().title(), run.instrumentVersion(), run.purpose(),
                run.status(), run.editable(Instant.now()), run.totalScore(),
                view.maxTotal(), run.bandCode(), view.bandLabel(),
                bandRangeOf(view.instrument(), run.bandCode()), evidenceOf(view.instrument(), run.bandCode()),
                run.safetyStatus(),
                run.startedAt() == null ? null : run.startedAt().toString(),
                run.submittedAt() == null ? null : run.submittedAt().toString(),
                run.expiresAt() == null ? null : run.expiresAt().toString(),
                answers);
    }

    /** 档位的出处要跟着分数一起下发：页面上出现"中度"，旁边就该能指回哪篇文献。 */
    private static String evidenceOf(Instrument instrument, String bandCode) {
        if (instrument == null || bandCode == null) return null;
        return instrument.band(bandCode).map(Instrument.Band::evidence).orElse(null);
    }

    /** 分值区间同样要下发：只写"中度"，读的人没法判断 12 分和 14 分的差别。 */
    private static String bandRangeOf(Instrument instrument, String bandCode) {
        return instrument == null || bandCode == null ? null : instrument.bandRange(bandCode);
    }

    private static String label(Instrument instrument, int ordinal) {
        if (instrument == null) return null;
        return instrument.answerOptions().stream()
                .filter(o -> o.ordinal() == ordinal)
                .map(Instrument.AnswerOption::label)
                .findFirst().orElse(null);
    }

    /* ---------------- 身份 ---------------- */

    private record Who(UserTokenService.Identity identity, String token, boolean fresh) {
    }

    /**
     * 与会话域同一套规则：账号令牌要验"账号还在、epoch 没变"，因为令牌是无状态签名串，
     * 删了账号它照样能验签。设备令牌只看签名。
     *
     * @param allowFresh 只有"开一轮"允许裸调用并当场签发设备令牌，
     *                   避免用户为了填一份量表先注册。
     */
    private Who who(String token, boolean allowFresh) {
        if (token == null || token.isBlank()) {
            if (!allowFresh) throw new UnauthorizedException("缺少或无效的身份令牌");
            String userId = tokens.newUserId();
            return new Who(UserTokenService.Identity.device(userId), tokens.issue(userId), true);
        }
        UserTokenService.Identity identity = tokens.verifyIdentity(token)
                .orElseThrow(() -> new UnauthorizedException("缺少或无效的身份令牌"));
        if (identity.hasAccount()) {
            var account = accounts.findById(identity.accountId());
            if (account.isEmpty()) throw new UnauthorizedException("账号已注销，令牌随之失效");
            if (account.get().tokenEpoch() != identity.epoch()) {
                throw new UnauthorizedException("登录状态已失效，请重新登录");
            }
        }
        return new Who(identity, token, false);
    }
}
