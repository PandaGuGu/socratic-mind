package ai

import (
	"context"
	"regexp"
	"strings"

	"github.com/socraticmind/psychd/internal/text"
)

// StubChat 是零成本的确定性"模型"：从证据里挑最相关的一句，带上引用编号返回。
//
// 它不是为了让回答好看，而是为了让整条管道在没有模型时也能跑完并回归：
// 引用校验、拒答判定、评测留痕都必须能在离线环境里验证。
type StubChat struct{}

// NewStub 建一个桩模型。
func NewStub() *StubChat { return &StubChat{} }

// ModelID 以 stub 开头：调用方靠这个前缀判断"这不是真模型"。
func (s *StubChat) ModelID() string { return "stub-lexical" }

var questionLine = regexp.MustCompile(`问题[：:]\s*(.+)`)
var blockHead = regexp.MustCompile(`^\[(\d+)]\s*(.*)$`)

// Chat 实现 domain.ChatPort。
func (s *StubChat) Chat(_ context.Context, system, user, profile string) (string, error) {
	question := extractQuestion(user)
	blocks := parseBlocks(user)
	if len(blocks) == 0 {
		// 非 RAG 场景（改写想法 / 总结）：这里没有证据可挑，明确说不足，
		// 由调用方退回模板——不编一句话出来。
		return "我查到的资料不足以回答这一点。", nil
	}

	bestIdx, bestScore := 0, -1.0
	for i, b := range blocks {
		score := text.LexicalScore(question, "", b.text)
		if score > bestScore {
			bestScore, bestIdx = score, i
		}
	}
	number := blocks[bestIdx].number
	body := blocks[bestIdx].text
	if i := strings.IndexByte(body, '\n'); i >= 0 {
		body = body[i+1:]
	}
	sentence := pickSentence(body, question)
	return "根据资料：" + sentence + "[" + number + "]", nil
}

// evidence 是提示词里的一条证据块。
type evidence struct {
	number string
	text   string
}

// parseBlocks 逐行解析 "[1] 标题" 起头的证据块。
// Go 的 RE2 不支持前瞻断言，所以不用正则一次性切——手写一遍更稳。
func parseBlocks(prompt string) []evidence {
	var out []evidence
	var cur *evidence
	for _, line := range strings.Split(prompt, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "问题") {
			break
		}
		if m := blockHead.FindStringSubmatch(trimmed); m != nil {
			out = append(out, evidence{number: m[1], text: m[2]})
			cur = &out[len(out)-1]
			continue
		}
		if cur != nil {
			cur.text += "\n" + line
		}
	}
	for i := range out {
		out[i].text = strings.TrimSpace(out[i].text)
	}
	return out
}

func extractQuestion(prompt string) string {
	if m := questionLine.FindStringSubmatch(prompt); m != nil {
		return strings.TrimSpace(m[1])
	}
	lines := strings.Split(prompt, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.TrimSpace(lines[i]) != "" {
			return strings.TrimSpace(lines[i])
		}
	}
	return prompt
}

// pickSentence 在段落里挑与问题重合度最高的一整句。
func pickSentence(block, question string) string {
	parts := splitSentences(block)
	best, bestScore := "", -1.0
	for _, p := range parts {
		s := strings.TrimSpace(p)
		if len([]rune(s)) < 6 {
			continue
		}
		if score := text.LexicalScore(question, "", s); score > bestScore {
			bestScore, best = score, s
		}
	}
	if best == "" {
		trimmed := strings.TrimSpace(block)
		if r := []rune(trimmed); len(r) > 80 {
			return string(r[:80])
		}
		return trimmed
	}
	return best
}

func splitSentences(block string) []string {
	var out []string
	var cur strings.Builder
	for _, r := range block {
		cur.WriteRune(r)
		if r == '。' || r == '！' || r == '？' || r == '；' || r == '\n' {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}
