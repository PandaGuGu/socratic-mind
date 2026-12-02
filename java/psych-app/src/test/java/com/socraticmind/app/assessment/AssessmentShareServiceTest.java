package com.socraticmind.app.assessment;

import com.socraticmind.infrastructure.store.InMemoryAssessmentShareStore;
import org.junit.jupiter.api.Test;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * 报告分享的三条硬规则：只能打开一次、过期打不开、本人能撤回。
 *
 * <p>这三条与对话分享完全一致，不因为对象换成量表就放宽——
 * "只能看一次"如果只是文案，那分享出去的东西就是永久的。
 */
class AssessmentShareServiceTest {

    private final AssessmentShareService service =
            new AssessmentShareService(new InMemoryAssessmentShareStore());

    @Test
    void 链接只能打开一次() {
        var created = service.create("ar_1", "u-1", 24);

        assertTrue(service.open(created.token()).isPresent());
        assertTrue(service.open(created.token()).isEmpty(), "同一 token 第二次必须打不开");
    }

    @Test
    void 撤回之后打不开() {
        var created = service.create("ar_2", "u-1", 24);
        assertEquals(1, service.revoke("ar_2", "u-1"));

        assertTrue(service.open(created.token()).isEmpty());
    }

    @Test
    void 有效期下限是一小时而不是零() {
        var created = service.create("ar_3", "u-1", 0);

        assertTrue(created.expiresAt().isAfter(java.time.Instant.now().plusSeconds(59 * 60)),
                "ttlHours=0 应被抬到 1 小时，而不是生成一条立刻失效的链接");
        assertTrue(service.open(created.token()).isPresent());
    }
}
