package com.socraticmind.infrastructure.store;

import com.fasterxml.jackson.databind.ObjectMapper;
import com.socraticmind.common.assessment.AssessmentAnswer;
import com.socraticmind.common.assessment.AssessmentRun;
import com.socraticmind.common.assessment.Instrument;
import org.junit.jupiter.api.Test;
import org.springframework.core.io.ClassPathResource;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.jdbc.datasource.DriverManagerDataSource;
import org.springframework.jdbc.datasource.init.ResourceDatabasePopulator;

import java.time.Instant;
import java.util.List;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * 施测持久化的验收：换一个 store 实例读出来，量表、状态、逐题作答都要一模一样。
 *
 * <p>重点验证三件事：JSON 快照能整份读回、同一 {@code linkId} 是覆盖不是追加、
 * 以及 {@code ORDER BY ... LIMIT ?} 这份 SQL 在 H2 的 PostgreSQL 模式下确实能跑
 * （生产是 PostgreSQL，但"有没有写错方言"不该等到部署才知道）。
 */
class JdbcAssessmentStoreTest {

    private final ObjectMapper mapper = new ObjectMapper();

    private JdbcAssessmentStore store() {
        DriverManagerDataSource ds = new DriverManagerDataSource(
                "jdbc:h2:mem:assessment" + System.nanoTime()
                        + ";MODE=PostgreSQL;DATABASE_TO_LOWER=TRUE;DB_CLOSE_DELAY=-1",
                "sa", "");
        ds.setDriverClassName("org.h2.Driver");
        new ResourceDatabasePopulator(new ClassPathResource("db/schema-cbt.sql")).execute(ds);
        return new JdbcAssessmentStore(new JdbcTemplate(ds), mapper);
    }

    private Instrument instrument() {
        return new Instrument("phq9", "1", "zh-CN", "患者健康问卷-9", "Kroenke 2001",
                List.of(new Instrument.AnswerOption("LA6568-5", "完全不会", 0),
                        new Instrument.AnswerOption("LA6571-9", "几乎每天", 3)),
                List.of(new Instrument.Item("q9", "44260-8", "有不如死掉或用某种方式伤害自己的念头",
                        true, true, false, "hold")),
                new Instrument.Scoring("sum", "44261-6"),
                List.of(new Instrument.Band("severe", "重度", 3, "Kroenke 2001")));
    }

    private AssessmentRun run(String id) {
        Instant now = Instant.now();
        return new AssessmentRun(id, "phq9", "1", "u-1", null, AssessmentRun.PURPOSE_PRE,
                AssessmentRun.STATUS_OPEN, null, null, null, null, now, null, now.plusSeconds(3600));
    }

    @Test
    void 量表快照能整份读回且同版本不覆盖() {
        JdbcAssessmentStore store = store();
        store.publishInstrument(instrument(), Instant.now());

        Instrument loaded = store.instrument("phq9", "1").orElseThrow();
        assertEquals("44260-8", loaded.safetyItems().get(0).itemCode());
        assertEquals(3, loaded.maxTotal());
        assertEquals(1, store.instruments().size());

        // 同一版本再发一次：按接口约定由调用方先查，这里验证"写下去也不会产生第二行"。
        store.publishInstrument(instrument(), Instant.now());
        assertEquals(1, store.instruments().size());
    }

    @Test
    void 施测状态与分数提交后读回一致() {
        JdbcAssessmentStore store = store();
        store.publishInstrument(instrument(), Instant.now());
        store.createRun(run("ar_1"));

        AssessmentRun submitted = new AssessmentRun("ar_1", "phq9", "1", "u-1", null,
                AssessmentRun.PURPOSE_PRE, AssessmentRun.STATUS_SUBMITTED, 1, "minimal",
                AssessmentRun.SAFETY_HOLD, "44260-8", Instant.now(), Instant.now(), Instant.now());
        store.updateRun(submitted);

        AssessmentRun loaded = store.findRun("ar_1").orElseThrow();
        assertEquals(AssessmentRun.STATUS_SUBMITTED, loaded.status());
        assertEquals(1, loaded.totalScore());
        assertEquals("44260-8", loaded.safetyItem());
        assertTrue(loaded.submitted());
        assertEquals(1, store.runsByOwner("u-1", 10).size());
        assertEquals(0, store.runsByOwner("u-2", 10).size());
    }

    @Test
    void 同一道题重复作答是覆盖不是追加() {
        JdbcAssessmentStore store = store();
        store.createRun(run("ar_2"));
        Instant now = Instant.now();

        store.saveAnswer(new AssessmentAnswer("ar_2", "q9", "44260-8", 1, null, null,
                AssessmentAnswer.SOURCE_MANUAL, now));
        store.saveAnswer(new AssessmentAnswer("ar_2", "q9", "44260-8", 3, null, null,
                AssessmentAnswer.SOURCE_MANUAL, now));

        List<AssessmentAnswer> answers = store.answers("ar_2");
        assertEquals(1, answers.size());
        assertEquals(3, answers.get(0).ordinal());
    }

    @Test
    void 损坏的快照按不可读处理而不是抛异常() {
        DriverManagerDataSource ds = new DriverManagerDataSource(
                "jdbc:h2:mem:assessmentBroken" + System.nanoTime()
                        + ";MODE=PostgreSQL;DATABASE_TO_LOWER=TRUE;DB_CLOSE_DELAY=-1",
                "sa", "");
        ds.setDriverClassName("org.h2.Driver");
        new ResourceDatabasePopulator(new ClassPathResource("db/schema-cbt.sql")).execute(ds);
        JdbcTemplate jdbc = new JdbcTemplate(ds);
        jdbc.update("""
                INSERT INTO assessment_instrument
                  (code, version, locale, title, item_count, max_total, snapshot, published_at)
                VALUES ('broken','1','zh-CN','坏掉的量表',1,1,'{not json',CURRENT_TIMESTAMP)
                """);

        JdbcAssessmentStore store = new JdbcAssessmentStore(jdbc, mapper);

        assertTrue(store.instrument("broken", "1").isEmpty());
        assertFalse(store.instruments().stream().anyMatch(i -> i.code().equals("broken")));
    }
}
