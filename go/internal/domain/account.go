package domain

import (
	"strings"
	"time"
)

// Account 只存"能证明你是你"的最小集合，不存任何心理字段。
//
// 心理记录仍归 UserID（设备），AccountID 是第二把钥匙：账号可以注销，会话不必随之消失；
// 会话也可以不属任何账号（匿名模式）。
type Account struct {
	ID             string     `json:"id"`
	Email          string     `json:"email"`
	PasswordHash   string     `json:"-"`
	DisplayName    string     `json:"displayName"`
	CreatedAt      time.Time  `json:"createdAt"`
	LastLoginAt    *time.Time `json:"lastLoginAt,omitempty"`
	TokenEpoch     int        `json:"tokenEpoch"`
	RecoveryHash   string     `json:"-"`
	RecoveryUsedAt *time.Time `json:"recoveryUsedAt,omitempty"`
}

// WithLastLogin 返回刷过登录时间的副本。
func (a Account) WithLastLogin(at time.Time) Account {
	a.LastLoginAt = &at
	return a
}

// WithPassword 改口令：同时把令牌代数推进一格，旧令牌随即失效。
func (a Account) WithPassword(hash string, epoch int) Account {
	a.PasswordHash = hash
	a.TokenEpoch = epoch
	return a
}

// WithTokenEpoch 只推进代数，不动口令（退出其他设备）。
func (a Account) WithTokenEpoch(epoch int) Account {
	a.TokenEpoch = epoch
	return a
}

// WithRecovery 换一枚新的恢复码；旧码同时作废。
func (a Account) WithRecovery(hash string) Account {
	a.RecoveryHash = hash
	a.RecoveryUsedAt = nil
	return a
}

// WithRecoveredPassword 用恢复码重置口令：恢复码一次性，用后立刻作废。
func (a Account) WithRecoveredPassword(hash string, epoch int, usedAt time.Time) Account {
	a.PasswordHash = hash
	a.TokenEpoch = epoch
	a.RecoveryUsedAt = &usedAt
	return a
}

// EmergencyContact 只在安全暂停时的危机卡片里回显，不参与任何判断。
type EmergencyContact struct {
	Name     string `json:"name,omitempty"`
	Phone    string `json:"phone,omitempty"`
	Relation string `json:"relation,omitempty"`
}

// Absent 判断三个字段是不是都没填。
func (c EmergencyContact) Absent() bool {
	return c.Name == "" && c.Phone == "" && c.Relation == ""
}

// Sanitized 只做清洗，不做格式校验——校验失败不该让人填不进去。
func (c EmergencyContact) Sanitized() EmergencyContact {
	return EmergencyContact{
		Name:     text(c.Name, 32),
		Phone:    cleanPhoneText(c.Phone),
		Relation: text(c.Relation, 16),
	}
}

func text(v string, max int) string {
	t := strings.TrimSpace(v)
	if t == "" {
		return ""
	}
	if r := []rune(t); len(r) > max {
		return string(r[:max])
	}
	return t
}

