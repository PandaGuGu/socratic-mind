package storage

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/socraticmind/psychd/internal/domain"
)

// Accounts 是账号存储。邮箱统一按小写存，唯一索引是并发注册的最后一道闸。
type Accounts struct{ db *DB }

// NewAccounts 返回账号存储。
func NewAccounts(db *DB) *Accounts { return &Accounts{db: db} }

const accountCols = `id, email, password_hash, display_name, created_at, last_login_at,
token_epoch, recovery_hash, recovery_used_at, contact_name, contact_phone, contact_relation`

// FindByID 按主键取账号。
func (a *Accounts) FindByID(id string) (domain.Account, error) {
	row := a.db.sql.QueryRow(`SELECT `+accountCols+` FROM app_account WHERE id = ?`, id)
	return a.readAccount(row)
}

// FindByEmail 按归一化邮箱取账号。
func (a *Accounts) FindByEmail(email string) (domain.Account, error) {
	row := a.db.sql.QueryRow(`SELECT `+accountCols+` FROM app_account WHERE email = ?`,
		strings.ToLower(strings.TrimSpace(email)))
	return a.readAccount(row)
}

func (a *Accounts) readAccount(row *sql.Row) (domain.Account, error) {
	var (
		acc                     domain.Account
		createdAt               int64
		lastLogin, recoveryUsed sql.NullInt64
		displayName             sql.NullString
		recoveryHash            sql.NullString
		cn, cp, cr              sql.NullString
	)
	err := row.Scan(&acc.ID, &acc.Email, &acc.PasswordHash, &displayName, &createdAt,
		&lastLogin, &acc.TokenEpoch, &recoveryHash, &recoveryUsed, &cn, &cp, &cr)
	if errors.Is(err, sql.ErrNoRows) {
		return acc, domain.ErrNotFound
	}
	if err != nil {
		return acc, err
	}
	acc.CreatedAt = fromNanos(createdAt)
	if displayName.Valid {
		acc.DisplayName = displayName.String
	}
	if recoveryHash.Valid {
		acc.RecoveryHash = recoveryHash.String
	}
	if lastLogin.Valid {
		t := fromNanos(lastLogin.Int64)
		acc.LastLoginAt = &t
	}
	if recoveryUsed.Valid {
		t := fromNanos(recoveryUsed.Int64)
		acc.RecoveryUsedAt = &t
	}
	return acc, nil
}

// Save 新建账号。邮箱冲突时返回业务错误，而不是数据库错误。
func (a *Accounts) Save(acc domain.Account) error {
	_, err := a.db.sql.Exec(`INSERT INTO app_account (`+accountCols+`)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		acc.ID, strings.ToLower(acc.Email), acc.PasswordHash, nullText(acc.DisplayName),
		acc.CreatedAt.UnixNano(), nullTime(acc.LastLoginAt), acc.TokenEpoch,
		nullText(acc.RecoveryHash), nullTime(acc.RecoveryUsedAt), nil, nil, nil)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return errors.New("这个邮箱已经注册过了，可以直接登录")
		}
		return err
	}
	return nil
}

// TouchLogin 只更新最后登录时间。
func (a *Accounts) TouchLogin(id string, at time.Time) error {
	_, err := a.db.sql.Exec(`UPDATE app_account SET last_login_at = ? WHERE id = ?`, at.UnixNano(), id)
	return err
}

// UpdateSecurity 更新口令摘要、令牌代数与恢复码（口令与恢复相关字段的唯一写入口）。
func (a *Accounts) UpdateSecurity(acc domain.Account) error {
	_, err := a.db.sql.Exec(`UPDATE app_account
SET password_hash = ?, token_epoch = ?, recovery_hash = ?, recovery_used_at = ?
WHERE id = ?`,
		acc.PasswordHash, acc.TokenEpoch, nullText(acc.RecoveryHash),
		nullTime(acc.RecoveryUsedAt), acc.ID)
	return err
}

// FindAll 按创建时间倒序列出全部账号（后台用）。
func (a *Accounts) FindAll() ([]domain.Account, error) {
	rows, err := a.db.sql.Query(`SELECT ` + accountCols + ` FROM app_account ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.Account, 0, 8)
	for rows.Next() {
		acc, err := scanAccountRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, acc)
	}
	return out, rows.Err()
}

func scanAccountRow(rows *sql.Rows) (domain.Account, error) {
	var (
		acc                     domain.Account
		createdAt               int64
		lastLogin, recoveryUsed sql.NullInt64
		displayName             sql.NullString
		recoveryHash            sql.NullString
		cn, cp, cr              sql.NullString
	)
	if err := rows.Scan(&acc.ID, &acc.Email, &acc.PasswordHash, &displayName, &createdAt,
		&lastLogin, &acc.TokenEpoch, &recoveryHash, &recoveryUsed, &cn, &cp, &cr); err != nil {
		return acc, err
	}
	acc.CreatedAt = fromNanos(createdAt)
	if displayName.Valid {
		acc.DisplayName = displayName.String
	}
	if recoveryHash.Valid {
		acc.RecoveryHash = recoveryHash.String
	}
	if lastLogin.Valid {
		t := fromNanos(lastLogin.Int64)
		acc.LastLoginAt = &t
	}
	if recoveryUsed.Valid {
		t := fromNanos(recoveryUsed.Int64)
		acc.RecoveryUsedAt = &t
	}
	return acc, nil
}

// FindContact 读账号级紧急联系人。
func (a *Accounts) FindContact(accountID string) (domain.EmergencyContact, error) {
	var cn, cp, cr sql.NullString
	err := a.db.sql.QueryRow(
		`SELECT contact_name, contact_phone, contact_relation FROM app_account WHERE id = ?`,
		accountID).Scan(&cn, &cp, &cr)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.EmergencyContact{}, nil
	}
	if err != nil {
		return domain.EmergencyContact{}, err
	}
	return domain.EmergencyContact{Name: cn.String, Phone: cp.String, Relation: cr.String}, nil
}

// SaveContact 写账号级紧急联系人。
func (a *Accounts) SaveContact(accountID string, c domain.EmergencyContact) error {
	_, err := a.db.sql.Exec(
		`UPDATE app_account SET contact_name = ?, contact_phone = ?, contact_relation = ? WHERE id = ?`,
		nullText(c.Name), nullText(c.Phone), nullText(c.Relation), accountID)
	return err
}

// Delete 物理删除账号。会话不随之删除——releaseAccount 会先把它们还给设备。
func (a *Accounts) Delete(id string) error {
	_, err := a.db.sql.Exec(`DELETE FROM app_account WHERE id = ?`, id)
	return err
}

// ---- 小工具 ----

func fromNanos(ns int64) time.Time { return time.Unix(0, ns).UTC() }

func nullTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UnixNano()
}

func nullText(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

var _ domain.AccountStore = (*Accounts)(nil)
