package com.socraticmind.app.assessment;

import com.socraticmind.app.web.support.ConflictException;
import com.socraticmind.app.web.support.NotFoundException;
import com.socraticmind.common.assessment.AssessmentAnswer;
import com.socraticmind.common.assessment.AssessmentRun;
import com.socraticmind.common.assessment.AssessmentScorer;
import com.socraticmind.common.assessment.Instrument;
import com.socraticmind.common.port.AssessmentStore;
import com.socraticmind.common.support.Ids;
import org.springframework.stereotype.Service;

import java.time.Duration;
import java.time.Instant;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;

/**
 * 施测的应用层：开一轮、逐题作答、提交、读回。
 *
 * <p>这一层只做四件事：验身份、验题目、调纯函数计分、落库。
 * 心理学判断一律不在这里——档位由配置的阈值算，安全由条目序数判定，
 * 两者都不经过模型，也不经过"看情况"。
 *
 * <p>三条产品约束写在方法里而不是文档里：
 * <ul>
 *   <li>提交后不可改：改了就等于改了测量结果；</li>
 *   <li>缺题不许提交：少答几题反而"更健康"是这类模块最典型的错误；</li>
 *   <li>安全条目只产生一个后果——把这一轮标成 hold，不自动推荐、不自动外呼。</li>
 * </ul>
 */
@Service
public class AssessmentService {

    /** 一轮不提交就会过期的默认时长。够长到"今天没空、明天接着填"，短到不会积压一堆僵尸施测。 */
    private static final Duration DEFAULT_TTL = Duration.ofDays(7);

    private static final Set<String> PURPOSES = Set.of(
            AssessmentRun.PURPOSE_PRE, AssessmentRun.PURPOSE_POST, AssessmentRun.PURPOSE_STANDALONE);

    private final AssessmentStore store;
    private final InstrumentCatalog catalog;
    private final AnswerInterpreter interpreter;

    public AssessmentService(AssessmentStore store, InstrumentCatalog catalog, AnswerInterpreter interpreter) {
        this.store = store;
        this.catalog = catalog;
        this.interpreter = interpreter;
    }

    /** 一次施测的完整视图：定义 + 状态 + 作答。报告与页面都从这一个结构渲染，避免两处拼装。 */
    public record RunView(AssessmentRun run, Instrument instrument, List<AssessmentAnswer> answers) {

        public Integer maxTotal() {
            return instrument == null ? null : instrument.maxTotal();
        }

        public String bandLabel() {
            if (run.bandCode() == null || instrument == null) return null;
            return instrument.band(run.bandCode()).map(Instrument.Band::label).orElse(null);
        }
    }

    public RunView open(String ownerId, String accountId, String code, String purpose) {
        String normalizedPurpose = purpose == null || purpose.isBlank()
                ? AssessmentRun.PURPOSE_STANDALONE : purpose.trim();
        if (!PURPOSES.contains(normalizedPurpose)) {
            throw new IllegalArgumentException("用途只能是 pre / post / standalone：" + purpose);
        }

        Instrument instrument = catalog.require(code);
        Instant now = Instant.now();
        AssessmentRun run = new AssessmentRun(Ids.of("ar"), instrument.code(), instrument.version(),
                ownerId, blankToNull(accountId), normalizedPurpose, AssessmentRun.STATUS_OPEN,
                null, null, null, null, now, null, now.plus(DEFAULT_TTL));
        store.createRun(run);
        return new RunView(run, instrument, List.of());
    }

