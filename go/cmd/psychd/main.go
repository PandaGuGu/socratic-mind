// psychd 是 Socratic Mind 的 Go 版入口。
//
// 它和 java/ 下的 Spring Boot 版跑同一份配置、同一套静态页面、同一套接口契约，
// 目的不是替换，而是并排放在一起看：同样的业务约束，两种语言各要写多少、绕多少。
//
// 用法：
//
//	cd go && go run ./cmd/psychd
//	PSYCH_SESSION_STORE=sqlite PSYCH_ADDR=:8099 go run ./cmd/psychd
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/socraticmind/psychd/internal/agent"
	"github.com/socraticmind/psychd/internal/ai"
	"github.com/socraticmind/psychd/internal/alert"
	"github.com/socraticmind/psychd/internal/asr"
	"github.com/socraticmind/psychd/internal/assessment"
	"github.com/socraticmind/psychd/internal/config"
	"github.com/socraticmind/psychd/internal/domain"
	"github.com/socraticmind/psychd/internal/guard"
	"github.com/socraticmind/psychd/internal/httpapi"
	"github.com/socraticmind/psychd/internal/knowledge"
	"github.com/socraticmind/psychd/internal/rag"
	"github.com/socraticmind/psychd/internal/ratelimit"
	"github.com/socraticmind/psychd/internal/runtime"
	"github.com/socraticmind/psychd/internal/session"
	"github.com/socraticmind/psychd/internal/storage"
)

func main() {
	if err := run(); err != nil {
		slog.Error("启动失败", "err", err)
		os.Exit(1)
	}
}

