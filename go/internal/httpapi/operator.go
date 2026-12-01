package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/socraticmind/psychd/internal/domain"
)

// 后台会话的 cookie 名与 CSRF 头。会话落库而不是签在 cookie 里：登出要能立刻生效。
const (
	sidCookie  = "sm_sid"
	csrfCookie = "sm_csrf"
	csrfHeader = "X-CSRF-Token"
	sessionTTL = 8 * time.Hour
)

var (
	errLoginFailed = errors.New("用户名或口令不对")
	errPassword    = errors.New("口令不符合要求")
	errForbidden   = errors.New("当前身份不能做这件事")
)

func randomToken(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		panic("随机数生成失败：" + err.Error())
	}
	return hex.EncodeToString(buf)
}

func cookieValue(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	return c.Value
}

func setCookie(w http.ResponseWriter, name, value string, httpOnly bool) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: value, Path: "/", HttpOnly: httpOnly,
		SameSite: http.SameSiteLaxMode, MaxAge: int(sessionTTL.Seconds()),
	})
}

// operatorFrom 解析后台身份：先看会话 cookie，再看操作者令牌。
func (s *Server) operatorFrom(r *http.Request) (domain.Operator, bool) {
	e := s.ext()
	if e == nil || e.Org == nil {
		return domain.Operator{}, false
	}
	if sid := cookieValue(r, sidCookie); sid != "" {
		if info, err := e.Org.FindSession(sid); err == nil {
			return info.Operator, true
		}
	}
	token := r.Header.Get("X-Operator-Token")
	if op, err := e.Org.FindByToken(token); err == nil {
		return op, true
	}
	return domain.Operator{}, false
}

// internalTokenOK 判断这把"破窗钥匙"对不对。它证明"来自内部"，不证明"你是谁"。
func (s *Server) internalTokenOK(r *http.Request) bool {
	if s.internalToken == "" {
		return false
	}
	provided := r.Header.Get("X-Internal-Token")
	if provided == "" {
		provided = r.URL.Query().Get("token")
	}
	return provided != "" && subtleEqual(provided, s.internalToken)
}

func subtleEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := 0; i < len(a); i++ {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}

// requireInternal 是后台接口的统一闸门：内部令牌或操作者身份，二选一；
// 写操作还要过 CSRF（走 cookie 时）与职责校验。
func (s *Server) requireInternal(w http.ResponseWriter, r *http.Request, perm domain.Perm) (domain.Operator, bool) {
	op, hasOperator := s.operatorFrom(r)
	if !hasOperator && !s.internalTokenOK(r) {
		writeJSON(w, http.StatusUnauthorized,
			apiError{Code: "UNAUTHORIZED", Message: "需要登录或内部令牌"})
		return domain.Operator{}, false
	}
	safe := r.Method == http.MethodGet || r.Method == http.MethodHead
	if hasOperator && !safe {
		// 走 cookie 的写操作必须带 CSRF；用令牌的请求本来就带不出来 cookie，放行。
		if cookieValue(r, sidCookie) != "" {
			expected, err := s.csrfOf(r)
			if err != nil || expected == "" || expected != r.Header.Get(csrfHeader) {
				writeJSON(w, http.StatusForbidden,
					apiError{Code: "CSRF", Message: "缺少或错误的 CSRF 令牌，请刷新页面后重试"})
				return domain.Operator{}, false
			}
		}
		if op.IsReadOnly() {
			writeJSON(w, http.StatusForbidden,
				apiError{Code: "READ_ONLY", Message: "当前操作者只有只读权限，不能签署或修改"})
			return domain.Operator{}, false
		}
	}
	if hasOperator && perm != "" && !op.Allows(perm) {
		writeJSON(w, http.StatusForbidden, apiError{Code: "ROLE_FORBIDDEN",
			Message: "这个操作需要「" + perm.Label() + "」职责，当前身份是" + op.RoleLabel() + "，不在其内"})
		return domain.Operator{}, false
	}
	return op, true
}

func (s *Server) csrfOf(r *http.Request) (string, error) {
	e := s.ext()
	if e == nil || e.Org == nil {
		return "", domain.ErrNotFound
	}
	if sid := cookieValue(r, sidCookie); sid != "" {
		info, err := e.Org.FindSession(sid)
		if err != nil {
			return "", err
		}
		return info.CSRFToken, nil
	}
	return "", domain.ErrNotFound
}

// ---- 后台登录 ----

type operatorLoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) operatorLogin(w http.ResponseWriter, r *http.Request) {
	e := s.ext()
	if e == nil || e.Org == nil {
		writeJSON(w, http.StatusConflict,
			map[string]any{"error": "组织模式未开启，后台仍用令牌访问"})
		return
	}
	var req operatorLoginRequest
	if err := decodeJSON(r, &req); err != nil || strings.TrimSpace(req.Username) == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "用户名或口令不对"})
		return
	}
	if !s.limiter.Allow("operator-login:"+req.Username, 5, time.Minute) {
		_ = e.Org.RecordLogin(req.Username, false, "rate_limited")
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "尝试太频繁，等一分钟再试"})
		return
	}
	cred, err := e.Org.Credential(req.Username)
	if err != nil || cred.PasswordHash == "" || cred.RevokedAt != nil {
		_ = e.Org.RecordLogin(req.Username, false, "no_such_account")
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": errLoginFailed.Error()})
		return
	}
	if !checkPassword(req.Password, cred.PasswordHash) {
		_ = e.Org.RecordLogin(req.Username, false, "bad_password")
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": errLoginFailed.Error()})
		return
	}
	csrf := randomToken(24)
	sid, err := e.Org.CreateSession(cred.MemberID, csrf, time.Now().UTC().Add(sessionTTL))
	if err != nil {
		writeError(w, err)
		return
	}
	setCookie(w, sidCookie, sid, true)
	setCookie(w, csrfCookie, csrf, false)
	_ = e.Org.RecordLogin(req.Username, true, "")
	op := cred.ToOperator()
	writeJSON(w, http.StatusOK, map[string]any{"user": operatorWho(op)})
}

func operatorWho(op domain.Operator) map[string]any {
	return map[string]any{"id": op.ID, "name": op.Display(), "role": op.Role,
		"tenantId": op.TenantID, "teamId": op.TeamID}
}

func (s *Server) operatorLogout(w http.ResponseWriter, r *http.Request) {
	if e := s.ext(); e != nil && e.Org != nil {
		if sid := cookieValue(r, sidCookie); sid != "" {
			_, _ = e.Org.RevokeSession(sid)
		}
	}
	setCookie(w, sidCookie, "", true)
	setCookie(w, csrfCookie, "", false)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) operatorMe(w http.ResponseWriter, r *http.Request) {
	if op, ok := s.operatorFrom(r); ok {
		out := map[string]any{"user": operatorWho(op)}
		if csrf, err := s.csrfOf(r); err == nil && csrf != "" {
			out["csrfToken"] = csrf
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "未登录"})
}

type operatorPasswordRequest struct {
	OldPassword string `json:"oldPassword"`
	NewPassword string `json:"newPassword"`
}

func (s *Server) operatorPassword(w http.ResponseWriter, r *http.Request) {
	e := s.ext()
	if e == nil || e.Org == nil {
		writeError(w, errNotImplemented)
		return
	}
	op, ok := s.operatorFrom(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "未登录"})
		return
	}
	var req operatorPasswordRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是合法 JSON"})
		return
	}
	cred, err := e.Org.Credential(op.ID)
	if err != nil {
		cred, err = e.Org.CredentialByMember(op.ID)
	}
	if err != nil || cred.PasswordHash == "" || !checkPassword(req.OldPassword, cred.PasswordHash) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "原口令不对"})
		return
	}
	if !acceptablePassword(req.NewPassword) || allDigits(req.NewPassword) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "新口令至少 8 位，且不能是纯数字"})
		return
	}
	if err := e.Org.UpdatePassword(op.ID, hashPassword(req.NewPassword)); err != nil {
		writeError(w, err)
		return
	}
	_ = e.Org.BumpEpoch(op.ID)
	_ = e.Org.RevokeSessionsOf(op.ID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "note": "口令已改，所有设备已下线，请重新登录"})
}

