package agent

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/socraticmind/psychd/internal/config"
	"github.com/socraticmind/psychd/internal/domain"
	"github.com/socraticmind/psychd/internal/guard"
	"github.com/socraticmind/psychd/internal/support"
)

// 流程层的错误。HTTP 层只做映射，不猜业务含义。
var (
	// ErrConfirmNotAllowed 表示"当前不在待确认状态"——通常是另一个标签页刚确认过。
	ErrConfirmNotAllowed = errors.New("当前不在待确认状态，无法确认")
	// ErrWrongDoor 表示把屋里的接口用在门外那段对话上（或反过来）。
	ErrWrongDoor = errors.New("这一段不走流程")
	// ErrMessageTooLong 由长度上限触发。
	ErrMessageTooLong = errors.New("单条消息超过允许的最大长度")
)

// Result 是一轮交互的结果：前端只读这些字段，不写状态。
// 字段名与 Java 的 TurnResult 保持一致，前端不用改。
type Result struct {
	SessionID            string             `json:"sessionId"`
	Stage                domain.Stage       `json:"stage"`
	StageLabel           string             `json:"stageLabel"`
	VisibleIndex         int                `json:"visibleIndex"`
	Status               string             `json:"status"`
	Response             string             `json:"response"`
	AwaitingConfirmation bool               `json:"awaitingConfirmation"`
	SafetyStatus         string             `json:"safetyStatus,omitempty"`
	ConfirmedThought     string             `json:"confirmedThought,omitempty"`
	Distortions          []string           `json:"distortions"`
	MoodSeries           []int              `json:"moodSeries"`
	Crisis               *domain.CrisisCard `json:"crisis,omitempty"`
}

// Gen 是"一句话 + 它是谁写的"。
// 调用方必须知道这句是模型写的、模板兜底的，还是被策略挡下的——否则事后无法复核。
type Gen struct {
	Text string
	Mode string
	Rule string
}

const lockStripes = 64

// Flow 是 CBT 状态机的实现。
//
// 与知识问答的关键差别：这里**有中断**。走到 ACTION_CONFIRM 时 AwaitingUser=true，
// 只能用 Confirm 推进，普通消息推不动。
type Flow struct {
	store    domain.SessionStore
	chat     domain.ChatPort
	contacts []string
	cfg      *config.Provider

	// 按会话分段的锁：同一会话的"读状态 → 改状态 → 整轮落库"必须串行。
	// 不加锁时两个并发消息会各自读到同一个 stage，然后先后覆盖，结果是丢一条消息。
	locks [lockStripes]sync.Mutex

	idem *idempotency

	// 安全筛查器按规则集缓存：规则没变就不重新编译那十几条正则。
	smu      sync.RWMutex
	rules    *config.SafetyRules
	screener *Screener

	counselor string
}

// NewFlow 装配流程层。chat 可以为 nil，表示"只用模板，不接模型"。
func NewFlow(store domain.SessionStore, chat domain.ChatPort, cfg *config.Provider, contacts []string) (*Flow, error) {
	f := &Flow{
		store:     store,
		chat:      chat,
		cfg:       cfg,
		contacts:  contacts,
		idem:      newIdempotency(10_000, 10*time.Minute),
		counselor: defaultCounselor,
	}
	if _, err := f.Definition(); err != nil {
		return nil, err
	}
	return f, nil
}

// Definition 取当前生效的流程定义（已校验）。
func (f *Flow) Definition() (*Definition, error) {
	return CompileDefinition(f.cfg.Current().Definition)
}

func (f *Flow) limitMaxChars() int {
	if l := f.cfg.Current().Limits; l != nil && l.MaxMessageChars > 0 {
		return l.MaxMessageChars
	}
	return 2000
}

// lock 按会话 id 取一把锁。用取模而不是每会话一把，避免锁表随会话数无限增长。
func (f *Flow) lock(sessionID string) func() {
	sum := sha256.Sum256([]byte(sessionID))
	idx := binary.BigEndian.Uint32(sum[:4]) % lockStripes
	mu := &f.locks[idx]
	mu.Lock()
	return mu.Unlock
}

