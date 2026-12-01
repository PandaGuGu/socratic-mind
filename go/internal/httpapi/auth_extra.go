package httpapi

import (
	"crypto/rand"
	"net/http"
	"strings"
	"time"

	"github.com/socraticmind/psychd/internal/domain"
)

// 恢复码字母表：去掉容易看错的 0/O、1/I。
const recoveryAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"

func generateRecoveryCode() string {
	const length = 12
	var b strings.Builder
	for i := 0; i < length; i++ {
		if i > 0 && i%4 == 0 {
			b.WriteByte('-')
		}
		b.WriteByte(recoveryAlphabet[int(randomByte())%len(recoveryAlphabet)])
	}
	return b.String()
}

func randomByte() byte {
	var b [1]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("随机数生成失败：" + err.Error())
	}
	return b[0]
}

// normalizeRecoveryCode 去掉分隔符并转大写：用户抄错一个横线不该被拒。
func normalizeRecoveryCode(code string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(code) {
		if (r >= '0' && r <= '9') || (r >= 'A' && r <= 'Z') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ---- 账号：联系方式 ----

func (s *Server) accountContactGet(w http.ResponseWriter, r *http.Request) {
	acc, _, err := s.requireAccount(r)
	if err != nil {
		writeError(w, err)
		return
	}
	contact, _ := s.ext().Accounts.FindContact(acc.ID)
	writeJSON(w, http.StatusOK, contact)
}

func (s *Server) accountContactPut(w http.ResponseWriter, r *http.Request) {
	acc, _, err := s.requireAccount(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in domain.EmergencyContact
	if err := decodeJSON(r, &in); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	clean := in.Sanitized()
	if err := s.ext().Accounts.SaveContact(acc.ID, clean); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, clean)
}

// ---- 账号：口令与令牌 ----

type passwordChangeRequest struct {
	CurrentPassword string `json:"currentPassword"`
	NewPassword     string `json:"newPassword"`
}

func (s *Server) accountPassword(w http.ResponseWriter, r *http.Request) {
	acc, who, err := s.requireAccount(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var req passwordChangeRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	if !checkPassword(req.CurrentPassword, acc.PasswordHash) {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "当前口令不对"})
		return
	}
	if !acceptablePassword(req.NewPassword) {
		writeJSON(w, http.StatusUnprocessableEntity,
			apiError{Code: "INVALID_ARGUMENT", Message: "新口令至少 8 位，且不超过 256 字节"})
		return
	}
	epoch := acc.TokenEpoch + 1
	acc = acc.WithPassword(hashPassword(req.NewPassword), epoch)
	if err := s.ext().Accounts.UpdateSecurity(acc); err != nil {
		writeError(w, err)
		return
	}
	token := s.tokens.IssueAccount(who.UserID, acc.ID, epoch)
	w.Header().Set("X-User-Token", token)
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "account": viewOfAccount(acc)})
}

// logoutOthers 只推进令牌代数：不需要维护一张令牌表，旧令牌自然失效。
func (s *Server) accountLogoutAll(w http.ResponseWriter, r *http.Request) {
	acc, who, err := s.requireAccount(r)
	if err != nil {
		writeError(w, err)
		return
	}
	epoch := acc.TokenEpoch + 1
	acc = acc.WithTokenEpoch(epoch)
	if err := s.ext().Accounts.UpdateSecurity(acc); err != nil {
		writeError(w, err)
		return
	}
	token := s.tokens.IssueAccount(who.UserID, acc.ID, epoch)
	w.Header().Set("X-User-Token", token)
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "account": viewOfAccount(acc)})
}

// ---- 账号：恢复码 ----

func (s *Server) accountRecoveryCode(w http.ResponseWriter, r *http.Request) {
	acc, _, err := s.requireAccount(r)
	if err != nil {
		writeError(w, err)
		return
	}
	code := generateRecoveryCode()
	acc = acc.WithRecovery(hashPassword(normalizeRecoveryCode(code)))
	if err := s.ext().Accounts.UpdateSecurity(acc); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"recoveryCode": code,
		"note": "这串码只显示这一次，请抄在纸上；忘了口令时用它重置。"})
}

type recoverRequest struct {
	Email        string `json:"email"`
	RecoveryCode string `json:"recoveryCode"`
	NewPassword  string `json:"newPassword"`
}

