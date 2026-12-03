package httpapi

import (
	"net/http"
	"strings"
	"time"

	"github.com/socraticmind/psychd/internal/agent"
	"github.com/socraticmind/psychd/internal/ai"
	"github.com/socraticmind/psychd/internal/alert"
	"github.com/socraticmind/psychd/internal/asr"
	"github.com/socraticmind/psychd/internal/assessment"
	"github.com/socraticmind/psychd/internal/domain"
	"github.com/socraticmind/psychd/internal/knowledge"
	"github.com/socraticmind/psychd/internal/runtime"
	"github.com/socraticmind/psychd/internal/storage"
)

// Extras 是"全量端口"的集合：账号、组织、知识、评测、分享、配置。
//
// 单独放一个结构体而不是继续往 Deps 里加字段：Deps 是启动装配，
// Extras 是可选能力——少接一个端口时对应的路由返回 501，而不是让整个进程起不来。
type Extras struct {
	Accounts   domain.AccountStore
	Org        domain.OrgStore
	Knowledge  domain.KnowledgeStore
	Eval       domain.EvalStore
	Shares     domain.ShareLinkStore
	Reviews    *storage.Reviews
	KFlow      *agent.KnowledgeFlow
	Prompts    domain.PromptSettings
	Runtime    *runtime.Store
	AI         *ai.ConfigStore
	Ingester   *knowledge.Ingester
	OnlineEval *agent.OnlineEval
	GuardAudit *storage.GuardAudit
	// 量表：存储、目录、应用层、分享、报告。少接一个就少一组路由。
	Assess        *storage.Assessments
	AssessCatalog *assessment.Catalog
	AssessService *assessment.Service
	AssessShares  *assessment.Shares
	AssessReports *assessment.Reports
	// 危机告警：编排 + 通道。没接时通知按钮回 501，进程照常起。
	Alerts *alert.Service
	// 本机语音转写：没配命令时 Available 为假，接口如实回 503。
	Asr       *asr.Service
	StartedAt time.Time
	DevHint   bool
	// Enabled 汇总"哪些能力已接入"，用于 overview 与自检。
	Enabled map[string]bool
}

func (s *Server) ext() *Extras { return s.extras }

// requireAccount 解析"登录身份 + 账号仍然存在 + 令牌代数未过期"。
func (s *Server) requireAccount(r *http.Request) (domain.Account, Identity, error) {
	e := s.ext()
	if e == nil || e.Accounts == nil {
		return domain.Account{}, Identity{}, errNotImplemented
	}
	who, ok := s.identity(r, true)
	if !ok || !who.HasAccount() {
		return domain.Account{}, Identity{}, errUnauthorized
	}
	acc, err := e.Accounts.FindByID(who.AccountID)
	if err != nil {
		return domain.Account{}, Identity{}, errUnauthorized
	}
	if acc.TokenEpoch != who.Epoch {
		return domain.Account{}, Identity{}, errUnauthorized
	}
	return acc, who, nil
}

// ---- 账号接口 ----

type registerRequest struct {
	Email       string `json:"email"`
	Password    string `json:"password"`
	DisplayName string `json:"displayName"`
}

type accountView struct {
	ID          string     `json:"id"`
	Email       string     `json:"email"`
	DisplayName string     `json:"displayName"`
	CreatedAt   time.Time  `json:"createdAt"`
	LastLoginAt *time.Time `json:"lastLoginAt,omitempty"`
}

func viewOfAccount(a domain.Account) accountView {
	return accountView{ID: a.ID, Email: a.Email, DisplayName: a.DisplayName,
		CreatedAt: a.CreatedAt, LastLoginAt: a.LastLoginAt}
}

// register 没有独立的 AuthService 也无妨：这三步（校验、查重、签发）本来就在这里。
func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	e := s.ext()
	if e == nil || e.Accounts == nil {
		writeError(w, errNotImplemented)
		return
	}
	var req registerRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	if !strings.Contains(email, "@") || len(email) > 254 {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "邮箱格式不对"})
		return
	}
	if !acceptablePassword(req.Password) {
		writeJSON(w, http.StatusUnprocessableEntity,
			apiError{Code: "INVALID_ARGUMENT", Message: "口令至少 8 位，且不超过 256 字节"})
		return
	}
	if _, err := e.Accounts.FindByEmail(email); err == nil {
		writeJSON(w, http.StatusUnprocessableEntity,
			apiError{Code: "INVALID_ARGUMENT", Message: "这个邮箱已经注册过了，可以直接登录"})
		return
	}
	who, _ := s.identity(r, false)
	deviceID := who.UserID
	if deviceID == "" {
		deviceID = s.tokens.NewUserID()
	}
	now := time.Now().UTC()
	recoveryCode := generateRecoveryCode()
	acc := domain.Account{
		ID: "acc-" + randomSuffix(), Email: email,
		PasswordHash: hashPassword(req.Password),
		DisplayName:  displayName(req.DisplayName, email),
		CreatedAt:    now, LastLoginAt: &now, TokenEpoch: 0,
		RecoveryHash: hashPassword(normalizeRecoveryCode(recoveryCode)),
	}
	if err := e.Accounts.Save(acc); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: err.Error()})
		return
	}
	token := s.tokens.IssueAccount(deviceID, acc.ID, acc.TokenEpoch)
	pending := 0
	if s.store != nil {
		pending, _ = s.store.CountClaimable(deviceID)
	}
	w.Header().Set("X-User-Token", token)
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "account": viewOfAccount(acc),
		"pendingClaims": pending, "recoveryCode": recoveryCode,
		"note": "恢复码只显示这一次，请抄在纸上；忘了口令时用它重置。"})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	e := s.ext()
	if e == nil || e.Accounts == nil {
		writeError(w, errNotImplemented)
		return
	}
	var req registerRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	acc, err := e.Accounts.FindByEmail(email)
	if err != nil || !checkPassword(req.Password, acc.PasswordHash) {
		writeJSON(w, http.StatusUnprocessableEntity,
			apiError{Code: "INVALID_ARGUMENT", Message: "邮箱或口令不对"})
		return
	}
	now := time.Now().UTC()
	_ = e.Accounts.TouchLogin(acc.ID, now)
	acc.LastLoginAt = &now

	who, _ := s.identity(r, false)
	deviceID := who.UserID
	if deviceID == "" {
		deviceID = s.tokens.NewUserID()
	}
	token := s.tokens.IssueAccount(deviceID, acc.ID, acc.TokenEpoch)
	pending := 0
	if s.store != nil {
		pending, _ = s.store.CountClaimable(deviceID)
	}
	w.Header().Set("X-User-Token", token)
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "account": viewOfAccount(acc), "pendingClaims": pending})
}

