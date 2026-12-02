package com.socraticmind.app.web;

import com.socraticmind.app.assessment.InstrumentCatalog;
import com.socraticmind.app.security.InternalAuthInterceptor;
import com.socraticmind.app.security.RequirePerm;
import com.socraticmind.app.web.support.NotFoundException;
import com.socraticmind.common.assessment.AssessmentAnswer;
import com.socraticmind.common.assessment.AssessmentRun;
import com.socraticmind.common.assessment.Instrument;
import com.socraticmind.common.model.Operator;
import com.socraticmind.common.port.AssessmentStore;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PathVariable;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestAttribute;
import org.springframework.web.bind.annotation.RequestBody;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RequestParam;
import org.springframework.web.bind.annotation.RestController;

import java.time.Instant;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/**
 * 后台：自评量表的聚合与逐题明细。
 *
 * <p>两级权限，理由是隐私边界而不是口味：
 * <ul>
 *   <li>{@link Operator.Perm#SESSIONS_READ}（谁都能看）：施测数、完成率、档位分布——
 *       这些是"这东西有没有人用完"的运营数字，不含任何一题的内容；</li>
 *   <li>{@link Operator.Perm#SESSIONS_CONTENT}（默认只给管理员）：逐题作答。
 *       第 9 题的答案就是"我有自伤念头"的书面披露，按会话原文同等级对待。</li>
 * </ul>
 *
 * <p>刻意不做的事：不给"高风险用户排行榜"，不做按人的排名。聚合一旦落到个人头上，
 * 它就从运营报表变成监控工具，而这套东西的边界是"自助练习"，不是筛查工具。
 */
@RestController
@RequestMapping("/api/internal/assessments")
public class InternalAssessmentController {

    private static final int MAX_PAGE = 200;

    private final AssessmentStore store;
    private final InstrumentCatalog catalog;

    public InternalAssessmentController(AssessmentStore store, InstrumentCatalog catalog) {
        this.store = store;
        this.catalog = catalog;
    }

    public record BandCount(String code, String label, int count) {
    }

    public record InstrumentBrief(String code, String version, String title, int itemCount, int maxTotal) {
    }

    public record Row(String runId, String instrument, String instrumentVersion, String purpose,
                      String status, Integer total, String bandCode, String bandLabel,
                      String safetyStatus, String startedAt, String submittedAt) {
    }

    public record Overview(int total, int submitted, double completionRate, int safetyHolds,
                           List<BandCount> bands, List<InstrumentBrief> instruments,
                           List<InstrumentCatalog.Candidate> candidates, List<Row> rows) {
    }

    /** 签字：approve 立刻发布，reject 只是把它挡在门外，配置仍留在目录里可改再审。 */
    public record ReviewRequest(String decision, String note) {
    }

    public record DraftView(String code, String json) {
    }

    public record DraftRequest(String json) {
    }

    /** 读当前定义，供后台编辑器预填。改内容属于运营动作，不涉及签字。 */
    @GetMapping("/instruments/{code}/draft")
    @RequirePerm(Operator.Perm.OPS_CONTENT)
    public DraftView draft(@PathVariable String code) {
        return new DraftView(code, catalog.draftJson(code));
    }

    /**
     * 保存为新版本（待签字）。
     *
     * <p>刻意不接受"直接发布"：出题链上唯一不能省的一步，是有人核过题干与阈值出处。
     */
    @PostMapping("/instruments/draft")
    @RequirePerm(Operator.Perm.OPS_CONTENT)
    public InstrumentCatalog.Candidate saveDraft(@RequestBody DraftRequest body,
                                                 @RequestAttribute(name = InternalAuthInterceptor.OPERATOR_ATTR,
                                                         required = false) Operator operator) {
        if (body == null || body.json() == null || body.json().isBlank()) {
            throw new IllegalArgumentException("没有要保存的内容");
        }
        String who = operator == null ? "内部令牌" : operator.name();
        return catalog.saveDraft(body.json(), who);
    }

    public record AnswerRow(String linkId, String itemText, int ordinal, String label,
                            String source, String evidenceSpan) {
    }

    public record Detail(String runId, String instrument, String instrumentVersion, String purpose,
                         String status, Integer total, Integer maxTotal, String bandCode, String bandLabel,
                         String bandEvidence, String safetyStatus, String safetyItem,
                         String startedAt, String submittedAt, List<AnswerRow> answers) {
    }

