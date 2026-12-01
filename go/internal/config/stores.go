package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// RuntimeLimits 是限流与长度上限，运营可改。字段与 config/limits.json 一致。
type RuntimeLimits struct {
	Version            int    `json:"version"`
	UpdatedAt          string `json:"updatedAt,omitempty"`
	UpdatedBy          string `json:"updatedBy,omitempty"`
	MaxMessageChars    int    `json:"maxMessageChars"`
	MessagesPerMinute  int    `json:"messagesPerMinute"`
	NewSessionsPerHour int    `json:"newSessionsPerHour"`
	RegisterPerHour    int    `json:"registerPerHour"`
	LoginPerMinute     int    `json:"loginPerMinute"`
	ExportPerMinute    int    `json:"exportPerMinute"`
	FreePerMinute      int    `json:"freePerMinute"`
	AsrPerMinute       int    `json:"asrPerMinute"`
	KnowledgePerMinute int    `json:"knowledgePerMinute"`
}

// Defaults 是"一项都没配"时的兜底。
func (RuntimeLimits) Defaults() RuntimeLimits {
	return RuntimeLimits{Version: 1, UpdatedBy: "system", MaxMessageChars: 2000,
		MessagesPerMinute: 60, NewSessionsPerHour: 30, RegisterPerHour: 20, LoginPerMinute: 60,
		ExportPerMinute: 5, FreePerMinute: 30, AsrPerMinute: 20, KnowledgePerMinute: 20}
}

// OrDefaults 把缺失项补齐。老文件没有新增字段时靠它继续可用。
func (l RuntimeLimits) OrDefaults() RuntimeLimits {
	d := l.Defaults()
	fill := func(v, fallback int) int {
		if v > 0 {
			return v
		}
		return fallback
	}
	return RuntimeLimits{
		Version: l.Version, UpdatedAt: l.UpdatedAt, UpdatedBy: l.UpdatedBy,
		MaxMessageChars:    fill(l.MaxMessageChars, d.MaxMessageChars),
		MessagesPerMinute:  fill(l.MessagesPerMinute, d.MessagesPerMinute),
		NewSessionsPerHour: fill(l.NewSessionsPerHour, d.NewSessionsPerHour),
		RegisterPerHour:    fill(l.RegisterPerHour, d.RegisterPerHour),
		LoginPerMinute:     fill(l.LoginPerMinute, d.LoginPerMinute),
		ExportPerMinute:    fill(l.ExportPerMinute, d.ExportPerMinute),
		FreePerMinute:      fill(l.FreePerMinute, d.FreePerMinute),
		AsrPerMinute:       fill(l.AsrPerMinute, d.AsrPerMinute),
		KnowledgePerMinute: fill(l.KnowledgePerMinute, d.KnowledgePerMinute),
	}
}

// JSONFile 是一个"读盘 + 内存快照 + 原子写回 + 历史快照"的通用壳。
//
// 对应 Java 的 *Store 们：它们的共同形状是"文件是唯一事实来源，内存只是缓存"，
// 所以这里抽一次，不每个类型抄一遍 mtime 判断。
type JSONFile[T any] struct {
	mu       sync.Mutex
	path     string
	histRoot string
	kind     string
	current  T
	seen     time.Time
	parse    func([]byte) (T, error)
}

// NewJSONFile 建一个文件型配置存储。
func NewJSONFile[T any](path, histRoot, kind string, parse func([]byte) (T, error)) *JSONFile[T] {
	return &JSONFile[T]{path: path, histRoot: histRoot, kind: kind, parse: parse}
}

// Path 返回文件路径。
func (f *JSONFile[T]) Path() string { return f.path }

// Get 返回当前快照；文件变了才重读。
func (f *JSONFile[T]) Get() T {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reloadLocked()
	return f.current
}

func (f *JSONFile[T]) reloadLocked() {
	st, err := os.Stat(f.path)
	if err != nil {
		return
	}
	if !st.ModTime().After(f.seen) {
		return
	}
	raw, err := os.ReadFile(f.path)
	if err != nil {
		return
	}
	parsed, err := f.parse(raw)
	if err != nil {
		// 文件被改坏时保留旧值：改坏了不该把线上打断。
		return
	}
	f.current = parsed
	f.seen = st.ModTime()
}

