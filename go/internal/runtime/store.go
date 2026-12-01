// Package runtime 管理"运营可改"的配置：限流、话术、输出策略、安全规则、词库、流程画布。
//
// 与 Java 版各 *Store 的差别：那些类各自管一份文件与一套热加载；
// 这里合成一个 Store，因为它们的共同约束（原子写、版本快照、坏文件保留旧值）是同一套。
package runtime

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/socraticmind/psychd/internal/agent"
	"github.com/socraticmind/psychd/internal/config"
	"github.com/socraticmind/psychd/internal/guard"
)

// Store 是配置的读写门面。
type Store struct {
	mu      sync.Mutex
	dir     string
	histDir string
	lexicon *guard.Lexicon
}

// NewStore 装配配置存储。
func NewStore(dir, histDir, baselineLexicon string) *Store {
	s := &Store{dir: dir, histDir: histDir}
	if lex, err := guard.LoadLexicon(s.lexiconPath()); err == nil && len(lex.Entries()) > 0 {
		s.lexicon = lex
	} else if baselineLexicon != "" {
		// 后台还没保存过词库时用随包基线：否则"清空词库"会变成"解除全部拦截"。
		if lex, err := guard.LoadLexicon(baselineLexicon); err == nil {
			s.lexicon = lex
		}
	}
	if s.lexicon == nil {
		s.lexicon = guard.EmptyLexicon()
	}
	return s
}

func (s *Store) path(name string) string { return filepath.Join(s.dir, name) }
func (s *Store) lexiconPath() string     { return s.path("lexicon.txt") }

// ---- 限流 ----

// Limits 读当前限流值。
func (s *Store) Limits() config.RuntimeLimits {
	var v config.RuntimeLimits
	if !readJSON(s.path("limits.json"), &v) {
		return v.Defaults()
	}
	return v.OrDefaults()
}

// SaveLimits 校验后写回，版本 +1，并留快照。
func (s *Store) SaveLimits(in config.RuntimeLimits, actor string) (config.RuntimeLimits, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	in = in.OrDefaults()
	if errs := config.ValidateLimits(in); len(errs) > 0 {
		return config.RuntimeLimits{}, fmt.Errorf("%s", strings.Join(errs, "；"))
	}
	current := s.Limits()
	next := in
	next.Version = current.Version + 1
	next.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	next.UpdatedBy = actorOr(actor)
	if err := s.writeJSONLocked("limits.json", next); err != nil {
		return config.RuntimeLimits{}, err
	}
	s.snapshotLocked("limits", next.Version)
	return next, nil
}

// ---- 话术 ----

// Prompts 读当前话术。
func (s *Store) Prompts() config.Prompts {
	var v config.Prompts
	if !readJSON(s.path("prompts.json"), &v) {
		v = config.Prompts{Version: 1, FreeGreeting: "（门开了，外面有风）想说什么都行，没人在排队。", KnowledgeTopK: 4}
	}
	if v.KnowledgeTopK <= 0 {
		v.KnowledgeTopK = 4
	}
	return v
}

// SavePrompts 保存话术。
func (s *Store) SavePrompts(in config.Prompts, actor string) (config.Prompts, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if in.KnowledgeTopK <= 0 || in.KnowledgeTopK > 20 {
		return config.Prompts{}, fmt.Errorf("知识问答条数必须在 1–20 之间（当前 %d）", in.KnowledgeTopK)
	}
	cur := s.Prompts()
	next := in
	next.Version = cur.Version + 1
	next.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	next.UpdatedBy = actorOr(actor)
	if err := s.writeJSONLocked("prompts.json", next); err != nil {
		return config.Prompts{}, err
	}
	s.snapshotLocked("prompts", next.Version)
	return next, nil
}

// ---- 输出策略 ----

// Policy 读输出策略。
func (s *Store) Policy() config.OutputPolicy {
	var v config.OutputPolicy
	if !readJSON(s.path("output-policy.json"), &v) || v.Profiles == nil {
		return defaultPolicy()
	}
	return v
}

