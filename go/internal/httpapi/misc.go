package httpapi

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/socraticmind/psychd/internal/agent"
	"github.com/socraticmind/psychd/internal/domain"
)

// ---- 分享链接 ----

func (s *Server) createShare(w http.ResponseWriter, r *http.Request) {
	who, ok := s.identity(r, true)
	if !ok {
		writeError(w, errUnauthorized)
		return
	}
	id := r.PathValue("id")
	if _, err := s.owned(id, who); err != nil {
		writeError(w, err)
		return
	}
	e := s.ext()
	if e == nil || e.Shares == nil {
		writeError(w, errNotImplemented)
		return
	}
	var req struct {
		TTLHours int `json:"ttlHours"`
	}
	_ = decodeJSON(r, &req)
	hours := req.TTLHours
	if hours <= 0 {
		hours = 24
	}
	if hours > 24*7 {
		hours = 24 * 7
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		writeError(w, err)
		return
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := time.Now().UTC()
	expires := now.Add(time.Duration(hours) * time.Hour)
	if err := e.Shares.Save(domain.ShareLink{
		TokenHash: sha256Hex(token), SessionID: id, OwnerUserID: who.UserID,
		CreatedAt: now, ExpiresAt: expires,
	}); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": "/share/?t=" + token, "expiresAt": expires})
}

func (s *Server) revokeSharesHandler(w http.ResponseWriter, r *http.Request) {
	who, ok := s.identity(r, true)
	if !ok {
		writeError(w, errUnauthorized)
		return
	}
	id := r.PathValue("id")
	if _, err := s.owned(id, who); err != nil {
		writeError(w, err)
		return
	}
	e := s.ext()
	if e == nil || e.Shares == nil {
		writeError(w, errNotImplemented)
		return
	}
	n, err := e.Shares.RevokeBySession(id, who.UserID, time.Now().UTC())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revoked": n})
}

// ---- 导出 ----

func (s *Server) exportMe(w http.ResponseWriter, r *http.Request) {
	who, ok := s.identity(r, true)
	if !ok {
		writeError(w, errUnauthorized)
		return
	}
	if !s.limiter.Allow("export:"+who.UserID, 5, time.Minute) {
		writeError(w, errRateLimited)
		return
	}
	rows, err := s.store.List(who.UserID, who.AccountID)
	if err != nil {
		writeError(w, err)
		return
	}

	// 页面有两种用法：点"导出"要文件（md/json），点"预览"要 JSON。
	// 之前这里恒返回 Markdown，预览弹窗拿到一坨纯文本解析失败——接口在，页面是坏的。
	wantMarkdown := r.URL.Query().Get("format") == "md" ||
		strings.Contains(r.Header.Get("Accept"), "text/markdown")
	if wantMarkdown {
		writeMarkdownExport(w, who, rows)
		return
	}
	s.writeJSONExport(w, who, rows)
}

type exportSession struct {
	CreatedAt        time.Time        `json:"createdAt"`
	Stage            domain.Stage     `json:"stage"`
	StageLabel       string           `json:"stageLabel"`
	TargetProblem    string           `json:"targetProblem,omitempty"`
	AutomaticThought string           `json:"automaticThought,omitempty"`
	CandidateThought string           `json:"candidateThought,omitempty"`
	ConfirmedThought string           `json:"confirmedThought,omitempty"`
	InterventionType string           `json:"interventionType,omitempty"`
	ActionPlan       string           `json:"actionPlan,omitempty"`
	ActionResult     string           `json:"actionResult,omitempty"`
	Summary          string           `json:"summary,omitempty"`
	SafetyStatus     string           `json:"safetyStatus,omitempty"`
	SafetyReason     string           `json:"safetyReason,omitempty"`
	MoodSeries       []int            `json:"moodSeries"`
	Emotions         []string         `json:"emotions"`
	Distortions      []string         `json:"distortions"`
	ContactName      string           `json:"contactName,omitempty"`
	ContactPhone     string           `json:"contactPhone,omitempty"`
	Messages         []domain.Message `json:"messages"`
}

// writeJSONExport 是"导出预览"要的结构：账号信息 + 每一轮的字段 + 完整对话。
func (s *Server) writeJSONExport(w http.ResponseWriter, who Identity, rows []*domain.Session) {
	out := map[string]any{
		"identity":   map[string]any{"userId": who.UserID, "accountId": who.AccountID},
		"exportedAt": time.Now().UTC(),
		"note":       "这是你自己点出来的导出，只包含这台设备（或这个账号）能看到的记录。",
	}
	if who.HasAccount() {
		if e := s.ext(); e != nil && e.Accounts != nil {
			if acc, err := e.Accounts.FindByID(who.AccountID); err == nil {
				out["account"] = viewOfAccount(acc)
			}
		}
	}
	list := make([]exportSession, 0, len(rows))
	for _, sess := range rows {
		list = append(list, exportSession{
			CreatedAt: sess.CreatedAt, Stage: sess.Stage, StageLabel: sess.Stage.Label(),
			TargetProblem: sess.TargetProblem, AutomaticThought: sess.AutomaticThought,
			CandidateThought: sess.CandidateThought, ConfirmedThought: sess.UserConfirmedThought,
			InterventionType: sess.InterventionType, ActionPlan: sess.ActionPlan,
			ActionResult: sess.ActionResult, Summary: sess.Summary,
			SafetyStatus: sess.SafetyStatus, SafetyReason: sess.SafetyReason,
			MoodSeries: sess.MoodSeries(), Emotions: append([]string{}, sess.Emotions...),
			Distortions: append([]string{}, sess.Distortions...),
			ContactName: sess.ContactName, ContactPhone: sess.ContactPhone,
			Messages: sess.Messages,
		})
	}
	out["sessions"] = list
	writeJSON(w, http.StatusOK, out)
}

func writeMarkdownExport(w http.ResponseWriter, who Identity, rows []*domain.Session) {
	var b strings.Builder
	b.WriteString("# Socratic Mind 记录导出\n\n")
	b.WriteString("导出时间：" + time.Now().Format("2006-01-02 15:04") + "\n\n")
	b.WriteString("> 这是你自己点出来的导出，只包含这台设备（或这个账号）能看到的记录。\n\n")
	for _, sess := range rows {
		b.WriteString("## " + orDefaultStr(sess.TargetProblem, sess.Stage.Label()) + "\n\n")
		b.WriteString("- 时间：" + sess.CreatedAt.Format("2006-01-02 15:04") + "\n")
		b.WriteString("- 阶段：" + sess.Stage.Label() + "\n")
		if sess.Summary != "" {
			b.WriteString("- 总结：" + sess.Summary + "\n")
		}
		b.WriteString("\n")
		for _, m := range sess.Messages {
			role := "我"
			if m.Role == "assistant" {
				role = "房间"
			}
			b.WriteString("**" + role + "**（" + m.Stage.Label() + "）：" + m.Content + "\n\n")
		}
	}
	name := "socratic-mind-" + time.Now().Format("20060102-1504") + ".md"
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}

// ---- 语音 ----

func (s *Server) asrStatus(w http.ResponseWriter, r *http.Request) {
	// Go 版没有内置本机转写：明说没有，页面会退回浏览器内转写或直接打字。
	writeJSON(w, http.StatusOK, map[string]any{"enabled": false, "reason": "未配置本机语音转写"})
}

// ---- 评测 ----

func (s *Server) evalService() *agent.OnlineEval {
	if e := s.ext(); e != nil {
		return e.OnlineEval
	}
	return nil
}

func (s *Server) evalSummary(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	svc := s.evalService()
	if svc == nil {
		writeJSON(w, http.StatusOK, domain.EvalSummary{ByStatus: map[string]int{},
			TopRefusedQueries: []string{}, TopUncitedQueries: []string{}})
		return
	}
	days := 7
	if v := r.URL.Query().Get("days"); v != "" {
		if n, err := parsePositiveInt(v); err == nil {
			days = n
		}
	}
	writeJSON(w, http.StatusOK, svc.Summarize(days))
}

func (s *Server) evalBadCases(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	svc := s.evalService()
	if svc == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	unresolved := r.URL.Query().Get("resolved") != "all"
	list := svc.BadCases(unresolved)
	if list == nil {
		list = []domain.BadCase{}
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) evalSample(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	svc := s.evalService()
	if svc == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	days, n := 7, 20
	if v := r.URL.Query().Get("days"); v != "" {
		if parsed, err := parsePositiveInt(v); err == nil {
			days = parsed
		}
	}
	if v := r.URL.Query().Get("n"); v != "" {
		if parsed, err := parsePositiveInt(v); err == nil {
			n = parsed
		}
	}
	writeJSON(w, http.StatusOK, svc.Sample(days, n))
}

func (s *Server) evalResolve(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermContentReview); !ok {
		return
	}
	svc := s.evalService()
	if svc == nil || !svc.Resolve(r.PathValue("id")) {
		writeJSON(w, http.StatusNotFound, apiError{Code: "NOT_FOUND", Message: "没有这条样本"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) evalReport(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermContentReview); !ok {
		return
	}
	svc := s.evalService()
	var req struct {
		Query  string `json:"query"`
		Answer string `json:"answer"`
		Note   string `json:"note"`
	}
	if err := decodeJSON(r, &req); err != nil || strings.TrimSpace(req.Query) == "" {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "query 不能为空"})
		return
	}
	if svc == nil {
		writeError(w, errNotImplemented)
		return
	}
	writeJSON(w, http.StatusOK, svc.Report(req.Query, req.Answer, req.Note))
}

// ---- 页面入口 ----

func (s *Server) pageRedirect(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/"+name+"/", http.StatusFound)
	}
}

// devHint 给页面"后台入口在不在"的答案。
func (s *Server) devHintResponse(w http.ResponseWriter, r *http.Request) {
	e := s.ext()
	enabled := e != nil && e.DevHint && s.internalToken != ""
	out := map[string]any{"enabled": enabled}
	if enabled {
		out["token"] = s.internalToken
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) knowledgeDenied(w http.ResponseWriter) {
	writeJSON(w, http.StatusOK, map[string]any{
		"query": "", "status": domain.AnswerInsufficient,
		"answer": "知识库还没有接入。", "citations": []any{}, "evidence": []any{},
		"verification": domain.EmptyVerification(), "generatedBy": "none",
		"trace": []string{"pipeline: disabled"},
	})
}

var _ = fmt.Sprintf
