// Package httpapi 是接口层：路由、鉴权、限流、视图拼装、静态页面托管。
// 对位 Java 的 psych-app。它不写业务判断，只做"把请求翻译成流程调用"。
package httpapi

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/socraticmind/psychd/internal/agent"
	"github.com/socraticmind/psychd/internal/config"
	"github.com/socraticmind/psychd/internal/domain"
)

// Deps 是装配参数。显式列出来，比全局单例更容易看清"这一层到底依赖什么"。
type Deps struct {
	Flow            *agent.Flow
	Free            *agent.FreeFlow
	Store           domain.SessionStore
	StoreName       string
	Tokens          *Tokens
	Config          *config.Provider
	Limiter         domain.RateLimiter
	Hotlines        []string
	StaticDir       string
	TrustedProxies  []*net.IPNet
	InternalToken   string
	LexiconBaseline string
}

// Server 持有接口层需要的全部端口。
type Server struct {
	flow            *agent.Flow
	free            *agent.FreeFlow
	store           domain.SessionStore
	storeName       string
	tokens          *Tokens
	cfg             *config.Provider
	limiter         domain.RateLimiter
	hotlines        []string
	staticDir       string
	trusted         []*net.IPNet
	internalToken   string
	lexiconBaseline string
	extras          *Extras
}

// SetExtras 接入可选能力（账号、组织、知识、评测、分享）。
// 没接入时对应路由回 501，而不是让进程起不来——骨架与全量共用同一套路由表。
func (s *Server) SetExtras(e *Extras) { s.extras = e }

// New 装配接口层。
func New(d Deps) *Server {
	return &Server{
		flow:            d.Flow,
		free:            d.Free,
		store:           d.Store,
		storeName:       d.StoreName,
		tokens:          d.Tokens,
		cfg:             d.Config,
		limiter:         d.Limiter,
		hotlines:        d.Hotlines,
		staticDir:       d.StaticDir,
		trusted:         d.TrustedProxies,
		internalToken:   d.InternalToken,
		lexiconBaseline: d.LexiconBaseline,
	}
}