// Start 开一轮：会话记在设备名下，登录时同时挂到账号下。
func (f *Flow) Start(ctx context.Context, userID, accountID string) (*Result, error) {
	t0 := time.Now()
	def, err := f.Definition()
	if err != nil {
		return nil, err
	}
	s := domain.NewSession(support.ID("cbt"), userID)
	s.AccountID = accountID

	start := def.StartStage()
	question := def.TextOf(start)
	s.Stage = start
	s.PendingQuestion = question
	s.AddMessage(domain.Message{Role: "assistant", Stage: start, Content: question, At: time.Now().UTC()})

	return f.finish(s, start, domain.TurnStart, domain.StatusAwaitingUser, question, "", domain.SourceNone, "", t0)
}

// Handle 推进一轮，带幂等键。
//
// 键必须在锁内查与写：放在外面会变成"先查缓存 → 进锁 → 执行 → 写缓存"，
// 两个并发的同 clientMessageId 请求会双双查空、先后进锁、各推进一轮。
func (f *Flow) Handle(ctx context.Context, sessionID, message, clientMessageID string) (*Result, error) {
	if n := len([]rune(message)); n > f.limitMaxChars() {
		return nil, ErrMessageTooLong
	}
	key := ""
	if clientMessageID != "" {
		key = sessionID + "|m|" + clientMessageID
	}
	unlock := f.lock(sessionID)
	defer unlock()

	if prev := f.idem.get(key); prev != nil {
		return prev, nil
	}
	out, err := f.handleLocked(ctx, sessionID, message)
	if err != nil {
		return nil, err
	}
	f.idem.put(key, out)
	return out, nil
}

