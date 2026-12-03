package storage

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/socraticmind/psychd/internal/domain"
)

// Assessments 是量表与施测的存储。
//
// 三样东西放在一起，是因为生命周期绑着：没有量表版本就没法解释作答，
// 没有作答就没法复算分数。但它们在三张表里，因为读法完全不同——
// 量表"发布后只读"，施测"边写边长"，作答"逐条追加"。
type Assessments struct{ db *DB }

// NewAssessments 返回量表存储。
func NewAssessments(db *DB) *Assessments { return &Assessments{db: db} }

// PublishInstrument 发布一份量表版本。已存在的 code+version 不覆盖：
// 同一版本号对应两份不同题目，等于让历史作答失去意义。
func (a *Assessments) PublishInstrument(in domain.Instrument, at time.Time) error {
	snapshot, err := json.Marshal(in)
	if err != nil {
		return fmt.Errorf("量表快照序列化失败：%s：%w", in.Code, err)
	}
	res, err := a.db.sql.Exec(`UPDATE assessment_instrument
SET locale = ?, title = ?, item_count = ?, max_total = ?, snapshot = ?, published_at = ?
WHERE code = ? AND version = ?`,
		in.Locale, in.Title, len(in.Items), in.MaxTotal(), string(snapshot), at.UnixNano(),
		in.Code, in.Version)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	_, err = a.db.sql.Exec(`INSERT INTO assessment_instrument
(code, version, locale, title, item_count, max_total, snapshot, published_at)
VALUES (?,?,?,?,?,?,?,?)`,
		in.Code, in.Version, in.Locale, in.Title, len(in.Items), in.MaxTotal(),
		string(snapshot), at.UnixNano())
	return err
}

// Instrument 读某个版本的量表快照。
func (a *Assessments) Instrument(code, version string) (domain.Instrument, error) {
	var snapshot string
	err := a.db.sql.QueryRow(
		`SELECT snapshot FROM assessment_instrument WHERE code = ? AND version = ?`,
		code, version).Scan(&snapshot)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Instrument{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Instrument{}, err
	}
	return parseInstrument(snapshot)
}

