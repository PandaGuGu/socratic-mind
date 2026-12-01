package com.socraticmind.agent.config;

import com.fasterxml.jackson.databind.ObjectMapper;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

import java.nio.file.Path;
import java.util.List;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * 运行参数：改得动、改不坏、退得回。
 *
 * 这里的"改不坏"是范围校验——数值没有语义对错，但 0 条/分钟和 10 万字上限都是事故。
 */
class RuntimeLimitsStoreTest {

    @TempDir
    Path dir;

    private RuntimeLimitsStore store() {
        return new RuntimeLimitsStore(
                dir.resolve("limits.json").toString(),
                dir.resolve("history").toString(),
                new ObjectMapper());
    }


    /** 只关心这三个数，其余频率项取默认值（新增项不该让每个用例都改一遍）。 */
    private static RuntimeLimits limits(String actor, int maxChars, int perMinute, int sessionsPerHour) {
        RuntimeLimits d = RuntimeLimits.defaults();
        return new RuntimeLimits(0, null, actor, maxChars, perMinute, sessionsPerHour,
                d.registerPerHour(), d.loginPerMinute(), d.exportPerMinute(),
                d.freePerMinute(), d.asrPerMinute(), d.knowledgePerMinute());
    }

    @Test
    void savesValidValuesAndRejectsAbsurdOnes() {
        RuntimeLimitsStore store = store();
        assertEquals(2000, store.get().maxMessageChars());

        RuntimeLimits saved = store.save(limits("test", 800, 30, 10), "ops");
        assertEquals(2, saved.version());
        assertEquals(800, store.get().maxMessageChars());

        IllegalArgumentException zero = assertThrows(IllegalArgumentException.class,
                () -> store.save(limits("test", 800, 0, 10), "ops"));
        assertTrue(zero.getMessage().contains("每分钟"), zero.getMessage());

        IllegalArgumentException huge = assertThrows(IllegalArgumentException.class,
                () -> store.save(limits("test", 999999, 30, 10), "ops"));
        assertTrue(huge.getMessage().contains("上限"), huge.getMessage());

        assertEquals(2, store.get().version(), "被拒的保存不能推进版本");
    }

    @Test
    void rollbackRestoresPreviousNumbers() {
        RuntimeLimitsStore store = store();
        store.save(limits("a", 800, 30, 10), "a");
        store.save(limits("b", 1200, 20, 5), "b");

        assertEquals(List.of(3, 2), store.history());
        RuntimeLimits rolled = store.rollback(2, "c");
        assertEquals(800, rolled.maxMessageChars());
        assertEquals(4, rolled.version());
    }

    /**
     * 旧版文件（只有三个字段）不能被当作"全 0"拒掉。
     *
     * 新增频率项之后，升级上来的人手里就是这种文件。整份校验失败会退回内置默认值，
     * 等于把运维调过的数一起丢掉，而且只在日志里留一行——升级即静默回滚，最坏的一种。
     */
    @Test
    void oldFileIsCompletedInsteadOfRejected() throws Exception {
        Path file = dir.resolve("limits.json");
        java.nio.file.Files.writeString(file, """
                {"version":7,"updatedAt":"2026-11-20T00:00:00Z","updatedBy":"ops",
                 "maxMessageChars":1500,"messagesPerMinute":40,"newSessionsPerHour":12}
                """);

        RuntimeLimitsStore store = store();
        RuntimeLimits loaded = store.get();

        assertEquals(1500, loaded.maxMessageChars(), "旧文件里的值必须保留");
        assertEquals(40, loaded.messagesPerMinute());
        assertEquals(RuntimeLimits.defaults().freePerMinute(), loaded.freePerMinute(),
                "缺的项按默认值补齐，而不是 0");
        assertTrue(loaded.freePerMinute() > 0);
    }
}
