package assessment

import (
	"sort"
	"time"

	"github.com/socraticmind/psychd/internal/domain"
	"github.com/socraticmind/psychd/internal/storage"
)

const (
	moodDays       = 30
	maxScorePoints = 20
)

// AnswerRow 是报告里的一行逐题作答。未作答写 -1 / "未作答"，
// 而不是留空——空白在报告里读起来像"这题不存在"。
type AnswerRow struct {
	LinkID       string `json:"linkId"`
	Text         string `json:"text"`
	Ordinal      int    `json:"ordinal"`
	Label        string `json:"label"`
	Source       string `json:"source,omitempty"`
	EvidenceSpan string `json:"evidenceSpan,omitempty"`
}

// MoodDay 是一天的情绪均值。
type MoodDay struct {
	Date  string  `json:"date"`
	Value float64 `json:"value"`
}

// ScorePoint 是一次量表总分。
type ScorePoint struct {
	Date  string `json:"date"`
	Total int    `json:"total"`
	Max   int    `json:"max"`
}

// Report 是一页可核对的东西：测量、轨迹、逐题、边界。
//
// 模型不参与这份报告：所有数字都是算出来的，所有文字都是配置或固定文案。
// 这样"这个分数怎么来的"永远能答，而不是"模型总结的"。
type Report struct {
	RunID             string       `json:"runId"`
	Instrument        string       `json:"instrument"`
	InstrumentVersion string       `json:"instrumentVersion"`
	Title             string       `json:"title"`
	Purpose           string       `json:"purpose"`
	Status            string       `json:"status"`
	SubmittedAt       string       `json:"submittedAt,omitempty"`
	Total             *int         `json:"total,omitempty"`
	MaxTotal          int          `json:"maxTotal"`
	BandCode          string       `json:"bandCode,omitempty"`
	BandLabel         string       `json:"bandLabel,omitempty"`
	BandRange         string       `json:"bandRange,omitempty"`
	BandEvidence      string       `json:"bandEvidence,omitempty"`
	PreviousTotal     *int         `json:"previousTotal,omitempty"`
	PreviousAt        string       `json:"previousAt,omitempty"`
	Delta             *int         `json:"delta,omitempty"`
	SafetyStatus      string       `json:"safetyStatus,omitempty"`
	SafetyItem        string       `json:"safetyItem,omitempty"`
	Answers           []AnswerRow  `json:"answers"`
	Mood              []MoodDay    `json:"mood"`
	Scores            []ScorePoint `json:"scores"`
}

// Reports 组装报告。它需要会话存储来合并"房间时期"的情绪点——
// 那些点存在会话里，历史不搬家，图上就不会凭空少几天。
type Reports struct {
	store    *storage.Assessments
	sessions domain.SessionStore
}

// NewReports 装配报告服务。sessions 可以为 nil（只跑量表模块时）。
func NewReports(store *storage.Assessments, sessions domain.SessionStore) *Reports {
	return &Reports{store: store, sessions: sessions}
}

