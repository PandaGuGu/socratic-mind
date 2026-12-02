package com.socraticmind.app.assessment;

import com.socraticmind.common.assessment.AssessmentAnswer;
import com.socraticmind.common.assessment.AssessmentRun;
import com.socraticmind.common.assessment.Instrument;
import com.socraticmind.common.port.AssessmentStore;
import com.socraticmind.session.CbtSession;
import com.socraticmind.session.CbtSessionStore;
import com.socraticmind.session.MoodPoint;
import org.springframework.stereotype.Service;

import java.time.Instant;
import java.time.LocalDate;
import java.time.ZoneId;
import java.util.ArrayList;
import java.util.Comparator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/**
 * 报告：把一次施测摊成一页可核对的东西。
 *
 * <p>四段，顺序是有理由的：
 * <ol>
 *   <li><b>测量</b>：总分、档位、阈值出处、与上次的差；</li>
 *   <li><b>轨迹</b>：量表总分与情绪刻度放在同一张图里，但各自归一化——
 *       一个是 0–27 的量表分，一个是用户自己点的 0–10，画在同一根轴上会让人以为可以互相换算；</li>
 *   <li><b>逐题</b>：每一题答了什么，报告要能自己证明自己；</li>
 *   <li><b>边界</b>：自评、非诊断、非疗效，以及求助路径。</li>
 * </ol>
 *
 * <p>模型不参与这份报告：所有数字都是算出来的，所有文字都是配置或固定文案。
 * 这样"这个分数怎么来的"永远能答，而不是"模型总结的"。
 */
@Service
public class AssessmentReportService {

    private static final int MOOD_DAYS = 30;
    private static final int MAX_SCORE_POINTS = 20;

    private final AssessmentStore store;
    private final CbtSessionStore sessions;

    public AssessmentReportService(AssessmentStore store, CbtSessionStore sessions) {
        this.store = store;
        this.sessions = sessions;
    }

    public record AnswerRow(String linkId, String text, int ordinal, String label, String source,
                            String evidenceSpan) {
    }

    public record MoodDay(String date, double value) {
    }

    public record ScorePoint(String date, int total, int max) {
    }

    public record Report(String runId, String instrument, String instrumentVersion, String title,
                         String purpose, String status, String submittedAt,
                         Integer total, Integer maxTotal, String bandCode, String bandLabel,
                         String bandRange, String bandEvidence,
                         Integer previousTotal, String previousAt, Integer delta,
                         String safetyStatus, String safetyItem,
                         List<AnswerRow> answers, List<MoodDay> mood, List<ScorePoint> scores) {
    }

    /** 报告正文。{@code run} 必须已提交——未提交的施测没有可核对的结果。 */
    public Report build(AssessmentRun run) {
        Instrument instrument = store.instrument(run.instrumentCode(), run.instrumentVersion())
                .orElseThrow(() -> new IllegalStateException("这一轮对应的量表版本已不可读"));

        Map<String, AssessmentAnswer> byLink = new LinkedHashMap<>();
        for (AssessmentAnswer answer : store.answers(run.id())) byLink.put(answer.linkId(), answer);

        List<AnswerRow> answers = instrument.items().stream().map(item -> {
            AssessmentAnswer answer = byLink.get(item.linkId());
            return new AnswerRow(item.linkId(), item.text(),
                    answer == null ? -1 : answer.ordinal(),
                    answer == null ? "未作答" : labelOf(instrument, answer.ordinal()),
                    answer == null ? null : answer.source(),
                    answer == null ? null : answer.evidenceSpan());
        }).toList();

        List<AssessmentRun> history = store.runsByOwner(run.ownerId(), 60);
        AssessmentRun previous = history.stream()
                .filter(r -> r.submitted() && r.totalScore() != null && !r.id().equals(run.id())
                        && r.instrumentCode().equals(run.instrumentCode())
                        && r.startedAt().isBefore(run.startedAt()))
                .max(Comparator.comparing(AssessmentRun::startedAt))
                .orElse(null);

        Integer delta = run.totalScore() == null || previous == null ? null
                : run.totalScore() - previous.totalScore();

        String bandEvidence = run.bandCode() == null ? null
                : instrument.band(run.bandCode()).map(Instrument.Band::evidence).orElse(null);

        return new Report(run.id(), run.instrumentCode(), run.instrumentVersion(), instrument.title(),
                run.purpose(), run.status(), text(run.submittedAt()),
                run.totalScore(), instrument.maxTotal(), run.bandCode(),
                run.bandCode() == null ? null : labelOfBand(instrument, run.bandCode()),
                run.bandCode() == null ? null : instrument.bandRange(run.bandCode()),
                bandEvidence,
                previous == null ? null : previous.totalScore(),
                previous == null ? null : text(previous.submittedAt()), delta,
                run.safetyStatus(), run.safetyItem(),
                answers, moodSeries(run), scoreSeries(run));
    }