    /**
     * 提交一道题的作答。同一 linkId 重复提交即覆盖——用户回头改答案是常态。
     *
     * <p>对话式施测（{@code source=conversation}）额外要求：原话必填，且
     * {@code evidenceSpan} 必须是原话的子串。这条校验是"模型把这句话归到第三档"
     * 唯一可被人工复核的凭据，没有它，档位就成了模型的自述。
     */
    public RunView answer(String runId, String ownerId, String accountId, String linkId,
                          int ordinal, String rawAnswer, String evidenceSpan, String source) {
        AssessmentRun run = requireOwned(runId, ownerId, accountId);
        Instrument instrument = instrumentOf(run);
        requireEditable(run);

        Instrument.Item item = instrument.item(linkId)
                .orElseThrow(() -> new IllegalArgumentException("没有这道题：" + linkId));
        AssessmentScorer.requireValidOrdinal(instrument, ordinal);

        String normalizedSource = AssessmentAnswer.SOURCE_CONVERSATION.equals(source)
                ? AssessmentAnswer.SOURCE_CONVERSATION : AssessmentAnswer.SOURCE_MANUAL;
        String evidence = null;
        if (AssessmentAnswer.SOURCE_CONVERSATION.equals(normalizedSource)) {
            if (rawAnswer == null || rawAnswer.isBlank()) {
                throw new IllegalArgumentException("对话式作答必须带上用户原话");
            }
            evidence = requireSpan(rawAnswer, evidenceSpan);
        }

        store.saveAnswer(new AssessmentAnswer(run.id(), item.linkId(), item.itemCode(), ordinal,
                emptyToNull(rawAnswer), evidence, normalizedSource, Instant.now()));

        if (AssessmentRun.STATUS_OPEN.equals(run.status())) {
            AssessmentRun partial = withStatus(run, AssessmentRun.STATUS_PARTIAL);
            store.updateRun(partial);
            run = partial;
        }
        return new RunView(run, instrument, store.answers(run.id()));
    }

    public RunView submit(String runId, String ownerId, String accountId) {
        AssessmentRun run = requireOwned(runId, ownerId, accountId);
        Instrument instrument = instrumentOf(run);
        if (run.submitted()) {
            throw new ConflictException("这一轮已经提交过了");
        }
        requireEditable(run);

        Map<String, Integer> byLinkId = new LinkedHashMap<>();
        for (AssessmentAnswer answer : store.answers(run.id())) {
            byLinkId.put(answer.linkId(), answer.ordinal());
        }

        AssessmentScorer.Result result = AssessmentScorer.score(instrument, byLinkId);
        if (!result.complete()) {
            throw new IllegalArgumentException("还有 " + result.missingLinkIds().size()
                    + " 题没有作答：" + String.join(", ", result.missingLinkIds()));
        }
        if (result.band() == null) {
            // 校验器保证最后一档覆盖满分，走到这里说明配置被手改过。
            throw new IllegalStateException("分数 " + result.total() + " 落在所有档位之外，量表配置有问题");
        }

        String safetyStatus = result.safetyTriggered() ? AssessmentRun.SAFETY_HOLD : null;
        String safetyItem = result.safetyTriggered() ? result.safetyHits().get(0).itemCode() : null;

        AssessmentRun submitted = new AssessmentRun(run.id(), run.instrumentCode(), run.instrumentVersion(),
                run.ownerId(), run.accountId(), run.purpose(), AssessmentRun.STATUS_SUBMITTED,
                result.total(), result.band().code(), safetyStatus, safetyItem,
                run.startedAt(), Instant.now(), run.expiresAt());
        store.updateRun(submitted);
        return new RunView(submitted, instrument, store.answers(run.id()));
    }

    public RunView get(String runId, String ownerId, String accountId) {
        AssessmentRun run = requireOwned(runId, ownerId, accountId);
        return new RunView(run, instrumentOf(run), store.answers(run.id()));
    }

    /**
     * 把一句自由描述映射到某一档，**只给建议**。
     *
     * <p>它不写库：用户看到"听起来接近「好几天」"之后，仍然要自己点那个选项。
     * 这一步如果由服务端直接落库，就变成了"系统替你答题"，
     * 而量表的前提恰恰是"你自己判断"。
     */
    public AnswerInterpreter.Interpretation interpret(String runId, String ownerId, String accountId,
                                                      String linkId, String text) {
        AssessmentRun run = requireOwned(runId, ownerId, accountId);
        Instrument instrument = instrumentOf(run);
        requireEditable(run);
        instrument.item(linkId).orElseThrow(() -> new IllegalArgumentException("没有这道题：" + linkId));

        return interpreter.interpret(instrument, text)
                .orElseThrow(() -> new IllegalArgumentException(
                        "这句话里没有频率词。可以说“几乎每天”“好几天”“偶尔”或“完全没有”，"
                                + "也可以直接点上面的选项。"));
    }

