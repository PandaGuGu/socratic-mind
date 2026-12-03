// Package config 负责"把部署参数与运营可改的配置读进来"。
//
// 与 Java 版的分工对照：
//   - Spring 的 application.yml / @Value  → 这里的环境变量 + Options
//   - FlowParamsStore / SafetyRulesStore / PromptStore / RuntimeLimitsStore
//     → 这里的 Store（一份快照，原子替换，支持热加载）
//
// 刻意不引第三方配置库：Go 标准库的 encoding/json + os.Getenv 已经够用，
// 少一个依赖就少一处版本升级的理由。
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// devUserSecret 是没配置 PSYCH_USER_SECRET 时的兜底值，只够本机开发；
// 换掉它并不会让旧令牌失效——那不叫安全，只叫麻烦。部署必须显式配置。
const devUserSecret = "dev-only-secret-please-change"

// Options 是启动参数。默认值对齐 Java 版的本机档（h2,stub → :8099）。
type Options struct {
	Addr            string // PSYCH_ADDR，默认 :8099
	Secret          string // PSYCH_USER_SECRET，HMAC 密钥，至少 16 字节
	ConfigDir       string // PSYCH_CONFIG_DIR，默认 ../java/config
	StaticDir       string // PSYCH_STATIC_DIR，默认 ../java/psych-app/src/main/resources/static
	SessionStore    string // PSYCH_SESSION_STORE = memory | sqlite | postgres
	SQLitePath      string // PSYCH_SQLITE_PATH，默认 data/sessions.db
	DBUrl           string // PSYCH_DB_URL，配了就是 PostgreSQL（与 Java 版同一个库）
	InstrumentsDir  string // PSYCH_INSTRUMENTS_DIR，默认 <config>/instruments
	SeedApproval    bool   // PSYCH_ASSESSMENT_SEED_APPROVAL，开发档预置签字
	AlertWebhookURL string // PSYCH_ALERT_WEBHOOK_URL，危机告警通道；留空 = SKIPPED
	AlertWebhookKey string // PSYCH_ALERT_WEBHOOK_TOKEN，HMAC 签名密钥
	AlertTimeoutMs  int    // PSYCH_ALERT_TIMEOUT_MS，默认 1500
	AlertPhoneShown bool   // PSYCH_ALERT_CONTACT_PHONE_VISIBLE，webhook 里带完整号码
	AlertContactOn  bool   // PSYCH_ALERT_CONTACT_ENABLED，是否允许通知联系人
	AsrCommand      string // PSYCH_ASR_COMMAND，本机转写命令（{file} / {result} 占位）；留空则用随仓库的脚本
	AsrTimeoutSec   int    // PSYCH_ASR_TIMEOUT_SECONDS
	CounselorFile   string // PSYCH_COUNSELOR_FILE，与 Java 共用的系统提示词前言
	Hotlines        string // PSYCH_HOTLINES，逗号/顿号/分号分隔
	TrustedProxies  string // PSYCH_TRUSTED_PROXIES
	ChatURL         string // PSYCH_CHAT_URL，OpenAI 兼容端点；留空 = 不接模型
	ChatKey         string // PSYCH_CHAT_KEY
	ChatModel       string // PSYCH_CHAT_MODEL
	ChatTimeout     time.Duration
	ChatSuffix      string // PSYCH_CHAT_SUFFIX，追加到用户消息末尾（如 " /no_think"）
	EmbedURL        string // PSYCH_EMBED_URL，OpenAI 兼容 /embeddings；留空 = 哈希桩
	EmbedKey        string
	EmbedModel      string
	EmbedDim        int
	RerankProvider  string // none | lexical | fixture | http
	RerankPool      int
	RerankFixture   string
	RerankURL       string
	RerankKey       string
	RerankModel     string
	InternalToken   string // PSYCH_INTERNAL_TOKEN，后台"破窗钥匙"；留空 = 后台只能登录
	InternalEnabled bool   // PSYCH_INTERNAL_ENABLED
	DevHint         bool   // PSYCH_INTERNAL_DEV_HINT
	HistoryDir      string // PSYCH_CONFIG_HISTORY，默认 <config>/history
	LexiconFile     string // PSYCH_LEXICON_FILE，默认取自仓库基线
	OperatorUser    string
	OperatorPass    string
	SeedDir         string
	ReloadEvery     time.Duration
}

