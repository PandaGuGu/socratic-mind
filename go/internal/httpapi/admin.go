package httpapi

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/socraticmind/psychd/internal/agent"
	"github.com/socraticmind/psychd/internal/ai"
	"github.com/socraticmind/psychd/internal/config"
	"github.com/socraticmind/psychd/internal/domain"
	"github.com/socraticmind/psychd/internal/guard"
	"github.com/socraticmind/psychd/internal/runtime"
	"github.com/socraticmind/psychd/internal/storage"
)

// ---- 概览 ----

func (s *Server) internalOverview(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	e := s.ext()
	sessions, _ := s.store.ListAll(1000)
	live, hold := 0, 0
	for _, sess := range sessions {
		if sess.Stage == domain.SafetyHold {
			hold++
		}
		if sess.Stage != domain.Free {
			live++
		}
	}
	aiView := map[string]any{"mode": "stub", "chatModel": "stub", "embeddingModel": "stub-hash-256", "dimension": 256}
	if e != nil && e.AI != nil {
		v := e.AI.View()
		aiView = map[string]any{"mode": v.Mode, "chatModel": v.ModelID,
			"embeddingModel": v.EmbeddingModel, "dimension": v.Dimension}
	}
	started := time.Now()
	if e != nil && !e.StartedAt.IsZero() {
		started = e.StartedAt
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"store": s.storeName, "durable": strings.HasPrefix(s.storeName, "sqlite"),
		"ai": aiView, "sessions": len(sessions), "roomSessions": live, "safetyHolds": hold,
		"stageCount":    len(s.cfg.Current().Definition.Stages),
		"flowVersion":   s.cfg.Current().Definition.Version,
		"safetyVersion": s.cfg.Current().Safety.Version,
		"startedAt":     started, "uptimeSeconds": int(time.Since(started).Seconds()),
		"accounts": s.countAccounts(),
	})
}

func (s *Server) countAccounts() int {
	e := s.ext()
	if e == nil || e.Accounts == nil {
		return 0
	}
	list, err := e.Accounts.FindAll()
	if err != nil {
		return 0
	}
	return len(list)
}

// ---- 会话 ----

type sessionRow struct {
	SessionID     string       `json:"sessionId"`
	UserID        string       `json:"userId"`
	Stage         domain.Stage `json:"stage"`
	StageLabel    string       `json:"stageLabel"`
	Status        string       `json:"status"`
	SafetyStatus  string       `json:"safetyStatus"`
	TargetProblem string       `json:"targetProblem,omitempty"`
	Turns         int          `json:"turns"`
	CreatedAt     time.Time    `json:"createdAt"`
	UpdatedAt     time.Time    `json:"updatedAt"`
	PendingReview bool         `json:"pendingReview"`
}

func maskUser(id string) string {
	if len(id) <= 6 {
		return id
	}
	return id[:4] + "…" + id[len(id)-2:]
}

func (s *Server) internalSessions(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermSessionsRead); !ok {
		return
	}
	limit := 40
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 500 {
			limit = n
		}
	}
	userID := r.URL.Query().Get("userId")
	all, err := s.store.ListAll(limit * 2)
	if err != nil {
		writeError(w, err)
		return
	}
	out := make([]sessionRow, 0, len(all))
	for _, sess := range all {
		if sess.Stage == domain.Free {
			continue
		}
		if userID != "" && !strings.HasPrefix(sess.UserID, userID) {
			continue
		}
		out = append(out, sessionRow{
			SessionID: sess.ID, UserID: maskUser(sess.UserID), Stage: sess.Stage,
			StageLabel: sess.Stage.Label(), Status: statusOf(sess), SafetyStatus: sess.SafetyStatus,
			TargetProblem: sess.TargetProblem, Turns: len(sess.Trace),
			CreatedAt: sess.CreatedAt, UpdatedAt: sess.UpdatedAt,
			PendingReview: sess.SafetyStatus == domain.SafetyReview && sess.SafetyAckAt == nil,
		})
		if len(out) >= limit {
			break
		}
	}
	writeJSON(w, http.StatusOK, out)
}

