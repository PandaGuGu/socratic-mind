package com.socraticmind.app.assessment;

import com.fasterxml.jackson.databind.ObjectMapper;
import com.socraticmind.app.web.support.ConflictException;
import com.socraticmind.app.web.support.NotFoundException;
import com.socraticmind.common.assessment.AssessmentAnswer;
import com.socraticmind.common.assessment.AssessmentRun;
import com.socraticmind.common.port.AssessmentStore;
import com.socraticmind.infrastructure.store.InMemoryAssessmentStore;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * 应用层的六条行为：能提交、缺题拒绝、第九题进安全、越权看不见、提交后不可改、同题覆盖。
 *
 * <p>用真实配置（{@code config/instruments/phq9-1.json}）+ 内存存储跑，
 * 这样"配置能加载 → 能开一轮 → 能算出分"整条路一起被验证，
 * 而不是各自用一份手写夹具互相迁就。
 */
class AssessmentServiceTest {

    private AssessmentService service;

    @BeforeEach
    void setUp() {
        AssessmentStore store = new InMemoryAssessmentStore();
        InstrumentCatalog catalog = new InstrumentCatalog(
                AssessmentTestSupport.configDir().toString(), true, store, new ObjectMapper());
        assertEquals(1, catalog.reload(), "PHQ-9 应该被发布一次");
        service = new AssessmentService(store, catalog, new AnswerInterpreter());
    }

    @Test
    void 逐题作答后提交得到总分与档位() {
        AssessmentService.RunView run = service.open("u-1", null, "phq9", AssessmentRun.PURPOSE_PRE);
        for (int i = 1; i <= 9; i++) {
            service.answer(run.run().id(), "u-1", null, "q" + i, i == 1 ? 2 : 1, null, null, null);
        }

        AssessmentService.RunView submitted = service.submit(run.run().id(), "u-1", null);

        assertEquals(10, submitted.run().totalScore(), "2 + 八题各 1 分");
        assertEquals("moderate", submitted.run().bandCode());
        assertEquals("中度", submitted.bandLabel());
        assertEquals(AssessmentRun.STATUS_SUBMITTED, submitted.run().status());
        assertEquals(9, submitted.answers().size());
    }

    @Test
    void 缺题提交被拒绝且指出缺哪几题() {
        AssessmentService.RunView run = service.open("u-1", null, "phq9", null);
        service.answer(run.run().id(), "u-1", null, "q1", 3, null, null, null);

        IllegalArgumentException error = assertThrows(IllegalArgumentException.class,
                () -> service.submit(run.run().id(), "u-1", null));

        assertTrue(error.getMessage().contains("8 题没有作答"), error.getMessage());
        assertEquals(AssessmentRun.STATUS_PARTIAL, service.get(run.run().id(), "u-1", null).run().status(),
                "提交失败不该把状态改成已提交");
    }

    @Test
    void 第九题非零即标记安全但不改总分口径() {
        AssessmentService.RunView run = service.open("u-1", null, "phq9", null);
        for (int i = 1; i <= 9; i++) {
            service.answer(run.run().id(), "u-1", null, "q" + i, i == 9 ? 1 : 0, null, null, null);
        }

        AssessmentService.RunView submitted = service.submit(run.run().id(), "u-1", null);

        assertEquals(1, submitted.run().totalScore());
        assertEquals("minimal", submitted.run().bandCode());
        assertEquals(AssessmentRun.SAFETY_HOLD, submitted.run().safetyStatus());
        assertEquals("44260-8", submitted.run().safetyItem());
    }

    @Test
    void 别人的施测表现为不存在() {
        AssessmentService.RunView run = service.open("u-1", null, "phq9", null);

        assertThrows(NotFoundException.class, () -> service.get(run.run().id(), "u-2", null));
    }

    @Test
    void 提交之后不能再改答案() {
        AssessmentService.RunView run = service.open("u-1", null, "phq9", null);
        for (int i = 1; i <= 9; i++) {
            service.answer(run.run().id(), "u-1", null, "q" + i, 0, null, null, null);
        }
        service.submit(run.run().id(), "u-1", null);

        assertThrows(ConflictException.class,
                () -> service.answer(run.run().id(), "u-1", null, "q1", 3, null, null, null));
    }

    @Test
    void 同一题重复提交只留最后一条() {
        AssessmentService.RunView run = service.open("u-1", null, "phq9", null);
        service.answer(run.run().id(), "u-1", null, "q1", 1, null, null, null);
        AssessmentService.RunView after = service.answer(run.run().id(), "u-1", null, "q1", 3, null, null, null);

        assertEquals(1, after.answers().size());
        assertEquals(3, after.answers().get(0).ordinal());
    }

    @Test
    void 对话式作答的依据必须是用户原话的一部分() {
        AssessmentService.RunView run = service.open("u-1", null, "phq9", null);
        String raw = "差不多一半的日子都睡不好";

        assertThrows(IllegalArgumentException.class, () -> service.answer(run.run().id(), "u-1", null,
                "q3", 2, raw, "用户睡眠有问题", AssessmentAnswer.SOURCE_CONVERSATION));

        AssessmentService.RunView ok = service.answer(run.run().id(), "u-1", null,
                "q3", 2, raw, "差不多一半的日子", AssessmentAnswer.SOURCE_CONVERSATION);
        assertEquals("差不多一半的日子", ok.answers().get(0).evidenceSpan());
        assertEquals(AssessmentAnswer.SOURCE_CONVERSATION, ok.answers().get(0).source());
    }
}