func run() error {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))

	opts := config.FromEnv()
	addr := flag.String("addr", opts.Addr, "监听地址，例如 :8099")
	staticDir := flag.String("static", opts.StaticDir, "静态页面目录（默认复用 java 那一份）")
	configDir := flag.String("config", opts.ConfigDir, "配置目录（flows / limits / prompts / safety-rules）")
	flag.Parse()

	// 1. 配置：读不到就直接失败。宁可起不来，也不要静默用默认值跑一套没人审核过的规则。
	cfg, err := config.NewProvider(*configDir)
	if err != nil {
		return err
	}
	snap := cfg.Current()
	slog.Info("配置已加载",
		"canvas", snap.Definition.CanvasID,
		"flowVersion", snap.Definition.Version,
		"safetyVersion", snap.Safety.Version,
		"stages", len(snap.Definition.Stages))

	// 2. 落库：默认 SQLite 文件，配了 PSYCH_DB_URL 就换成 PostgreSQL。
	//    两种库共用同一套表与 SQL（占位符在存储层重绑），换库只改环境变量。
	db, err := openDB(opts)
	if err != nil {
		return err
	}
	defer db.Close()

	// 会话存储：内存 / 独立 SQLite 文件 / 与账号共用同一个连接池。
	store, storeName, err := openSessionStore(opts, db)
	if err != nil {
		return err
	}
	defer store.Close()
	slog.Info("存储已就绪", "impl", storeName, "dialect", string(db.Dialect()))

	// 3. 身份令牌。
	tokens, err := httpapi.NewTokens(opts.Secret)
	if err != nil {
		return err
	}

	// 4. 模型端口：没配就是 nil，流程会自动走模板兜底——这条路径必须有，不能只测有模型的情况。
	// 对话端口可切换：后台保存模型配置后，下一个请求就用新配置，不需要重启。
	// 兜底是桩模型——它只从证据里挑句子，不会编，保证断网时整条管道仍可回归。
	aiStore := ai.NewConfigStore(aiConfigPath(opts), ai.RuntimeConfig{
		Mode: aiModeFromEnv(opts), Provider: "openai-compatible", BaseURL: opts.ChatURL,
		ChatModel: opts.ChatModel, EmbeddingModel: "stub-hash-256", Dimension: 256,
		APIKey: opts.ChatKey,
	})
	runtimeStore := runtime.NewStore(opts.ConfigDir, opts.HistoryDir, opts.LexiconFile)

	// 账号/知识/评测/审计要落库，所以即使会话用内存档也开一个库（SQLite 或 PG）。
	audit := storage.NewGuardAudit(db)

	// 限流落库：多实例共享同一份配额。内存档只适合单进程开发。
	var limiter domain.RateLimiter = ratelimit.NewMemory()
	if storeName != "memory" {
		limiter = storage.NewRateLimits(db)
	}

	var chat domain.ChatPort = ai.NewSwitchableChat(aiStore, ai.NewStub(), opts.ChatSuffix)
	// 闸门必须在流程层之前套上：否则 CBT 与门外的生成绕过它，审计也收不到。
	chat = guard.NewGuardedChat(chat, guard.PolicySource{
		Checker: func(profile string) guard.Checker {
			return guard.FromPolicy(runtimeStore.Policy().Profiles[profile], profile)
		},
		Lexicon: runtimeStore.Lexicon,
	}, audit)
	if opts.ChatURL != "" {
		slog.Info("已接入模型", "endpoint", opts.ChatURL, "model", opts.ChatModel)
	} else {
		slog.Info("未接入模型：使用桩模型（CBT 走模板兜底，知识问答只摘录证据）")
	}

	// 5. 流程层。
	flow, err := agent.NewFlow(store, chat, cfg, config.SplitList(opts.Hotlines))
	if err != nil {
		return err
	}
	// 共享前言与 Java 版同一份文件：两套实现的边界只有一个事实来源。
	// 读不到就说清楚"只剩演示级约束"，而不是静默降级。
	if raw, err := os.ReadFile(opts.CounselorFile); err != nil {
		slog.Warn("没读到系统提示词前言，使用内置短版（仅够演示，不足以约束模型）",
			"file", opts.CounselorFile, "err", err)
	} else if text := strings.TrimSpace(string(raw)); text != "" {
		flow.SetCounselor(text)
		slog.Info("系统提示词前言已加载", "file", opts.CounselorFile, "chars", len([]rune(text)))
	}

	// 6. 接口层。
	server := httpapi.New(httpapi.Deps{
		Flow:            flow,
		Free:            agent.NewFreeFlow(flow),
		Store:           store,
		StoreName:       storeName,
		Tokens:          tokens,
		Config:          cfg,
		Limiter:         limiter,
		Hotlines:        config.SplitList(opts.Hotlines),
		StaticDir:       *staticDir,
		TrustedProxies:  httpapi.ParseTrustedProxies(opts.TrustedProxies),
		InternalToken:   opts.InternalToken,
		LexiconBaseline: opts.LexiconFile,
	})

	// 7. 可选能力：账号、组织、知识库、评测、分享。
	//    它们要落库，所以即使会话用内存档，也开一个 SQLite 文件——否则注册完重启就没了。
	if err := wireExtras(server, opts, cfg, chat, aiStore, runtimeStore, db, audit, store); err != nil {
		return err
	}

	// 8. 配置热加载：运营保存后两秒内生效，失败保留旧快照。
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go cfg.Watch(ctx, opts.ReloadEvery, func(err error) {
		if err != nil {
			slog.Error("配置重载失败，继续使用旧快照", "err", err)
			return
		}
		slog.Info("配置已重载", "version", cfg.Current().Definition.Version)
	})

	srv := &http.Server{
		Addr:              *addr,
		Handler:           server.Handler(),
		ReadHeaderTimeout: 10 * time.Second, // 防慢请求头占连接
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("开始监听", "addr", *addr,
			"room", "http://localhost"+*addr+"/room/",
			"static", *staticDir)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		slog.Info("收到退出信号，正在关闭")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
}

// promptsAdapter 把 config.Provider 的快照适配成 domain.PromptSettings。
type promptsAdapter struct{ p *config.Provider }

func (a promptsAdapter) Get() domain.PromptConfig {
	snap := a.p.Current()
	return domain.PromptConfig{
		Version: snap.Prompts.Version, FreeChat: snap.Prompts.FreeChat,
		KnowledgeAnswer: snap.Prompts.KnowledgeAnswer, KnowledgeTopK: snap.Prompts.KnowledgeTopK,
		FreeGreeting: snap.Prompts.FreeGreeting,
	}
}