// Handler 组装路由。
//
// 用标准库的 ServeMux 就够：Go 1.22 起它支持 "POST /path/{id}" 这种带方法与路径参数的写法，
// 不需要 chi/gin。少一个框架，就少一套中间件生态与升级路径要跟。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// 产品接口：一次 CBT 会话的开始、推进、确认、结束。
	mux.HandleFunc("POST /api/cbt/sessions", s.startSession)
	mux.HandleFunc("GET /api/cbt/sessions", s.listSessions)
	mux.HandleFunc("GET /api/cbt/sessions/page", s.pageSessions)
	mux.HandleFunc("GET /api/cbt/sessions/{id}", s.getSession)
	mux.HandleFunc("GET /api/cbt/sessions/{id}/history", s.history)
	mux.HandleFunc("POST /api/cbt/sessions/{id}/messages", s.sendMessage)
	mux.HandleFunc("POST /api/cbt/sessions/{id}/confirm", s.confirm)
	mux.HandleFunc("POST /api/cbt/sessions/{id}/mood", s.mood)
	mux.HandleFunc("PUT /api/cbt/sessions/{id}/contact", s.contact)
	mux.HandleFunc("POST /api/cbt/sessions/{id}/end", s.endSession)
	mux.HandleFunc("POST /api/cbt/sessions/{id}/notify-contact", s.notifyContact)
	mux.HandleFunc("POST /api/cbt/sessions/{id}/share", s.createShare)
	mux.HandleFunc("DELETE /api/cbt/sessions/{id}/shares", s.revokeSharesHandler)
	mux.HandleFunc("GET /api/cbt/mood/trend", s.moodTrend)

	// 门外：没有步骤的直接对话，令牌与屋里共用一枚。
	mux.HandleFunc("POST /api/free/start", s.freeStart)
	mux.HandleFunc("POST /api/free/new", s.freeNew)
	mux.HandleFunc("GET /api/free/sessions", s.freeSessions)
	mux.HandleFunc("GET /api/free/current", s.freeCurrent)
	mux.HandleFunc("GET /api/free/{id}", s.freeGet)
	mux.HandleFunc("POST /api/free/{id}/messages", s.freeSay)

	// 自评量表：列量表、开一轮、逐题作答、提交、报告与分享。
	mux.HandleFunc("GET /api/assessments/instruments", s.assessInstruments)
	mux.HandleFunc("POST /api/assessments/runs", s.assessOpenRun)
	mux.HandleFunc("GET /api/assessments/runs", s.assessListRuns)
	mux.HandleFunc("GET /api/assessments/runs/{id}", s.assessGetRun)
	mux.HandleFunc("POST /api/assessments/runs/{id}/answers", s.assessAnswer)
	mux.HandleFunc("POST /api/assessments/runs/{id}/submit", s.assessSubmit)
	mux.HandleFunc("POST /api/assessments/runs/{id}/interpret", s.assessInterpret)
	mux.HandleFunc("POST /api/assessments/runs/{id}/share", s.assessShare)
	mux.HandleFunc("DELETE /api/assessments/runs/{id}/share", s.assessRevokeShare)
	mux.HandleFunc("POST /api/assessments/mood", s.assessMood)
	mux.HandleFunc("GET /api/assessments/trend", s.assessTrend)
	mux.HandleFunc("GET /api/share/assessment/{token}", s.openAssessmentShare)

	// 页面内容、身份、知识问答、语音。
	mux.HandleFunc("GET /api/content", s.content)
	mux.HandleFunc("POST /api/auth/register", s.register)
	mux.HandleFunc("POST /api/auth/login", s.login)
	mux.HandleFunc("GET /api/auth/me", s.me)
	mux.HandleFunc("POST /api/auth/claim", s.claim)
	mux.HandleFunc("POST /api/knowledge/chat", s.knowledgeChatFull)
	mux.HandleFunc("POST /api/knowledge/search", s.knowledgeSearchFull)
	mux.HandleFunc("GET /api/share/{token}", s.openShare)
	mux.HandleFunc("POST /api/asr/transcribe", s.transcribe)
	mux.HandleFunc("GET /api/internal-hint", s.devHintResponse)
	mux.HandleFunc("GET /api/asr/status", s.asrStatus)
	mux.HandleFunc("GET /api/export/me", s.exportMe)

	// 知识库管理
	mux.HandleFunc("GET /api/knowledge/documents", s.knowledgeDocuments)
	mux.HandleFunc("POST /api/knowledge/documents", s.knowledgeUpload)
	mux.HandleFunc("POST /api/knowledge/documents/sync", s.knowledgeSync)
	mux.HandleFunc("POST /api/knowledge/documents/{id}/replace", s.knowledgeReplace)
	mux.HandleFunc("DELETE /api/knowledge/documents/{id}", s.knowledgeDelete)
	mux.HandleFunc("PUT /api/knowledge/documents/{id}/acl", s.knowledgeACL)
	mux.HandleFunc("POST /api/knowledge/documents/{id}/review", s.knowledgeReview)
	mux.HandleFunc("GET /api/knowledge/documents/{id}/chunks", s.knowledgeChunks)
	mux.HandleFunc("GET /api/knowledge/stats", s.knowledgeStats)

	// 评测
	mux.HandleFunc("GET /api/internal/eval/summary", s.evalSummary)
	mux.HandleFunc("GET /api/internal/eval/badcases", s.evalBadCases)
	mux.HandleFunc("GET /api/internal/eval/sample", s.evalSample)
	mux.HandleFunc("POST /api/internal/eval/badcases", s.evalReport)
	mux.HandleFunc("POST /api/internal/eval/badcases/{id}/resolve", s.evalResolve)

	// 页面入口（不带斜杠时补一个，否则相对资源会拼错）
	mux.HandleFunc("GET /knowledge", s.pageRedirect("knowledge"))
	mux.HandleFunc("GET /share", s.pageRedirect("share"))
	mux.HandleFunc("GET /account", s.pageRedirect("account"))
	mux.HandleFunc("GET /assessment", s.pageRedirect("assessment"))
	mux.HandleFunc("GET /report", s.pageRedirect("report"))
	mux.HandleFunc("GET /internal", s.pageRedirect("internal"))

	// 后台登录与成员
	mux.HandleFunc("POST /api/operator/login", s.operatorLogin)
	mux.HandleFunc("POST /api/operator/logout", s.operatorLogout)
	mux.HandleFunc("GET /api/operator/me", s.operatorMe)
	mux.HandleFunc("POST /api/operator/password", s.operatorPassword)
	mux.HandleFunc("GET /api/internal/operator/login-attempts", s.operatorLoginAttempts)

	// 内部控制台
	mux.HandleFunc("GET /api/internal/overview", s.internalOverview)
	mux.HandleFunc("GET /api/internal/sessions", s.internalSessions)
	mux.HandleFunc("GET /api/internal/sessions/{id}", s.internalSession)
	mux.HandleFunc("POST /api/internal/sessions/{id}/ack", s.internalAck)
	mux.HandleFunc("GET /api/internal/safety/review", s.internalSafetyReview)
	mux.HandleFunc("GET /api/internal/ai", s.internalAI)
	mux.HandleFunc("GET /api/internal/ai/config", s.internalAIConfig)
	mux.HandleFunc("PUT /api/internal/ai/config", s.internalAISave)
	mux.HandleFunc("POST /api/internal/ai/config/test", s.internalAITest)
	mux.HandleFunc("GET /api/internal/ai/local/status", s.internalAILocalStatus)
	mux.HandleFunc("POST /api/internal/ai/local/start", s.internalAILocalStart)
	mux.HandleFunc("GET /api/internal/reviews", s.internalReviews)
	mux.HandleFunc("PUT /api/internal/reviews", s.internalReviewsSave)
	mux.HandleFunc("GET /api/internal/reviews/sessions", s.internalReviewSessions)
	mux.HandleFunc("GET /api/internal/reviews/history", s.internalReviewHistory)
	mux.HandleFunc("GET /api/internal/accounts", s.internalAccounts)
	mux.HandleFunc("GET /api/internal/limits", s.limitsView)
	mux.HandleFunc("PUT /api/internal/limits", s.internalLimitsSave)
	mux.HandleFunc("GET /api/internal/prompts", s.promptsView)
	mux.HandleFunc("PUT /api/internal/prompts", s.promptsSave)
	mux.HandleFunc("GET /api/internal/policy", s.policyView)
	mux.HandleFunc("PUT /api/internal/policy", s.policySave)
	mux.HandleFunc("POST /api/internal/policy/test", s.policyTest)
	mux.HandleFunc("GET /api/internal/guard/audit", s.internalGuardAudit)
	mux.HandleFunc("GET /api/internal/alerts", s.internalAlerts)
	mux.HandleFunc("GET /api/internal/assessments", s.internalAssessOverview)
	mux.HandleFunc("GET /api/internal/assessments/instruments/{code}/draft", s.internalAssessDraft)
	mux.HandleFunc("POST /api/internal/assessments/instruments/draft", s.internalAssessSaveDraft)
	mux.HandleFunc("POST /api/internal/assessments/instruments/{code}/{version}/review", s.internalAssessReview)
	mux.HandleFunc("GET /api/internal/assessments/{id}", s.internalAssessDetail)
	mux.HandleFunc("GET /api/internal/safety/rules", s.safetyRulesView)
	mux.HandleFunc("PUT /api/internal/safety/rules", s.internalSafetySave)
	mux.HandleFunc("POST /api/internal/safety/rules/validate", s.internalSafetyValidate)
	mux.HandleFunc("POST /api/internal/safety/rules/test", s.internalSafetyTest)
	mux.HandleFunc("GET /api/internal/safety/cases", s.internalSafetyCases)
	mux.HandleFunc("GET /api/internal/lexicon", s.internalLexicon)
	mux.HandleFunc("PUT /api/internal/lexicon", s.internalLexiconSave)
	mux.HandleFunc("POST /api/internal/lexicon/test", s.internalLexiconTest)
	mux.HandleFunc("GET /api/internal/flow", s.flowView)
	mux.HandleFunc("PUT /api/internal/flow", s.flowSave)
	mux.HandleFunc("PUT /api/internal/flow/publish", s.flowPublish)
	mux.HandleFunc("PUT /api/internal/flow/messages", s.flowMessages)
	mux.HandleFunc("POST /api/internal/flow/canvases", s.canvasCreate)
	mux.HandleFunc("PUT /api/internal/flow/canvases/{id}", s.canvasUpdate)
	mux.HandleFunc("DELETE /api/internal/flow/canvases/{id}", s.canvasDelete)
	mux.HandleFunc("POST /api/internal/flow/canvases/{id}/activate", s.canvasActivate)
	mux.HandleFunc("GET /api/internal/config/history", s.configHistory)
	mux.HandleFunc("GET /api/internal/config/snapshot", s.internalConfigSnapshot)
	mux.HandleFunc("POST /api/internal/config/rollback", s.internalConfigRollback)
	mux.HandleFunc("POST /api/internal/demo", s.internalDemo)

	// 账号：联系方式、口令、恢复码、注销
	mux.HandleFunc("GET /api/auth/contact", s.accountContactGet)
	mux.HandleFunc("PUT /api/auth/contact", s.accountContactPut)
	mux.HandleFunc("POST /api/auth/password", s.accountPassword)
	mux.HandleFunc("POST /api/auth/logout-all", s.accountLogoutAll)
	mux.HandleFunc("POST /api/auth/recovery-code", s.accountRecoveryCode)
	mux.HandleFunc("POST /api/auth/recover", s.accountRecover)
	mux.HandleFunc("POST /api/auth/delete", s.accountDelete)
	mux.HandleFunc("POST /api/internal/lexicon/validate", s.lexiconValidate)
	mux.HandleFunc("POST /api/internal/lexicon/reset", s.lexiconReset)
	mux.HandleFunc("POST /api/internal/lexicon/rollback", s.lexiconRollback)
	mux.HandleFunc("GET /api/internal/knowledge-reviews", s.knowledgeReviews)
	mux.HandleFunc("GET /api/internal/members", s.membersList)
	mux.HandleFunc("POST /api/internal/members", s.membersCreate)
	mux.HandleFunc("POST /api/internal/members/{id}/revoke", s.membersRevoke)
	mux.HandleFunc("POST /api/internal/members/{id}/password", s.membersPassword)
	mux.HandleFunc("GET /api/health", s.health)

	// 静态页面：直接复用 Java 版那一份，前端零改动——两边差异只在后端，比较才干净。
	s.mountStatic(mux)

	return chain(mux,
		drainBody,
		recoverer,
		securityHeaders,
		logging,
		clientIP(s.trusted),
	)
}