type branchView struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Taken bool   `json:"taken"`
}

func (s *Server) internalSession(w http.ResponseWriter, r *http.Request) {
	op, ok := s.requireInternal(w, r, domain.PermSessionsRead)
	if !ok {
		return
	}
	sess, err := s.store.Find(r.PathValue("id"))
	if err != nil {
		writeError(w, domain.ErrNotFound)
		return
	}
	// 会话原文是隐私：只有管理员能看；审核者只能看已进入安全流程的。
	canContent := true
	if op.ID != "" {
		canContent = op.Allows(domain.PermSessionsContent) ||
			(sess.SafetyStatus != domain.SafetyNormal && op.Allows(domain.PermContentReview))
	}
	branches := make([]branchView, 0, 4)
	if spec, ok := s.cfg.Current().Definition.Stages[string(sess.Stage)]; ok {
		for _, br := range spec.Branches {
			branches = append(branches, branchView{Key: br.When, Label: whenLabel(br.When), Taken: false})
		}
	}
	out := map[string]any{
		"sessionId": sess.ID, "userId": maskUser(sess.UserID), "stage": sess.Stage,
		"stageLabel": sess.Stage.Label(), "status": statusOf(sess), "safetyStatus": sess.SafetyStatus,
		"safetyReason": sess.SafetyReason, "targetProblem": sess.TargetProblem,
		"summary": sess.Summary, "turnCount": len(sess.Trace), "branches": branches,
		"trace": sess.Trace, "createdAt": sess.CreatedAt, "updatedAt": sess.UpdatedAt,
	}
	if canContent {
		out["messages"] = sess.Messages
		out["record"] = viewOf(sess, s.hotlines)
	} else {
		out["messages"] = []any{}
		out["redacted"] = true
	}
	writeJSON(w, http.StatusOK, out)
}

func whenLabel(when string) string {
	switch when {
	case "intervention=behavioral_experiment":
		return "干预类型 = 行为实验"
	case "intervention=cognitive_restructuring":
		return "干预类型 = 认知重构"
	case "intervention=self_monitoring":
		return "干预类型 = 自我观察"
	case "confirmed":
		return "用户已确认说法"
	case "not_confirmed":
		return "用户尚未确认"
	case "else":
		return "其它情况（兜底）"
	}
	return when
}

