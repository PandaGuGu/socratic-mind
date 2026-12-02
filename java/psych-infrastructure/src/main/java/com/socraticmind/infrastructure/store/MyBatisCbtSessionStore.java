package com.socraticmind.infrastructure.store;

import com.fasterxml.jackson.core.type.TypeReference;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.socraticmind.infrastructure.mybatis.mapper.CbtMessageMapper;
import com.socraticmind.infrastructure.mybatis.mapper.CbtSessionMapper;
import com.socraticmind.infrastructure.mybatis.mapper.CbtTurnMapper;
import com.socraticmind.infrastructure.mybatis.row.CbtMessageRow;
import com.socraticmind.infrastructure.mybatis.row.CbtSessionRow;
import com.socraticmind.infrastructure.mybatis.row.CbtTurnRow;
import com.socraticmind.session.CbtMessage;
import com.socraticmind.session.CbtSession;
import com.socraticmind.session.CbtSessionStore;
import com.socraticmind.session.CbtStage;
import com.socraticmind.session.CbtTurnEvent;
import com.socraticmind.session.MoodPoint;
import org.springframework.boot.autoconfigure.condition.ConditionalOnExpression;
import org.springframework.stereotype.Component;
import org.springframework.transaction.annotation.Transactional;

import java.time.Instant;
import java.util.ArrayList;
import java.util.List;
import java.util.Optional;

/**
 * 会话存储的 MyBatis 实现（v0.9.2 起替代手写 JdbcTemplate 的版本）。
 *
 * 换掉 JDBC 的理由不是"想用框架"，而是三件事在 JDBC 版里靠人工纪律维持：
 * 1. 30 个字段的 UPDATE 与 INSERT 各写一遍参数，顺序错了只会在某个字段上静默串值；
 * 2. 分页的归属条件在 Java 里拼列名，读代码时无法一眼确认没有注入面；
 * 3. 消息与轨迹的批量插入各自手写 batchUpdate，事务边界靠注解，跨方法调用时容易失效。
 * 现在 SQL 全在 XML 里，列清单只写一次，参数名与属性名对应，编译期就能看出漏项。
 *
 * 行为与旧实现逐条对齐，尤其是这三条：
 * - 整轮覆盖写（先删消息/轨迹再重建），必须与主表更新同事务；
 * - 读库不能刷新 updatedAt（否则列表永远显示"刚刚"）；
 * - 未知会话返回 empty 而不是异常。
 */
@Component
@ConditionalOnExpression("'${psych.session.store:memory}' == 'mybatis' or '${psych.session.store:memory}' == 'jdbc'")
public class MyBatisCbtSessionStore implements CbtSessionStore {

    private static final ObjectMapper JSON = new ObjectMapper()
            .registerModule(new com.fasterxml.jackson.datatype.jsr310.JavaTimeModule());
    private static final TypeReference<List<String>> STRING_LIST = new TypeReference<>() {
    };
    private static final TypeReference<List<MoodPoint>> MOOD_LIST = new TypeReference<>() {
    };

    private final CbtSessionMapper sessions;
    private final CbtMessageMapper messages;
    private final CbtTurnMapper turns;

    public MyBatisCbtSessionStore(CbtSessionMapper sessions,
                                  CbtMessageMapper messages,
                                  CbtTurnMapper turns) {
        this.sessions = sessions;
        this.messages = messages;
        this.turns = turns;
    }

    @Override
    @Transactional
    public void save(CbtSession s) {
        CbtSessionRow row = writeRow(s);
        if (sessions.update(row) == 0) {
            sessions.insert(row);
        }
        replaceMessages(s);
        replaceTurns(s);
    }

