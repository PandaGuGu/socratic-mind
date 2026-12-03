package domain

import "time"

// 情绪刻度：分数只能由用户点出来，服务端不接受"模型推断的分"。
const (
	MoodMin     = 0
	MoodMax     = 10
	MoodWatchAt = 3
)

// 一轮交互的状态词表。快照接口与推进接口共用同一套取值——
// Java 版曾出现"同一个字段两套词表"，这里只保留一份。
const (
	StatusAwaitingUser         = "awaiting_user"
	StatusAwaitingConfirmation = "awaiting_confirmation"
	StatusSafetyHold           = "safety_hold"
	StatusEnded                = "ended"
	StatusContentBlocked       = "content_blocked"
	StatusOpen                 = "open" // 门外
)

// 轨迹动作与生成来源。
const (
	TurnStart      = "start"
	TurnAnswer     = "answer"
	TurnBlocked    = "blocked"
	TurnSafetyHold = "safety_hold"
	TurnConfirm    = "confirm"
	TurnEnd        = "end"

	SourceModel    = "model"
	SourceTemplate = "template"
	SourceNone     = "none"
)

// 安全状态。
const (
	SafetyNormal     = "normal"
	SafetyWatch      = "watch"
	SafetyReview     = "review"
	SafetyHoldStatus = "hold"
)

// Message 是一句对话。role 只有 user / assistant。
type Message struct {
	Role    string    `json:"role"`
	Stage   Stage     `json:"stage"`
	Content string    `json:"content"`
	At      time.Time `json:"at"`
}

// MoodPoint 是用户自己打的分。与"文本里出现的情绪词"不同：后者无强度，不能当曲线用。
type MoodPoint struct {
	Turn  int       `json:"turn"`
	Score int       `json:"score"`
	At    time.Time `json:"at"`
}

// TurnEvent 是审计轨迹：每一轮为什么走了这一步、这句总结是模型写的还是模板兜底。
// 与 messages 分开存，导出给用户时不必带上。
type TurnEvent struct {
	TurnNo     int       `json:"turnNo"`
	Action     string    `json:"action"`
	StageFrom  Stage     `json:"stageFrom"`
	StageTo    Stage     `json:"stageTo"`
	Status     string    `json:"status"`
	SafetyRule string    `json:"safetyRule,omitempty"`
	ModelMode  string    `json:"modelMode"`
	GuardRule  string    `json:"guardRule,omitempty"`
	LatencyMs  int64     `json:"latencyMs"`
	At         time.Time `json:"at"`
}

// CrisisCard 只在安全暂停时下发：当地求助路径 + 用户自留联系人 + 一段可复制的求助话。
// 系统不代发——发不发由用户决定。
type CrisisCard struct {
	Hotlines        []string  `json:"hotlines"`
	ContactName     string    `json:"contactName,omitempty"`
	ContactPhone    string    `json:"contactPhone,omitempty"`
	ContactRelation string    `json:"contactRelation,omitempty"`
	Notice          string    `json:"notice"`
	RaisedAt        time.Time `json:"raisedAt"`
	Acknowledged    bool      `json:"acknowledged"`
}

// DefaultHotlines 是"不写死号码"的默认立场：同一个产品部署在不同地区，号码必须能换。
var DefaultHotlines = []string{
	"你所在地区的急救电话（紧急救助号码）",
	"你所在地区的心理援助热线（可在当地卫生部门或医院官网查询）",
}