    public List<AssessmentRun> list(String ownerId, int limit) {
        return store.runsByOwner(ownerId, limit);
    }

    /**
     * 记一次"此刻的状态"。
     *
     * <p>它不属于任何一次会话：测量集中在量表模块之后，"什么时候想点"不该被
     * "是否正在聊天"绑住。分数范围由 {@code MoodScale} 定，越界直接拒绝。
     */
    public void recordMood(String ownerId, String accountId, int score) {
        if (score < com.socraticmind.session.MoodScale.MIN || score > com.socraticmind.session.MoodScale.MAX) {
            throw new IllegalArgumentException("情绪自评必须在 "
                    + com.socraticmind.session.MoodScale.MIN + "–"
                    + com.socraticmind.session.MoodScale.MAX + " 之间");
        }
        store.saveMoodCheck(new AssessmentStore.MoodCheck(ownerId, blankToNull(accountId),
                score, Instant.now()));
    }

    /* ---------------- 内部 ---------------- */

    private Instrument instrumentOf(AssessmentRun run) {
        return store.instrument(run.instrumentCode(), run.instrumentVersion())
                // 快照读不出来时按"不存在"处理：报告宁可打不开，也不能用另一版定义重算历史分数。
                .orElseThrow(() -> new NotFoundException("这一轮对应的量表版本已不可读"));
    }

    private void requireEditable(AssessmentRun run) {
        if (!run.editable(Instant.now())) {
            if (run.submitted()) throw new ConflictException("这一轮已经提交过了");
            throw new IllegalArgumentException("这次施测已过期，请重新开始");
        }
    }

    /**
     * 归属判断与会话域同一条规则：账号令牌只认账号归属，设备令牌只认设备归属，两条不叠加。
     *
     * <p>尚未做"登录时认领本机匿名施测"这一步（会话域在 v0.7.0 做了）。因此匿名开始、
     * 登录后再访问会看不到这一轮——宁可看不见，也不能让同一台设备上的另一个账号看见。
     */
    private AssessmentRun requireOwned(String runId, String ownerId, String accountId) {
        AssessmentRun run = store.findRun(runId)
                .orElseThrow(() -> new NotFoundException("施测不存在"));
        boolean visible = accountId != null && !accountId.isBlank()
                ? accountId.equals(run.accountId())
                : ownerId != null && ownerId.equals(run.ownerId());
        if (!visible) throw new NotFoundException("施测不存在");
        return run;
    }

    private static String requireSpan(String rawAnswer, String evidenceSpan) {
        if (evidenceSpan == null || evidenceSpan.isBlank()) {
            throw new IllegalArgumentException("对话式作答必须给出依据片段（用户原话的一部分）");
        }
        if (!rawAnswer.contains(evidenceSpan)) {
            throw new IllegalArgumentException("依据片段必须出自用户原话，不能是改写后的句子");
        }
        return evidenceSpan;
    }

    private static AssessmentRun withStatus(AssessmentRun run, String status) {
        return new AssessmentRun(run.id(), run.instrumentCode(), run.instrumentVersion(), run.ownerId(),
                run.accountId(), run.purpose(), status, run.totalScore(), run.bandCode(),
                run.safetyStatus(), run.safetyItem(), run.startedAt(), run.submittedAt(), run.expiresAt());
    }

    private static String blankToNull(String value) {
        return value == null || value.isBlank() ? null : value;
    }

    private static String emptyToNull(String value) {
        return value == null || value.isBlank() ? null : value.strip();
    }
}