// FromEnv 读环境变量并填默认值。空字符串一律视为"没配"。
func FromEnv() Options {
	o := Options{
		Addr:            env("PSYCH_ADDR", ":8099"),
		Secret:          os.Getenv("PSYCH_USER_SECRET"),
		ConfigDir:       env("PSYCH_CONFIG_DIR", filepath.FromSlash("../java/config")),
		StaticDir:       env("PSYCH_STATIC_DIR", filepath.FromSlash("../java/psych-app/src/main/resources/static")),
		SessionStore:    strings.ToLower(env("PSYCH_SESSION_STORE", "memory")),
		SQLitePath:      env("PSYCH_SQLITE_PATH", filepath.FromSlash("data/sessions.db")),
		DBUrl:           os.Getenv("PSYCH_DB_URL"),
		InstrumentsDir:  env("PSYCH_INSTRUMENTS_DIR", filepath.Join(env("PSYCH_CONFIG_DIR", filepath.FromSlash("../java/config")), "instruments")),
		SeedApproval:    strings.ToLower(env("PSYCH_ASSESSMENT_SEED_APPROVAL", "true")) != "false",
		AlertWebhookURL: os.Getenv("PSYCH_ALERT_WEBHOOK_URL"),
		AlertWebhookKey: os.Getenv("PSYCH_ALERT_WEBHOOK_TOKEN"),
		AlertTimeoutMs:  envInt("PSYCH_ALERT_TIMEOUT_MS", 1500),
		AlertPhoneShown: strings.ToLower(os.Getenv("PSYCH_ALERT_CONTACT_PHONE_VISIBLE")) == "true",
		AlertContactOn:  strings.ToLower(env("PSYCH_ALERT_CONTACT_ENABLED", "true")) != "false",
		AsrCommand:      os.Getenv("PSYCH_ASR_COMMAND"),
		AsrTimeoutSec:   envInt("PSYCH_ASR_TIMEOUT_SECONDS", 30),
		CounselorFile: env("PSYCH_COUNSELOR_FILE", filepath.Join(
			env("PSYCH_CONFIG_DIR", filepath.FromSlash("../java/config")),
			"..", "psych-agent", "src", "main", "resources", "prompts", "cbt", "counselor.md")),
		Hotlines:        os.Getenv("PSYCH_HOTLINES"),
		TrustedProxies:  os.Getenv("PSYCH_TRUSTED_PROXIES"),
		ChatURL:         os.Getenv("PSYCH_CHAT_URL"),
		ChatKey:         os.Getenv("PSYCH_CHAT_KEY"),
		ChatModel:       env("PSYCH_CHAT_MODEL", "qwen3-8b"),
		ChatTimeout:     envDuration("PSYCH_CHAT_TIMEOUT", 60*time.Second),
		ChatSuffix:      os.Getenv("PSYCH_CHAT_SUFFIX"),
		EmbedURL:        os.Getenv("PSYCH_EMBED_URL"),
		EmbedKey:        os.Getenv("PSYCH_EMBED_KEY"),
		EmbedModel:      env("PSYCH_EMBED_MODEL", "bge-m3"),
		EmbedDim:        envInt("PSYCH_EMBED_DIM", 1024),
		RerankProvider:  strings.ToLower(env("PSYCH_RERANK_PROVIDER", "lexical")),
		RerankPool:      envInt("PSYCH_RERANK_POOL", 3),
		RerankFixture:   env("PSYCH_RERANK_FIXTURE", filepath.Join(os.Getenv("PSYCH_CONFIG_DIR"), "..", "psych-infrastructure/src/main/resources/rerank/agent-v1.json")),
		RerankURL:       os.Getenv("PSYCH_RERANK_URL"),
		RerankKey:       os.Getenv("PSYCH_RERANK_API_KEY"),
		RerankModel:     env("PSYCH_RERANK_MODEL", "bge-reranker-v2-m3"),
		InternalToken:   os.Getenv("PSYCH_INTERNAL_TOKEN"),
		InternalEnabled: strings.ToLower(os.Getenv("PSYCH_INTERNAL_ENABLED")) == "true",
		DevHint:         strings.ToLower(os.Getenv("PSYCH_INTERNAL_DEV_HINT")) == "true",
		HistoryDir:      env("PSYCH_CONFIG_HISTORY", filepath.Join(env("PSYCH_CONFIG_DIR", filepath.FromSlash("../java/config")), "history")),
		LexiconFile:     env("PSYCH_LEXICON_FILE", filepath.Join(env("PSYCH_CONFIG_DIR", filepath.FromSlash("../java/config")), "..", "psych-common/src/main/resources/lexicon/sensitive.txt")),
		OperatorUser:    env("PSYCH_OPERATOR_USER", "admin"),
		OperatorPass:    env("PSYCH_OPERATOR_PASSWORD", "admin-please-change"),
		SeedDir:         env("PSYCH_SEED_DIR", filepath.Join(env("PSYCH_CONFIG_DIR", filepath.FromSlash("../java/config")), "..", "psych-app/src/main/resources/seed")),
		ReloadEvery:     envDuration("PSYCH_RELOAD_EVERY", 2*time.Second),
	}
	if o.Secret == "" {
		o.Secret = devUserSecret
	}
	switch o.SessionStore {
	case "sqlite", "postgres":
	default:
		o.SessionStore = "memory"
	}
	// 配了 PG 地址却没显式选存储：会话也落 PG——否则一个进程连两个库，
	// 备份与迁移会变成"要记得备份两个地方"。
	if o.DBUrl != "" && o.SessionStore == "memory" {
		o.SessionStore = "postgres"
	}
	return o
}

