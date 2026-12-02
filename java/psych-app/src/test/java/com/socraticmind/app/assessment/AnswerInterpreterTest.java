package com.socraticmind.app.assessment;

import com.socraticmind.common.assessment.Instrument;
import org.junit.jupiter.api.Test;

import java.util.Optional;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * 自由描述 → 档位：规则版的口径。
 *
 * <p>最关键的一条是"不是每天，只是偶尔"——否定词必须先于频率词判断，
 * 否则用户写了半句否定，系统却按最重的那档记分，这是这类映射最容易出的错。
 */
class AnswerInterpreterTest {

    private final AnswerInterpreter interpreter = new AnswerInterpreter();
    private final Instrument phq9 = AssessmentTestSupport.phq9();

    @Test
    void 几乎每天落到最高档且依据是原话片段() {
        Optional<AnswerInterpreter.Interpretation> found = interpreter.interpret(phq9, "差不多每天都会，晚上最明显");

        assertTrue(found.isPresent());
        assertEquals(3, found.get().ordinal());
        assertEquals("几乎每天", found.get().label());
        assertTrue("差不多每天都会，晚上最明显".contains(found.get().span()), "依据必须是原话的一部分");
        assertTrue(found.get().confident());
    }

    @Test
    void 偶尔落到好几天那一档() {
        Optional<AnswerInterpreter.Interpretation> found = interpreter.interpret(phq9, "偶尔会，不常见");

        assertTrue(found.isPresent());
        assertEquals(1, found.get().ordinal());
    }

    @Test
    void 否定词挡掉更高档() {
        Optional<AnswerInterpreter.Interpretation> found = interpreter.interpret(phq9, "不是每天，只是偶尔");

        assertTrue(found.isPresent());
        assertEquals(1, found.get().ordinal(), "“不是每天”不能被当成“每天”");
    }

    @Test
    void 两种频率同时出现时给建议但标记不确定() {
        Optional<AnswerInterpreter.Interpretation> found = interpreter.interpret(phq9, "有时候会，最近几乎每天");

        assertTrue(found.isPresent());
        assertEquals(3, found.get().ordinal());
        assertFalse(found.get().confident(), "两个档位都命中时必须让用户自己挑");
        assertTrue(found.get().ask() != null && !found.get().ask().isBlank());
    }

    @Test
    void 没有频率词时不给结论() {
        assertTrue(interpreter.interpret(phq9, "最近就是很累，说不上来").isEmpty(),
                "情绪描述不等于频次，不能猜");
    }
}
