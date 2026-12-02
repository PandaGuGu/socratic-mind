package com.socraticmind.app.assessment;

import com.fasterxml.jackson.databind.ObjectMapper;
import com.socraticmind.common.assessment.InstrumentReview;
import com.socraticmind.common.port.AssessmentStore;
import com.socraticmind.infrastructure.store.InMemoryAssessmentStore;
import org.junit.jupiter.api.Test;

import java.util.List;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * 签字是发布的门，不是装饰。
 *
 * <p>三条：没签字不发布、驳回不发布、批准后立刻可见。
 * 第一条尤其重要——它决定"谁能出题"这个问题有没有工程上的答案，
 * 而不只是文档里的一句话。
 */
class InstrumentReviewGateTest {

    private InstrumentCatalog catalog(boolean seedApproval) {
        AssessmentStore store = new InMemoryAssessmentStore();
        InstrumentCatalog catalog = new InstrumentCatalog(
                AssessmentTestSupport.configDir().toString(), seedApproval, store, new ObjectMapper());
        catalog.reload();
        return catalog;
    }

    @Test
    void 关闭预置签字时未审核的量表不发布() {
        InstrumentCatalog catalog = catalog(false);

        assertEquals(List.of(), catalog.list(), "没有签字就不该有已发布量表");
        assertEquals(1, catalog.candidates().size());
        assertFalse(catalog.candidates().get(0).published());
        assertTrue(catalog.candidates().get(0).pending());
    }

    @Test
    void 批准之后立即发布() {
        InstrumentCatalog catalog = catalog(false);

        catalog.review("phq9", "1", InstrumentReview.APPROVE, "审阅者", "核对题干与阈值");

        assertEquals(1, catalog.list().size());
        assertTrue(catalog.candidates().get(0).published());
        assertEquals("审阅者", catalog.candidates().get(0).reviewer());
    }

    @Test
    void 驳回不发布() {
        InstrumentCatalog catalog = catalog(false);

        catalog.review("phq9", "1", InstrumentReview.REJECT, "审阅者", "阈值出处缺失");

        assertEquals(List.of(), catalog.list());
        assertFalse(catalog.candidates().get(0).published());
        assertEquals(InstrumentReview.REJECT, catalog.candidates().get(0).decision());
    }

    @Test
    void 签字只接受两种取值() {
        InstrumentCatalog catalog = catalog(false);

        assertThrows(IllegalArgumentException.class,
                () -> catalog.review("phq9", "1", "maybe", "审阅者", null));
        assertThrows(IllegalArgumentException.class,
                () -> catalog.review("nope", "1", InstrumentReview.APPROVE, "审阅者", null));
    }

    @Test
    void 开发档预置签字仍然可查是谁签的() {
        InstrumentCatalog catalog = catalog(true);

        assertEquals(1, catalog.list().size());
        assertEquals("system/seed", catalog.candidates().get(0).reviewer(),
                "预置签字要留下痕迹，不能伪装成人工审核");
    }
}