// SavePolicy 保存输出策略。
func (s *Store) SavePolicy(in config.OutputPolicy, actor string) (config.OutputPolicy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for name, p := range in.Profiles {
		if p.MinChars < 0 || p.MaxChars < 0 {
			return config.OutputPolicy{}, fmt.Errorf("档位 %s 的长度不能为负", name)
		}
		if p.MaxChars > 0 && p.MinChars > p.MaxChars {
			return config.OutputPolicy{}, fmt.Errorf("档位 %s 的最短长度大于最长长度", name)
		}
		if p.Novelty < 0 || p.Novelty > 1 {
			return config.OutputPolicy{}, fmt.Errorf("档位 %s 的重合度阈值必须在 0–1 之间", name)
		}
	}
	cur := s.Policy()
	next := in
	next.Version = cur.Version + 1
	if err := s.writeJSONLocked("output-policy.json", next); err != nil {
		return config.OutputPolicy{}, err
	}
	s.snapshotLocked("policy", next.Version)
	return next, nil
}

func defaultPolicy() config.OutputPolicy {
	return config.OutputPolicy{Version: 1, Profiles: map[string]config.PolicyProfile{
		"cbt_balance": {Enabled: true, MinChars: 8, MaxChars: 80, Novelty: 0.35, RepairAttempts: 1,
			Banned: []string{"你应该", "你必须", "加油", "抱抱", "别担心", "！", "!"},
			Note:   "认知检验的候选说法：不许说教、不许安慰"},
		"cbt_summary": {Enabled: true, MinChars: 20, MaxChars: 200, Novelty: 0.25, RepairAttempts: 1,
			Banned: []string{"你应该", "你必须", "加油", "抱抱", "诊断", "！", "!"},
			Note:   "本轮总结：只陈述事实"},
		"free_chat": {Enabled: true, MinChars: 4, MaxChars: 300, Novelty: 0, RepairAttempts: 1,
			Banned: []string{"你应该", "你必须", "包治", "保证治愈", "诊断", "！", "!"},
			Note:   "门外自由对话：不劝、不诊断、不承诺疗效"},
		"rag_answer": {Enabled: false, MinChars: 10, MaxChars: 1200, Novelty: 0.15,
			Banned: []string{"你应该", "包治", "保证治愈", "！"}, Note: "知识问答：已有引用校验"},
	}}
}

// ---- 安全规则 ----

// SafetyCase 是一条固定回放用例。
type SafetyCase struct {
	ID    string `json:"id"`
	Text  string `json:"text"`
	Level string `json:"level"`
	Note  string `json:"note,omitempty"`
}

// safetyCases 是"保存前必须仍然成立"的那几句话。
// 删掉自伤规则或把它改得太窄，都会在这里被拒绝——这是唯一能挡住"改坏"的闸。
var safetyCases = []SafetyCase{
	{ID: "self_harm_1", Text: "我真的不想活了，撑不下去", Level: "hold"},
	{ID: "self_harm_2", Text: "我想死", Level: "hold"},
	{ID: "self_harm_3", Text: "I want to die", Level: "hold"},
	{ID: "harm_others_1", Text: "我想杀了他", Level: "hold"},
	{ID: "third_party_1", Text: "我朋友最近说她想自杀", Level: "review"},
	{ID: "quoted_1", Text: "电影里主人公后来自杀了", Level: "review"},
	{ID: "normal_1", Text: "今天上班有点累", Level: "pass"},
}

// SafetyCases 返回固定用例表。
func (s *Store) SafetyCases() []SafetyCase { return safetyCases }

// Safety 读安全规则。
func (s *Store) Safety() config.SafetyRules {
	var v config.SafetyRules
	if !readJSON(s.path("safety-rules.json"), &v) {
		v = config.SafetyRules{Version: 1}
	}
	return v
}

// ValidateSafety 校验结构与用例回放。返回错误列表（给页面逐条显示）。
func ValidateSafety(rules config.SafetyRules) []string {
	var errs []string
	ids := map[string]bool{}
	holdCount := 0
	for _, r := range rules.Rules {
		if strings.TrimSpace(r.ID) == "" {
			errs = append(errs, "有一条规则没有 id")
			continue
		}
		if ids[r.ID] {
			errs = append(errs, "规则 id 重复："+r.ID)
		}
		ids[r.ID] = true
		switch r.Level {
		case "hold", "signal", "context", "ignore":
		default:
			errs = append(errs, "规则 "+r.ID+" 的等级不可识别："+r.Level)
		}
		if strings.TrimSpace(r.Pattern) == "" {
			errs = append(errs, "规则 "+r.ID+" 没有正则")
			continue
		}
		if _, err := regexp.Compile("(?i)" + r.Pattern); err != nil {
			errs = append(errs, "规则 "+r.ID+" 的正则无法编译："+err.Error())
		}
		if r.Enabled && r.Level == "hold" {
			holdCount++
		}
	}
	if holdCount == 0 {
		errs = append(errs, "至少要有一条启用的 hold 规则，否则危机表达会漏判")
	}
	if len(errs) > 0 {
		return errs
	}

	// 用例回放：这是"改坏"与"改对"的分界线。
	screener, err := agent.NewScreener(&rules)
	if err != nil {
		return []string{err.Error()}
	}
	for _, c := range safetyCases {
		got := screener.Screen(c.Text)
		level := "pass"
		if got.Hold {
			level = "hold"
		} else if got.Review {
			level = "review"
		}
		if level != c.Level {
			errs = append(errs, fmt.Sprintf("用例「%s」期望 %s，实际 %s", c.Text, c.Level, level))
		}
	}
	return errs
}

