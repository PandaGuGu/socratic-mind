package com.socraticmind.app.assessment;

import com.fasterxml.jackson.databind.ObjectMapper;
import com.socraticmind.common.port.AssessmentStore;
import com.socraticmind.infrastructure.store.InMemoryAssessmentStore;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

import java.nio.file.Files;
import java.nio.file.Path;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * 后台编辑量表：改内容 = 出新版本，且必须等签字。
 *
 * <p>三条被这个测试锁住的事实：版本由服务端算、老版本不被覆盖、
 * 校验不过连草稿都不落盘。
 */
class InstrumentDraftTest {

    @TempDir
    Path dir;

    private InstrumentCatalog catalog() {
        AssessmentStore store = new InMemoryAssessmentStore();
        InstrumentCatalog catalog = new InstrumentCatalog(dir.toString(), false, store, new ObjectMapper());
        catalog.reload();
        return catalog;
    }

    @Test
    void 保存生成新版本且不覆盖旧版本() {
        InstrumentCatalog catalog = catalog();
        String json = catalog.draftJson("phq9").replace("患者健康问卷-9（PHQ-9）", "患者健康问卷-9（修订）");

        InstrumentCatalog.Candidate saved = catalog.saveDraft(json, "运营");

        assertEquals("2", saved.version(), "版本号由服务端递增，客户端说了不算");
        assertFalse(saved.published(), "保存不发布");
        assertTrue(saved.pending());
        assertTrue(Files.exists(dir.resolve("phq9-2.json")));
        assertEquals(0, catalog.list().size(), "没有签字，任何版本都不该出现在已发布列表里");
        assertTrue(catalog.draftJson("phq9").contains("修订"), "编辑器下次打开应该是最新版本");

        // 签字之后，发布的是 v2，v1 仍留在目录里但没有签字。
        catalog.review("phq9", "2", "approve", "审阅者", "核对题干与阈值");
        assertEquals("2", catalog.list().get(0).version());
    }

    @Test
    void 校验不过不落文件() {
        InstrumentCatalog catalog = catalog();
        // Jackson 的 pretty printer 会在冒号前留一个空格，替换要按实际输出写。
        String broken = catalog.draftJson("phq9").replaceAll("\"max\"\\s*:\\s*27", "\"max\" : 26");

        IllegalArgumentException error = assertThrows(IllegalArgumentException.class,
                () -> catalog.saveDraft(broken, "运营"));

        assertTrue(error.getMessage().contains("理论最高分"), error.getMessage());
        assertFalse(Files.exists(dir.resolve("phq9-2.json")), "校验不过不能留下半成品");
    }

    @Test
    void 服务端忽略请求里的版本号() {
        InstrumentCatalog catalog = catalog();
        String json = catalog.draftJson("phq9").replaceAll("\"version\"\\s*:\\s*\"1\"", "\"version\" : \"99\"");

        InstrumentCatalog.Candidate saved = catalog.saveDraft(json, "运营");

        assertEquals("2", saved.version(), "请求里的 version 只是文本，不能决定新版本号");
    }
}