// wireExtras 装配"全量端口"。任何一步失败都直接返回——半套账号比没有账号更难查。
func wireExtras(server *httpapi.Server, opts config.Options, cfg *config.Provider,
	chat domain.ChatPort, aiStore *ai.ConfigStore, runtimeStore *runtime.Store,
	db *storage.DB, audit *storage.GuardAudit, sessions domain.SessionStore) error {
	accounts := storage.NewAccounts(db)
	org := storage.NewOrg(db)
	shares := storage.NewShares(db)
	reviews := storage.NewReviews(db)
	evals := storage.NewEvals(db)
	kb := storage.NewKnowledge(db)

	ingester := knowledge.NewIngester(kb, nil) // 先占位，下面按实际向量器重建
	var embed domain.EmbeddingPort = ai.NewHashEmbedding(256)
	if opts.EmbedURL != "" {
		embed = ai.NewHTTPEmbedding(opts.EmbedURL, opts.EmbedKey, opts.EmbedModel, opts.EmbedDim, opts.ChatTimeout)
		slog.Info("已接入向量模型", "model", embed.ModelID(), "dim", embed.Dimension())
	}

	ingester = knowledge.NewIngester(kb, embed)

	var rerank domain.RerankPort = rag.LexicalRerank{}
	switch opts.RerankProvider {
	case "none":
		rerank = rag.NoopRerank{}
	case "fixture":
		rerank = rag.NewFixtureRerank(opts.RerankFixture)
	case "http":
		rerank = rag.NewHTTPRerank(opts.RerankURL, opts.RerankKey, opts.RerankModel, opts.ChatTimeout)
	}

	prompts := promptsAdapter{p: cfg}
	hybrid := rag.NewHybrid(kb, embed)
	service := rag.NewService(rag.NewReranking(hybrid, rerank, opts.RerankPool),
		rag.NewAssembler(kb, embed), chat, prompts)
	kflow := agent.NewKnowledgeFlow(service, kb, agent.NewOnlineEval(evals), prompts)

	online := agent.NewOnlineEval(evals)

	// 首次启动播一个管理员：否则后台连"还没有租户"都过不去。
	if empty, err := org.IsEmpty(); err == nil && empty {
		if err := org.Bootstrap("默认租户", opts.OperatorUser, hashForBootstrap(opts.OperatorPass)); err != nil {
			return fmt.Errorf("播种管理员失败：%w", err)
		}
		slog.Info("已播种管理员", "username", opts.OperatorUser, "note", "口令来自 PSYCH_OPERATOR_PASSWORD，请尽快修改")
	}

	// 首次启动播示例语料：库是空的时候，知识问答只能拒答，页面上看不出对错。
	if n, _ := kb.CountChunks(); n == 0 {
		if seeded, err := seedKnowledge(ctxForSeed(), ingester, opts.SeedDir); err != nil {
			slog.Warn("示例语料播种失败（不影响启动）", "err", err)
		} else if seeded > 0 {
			slog.Info("已播种示例语料", "documents", seeded)
		}
	}
	// 本机语音转写：Firefox 之类没有 Web Speech 的浏览器走这条退路。
	// 没配命令时接口如实回 503，页面提示"直接打字"——不假装转写成功。
	asrCommand := opts.AsrCommand
	if asrCommand == "" {
		asrCommand = asr.DefaultCommand()
	}
	asrSvc := asr.New(asrCommand, opts.AsrTimeoutSec)
	if asrSvc.Available() {
		slog.Info("本机语音转写已启用", "command", asrSvc.Command())
	} else {
		slog.Info("未配置本机语音转写：页面会退回浏览器内转写或直接打字")
	}

	// 量表：读 config/instruments，校验、签字、发布。坏的配置只跳过并记日志，
	// 一个量表配错不该让整个进程起不来。
	assessStore := storage.NewAssessments(db)
	assessCatalog := assessment.NewCatalog(opts.InstrumentsDir, assessStore, opts.SeedApproval)
	if published := assessCatalog.Reload(); published > 0 {
		slog.Info("量表已发布", "versions", published, "dir", opts.InstrumentsDir)
	}
	assessReports := assessment.NewReports(assessStore, sessions)

	// 危机告警：一条 webhook 通道 + 两张表。没配 webhook 时投递记为 SKIPPED，
	// 后台看得见"没配通道"，不假装成功——演示时通知成功、真部署没人收到是最坏的一种实现。
	alertSvc := alert.NewService(sessions, storage.NewAlerts(db),
		alert.NewWebhook(opts.AlertWebhookURL, opts.AlertWebhookKey, opts.AlertTimeoutMs, opts.AlertPhoneShown),
		opts.AlertContactOn, config.SplitList(opts.Hotlines))
	if opts.AlertWebhookURL == "" {
		slog.Info("未配置危机告警通道：命中安全规则仍会落库与进复核队列，只是不会外发",
			"hint", "设 PSYCH_ALERT_WEBHOOK_URL 打开")
	} else {
		slog.Info("危机告警通道已配置", "endpoint", maskEndpoint(opts.AlertWebhookURL))
	}

	server.SetExtras(&httpapi.Extras{
		Accounts: accounts, Org: org, Knowledge: kb, Eval: evals, Shares: shares,
		KFlow: kflow, Prompts: prompts, Runtime: runtimeStore, AI: aiStore, Reviews: reviews,
		GuardAudit: audit,
		Ingester:   ingester, OnlineEval: online, StartedAt: time.Now(), DevHint: opts.DevHint,
		Assess:        assessStore,
		AssessCatalog: assessCatalog,
		AssessService: assessment.NewService(assessStore, assessCatalog),
		AssessShares:  assessment.NewShares(storage.NewAssessmentShares(db)),
		AssessReports: assessReports,
		Alerts:        alertSvc,
		Asr:           asrSvc,
		Enabled: map[string]bool{"accounts": true, "knowledge": true, "share": true,
			"assessment": true, "alerts": true},
	})
	slog.Info("可选能力已接入", "accounts", true, "knowledge", true, "rerank", rerank.ModelID())
	return nil
}

