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

	// 2. 存储：内存或 SQLite，同一个端口，切换只改一个环境变量。
	store, storeName, err := openStore(opts)
	if err != nil {
		return err
	}
	defer store.Close()
	slog.Info("存储已就绪", "impl", storeName)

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

	// 账号/知识/评测/审计要落库，所以即使会话用内存档也开一个 SQLite 文件。
	db, err := storage.Open(opts.SQLitePath)
	if err != nil {
		return err
	}
	defer db.Close()
	audit := storage.NewGuardAudit(db)

	// 限流落库：多实例共享同一份配额。内存档只适合单进程开发。
	var limiter domain.RateLimiter = ratelimit.NewMemory()
	if opts.SessionStore == "sqlite" {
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
	if err := wireExtras(server, opts, cfg, chat, aiStore, runtimeStore, db, audit); err != nil {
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
	db *storage.DB, audit *storage.GuardAudit) error {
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
	server.SetExtras(&httpapi.Extras{
		Accounts: accounts, Org: org, Knowledge: kb, Eval: evals, Shares: shares,
		KFlow: kflow, Prompts: prompts, Runtime: runtimeStore, AI: aiStore, Reviews: reviews,
		GuardAudit: audit,
		Ingester:   ingester, OnlineEval: online, StartedAt: time.Now(), DevHint: opts.DevHint,
		Enabled: map[string]bool{"accounts": true, "knowledge": true, "share": true},
	})
	slog.Info("可选能力已接入", "accounts", true, "knowledge", true, "rerank", rerank.ModelID())
	return nil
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

// openStore 按配置选存储实现。
func openStore(opts config.Options) (domain.SessionStore, string, error) {
	if opts.SessionStore == "sqlite" {
		store, err := session.OpenSQLite(opts.SQLitePath)
		if err != nil {
			return nil, "", err
		}
		return store, "sqlite:" + opts.SQLitePath, nil
	}
	return session.NewMemory(), "memory", nil
}