    private void replaceMessages(CbtSession s) {
        messages.deleteBySession(s.id());
        List<CbtMessageRow> rows = new ArrayList<>();
        List<CbtMessage> history = s.history();
        for (int i = 0; i < history.size(); i++) {
            CbtMessage m = history.get(i);
            CbtMessageRow r = new CbtMessageRow();
            r.sessionId = s.id();
            r.seq = i + 1;
            r.role = m.role();
            r.stage = m.stage().name();
            r.content = m.content();
            r.at = m.at() == null ? Instant.now() : m.at();
            rows.add(r);
        }
        if (!rows.isEmpty()) messages.insertBatch(rows);
    }

    private void replaceTurns(CbtSession s) {
        turns.deleteBySession(s.id());
        List<CbtTurnRow> rows = new ArrayList<>();
        for (CbtTurnEvent e : s.trace()) {
            CbtTurnRow r = new CbtTurnRow();
            r.sessionId = s.id();
            r.turnNo = e.turnNo();
            r.action = e.action();
            r.stageFrom = e.stageFrom() == null ? null : e.stageFrom().name();
            r.stageTo = e.stageTo() == null ? null : e.stageTo().name();
            r.status = e.status();
            r.safetyRule = e.safetyRule();
            r.modelMode = e.modelMode();
            r.guardRule = e.guardRule();
            r.latencyMs = e.latencyMs();
            r.at = e.at() == null ? Instant.now() : e.at();
            rows.add(r);
        }
        if (!rows.isEmpty()) turns.insertBatch(rows);
    }

    @Override
    public Optional<CbtSession> find(String sessionId) {
        CbtSessionRow row = sessions.findById(sessionId);
        if (row == null) return Optional.empty();
        CbtSession s = read(row);
        // 先留住读库时的时间：下面的 addMessage/addEvent 会把 updatedAt 刷成 now，
        // 之后再从对象里"恢复"等于拿被改过的值恢复自己（回归锁见旧实现注释）。
        Instant createdAt = s.createdAt();
        Instant updatedAt = s.updatedAt();
        loadMessages(s);
        loadTurns(s);
        s.restoreTimes(createdAt, updatedAt);
        return Optional.of(s);
    }

    @Override
    public List<CbtSession> findByUser(String userId) {
        return loadAll(sessions.findIdsByUser(userId));
    }

    @Override
    public List<CbtSession> findVisible(String userId, String accountId) {
        return loadAll(sessions.findIdsVisible(userId, accountId));
    }

    @Override
    public List<CbtSession> findVisiblePage(String userId, String accountId,
                                            Instant beforeAt, String beforeId, int limit) {
        return loadAll(sessions.findIdsVisiblePage(userId, accountId, beforeAt, beforeId, limit));
    }

    @Override
    public List<CbtSession> findVisibleCbt(String userId, String accountId) {
        return loadAll(sessions.findIdsVisibleCbt(userId, accountId));
    }

    @Override
    public List<CbtSession> findVisibleCbtPage(String userId, String accountId,
                                               Instant beforeAt, String beforeId, int limit) {
        return loadAll(sessions.findIdsVisibleCbtPage(userId, accountId, beforeAt, beforeId, limit));
    }

    @Override
    public int countClaimable(String userId) {
        return userId == null ? 0 : sessions.countClaimable(userId);
    }

    @Override
    public int claim(String userId, String accountId) {
        if (userId == null || accountId == null) return 0;
        return sessions.claim(userId, accountId);
    }

    @Override
    public int releaseAccount(String accountId) {
        return accountId == null ? 0 : sessions.releaseAccount(accountId);
    }

    private List<CbtSession> loadAll(List<String> ids) {
        List<CbtSession> out = new ArrayList<>(ids.size());
        for (String id : ids) {
            find(id).ifPresent(out::add);
        }
        return out;
    }

    private void loadMessages(CbtSession s) {
        for (CbtMessageRow r : messages.findBySession(s.id())) {
            s.addMessage(new CbtMessage(r.role, CbtStage.valueOf(r.stage), r.content, r.at));
        }
    }

