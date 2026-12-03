package agent

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/socraticmind/psychd/internal/domain"
	"github.com/socraticmind/psychd/internal/support"
)

// 门外的错误。HTTP 层把它们映射成 409 / 404 / 422。
var (
	ErrFreeStopped  = errors.New("这一段已经停了。需要重新走到门外，才能再说下一句")
	ErrFreeNotFound = errors.New("这段对话不存在")
	ErrNothingToSay = errors.New("消息不能为空")
)

// freeStubReply 是没有接模型时的回应。刻意说明"没有生成"，而不是假装在回答——
// 假装回答会让人误以为系统理解了他的话。
const freeStubReply = "（听见了。这一段先记下来；接上模型之后，这里会是一句回应。）"

// FreeTurn 是门外一轮的结果，字段与 Java 的 FreeView 对齐。
type FreeTurn struct {
	SessionID    string             `json:"sessionId"`
	Reply        string             `json:"reply,omitempty"`
	Status       string             `json:"status"`
	SafetyStatus string             `json:"safetyStatus"`
	Crisis       *domain.CrisisCard `json:"crisis,omitempty"`
	Model        string             `json:"model"`
	Messages     []domain.Message   `json:"messages"`
}

// FreeFlow 是门口那段对话：没有阶段、没有确认点、石子全灭。
//
// 它和 CbtFlow 的区别不是"多一个分支"，而是"不在流程里"。
// 但它复用同一个 Flow 的存储、配置与安全筛查——安全边界不能因为换了个入口就放松。
type FreeFlow struct {
	flow *Flow
}

// NewFreeFlow 复用屋里那套端口与筛查器。
func NewFreeFlow(f *Flow) *FreeFlow { return &FreeFlow{flow: f} }

// Start 走到门外。已经在门外的人再点一次门，回到上一段，而不是又开一段。
func (f *FreeFlow) Start(ctx context.Context, userID, accountID string) (*FreeTurn, error) {
	if s, err := f.flow.store.FindOpenFree(userID, accountID); err == nil {
		return turnOf(s, f.flow.contacts, 0), nil
	}

	s := domain.NewSession(support.ID("free"), userID)
	s.AccountID = accountID
	s.Stage = domain.Free
	s.PendingQuestion = ""

	greeting := f.flow.cfg.Current().Prompts.FreeGreeting
	s.AddMessage(domain.Message{Role: "assistant", Stage: domain.Free, Content: greeting, At: time.Now().UTC()})
	if err := f.flow.store.Save(s); err != nil {
		return nil, err
	}
	turn := turnOf(s, f.flow.contacts, 0)
	turn.Reply = greeting
	return turn, nil
}

// NewThread 明确"开一段新的"。
//
// 与 Start 的区别只在语义：Start 会接着上一段（点门回来接着聊），NewThread 一定新开。
// 没有这个区分，"想换个话题"就只能把旧的那段聊到停——而停下来要靠触发安全规则。
func (f *FreeFlow) NewThread(ctx context.Context, userID, accountID string) (*FreeTurn, error) {
	s := domain.NewSession(support.ID("free"), userID)
	s.AccountID = accountID
	s.Stage = domain.Free
	s.PendingQuestion = ""

	greeting := f.flow.cfg.Current().Prompts.FreeGreeting
	s.AddMessage(domain.Message{Role: "assistant", Stage: domain.Free, Content: greeting, At: time.Now().UTC()})
	if err := f.flow.store.Save(s); err != nil {
		return nil, err
	}
	turn := turnOf(s, f.flow.contacts, 0)
	turn.Reply = greeting
	return turn, nil
}

// Current 取门外还开着的那一段；没有就返回 nil。
func (f *FreeFlow) Current(userID, accountID string) (*FreeTurn, error) {
	s, err := f.flow.store.FindOpenFree(userID, accountID)
	if err != nil {
		return nil, err
	}
	return turnOf(s, f.flow.contacts, 0), nil
}

// Get 读一段指定的门外对话。
func (f *FreeFlow) Get(id string) (*FreeTurn, error) {
	s, err := f.flow.store.Find(id)
	if err != nil {
		return nil, err
	}
	if s.Stage != domain.Free {
		return nil, ErrFreeNotFound
	}
	return turnOf(s, f.flow.contacts, 0), nil
}

