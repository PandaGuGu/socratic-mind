package guard

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/socraticmind/psychd/internal/config"
)

// Inspect 做一次完整校验：长度、禁句、敏感词、与输入的重合度。
//
// 三条规则都朝"误判可以接受、漏判不可以"偏：误判的代价是退回模板，
// 漏判的代价是用户看到一句系统不该说的话。
func (c Checker) Inspect(text, source string, lex *Lexicon) *Violation {
	if !c.profile.Enabled {
		return nil
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return &Violation{Rule: c.name + ".empty", Message: "输出为空"}
	}
	n := utf8.RuneCountInString(trimmed)
	if c.profile.MinChars > 0 && n < c.profile.MinChars {
		return &Violation{Rule: fmt.Sprintf("%s.min_chars", c.name),
			Message: fmt.Sprintf("短于 %d 字（实际 %d）", c.profile.MinChars, n)}
	}
	if c.profile.MaxChars > 0 && n > c.profile.MaxChars {
		return &Violation{Rule: fmt.Sprintf("%s.max_chars", c.name),
			Message: fmt.Sprintf("长于 %d 字（实际 %d）", c.profile.MaxChars, n)}
	}
	for _, word := range c.profile.Banned {
		if word != "" && strings.Contains(trimmed, word) {
			return &Violation{Rule: fmt.Sprintf("%s.banned", c.name),
				Message: fmt.Sprintf("命中禁句「%s」", word)}
		}
	}
	if lex != nil {
		for _, hit := range lex.ScanOutput(trimmed) {
			if hit.Action == ActionReview {
				continue
			}
			return &Violation{Rule: fmt.Sprintf("%s.lexicon", c.name),
				Message: fmt.Sprintf("命中敏感词「%s」（%s）", hit.Word, hit.Category)}
		}
	}
	// 重合度：输出里的内容二字组有多少能在输入里找到。
	// 它是启发式，用途是拦住"凭空加戏"，不是判断真假。
	if c.profile.Novelty > 0 && strings.TrimSpace(source) != "" {
		if score := Novelty(trimmed, source); score < c.profile.Novelty {
			return &Violation{Rule: fmt.Sprintf("%s.novelty", c.name),
				Message: fmt.Sprintf("与输入重合度 %.2f，低于阈值 %.2f", score, c.profile.Novelty)}
		}
	}
	return nil
}

// Check 是只看输出本身的版本（没有输入可比时用）。
func (c Checker) Check(text string) *Violation { return c.Inspect(text, "", nil) }

// stopGrams 是高频虚词二连字。不排除它们，任何中文句子的重合度都会虚高。
var stopGrams = map[string]bool{
	"的了": true, "是在": true, "我们": true, "你们": true, "他们": true, "这个": true,
	"那个": true, "就是": true, "不是": true, "可以": true, "一个": true, "什么": true,
	"因为": true, "所以": true, "但是": true, "如果": true, "已经": true, "还是": true,
	"这样": true, "那样": true, "自己": true, "然后": true, "现在": true, "时候": true,
	"觉得": true, "有点": true, "一点": true, "而且": true, "或者": true, "只是": true,
}

// Novelty 返回输出中有多少内容二字组能在输入里找到（1.0 = 全来自输入）。
func Novelty(output, source string) float64 {
	grams := contentGrams(output)
	if len(grams) == 0 {
		return 1
	}
	haystack := stripPunct(source)
	hit := 0
	for _, g := range grams {
		if strings.Contains(haystack, g) {
			hit++
		}
	}
	return float64(hit) / float64(len(grams))
}

func contentGrams(text string) []string {
	normalized := stripPunct(text)
	runes := []rune(normalized)
	seen := map[string]bool{}
	out := make([]string, 0, len(runes))
	for i := 0; i+1 < len(runes); i++ {
		g := string(runes[i : i+2])
		if stopGrams[g] || seen[g] {
			continue
		}
		seen[g] = true
		out = append(out, g)
	}
	return out
}

// stripPunct 只留字母数字汉字，标点与空白全是噪声。
func stripPunct(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	for _, r := range text {
		if isContentRune(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// FromPolicy 把配置里的一个 profile 变成可执行的检查器（带完整字段）。
func FromPolicyFull(p config.PolicyProfile, name string) Checker {
	return Checker{name: name, profile: p}
}