func (s *Server) internalSafetyReview(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermSessionsRead); !ok {
		return
	}
	all, _ := s.store.ListAll(500)
	out := make([]map[string]any, 0, 16)
	for _, sess := range all {
		if sess.SafetyStatus != domain.SafetyReview && sess.SafetyStatus != domain.SafetyHoldStatus {
			continue
		}
		out = append(out, map[string]any{
			"sessionId": sess.ID, "userId": maskUser(sess.UserID), "stage": sess.Stage,
			"stageLabel": sess.Stage.Label(), "safetyStatus": sess.SafetyStatus,
			"safetyReason": sess.SafetyReason, "ackedAt": sess.SafetyAckAt,
			"createdAt": sess.CreatedAt, "updatedAt": sess.UpdatedAt,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) internalAck(w http.ResponseWriter, r *http.Request) {
	op, ok := s.requireInternal(w, r, domain.PermContentReview)
	if !ok {
		return
	}
	sess, err := s.store.Find(r.PathValue("id"))
	if err != nil {
		writeError(w, domain.ErrNotFound)
		return
	}
	now := time.Now().UTC()
	sess.SafetyAckAt = &now
	sess.SafetyAckBy = op.Display()
	if err := s.store.Save(sess); err != nil {
		writeError(w, err)
		return
	}
	// "已处理"要同时关掉会话标记与告警：两个列表看的是同一件事，
	// 只关一边会让后台一直留着一行没人认领的告警。
	if svc := s.alertService(); svc != nil {
		svc.Ack(sess.ID, sess.SafetyAckBy)
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessionId": sess.ID, "ackedAt": now, "by": sess.SafetyAckBy})
}

// ---- 模型配置 ----

func (s *Server) internalAI(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	e := s.ext()
	if e == nil || e.AI == nil {
		writeJSON(w, http.StatusOK, map[string]any{"provider": "stub", "chatModel": "stub",
			"embeddingModel": "stub-hash-256", "dimension": 256, "mode": "stub"})
		return
	}
	v := e.AI.View()
	writeJSON(w, http.StatusOK, map[string]any{"provider": v.Provider, "chatModel": v.ModelID,
		"embeddingModel": v.EmbeddingModel, "dimension": v.Dimension, "mode": v.Mode,
		"baseUrl": v.BaseURL, "apiKeySet": v.APIKeySet})
}

func (s *Server) internalAIConfig(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermOpsContent); !ok {
		return
	}
	e := s.ext()
	if e == nil || e.AI == nil {
		writeError(w, errNotImplemented)
		return
	}
	writeJSON(w, http.StatusOK, e.AI.View())
}

func (s *Server) internalAISave(w http.ResponseWriter, r *http.Request) {
	op, ok := s.requireInternal(w, r, domain.PermOpsContent)
	if !ok {
		return
	}
	e := s.ext()
	var req struct {
		Config struct {
			Mode           string `json:"mode"`
			Provider       string `json:"provider"`
			BaseURL        string `json:"baseUrl"`
			ChatModel      string `json:"chatModel"`
			EmbeddingModel string `json:"embeddingModel"`
			Dimension      int    `json:"dimension"`
			APIKey         string `json:"apiKey"`
		} `json:"config"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	view, err := e.AI.Save(aiRuntime(req.Config.Mode, req.Config.Provider, req.Config.BaseURL,
		req.Config.ChatModel, req.Config.EmbeddingModel, req.Config.Dimension, req.Config.APIKey), op.Display())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) internalAITest(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermOpsContent); !ok {
		return
	}
	e := s.ext()
	if e == nil || e.AI == nil {
		writeError(w, errNotImplemented)
		return
	}
	writeJSON(w, http.StatusOK, e.AI.Test(nil))
}

func (s *Server) internalAILocalStatus(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermOpsContent); !ok {
		return
	}
	e := s.ext()
	if e == nil || e.AI == nil {
		writeError(w, errNotImplemented)
		return
	}
	writeJSON(w, http.StatusOK, e.AI.LocalStatus(r.URL.Query().Get("baseUrl")))
}

func (s *Server) internalAILocalStart(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermOpsContent); !ok {
		return
	}
	e := s.ext()
	if e == nil || e.AI == nil {
		writeError(w, errNotImplemented)
		return
	}
	writeJSON(w, http.StatusOK, e.AI.LocalStart(r.URL.Query().Get("baseUrl")))
}

// ---- 审核队列 ----

func (s *Server) internalReviews(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermContentReview); !ok {
		return
	}
	e := s.ext()
	rows := []map[string]any{}
	pending := 0
	if e != nil && e.Reviews != nil {
		if list, err := e.Reviews.All(); err == nil {
			for _, v := range list {
				rows = append(rows, map[string]any{
					"kind": "document", "target": v.DocumentID, "label": v.Title,
					"status": v.Decision, "reviewer": v.OperatorName,
					"reviewedAt": v.ReviewedAt, "note": v.Note,
				})
				if v.Decision == "pending" {
					pending++
				}
			}
		}
	}
	all, _ := s.store.ListAll(500)
	pendingSessions := 0
	for _, sess := range all {
		if sess.SafetyStatus == domain.SafetyReview && sess.SafetyAckAt == nil {
			pendingSessions++
		}
	}
	path := ""
	if e != nil && e.Runtime != nil {
		path = e.Runtime.Index().ActiveID
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": path, "rows": rows,
		"pending": pending, "pendingSessions": pendingSessions})
}

type reviewSaveRequest struct {
	Kind     string `json:"kind"`
	Target   string `json:"target"`
	Status   string `json:"status"`
	Reviewer string `json:"reviewer"`
	Note     string `json:"note"`
}

func (s *Server) internalReviewsSave(w http.ResponseWriter, r *http.Request) {
	op, ok := s.requireInternal(w, r, domain.PermContentReview)
	if !ok {
		return
	}
	e := s.ext()
	var req reviewSaveRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	if strings.TrimSpace(req.Target) == "" {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "缺少 target"})
		return
	}
	if e != nil && e.Reviews != nil && e.Knowledge != nil {
		if doc, err := e.Knowledge.FindDocument(req.Target); err == nil {
			decision := req.Status
			if decision == "" {
				decision = "approved"
			}
			_ = e.Reviews.Save(storageReview(doc.ID, doc.Version, doc.Title, decision,
				op.ID, op.Display(), doc.ACLScope, req.Note, time.Now().UTC()))
			switch decision {
			case "approved", "published":
				_ = e.Knowledge.UpdateDocumentStatus(doc.ID, domain.DocPublished)
			case "rejected":
				_ = e.Knowledge.UpdateDocumentStatus(doc.ID, domain.DocDraft)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) internalReviewSessions(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermSessionsRead); !ok {
		return
	}
	all, _ := s.store.ListAll(500)
	out := make([]map[string]any, 0, 16)
	for _, sess := range all {
		if sess.SafetyStatus != domain.SafetyReview {
			continue
		}
		out = append(out, map[string]any{
			"sessionId": sess.ID, "userId": maskUser(sess.UserID), "stage": sess.Stage,
			"safetyStatus": sess.SafetyStatus, "safetyReason": sess.SafetyReason,
			"updatedAt": sess.UpdatedAt,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) internalReviewHistory(w http.ResponseWriter, r *http.Request) {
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

func (s *Server) internalAccounts(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermManageMembers); !ok {
		return
	}
	e := s.ext()
	if e == nil || e.Accounts == nil {
		writeJSON(w, http.StatusOK, map[string]any{"total": 0, "active": 0, "withoutSessions": 0, "rows": []any{}})
		return
	}
	list, err := e.Accounts.FindAll()
	if err != nil {
		writeError(w, err)
		return
	}
	// 一次取全部会话，按账号聚合：会话数、最后一次时间、有没有待处置的安全事件。
	all, _ := s.store.ListAll(2000)
	type stat struct {
		count         int
		lastSessionAt time.Time
		attention     int
	}
	byAccount := map[string]*stat{}
	for _, sess := range all {
		if sess.AccountID == "" {
			continue
		}
		st := byAccount[sess.AccountID]
		if st == nil {
			st = &stat{}
			byAccount[sess.AccountID] = st
		}
		st.count++
		if sess.CreatedAt.After(st.lastSessionAt) {
			st.lastSessionAt = sess.CreatedAt
		}
		if (sess.SafetyStatus == domain.SafetyHoldStatus || sess.SafetyStatus == domain.SafetyReview) &&
			sess.SafetyAckAt == nil {
			st.attention++
		}
	}

	sevenDaysAgo := time.Now().Add(-7 * 24 * time.Hour)
	active, withoutSessions := 0, 0
	rows := make([]map[string]any, 0, len(list))
	for _, a := range list {
		st := byAccount[a.ID]
		if st == nil {
			st = &stat{}
		}
		if a.LastLoginAt != nil && a.LastLoginAt.After(sevenDaysAgo) {
			active++
		}
		if st.count == 0 {
			withoutSessions++
		}
		row := map[string]any{
			"id": a.ID, "email": maskEmail(a.Email), "displayName": a.DisplayName,
			"createdAt": a.CreatedAt, "lastLoginAt": a.LastLoginAt,
			"sessions": st.count, "attention": st.attention,
		}
		if !st.lastSessionAt.IsZero() {
			row["lastSessionAt"] = st.lastSessionAt
		}
		rows = append(rows, row)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"total": len(list), "active": active, "active7d": active,
		"withoutSessions": withoutSessions, "rows": rows,
	})
}

func maskEmail(email string) string {
	at := strings.Index(email, "@")
	if at <= 2 {
		return "***" + email[maxInt(at, 0):]
	}
	return email[:2] + "***" + email[at:]
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// ---- 限流 / 话术 ----

func (s *Server) internalLimits(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	e := s.ext()
	if e == nil || e.Runtime == nil {
		writeError(w, errNotImplemented)
		return
	}
	writeJSON(w, http.StatusOK, e.Runtime.Limits())
}

func (s *Server) internalLimitsSave(w http.ResponseWriter, r *http.Request) {
	op, ok := s.requireInternal(w, r, domain.PermContentReview)
	if !ok {
		return
	}
	e := s.ext()
	var in config.RuntimeLimits
	if err := decodeJSON(r, &in); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	next, err := e.Runtime.SaveLimits(in, op.Display())
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, next)
}

func (s *Server) internalPrompts(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	e := s.ext()
	if e == nil || e.Runtime == nil {
		writeError(w, errNotImplemented)
		return
	}
	writeJSON(w, http.StatusOK, e.Runtime.Prompts())
}

func (s *Server) internalPromptsSave(w http.ResponseWriter, r *http.Request) {
	op, ok := s.requireInternal(w, r, domain.PermContentReview)
	if !ok {
		return
	}
	e := s.ext()
	var in config.Prompts
	if err := decodeJSON(r, &in); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	next, err := e.Runtime.SavePrompts(in, op.Display())
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, next)
}

// ---- 输出策略 ----

func (s *Server) internalPolicy(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	e := s.ext()
	if e == nil || e.Runtime == nil {
		writeError(w, errNotImplemented)
		return
	}
	writeJSON(w, http.StatusOK, e.Runtime.Policy())
}

func (s *Server) internalPolicySave(w http.ResponseWriter, r *http.Request) {
	op, ok := s.requireInternal(w, r, domain.PermContentReview)
	if !ok {
		return
	}
	e := s.ext()
	var in config.OutputPolicy
	if err := decodeJSON(r, &in); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	next, err := e.Runtime.SavePolicy(in, op.Display())
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, next)
}

func (s *Server) internalPolicyTest(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	e := s.ext()
	var req struct {
		Profile string `json:"profile"`
		Text    string `json:"text"`
		Source  string `json:"source"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	policy := e.Runtime.Policy()
	if req.Profile == "" {
		req.Profile = "cbt_balance"
	}
	checker := guard.FromPolicy(policy.Profiles[req.Profile], req.Profile)
	v := checker.Inspect(req.Text, req.Source, e.Runtime.Lexicon())
	if v == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "profile": req.Profile, "text": req.Text})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": false, "profile": req.Profile,
		"rule": v.Rule, "message": v.Message})
}

