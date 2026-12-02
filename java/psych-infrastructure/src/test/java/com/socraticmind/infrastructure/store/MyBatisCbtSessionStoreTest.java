package com.socraticmind.infrastructure.store;

import com.socraticmind.session.CbtMessage;
import com.socraticmind.session.CbtSession;
import com.socraticmind.session.CbtStage;
import com.socraticmind.session.CbtTurnEvent;
import org.junit.jupiter.api.Test;
import org.springframework.jdbc.core.JdbcTemplate;

import javax.sql.DataSource;
import java.time.Instant;
import java.util.List;
import java.util.Optional;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * MyBatis 会话存储的验收：写进去、换一个 store 实例读出来，东西必须一模一样。
 *
 * 与旧 JDBC 版逐条对齐（这批用例就是当年的回归锁），另加"授权时间"的往返：
 * 它决定危机时能不能自动通知联系人，读丢了等于悄悄撤销了用户的授权。
 */
class MyBatisCbtSessionStoreTest {

    private DataSource db() {
        return MyBatisTestSupport.dataSource("cbt");
    }

    private CbtSession session() {
        CbtSession s = new CbtSession("cbt_test1", "thread_1", "u-1");
        s.setStage(CbtStage.COGNITIVE_REVIEW);
        s.setTargetProblem("下周组会要汇报");
        s.setSituation("周一上午，会议室");
        s.setAutomaticThought("我肯定会搞砸");
        s.evidenceAgainst().add("前三次有两次其实还行");
        s.setCandidateThought("「我肯定会搞砸」是一个预测，不是事实");
        s.setAwaitingUser(false);
        s.addMessage(CbtMessage.user(CbtStage.PROBLEM_IDENTIFICATION, "下周组会要汇报"));
        s.addMessage(CbtMessage.assistant(CbtStage.COGNITIVE_EXTRACTION, "那一刻第一句话是什么？"));
        s.addEvent(new CbtTurnEvent(1, "start", null, CbtStage.PROBLEM_IDENTIFICATION,
                "awaiting_user", null, "none", null, 3, Instant.now()));
        s.addEvent(new CbtTurnEvent(2, "answer", CbtStage.PROBLEM_IDENTIFICATION, CbtStage.COGNITIVE_EXTRACTION,
                "awaiting_user", null, "none", null, 5, Instant.now()));
        return s;
    }

    @Test
    void survivesANewStoreInstance() {
        DataSource ds = db();
        MyBatisTestSupport.sessionStore(ds).save(session());

        Optional<CbtSession> loaded = MyBatisTestSupport.sessionStore(ds).find("cbt_test1");

        assertTrue(loaded.isPresent());
        CbtSession s = loaded.get();
        assertEquals(CbtStage.COGNITIVE_REVIEW, s.stage());
        assertEquals("下周组会要汇报", s.targetProblem());
        assertEquals("我肯定会搞砸", s.automaticThought());
        assertEquals("「我肯定会搞砸」是一个预测，不是事实", s.candidateThought());
        assertEquals(List.of("前三次有两次其实还行"), s.evidenceAgainst());
        assertEquals(2, s.history().size());
        assertEquals("那一刻第一句话是什么？", s.history().get(1).content());
        assertEquals(2, s.trace().size());
        assertEquals(CbtStage.COGNITIVE_EXTRACTION, s.trace().get(1).stageTo());
    }

    @Test
    void keepsOriginalTimestamps() {
        DataSource ds = db();
        CbtSession original = session();
        original.restoreTimes(Instant.parse("2026-11-01T09:00:00Z"), Instant.parse("2026-11-01T09:30:00Z"));
        MyBatisTestSupport.sessionStore(ds).save(original);

        CbtSession loaded = MyBatisTestSupport.sessionStore(ds).find("cbt_test1").orElseThrow();
        assertEquals(Instant.parse("2026-11-01T09:00:00Z"), loaded.createdAt(),
                "读出来的会话不能看起来像刚创建的，否则列表排序与日志全乱");
        assertEquals(Instant.parse("2026-11-01T09:30:00Z"), loaded.updatedAt());
    }

