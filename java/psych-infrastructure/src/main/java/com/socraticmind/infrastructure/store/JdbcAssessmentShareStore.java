package com.socraticmind.infrastructure.store;

import com.socraticmind.common.port.AssessmentShareStore;
import org.springframework.boot.autoconfigure.condition.ConditionalOnProperty;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.stereotype.Component;

import java.sql.ResultSet;
import java.sql.Timestamp;
import java.time.Instant;
import java.util.List;
import java.util.Optional;

/** 量表分享链接的 JDBC 实现。DDL 见 {@code db/schema-cbt.sql} 的 assessment_share_link。 */
@Component
@ConditionalOnProperty(name = "psych.db.enabled", havingValue = "true")
public class JdbcAssessmentShareStore implements AssessmentShareStore {

    private final JdbcTemplate jdbc;

    public JdbcAssessmentShareStore(JdbcTemplate jdbc) {
        this.jdbc = jdbc;
    }

    @Override
    public void save(Link link) {
        jdbc.update("""
                INSERT INTO assessment_share_link
                  (token_hash, run_id, owner_user_id, created_at, expires_at, used_at, revoked_at)
                VALUES (?,?,?,?,?,?,?)
                """, link.tokenHash(), link.runId(), link.ownerUserId(),
                Timestamp.from(link.createdAt()), Timestamp.from(link.expiresAt()),
                link.usedAt() == null ? null : Timestamp.from(link.usedAt()),
                link.revokedAt() == null ? null : Timestamp.from(link.revokedAt()));
    }

    @Override
    public Optional<Link> find(String tokenHash) {
        List<Link> rows = jdbc.query("SELECT * FROM assessment_share_link WHERE token_hash = ?",
                (rs, i) -> read(rs), tokenHash);
        return rows.stream().findFirst();
    }

    /** 一条 UPDATE 完成"检查 + 占用"：并发打开同一条链接时只有一个请求能把它标记为已用。 */
    @Override
    public boolean markUsed(String tokenHash, Instant at) {
        return jdbc.update("""
                UPDATE assessment_share_link SET used_at = ?
                WHERE token_hash = ? AND used_at IS NULL AND revoked_at IS NULL AND expires_at > ?
                """, Timestamp.from(at), tokenHash, Timestamp.from(at)) == 1;
    }

    @Override
    public int revokeByRun(String runId, String ownerUserId, Instant at) {
        return jdbc.update("""
                UPDATE assessment_share_link SET revoked_at = ?
                WHERE run_id = ? AND owner_user_id = ? AND used_at IS NULL AND revoked_at IS NULL
                """, Timestamp.from(at), runId, ownerUserId);
    }

    private static Link read(ResultSet rs) throws java.sql.SQLException {
        return new Link(rs.getString("token_hash"), rs.getString("run_id"),
                rs.getString("owner_user_id"), instant(rs, "created_at"), instant(rs, "expires_at"),
                instant(rs, "used_at"), instant(rs, "revoked_at"));
    }

    private static Instant instant(ResultSet rs, String column) throws java.sql.SQLException {
        Timestamp ts = rs.getTimestamp(column);
        return ts == null ? null : ts.toInstant();
    }
}