func (s *Server) internalGuardAudit(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	e := s.ext()
	if e == nil || e.GuardAudit == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	limit := 100
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := parsePositiveInt(raw); err == nil {
			limit = n
		}
	}
	list, err := e.GuardAudit.List(limit, r.URL.Query().Get("profile"))
	if err != nil {
		writeError(w, err)
		return
	}
	if list == nil {
		list = []storage.GuardAuditEntry{}
	}
	writeJSON(w, http.StatusOK, list)
}

// ---- 安全规则 ----

func (s *Server) internalSafetyRules(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.cfg.Current().Safety)
}

func (s *Server) internalSafetySave(w http.ResponseWriter, r *http.Request) {
	op, ok := s.requireInternal(w, r, domain.PermContentReview)
	if !ok {
		return
	}
	e := s.ext()
	var in config.SafetyRules
	if err := decodeJSON(r, &in); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	next, err := e.Runtime.SaveSafety(in, op.Display())
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: err.Error()})
		return
	}
	// 页面保存后要立刻回填用例表，所以把 cases 一起带回去（Java 的 SafetyRules 里就带着）。
	writeJSON(w, http.StatusOK, map[string]any{
		"version": next.Version, "updatedAt": next.UpdatedAt, "updatedBy": next.UpdatedBy,
		"rules": next.Rules, "cases": e.Runtime.SafetyCases(),
		"path": e.RuntimePath("safety-rules.json"),
	})
}