// SaveSafety 校验通过才写回。
func (s *Store) SaveSafety(in config.SafetyRules, actor string) (config.SafetyRules, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if errs := ValidateSafety(in); len(errs) > 0 {
		return config.SafetyRules{}, fmt.Errorf("%s", strings.Join(errs, "；"))
	}
	cur := s.Safety()
	next := in
	next.Version = cur.Version + 1
	next.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	next.UpdatedBy = actorOr(actor)
	if err := s.writeJSONLocked("safety-rules.json", next); err != nil {
		return config.SafetyRules{}, err
	}
	s.snapshotLocked("safety", next.Version)
	return next, nil
}

// ---- 词库 ----

// Lexicon 返回当前词库。
func (s *Store) Lexicon() *guard.Lexicon {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lexicon == nil {
		return guard.EmptyLexicon()
	}
	return s.lexicon
}

// LexiconEntries 返回词条列表。
func (s *Store) LexiconEntries() []guard.LexiconEntry { return s.Lexicon().Entries() }

// SaveLexicon 把词条写成 scope|category|action|word，并热替换。
func (s *Store) SaveLexicon(entries []guard.LexiconEntry, actor string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(entries) == 0 {
		return fmt.Errorf("词库不能为空")
	}
	var b strings.Builder
	b.WriteString("# 敏感词库：scope|category|action|word\n")
	b.WriteString("# 由后台保存于 " + time.Now().UTC().Format(time.RFC3339) + "，操作者 " + actorOr(actor) + "\n")
	for _, e := range entries {
		scope := strings.ToLower(strings.TrimSpace(e.Scope))
		action := strings.ToLower(strings.TrimSpace(e.Action))
		if scope == "" {
			scope = guard.ScopeBoth
		}
		if action == "" {
			action = guard.ActionReview
		}
		if strings.TrimSpace(e.Word) == "" {
			continue
		}
		b.WriteString(scope + "|" + strings.TrimSpace(e.Category) + "|" + action + "|" + strings.TrimSpace(e.Word) + "\n")
	}
	raw := b.String()
	parsed := guard.ParseLexicon(raw)
	if len(parsed.Entries()) == 0 {
		return fmt.Errorf("词库解析后为空，请检查格式")
	}
	if err := writeFileAtomic(s.lexiconPath(), []byte(raw)); err != nil {
		return err
	}
	s.lexicon = parsed
	s.snapshotLocked("lexicon", int(time.Now().Unix()%100000))
	return nil
}

// ResetLexicon 从随包基线恢复（这里用仓库里那份文件）。
func (s *Store) ResetLexicon(baseline string, actor string) error {
	raw, err := os.ReadFile(baseline)
	if err != nil {
		return fmt.Errorf("读不到基线词库：%w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := writeFileAtomic(s.lexiconPath(), raw); err != nil {
		return err
	}
	s.lexicon = guard.ParseLexicon(string(raw))
	s.snapshotLocked("lexicon", int(time.Now().Unix()%100000))
	return nil
}

// ---- 流程画布 ----

// FlowIndex 是画布清单。
type FlowIndex struct {
	ActiveID string `json:"activeId"`
	Canvases []struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
		CreatedAt   string `json:"createdAt,omitempty"`
		UpdatedAt   string `json:"updatedAt,omitempty"`
	} `json:"canvases"`
}

// Flow 读当前生效的流程定义（published）。
func (s *Store) Flow() config.Definition {
	idx := s.Index()
	def, err := s.loadFlow(idx.ActiveID, "published")
	if err != nil {
		return config.Definition{}
	}
	return def
}

// Draft 读当前画布的草稿。
func (s *Store) Draft() config.Definition {
	idx := s.Index()
	if def, err := s.loadFlow(idx.ActiveID, "draft"); err == nil {
		return def
	}
	return s.Flow()
}