    /**
     * 情绪刻度按天取平均。
     *
     * <p>两个来源合并：房间时期留在 {@code cbt_session.mood_points} 里的点，
     * 以及搬出来之后存在 {@code mood_check} 里的点。历史不搬家、也不丢——
     * 图上少几天，用户就会以为"那段时间我没记"，而其实是系统换了地方存。
     */
    public List<MoodDay> moodDaily(String ownerId, String accountId, int days) {
        ZoneId zone = ZoneId.systemDefault();
        LocalDate today = LocalDate.now(zone);
        LocalDate start = today.minusDays(days - 1L);

        Map<LocalDate, int[]> buckets = new java.util.TreeMap<>();
        for (CbtSession session : sessions.findVisible(ownerId, accountId)) {
            for (MoodPoint point : session.moodPoints()) {
                LocalDate day = point.at().atZone(zone).toLocalDate();
                if (day.isBefore(start) || day.isAfter(today)) continue;
                int[] agg = buckets.computeIfAbsent(day, d -> new int[]{0, 0});
                agg[0] += point.score();
                agg[1] += 1;
            }
        }
        for (AssessmentStore.MoodCheck check : store.moodChecks(ownerId,
                start.atStartOfDay(zone).toInstant())) {
            LocalDate day = check.at().atZone(zone).toLocalDate();
            int[] agg = buckets.computeIfAbsent(day, d -> new int[]{0, 0});
            agg[0] += check.score();
            agg[1] += 1;
        }

        List<MoodDay> out = new ArrayList<>();
        buckets.forEach((day, agg) -> out.add(new MoodDay(day.toString(),
                Math.round((double) agg[0] / agg[1] * 10.0) / 10.0)));
        return out;
    }

    private List<MoodDay> moodSeries(AssessmentRun run) {
        return moodDaily(run.ownerId(), run.accountId(), MOOD_DAYS);
    }

    /** 量表总分的轨迹：只取已提交的，按时间升序。 */
    private List<ScorePoint> scoreSeries(AssessmentRun run) {
        List<AssessmentRun> submitted = store.runsByOwner(run.ownerId(), 60).stream()
                .filter(r -> r.submitted() && r.totalScore() != null)
                .filter(r -> r.instrumentCode().equals(run.instrumentCode()))
                .sorted(Comparator.comparing(AssessmentRun::startedAt))
                .toList();
        List<AssessmentRun> tail = submitted.size() <= MAX_SCORE_POINTS ? submitted
                : submitted.subList(submitted.size() - MAX_SCORE_POINTS, submitted.size());

        int max = store.instrument(run.instrumentCode(), run.instrumentVersion())
                .map(Instrument::maxTotal).orElse(0);
        return tail.stream().map(r -> new ScorePoint(
                r.submittedAt() == null ? text(r.startedAt()) : text(r.submittedAt()),
                r.totalScore(), max)).toList();
    }

    private static String labelOf(Instrument instrument, int ordinal) {
        return instrument.answerOptions().stream()
                .filter(o -> o.ordinal() == ordinal)
                .map(Instrument.AnswerOption::label)
                .findFirst().orElse("—");
    }

    private static String labelOfBand(Instrument instrument, String code) {
        return instrument.band(code).map(Instrument.Band::label).orElse(code);
    }

    private static String text(Instant instant) {
        return instant == null ? null : instant.toString();
    }
}