    @GetMapping
    @RequirePerm(Operator.Perm.SESSIONS_READ)
    public Overview overview(@RequestParam(defaultValue = "50") int limit) {
        int capped = Math.min(Math.max(limit, 1), MAX_PAGE);
        List<AssessmentRun> runs = store.recent(capped);

        int submitted = (int) runs.stream().filter(AssessmentRun::submitted).count();
        int holds = (int) runs.stream().filter(AssessmentRun::safetyTriggered).count();

        Map<String, Integer> bandCounts = new LinkedHashMap<>();
        for (AssessmentRun run : runs) {
            if (run.bandCode() != null) bandCounts.merge(run.bandCode(), 1, Integer::sum);
        }

        // 标签从当前量表定义里取；取不到就退回 code，避免"后台显示一个空名字"。
        List<BandCount> bands = new ArrayList<>();
        bandCounts.forEach((code, count) -> bands.add(new BandCount(code, bandLabelOf(code), count)));

        List<Row> rows = runs.stream().map(run -> new Row(run.id(), run.instrumentCode(),
                run.instrumentVersion(), run.purpose(), run.status(), run.totalScore(),
                run.bandCode(), bandLabelOf(run.bandCode()), run.safetyStatus(),
                text(run.startedAt()), text(run.submittedAt()))).toList();

        return new Overview(runs.size(), submitted,
                runs.isEmpty() ? 0d : (double) submitted / runs.size(), holds,
                bands, catalog.list().stream().map(InternalAssessmentController::brief).toList(),
                catalog.candidates(), rows);
    }

    /**
     * 给一份量表签字。
     *
     * <p>为什么签字是发布的前置条件而不是流程里的一句提醒：量表错了不会有任何报错，
     * 只会让每个人的档位偏一档。把"谁核对了什么"落成一个可查的字段，
     * 是这类错误唯一能事后追责的方式。
     */
    @PostMapping("/instruments/{code}/{version}/review")
    @RequirePerm(Operator.Perm.CONTENT_REVIEW)
    public InstrumentCatalog.Candidate review(@PathVariable String code,
                                              @PathVariable String version,
                                              @RequestBody ReviewRequest body,
                                              @RequestAttribute(name = InternalAuthInterceptor.OPERATOR_ATTR,
                                                      required = false) Operator operator) {
        String who = operator == null ? "内部令牌" : operator.name();
        return catalog.review(code, version, body == null ? null : body.decision(), who,
                body == null ? null : body.note());
    }

    @GetMapping("/{id}")
    @RequirePerm(Operator.Perm.SESSIONS_CONTENT)
    public Detail detail(@PathVariable String id) {
        AssessmentRun run = store.findRun(id).orElseThrow(() -> new NotFoundException("施测不存在"));
        Instrument instrument = store.instrument(run.instrumentCode(), run.instrumentVersion()).orElse(null);
        Map<String, AssessmentAnswer> byLink = new LinkedHashMap<>();
        for (AssessmentAnswer answer : store.answers(run.id())) byLink.put(answer.linkId(), answer);

        List<AnswerRow> answers = new ArrayList<>();
        if (instrument != null) {
            for (Instrument.Item item : instrument.items()) {
                AssessmentAnswer answer = byLink.get(item.linkId());
                answers.add(new AnswerRow(item.linkId(), item.text(),
                        answer == null ? -1 : answer.ordinal(),
                        answer == null ? "未作答" : label(instrument, answer.ordinal()),
                        answer == null ? null : answer.source(),
                        answer == null ? null : answer.evidenceSpan()));
            }
        }

        String bandEvidence = run.bandCode() == null || instrument == null ? null
                : instrument.band(run.bandCode()).map(Instrument.Band::evidence).orElse(null);

        return new Detail(run.id(), run.instrumentCode(), run.instrumentVersion(), run.purpose(),
                run.status(), run.totalScore(), instrument == null ? null : instrument.maxTotal(),
                run.bandCode(), bandLabelOf(run.bandCode()), bandEvidence,
                run.safetyStatus(), run.safetyItem(), text(run.startedAt()), text(run.submittedAt()), answers);
    }

    private String bandLabelOf(String code) {
        if (code == null) return null;
        return catalog.list().stream()
                .map(i -> i.band(code))
                .flatMap(java.util.Optional::stream)
                .map(Instrument.Band::label)
                .findFirst().orElse(code);
    }

    private static InstrumentBrief brief(Instrument instrument) {
        return new InstrumentBrief(instrument.code(), instrument.version(), instrument.title(),
                instrument.items().size(), instrument.maxTotal());
    }

    private static String label(Instrument instrument, int ordinal) {
        return instrument.answerOptions().stream()
                .filter(o -> o.ordinal() == ordinal)
                .map(Instrument.AnswerOption::label)
                .findFirst().orElse("—");
    }

    private static String text(Instant instant) {
        return instant == null ? null : instant.toString();
    }
}