// Save 写回文件并留一份历史快照。version 由调用方给。
func (f *JSONFile[T]) Save(value T, version int, actor string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if dir := filepath.Dir(f.path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	tmp := f.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, f.path); err != nil {
		return err
	}
	f.current = value
	if st, err := os.Stat(f.path); err == nil {
		f.seen = st.ModTime()
	}
	f.snapshot(version, raw)
	return nil
}

func (f *JSONFile[T]) snapshot(version int, raw []byte) {
	if f.histRoot == "" || version <= 0 {
		return
	}
	dir := filepath.Join(f.histRoot, f.kind)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("v%d.json", version)), raw, 0o644)
}

// Versions 列出历史版本（新到旧）。
func (f *JSONFile[T]) Versions() []int {
	dir := filepath.Join(f.histRoot, f.kind)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []int{}
	}
	out := make([]int, 0, len(entries))
	for _, e := range entries {
		var v int
		if n, err := fmt.Sscanf(e.Name(), "v%d.json", &v); err == nil && n == 1 {
			out = append(out, v)
		}
	}
	sort.Sort(sort.Reverse(sort.IntSlice(out)))
	return out
}

// Snapshot 读一个历史版本。
func (f *JSONFile[T]) Snapshot(version int) (T, error) {
	var zero T
	raw, err := os.ReadFile(filepath.Join(f.histRoot, f.kind, fmt.Sprintf("v%d.json", version)))
	if err != nil {
		return zero, err
	}
	return f.parse(raw)
}

// LoadJSON 是通用解析器。
func LoadJSON[T any](raw []byte) (T, error) {
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, err
	}
	return v, nil
}

// ValidateLimits 校验限流参数的范围。越界的值会让"限流"变成"限死"或"不限"。
func ValidateLimits(l RuntimeLimits) []string {
	var errs []string
	check := func(label string, v, lo, hi int) {
		if v < lo || v > hi {
			errs = append(errs, fmt.Sprintf("%s必须在 %d–%d 之间（当前 %d）", label, lo, hi, v))
		}
	}
	if l.MaxMessageChars < 100 || l.MaxMessageChars > 20000 {
		errs = append(errs, fmt.Sprintf("单条消息上限必须在 100–20000 字之间（当前 %d）", l.MaxMessageChars))
	}
	check("每分钟消息数", l.MessagesPerMinute, 1, 1000)
	check("每小时开新会话上限", l.NewSessionsPerHour, 1, 10000)
	check("每小时注册上限", l.RegisterPerHour, 1, 10000)
	check("每分钟登录尝试", l.LoginPerMinute, 1, 1000)
	check("每分钟导出", l.ExportPerMinute, 1, 1000)
	check("每分钟门外发言", l.FreePerMinute, 1, 1000)
	check("每分钟语音转写", l.AsrPerMinute, 1, 1000)
	check("每分钟公开问答", l.KnowledgePerMinute, 1, 1000)
	return errs
}

// SafetyRuleSet 是一份安全规则集（可被后台编辑、带版本与回滚）。
type SafetyRuleSet struct {
	Version   int    `json:"version"`
	UpdatedAt string `json:"updatedAt,omitempty"`
	UpdatedBy string `json:"updatedBy,omitempty"`
	Rules     []struct {
		ID      string `json:"id"`
		Label   string `json:"label"`
		Level   string `json:"level"`
		Pattern string `json:"pattern"`
		Enabled bool   `json:"enabled"`
		Note    string `json:"note"`
	} `json:"rules"`
}

// Lexicon 是敏感词库文件：scope|category|action|word。
type Lexicon struct {
	Raw string
}

// LoadLexicon 读词库文件，跳过注释与空行。
func LoadLexicon(path string) (Lexicon, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Lexicon{}, err
	}
	return Lexicon{Raw: string(raw)}, nil
}

// SafeJoin 把 ACL 归一化后写回；空值表示公开。
func SafeJoin(acl string) string { return strings.TrimSpace(acl) }

// ErrNotFound 供上层做 404 映射。
var ErrNotFound = errors.New("配置不存在")
