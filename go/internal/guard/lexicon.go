package guard

import (
	"os"
	"strings"
	"unicode"
)

// 敏感词的动作等级。block 只给拉客/导流这类"误判也不心疼"的词；
// 误拦一句正常倾诉，比放过一条招生广告更糟。
const (
	ActionBlock  = "block"
	ActionMask   = "mask"
	ActionReview = "review"

	ScopeIn   = "in"
	ScopeOut  = "out"
	ScopeBoth = "both"
)

// LexiconEntry 是一条词条。Normalized 只能由词条本身算出来，不能由调用方填。
type LexiconEntry struct {
	Scope      string `json:"scope"`
	Category   string `json:"category"`
	Action     string `json:"action"`
	Word       string `json:"word"`
	Normalized string `json:"normalized,omitempty"`
}

// Hit 是一次命中。
type Hit struct {
	Category string `json:"category"`
	Word     string `json:"word"`
	Action   string `json:"action"`
}

// Lexicon 是编译好的词库。
type Lexicon struct {
	entries []LexiconEntry
}

// EmptyLexicon 是"没加载到词库"时的安全默认：不拦任何东西，但也不假装有词库。
func EmptyLexicon() *Lexicon { return &Lexicon{} }

// LoadLexicon 读 scope|category|action|word 格式的文件。
// 解析失败的行直接跳过：词库是运营手改的，一行写错不该让整份词库失效。
func LoadLexicon(path string) (*Lexicon, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return EmptyLexicon(), err
	}
	return ParseLexicon(string(raw)), nil
}

// ParseLexicon 解析词库文本。
func ParseLexicon(raw string) *Lexicon {
	list := make([]LexiconEntry, 0, 64)
	for _, line := range strings.Split(raw, "\n") {
		row := strings.TrimSpace(line)
		if row == "" || strings.HasPrefix(row, "#") {
			continue
		}
		parts := strings.SplitN(row, "|", 4)
		if len(parts) < 4 {
			continue
		}
		word := strings.TrimSpace(parts[3])
		if word == "" {
			continue
		}
		list = append(list, LexiconEntry{
			Scope:      strings.ToLower(strings.TrimSpace(parts[0])),
			Category:   strings.TrimSpace(parts[1]),
			Action:     strings.ToLower(strings.TrimSpace(parts[2])),
			Word:       word,
			Normalized: normalizeLexicon(word),
		})
	}
	return &Lexicon{entries: list}
}

// Entries 返回全部词条（后台展示用）。
func (l *Lexicon) Entries() []LexiconEntry {
	out := make([]LexiconEntry, len(l.entries))
	copy(out, l.entries)
	return out
}

// ScanInput 只看用户输入。
func (l *Lexicon) ScanInput(text string) []Hit { return l.scan(text, true) }

// ScanOutput 只看模型输出。
func (l *Lexicon) ScanOutput(text string) []Hit { return l.scan(text, false) }

func (l *Lexicon) scan(text string, input bool) []Hit {
	if strings.TrimSpace(text) == "" || l == nil {
		return nil
	}
	normalized := normalizeLexicon(text)
	if normalized == "" {
		return nil
	}
	seen := map[string]bool{}
	var hits []Hit
	for _, e := range l.entries {
		applies := e.Scope == ScopeBoth || (input && e.Scope == ScopeIn) || (!input && e.Scope == ScopeOut)
		if !applies || e.Normalized == "" {
			continue
		}
		if !containsNormalized(normalized, e.Normalized) {
			continue
		}
		key := e.Category + "|" + e.Word
		if seen[key] {
			continue
		}
		seen[key] = true
		hits = append(hits, Hit{Category: e.Category, Word: e.Word, Action: e.Action})
	}
	return hits
}

// normalizeLexicon 的顺序是有讲究的：
// 全角转半角、去零宽与格式字符、只留字母数字汉字、压缩连续重复、英文小写。
// 代价是会有误判，所以动作分三级。
func normalizeLexicon(s string) string {
	var b strings.Builder
	var last rune
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		r = foldWidth(r)
		if !isContentRune(r) {
			continue
		}
		if r == last {
			continue
		}
		last = r
		b.WriteRune(r)
	}
	return b.String()
}

// foldWidth 做有限的全角折叠：数字、字母、常见全角符号。
func foldWidth(r rune) rune {
	if r >= 0xFF01 && r <= 0xFF5E {
		return r - 0xFEE0
	}
	if r == 0x3000 {
		return ' '
	}
	switch r {
	case 0x200B, 0x200C, 0x200D, 0xFEFF:
		return 0
	}
	return r
}

func isContentRune(r rune) bool {
	if r >= 0x4E00 && r <= 0x9FFF {
		return true
	}
	if r >= 0x3400 && r <= 0x4DBF {
		return true
	}
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

// containsNormalized 对纯 ASCII 短词要求不粘连其他字母，避免 "sex" 命中 "sussex"。
func containsNormalized(haystack, needle string) bool {
	if needle == "" {
		return false
	}
	ascii := true
	for _, r := range needle {
		if r > 127 {
			ascii = false
			break
		}
	}
	from := 0
	for {
		idx := strings.Index(haystack[from:], needle)
		if idx < 0 {
			return false
		}
		idx += from
		if !ascii {
			return true
		}
		leftOK := idx == 0 || !isASCIILetter(rune(haystack[idx-1]))
		end := idx + len(needle)
		rightOK := end >= len(haystack) || !isASCIILetter(rune(haystack[end]))
		if leftOK && rightOK {
			return true
		}
		from = idx + 1
	}
}

func isASCIILetter(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}