    private void loadTurns(CbtSession s) {
        for (CbtTurnRow r : turns.findBySession(s.id())) {
            s.addEvent(new CbtTurnEvent(r.turnNo, r.action, stage(r.stageFrom), stage(r.stageTo),
                    r.status, r.safetyRule, r.modelMode, r.guardRule, r.latencyMs, r.at));
        }
    }

    private static CbtStage stage(String name) {
        return name == null || name.isBlank() ? null : CbtStage.valueOf(name);
    }

    private static CbtSessionRow writeRow(CbtSession s) {
        CbtSessionRow r = new CbtSessionRow();
        r.id = s.id();
        r.threadId = s.threadId();
        r.userId = s.userId();
        r.accountId = s.accountId();
        r.stage = s.stage().name();
        r.awaitingUser = s.awaitingUser();
        r.safetyStatus = s.safetyStatus();
        r.safetyReason = s.safetyReason();
        r.targetProblem = s.targetProblem();
        r.situation = s.situation();
        r.automaticThought = s.automaticThought();
        r.emotions = json(s.emotions());
        r.evidenceFor = json(s.evidenceFor());
        r.evidenceAgainst = json(s.evidenceAgainst());
        r.candidateThought = s.candidateThought();
        r.userConfirmedThought = s.userConfirmedThought();
        r.interventionType = s.interventionType();
        r.actionPlan = s.actionPlan();
        r.actionResult = s.actionResult();
        r.summary = s.summary();
        r.pendingQuestion = s.pendingQuestion();
        r.moodPoints = json(s.moodPoints());
        r.distortions = json(s.distortions());
        r.contactName = s.contactName();
        r.contactPhone = s.contactPhone();
        r.contactRelation = s.contactRelation();
        r.contactConsentAt = s.contactConsentAt();
        r.safetyAckAt = s.safetyAckAt();
        r.safetyAckBy = s.safetyAckBy();
        r.createdAt = s.createdAt();
        r.updatedAt = s.updatedAt();
        return r;
    }

    private static CbtSession read(CbtSessionRow r) {
        CbtSession s = new CbtSession(r.id, r.threadId, r.userId);
        s.setAccountId(r.accountId);
        s.setStage(CbtStage.valueOf(r.stage));
        s.setAwaitingUser(r.awaitingUser);
        s.setSafetyStatus(r.safetyStatus);
        s.setSafetyReason(r.safetyReason);
        s.setTargetProblem(r.targetProblem);
        s.setSituation(r.situation);
        s.setAutomaticThought(r.automaticThought);
        s.emotions().addAll(list(r.emotions));
        s.evidenceFor().addAll(list(r.evidenceFor));
        s.evidenceAgainst().addAll(list(r.evidenceAgainst));
        s.setCandidateThought(r.candidateThought);
        s.setUserConfirmedThought(r.userConfirmedThought);
        s.setInterventionType(r.interventionType);
        s.setActionPlan(r.actionPlan);
        s.setActionResult(r.actionResult);
        s.setSummary(r.summary);
        s.setPendingQuestion(r.pendingQuestion);
        s.restoreMood(moods(r.moodPoints));
        s.addDistortions(list(r.distortions));
        s.setContact(r.contactName, r.contactPhone, r.contactRelation);
        s.restoreContactConsent(r.contactConsentAt);
        s.restoreAck(r.safetyAckAt, r.safetyAckBy);
        s.restoreTimes(r.createdAt, r.updatedAt);
        return s;
    }

    private static String json(Object value) {
        try {
            return JSON.writeValueAsString(value);
        } catch (Exception e) {
            throw new IllegalStateException("序列化会话字段失败", e);
        }
    }

    private static List<String> list(String json) {
        if (json == null || json.isBlank()) return List.of();
        try {
            return JSON.readValue(json, STRING_LIST);
        } catch (Exception e) {
            return List.of();
        }
    }

    private static List<MoodPoint> moods(String json) {
        if (json == null || json.isBlank()) return List.of();
        try {
            return JSON.readValue(json, MOOD_LIST);
        } catch (Exception e) {
            return List.of();
        }
    }
}