func (s *Server) accountRecover(w http.ResponseWriter, r *http.Request) {
	if !s.limiter.Allow("recover:"+ipOf(r), 10, time.Minute) {
		writeError(w, errRateLimited)
		return
	}
	var req recoverRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	acc, err := s.ext().Accounts.FindByEmail(email)
	code := normalizeRecoveryCode(req.RecoveryCode)
	if err != nil || code == "" || acc.RecoveryHash == "" || acc.RecoveryUsedAt != nil ||
		!checkPassword(code, acc.RecoveryHash) {
		writeJSON(w, http.StatusUnprocessableEntity,
			apiError{Code: "INVALID_ARGUMENT", Message: "邮箱或恢复码不对"})
		return
	}
	if !acceptablePassword(req.NewPassword) {
		writeJSON(w, http.StatusUnprocessableEntity,
			apiError{Code: "INVALID_ARGUMENT", Message: "新口令至少 8 位，且不超过 256 字节"})
		return
	}
	epoch := acc.TokenEpoch + 1
	acc = acc.WithRecoveredPassword(hashPassword(req.NewPassword), epoch, time.Now().UTC())
	if err := s.ext().Accounts.UpdateSecurity(acc); err != nil {
		writeError(w, err)
		return
	}
	who, _ := s.identity(r, false)
	deviceID := who.UserID
	if deviceID == "" {
		deviceID = s.tokens.NewUserID()
	}
	token := s.tokens.IssueAccount(deviceID, acc.ID, epoch)
	w.Header().Set("X-User-Token", token)
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "account": viewOfAccount(acc)})
}

// ---- 账号：注销 ----

func (s *Server) accountDelete(w http.ResponseWriter, r *http.Request) {
	acc, _, err := s.requireAccount(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil || req.Password == "" {
		writeJSON(w, http.StatusUnprocessableEntity,
			apiError{Code: "INVALID_ARGUMENT", Message: "请输入口令以确认注销"})
		return
	}
	if !checkPassword(req.Password, acc.PasswordHash) {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "口令不对"})
		return
	}
	// 注销前把会话还给设备：账号可以消失，记录不必随之消失。
	released, _ := s.store.ReleaseAccount(acc.ID)
	if err := s.ext().Accounts.Delete(acc.ID); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "released": released})
}

// ---- 词库的校验 / 恢复默认 / 回滚 ----

func (s *Server) lexiconValidate(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	var req struct {
		Entries []struct {
			Scope    string `json:"scope"`
			Category string `json:"category"`
			Action   string `json:"action"`
			Word     string `json:"word"`
		} `json:"entries"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	var errs []string
	seen := map[string]bool{}
	for i, e := range req.Entries {
		word := strings.TrimSpace(e.Word)
		if word == "" {
			errs = append(errs, "第 "+itoa(i+1)+" 条没有词")
			continue
		}
		switch strings.ToLower(e.Scope) {
		case "in", "out", "both", "":
		default:
			errs = append(errs, "「"+word+"」的 scope 只能是 in / out / both")
		}
		switch strings.ToLower(e.Action) {
		case "block", "mask", "review", "":
		default:
			errs = append(errs, "「"+word+"」的 action 只能是 block / mask / review")
		}
		if seen[word] {
			errs = append(errs, "「"+word+"」重复")
		}
		seen[word] = true
	}
	if errs == nil {
		errs = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": len(errs) == 0, "errors": errs})
}

func (s *Server) lexiconReset(w http.ResponseWriter, r *http.Request) {
	op, ok := s.requireInternal(w, r, domain.PermOpsContent)
	if !ok {
		return
	}
	if err := s.ext().Runtime.ResetLexicon(s.lexiconBaseline, op.Display()); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(s.ext().Runtime.LexiconEntries())})
}

func (s *Server) lexiconRollback(w http.ResponseWriter, r *http.Request) {
	op, ok := s.requireInternal(w, r, domain.PermOpsContent)
	if !ok {
		return
	}
	var req struct {
		Version int `json:"version"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	if err := s.ext().Runtime.Rollback("lexicon", req.Version, op.Display()); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- 知识审核列表 ----

func (s *Server) knowledgeReviews(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	e := s.ext()
	out := []any{}
	if e != nil && e.Reviews != nil {
		if list, err := e.Reviews.All(); err == nil {
			for _, v := range list {
				out = append(out, v)
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}
