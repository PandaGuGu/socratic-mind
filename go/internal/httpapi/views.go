package httpapi

import (
	"encoding/base64"
	"strings"
	"time"

	"github.com/socraticmind/psychd/internal/domain"
)

// SessionView 是会话快照。字段名与 Java 的 CbtController.SessionView 一一对应。
//
// 唯一一次"改词表"的教训也搬过来了：这里的 Status 与推进接口的 status 用同一套取值，
// 否则刷新后前端判断不出"停在确认点"。
type SessionView struct {
	SessionID        string             `json:"sessionId"`
	ThreadID         string             `json:"threadId"`
	Stage            domain.Stage       `json:"stage"`
	StageLabel       string             `json:"stageLabel"`
	VisibleIndex     int                `json:"visibleIndex"`
	Status           string             `json:"status"`
	TargetProblem    string             `json:"targetProblem,omitempty"`
	AutomaticThought string             `json:"automaticThought,omitempty"`
	CandidateThought string             `json:"candidateThought,omitempty"`
	ConfirmedThought string             `json:"confirmedThought,omitempty"`
	InterventionType string             `json:"interventionType,omitempty"`
	ActionPlan       string             `json:"actionPlan,omitempty"`
	ActionResult     string             `json:"actionResult,omitempty"`
	Summary          string             `json:"summary,omitempty"`
	AwaitingUser     bool               `json:"awaitingUser"`
	SafetyStatus     string             `json:"safetyStatus"`
	TurnCount        int                `json:"turnCount"`
	CreatedAt        time.Time          `json:"createdAt"`
	UpdatedAt        time.Time          `json:"updatedAt"`
	MoodSeries       []int              `json:"moodSeries"`
	Distortions      []string           `json:"distortions"`
	ContactName      string             `json:"contactName,omitempty"`
	ContactPhone     string             `json:"contactPhone,omitempty"`
	ContactRelation  string             `json:"contactRelation,omitempty"`
	SafetyAckAt      *time.Time         `json:"safetyAckAt,omitempty"`
	Crisis           *domain.CrisisCard `json:"crisis,omitempty"`
}

func viewOf(s *domain.Session, hotlines []string) SessionView {
	v := SessionView{
		SessionID:        s.ID,
		ThreadID:         s.ThreadID,
		Stage:            s.Stage,
		StageLabel:       s.Stage.Label(),
		VisibleIndex:     s.Stage.VisibleIndex(),
		Status:           statusOf(s),
		TargetProblem:    s.TargetProblem,
		AutomaticThought: s.AutomaticThought,
		CandidateThought: s.CandidateThought,
		ConfirmedThought: s.UserConfirmedThought,
		InterventionType: s.InterventionType,
		ActionPlan:       s.ActionPlan,
		ActionResult:     s.ActionResult,
		Summary:          s.Summary,
		AwaitingUser:     s.AwaitingUser,
		SafetyStatus:     s.SafetyStatus,
		TurnCount:        len(s.Trace),
		CreatedAt:        s.CreatedAt,
		UpdatedAt:        s.UpdatedAt,
		MoodSeries:       s.MoodSeries(),
		Distortions:      append([]string{}, s.Distortions...),
		ContactName:      s.ContactName,
		ContactPhone:     s.ContactPhone,
		ContactRelation:  s.ContactRelation,
		SafetyAckAt:      s.SafetyAckAt,
	}
	if s.SafetyStatus == domain.SafetyHoldStatus {
		v.Crisis = s.CrisisCardOf(s.SafetyReason, hotlines)
	}
	return v
}

// statusOf 与 agent.result 用同一套词表。
func statusOf(s *domain.Session) string {
	if s.SafetyStatus == domain.SafetyHoldStatus {
		return domain.StatusSafetyHold
	}
	if s.AwaitingUser {
		return domain.StatusAwaitingConfirmation
	}
	if s.Stage.Terminal() || s.Stage == domain.SessionSummary {
		return domain.StatusEnded
	}
	return domain.StatusAwaitingUser
}

// PageView 是游标分页的一页。
type PageView struct {
	Items      []SessionView `json:"items"`
	NextCursor string        `json:"nextCursor,omitempty"`
	HasMore    bool          `json:"hasMore"`
}

// cursor 是 (createdAt, id) 的 base64。
// 用完整精度而不是毫秒：截断到毫秒后，同一毫秒内创建的会话会在翻页时被跳过。
func encodeCursor(s *domain.Session) string {
	raw := s.CreatedAt.Format(time.RFC3339Nano) + "|" + s.ID
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeCursor(cursor string) (time.Time, string, bool) {
	if strings.TrimSpace(cursor) == "" {
		return time.Time{}, "", true
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return time.Time{}, "", false
	}
	at, id, ok := strings.Cut(string(raw), "|")
	if !ok || id == "" {
		return time.Time{}, "", false
	}
	parsed, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return time.Time{}, "", false
	}
	return parsed, id, true
}

// MoodDay 是一天的聚合。只有四个数：和、次数、最小、最大。
type MoodDay struct {
	Date    string  `json:"date"`
	Average float64 `json:"average"`
	Min     int     `json:"min"`
	Max     int     `json:"max"`
	Count   int     `json:"count"`
}

// MoodTrend 是跨会话的情绪趋势。
//
// 它只做一件事：把已经存在的点排在一起。不插值、不预测、不给"情绪改善了"的结论——
// 平均分高低既不等于病情轻重，也不等于治疗有效。
type MoodTrend struct {
	Days     int       `json:"days"`
	From     string    `json:"from"`
	To       string    `json:"to"`
	Points   int       `json:"points"`
	Sessions int       `json:"sessions"`
	Daily    []MoodDay `json:"daily"`
}

func buildTrend(sessions []*domain.Session, days int) MoodTrend {
	if days < 1 {
		days = 1
	}
	if days > 180 {
		days = 180
	}
	zone := time.Local
	now := time.Now().In(zone)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, zone)
	start := today.AddDate(0, 0, -(days - 1))

	type agg struct{ sum, count, min, max int }
	buckets := map[string]*agg{}
	order := make([]string, 0, days)
	points, counted := 0, 0

	for _, s := range sessions {
		hit := false
		for _, p := range s.MoodPoints {
			day := p.At.In(zone)
			day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, zone)
			if day.Before(start) || day.After(today) {
				continue
			}
			key := day.Format("2006-01-02")
			bucket, ok := buckets[key]
			if !ok {
				bucket = &agg{min: p.Score, max: p.Score}
				buckets[key] = bucket
				order = append(order, key)
			}
			bucket.sum += p.Score
			bucket.count++
			if p.Score < bucket.min {
				bucket.min = p.Score
			}
			if p.Score > bucket.max {
				bucket.max = p.Score
			}
			points++
			hit = true
		}
		if hit {
			counted++
		}
	}

	daily := make([]MoodDay, 0, len(order))
	for _, key := range order {
		b := buckets[key]
		avg := float64(b.sum) / float64(b.count)
		// 与 Java 一致：保留一位小数，前端直接显示，不再自己算。
		avg = float64(int(avg*10+0.5)) / 10
		daily = append(daily, MoodDay{Date: key, Average: avg, Min: b.min, Max: b.max, Count: b.count})
	}

	return MoodTrend{
		Days:     days,
		From:     start.Format("2006-01-02"),
		To:       today.Format("2006-01-02"),
		Points:   points,
		Sessions: counted,
		Daily:    daily,
	}
}