func env(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envDuration(key string, fallback time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	if d, err := time.ParseDuration(v); err == nil {
		return d
	}
	if n, err := strconv.Atoi(v); err == nil {
		return time.Duration(n) * time.Second
	}
	return fallback
}

// envInt 读整数，解析失败就用默认值——配置写错不该让进程起不来。
func envInt(key string, fallback int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	if n, err := strconv.Atoi(v); err == nil {
		return n
	}
	return fallback
}

// SplitList 把"逗号/顿号/分号/换行"分隔的清单拆开。求助热线与可信代理都用它。
func SplitList(raw string) []string {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '，' || r == '、' || r == ';' || r == '；' || r == '\n' || r == '\r'
	})
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if t := strings.TrimSpace(f); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// ---- 配置文件的数据结构：字段名必须与 Java 版写出的 JSON 一致 ----

// StageSpec 是一个画布节点。Model 为 "none" 表示这一段不调模型，只用模板。
type StageSpec struct {
	Title    string       `json:"title"`
	Text     string       `json:"text"`
	Next     string       `json:"next"`
	Model    string       `json:"model"`
	Branches []BranchRule `json:"branches"`
	X        int          `json:"x"`
	Y        int          `json:"y"`
}

// BranchRule 是条件路由：When 是固定的几个谓词（不是表达式引擎，避免把判断能力交给配置）。
type BranchRule struct {
	When string `json:"when"`
	To   string `json:"to"`
}

// Definition 是一份发布版的流程定义（config/flows/<id>/published.json）。
type Definition struct {
	Version      int                  `json:"version"`
	UpdatedAt    string               `json:"updatedAt"`
	UpdatedBy    string               `json:"updatedBy"`
	Stages       map[string]StageSpec `json:"stages"`
	Intervention map[string][]string  `json:"intervention"`
	Messages     map[string]string    `json:"messages"`
	Start        string               `json:"start"`
	CanvasID     string               `json:"-"` // 来自 index.json，不写回文件
}

