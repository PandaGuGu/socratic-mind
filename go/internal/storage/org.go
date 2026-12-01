package storage

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/socraticmind/psychd/internal/domain"
)

// Org 是组织与后台登录存储。
type Org struct{ db *DB }

// NewOrg 返回组织存储。
func NewOrg(db *DB) *Org { return &Org{db: db} }

func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func randomHex(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		panic("随机数生成失败：" + err.Error())
	}
	return hex.EncodeToString(buf)
}

func (o *Org) CreateTenant(name string) (domain.Tenant, error) {
	t := domain.Tenant{ID: "tn-" + randomHex(6), Name: strings.TrimSpace(name), CreatedAt: time.Now().UTC()}
	if t.Name == "" {
		t.Name = "默认租户"
	}
	_, err := o.db.sql.Exec(`INSERT INTO org_tenant (id, name, created_at) VALUES (?,?,?)`,
		t.ID, t.Name, t.CreatedAt.UnixNano())
	return t, err
}

func (o *Org) CreateTeam(tenantID, name string) (domain.Team, error) {
	t := domain.Team{ID: "tm-" + randomHex(6), TenantID: tenantID,
		Name: strings.TrimSpace(name), CreatedAt: time.Now().UTC()}
	if t.Name == "" {
		t.Name = "默认团队"
	}
	_, err := o.db.sql.Exec(`INSERT INTO org_team (id, tenant_id, name, created_at) VALUES (?,?,?,?)`,
		t.ID, t.TenantID, t.Name, t.CreatedAt.UnixNano())
	return t, err
}

func (o *Org) CreateMember(tenantID, teamID, name, role string) (domain.Member, string, error) {
	return o.CreateMemberWithToken(tenantID, teamID, name, role, randomHex(24))
}

// CreateMemberWithToken 用指定令牌建成员（开发档要能在重启后拿回同一把钥匙）。
func (o *Org) CreateMemberWithToken(tenantID, teamID, name, role, rawToken string) (domain.Member, string, error) {
	m := domain.Member{
		ID:        "mb-" + randomHex(6),
		TenantID:  tenantID,
		TeamID:    teamID,
		Name:      strings.TrimSpace(name),
		Role:      strings.ToLower(strings.TrimSpace(role)),
		CreatedAt: time.Now().UTC(),
	}
	_, err := o.db.sql.Exec(`INSERT INTO org_member
(id, tenant_id, team_id, name, role, token_hash, created_at)
VALUES (?,?,?,?,?,?,?)`,
		m.ID, m.TenantID, nullText(m.TeamID), m.Name, m.Role,
		hashToken(rawToken), m.CreatedAt.UnixNano())
	return m, rawToken, err
}

