package com.socraticmind.infrastructure.store;

import com.fasterxml.jackson.databind.ObjectMapper;
import com.socraticmind.common.assessment.AssessmentAnswer;
import com.socraticmind.common.assessment.AssessmentRun;
import com.socraticmind.common.assessment.Instrument;
import com.socraticmind.common.assessment.InstrumentReview;
import com.socraticmind.common.port.AssessmentStore;
import org.springframework.boot.autoconfigure.condition.ConditionalOnProperty;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.stereotype.Component;

import java.sql.ResultSet;
import java.sql.Timestamp;
import java.time.Instant;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;

/**
 * 施测的 JDBC 实现。DDL 见 {@code db/schema-cbt.sql} 的 assessment_*。
 *
 * <p>量表以 JSON 快照整份入库，读的时候直接反序列化回 {@link Instrument}：
 * 这样"配置改坏了"只影响下一次发布，不会让历史报告打不开。
 *
 * <p>两次 upsert 都写成 "先 UPDATE，0 行再 INSERT" 而不是 {@code ON CONFLICT}：
 * H2（PG 模式）与 PostgreSQL 对 {@code MERGE} / {@code ON CONFLICT} 的语法不同，
 * 而这两条路径都很短，用两句话换"一份 SQL 两个库都能跑"是划算的。
 */
@Component
@ConditionalOnProperty(name = "psych.db.enabled", havingValue = "true")
public class JdbcAssessmentStore implements AssessmentStore {

    private final JdbcTemplate jdbc;
    private final ObjectMapper mapper;

    public JdbcAssessmentStore(JdbcTemplate jdbc, ObjectMapper mapper) {
        this.jdbc = jdbc;
        this.mapper = mapper;
    }

    @Override
    public void publishInstrument(Instrument instrument, Instant at) {
        String snapshot;
        try {
            snapshot = mapper.writeValueAsString(instrument);
        } catch (Exception e) {
            throw new IllegalStateException("量表快照序列化失败：" + instrument.code(), e);
        }
        int updated = jdbc.update("""
                UPDATE assessment_instrument
                   SET locale = ?, title = ?, item_count = ?, max_total = ?, snapshot = ?, published_at = ?
                 WHERE code = ? AND version = ?
                """, instrument.locale(), instrument.title(), instrument.items().size(),
                instrument.maxTotal(), snapshot, Timestamp.from(at),
                instrument.code(), instrument.version());
        if (updated > 0) return;

        jdbc.update("""
                INSERT INTO assessment_instrument
                  (code, version, locale, title, item_count, max_total, snapshot, published_at)
                VALUES (?,?,?,?,?,?,?,?)
                """, instrument.code(), instrument.version(), instrument.locale(), instrument.title(),
                instrument.items().size(), instrument.maxTotal(), snapshot, Timestamp.from(at));
    }

    @Override
    public Optional<Instrument> instrument(String code, String version) {
        List<String> rows = jdbc.query("""
                SELECT snapshot FROM assessment_instrument WHERE code = ? AND version = ?
                """, (rs, i) -> rs.getString("snapshot"), code, version);
        return rows.stream().findFirst().flatMap(this::parse);
    }

    @Override
    public List<Instrument> instruments() {
        List<Instrument> all = jdbc.query("SELECT snapshot FROM assessment_instrument",
                (rs, i) -> parse(rs.getString("snapshot")))
                .stream().flatMap(Optional::stream).toList();
        Map<String, Instrument> latest = new LinkedHashMap<>();
        for (Instrument candidate : all) {
            latest.merge(candidate.code(), candidate,
                    (a, b) -> InMemoryAssessmentStore.compareVersion(a.version(), b.version()) >= 0 ? a : b);
        }
        return List.copyOf(latest.values());
    }

    @Override
    public void createRun(AssessmentRun run) {
        jdbc.update("""
                INSERT INTO assessment_run (id, instrument_code, instrument_version, owner_id, account_id,
                  purpose, status, total_score, band_code, safety_status, safety_item,
                  started_at, submitted_at, expires_at)
                VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)
                """, run.id(), run.instrumentCode(), run.instrumentVersion(), run.ownerId(), run.accountId(),
                run.purpose(), run.status(), run.totalScore(), run.bandCode(), run.safetyStatus(),
                run.safetyItem(), Timestamp.from(run.startedAt()),
                at(run.submittedAt()), at(run.expiresAt()));
    }

    @Override
    public void updateRun(AssessmentRun run) {
        jdbc.update("""
                UPDATE assessment_run
                   SET status = ?, total_score = ?, band_code = ?, safety_status = ?, safety_item = ?,
                       submitted_at = ?
                 WHERE id = ?
                """, run.status(), run.totalScore(), run.bandCode(), run.safetyStatus(), run.safetyItem(),
                at(run.submittedAt()), run.id());
    }

    @Override
    public Optional<AssessmentRun> findRun(String id) {
        List<AssessmentRun> rows = jdbc.query("SELECT * FROM assessment_run WHERE id = ?",
                (rs, i) -> readRun(rs), id);
        return rows.stream().findFirst();
    }