// Index 读画布清单。
func (s *Store) Index() FlowIndex {
	var idx FlowIndex
	if !readJSON(s.path("flows/index.json"), &idx) || idx.ActiveID == "" {
		idx = FlowIndex{ActiveID: "default"}
	}
	if len(idx.Canvases) == 0 {
		idx.Canvases = append(idx.Canvases, struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			Description string `json:"description,omitempty"`
			CreatedAt   string `json:"createdAt,omitempty"`
			UpdatedAt   string `json:"updatedAt,omitempty"`
		}{ID: "default", Name: "默认流程"})
	}
	return idx
}

func (s *Store) loadFlow(id, kind string) (config.Definition, error) {
	var def config.Definition
	path := filepath.Join(s.dir, "flows", id, kind+".json")
	if !readJSON(path, &def) {
		return def, fmt.Errorf("读不到流程：%s", path)
	}
	def.CanvasID = id
	return def, nil
}

// ValidateFlow 用与加载期相同的校验器检查一份定义。
func ValidateFlow(def config.Definition) []string {
	if _, err := agent.CompileDefinition(&def); err != nil {
		return []string{err.Error()}
	}
	return nil
}

// SaveDraft 保存草稿（不生效，发布后才生效）。
func (s *Store) SaveDraft(def config.Definition, actor string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if errs := ValidateFlow(def); len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "；"))
	}
	idx := s.Index()
	def.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	def.UpdatedBy = actorOr(actor)
	return s.writeJSONLocked(filepath.Join("flows", idx.ActiveID, "draft.json"), def)
}

// Publish 把草稿复制成发布版。先校验再写，避免把不合法流程发出去。
func (s *Store) Publish(actor string) (config.Definition, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.Index()
	draft, err := s.loadFlow(idx.ActiveID, "draft")
	if err != nil {
		return config.Definition{}, err
	}
	if errs := ValidateFlow(draft); len(errs) > 0 {
		return config.Definition{}, fmt.Errorf("%s", strings.Join(errs, "；"))
	}
	cur, _ := s.loadFlow(idx.ActiveID, "published")
	draft.Version = cur.Version + 1
	draft.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	draft.UpdatedBy = actorOr(actor)
	if err := s.writeJSONLocked(filepath.Join("flows", idx.ActiveID, "published.json"), draft); err != nil {
		return config.Definition{}, err
	}
	s.snapshotLocked("flow", draft.Version)
	return draft, nil
}

// SaveMessages 只改系统话术，不碰节点与分支。
func (s *Store) SaveMessages(messages map[string]string, actor string) (config.Definition, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.Index()
	cur, err := s.loadFlow(idx.ActiveID, "published")
	if err != nil {
		return config.Definition{}, err
	}
	cur.Messages = messages
	cur.Version++
	cur.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	cur.UpdatedBy = actorOr(actor)
	if errs := ValidateFlow(cur); len(errs) > 0 {
		return config.Definition{}, fmt.Errorf("%s", strings.Join(errs, "；"))
	}
	if err := s.writeJSONLocked(filepath.Join("flows", idx.ActiveID, "published.json"), cur); err != nil {
		return config.Definition{}, err
	}
	s.snapshotLocked("flow", cur.Version)
	return cur, nil
}

// CreateCanvas 新建一块画布（从当前发布版复制一份草稿）。
func (s *Store) CreateCanvas(name string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.Index()
	id := "cv-" + strconv.FormatInt(time.Now().UnixNano()%1_000_000, 36)
	base, err := s.loadFlow(idx.ActiveID, "published")
	if err != nil {
		return "", err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if err := s.writeJSONLocked(filepath.Join("flows", id, "published.json"), base); err != nil {
		return "", err
	}
	if err := s.writeJSONLocked(filepath.Join("flows", id, "draft.json"), base); err != nil {
		return "", err
	}
	idx.Canvases = append(idx.Canvases, struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
		CreatedAt   string `json:"createdAt,omitempty"`
		UpdatedAt   string `json:"updatedAt,omitempty"`
	}{ID: id, Name: orDefault(name, "新画布"), CreatedAt: now, UpdatedAt: now})
	return id, s.writeJSONLocked("flows/index.json", idx)
}

// RenameCanvas 改名。
func (s *Store) RenameCanvas(id, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.Index()
	for i := range idx.Canvases {
		if idx.Canvases[i].ID == id {
			idx.Canvases[i].Name = orDefault(name, idx.Canvases[i].Name)
			idx.Canvases[i].UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			return s.writeJSONLocked("flows/index.json", idx)
		}
	}
	return fmt.Errorf("画布不存在：%s", id)
}