    @Test
    void savingTwiceDoesNotDuplicateMessagesOrTurns() {
        DataSource ds = db();
        MyBatisCbtSessionStore store = MyBatisTestSupport.sessionStore(ds);
        CbtSession s = session();
        store.save(s);
        s.addMessage(CbtMessage.user(CbtStage.COGNITIVE_REVIEW, "前三次有两次其实还行"));
        s.addEvent(new CbtTurnEvent(3, "answer", CbtStage.COGNITIVE_EXTRACTION, CbtStage.COGNITIVE_REVIEW,
                "awaiting_user", null, "template", "novelty", 7, Instant.now()));
        store.save(s);

        assertEquals(s.history().size(), store.find("cbt_test1").orElseThrow().history().size());
        assertEquals(3, store.find("cbt_test1").orElseThrow().trace().size());
        JdbcTemplate jdbc = MyBatisTestSupport.jdbc(ds);
        assertEquals(3, jdbc.queryForObject("SELECT COUNT(*) FROM cbt_message WHERE session_id = ?",
                Integer.class, "cbt_test1"));
        assertEquals(3, jdbc.queryForObject("SELECT COUNT(*) FROM cbt_turn WHERE session_id = ?",
                Integer.class, "cbt_test1"));
    }

    @Test
    void findByUserIsNewestFirst() {
        DataSource ds = db();
        MyBatisCbtSessionStore store = MyBatisTestSupport.sessionStore(ds);

        CbtSession older = new CbtSession("cbt_old", "t1", "u-2");
        older.restoreTimes(Instant.parse("2026-11-01T09:00:00Z"), Instant.parse("2026-11-01T09:00:00Z"));
        CbtSession newer = new CbtSession("cbt_new", "t2", "u-2");
        newer.restoreTimes(Instant.parse("2026-11-05T09:00:00Z"), Instant.parse("2026-11-05T09:00:00Z"));
        store.save(older);
        store.save(newer);

        List<CbtSession> rows = store.findByUser("u-2");
        assertEquals(2, rows.size());
        assertEquals("cbt_new", rows.get(0).id());
    }

    @Test
    void unknownSessionIsEmptyNotAnError() {
        assertTrue(MyBatisTestSupport.sessionStore(db()).find("cbt_missing").isEmpty());
    }

    @Test
    void nullableFieldsStayNull() {
        DataSource ds = db();
        CbtSession s = new CbtSession("cbt_bare", "t", "u-3");
        MyBatisTestSupport.sessionStore(ds).save(s);

        CbtSession loaded = MyBatisTestSupport.sessionStore(ds).find("cbt_bare").orElseThrow();
        assertNull(loaded.userConfirmedThought(), "没确认过就必须是 null，不能变成空字符串");
        assertNull(loaded.interventionType());
        assertTrue(loaded.history().isEmpty());
        assertNull(loaded.contactConsentAt(), "没授权就不能凭空长出一个授权时间");
    }

    /** 情绪序列带 Instant，必须能落库再读回来；联系人授权也必须往返。 */
    @Test
    void moodContactConsentAndDistortionsSurvive() {
        DataSource ds = db();
        CbtSession s = new CbtSession("cbt_mood", "t", "u-4");
        s.addMood(3, 1);
        s.addMood(7, 3);
        s.setContact("小周", "13800001111", "室友");
        s.setContactConsent(Instant.parse("2026-12-01T10:00:00Z"));
        s.addDistortions(List.of("灾难化", "以偏概全"));
        s.setSafetyStatus("hold");
        s.ackSafety("tester");
        MyBatisTestSupport.sessionStore(ds).save(s);

        CbtSession loaded = MyBatisTestSupport.sessionStore(ds).find("cbt_mood").orElseThrow();
        assertEquals(2, loaded.moodPoints().size());
        assertEquals(3, loaded.moodPoints().get(0).score());
        assertEquals(7, loaded.moodPoints().get(1).score());
        assertEquals("小周", loaded.contactName());
        assertEquals("13800001111", loaded.contactPhone());
        assertEquals("室友", loaded.contactRelation());
        assertEquals(Instant.parse("2026-12-01T10:00:00Z"), loaded.contactConsentAt());
        assertTrue(loaded.contactNotifiable());
        assertEquals(List.of("灾难化", "以偏概全"), loaded.distortions());
        assertEquals("tester", loaded.safetyAckBy());
    }