    @Override
    public void saveAnswer(AssessmentAnswer answer) {
        int updated = jdbc.update("""
                UPDATE assessment_answer
                   SET item_code = ?, ordinal = ?, raw_answer = ?, evidence_span = ?, source = ?, answered_at = ?
                 WHERE run_id = ? AND link_id = ?
                """, answer.itemCode(), answer.ordinal(), answer.rawAnswer(), answer.evidenceSpan(),
                answer.source(), Timestamp.from(answer.answeredAt()), answer.runId(), answer.linkId());
        if (updated > 0) return;

        jdbc.update("""
                INSERT INTO assessment_answer
                  (run_id, link_id, item_code, ordinal, raw_answer, evidence_span, source, answered_at)
                VALUES (?,?,?,?,?,?,?,?)
                """, answer.runId(), answer.linkId(), answer.itemCode(), answer.ordinal(),
                answer.rawAnswer(), answer.evidenceSpan(), answer.source(),
                Timestamp.from(answer.answeredAt()));
    }

    @Override
    public List<AssessmentAnswer> answers(String runId) {
        return jdbc.query("SELECT * FROM assessment_answer WHERE run_id = ? ORDER BY link_id",
                (rs, i) -> new AssessmentAnswer(rs.getString("run_id"), rs.getString("link_id"),
                        rs.getString("item_code"), rs.getInt("ordinal"), rs.getString("raw_answer"),
                        rs.getString("evidence_span"), rs.getString("source"),
                        instant(rs, "answered_at")),
                runId);
    }

    @Override
    public List<AssessmentRun> runsByOwner(String ownerId, int limit) {
        return jdbc.query("""
                SELECT * FROM assessment_run WHERE owner_id = ? ORDER BY started_at DESC LIMIT ?
                """, (rs, i) -> readRun(rs), ownerId, Math.max(1, limit));
    }

    @Override
    public List<AssessmentRun> recent(int limit) {
        return jdbc.query("""
                SELECT * FROM assessment_run ORDER BY started_at DESC LIMIT ?
                """, (rs, i) -> readRun(rs), Math.max(1, limit));
    }

    @Override
    public void saveReview(InstrumentReview review) {
        int updated = jdbc.update("""
                UPDATE assessment_instrument_review
                   SET decision = ?, operator_name = ?, note = ?, reviewed_at = ?
                 WHERE code = ? AND version = ?
                """, review.decision(), review.operatorName(), review.note(),
                Timestamp.from(review.reviewedAt()), review.code(), review.version());
        if (updated > 0) return;

        jdbc.update("""
                INSERT INTO assessment_instrument_review
                  (code, version, decision, operator_name, note, reviewed_at)
                VALUES (?,?,?,?,?,?)
                """, review.code(), review.version(), review.decision(), review.operatorName(),
                review.note(), Timestamp.from(review.reviewedAt()));
    }

    @Override
    public Optional<InstrumentReview> review(String code, String version) {
        return jdbc.query("""
                SELECT * FROM assessment_instrument_review WHERE code = ? AND version = ?
                """, (rs, i) -> readReview(rs), code, version).stream().findFirst();
    }

    @Override
    public List<InstrumentReview> reviews() {
        return jdbc.query("SELECT * FROM assessment_instrument_review ORDER BY reviewed_at DESC",
                (rs, i) -> readReview(rs));
    }

    @Override
    public void saveMoodCheck(MoodCheck check) {
        jdbc.update("""
                INSERT INTO mood_check (owner_id, account_id, score, at) VALUES (?,?,?,?)
                """, check.ownerId(), check.accountId(), check.score(), Timestamp.from(check.at()));
    }

    @Override
    public List<MoodCheck> moodChecks(String ownerId, Instant from) {
        return jdbc.query("""
                SELECT * FROM mood_check WHERE owner_id = ? AND at >= ? ORDER BY at
                """, (rs, i) -> new MoodCheck(rs.getString("owner_id"), rs.getString("account_id"),
                rs.getInt("score"), instant(rs, "at")),
                ownerId, Timestamp.from(from == null ? Instant.EPOCH : from));
    }

    private Optional<Instrument> parse(String json) {
        try {
            return Optional.ofNullable(mapper.readValue(json, Instrument.class));
        } catch (Exception e) {
            // 快照读不出来说明这一版定义损坏：返回空让上层按"没有这个量表"处理，
            // 不把异常抛成 500 —— 一个坏版本不该让整个列表页打不开。
            return Optional.empty();
        }
    }

    private static AssessmentRun readRun(ResultSet rs) throws java.sql.SQLException {        Integer total = rs.getObject("total_score") == null ? null : rs.getInt("total_score");
        return new AssessmentRun(rs.getString("id"), rs.getString("instrument_code"),
                rs.getString("instrument_version"), rs.getString("owner_id"), rs.getString("account_id"),
                rs.getString("purpose"), rs.getString("status"), total, rs.getString("band_code"),
                rs.getString("safety_status"), rs.getString("safety_item"),
                instant(rs, "started_at"), instant(rs, "submitted_at"), instant(rs, "expires_at"));
    }

    private static InstrumentReview readReview(ResultSet rs) throws java.sql.SQLException {
        return new InstrumentReview(rs.getString("code"), rs.getString("version"),
                rs.getString("decision"), rs.getString("operator_name"), rs.getString("note"),
                instant(rs, "reviewed_at"));
    }

    private static Timestamp at(Instant instant) {
        return instant == null ? null : Timestamp.from(instant);
    }

    private static Instant instant(ResultSet rs, String column) throws java.sql.SQLException {
        Timestamp ts = rs.getTimestamp(column);
        return ts == null ? null : ts.toInstant();
    }
}