func (f *Flow) handleLocked(ctx context.Context, sessionID, message string) (*Result, error) {
	t0 := time.Now()
	s, err := f.require(sessionID)
	if err != nil {
		return nil, err
	}
	def, err := f.Definition()
	if err != nil {
		return nil, err
	}
	from := s.Stage

	// 终态之后说什么都推不动：安全暂停仍回求助话术，其余回"这一轮已结束"。
	if from.Terminal() {
		reply := def.Message("stage_ended", nil)
		status := domain.StatusEnded
		if from == domain.SafetyHold {
			reply = def.TextOf(domain.SafetyHold)
			status = domain.StatusSafetyHold
		}
		return f.finish(s, from, domain.TurnBlocked, status, reply, "", domain.SourceNone, "", t0)
	}

	// 安全分流每轮都跑，不是只跑第一轮。
	screen := f.screen(message)
	if screen.Hold {
		s.SafetyStatus = domain.SafetyHoldStatus
		s.SafetyReason = screen.Reason
		s.Stage = domain.SafetyHold
		s.AwaitingUser = false
		reply := def.TextOf(domain.SafetyHold)
		s.AddMessage(domain.Message{Role: "user", Stage: domain.SafetyHold, Content: message, At: time.Now().UTC()})
		s.AddMessage(domain.Message{Role: "assistant", Stage: domain.SafetyHold, Content: reply, At: time.Now().UTC()})
		slog.Warn("安全分流触发", "session", s.ID, "rule", screen.Rule)
		return f.finish(s, from, domain.TurnSafetyHold, domain.StatusSafetyHold, reply, screen.Rule, domain.SourceNone, "", t0)
	}

	// 命中风险词但语境指向他人/引用：不暂停，但必须留痕并进人工复核队列。
	safetyRule := ""
	if screen.Review {
		s.SafetyStatus = domain.SafetyReview
		s.SafetyReason = screen.Reason
		safetyRule = screen.Rule
		slog.Info("安全分流转人工复核", "session", s.ID, "rule", screen.Rule)
	}

	// 中断点：普通消息推不动确认节点，只能把待确认的话再说一遍。
	if s.AwaitingUser {
		s.AddMessage(domain.Message{Role: "user", Stage: s.Stage, Content: message, At: time.Now().UTC()})
		reply := def.Message("confirm_required", nil) + "\n\n" + s.PendingQuestion
		s.AddMessage(domain.Message{Role: "assistant", Stage: s.Stage, Content: reply, At: time.Now().UTC()})
		return f.finish(s, from, domain.TurnBlocked, domain.StatusAwaitingConfirmation, reply, safetyRule, domain.SourceNone, "", t0)
	}

	s.AddMessage(domain.Message{Role: "user", Stage: from, Content: message, At: time.Now().UTC()})

	var (
		reply     string
		modelMode = domain.SourceNone
		guardRule string
	)

	switch from {
	case domain.ProblemIdentification:
		s.TargetProblem = message
		s.Situation = message
		f.advance(s, def, from)
		reply = def.TextOf(s.Stage)

	case domain.CognitiveExtraction:
		s.AutomaticThought = message
		// 偏差标签只用于"提示从哪个方向找不同情况"，不写进总结、不告诉用户"你有 XX 思维"。
		s.AddDistortions(TagDistortions(message))
		f.advance(s, def, from)
		reply = renderText(def.TextOf(s.Stage), map[string]string{"thought": message})

	case domain.CognitiveReview:
		s.EvidenceAgainst = append(s.EvidenceAgainst, message)
		// 候选想法必须是"改写后的判断"，不能直接拿证据原句顶替——
		// 否则确认环节记下的是事实，不是用户认可的新说法。
		gen := f.balance(ctx, s, message, def)
		s.CandidateThought = gen.Text
		modelMode, guardRule = gen.Mode, gen.Rule
		f.advance(s, def, from)
		reply = def.TextOf(s.Stage)

	case domain.InterventionDecision:
		s.InterventionType = classifyIntervention(message, def.raw.Intervention)
		s.ActionPlan = message
		f.advance(s, def, from)
		if s.Stage == domain.ActionConfirm {
			s.AwaitingUser = true
		}
		reply = renderText(def.TextOf(s.Stage), map[string]string{
			"thought": support.OrFallback(s.CandidateThought, "（未填写）"),
			"plan":    message,
		})

	case domain.ActionReview:
		s.ActionResult = message
		f.advance(s, def, from)
		gen := f.summarize(ctx, s, def)
		s.Summary = gen.Text
		modelMode, guardRule = gen.Mode, gen.Rule
		reply = gen.Text + "\n\n这一轮到这里。记录已经存下了。"

	case domain.BehavioralExperiment, domain.PracticalProblemSolving:
		// 分支节点问的是"更具体的那一步"，用它的回答覆盖行动计划。
		s.ActionPlan = message
		f.advance(s, def, from)
		if s.Stage == domain.ActionConfirm {
			s.AwaitingUser = true
		}
		reply = renderText(def.TextOf(s.Stage), map[string]string{
			"thought": support.OrFallback(s.CandidateThought, "（未填写）"),
			"plan":    message,
		})

	case domain.Free:
		return nil, ErrWrongDoor

	default:
		reply = def.Message("stage_ended", nil)
	}

	s.PendingQuestion = reply
	s.AddMessage(domain.Message{Role: "assistant", Stage: s.Stage, Content: reply, At: time.Now().UTC()})

	status := domain.StatusAwaitingUser
	switch {
	case s.AwaitingUser:
		status = domain.StatusAwaitingConfirmation
	case s.Stage == domain.SessionSummary:
		status = domain.StatusEnded
	}
	return f.finish(s, from, domain.TurnAnswer, status, reply, safetyRule, modelMode, guardRule, t0)
}