    @Test
    void accountIdDecidesVisibility() {
        DataSource ds = db();
        MyBatisCbtSessionStore store = MyBatisTestSupport.sessionStore(ds);

        CbtSession claimed = new CbtSession("cbt_claimed", "t1", "u-5");
        claimed.setAccountId("acc_1");
        CbtSession plain = new CbtSession("cbt_plain", "t2", "u-6");
        store.save(claimed);
        store.save(plain);

        assertEquals("acc_1", store.find("cbt_claimed").orElseThrow().accountId());
        assertEquals(1, store.findVisible("u-5", null).size(), "设备令牌只看设备名下的");
        assertEquals(1, store.findVisible("u-9", "acc_1").size(), "账号令牌看账号名下的");
        assertEquals("cbt_claimed", store.findVisible("u-9", "acc_1").get(0).id());
        assertTrue(store.findVisible("u-5", "acc_other").isEmpty(), "账号令牌不继承设备归属");
        assertTrue(store.findVisible("u-9", "acc_missing").isEmpty());
    }

    @Test
    void claimOnlyTouchesUnclaimedSessions() {
        DataSource ds = db();
        MyBatisCbtSessionStore store = MyBatisTestSupport.sessionStore(ds);
        store.save(new CbtSession("cbt_x", "t", "u-7"));
        store.save(new CbtSession("cbt_y", "t", "u-7"));

        assertEquals(2, store.countClaimable("u-7"));
        assertEquals(2, store.claim("u-7", "acc_2"));
        assertEquals(0, store.claim("u-7", "acc_3"), "已认领的会话不会被第二个账号接手");
        assertEquals("acc_2", store.find("cbt_x").orElseThrow().accountId());
        assertEquals(2, store.releaseAccount("acc_2"));
        assertEquals(2, store.countClaimable("u-7"), "释放只是把钥匙还回去，记录仍可再次认领");
    }

    /** 回归锁：读一次不能改写"最后活动时间"。 */
    @Test
    void readingDoesNotBumpUpdatedAt() throws Exception {
        DataSource ds = db();
        MyBatisCbtSessionStore store = MyBatisTestSupport.sessionStore(ds);
        store.save(session());

        Instant first = store.find("cbt_test1").orElseThrow().updatedAt();
        Thread.sleep(30);
        Instant second = store.find("cbt_test1").orElseThrow().updatedAt();

        assertEquals(first, second, "读一次会话不该把自己的最后活动时间往前推");
    }

    /** 门外会话不进房间列表；"先过滤再截断"的顺序在这里最容易写反。 */
    @Test
    void freeSessionsAreExcludedFromTheCbtList() {
        DataSource ds = db();
        MyBatisCbtSessionStore store = MyBatisTestSupport.sessionStore(ds);

        CbtSession cbt = new CbtSession("cbt_a", "t1", "u-8");
        cbt.setStage(CbtStage.PROBLEM_IDENTIFICATION);
        CbtSession free = new CbtSession("free_a", "t2", "u-8");
        free.setStage(CbtStage.FREE);
        store.save(cbt);
        store.save(free);

        assertEquals(2, store.findVisible("u-8", null).size(), "存储层本身两个都看得到");
        assertEquals(List.of("cbt_a"),
                store.findVisibleCbt("u-8", null).stream().map(CbtSession::id).toList());
        assertEquals(1, store.findVisibleCbtPage("u-8", null, null, null, 10).size(),
                "分页也要先过滤：否则一页里混进门外的会话，页数就对不上");
    }

    /** 游标翻页：同一毫秒建的两轮不能漏。 */
    @Test
    void cursorPagingWalksPastEqualTimestamps() {
        DataSource ds = db();
        MyBatisCbtSessionStore store = MyBatisTestSupport.sessionStore(ds);
        Instant at = Instant.parse("2026-11-01T09:00:00Z");
        for (String id : List.of("cbt_p1", "cbt_p2", "cbt_p3")) {
            CbtSession s = new CbtSession(id, "t", "u-page");
            s.restoreTimes(at, at);
            store.save(s);
        }

        List<CbtSession> first = store.findVisibleCbtPage("u-page", null, null, null, 2);
        assertEquals(2, first.size());
        CbtSession cursor = first.get(first.size() - 1);
        List<CbtSession> second = store.findVisibleCbtPage("u-page", null,
                cursor.createdAt(), cursor.id(), 2);
        assertEquals(1, second.size());
        assertEquals("cbt_p1", second.get(0).id());
    }
}