func allDigits(s string) bool {
	if s == "" {
		return true
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func (s *Server) operatorLoginAttempts(w http.ResponseWriter, r *http.Request) {
	e := s.ext()
	if e == nil || e.Org == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	list, err := e.Org.LoginAttempts(50)
	if err != nil {
		writeError(w, err)
		return
	}
	if list == nil {
		list = []domain.LoginAttempt{}
	}
	writeJSON(w, http.StatusOK, list)
}

// ---- 成员 ----

type memberView struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Role        string `json:"role"`
	RoleLabel   string `json:"roleLabel"`
	Username    string `json:"username,omitempty"`
	HasPassword bool   `json:"hasPassword"`
	CreatedAt   string `json:"createdAt,omitempty"`
	RevokedAt   string `json:"revokedAt,omitempty"`
}

func (s *Server) membersList(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermManageMembers); !ok {
		return
	}
	e := s.ext()
	tenant, err := s.tenantOf(e)
	if err != nil {
		writeError(w, err)
		return
	}
	list, err := e.Org.Members(tenant)
	if err != nil {
		writeError(w, err)
		return
	}
	out := make([]memberView, 0, len(list))
	for _, m := range list {
		out = append(out, s.viewOfMember(m))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) viewOfMember(m domain.Member) memberView {
	e := s.ext()
	v := memberView{ID: m.ID, Name: m.Name, Role: m.Role,
		RoleLabel: domain.Operator{Role: m.Role}.RoleLabel(),
		CreatedAt: m.CreatedAt.Format(time.RFC3339)}
	if e != nil && e.Org != nil {
		if name, err := e.Org.UsernameOf(m.ID); err == nil {
			v.Username = name
		}
		if cred, err := e.Org.CredentialByMember(m.ID); err == nil && cred.PasswordHash != "" {
			v.HasPassword = true
		}
	}
	if m.RevokedAt != nil {
		v.RevokedAt = m.RevokedAt.Format(time.RFC3339)
	}
	return v
}

func (s *Server) tenantOf(e *Extras) (string, error) {
	if e == nil || e.Org == nil {
		return "", errNotImplemented
	}
	tenants, err := e.Org.Tenants()
	if err != nil {
		return "", err
	}
	if len(tenants) == 0 {
		return "", errors.New("还没有租户，先启动一次让播种脚本建一个")
	}
	return tenants[0].ID, nil
}

type memberCreateRequest struct {
	Name     string `json:"name"`
	Role     string `json:"role"`
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) membersCreate(w http.ResponseWriter, r *http.Request) {
	op, ok := s.requireInternal(w, r, domain.PermManageMembers)
	if !ok {
		return
	}
	e := s.ext()
	var req memberCreateRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	role := strings.ToLower(strings.TrimSpace(req.Role))
	switch role {
	case domain.RoleAdmin, domain.RoleOperator, domain.RoleReviewer, domain.RoleViewer:
	default:
		writeJSON(w, http.StatusUnprocessableEntity,
			apiError{Code: "INVALID_ARGUMENT", Message: "角色必须是 admin / operator / reviewer / viewer"})
		return
	}
	username := strings.TrimSpace(req.Username)
	if len(username) < 3 || len(username) > 64 {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "登录名 3–64 位"})
		return
	}
	if _, err := e.Org.Credential(username); err == nil {
		writeJSON(w, http.StatusConflict, apiError{Code: "CONFLICT", Message: "登录名已被占用：" + username})
		return
	}
	if !acceptablePassword(req.Password) || allDigits(req.Password) {
		writeJSON(w, http.StatusUnprocessableEntity,
			apiError{Code: "INVALID_ARGUMENT", Message: "口令至少 8 位，且不能是纯数字"})
		return
	}
	tenant, err := s.tenantOf(e)
	if err != nil {
		writeError(w, err)
		return
	}
	m, token, err := e.Org.CreateMember(tenant, op.TeamID, strings.TrimSpace(req.Name), role)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := e.Org.SetCredential(m.ID, username, hashPassword(req.Password)); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"member": s.viewOfMember(m), "token": token,
		"note": "口令请当面或私下转交；令牌只显示这一次，用于脚本调用",
	})
}

func (s *Server) membersRevoke(w http.ResponseWriter, r *http.Request) {
	op, ok := s.requireInternal(w, r, domain.PermManageMembers)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if op.ID == id {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "不能撤销自己的账号"})
		return
	}
	e := s.ext()
	if _, err := e.Org.RevokeMember(id); err != nil {
		writeError(w, err)
		return
	}
	_ = e.Org.RevokeSessionsOf(id)
	for _, m := range s.memberListOrEmpty() {
		if m.ID == id {
			writeJSON(w, http.StatusOK, s.viewOfMember(m))
			return
		}
	}
	writeJSON(w, http.StatusNotFound, apiError{Code: "NOT_FOUND", Message: "成员不存在"})
}

func (s *Server) memberListOrEmpty() []domain.Member {
	e := s.ext()
	tenant, err := s.tenantOf(e)
	if err != nil {
		return nil
	}
	list, _ := e.Org.Members(tenant)
	return list
}

func (s *Server) membersPassword(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermManageMembers); !ok {
		return
	}
	e := s.ext()
	id := r.PathValue("id")
	var req struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	if !acceptablePassword(req.Password) || allDigits(req.Password) {
		writeJSON(w, http.StatusUnprocessableEntity,
			apiError{Code: "INVALID_ARGUMENT", Message: "口令至少 8 位，且不能是纯数字"})
		return
	}
	if _, err := e.Org.CredentialByMember(id); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity,
			apiError{Code: "INVALID_ARGUMENT", Message: "这个成员还没有登录名，先设一个"})
		return
	}
	if err := e.Org.UpdatePassword(id, hashPassword(req.Password)); err != nil {
		writeError(w, err)
		return
	}
	_ = e.Org.BumpEpoch(id)
	_ = e.Org.RevokeSessionsOf(id)
	for _, m := range s.memberListOrEmpty() {
		if m.ID == id {
			writeJSON(w, http.StatusOK, s.viewOfMember(m))
			return
		}
	}
	writeJSON(w, http.StatusNotFound, apiError{Code: "NOT_FOUND", Message: "成员不存在"})
}