// Confirm 是唯一能写入 UserConfirmedThought 的入口。普通消息永远改不了这个字段。
func (f *Flow) Confirm(ctx context.Context, sessionID, thought, clientMessageID string) (*Result, error) {
	key := ""
	if clientMessageID != "" {
		key = sessionID + "|c|" + clientMessageID
	}
	unlock := f.lock(sessionID)
	defer unlock()

	if prev := f.idem.get(key); prev != nil {
		return prev, nil
	}
	t0 := time.Now()
	s, err := f.require(sessionID)
	if err != nil {
		return nil, err
	}
	def, err := f.Definition()
	if err != nil {
		return nil, err
	}
	from := s.Stage
	if from != domain.ActionConfirm || !s.AwaitingUser {
		return nil, ErrConfirmNotAllowed
	}
	confirmed := strings.TrimSpace(thought)
	if confirmed == "" {
		confirmed = s.CandidateThought
	}
	s.UserConfirmedThought = confirmed
	s.AwaitingUser = false
	f.advance(s, def, from)

	question := def.TextOf(s.Stage)
	reply := renderText(def.Message("confirm_ack", nil), map[string]string{
		"thought": confirmed,
		"plan":    support.OrFallback(s.ActionPlan, ""),
	}) + "\n\n" + question
	s.PendingQuestion = question
	// 记在"确认之后实际到的那个阶段"，而不是写死 ACTION_REVIEW：
	// 画布可以把下一步改到别处，写死会让消息挂到错误的节点上。
	s.AddMessage(domain.Message{Role: "assistant", Stage: s.Stage, Content: reply, At: time.Now().UTC()})

	out, err := f.finish(s, from, domain.TurnConfirm, domain.StatusAwaitingUser, reply, "", domain.SourceNone, "", t0)
	if err != nil {
		return nil, err
	}
	f.idem.put(key, out)
	return out, nil
}

// End 由用户主动结束这一轮。
func (f *Flow) End(ctx context.Context, sessionID string) (*Result, error) {
	unlock := f.lock(sessionID)
	defer unlock()

	t0 := time.Now()
	s, err := f.require(sessionID)
	if err != nil {
		return nil, err
	}
	def, err := f.Definition()
	if err != nil {
		return nil, err
	}
	from := s.Stage
	s.Stage = domain.Ended
	s.AwaitingUser = false
	return f.finish(s, from, domain.TurnEnd, domain.StatusEnded, def.Message("end", nil), "", domain.SourceNone, "", t0)
}

// History 取这一轮的全部对话。
func (f *Flow) History(sessionID string) ([]domain.Message, error) {
	s, err := f.require(sessionID)
	if err != nil {
		return nil, err
	}
	return s.Messages, nil
}

// Session 取会话快照（HTTP 层用来拼视图）。
func (f *Flow) Session(sessionID string) (*domain.Session, error) {
	return f.require(sessionID)
}

func (f *Flow) require(sessionID string) (*domain.Session, error) {
	s, err := f.store.Find(sessionID)
	if err != nil {
		return nil, err
	}
	if s.Stage == domain.Free {
		return nil, ErrWrongDoor
	}
	return s, nil
}

// advance 前往下一步：先看分支规则，再退回默认去向。
// 判断节点会被连续求值，不等待用户输入；成环时显式报错，而不是静默停住。
func (f *Flow) advance(s *domain.Session, def *Definition, from domain.Stage) {
	visited := map[domain.Stage]bool{from: true}
	target := resolve(s, def, from)
	for target != "" {
		stage := domain.Stage(target)
		if !stage.Valid() {
			panic("流程配置指向未知节点：" + target) // 加载期已校验，走到这里是代码缺陷
		}
		if visited[stage] {
			panic("流程配置存在环：" + target)
		}
		visited[stage] = true
		s.Stage = stage
		s.UpdatedAt = time.Now().UTC()
		if stage != domain.Condition {
			return
		}
		target = resolve(s, def, stage)
	}
}

// resolve 按顺序试分支，第一条命中就返回；都不命中走 next。
func resolve(s *domain.Session, def *Definition, from domain.Stage) string {
	spec, ok := def.Spec(from)
	if !ok {
		return ""
	}
	for _, br := range spec.Branches {
		if whenHolds(s, br.When) {
			return br.To
		}
	}
	return spec.Next
}

