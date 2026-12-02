package com.socraticmind.common.port;

import com.socraticmind.common.assessment.AssessmentAnswer;
import com.socraticmind.common.assessment.AssessmentRun;
import com.socraticmind.common.assessment.Instrument;
import com.socraticmind.common.assessment.InstrumentReview;

import java.time.Instant;
import java.util.List;
import java.util.Optional;

/**
 * 施测存储端口：量表版本、一次施测、逐题作答。
 *
 * <p>三样东西放在同一个端口里，是因为它们的生命周期绑在一起：
 * 没有量表版本就没法解释作答，没有作答就没法复算分数。
 * 但它们在三张表里，因为读法完全不同——量表是"发布后只读"，施测是"边写边长"，
 * 作答是"逐条追加"。
 */
public interface AssessmentStore {

    /**
     * 发布一份量表版本。
     *
     * <p>已存在的 {@code code + version} **不许覆盖**：同一版本号对应两份不同题目，
     * 等于让历史作答失去意义。调用方应先查 {@link #instrument}，存在就跳过。
     */
    void publishInstrument(Instrument instrument, Instant at);

    Optional<Instrument> instrument(String code, String version);

    /** 全部已发布量表，每个 code 只返回最高版本。 */
    List<Instrument> instruments();

    void createRun(AssessmentRun run);

    /** 只更新可变字段（状态、总分、档位、安全标记、提交时间）。 */
    void updateRun(AssessmentRun run);

    Optional<AssessmentRun> findRun(String id);

    /** 同一 linkId 再次提交即覆盖：用户回来改答案是常态，产生两条会让"这份作答"变成多份。 */
    void saveAnswer(AssessmentAnswer answer);

    List<AssessmentAnswer> answers(String runId);

    List<AssessmentRun> runsByOwner(String ownerId, int limit);

    /**
     * 最近的施测，跨归属（后台聚合用）。
     *
     * <p>单独一个方法而不是让后台"遍历所有 owner"：后台要的是完成率与档位分布，
     * 那是全局口径，不能靠"把每个用户的记录拉一遍再合并"拼出来。
     */
    List<AssessmentRun> recent(int limit);

    /* ---------------- 量表审核 ---------------- */

    /** 同一版本重审覆盖：签字只保留最后一次，历史留在审计日志里。 */
    void saveReview(InstrumentReview review);

    Optional<InstrumentReview> review(String code, String version);

    List<InstrumentReview> reviews();

    /* ---------------- 情绪自评 ---------------- */

    /** 一次不依附会话的情绪自评。{@code score} 只能来自用户点出来的数字。 */
    record MoodCheck(String ownerId, String accountId, int score, Instant at) {
    }

    void saveMoodCheck(MoodCheck check);

    /** 某个归属在 {@code from} 之后的情绪自评，按时间升序。 */
    List<MoodCheck> moodChecks(String ownerId, Instant from);
}