// mountStatic 把 static/ 下的每个目录挂到同名路径前缀上。
// 只挂真实存在的目录：缺一个页面就少一条路由，而不是给一个 500。
func (s *Server) mountStatic(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/room/", http.StatusFound)
	})

	if s.staticDir == "" {
		return
	}
	for _, name := range []string{"room", "knowledge", "account", "share", "internal", "shared",
		"assessment", "report"} {
		dir := filepath.Join(s.staticDir, name)
		if _, err := os.Stat(dir); err != nil {
			continue
		}
		files := http.FileServer(http.Dir(dir))
		prefix := "/" + name + "/"
		mux.Handle("GET "+prefix, http.StripPrefix(prefix, files))
	}
}

// limitsOf 读"当前生效"的限流值。
//
// 之前读的是启动时的配置快照：后台把每分钟消息数从 60 改成 3，要等下一次热加载才生效，
// 多实例下还会各读各的快照。改成优先读运行时存储（文件即事实来源），保存即生效。
func (s *Server) limitsOf() config.RuntimeLimits {
	if e := s.ext(); e != nil && e.Runtime != nil {
		return e.Runtime.Limits()
	}
	snap := s.cfg.Current().Limits
	if snap == nil {
		return config.RuntimeLimits{}.Defaults()
	}
	return config.RuntimeLimits{
		Version: snap.Version, MaxMessageChars: snap.MaxMessageChars,
		MessagesPerMinute: snap.MessagesPerMinute, NewSessionsPerHour: snap.NewSessionsPerHour,
		KnowledgePerMinute: snap.KnowledgePerMinute,
	}.OrDefaults()
}

// health 给容器健康检查用。不碰数据库：这里回答的是"进程还在不在"。
func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"store":    s.storeName,
		"configAt": s.cfg.Current().LoadedAt.Format(time.RFC3339),
	})
}