// me 是页面判断"登录没有"的唯一入口。
func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	acc, _, err := s.requireAccount(r)
	if err != nil {
		if s.ext() == nil || s.ext().Accounts == nil {
			writeJSON(w, http.StatusUnauthorized, apiError{Code: "UNAUTHORIZED", Message: "未登录"})
			return
		}
		writeJSON(w, http.StatusUnauthorized, apiError{Code: "UNAUTHORIZED", Message: "未登录"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"signedIn": true, "account": viewOfAccount(acc)})
}

// claim 把本机未认领的会话挂到账号下。
func (s *Server) claim(w http.ResponseWriter, r *http.Request) {
	_, who, err := s.requireAccount(r)
	if err != nil {
		writeError(w, err)
		return
	}
	n, err := s.store.Claim(who.UserID, who.AccountID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"claimed": n})
}

// ---- 知识问答 ----

type knowledgeRequest struct {
	Message string `json:"message"`
	Query   string `json:"query"`
	TopK    int    `json:"topK"`
}

func (s *Server) knowledgeChatFull(w http.ResponseWriter, r *http.Request) {
	e := s.ext()
	if e == nil || e.KFlow == nil {
		writeJSON(w, http.StatusNotImplemented,
			apiError{Code: "NOT_IMPLEMENTED", Message: "知识库还没有接入"})
		return
	}
	var req knowledgeRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	question := strings.TrimSpace(req.Message)
	if question == "" {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "message 不能为空"})
		return
	}
	if len([]rune(question)) > 2000 {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "问题不能超过 2000 字"})
		return
	}
	if !s.limiter.Allow("knowledge:"+ipOf(r), s.limitsOf().KnowledgePerMinute, time.Minute) {
		writeError(w, errRateLimited)
		return
	}
	writeJSON(w, http.StatusOK, e.KFlow.Run(r.Context(), question, nil))
}

func (s *Server) knowledgeSearchFull(w http.ResponseWriter, r *http.Request) {
	e := s.ext()
	if e == nil || e.KFlow == nil {
		writeJSON(w, http.StatusNotImplemented,
			apiError{Code: "NOT_IMPLEMENTED", Message: "知识库还没有接入"})
		return
	}
	var req knowledgeRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	query := strings.TrimSpace(req.Query)
	if query == "" {
		query = strings.TrimSpace(req.Message)
	}
	if query == "" {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "query 不能为空"})
		return
	}
	topK := req.TopK
	if topK <= 0 {
		topK = 8
	}
	writeJSON(w, http.StatusOK, e.KFlow.Search(r.Context(), query, topK, nil))
}

// ---- 分享 ----

func (s *Server) openShare(w http.ResponseWriter, r *http.Request) {
	e := s.ext()
	if e == nil || e.Shares == nil {
		writeError(w, errNotImplemented)
		return
	}
	token := r.PathValue("token")
	if strings.TrimSpace(token) == "" {
		writeJSON(w, http.StatusGone, apiError{Code: "SHARE_GONE", Message: "这条链接已经用过、过期或被撤回了"})
		return
	}
	hash := sha256Hex(token)
	link, err := e.Shares.Find(hash)
	now := time.Now().UTC()
	if err != nil || !link.Usable(now) {
		writeJSON(w, http.StatusGone, apiError{Code: "SHARE_GONE", Message: "这条链接已经用过、过期或被撤回了"})
		return
	}
	sess, err := s.store.Find(link.SessionID)
	if err != nil {
		writeJSON(w, http.StatusGone, apiError{Code: "SHARE_GONE", Message: "这条链接已经用过、过期或被撤回了"})
		return
	}
	ok, err := e.Shares.MarkUsed(hash, now)
	if err != nil || !ok {
		writeJSON(w, http.StatusGone, apiError{Code: "SHARE_GONE", Message: "这条链接已经用过、过期或被撤回了"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"session":   viewOf(sess, s.hotlines),
		"messages":  sess.Messages,
		"sharedAt":  now,
		"expiresAt": link.ExpiresAt,
	})
}
