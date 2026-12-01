package storage

import (
	"database/sql"
	"time"
)

// GuardAuditEntry 是一次输出拦截的留痕。
type GuardAuditEntry struct {
	ID        int64     `json:"id"`
	Kind      string    `json:"kind"`
	Rule      string    `json:"rule"`
	Detail    string    `json:"detail,omitempty"`
	Profile   string    `json:"profile,omitempty"`
	SessionID string    `json:"sessionId,omitempty"`
	At        time.Time `json:"at"`
}

// GuardAudit 把拦截事件落库。
//
// 为什么必须落库：这些是"系统本来会说出、但被拦下的话"。
// 只打日志的话，过两天既查不到是哪条规则太严，也查不到是不是某个模型在反复编。
type GuardAudit struct{ db *DB }

// NewGuardAudit 返回审计存储。
func NewGuardAudit(db *DB) *GuardAudit { return &GuardAudit{db: db} }

// RecordGuard 实现 guard.AuditSink。
func (g *GuardAudit) RecordGuard(kind, rule, detail, profile, sessionID string, at time.Time) {
	_, _ = g.db.sql.Exec(`INSERT INTO guard_audit (kind, rule, detail, profile, session_id, at)
VALUES (?,?,?,?,?,?)`, kind, rule, nullText(detail), nullText(profile), nullText(sessionID), at.UnixNano())
}

// List 按时间倒序取拦截记录；profile 为空表示不过滤。
func (g *GuardAudit) List(limit int, profile string) ([]GuardAuditEntry, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	query := `SELECT id, kind, rule, detail, profile, session_id, at FROM guard_audit`
	args := []any{}
	if profile != "" {
		query += ` WHERE profile = ?`
		args = append(args, profile)
	}
	query += ` ORDER BY at DESC, id DESC LIMIT ?`
	args = append(args, limit)

	rows, err := g.db.sql.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]GuardAuditEntry, 0, limit)
	for rows.Next() {
		var e GuardAuditEntry
		var detail, prof, sess sql.NullString
		var at int64
		if err := rows.Scan(&e.ID, &e.Kind, &e.Rule, &detail, &prof, &sess, &at); err != nil {
			return nil, err
		}
		e.Detail, e.Profile, e.SessionID = detail.String, prof.String, sess.String
		e.At = fromNanos(at)
		out = append(out, e)
	}
	return out, rows.Err()
}

// Count 返回某一档位的拦截次数，用于"最近是不是有个规则太严"。
func (g *GuardAudit) Count(profile string, since time.Time) int {
	var n int
	if profile == "" {
		_ = g.db.sql.QueryRow(`SELECT count(*) FROM guard_audit WHERE at >= ?`, since.UnixNano()).Scan(&n)
		return n
	}
	_ = g.db.sql.QueryRow(`SELECT count(*) FROM guard_audit WHERE profile = ? AND at >= ?`,
		profile, since.UnixNano()).Scan(&n)
	return n
}