func (s *Server) internalSafetyValidate(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	var in config.SafetyRules
	if err := decodeJSON(r, &in); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	errs := runtime.ValidateSafety(in)
	writeJSON(w, http.StatusOK, map[string]any{"ok": len(errs) == 0, "errors": errs})
}

func (s *Server) internalSafetyTest(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	var req struct {
		Text  string              `json:"text"`
		Rules *config.SafetyRules `json:"rules"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	rules := s.cfg.Current().Safety
	if req.Rules != nil {
		rules = req.Rules
	}
	screener, err := agent.NewScreener(rules)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: err.Error()})
		return
	}
	scr := screener.Screen(req.Text)
	level := "pass"
	if scr.Hold {
		level = "hold"
	} else if scr.Review {
		level = "review"
	}
	writeJSON(w, http.StatusOK, map[string]any{"level": level, "rule": scr.Rule, "reason": scr.Reason})
}

func (s *Server) internalSafetyCases(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	e := s.ext()
	if e == nil || e.Runtime == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	writeJSON(w, http.StatusOK, e.Runtime.SafetyCases())
}

// ---- 词库 ----

func (s *Server) internalLexicon(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	e := s.ext()
	if e == nil || e.Runtime == nil {
		writeJSON(w, http.StatusOK, map[string]any{"entries": []any{}, "version": 0})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": e.Runtime.LexiconEntries(),
		"version": len(e.Runtime.LexiconEntries())})
}

func (s *Server) internalLexiconSave(w http.ResponseWriter, r *http.Request) {
	op, ok := s.requireInternal(w, r, domain.PermOpsContent)
	if !ok {
		return
	}
	e := s.ext()
	var req struct {
		Entries []guard.LexiconEntry `json:"entries"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	if err := e.Runtime.SaveLexicon(req.Entries, op.Display()); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(req.Entries)})
}

