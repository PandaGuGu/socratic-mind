package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/socraticmind/psychd/internal/domain"
)

// ---- 一次性分享链接 ----

// Shares 是分享链接存储。只存 token 的 SHA-256，不存明文。
type Shares struct{ db *DB }

// NewShares 返回分享存储。
func NewShares(db *DB) *Shares { return &Shares{db: db} }

func (s *Shares) Save(l domain.ShareLink) error {
	_, err := s.db.sql.Exec(`INSERT INTO share_link
(token_hash, session_id, owner_user_id, created_at, expires_at, used_at, revoked_at)
VALUES (?,?,?,?,?,?,?)`,
		l.TokenHash, l.SessionID, l.OwnerUserID, l.CreatedAt.UnixNano(), l.ExpiresAt.UnixNano(),
		nullTime(l.UsedAt), nullTime(l.RevokedAt))
	return err
}

func (s *Shares) Find(tokenHash string) (domain.ShareLink, error) {
	var l domain.ShareLink
	var created, expires int64
	var used, revoked sql.NullInt64
	err := s.db.sql.QueryRow(`SELECT token_hash, session_id, owner_user_id, created_at,
expires_at, used_at, revoked_at FROM share_link WHERE token_hash = ?`, tokenHash).
		Scan(&l.TokenHash, &l.SessionID, &l.OwnerUserID, &created, &expires, &used, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return l, domain.ErrNotFound
	}
	if err != nil {
		return l, err
	}
	l.CreatedAt, l.ExpiresAt = fromNanos(created), fromNanos(expires)
	if used.Valid {
		t := fromNanos(used.Int64)
		l.UsedAt = &t
	}
	if revoked.Valid {
		t := fromNanos(revoked.Int64)
		l.RevokedAt = &t
	}
	return l, nil
}