func cleanPhoneText(v string) string {
	var b strings.Builder
	for _, r := range v {
		if (r >= '0' && r <= '9') || r == '+' || r == '-' || r == ' ' {
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	if r := []rune(out); len(r) > 32 {
		return string(r[:32])
	}
	return out
}

// 角色。
const (
	RoleAdmin    = "admin"
	RoleOperator = "operator"
	RoleReviewer = "reviewer"
	RoleViewer   = "viewer"
)

// Perm 是一件具体的事，而不是角色名。
// 按"能做什么"写，权限矩阵只有一处；加角色不必回头找每个控制器。
type Perm string

const (
	PermManageMembers   Perm = "MANAGE_MEMBERS"
	PermOpsContent      Perm = "OPS_CONTENT"
	PermContentReview   Perm = "CONTENT_REVIEW"
	PermSessionsRead    Perm = "SESSIONS_READ"
	PermSessionsContent Perm = "SESSIONS_CONTENT"
	PermView            Perm = "VIEW"
)

// Label 是给人看的权限名。
func (p Perm) Label() string {
	switch p {
	case PermManageMembers:
		return "成员管理"
	case PermOpsContent:
		return "运营内容"
	case PermContentReview:
		return "内容审核"
	case PermSessionsRead:
		return "会话列表"
	case PermSessionsContent:
		return "会话原文"
	default:
		return "查看"
	}
}

// Operator 是签字的责任主体。名字来自令牌解析出的成员记录，不由请求方自称。
type Operator struct {
	ID       string `json:"id"`
	TenantID string `json:"tenantId"`
	TeamID   string `json:"teamId,omitempty"`
	Name     string `json:"name"`
	Role     string `json:"role"`
}

// Allows 判断这个身份能不能做某件事。
// 管理员对所有事放行：组织里只剩一个人时，不能让系统把自己锁在门外。
func (o Operator) Allows(p Perm) bool {
	if o.Role == RoleAdmin {
		return true
	}
	switch p {
	case PermView, PermSessionsRead:
		return true
	case PermSessionsContent:
		return false
	case PermOpsContent:
		return o.Role == RoleOperator
	case PermContentReview:
		return o.Role == RoleReviewer
	case PermManageMembers:
		return false
	}
	return false
}

// IsReadOnly 用于"写操作一律拒绝"的第一道闸。
func (o Operator) IsReadOnly() bool { return o.Role == RoleViewer }

// RoleLabel 返回中文角色名。
func (o Operator) RoleLabel() string {
	switch o.Role {
	case RoleAdmin:
		return "管理员"
	case RoleOperator:
		return "运营"
	case RoleReviewer:
		return "审核"
	case RoleViewer:
		return "只读"
	}
	if o.Role == "" {
		return "未分配"
	}
	return o.Role
}

// Display 返回署名；没填名字时用"未署名"，而不是空串。
func (o Operator) Display() string {
	if strings.TrimSpace(o.Name) == "" {
		return "未署名"
	}
	return o.Name
}

// Scopes 把身份翻译成与文档 ACL 同一套语法，可见性判断只有一份实现。
func (o Operator) Scopes() map[string]bool {
	out := map[string]bool{}
	if o.TenantID != "" {
		out["tenant:"+o.TenantID] = true
	}
	if o.TeamID != "" {
		out["team:"+o.TeamID] = true
	}
	return out
}

// ---- 组织域 ----

type Tenant struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
}

type Team struct {
	ID        string    `json:"id"`
	TenantID  string    `json:"tenantId"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
}

type Member struct {
	ID        string     `json:"id"`
	TenantID  string     `json:"tenantId"`
	TeamID    string     `json:"teamId,omitempty"`
	Name      string     `json:"name"`
	Role      string     `json:"role"`
	CreatedAt time.Time  `json:"createdAt"`
	RevokedAt *time.Time `json:"revokedAt,omitempty"`
}

// Credential 是"能不能登录"的结果，与成员本身分开。
type Credential struct {
	MemberID     string
	TenantID     string
	TeamID       string
	Name         string
	Role         string
	PasswordHash string
	Epoch        int
	RevokedAt    *time.Time
}

// ToOperator 转成权限判断用的身份。
func (c Credential) ToOperator() Operator {
	return Operator{ID: c.MemberID, TenantID: c.TenantID, TeamID: c.TeamID, Name: c.Name, Role: c.Role}
}

// SessionInfo 是后台会话：登出要能立刻生效，所以落库而不是签在 cookie 里。
type SessionInfo struct {
	Operator  Operator
	CSRFToken string
	ExpiresAt time.Time
}

// LoginAttempt 登录留痕：成功也要记，否则出了事答不出"最后一次正常登录是什么时候"。
type LoginAttempt struct {
	Username string    `json:"username"`
	OK       bool      `json:"ok"`
	Reason   string    `json:"reason,omitempty"`
	At       time.Time `json:"at"`
}