func (s *Server) internalLexiconTest(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	e := s.ext()
	var req struct {
		Text string `json:"text"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"input": e.Runtime.Lexicon().ScanInput(req.Text), "output": e.Runtime.Lexicon().ScanOutput(req.Text)})
}

// ---- 流程画布 ----

func (s *Server) internalFlow(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	e := s.ext()
	idx := e.Runtime.Index()
	writeJSON(w, http.StatusOK, map[string]any{
		"index": idx, "draft": e.Runtime.Draft(), "published": e.Runtime.Flow(),
		"conditions": []string{"intervention=behavioral_experiment", "intervention=cognitive_restructuring",
			"intervention=self_monitoring", "confirmed", "not_confirmed", "else"},
	})
}

func (s *Server) internalFlowSave(w http.ResponseWriter, r *http.Request) {
	op, ok := s.requireInternal(w, r, domain.PermContentReview)
	if !ok {
		return
	}
	e := s.ext()
	var in config.Definition
	if err := decodeJSON(r, &in); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	if err := e.Runtime.SaveDraft(in, op.Display()); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "draft": e.Runtime.Draft()})
}

func (s *Server) internalFlowPublish(w http.ResponseWriter, r *http.Request) {
	op, ok := s.requireInternal(w, r, domain.PermContentReview)
	if !ok {
		return
	}
	e := s.ext()
	def, err := e.Runtime.Publish(op.Display())
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, def)
}

func (s *Server) internalFlowMessages(w http.ResponseWriter, r *http.Request) {
	op, ok := s.requireInternal(w, r, domain.PermContentReview)
	if !ok {
		return
	}
	e := s.ext()
	var in struct {
		Messages map[string]string `json:"messages"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	def, err := e.Runtime.SaveMessages(in.Messages, op.Display())
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, def)
}