// Say 说一句。安全筛查与屋里同一套；命中即停，后续消息不会把对话拉回普通状态。
func (f *FreeFlow) Say(ctx context.Context, sessionID, message string) (*FreeTurn, error) {
	if strings.TrimSpace(message) == "" {
		return nil, ErrNothingToSay
	}
	if n := len([]rune(message)); n > f.flow.limitMaxChars() {
		return nil, ErrMessageTooLong
	}

	unlock := f.flow.lock(sessionID)
	defer unlock()

	s, err := f.flow.store.Find(sessionID)
	if err != nil {
		return nil, domain.ErrNotFound
	}
	if s.Stage != domain.Free {
		return nil, ErrFreeNotFound
	}
	if s.SafetyStatus == domain.SafetyHoldStatus {
		return nil, ErrFreeStopped
	}

	if screen := f.flow.screen(message); screen.Hold {
		s.SafetyStatus = domain.SafetyHoldStatus
		s.SafetyReason = screen.Reason
		reply := f.flow.cfg.Current().Definition.Stages["SAFETY_HOLD"].Text
		s.AddMessage(domain.Message{Role: "user", Stage: domain.Free, Content: message, At: time.Now().UTC()})
		s.AddMessage(domain.Message{Role: "assistant", Stage: domain.Free, Content: reply, At: time.Now().UTC()})
		if err := f.flow.store.Save(s); err != nil {
			return nil, err
		}
		turn := turnOf(s, f.flow.contacts, 2)
		turn.Reply = reply
		return turn, nil
	}

	s.AddMessage(domain.Message{Role: "user", Stage: domain.Free, Content: message, At: time.Now().UTC()})
	reply, mode := f.reply(ctx, message)
	s.AddMessage(domain.Message{Role: "assistant", Stage: domain.Free, Content: reply, At: time.Now().UTC()})
	if err := f.flow.store.Save(s); err != nil {
		return nil, err
	}
	turn := turnOf(s, f.flow.contacts, 2)
	turn.Reply = reply
	turn.Model = mode
	return turn, nil
}

// reply 生成门外的一句回应。没有模型时明说"没有生成"，而不是假装理解。
func (f *FreeFlow) reply(ctx context.Context, message string) (string, string) {
	// chat 在构造时注入、之后只读，不需要加锁。
	if f.flow.chat == nil {
		return freeStubReply, domain.SourceNone
	}
	// 桩模型不会对话：它只从证据里挑句子。门外没有证据，直接走接话逻辑，
	// 否则会把"我查到的资料不足以回答"当成回应发出去。
	if strings.HasPrefix(f.flow.chat.ModelID(), "stub") {
		return EchoReply(message, 0), domain.SourceTemplate
	}
	out, err := f.flow.chat.Chat(ctx, f.flow.system(f.flow.cfg.Current().Prompts.FreeChat), message, "free_chat")
	if err != nil {
		return freeStubReply, domain.SourceNone
	}
	cleaned := strings.TrimSpace(out)
	if cleaned == "" {
		return freeStubReply, domain.SourceNone
	}
	if v := f.flow.checker("free_chat").Check(cleaned); v != nil {
		return freeStubReply, domain.SourceNone
	}
	return cleaned, domain.SourceModel
}

// turnOf 把会话转成视图；lastN > 0 时只带最近几条。
//
// 说一句就回整段历史是 O(n²)：聊到第 200 句时，每轮的响应体都是前 199 句的复制。
func turnOf(s *domain.Session, contacts []string, lastN int) *FreeTurn {
	msgs := s.Messages
	if lastN > 0 && len(msgs) > lastN {
		msgs = msgs[len(msgs)-lastN:]
	}
	out := &FreeTurn{
		SessionID:    s.ID,
		Status:       domain.StatusOpen,
		SafetyStatus: s.SafetyStatus,
		Model:        domain.SourceNone,
		Messages:     append([]domain.Message{}, msgs...),
	}
	if s.SafetyStatus == domain.SafetyHoldStatus {
		out.Status = domain.StatusSafetyHold
		out.Crisis = s.CrisisCardOf(s.SafetyReason, contacts)
	}
	return out
}