// FlowIndex 是画布清单，决定当前生效的是哪一份。
type FlowIndex struct {
	ActiveID string `json:"activeId"`
	Canvases []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"canvases"`
}

// SafetyRule 是一条安全规则。Level 决定它的作用：hold / signal / context / ignore。
type SafetyRule struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Level   string `json:"level"`
	Pattern string `json:"pattern"`
	Enabled bool   `json:"enabled"`
	Note    string `json:"note"`
}

// SafetyRules 是规则集（config/safety-rules.json）。
type SafetyRules struct {
	Version   int          `json:"version"`
	UpdatedAt string       `json:"updatedAt"`
	UpdatedBy string       `json:"updatedBy"`
	Rules     []SafetyRule `json:"rules"`
}

// Limits 是运行时限流与长度上限（config/limits.json），运营可改。
type Limits struct {
	Version            int    `json:"version"`
	UpdatedAt          string `json:"updatedAt"`
	MaxMessageChars    int    `json:"maxMessageChars"`
	MessagesPerMinute  int    `json:"messagesPerMinute"`
	NewSessionsPerHour int    `json:"newSessionsPerHour"`
	KnowledgePerMinute int    `json:"knowledgePerMinute"`
	AsrPerMinute       int    `json:"asrPerMinute"`
}

// Prompts 是可运营的话术（config/prompts.json）。
type Prompts struct {
	Version         int    `json:"version"`
	UpdatedAt       string `json:"updatedAt,omitempty"`
	UpdatedBy       string `json:"updatedBy,omitempty"`
	FreeChat        string `json:"freeChat"`
	KnowledgeAnswer string `json:"knowledgeAnswer"`
	KnowledgeTopK   int    `json:"knowledgeTopK"`
	FreeGreeting    string `json:"freeGreeting"`
}

// PolicyProfile 是一条输出策略：长度区间 + 禁用词。
type PolicyProfile struct {
	Enabled        bool     `json:"enabled"`
	MinChars       int      `json:"minChars"`
	MaxChars       int      `json:"maxChars"`
	Banned         []string `json:"banned"`
	Novelty        float64  `json:"novelty"`
	RepairAttempts int      `json:"repairAttempts"`
	Note           string   `json:"note"`
}

// OutputPolicy 是输出闸门的配置（config/output-policy.json）。
type OutputPolicy struct {
	Version  int                      `json:"version"`
	Profiles map[string]PolicyProfile `json:"profiles"`
}

// Snapshot 是一次热加载后的完整视图。流程层只读它，替换是原子的。
type Snapshot struct {
	Definition *Definition
	Safety     *SafetyRules
	Limits     *Limits
	Prompts    *Prompts
	Policy     *OutputPolicy
	LoadedAt   time.Time
	// 每份文件的修改时间，用来判断要不要重载。
	fingerprint map[string]time.Time
}

// Loader 按目录读配置，并记住每份文件的修改时间。
type Loader struct {
	Dir   string
	files map[string]string // 逻辑名 → 绝对路径
}

// NewLoader 约定目录结构，与 Java 版共用同一个 config/ 目录。
func NewLoader(dir string) *Loader {
	return &Loader{
		Dir: dir,
		files: map[string]string{
			"index":   filepath.Join(dir, "flows", "index.json"),
			"limits":  filepath.Join(dir, "limits.json"),
			"prompts": filepath.Join(dir, "prompts.json"),
			"safety":  filepath.Join(dir, "safety-rules.json"),
			"policy":  filepath.Join(dir, "output-policy.json"),
		},
	}
}

// Load 读全部配置。任何一份缺失都算启动失败——宁可起不来，也不要静默用默认值。
func (l *Loader) Load() (*Snapshot, error) {
	snap := &Snapshot{fingerprint: map[string]time.Time{}}
	for name, path := range l.files {
		st, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("缺少配置文件 %s：%w", path, err)
		}
		snap.fingerprint[name] = st.ModTime()
	}

	var idx FlowIndex
	if err := readJSON(l.files["index"], &idx); err != nil {
		return nil, err
	}
	if idx.ActiveID == "" {
		return nil, fmt.Errorf("flows/index.json 没有 activeId")
	}
	defPath := filepath.Join(l.Dir, "flows", idx.ActiveID, "published.json")
	var def Definition
	if err := readJSON(defPath, &def); err != nil {
		return nil, err
	}
	def.CanvasID = idx.ActiveID
	if st, err := os.Stat(defPath); err == nil {
		snap.fingerprint["flow"] = st.ModTime()
	}
	snap.Definition = &def

	var safety SafetyRules
	if err := readJSON(l.files["safety"], &safety); err != nil {
		return nil, err
	}
	snap.Safety = &safety

	var limits Limits
	if err := readJSON(l.files["limits"], &limits); err != nil {
		return nil, err
	}
	if limits.MaxMessageChars <= 0 {
		limits.MaxMessageChars = 2000
	}
	snap.Limits = &limits

	var prompts Prompts
	if err := readJSON(l.files["prompts"], &prompts); err != nil {
		return nil, err
	}
	if prompts.FreeGreeting == "" {
		prompts.FreeGreeting = "（门开了，外面有风）想说什么都行，没人在排队。"
	}
	if prompts.KnowledgeTopK <= 0 {
		prompts.KnowledgeTopK = 4
	}
	snap.Prompts = &prompts

	var policy OutputPolicy
	if err := readJSON(l.files["policy"], &policy); err != nil {
		return nil, err
	}
	snap.Policy = &policy
	snap.LoadedAt = time.Now()
	return snap, nil
}

// Changed 报告磁盘上是否有配置文件比快照更新。每 2 秒 stat 几次，代价可以忽略。
func (l *Loader) Changed(snap *Snapshot) bool {
	if snap == nil {
		return true
	}
	for name, path := range l.files {
		st, err := os.Stat(path)
		if err != nil {
			return false
		}
		if prev, ok := snap.fingerprint[name]; !ok || st.ModTime().After(prev) {
			return true
		}
	}
	// 流程文件可能被画布保存替换，单独看一眼。
	if snap.Definition != nil && snap.Definition.CanvasID != "" {
		path := filepath.Join(l.Dir, "flows", snap.Definition.CanvasID, "published.json")
		if st, err := os.Stat(path); err == nil {
			if prev, ok := snap.fingerprint["flow"]; !ok || st.ModTime().After(prev) {
				return true
			}
		}
	}
	return false
}

func readJSON(path string, dst any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("读取 %s 失败：%w", path, err)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("解析 %s 失败：%w", path, err)
	}
	return nil
}