// maskEndpoint 只留主机名：webhook 地址里常带机器人 key，不该整条写进日志。
func maskEndpoint(raw string) string {
	if i := strings.Index(raw, "://"); i >= 0 {
		rest := raw[i+3:]
		if at := strings.Index(rest, "/"); at >= 0 {
			return raw[:i+3] + rest[:at] + "/***"
		}
	}
	return "已配置"
}

// hashForBootstrap 生成初始口令摘要。与 httpapi 里的算法保持一致（PBKDF2-SHA256/12 万次）。
func hashForBootstrap(raw string) string {
	return httpapi.HashPasswordForSeed(raw)
}

func ctxForSeed() context.Context { return context.Background() }

// seedKnowledge 把示例语料入库并直接标为已发布。
// 示例语料只用于开发验证，不是临床依据——README 里写死了这条边界。
func seedKnowledge(ctx context.Context, ing *knowledge.Ingester, dir string) (int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		title := strings.TrimSuffix(e.Name(), ".md")
		_, err = ing.IngestAs(ctx, knowledge.IngestCommand{
			Collection: "seed", Title: title, Source: "示例语料", Language: "zh",
			Content: string(raw),
		}, "doc-seed-"+strings.TrimSuffix(e.Name(), ".md"), "", "", domain.DocPublished)
		if err == nil {
			count++
		}
	}
	return count, nil
}

// aiModeFromEnv 决定初始模式：配了地址就是 http，否则桩。
func aiModeFromEnv(opts config.Options) string {
	if strings.TrimSpace(opts.ChatURL) != "" {
		return "http"
	}
	return "stub"
}

func aiConfigPath(opts config.Options) string {
	dir := filepath.Dir(opts.SQLitePath)
	if dir == "." || dir == "" {
		return "ai-config.json"
	}
	return filepath.Join(dir, "ai-config.json")
}

// openDB 按配置打开数据库：配了 PSYCH_DB_URL 就是 PostgreSQL，否则 SQLite 文件。
func openDB(opts config.Options) (*storage.DB, error) {
	if strings.TrimSpace(opts.DBUrl) != "" {
		db, err := storage.OpenPostgres(opts.DBUrl)
		if err != nil {
			return nil, err
		}
		return db, nil
	}
	return storage.Open(opts.SQLitePath)
}

// openSessionStore 按配置选会话实现。postgres 档复用同一个连接池——
// 一个进程连两个库，备份与迁移会变成"要记得备份两个地方"。
func openSessionStore(opts config.Options, db *storage.DB) (domain.SessionStore, string, error) {
	switch opts.SessionStore {
	case "postgres":
		return session.NewFromConn(db.Conn()), "postgres", nil
	case "sqlite":
		store, err := session.OpenSQLite(opts.SQLitePath)
		if err != nil {
			return nil, "", err
		}
		return store, "sqlite:" + opts.SQLitePath, nil
	default:
		return session.NewMemory(), "memory", nil
	}
}