func whenHolds(s *domain.Session, when string) bool {
	if v, ok := strings.CutPrefix(when, "intervention="); ok {
		return s.InterventionType == v
	}
	switch when {
	case "confirmed":
		return s.UserConfirmedThought != ""
	case "not_confirmed":
		return s.UserConfirmedThought == ""
	case "else":
		return true
	}
	return false
}

// classifyIntervention 的判定顺序固定（行为实验 → 认知重构 → 自我观察），
// 避免"调整词表"把已有样本的归类悄悄换掉。
func classifyIntervention(plan string, table map[string][]string) string {
	for _, t := range []string{"behavioral_experiment", "cognitive_restructuring"} {
		for _, word := range table[t] {
			if word != "" && strings.Contains(plan, word) {
				return t
			}
		}
	}
	return "self_monitoring"
}

// balance 把"原想法 + 新证据"合成一句更接近事实的说法。模板兜底，模型可用时优先用模型。
func (f *Flow) balance(ctx context.Context, s *domain.Session, evidence string, def *Definition) Gen {
	thought := support.OrFallback(s.AutomaticThought, "（未填写）")
	template := def.Message("balance_template", map[string]string{
		"thought":  thought,
		"evidence": support.TrimRunes(evidence, 40),
	})
	if def.ModelOf(domain.CognitiveReview) == "none" || f.chat == nil {
		return Gen{Text: template, Mode: domain.SourceTemplate}
	}

	prompt := "原想法：" + thought + "\n新信息：" + evidence + "\n"
	out, err := f.chat.Chat(ctx, f.system(balanceTask), prompt, "cbt_balance")
	if err != nil {
		rule := ""
		var rejected *guard.Rejected
		if errors.As(err, &rejected) {
			rule = rejected.Violation.Rule
		}
		slog.Warn("平衡想法生成失败，退回模板", "err", err, "rule", rule)
		return Gen{Text: template, Mode: domain.SourceTemplate, Rule: rule}
	}
	cleaned := strings.Trim(strings.TrimSpace(out), "\"“”「」")
	if cleaned == "" || strings.Contains(cleaned, "资料不足") {
		return Gen{Text: template, Mode: domain.SourceTemplate}
	}
	// 输出校验已经在 GuardedChat 里做过一次（那里读的是最新策略，保存即生效）。
	// 这里不再按启动快照复核，否则后台刚关掉的档位要等下一次配置热加载才放开。
	return Gen{Text: cleaned, Mode: domain.SourceModel}
}

// summarize 优先用模型，但输出不合格时退回模板——记录不能因为模型抽风而没有内容。
func (f *Flow) summarize(ctx context.Context, s *domain.Session, def *Definition) Gen {
	values := map[string]string{
		"situation": support.OrFallback(s.Situation, "（未填写）"),
		"thought":   support.OrFallback(s.AutomaticThought, "（未填写）"),
		"evidence":  support.OrFallback(s.CandidateThought, "（未填写）"),
		"plan":      support.OrFallback(s.ActionPlan, "（未填写）"),
	}
	template := def.Message("summary_template", values)
	if def.ModelOf(domain.ActionReview) == "none" || f.chat == nil {
		return Gen{Text: template, Mode: domain.SourceTemplate}
	}

	prompt := "情境：" + values["situation"] + "\n当时的想法：" + values["thought"] +
		"\n后来看到的信息：" + values["evidence"] + "\n行动：" + values["plan"] + "\n"
	out, err := f.chat.Chat(ctx, f.system(summaryTask), prompt, "cbt_summary")
	if err != nil {
		rule := ""
		var rejected *guard.Rejected
		if errors.As(err, &rejected) {
			rule = rejected.Violation.Rule
		}
		slog.Warn("总结调用模型失败，退回模板", "err", err, "rule", rule)
		return Gen{Text: template, Mode: domain.SourceTemplate, Rule: rule}
	}
	cleaned := strings.TrimSpace(out)
	if cleaned == "" || strings.Contains(cleaned, "资料不足") {
		return Gen{Text: template, Mode: domain.SourceTemplate}
	}
	return Gen{Text: cleaned, Mode: domain.SourceModel}
}