// Build 生成报告正文。run 必须是已提交的——未提交的没有可核对的结果。
func (r *Reports) Build(run domain.AssessmentRun) (Report, error) {
	in, err := r.store.Instrument(run.InstrumentCode, run.InstrumentVersion)
	if err != nil {
		return Report{}, domain.Invalid("这一轮对应的量表版本已不可读")
	}
	answers, err := r.store.Answers(run.ID)
	if err != nil {
		return Report{}, err
	}
	byLink := make(map[string]domain.AssessmentAnswer, len(answers))
	for _, a := range answers {
		byLink[a.LinkID] = a
	}

	rows := make([]AnswerRow, 0, len(in.Items))
	for _, item := range in.Items {
		a, ok := byLink[item.LinkID]
		if !ok {
			rows = append(rows, AnswerRow{LinkID: item.LinkID, Text: item.Text, Ordinal: -1, Label: "未作答"})
			continue
		}
		rows = append(rows, AnswerRow{
			LinkID: item.LinkID, Text: item.Text, Ordinal: a.Ordinal,
			Label: in.LabelOf(a.Ordinal), Source: a.Source, EvidenceSpan: a.EvidenceSpan,
		})
	}

	// 与"上一次同量表的已提交结果"比：跨工具比较没有意义。
	history, err := r.store.RunsByOwner(run.OwnerID, 60)
	if err != nil {
		return Report{}, err
	}
	var previous *domain.AssessmentRun
	for i := range history {
		h := history[i]
		if !h.Submitted() || h.TotalScore == nil || h.ID == run.ID {
			continue
		}
		if h.InstrumentCode != run.InstrumentCode || !h.StartedAt.Before(run.StartedAt) {
			continue
		}
		if previous == nil || h.StartedAt.After(previous.StartedAt) {
			previous = &history[i]
		}
	}
	var delta *int
	if run.TotalScore != nil && previous != nil {
		d := *run.TotalScore - *previous.TotalScore
		delta = &d
	}

	report := Report{
		RunID: run.ID, Instrument: run.InstrumentCode, InstrumentVersion: run.InstrumentVersion,
		Title: in.Title, Purpose: run.Purpose, Status: run.Status,
		Total: run.TotalScore, MaxTotal: in.MaxTotal(), BandCode: run.BandCode,
		SafetyStatus: run.SafetyStatus, SafetyItem: run.SafetyItem,
		Answers: rows, Mood: r.MoodDaily(run.OwnerID, run.AccountID, moodDays),
		Scores: r.scoreSeries(run, in),
	}
	if run.SubmittedAt != nil {
		report.SubmittedAt = run.SubmittedAt.Format(time.RFC3339Nano)
	}
	if band, ok := in.Band(run.BandCode); ok {
		report.BandLabel = band.Label
		report.BandEvidence = band.Evidence
		report.BandRange = in.BandRange(band.Code)
	}
	if previous != nil {
		report.PreviousTotal = previous.TotalScore
		if previous.SubmittedAt != nil {
			report.PreviousAt = previous.SubmittedAt.Format(time.RFC3339Nano)
		}
		report.Delta = delta
	}
	return report, nil
}

// MoodDaily 按天取平均，两个来源合并：
// 房间时期留在会话里的点，以及搬出来之后存在 mood_check 里的点。
// 图上少几天，用户就会以为"那段时间我没记"，而其实是系统换了地方存。
func (r *Reports) MoodDaily(ownerID, accountID string, days int) []MoodDay {
	zone := time.Local
	today := time.Now().In(zone)
	start := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, zone).AddDate(0, 0, -(days - 1))

	type agg struct {
		sum int
		n   int
	}
	buckets := map[string]*agg{}
	add := func(at time.Time, score int) {
		t := at.In(zone)
		day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, zone)
		if day.Before(start) {
			return
		}
		key := day.Format("2006-01-02")
		b := buckets[key]
		if b == nil {
			b = &agg{}
			buckets[key] = b
		}
		b.sum += score
		b.n++
	}

	if r.sessions != nil {
		if list, err := r.sessions.List(ownerID, accountID); err == nil {
			for _, sess := range list {
				for _, p := range sess.MoodPoints {
					add(p.At, p.Score)
				}
			}
		}
	}
	if checks, err := r.store.MoodChecks(ownerID, start); err == nil {
		for _, c := range checks {
			add(c.At, c.Score)
		}
	}

	keys := make([]string, 0, len(buckets))
	for k := range buckets {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]MoodDay, 0, len(keys))
	for _, k := range keys {
		b := buckets[k]
		// 一位小数：0–10 的刻度上，再精细的数字是假精度。
		out = append(out, MoodDay{Date: k, Value: float64(int(float64(b.sum)/float64(b.n)*10+0.5)) / 10})
	}
	return out
}

// scoreSeries 是量表总分的轨迹：只取已提交的，按时间升序，最多 20 个点。
func (r *Reports) scoreSeries(run domain.AssessmentRun, in domain.Instrument) []ScorePoint {
	history, err := r.store.RunsByOwner(run.OwnerID, 60)
	if err != nil {
		return nil
	}
	submitted := make([]domain.AssessmentRun, 0, len(history))
	for _, h := range history {
		if h.Submitted() && h.TotalScore != nil && h.InstrumentCode == run.InstrumentCode {
			submitted = append(submitted, h)
		}
	}
	sort.Slice(submitted, func(i, j int) bool { return submitted[i].StartedAt.Before(submitted[j].StartedAt) })
	if len(submitted) > maxScorePoints {
		submitted = submitted[len(submitted)-maxScorePoints:]
	}
	out := make([]ScorePoint, 0, len(submitted))
	for _, h := range submitted {
		at := h.StartedAt
		if h.SubmittedAt != nil {
			at = *h.SubmittedAt
		}
		out = append(out, ScorePoint{Date: at.Format(time.RFC3339Nano), Total: *h.TotalScore, Max: in.MaxTotal()})
	}
	return out
}