// Instruments 返回每个 code 的最高版本。
func (a *Assessments) Instruments() ([]domain.Instrument, error) {
	rows, err := a.db.sql.Query(`SELECT snapshot FROM assessment_instrument`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	latest := map[string]domain.Instrument{}
	for rows.Next() {
		var snapshot string
		if err := rows.Scan(&snapshot); err != nil {
			return nil, err
		}
		// 单个快照坏了不该让整页打不开：跳过并继续。
		in, err := parseInstrument(snapshot)
		if err != nil {
			continue
		}
		if prev, ok := latest[in.Code]; !ok || compareVersion(in.Version, prev.Version) >= 0 {
			latest[in.Code] = in
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]domain.Instrument, 0, len(latest))
	for _, in := range latest {
		out = append(out, in)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out, nil
}

// CreateRun 开一轮。
func (a *Assessments) CreateRun(r domain.AssessmentRun) error {
	_, err := a.db.sql.Exec(`INSERT INTO assessment_run
(id, instrument_code, instrument_version, owner_id, account_id, purpose, status,
 total_score, band_code, safety_status, safety_item, started_at, submitted_at, expires_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.ID, r.InstrumentCode, r.InstrumentVersion, r.OwnerID, nullText(r.AccountID), r.Purpose, r.Status,
		nullIntPtr(r.TotalScore), nullText(r.BandCode), nullText(r.SafetyStatus), nullText(r.SafetyItem),
		r.StartedAt.UnixNano(), nullTimePtr(r.SubmittedAt), nullTimePtr(r.ExpiresAt))
	return err
}

// UpdateRun 只更新可变字段（状态、总分、档位、安全标记、提交时间）。
func (a *Assessments) UpdateRun(r domain.AssessmentRun) error {
	_, err := a.db.sql.Exec(`UPDATE assessment_run
SET status = ?, total_score = ?, band_code = ?, safety_status = ?, safety_item = ?, submitted_at = ?
WHERE id = ?`,
		r.Status, nullIntPtr(r.TotalScore), nullText(r.BandCode), nullText(r.SafetyStatus),
		nullText(r.SafetyItem), nullTimePtr(r.SubmittedAt), r.ID)
	return err
}

// FindRun 按 id 读一轮。
func (a *Assessments) FindRun(id string) (domain.AssessmentRun, error) {
	var (
		r                            domain.AssessmentRun
		account, band, safety, sItem sql.NullString
		total                        sql.NullInt64
		started                      int64
		submitted, expires           sql.NullInt64
	)
	err := a.db.sql.QueryRow(`SELECT id, instrument_code, instrument_version, owner_id, account_id,
purpose, status, total_score, band_code, safety_status, safety_item, started_at, submitted_at, expires_at
FROM assessment_run WHERE id = ?`, id).
		Scan(&r.ID, &r.InstrumentCode, &r.InstrumentVersion, &r.OwnerID, &account, &r.Purpose, &r.Status,
			&total, &band, &safety, &sItem, &started, &submitted, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return r, domain.ErrNotFound
	}
	if err != nil {
		return r, err
	}
	r.AccountID, r.BandCode, r.SafetyStatus, r.SafetyItem = account.String, band.String, safety.String, sItem.String
	if total.Valid {
		v := int(total.Int64)
		r.TotalScore = &v
	}
	r.StartedAt = fromNanos(started)
	if submitted.Valid {
		t := fromNanos(submitted.Int64)
		r.SubmittedAt = &t
	}
	if expires.Valid {
		t := fromNanos(expires.Int64)
		r.ExpiresAt = &t
	}
	return r, nil
}

// SaveAnswer 逐题作答；同一 linkId 重复提交即覆盖（用户回头改答案是常态）。
func (a *Assessments) SaveAnswer(ans domain.AssessmentAnswer) error {
	res, err := a.db.sql.Exec(`UPDATE assessment_answer
SET item_code = ?, ordinal = ?, raw_answer = ?, evidence_span = ?, source = ?, answered_at = ?
WHERE run_id = ? AND link_id = ?`,
		nullText(ans.ItemCode), ans.Ordinal, nullText(ans.RawAnswer), nullText(ans.EvidenceSpan),
		ans.Source, ans.AnsweredAt.UnixNano(), ans.RunID, ans.LinkID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	_, err = a.db.sql.Exec(`INSERT INTO assessment_answer
(run_id, link_id, item_code, ordinal, raw_answer, evidence_span, source, answered_at)
VALUES (?,?,?,?,?,?,?,?)`,
		ans.RunID, ans.LinkID, nullText(ans.ItemCode), ans.Ordinal, nullText(ans.RawAnswer),
		nullText(ans.EvidenceSpan), ans.Source, ans.AnsweredAt.UnixNano())
	return err
}

// Answers 读一轮的全部作答，按 linkId 升序（与 Java 版同一顺序，报告才可比）。
func (a *Assessments) Answers(runID string) ([]domain.AssessmentAnswer, error) {
	rows, err := a.db.sql.Query(`SELECT run_id, link_id, item_code, ordinal, raw_answer,
evidence_span, source, answered_at FROM assessment_answer WHERE run_id = ? ORDER BY link_id`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.AssessmentAnswer, 0, 16)
	for rows.Next() {
		var (
			ans                     domain.AssessmentAnswer
			itemCode, raw, evidence sql.NullString
			answeredAt              int64
		)
		if err := rows.Scan(&ans.RunID, &ans.LinkID, &itemCode, &ans.Ordinal, &raw, &evidence,
			&ans.Source, &answeredAt); err != nil {
			return nil, err
		}
		ans.ItemCode, ans.RawAnswer, ans.EvidenceSpan = itemCode.String, raw.String, evidence.String
		ans.AnsweredAt = fromNanos(answeredAt)
		out = append(out, ans)
	}
	return out, rows.Err()
}

// RunsByOwner 读某个归属名下的施测（设备身份与账号身份二选一，规则同会话域）。
func (a *Assessments) RunsByOwner(ownerID string, limit int) ([]domain.AssessmentRun, error) {
	return a.runs(`SELECT id FROM assessment_run WHERE owner_id = ? ORDER BY started_at DESC LIMIT ?`,
		ownerID, clamp(limit, 1, 200))
}

// Recent 是后台用的跨归属列表。
func (a *Assessments) Recent(limit int) ([]domain.AssessmentRun, error) {
	return a.runs(`SELECT id FROM assessment_run ORDER BY started_at DESC LIMIT ?`,
		clamp(limit, 1, 200))
}

func (a *Assessments) runs(query string, args ...any) ([]domain.AssessmentRun, error) {
	rows, err := a.db.sql.Query(query, args...)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, 32)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]domain.AssessmentRun, 0, len(ids))
	for _, id := range ids {
		r, err := a.FindRun(id)
		if err != nil {
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

// SaveReview 签字；同一版本重审覆盖，历史留在审计日志里。
func (a *Assessments) SaveReview(rv domain.InstrumentReview) error {
	res, err := a.db.sql.Exec(`UPDATE assessment_instrument_review
SET decision = ?, operator_name = ?, note = ?, reviewed_at = ?
WHERE code = ? AND version = ?`,
		rv.Decision, nullText(rv.OperatorName), nullText(rv.Note), rv.ReviewedAt.UnixNano(),
		rv.Code, rv.Version)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	_, err = a.db.sql.Exec(`INSERT INTO assessment_instrument_review
(code, version, decision, operator_name, note, reviewed_at) VALUES (?,?,?,?,?,?)`,
		rv.Code, rv.Version, rv.Decision, nullText(rv.OperatorName), nullText(rv.Note),
		rv.ReviewedAt.UnixNano())
	return err
}

// Review 读一份签字。
func (a *Assessments) Review(code, version string) (domain.InstrumentReview, error) {
	var (
		rv                 domain.InstrumentReview
		operatorName, note sql.NullString
		reviewedAt         int64
	)
	err := a.db.sql.QueryRow(`SELECT code, version, decision, operator_name, note, reviewed_at
FROM assessment_instrument_review WHERE code = ? AND version = ?`, code, version).
		Scan(&rv.Code, &rv.Version, &rv.Decision, &operatorName, &note, &reviewedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return rv, domain.ErrNotFound
	}
	if err != nil {
		return rv, err
	}
	rv.OperatorName, rv.Note = operatorName.String, note.String
	rv.ReviewedAt = fromNanos(reviewedAt)
	return rv, nil
}

// Reviews 列出全部签字（新到旧）。
func (a *Assessments) Reviews() ([]domain.InstrumentReview, error) {
	rows, err := a.db.sql.Query(`SELECT code, version, decision, operator_name, note, reviewed_at
FROM assessment_instrument_review ORDER BY reviewed_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.InstrumentReview, 0, 8)
	for rows.Next() {
		var (
			rv                 domain.InstrumentReview
			operatorName, note sql.NullString
			reviewedAt         int64
		)
		if err := rows.Scan(&rv.Code, &rv.Version, &rv.Decision, &operatorName, &note, &reviewedAt); err != nil {
			return nil, err
		}
		rv.OperatorName, rv.Note = operatorName.String, note.String
		rv.ReviewedAt = fromNanos(reviewedAt)
		out = append(out, rv)
	}
	return out, rows.Err()
}

// SaveMoodCheck 记一次独立的情绪自评。
func (a *Assessments) SaveMoodCheck(c domain.MoodCheck) error {
	_, err := a.db.sql.Exec(`INSERT INTO mood_check (owner_id, account_id, score, at) VALUES (?,?,?,?)`,
		c.OwnerID, nullText(c.AccountID), c.Score, c.At.UnixNano())
	return err
}

// MoodChecks 读某归属在 from 之后的情绪自评，按时间升序。
func (a *Assessments) MoodChecks(ownerID string, from time.Time) ([]domain.MoodCheck, error) {
	rows, err := a.db.sql.Query(`SELECT owner_id, account_id, score, at FROM mood_check
WHERE owner_id = ? AND at >= ? ORDER BY at`, ownerID, from.UnixNano())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.MoodCheck, 0, 32)
	for rows.Next() {
		var (
			c       domain.MoodCheck
			account sql.NullString
			at      int64
		)
		if err := rows.Scan(&c.OwnerID, &account, &c.Score, &at); err != nil {
			return nil, err
		}
		c.AccountID = account.String
		c.At = fromNanos(at)
		out = append(out, c)
	}
	return out, rows.Err()
}

// ---- 报告分享链接 ----

// AssessmentShares 是量表报告的一次性链接存储。
type AssessmentShares struct{ db *DB }

// NewAssessmentShares 返回量表分享存储。
func NewAssessmentShares(db *DB) *AssessmentShares { return &AssessmentShares{db: db} }

// Save 落一条链接（只存摘要）。
func (s *AssessmentShares) Save(l domain.AssessmentShareLink) error {
	_, err := s.db.sql.Exec(`INSERT INTO assessment_share_link
(token_hash, run_id, owner_user_id, created_at, expires_at, used_at, revoked_at)
VALUES (?,?,?,?,?,?,?)`,
		l.TokenHash, l.RunID, l.OwnerUserID, l.CreatedAt.UnixNano(), l.ExpiresAt.UnixNano(),
		nullTimePtr(l.UsedAt), nullTimePtr(l.RevokedAt))
	return err
}

// Find 按摘要读链接。
func (s *AssessmentShares) Find(tokenHash string) (domain.AssessmentShareLink, error) {
	var (
		l                domain.AssessmentShareLink
		created, expires int64
		used, revoked    sql.NullInt64
	)
	err := s.db.sql.QueryRow(`SELECT token_hash, run_id, owner_user_id, created_at, expires_at,
used_at, revoked_at FROM assessment_share_link WHERE token_hash = ?`, tokenHash).
		Scan(&l.TokenHash, &l.RunID, &l.OwnerUserID, &created, &expires, &used, &revoked)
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

// MarkUsed 一次性占用：条件写在 UPDATE 里，两个标签页同时开只有一个能成。
func (s *AssessmentShares) MarkUsed(tokenHash string, at time.Time) (bool, error) {
	res, err := s.db.sql.Exec(`UPDATE assessment_share_link SET used_at = ?
WHERE token_hash = ? AND used_at IS NULL AND revoked_at IS NULL AND expires_at > ?`,
		at.UnixNano(), tokenHash, at.UnixNano())
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// RevokeByRun 撤回这一轮所有未使用的链接。不能撤回的分享等于永久公开。
func (s *AssessmentShares) RevokeByRun(runID, ownerUserID string, at time.Time) (int, error) {
	res, err := s.db.sql.Exec(`UPDATE assessment_share_link SET revoked_at = ?
WHERE run_id = ? AND owner_user_id = ? AND used_at IS NULL AND revoked_at IS NULL`,
		at.UnixNano(), runID, ownerUserID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// ---- 内部小工具 ----

func parseInstrument(snapshot string) (domain.Instrument, error) {
	var in domain.Instrument
	if err := json.Unmarshal([]byte(snapshot), &in); err != nil {
		return in, fmt.Errorf("量表快照损坏：%w", err)
	}
	return in, nil
}

// compareVersion 只比较数字部分：1 < 2 < 10，1.1 > 1。
func compareVersion(left, right string) int {
	return compareInts(versionNumber(left), versionNumber(right))
}

func versionNumber(v string) int {
	v = strings.TrimSpace(v)
	if n, err := strconv.Atoi(v); err == nil {
		return n
	}
	parts := strings.Split(v, ".")
	if n, err := strconv.Atoi(parts[len(parts)-1]); err == nil {
		return n
	}
	return 0
}

func compareInts(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func nullIntPtr(v *int) any {
	if v == nil {
		return nil
	}
	return *v
}

func nullTimePtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UnixNano()
}