// MarkUsed 是"只能打开一次"的原子闸：条件更新失败即说明已经被用过。
func (s *Shares) MarkUsed(tokenHash string, at time.Time) (bool, error) {
	res, err := s.db.sql.Exec(`UPDATE share_link SET used_at = ?
WHERE token_hash = ? AND used_at IS NULL AND revoked_at IS NULL AND expires_at > ?`,
		at.UnixNano(), tokenHash, at.UnixNano())
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Shares) RevokeBySession(sessionID, ownerUserID string, at time.Time) (int, error) {
	res, err := s.db.sql.Exec(`UPDATE share_link SET revoked_at = ?
WHERE session_id = ? AND owner_user_id = ? AND used_at IS NULL AND revoked_at IS NULL`,
		at.UnixNano(), sessionID, ownerUserID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

var _ domain.ShareLinkStore = (*Shares)(nil)

// ---- 在线评测 ----

// Evals 是评测存储：一张连续日志表 + 一张离散样本表。
type Evals struct{ db *DB }

// NewEvals 返回评测存储。
func NewEvals(db *DB) *Evals { return &Evals{db: db} }

func (e *Evals) Record(o domain.QueryOutcome) error {
	_, err := e.db.sql.Exec(`INSERT INTO eval_query_log
(query_text, status, sufficient, citations_valid, coverage, hits, latency_ms, created_at)
VALUES (?,?,?,?,?,?,?,?)`,
		o.Query, o.Status, boolInt(o.Sufficient), boolInt(o.CitationsValid), o.Coverage,
		o.Hits, o.LatencyMs, o.At.UnixNano())
	return err
}

func (e *Evals) Recent(since time.Time) ([]domain.QueryOutcome, error) {
	rows, err := e.db.sql.Query(`SELECT query_text, status, sufficient, citations_valid,
coverage, hits, latency_ms, created_at FROM eval_query_log
WHERE created_at >= ? ORDER BY created_at ASC, id ASC`, since.UnixNano())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.QueryOutcome, 0, 32)
	for rows.Next() {
		var o domain.QueryOutcome
		var sufficient, valid int
		var at int64
		if err := rows.Scan(&o.Query, &o.Status, &sufficient, &valid, &o.Coverage,
			&o.Hits, &o.LatencyMs, &at); err != nil {
			return nil, err
		}
		o.Sufficient, o.CitationsValid, o.At = sufficient == 1, valid == 1, fromNanos(at)
		out = append(out, o)
	}
	return out, rows.Err()
}

func (e *Evals) AddBadCase(query, answer, reason, source string) (domain.BadCase, error) {
	b := domain.BadCase{
		ID:        "bc-" + randomHex(6),
		Query:     query,
		Answer:    answer,
		Reason:    reason,
		Source:    source,
		CreatedAt: time.Now().UTC(),
	}
	_, err := e.db.sql.Exec(`INSERT INTO eval_badcase
(id, query_text, answer, reason, source, created_at, resolved) VALUES (?,?,?,?,?,?,0)`,
		b.ID, b.Query, nullText(b.Answer), nullText(b.Reason), b.Source, b.CreatedAt.UnixNano())
	return b, err
}

func (e *Evals) BadCases(unresolvedOnly bool) ([]domain.BadCase, error) {
	query := `SELECT id, query_text, answer, reason, source, created_at, resolved, resolved_at
FROM eval_badcase`
	if unresolvedOnly {
		query += ` WHERE resolved = 0`
	}
	query += ` ORDER BY created_at DESC`
	rows, err := e.db.sql.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.BadCase, 0, 16)
	for rows.Next() {
		var b domain.BadCase
		var answer, reason sql.NullString
		var created int64
		var resolved int
		var resolvedAt sql.NullInt64
		if err := rows.Scan(&b.ID, &b.Query, &answer, &reason, &b.Source, &created,
			&resolved, &resolvedAt); err != nil {
			return nil, err
		}
		b.Answer, b.Reason = answer.String, reason.String
		b.CreatedAt, b.Resolved = fromNanos(created), resolved == 1
		if resolvedAt.Valid {
			t := fromNanos(resolvedAt.Int64)
			b.ResolvedAt = &t
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (e *Evals) ResolveBadCase(id string) (bool, error) {
	res, err := e.db.sql.Exec(
		`UPDATE eval_badcase SET resolved = 1, resolved_at = ? WHERE id = ? AND resolved = 0`,
		time.Now().UnixNano(), id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (e *Evals) OpenBadCases() int {
	var n int
	_ = e.db.sql.QueryRow(`SELECT count(*) FROM eval_badcase WHERE resolved = 0`).Scan(&n)
	return n
}

func (e *Evals) Clear() error {
	if _, err := e.db.sql.Exec(`DELETE FROM eval_query_log`); err != nil {
		return err
	}
	_, err := e.db.sql.Exec(`DELETE FROM eval_badcase`)
	return err
}

var _ domain.EvalStore = (*Evals)(nil)

// ---- 文档审核记录 ----

// DocumentReview 是"谁看过哪一版、签了什么字"。
type DocumentReview struct {
	DocumentID   string    `json:"documentId"`
	Version      string    `json:"version"`
	Title        string    `json:"title,omitempty"`
	Decision     string    `json:"decision"`
	OperatorID   string    `json:"operatorId,omitempty"`
	OperatorName string    `json:"operatorName,omitempty"`
	ACLSnapshot  string    `json:"aclSnapshot,omitempty"`
	Note         string    `json:"note,omitempty"`
	ReviewedAt   time.Time `json:"reviewedAt"`
}

// Reviews 是审核记录存储：主键是"文档 + 版本"，同一版本重审覆盖。
type Reviews struct{ db *DB }

// NewReviews 返回审核记录存储。
func NewReviews(db *DB) *Reviews { return &Reviews{db: db} }

func (r *Reviews) Save(v DocumentReview) error {
	_, err := r.db.sql.Exec(`INSERT INTO kb_document_review
(document_id, version, title, decision, operator_id, operator_name, acl_snapshot, note, reviewed_at)
VALUES (?,?,?,?,?,?,?,?,?)
ON CONFLICT(document_id, version) DO UPDATE SET
  title=excluded.title, decision=excluded.decision, operator_id=excluded.operator_id,
  operator_name=excluded.operator_name, acl_snapshot=excluded.acl_snapshot,
  note=excluded.note, reviewed_at=excluded.reviewed_at`,
		v.DocumentID, v.Version, nullText(v.Title), v.Decision, nullText(v.OperatorID),
		nullText(v.OperatorName), nullText(v.ACLSnapshot), nullText(v.Note), v.ReviewedAt.UnixNano())
	return err
}

func (r *Reviews) All() ([]DocumentReview, error) {
	rows, err := r.db.sql.Query(`SELECT document_id, version, title, decision, operator_id,
operator_name, acl_snapshot, note, reviewed_at FROM kb_document_review ORDER BY reviewed_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]DocumentReview, 0, 16)
	for rows.Next() {
		var v DocumentReview
		var title, opID, opName, acl, note sql.NullString
		var at int64
		if err := rows.Scan(&v.DocumentID, &v.Version, &title, &v.Decision, &opID,
			&opName, &acl, &note, &at); err != nil {
			return nil, err
		}
		v.Title, v.OperatorID, v.OperatorName, v.ACLSnapshot, v.Note = title.String, opID.String,
			opName.String, acl.String, note.String
		v.ReviewedAt = fromNanos(at)
		out = append(out, v)
	}
	return out, rows.Err()
}

// OfDocument 取一篇文档的全部审核历史（新到旧）。
func (r *Reviews) OfDocument(documentID string) ([]DocumentReview, error) {
	all, err := r.All()
	if err != nil {
		return nil, err
	}
	out := make([]DocumentReview, 0, 4)
	for _, v := range all {
		if v.DocumentID == documentID {
			out = append(out, v)
		}
	}
	return out, nil
}

// Latest 取最新一条，用于判断"当前版本审过没有"。
func (r *Reviews) Latest(documentID string) (DocumentReview, bool) {
	list, err := r.OfDocument(documentID)
	if err != nil || len(list) == 0 {
		return DocumentReview{}, false
	}
	return list[0], true
}

// ---- 限流计数（多实例共享同一份配额） ----

// RateLimits 用数据库的原子性换掉进程内的锁。
type RateLimits struct{ db *DB }

// NewRateLimits 返回限流存储。
func NewRateLimits(db *DB) *RateLimits { return &RateLimits{db: db} }

// Allow 固定窗口：键 = 维度 + 窗口起点，值 = 已用次数。
func (r *RateLimits) Allow(key string, limit int, span time.Duration) bool {
	if limit <= 0 {
		return true
	}
	now := time.Now()
	windowStart := now.Truncate(span).UnixNano()
	bucket := fmt.Sprintf("%s|%d", key, windowStart)
	expires := now.Add(span).UnixNano()

	// 一条 upsert：窗口没变就 +1，变了就重置为 1。
	if _, err := r.db.sql.Exec(`INSERT INTO rate_limit_counter (bucket, hits, expires_at)
VALUES (?, 1, ?)
ON CONFLICT(bucket) DO UPDATE SET
  hits = CASE WHEN rate_limit_counter.expires_at > ? THEN rate_limit_counter.hits + 1 ELSE 1 END,
  expires_at = CASE WHEN rate_limit_counter.expires_at > ? THEN rate_limit_counter.expires_at ELSE excluded.expires_at END`,
		bucket, expires, now.UnixNano(), now.UnixNano()); err != nil {
		return true // 限流器坏了不该把用户挡在门外
	}
	var hits int
	if err := r.db.sql.QueryRow(`SELECT hits FROM rate_limit_counter WHERE bucket = ?`, bucket).
		Scan(&hits); err != nil {
		return true
	}
	return hits <= limit
}

// Sweep 清理过期窗口，避免表随访客数一直涨。
func (r *RateLimits) Sweep() {
	_, _ = r.db.sql.Exec(`DELETE FROM rate_limit_counter WHERE expires_at < ?`, time.Now().UnixNano())
}