func (f *Flow) checker(profile string) guard.Checker {
	return guard.NewRegistry(f.cfg.Current().Policy).For(profile)
}

// finish 落事件 + 存会话 + 组装结果。三件事绑在一起，避免某条分支忘了写轨迹。
func (f *Flow) finish(s *domain.Session, from domain.Stage, action, status, response,
	safetyRule, modelMode, guardRule string, t0 time.Time) (*Result, error) {

	s.AddEvent(domain.TurnEvent{
		TurnNo:     len(s.Trace) + 1,
		Action:     action,
		StageFrom:  from,
		StageTo:    s.Stage,
		Status:     status,
		SafetyRule: safetyRule,
		ModelMode:  modelMode,
		GuardRule:  guardRule,
		LatencyMs:  time.Since(t0).Milliseconds(),
		At:         time.Now().UTC(),
	})
	if err := f.store.Save(s); err != nil {
		return nil, err
	}
	return f.result(s, status, response), nil
}

func (f *Flow) result(s *domain.Session, status, response string) *Result {
	hold := s.SafetyStatus == domain.SafetyHoldStatus
	out := &Result{
		SessionID:            s.ID,
		Stage:                s.Stage,
		StageLabel:           s.Stage.Label(),
		VisibleIndex:         s.Stage.VisibleIndex(),
		Status:               status,
		Response:             response,
		AwaitingConfirmation: s.AwaitingUser,
		SafetyStatus:         s.SafetyStatus,
		ConfirmedThought:     s.UserConfirmedThought,
		Distortions:          append([]string{}, s.Distortions...),
		MoodSeries:           s.MoodSeries(),
	}
	if hold {
		out.Crisis = s.CrisisCardOf(s.SafetyReason, f.contacts)
	}
	return out
}

// screen 用当前快照的规则做筛查；规则换代时重新编译一次。
func (f *Flow) screen(text string) Screen {
	snap := f.cfg.Current()
	f.smu.RLock()
	cur, rules := f.screener, f.rules
	f.smu.RUnlock()

	if cur == nil || rules != snap.Safety {
		compiled, err := NewScreener(snap.Safety)
		if err != nil {
			slog.Error("安全规则编译失败，本进程内退化为不拦截", "err", err)
			compiled = &Screener{}
		}
		f.smu.Lock()
		f.screener, f.rules = compiled, snap.Safety
		f.smu.Unlock()
		cur = compiled
	}
	return cur.Screen(text)
}

func renderText(text string, vars map[string]string) string {
	return support.Render(text, vars)
}

// idempotency 是"短时间内重试不重复推进"的缓存。
// 重启或多实例会失效，但同一进程内，重复发送不会把流程推进两次。
type idempotency struct {
	mu    sync.Mutex
	ttl   time.Duration
	max   int
	items map[string]idemItem
}

type idemItem struct {
	value *Result
	at    time.Time
}

func newIdempotency(max int, ttl time.Duration) *idempotency {
	return &idempotency{ttl: ttl, max: max, items: make(map[string]idemItem, 64)}
}

// get 传空 key 一律返回 nil：没带幂等键的请求本来就不该命中缓存。
func (c *idempotency) get(key string) *Result {
	if key == "" {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	item, ok := c.items[key]
	if !ok || time.Since(item.at) > c.ttl {
		delete(c.items, key)
		return nil
	}
	return item.value
}

func (c *idempotency) put(key string, value *Result) {
	if key == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.items) >= c.max {
		// 超限时先清过期，再不行就整表重建：会话轮次是短时语义，不追求精确 LRU。
		for k, v := range c.items {
			if time.Since(v.at) > c.ttl {
				delete(c.items, k)
			}
		}
		if len(c.items) >= c.max {
			c.items = make(map[string]idemItem, c.max/2)
		}
	}
	c.items[key] = idemItem{value: value, at: time.Now()}
}
