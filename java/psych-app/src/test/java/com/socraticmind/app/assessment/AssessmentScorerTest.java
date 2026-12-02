package com.socraticmind.app.assessment;

import com.socraticmind.common.assessment.AssessmentScorer;
import com.socraticmind.common.assessment.Instrument;
import org.junit.jupiter.api.Test;

import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * 计分的七条口径。
 *
 * <p>其中第 2 条（缺题）与第 3 条（第 9 题触发安全但分数照算）是这套设计的关键：
 * 前者防"答得越少越健康"，后者防"安全逻辑污染测量结果"。
 */
class AssessmentScorerTest {

    private final Instrument phq9 = AssessmentTestSupport.phq9();

    private static Map<String, Integer> all(int ordinal) {
        Map<String, Integer> answers = new LinkedHashMap<>();
        for (int i = 1; i <= 9; i++) answers.put("q" + i, ordinal);
        return answers;
    }

    @Test
    void 全部选最低档时总分零且落在最低档() {
        AssessmentScorer.Result result = AssessmentScorer.score(phq9, all(0));

        assertEquals(0, result.total());
        assertTrue(result.complete());
        assertEquals("minimal", result.band().code());
        assertFalse(result.safetyTriggered());
    }

    @Test
    void 缺一道必答题即判为不完整且不给分档() {
        Map<String, Integer> answers = all(2);
        answers.remove("q4");

        AssessmentScorer.Result result = AssessmentScorer.score(phq9, answers);

        assertFalse(result.complete());
        assertEquals(List.of("q4"), result.missingLinkIds());
        assertNull(result.band(), "缺题时不能给出分档：那会得出比实际更轻的结论");
    }

    @Test
    void 第九题非零触发安全但总分照算() {
        Map<String, Integer> answers = all(0);
        answers.put("q9", 1);

        AssessmentScorer.Result result = AssessmentScorer.score(phq9, answers);

        assertEquals(1, result.total(), "安全事件不改写测量结果");
        assertEquals("minimal", result.band().code());
        assertTrue(result.safetyTriggered());
        assertEquals("44260-8", result.safetyHits().get(0).itemCode());
    }

    @Test
    void 全部选最高档时总分为满分并落在最高档() {
        AssessmentScorer.Result result = AssessmentScorer.score(phq9, all(3));

        assertEquals(27, result.total());
        assertEquals("severe", result.band().code());
        assertEquals("hold", result.safetyHits().get(0).safety());
    }

    @Test
    void 分档边界取上界() {
        // 4→minimal，5→mild：边界必须落在更轻的一档，否则 4 分会变成"轻度"。
        assertEquals("minimal", bandOf(4));
        assertEquals("mild", bandOf(5));
        assertEquals("mild", bandOf(9));
        assertEquals("moderate", bandOf(10));
        assertEquals("mod_severe", bandOf(15));
        assertEquals("severe", bandOf(20));
        assertEquals("severe", bandOf(27));
    }

    @Test
    void 反向计分按序数上界换算() {
        Instrument instrument = new Instrument("t", "1", "zh-CN", "反向题测试", "test",
                AssessmentTestSupport.options(),
                List.of(new Instrument.Item("r1", "X-1", "反向题", true, true, true, null)),
                new Instrument.Scoring("sum", "T-1"),
                List.of(new Instrument.Band("only", "唯一档", 3, "test")));

        assertEquals(3, AssessmentScorer.score(instrument, Map.of("r1", 0)).total());
        assertEquals(0, AssessmentScorer.score(instrument, Map.of("r1", 3)).total());
    }

    @Test
    void 越界序数被拒绝() {
        assertThrows(IllegalArgumentException.class,
                () -> AssessmentScorer.requireValidOrdinal(phq9, 4));
        assertThrows(IllegalArgumentException.class,
                () -> AssessmentScorer.requireValidOrdinal(phq9, -1));
    }

    private String bandOf(int total) {
        return phq9.bandFor(total).orElseThrow().code();
    }
}
