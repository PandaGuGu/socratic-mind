package guard

import (
	"context"
	"time"

	"github.com/socraticmind/psychd/internal/domain"
)

// Rejected 是"输出没过闸"的错误。带上档位与违规详情，调用方据此决定兜底话术。
type Rejected struct {
	Profile   string
	Violation *Violation
}

func (r *Rejected) Error() string {
	return "输出未通过策略校验 [" + r.Profile + "]：" + r.Violation.Message
}

// AuditSink 记录一次拦截。落库还是打日志由实现决定，守卫本身不关心。
type AuditSink interface {
	RecordGuard(kind, rule, detail, profile, sessionID string, at time.Time)
}

// PolicySource 给守卫提供"当前生效的策略与词库"。
// 用函数而不是结构体，是因为配置会热加载，每次校验都要拿最新的。
type PolicySource struct {
	Checker func(profile string) Checker
	Lexicon func() *Lexicon
}

// GuardedChat 在模型端口外面套一层输出闸门。
//
// 与 Java 的 GuardedChatPort 同构：所有生成（改写、总结、门外、知识问答）都从这里出去，
// 拦截点只有一处，审计也只有一处。之前 Go 版只在 CBT 流程里手工校验，
// 知识问答的 rag_answer 档位实际上没生效——就是这个缺口。
type GuardedChat struct {
	inner  domain.ChatPort
	policy PolicySource
	sink   AuditSink
}

// NewGuardedChat 装配带闸门的模型端口。
func NewGuardedChat(inner domain.ChatPort, policy PolicySource, sink AuditSink) *GuardedChat {
	return &GuardedChat{inner: inner, policy: policy, sink: sink}
}

// ModelID 透传模型标识。
func (g *GuardedChat) ModelID() string { return g.inner.ModelID() }

// Chat 生成并校验；不合格时返回 *Rejected，由调用方退回模板或拒答。
func (g *GuardedChat) Chat(ctx context.Context, system, user, profile string) (string, error) {
	out, err := g.inner.Chat(ctx, system, user, profile)
	if err != nil {
		return out, err
	}
	if g.policy.Checker == nil {
		return out, nil
	}
	var lex *Lexicon
	if g.policy.Lexicon != nil {
		lex = g.policy.Lexicon()
	}
	if v := g.policy.Checker(profile).Inspect(out, user, lex); v != nil {
		if g.sink != nil {
			g.sink.RecordGuard("output_guard", v.Rule, v.Message, profile, "", time.Now().UTC())
		}
		return "", &Rejected{Profile: profile, Violation: v}
	}
	return out, nil
}