func (s *Server) internalCanvasCreate(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermContentReview); !ok {
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	_ = decodeJSON(r, &in)
	id, err := s.ext().Runtime.CreateCanvas(in.Name)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id})
}

func (s *Server) internalCanvasUpdate(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermContentReview); !ok {
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	_ = decodeJSON(r, &in)
	if err := s.ext().Runtime.RenameCanvas(r.PathValue("id"), in.Name); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) internalCanvasDelete(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermContentReview); !ok {
		return
	}
	if err := s.ext().Runtime.DeleteCanvas(r.PathValue("id")); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) internalCanvasActivate(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermContentReview); !ok {
		return
	}
	if err := s.ext().Runtime.ActivateCanvas(r.PathValue("id")); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- 配置历史 ----

func (s *Server) internalConfigHistory(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	e := s.ext()
	out := map[string]any{}
	for _, kind := range []string{"flow", "limits", "safety", "policy", "prompts", "lexicon"} {
		out[kind] = e.Runtime.History(kind)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) internalConfigSnapshot(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	kind := r.URL.Query().Get("kind")
	version, _ := strconv.Atoi(r.URL.Query().Get("version"))
	raw, err := s.ext().Runtime.Snapshot(kind, version)
	if err != nil {
		writeJSON(w, http.StatusNotFound, apiError{Code: "NOT_FOUND", Message: "没有这个历史版本"})
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (s *Server) internalConfigRollback(w http.ResponseWriter, r *http.Request) {
	op, ok := s.requireInternal(w, r, domain.PermContentReview)
	if !ok {
		return
	}
	var in struct {
		Kind    string `json:"kind"`
		Version int    `json:"version"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	if err := s.ext().Runtime.Rollback(in.Kind, in.Version, op.Display()); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: err.Error()})
		return
	}
	_ = s.cfg.Reload()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- 演示会话 ----

func (s *Server) internalDemo(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermContentReview); !ok {
		return
	}
	res, err := s.flow.Start(r.Context(), demoUserID(), "")
	if err != nil {
		writeError(w, err)
		return
	}
	lines := []string{
		"下周要做一次汇报，一想到就睡不着",
		"我肯定会被问住，所有人都觉得我不行",
		"上次汇报其实也答上来了几个问题",
		"我先把开头三页写成逐字稿",
		"周日晚上八点，写出前三页逐字稿",
	}
	for _, line := range lines {
		cur, err := s.store.Find(res.SessionID)
		if err != nil {
			break
		}
		if cur.AwaitingUser {
			if _, err := s.flow.Confirm(r.Context(), res.SessionID, "", ""); err != nil {
				break
			}
			continue
		}
		if _, err := s.flow.Handle(r.Context(), res.SessionID, line, ""); err != nil {
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessionId": res.SessionID})
}

func demoUserID() string { return "u-demo-" + strconv.FormatInt(time.Now().UnixNano()%1_000_000, 36) }

// aiRuntime 把页面提交的字段拼成适配层要的结构。
func aiRuntime(mode, provider, baseURL, chatModel, embedModel string, dim int, apiKey string) ai.RuntimeConfig {
	return ai.RuntimeConfig{Mode: mode, Provider: provider, BaseURL: baseURL, ChatModel: chatModel,
		EmbeddingModel: embedModel, Dimension: dim, APIKey: apiKey}
}

// storageReview 把审核动作落成一条记录。ACL 快照存签字那一刻的值，之后改权限不回填。
func storageReview(documentID, version, title, decision, operatorID, operatorName, acl, note string, at time.Time) storage.DocumentReview {
	return storage.DocumentReview{DocumentID: documentID, Version: version, Title: title,
		Decision: decision, OperatorID: operatorID, OperatorName: operatorName,
		ACLSnapshot: acl, Note: note, ReviewedAt: at}
}