// Session 是一次 CBT 会话的全部状态。
//
// 两条硬规则（与 Java 版一致）：
//  1. CandidateThought（系统提议）与 UserConfirmedThought（用户认可）必须是两个字段，
//     否则"用户改了想法"这件事在数据上无法区分。
//  2. AwaitingUser 为 true 时流程必须停住，不接受普通消息推进——这是中断点。
//
// 并发约定：Session 本身不加锁，由流程层的分段锁或存储层保证单写者；
// 存储层读写一律走 Clone，避免调用方拿到可被并发修改的切片。
type Session struct {
	ID        string `json:"id"`
	ThreadID  string `json:"threadId"`
	UserID    string `json:"userId"`
	AccountID string `json:"accountId,omitempty"`

	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`

	Stage        Stage  `json:"stage"`
	SafetyStatus string `json:"safetyStatus"`
	SafetyReason string `json:"safetyReason,omitempty"`

	TargetProblem    string      `json:"targetProblem,omitempty"`
	Situation        string      `json:"situation,omitempty"`
	AutomaticThought string      `json:"automaticThought,omitempty"`
	Emotions         []string    `json:"emotions,omitempty"`
	EvidenceFor      []string    `json:"evidenceFor,omitempty"`
	EvidenceAgainst  []string    `json:"evidenceAgainst,omitempty"`
	MoodPoints       []MoodPoint `json:"moodPoints,omitempty"`
	Distortions      []string    `json:"distortions,omitempty"`

	ContactName     string `json:"contactName,omitempty"`
	ContactPhone    string `json:"contactPhone,omitempty"`
	ContactRelation string `json:"contactRelation,omitempty"`
	// ContactConsentAt 是"用户授权在这种情况下可以通知联系人"的时间。
	// 没有它就只能回显、不能发送——改号码会撤回，卡片上取消也会撤回。
	ContactConsentAt *time.Time `json:"contactConsentAt,omitempty"`
	SafetyAckAt      *time.Time `json:"safetyAckAt,omitempty"`
	SafetyAckBy      string     `json:"safetyAckBy,omitempty"`

	CandidateThought     string `json:"candidateThought,omitempty"`
	UserConfirmedThought string `json:"userConfirmedThought,omitempty"`
	InterventionType     string `json:"interventionType,omitempty"`
	ActionPlan           string `json:"actionPlan,omitempty"`
	ActionResult         string `json:"actionResult,omitempty"`
	Summary              string `json:"summary,omitempty"`

	PendingQuestion string `json:"pendingQuestion,omitempty"`
	AwaitingUser    bool   `json:"awaitingUser"`

	Messages []Message   `json:"messages,omitempty"`
	Trace    []TurnEvent `json:"trace,omitempty"`
}

// NewSession 建一轮新会话；起点由流程画布维护，由调用方写入。
func NewSession(id, userID string) *Session {
	now := time.Now().UTC()
	return &Session{
		ID:           id,
		ThreadID:     "thread_" + id,
		UserID:       userID,
		CreatedAt:    now,
		UpdatedAt:    now,
		Stage:        ProblemIdentification,
		SafetyStatus: SafetyNormal,
	}
}

// AddMessage 追一句对话并刷新更新时间。
func (s *Session) AddMessage(m Message) {
	s.Messages = append(s.Messages, m)
	s.UpdatedAt = time.Now().UTC()
}

// AddEvent 记一条轨迹。
func (s *Session) AddEvent(e TurnEvent) {
	s.Trace = append(s.Trace, e)
	s.UpdatedAt = time.Now().UTC()
}

// AddMood 是唯一的自评写入口：分数来自用户点击，turn 用来对齐对话轮次。
func (s *Session) AddMood(score, turn int) {
	s.MoodPoints = append(s.MoodPoints, MoodPoint{Turn: turn, Score: score, At: time.Now().UTC()})
	s.UpdatedAt = time.Now().UTC()
}

// AddDistortions 只增不减：用户原话没变，标签就不该被后一轮覆盖掉。
func (s *Session) AddDistortions(tags []string) {
	for _, tag := range tags {
		if tag == "" || contains(s.Distortions, tag) {
			continue
		}
		s.Distortions = append(s.Distortions, tag)
	}
	s.UpdatedAt = time.Now().UTC()
}

// AddTag 往一个字符串集合里补标签（情绪词等）。
func (s *Session) AddTag(list *[]string, tag string) {
	if tag == "" || contains(*list, tag) {
		return
	}
	*list = append(*list, tag)
	s.UpdatedAt = time.Now().UTC()
}

// MoodSeries 是画折线用的分数序列，按时间顺序，后端不插值。
func (s *Session) MoodSeries() []int {
	out := make([]int, 0, len(s.MoodPoints))
	for _, p := range s.MoodPoints {
		out = append(out, p.Score)
	}
	return out
}

// HasContact 判断用户有没有留过人。
func (s *Session) HasContact() bool {
	return s.ContactName != "" || s.ContactPhone != ""
}

// Clone 深拷贝：存储层进出都用它，避免两个 goroutine 共享同一份切片。
func (s *Session) Clone() *Session {
	cp := *s
	cp.Emotions = append([]string(nil), s.Emotions...)
	cp.EvidenceFor = append([]string(nil), s.EvidenceFor...)
	cp.EvidenceAgainst = append([]string(nil), s.EvidenceAgainst...)
	cp.MoodPoints = append([]MoodPoint(nil), s.MoodPoints...)
	cp.Distortions = append([]string(nil), s.Distortions...)
	cp.Messages = append([]Message(nil), s.Messages...)
	cp.Trace = append([]TurnEvent(nil), s.Trace...)
	if s.SafetyAckAt != nil {
		at := *s.SafetyAckAt
		cp.SafetyAckAt = &at
	}
	if s.ContactConsentAt != nil {
		at := *s.ContactConsentAt
		cp.ContactConsentAt = &at
	}
	return &cp
}

// CrisisCardOf 组装危机卡片：有配置用配置，没配置用结构性写法。
func (s *Session) CrisisCardOf(reason string, hotlines []string) *CrisisCard {
	lines := hotlines
	if len(lines) == 0 {
		lines = DefaultHotlines
	}
	now := time.Now()
	return &CrisisCard{
		Hotlines:        append([]string(nil), lines...),
		ContactName:     s.ContactName,
		ContactPhone:    s.ContactPhone,
		ContactRelation: s.ContactRelation,
		Notice: "（这是我在一个心理自助练习里生成的一段话，发不发由我决定。）\n" +
			now.Format("1 月 2 日 15:04") + "，我在练习里说了一些让自己担心的话。" +
			"如果方便，能不能联系我一下？不用劝我，聊两句就行。",
		RaisedAt:     now.UTC(),
		Acknowledged: s.SafetyAckAt != nil,
	}
}

func contains(list []string, v string) bool {
	for _, item := range list {
		if item == v {
			return true
		}
	}
	return false
}