func (o *Org) Tenants() ([]domain.Tenant, error) {
	rows, err := o.db.sql.Query(`SELECT id, name, created_at FROM org_tenant ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.Tenant, 0, 2)
	for rows.Next() {
		var t domain.Tenant
		var at int64
		if err := rows.Scan(&t.ID, &t.Name, &at); err != nil {
			return nil, err
		}
		t.CreatedAt = fromNanos(at)
		out = append(out, t)
	}
	return out, rows.Err()
}

func (o *Org) Teams(tenantID string) ([]domain.Team, error) {
	rows, err := o.db.sql.Query(
		`SELECT id, tenant_id, name, created_at FROM org_team WHERE tenant_id = ? ORDER BY created_at ASC`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.Team, 0, 4)
	for rows.Next() {
		var t domain.Team
		var at int64
		if err := rows.Scan(&t.ID, &t.TenantID, &t.Name, &at); err != nil {
			return nil, err
		}
		t.CreatedAt = fromNanos(at)
		out = append(out, t)
	}
	return out, rows.Err()
}

func (o *Org) Members(tenantID string) ([]domain.Member, error) {
	rows, err := o.db.sql.Query(`SELECT id, tenant_id, team_id, name, role, created_at, revoked_at
FROM org_member WHERE tenant_id = ? ORDER BY created_at ASC`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.Member, 0, 8)
	for rows.Next() {
		var m domain.Member
		var team sql.NullString
		var created int64
		var revoked sql.NullInt64
		if err := rows.Scan(&m.ID, &m.TenantID, &team, &m.Name, &m.Role, &created, &revoked); err != nil {
			return nil, err
		}
		m.TeamID = team.String
		m.CreatedAt = fromNanos(created)
		if revoked.Valid {
			t := fromNanos(revoked.Int64)
			m.RevokedAt = &t
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (o *Org) FindByToken(rawToken string) (domain.Operator, error) {
	if strings.TrimSpace(rawToken) == "" {
		return domain.Operator{}, domain.ErrNotFound
	}
	var op domain.Operator
	var team sql.NullString
	err := o.db.sql.QueryRow(`SELECT id, tenant_id, team_id, name, role FROM org_member
WHERE token_hash = ? AND revoked_at IS NULL`, hashToken(rawToken)).
		Scan(&op.ID, &op.TenantID, &team, &op.Name, &op.Role)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Operator{}, domain.ErrNotFound
	}
	op.TeamID = team.String
	return op, err
}

func (o *Org) RevokeMember(id string) (bool, error) {
	res, err := o.db.sql.Exec(
		`UPDATE org_member SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`,
		time.Now().UnixNano(), id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (o *Org) TeamExists(tenantID, teamID string) (bool, error) {
	var n int
	err := o.db.sql.QueryRow(`SELECT count(*) FROM org_team WHERE id = ? AND tenant_id = ?`,
		teamID, tenantID).Scan(&n)
	return n > 0, err
}

func (o *Org) IsEmpty() (bool, error) {
	var n int
	err := o.db.sql.QueryRow(`SELECT count(*) FROM org_tenant`).Scan(&n)
	return n == 0, err
}

func (o *Org) Credential(username string) (domain.Credential, error) {
	var c domain.Credential
	var team, hash sql.NullString
	var revoked sql.NullInt64
	err := o.db.sql.QueryRow(`SELECT id, tenant_id, team_id, name, role, password_hash,
session_epoch, revoked_at FROM org_member WHERE username = ?`,
		strings.ToLower(strings.TrimSpace(username))).
		Scan(&c.MemberID, &c.TenantID, &team, &c.Name, &c.Role, &hash, &c.Epoch, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return c, domain.ErrNotFound
	}
	if err != nil {
		return c, err
	}
	c.TeamID, c.PasswordHash = team.String, hash.String
	if revoked.Valid {
		t := fromNanos(revoked.Int64)
		c.RevokedAt = &t
	}
	return c, nil
}

func (o *Org) CredentialByMember(memberID string) (domain.Credential, error) {
	var c domain.Credential
	var team, hash sql.NullString
	var revoked sql.NullInt64
	err := o.db.sql.QueryRow(`SELECT id, tenant_id, team_id, name, role, password_hash,
session_epoch, revoked_at FROM org_member WHERE id = ?`, memberID).
		Scan(&c.MemberID, &c.TenantID, &team, &c.Name, &c.Role, &hash, &c.Epoch, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return c, domain.ErrNotFound
	}
	if err != nil {
		return c, err
	}
	c.TeamID, c.PasswordHash = team.String, hash.String
	if revoked.Valid {
		t := fromNanos(revoked.Int64)
		c.RevokedAt = &t
	}
	return c, nil
}

func (o *Org) UsernameOf(memberID string) (string, error) {
	var name sql.NullString
	err := o.db.sql.QueryRow(`SELECT username FROM org_member WHERE id = ?`, memberID).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) || !name.Valid {
		return "", domain.ErrNotFound
	}
	return name.String, err
}

func (o *Org) SetCredential(memberID, username, passwordHash string) error {
	_, err := o.db.sql.Exec(
		`UPDATE org_member SET username = ?, password_hash = ? WHERE id = ?`,
		strings.ToLower(strings.TrimSpace(username)), passwordHash, memberID)
	return err
}

func (o *Org) UpdatePassword(memberID, hash string) error {
	_, err := o.db.sql.Exec(`UPDATE org_member SET password_hash = ? WHERE id = ?`, hash, memberID)
	return err
}

// CreateSession 建后台会话，返回明文 sid（库里只存摘要）。
func (o *Org) CreateSession(memberID, csrf string, expiresAt time.Time) (string, error) {
	var epoch int
	if err := o.db.sql.QueryRow(`SELECT session_epoch FROM org_member WHERE id = ?`, memberID).
		Scan(&epoch); err != nil {
		return "", err
	}
	sid := randomHex(24)
	_, err := o.db.sql.Exec(`INSERT INTO org_session
(sid_hash, member_id, csrf_token, epoch, created_at, expires_at) VALUES (?,?,?,?,?,?)`,
		hashToken(sid), memberID, csrf, epoch, time.Now().UnixNano(), expiresAt.UnixNano())
	return sid, err
}

// FindSession 过期、被撤销、或 epoch 落后（改过口令）的会话一律返回不存在。
func (o *Org) FindSession(rawSID string) (domain.SessionInfo, error) {
	var info domain.SessionInfo
	var op domain.Operator
	var team sql.NullString
	var expires int64
	err := o.db.sql.QueryRow(`SELECT m.id, m.tenant_id, m.team_id, m.name, m.role, s.csrf_token, s.expires_at
FROM org_session s JOIN org_member m ON m.id = s.member_id
WHERE s.sid_hash = ? AND s.revoked_at IS NULL AND s.expires_at > ?
  AND s.epoch = m.session_epoch AND m.revoked_at IS NULL`,
		hashToken(rawSID), time.Now().UnixNano()).
		Scan(&op.ID, &op.TenantID, &team, &op.Name, &op.Role, &info.CSRFToken, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return info, domain.ErrNotFound
	}
	if err != nil {
		return info, err
	}
	op.TeamID = team.String
	info.Operator = op
	info.ExpiresAt = fromNanos(expires)
	return info, nil
}

func (o *Org) RevokeSession(rawSID string) (bool, error) {
	res, err := o.db.sql.Exec(
		`UPDATE org_session SET revoked_at = ? WHERE sid_hash = ? AND revoked_at IS NULL`,
		time.Now().UnixNano(), hashToken(rawSID))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (o *Org) RevokeSessionsOf(memberID string) error {
	_, err := o.db.sql.Exec(
		`UPDATE org_session SET revoked_at = ? WHERE member_id = ? AND revoked_at IS NULL`,
		time.Now().UnixNano(), memberID)
	return err
}

func (o *Org) BumpEpoch(memberID string) error {
	_, err := o.db.sql.Exec(
		`UPDATE org_member SET session_epoch = session_epoch + 1 WHERE id = ?`, memberID)
	return err
}

func (o *Org) RecordLogin(username string, ok bool, reason string) error {
	_, err := o.db.sql.Exec(`INSERT INTO org_login_attempt (username, ok, reason, at) VALUES (?,?,?,?)`,
		strings.ToLower(strings.TrimSpace(username)), boolInt(ok), nullText(reason), time.Now().UnixNano())
	return err
}

func (o *Org) LoginAttempts(limit int) ([]domain.LoginAttempt, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := o.db.sql.Query(
		`SELECT username, ok, reason, at FROM org_login_attempt ORDER BY at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.LoginAttempt, 0, limit)
	for rows.Next() {
		var a domain.LoginAttempt
		var ok int
		var reason sql.NullString
		var at int64
		if err := rows.Scan(&a.Username, &ok, &reason, &at); err != nil {
			return nil, err
		}
		a.OK, a.Reason, a.At = ok == 1, reason.String, fromNanos(at)
		out = append(out, a)
	}
	return out, rows.Err()
}

// Bootstrap 在空库里建租户、团队与第一个管理员，并设好登录名与口令摘要。
func (o *Org) Bootstrap(tenantName, username, passwordHash string) error {
	tenants, err := o.Tenants()
	if err != nil {
		return err
	}
	var tenantID string
	if len(tenants) == 0 {
		t, err := o.CreateTenant(tenantName)
		if err != nil {
			return err
		}
		tenantID = t.ID
	} else {
		tenantID = tenants[0].ID
	}
	teams, err := o.Teams(tenantID)
	if err != nil {
		return err
	}
	var teamID string
	if len(teams) == 0 {
		tm, err := o.CreateTeam(tenantID, "默认团队")
		if err != nil {
			return err
		}
		teamID = tm.ID
	} else {
		teamID = teams[0].ID
	}
	m, _, err := o.CreateMember(tenantID, teamID, "管理员", domain.RoleAdmin)
	if err != nil {
		return err
	}
	if err := o.SetCredential(m.ID, username, passwordHash); err != nil {
		return err
	}
	return nil
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

var _ domain.OrgStore = (*Org)(nil)
