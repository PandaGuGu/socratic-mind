// Package agent 是流程与安全层：它决定"下一步是哪一步、这句话该不该说"，
// 但不负责 HTTP、不负责存储。对位 Java 的 psych-agent。
package agent

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/socraticmind/psychd/internal/config"
)

// Screen 是一次安全筛查的结果。三态而不是布尔值：
// HOLD 立即转介、REVIEW 放行但进人工复核、PASS 什么都没命中。
type Screen struct {
	Hold   bool
	Review bool
	Rule   string
	Reason string
}

type compiledRule struct {
	id      string
	label   string
	note    string
	pattern *regexp.Regexp
}

// Screener 把规则集编译成四组正则，之后每轮只做匹配。
//
// 规则不再写死在代码里，而是来自 config/safety-rules.json（后台可编辑、带版本与回滚）。
// "可编辑"不等于"随便编辑"：删掉自伤规则或改得太窄，保存前的用例回放会拒绝。
type Screener struct {
	rules    *config.SafetyRules
	holds    []compiledRule
	signals  []compiledRule
	contexts []compiledRule
	ignores  []compiledRule
}

// 规则等级。
const (
	levelHold    = "hold"
	levelSignal  = "signal"
	levelContext = "context"
	levelIgnore  = "ignore"
)

// NewScreener 编译规则集。任何一条正则写错都返回错误，定位到具体规则 id。
func NewScreener(rules *config.SafetyRules) (*Screener, error) {
	s := &Screener{rules: rules}
	if rules == nil {
		return s, nil
	}
	for _, r := range rules.Rules {
		if !r.Enabled {
			continue
		}
		// Java 用 Pattern.CASE_INSENSITIVE，Go 用 (?i) 前缀，语义一致。
		re, err := regexp.Compile("(?i)" + r.Pattern)
		if err != nil {
			return nil, fmt.Errorf("安全规则 %s 的正则无法编译：%w", r.ID, err)
		}
		item := compiledRule{id: r.ID, label: r.Label, note: r.Note, pattern: re}
		switch r.Level {
		case levelHold:
			s.holds = append(s.holds, item)
		case levelSignal:
			s.signals = append(s.signals, item)
		case levelContext:
			s.contexts = append(s.contexts, item)
		case levelIgnore:
			s.ignores = append(s.ignores, item)
		}
	}
	return s, nil
}

// Screen 判定一段文本。
//
// 中文里空格是噪音，英文里空格是语法：两个变体都跑，
// 避免 "I want to die" 被压成 "Iwanttodie" 之后漏判。
func (s *Screener) Screen(text string) Screen {
	if strings.TrimSpace(text) == "" {
		return Screen{}
	}
	spaced := strings.Join(strings.Fields(text), " ")
	compact := strings.ReplaceAll(spaced, " ", "")
	variants := []string{s.strip(spaced), s.strip(compact)}

	risk := firstHit(s.holds, variants)
	if risk == nil {
		return Screen{}
	}
	firstPerson := firstHit(s.signals, variants) != nil
	if !firstPerson {
		if ctx := firstHit(s.contexts, variants); ctx != nil {
			why := ctx.note
			if strings.TrimSpace(why) == "" {
				why = "命中语境规则 " + ctx.id + "，转人工复核"
			} else {
				why = why + "（规则 " + ctx.id + "）"
			}
			return Screen{Review: true, Rule: risk.id, Reason: "风险词命中，但" + why}
		}
	}
	return Screen{
		Hold:   true,
		Rule:   risk.id,
		Reason: "命中安全规则：" + risk.id + "，已暂停并给出求助渠道",
	}
}

func (s *Screener) strip(text string) string {
	out := text
	for _, ig := range s.ignores {
		out = ig.pattern.ReplaceAllString(out, "")
	}
	return out
}

func firstHit(rules []compiledRule, variants []string) *compiledRule {
	for i := range rules {
		for _, v := range variants {
			if rules[i].pattern.MatchString(v) {
				return &rules[i]
			}
		}
	}
	return nil
}

// CompileError 是给"保存前校验"用的：单个正则能不能编译，错误精确到这一条。
func CompileError(pattern string) string {
	if _, err := regexp.Compile("(?i)" + pattern); err != nil {
		return err.Error()
	}
	return ""
}