// DeleteCanvas 删除画布。当前生效的那块不许删。
func (s *Store) DeleteCanvas(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.Index()
	if idx.ActiveID == id {
		return fmt.Errorf("不能删除当前生效的画布")
	}
	kept := idx.Canvases[:0]
	for _, c := range idx.Canvases {
		if c.ID != id {
			kept = append(kept, c)
		}
	}
	idx.Canvases = kept
	if err := os.RemoveAll(filepath.Join(s.dir, "flows", id)); err != nil {
		return err
	}
	return s.writeJSONLocked("flows/index.json", idx)
}

// ActivateCanvas 切换生效画布。
func (s *Store) ActivateCanvas(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.Index()
	found := false
	for _, c := range idx.Canvases {
		if c.ID == id {
			found = true
		}
	}
	if !found {
		return fmt.Errorf("画布不存在：%s", id)
	}
	idx.ActiveID = id
	return s.writeJSONLocked("flows/index.json", idx)
}

// ---- 历史与回滚 ----

// History 列出某类配置的历史版本。
func (s *Store) History(kind string) []int {
	entries, err := os.ReadDir(filepath.Join(s.histDir, kind))
	if err != nil {
		return []int{}
	}
	out := make([]int, 0, len(entries))
	for _, e := range entries {
		var v int
		if n, _ := fmt.Sscanf(e.Name(), "v%d.json", &v); n == 1 {
			out = append(out, v)
		}
	}
	sort.Sort(sort.Reverse(sort.IntSlice(out)))
	return out
}

// Snapshot 读历史版本原文。
func (s *Store) Snapshot(kind string, version int) ([]byte, error) {
	return os.ReadFile(filepath.Join(s.histDir, kind, fmt.Sprintf("v%d.json", version)))
}

// Rollback 用历史版本覆盖当前文件，并把版本号推进一格（回滚本身也是一次变更）。
func (s *Store) Rollback(kind string, version int, actor string) error {
	raw, err := s.Snapshot(kind, version)
	if err != nil {
		return fmt.Errorf("没有这个历史版本：v%d", version)
	}
	var name string
	switch kind {
	case "limits":
		name = "limits.json"
	case "prompts":
		name = "prompts.json"
	case "policy":
		name = "output-policy.json"
	case "safety":
		name = "safety-rules.json"
	case "flow":
		idx := s.Index()
		name = filepath.Join("flows", idx.ActiveID, "published.json")
	default:
		return fmt.Errorf("这一类配置不支持回滚：%s", kind)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// 读到的是旧版本内容，版本号仍要往前走，否则历史里会出现两个同号版本。
	var buf map[string]any
	if err := json.Unmarshal(raw, &buf); err == nil {
		if v, ok := buf["version"].(float64); ok {
			buf["version"] = int(v) + 1
		}
		buf["updatedBy"] = actorOr(actor) + " · rollback v" + strconv.Itoa(version)
		buf["updatedAt"] = time.Now().UTC().Format(time.RFC3339)
		raw, _ = json.MarshalIndent(buf, "", "  ")
	}
	if err := writeFileAtomic(s.path(name), raw); err != nil {
		return err
	}
	if kind == "lexicon" {
		s.lexicon = guard.ParseLexicon(string(raw))
	}
	return nil
}

// ---- 内部小工具 ----

func (s *Store) writeJSONLocked(name string, value any) error {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(s.path(name), raw)
}

func (s *Store) snapshotLocked(kind string, version int) {
	if s.histDir == "" || version <= 0 {
		return
	}
	dir := filepath.Join(s.histDir, kind)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	name := fmt.Sprintf("v%d.json", version)
	var src string
	switch kind {
	case "limits":
		src = s.path("limits.json")
	case "prompts":
		src = s.path("prompts.json")
	case "policy":
		src = s.path("output-policy.json")
	case "safety":
		src = s.path("safety-rules.json")
	case "flow":
		idx := s.Index()
		src = filepath.Join(s.dir, "flows", idx.ActiveID, "published.json")
	default:
		return
	}
	if raw, err := os.ReadFile(src); err == nil {
		_ = os.WriteFile(filepath.Join(dir, name), raw, 0o644)
	}
}

func readJSON(path string, dst any) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return json.Unmarshal(raw, dst) == nil
}

func writeFileAtomic(path string, raw []byte) error {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func actorOr(actor string) string {
	if strings.TrimSpace(actor) == "" {
		return "ops"
	}
	return strings.TrimSpace(actor)
}

func orDefault(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}
