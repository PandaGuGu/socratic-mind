package storage

import (
	"database/sql"
	"errors"
	"time"

	"github.com/socraticmind/psychd/internal/domain"
)

// Alerts 是危机告警存储：一张告警表 + 一张投递表。
//
// SaveIfAbsent 的两步（先查、撞键再回读）是刻意的：
// 纯"先查后插"在并发下会给同一段会话建两条告警；
// 纯"插入失败就抛"又会让第二个调用者拿不到已有那条、于是再发一次通知。
// 唯一索引兜底 + 回读，两个问题一次解决。
type Alerts struct{ db *DB }

// NewAlerts 返回告警存储。
func NewAlerts(db *DB) *Alerts { return &Alerts{db: db} }

// SaveIfAbsent 同一段会话的同一个风险等级只建一条。
func (a *Alerts) SaveIfAbsent(alert domain.CrisisAlert) (domain.CrisisAlert, error) {
	if existing, err := a.FindBySessionAndKind(alert.SessionID, alert.Kind); err == nil {
		return existing, nil
	} else if !errors.Is(err, domain.ErrNotFound) {
		return alert, err
	}
	_, err := a.db.sql.Exec(`INSERT INTO crisis_alert
(id, session_id, user_id, account_id, kind, rule, reason, status, acked_by, acked_at, created_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		alert.ID, alert.SessionID, nullText(alert.UserID), nullText(alert.AccountID),
		alert.Kind, nullText(alert.Rule), nullText(alert.Reason), alert.Status,
		nullText(alert.AckedBy), nullTimePtr(alert.AckedAt), alert.CreatedAt.UnixNano())
	if err != nil {
		// 撞唯一索引：另一个请求先建了同一行，读回它，不再发第二次通知。
		if existing, findErr := a.FindBySessionAndKind(alert.SessionID, alert.Kind); findErr == nil {
			return existing, nil
		}
		return alert, err
	}
	return alert, nil
}

// FindBySessionAndKind 读某段会话的某类告警。
func (a *Alerts) FindBySessionAndKind(sessionID, kind string) (domain.CrisisAlert, error) {
	row := a.db.sql.QueryRow(`SELECT id, session_id, user_id, account_id, kind, rule, reason,
status, acked_by, acked_at, created_at FROM crisis_alert WHERE session_id = ? AND kind = ?`,
		sessionID, kind)
	return scanAlert(row)
}

// FindAlert 按 id 读。
func (a *Alerts) FindAlert(id string) (domain.CrisisAlert, error) {
	row := a.db.sql.QueryRow(`SELECT id, session_id, user_id, account_id, kind, rule, reason,
status, acked_by, acked_at, created_at FROM crisis_alert WHERE id = ?`, id)
	return scanAlert(row)
}

// FindRecent 列出最近的告警（后台用）。
func (a *Alerts) FindRecent(limit int) ([]domain.CrisisAlert, error) {
	if limit < 1 {
		limit = 1
	}
	if limit > 200 {
		limit = 200
	}
	rows, err := a.db.sql.Query(`SELECT id, session_id, user_id, account_id, kind, rule, reason,
status, acked_by, acked_at, created_at FROM crisis_alert ORDER BY created_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.CrisisAlert, 0, limit)
	for rows.Next() {
		alert, err := scanAlert(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, alert)
	}
	return out, rows.Err()
}

// Ack 标注"已处理"。
func (a *Alerts) Ack(alertID, by string, at time.Time) error {
	_, err := a.db.sql.Exec(`UPDATE crisis_alert SET status = ?, acked_by = ?, acked_at = ?
WHERE id = ? AND status = ?`, domain.AlertStatusAcked, nullText(by), at.UnixNano(),
		alertID, domain.AlertStatusOpen)
	return err
}

// SaveDelivery 落一行待投递；返回 false 表示另一个并发请求已经落了同一行。
func (a *Alerts) SaveDelivery(d domain.AlertDelivery) (bool, error) {
	_, err := a.db.sql.Exec(`INSERT INTO crisis_alert_delivery
(id, alert_id, channel, target_key, target_masked, trigger_kind, status, attempts, last_error,
 created_at, updated_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		d.ID, d.AlertID, d.Channel, d.TargetKey, nullText(d.TargetMasked), d.Trigger,
		d.Status, d.Attempts, nullText(d.LastError), d.CreatedAt.UnixNano(), d.UpdatedAt.UnixNano())
	if err != nil {
		return false, err
	}
	return true, nil
}

// UpdateDelivery 更新状态、次数与错误。
func (a *Alerts) UpdateDelivery(d domain.AlertDelivery) error {
	_, err := a.db.sql.Exec(`UPDATE crisis_alert_delivery
SET status = ?, attempts = ?, last_error = ?, updated_at = ? WHERE id = ?`,
		d.Status, d.Attempts, nullText(d.LastError), d.UpdatedAt.UnixNano(), d.ID)
	return err
}

// FindDelivery 按"告警 + 通道 + 收件人 + 触发方式"这四元组找那一行。
func (a *Alerts) FindDelivery(alertID, channel, targetKey, trigger string) (domain.AlertDelivery, error) {
	row := a.db.sql.QueryRow(`SELECT id, alert_id, channel, target_key, target_masked, trigger_kind,
status, attempts, last_error, created_at, updated_at
FROM crisis_alert_delivery WHERE alert_id = ? AND channel = ? AND target_key = ? AND trigger_kind = ?`,
		alertID, channel, targetKey, trigger)
	return scanDelivery(row)
}

// FindDeliveries 读一条告警的全部投递尝试。
func (a *Alerts) FindDeliveries(alertID string) ([]domain.AlertDelivery, error) {
	rows, err := a.db.sql.Query(`SELECT id, alert_id, channel, target_key, target_masked, trigger_kind,
status, attempts, last_error, created_at, updated_at
FROM crisis_alert_delivery WHERE alert_id = ? ORDER BY created_at`, alertID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.AlertDelivery, 0, 4)
	for rows.Next() {
		d, err := scanDelivery(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func scanAlert(row interface{ Scan(...any) error }) (domain.CrisisAlert, error) {
	var (
		a                     domain.CrisisAlert
		userID, account, rule sql.NullString
		reason, ackedBy       sql.NullString
		ackedAt               sql.NullInt64
		createdAt             int64
	)
	err := row.Scan(&a.ID, &a.SessionID, &userID, &account, &a.Kind, &rule, &reason,
		&a.Status, &ackedBy, &ackedAt, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return a, domain.ErrNotFound
	}
	if err != nil {
		return a, err
	}
	a.UserID, a.AccountID, a.Rule = userID.String, account.String, rule.String
	a.Reason, a.AckedBy = reason.String, ackedBy.String
	a.CreatedAt = fromNanos(createdAt)
	if ackedAt.Valid {
		t := fromNanos(ackedAt.Int64)
		a.AckedAt = &t
	}
	return a, nil
}

func scanDelivery(row interface{ Scan(...any) error }) (domain.AlertDelivery, error) {
	var (
		d                 domain.AlertDelivery
		masked, lastError sql.NullString
		created, updated  int64
	)
	err := row.Scan(&d.ID, &d.AlertID, &d.Channel, &d.TargetKey, &masked, &d.Trigger,
		&d.Status, &d.Attempts, &lastError, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return d, domain.ErrNotFound
	}
	if err != nil {
		return d, err
	}
	d.TargetMasked, d.LastError = masked.String, lastError.String
	d.CreatedAt, d.UpdatedAt = fromNanos(created), fromNanos(updated)
	return d, nil
}
