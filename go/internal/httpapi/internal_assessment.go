package httpapi

import (
	"net/http"
	"sort"

	"github.com/socraticmind/psychd/internal/assessment"
	"github.com/socraticmind/psychd/internal/domain"
)

// 后台量表：聚合与逐题明细。
//
// 两级权限，理由是隐私边界而不是口味：
//   - SESSIONS_READ（谁都能看）：施测数、完成率、档位分布——不含任何一题的内容；
//   - SESSIONS_CONTENT（默认只给管理员）：逐题作答。第 9 题的答案就是
//     "我有自伤念头"的书面披露，按会话原文同等级对待。
//
// 刻意不做的事：不给"高风险用户排行榜"。聚合一旦落到个人头上，
// 它就从运营报表变成监控工具。

type bandCount struct {
	Code  string `json:"code"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

type instrumentBrief struct {
	Code      string `json:"code"`
	Version   string `json:"version"`
	Title     string `json:"title"`
	ItemCount int    `json:"itemCount"`
	MaxTotal  int    `json:"maxTotal"`
}

type assessRow struct {
	RunID             string `json:"runId"`
	Instrument        string `json:"instrument"`
	InstrumentVersion string `json:"instrumentVersion"`
	Purpose           string `json:"purpose"`
	Status            string `json:"status"`
	Total             *int   `json:"total"`
	BandCode          string `json:"bandCode"`
	BandLabel         string `json:"bandLabel"`
	SafetyStatus      string `json:"safetyStatus"`
	StartedAt         string `json:"startedAt"`
	SubmittedAt       string `json:"submittedAt"`
}

type assessOverview struct {
	Total          int                    `json:"total"`
	Submitted      int                    `json:"submitted"`
	CompletionRate float64                `json:"completionRate"`
	SafetyHolds    int                    `json:"safetyHolds"`
	Bands          []bandCount            `json:"bands"`
	Instruments    []instrumentBrief      `json:"instruments"`
	Candidates     []assessment.Candidate `json:"candidates"`
	Rows           []assessRow            `json:"rows"`
}

type internalAnswerRow struct {
	LinkID       string `json:"linkId"`
	ItemText     string `json:"itemText"`
	Ordinal      int    `json:"ordinal"`
	Label        string `json:"label"`
	Source       string `json:"source,omitempty"`
	EvidenceSpan string `json:"evidenceSpan,omitempty"`
}

type assessDetail struct {
	RunID             string              `json:"runId"`
	Instrument        string              `json:"instrument"`
	InstrumentVersion string              `json:"instrumentVersion"`
	Purpose           string              `json:"purpose"`
	Status            string              `json:"status"`
	Total             *int                `json:"total"`
	MaxTotal          *int                `json:"maxTotal"`
	BandCode          string              `json:"bandCode"`
	BandLabel         string              `json:"bandLabel"`
	BandEvidence      string              `json:"bandEvidence"`
	SafetyStatus      string              `json:"safetyStatus"`
	SafetyItem        string              `json:"safetyItem"`
	StartedAt         string              `json:"startedAt"`
	SubmittedAt       string              `json:"submittedAt"`
	Answers           []internalAnswerRow `json:"answers"`
}

func (s *Server) internalAssessOverview(w http.ResponseWriter, r *http.Request) {
	e := s.ext()
	if e == nil || e.Assess == nil || e.AssessCatalog == nil {
		writeError(w, errNotImplemented)
		return
	}
	if _, ok := s.requireInternal(w, r, domain.PermSessionsRead); !ok {
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := parsePositiveInt(raw); err == nil {
			limit = n
		}
	}
	if limit > 200 {
		limit = 200
	}
	runs, err := e.Assess.Recent(limit)
	if err != nil {
		writeError(w, err)
		return
	}

	submitted, holds := 0, 0
	bandCounts := map[string]int{}
	rows := make([]assessRow, 0, len(runs))
	for _, run := range runs {
		if run.Submitted() {
			submitted++
		}
		if run.SafetyTriggered() {
			holds++
		}
		if run.BandCode != "" {
			bandCounts[run.BandCode]++
		}
		rows = append(rows, assessRow{
			RunID: run.ID, Instrument: run.InstrumentCode, InstrumentVersion: run.InstrumentVersion,
			Purpose: run.Purpose, Status: run.Status, Total: run.TotalScore, BandCode: run.BandCode,
			BandLabel: e.AssessCatalog.BandLabel(run.BandCode), SafetyStatus: run.SafetyStatus,
			StartedAt: isoOrEmpty(&run.StartedAt), SubmittedAt: isoOrZero(run.SubmittedAt),
		})
	}

	bands := make([]bandCount, 0, len(bandCounts))
	for code, count := range bandCounts {
		bands = append(bands, bandCount{Code: code, Label: e.AssessCatalog.BandLabel(code), Count: count})
	}
	sort.Slice(bands, func(i, j int) bool { return bands[i].Code < bands[j].Code })

	list := e.AssessCatalog.List()
	briefs := make([]instrumentBrief, 0, len(list))
	for _, in := range list {
		briefs = append(briefs, instrumentBrief{Code: in.Code, Version: in.Version, Title: in.Title,
			ItemCount: len(in.Items), MaxTotal: in.MaxTotal()})
	}

	rate := 0.0
	if len(runs) > 0 {
		rate = float64(submitted) / float64(len(runs))
	}
	writeJSON(w, http.StatusOK, assessOverview{
		Total: len(runs), Submitted: submitted, CompletionRate: rate, SafetyHolds: holds,
		Bands: bands, Instruments: briefs, Candidates: e.AssessCatalog.Candidates(), Rows: rows,
	})
}

func (s *Server) internalAssessDetail(w http.ResponseWriter, r *http.Request) {
	e := s.ext()
	if e == nil || e.Assess == nil || e.AssessCatalog == nil {
		writeError(w, errNotImplemented)
		return
	}
	if _, ok := s.requireInternal(w, r, domain.PermSessionsContent); !ok {
		return
	}
	run, err := e.Assess.FindRun(r.PathValue("id"))
	if err != nil {
		writeError(w, domain.NotFound("施测不存在"))
		return
	}
	in, inErr := e.Assess.Instrument(run.InstrumentCode, run.InstrumentVersion)
	answers, err := e.Assess.Answers(run.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	byLink := map[string]int{}
	sources := map[string]string{}
	spans := map[string]string{}
	for _, a := range answers {
		byLink[a.LinkID], sources[a.LinkID], spans[a.LinkID] = a.Ordinal, a.Source, a.EvidenceSpan
	}

	rows := make([]internalAnswerRow, 0, len(in.Items))
	if inErr == nil {
		for _, item := range in.Items {
			ordinal, ok := byLink[item.LinkID]
			if !ok {
				rows = append(rows, internalAnswerRow{LinkID: item.LinkID, ItemText: item.Text,
					Ordinal: -1, Label: "未作答"})
				continue
			}
			rows = append(rows, internalAnswerRow{LinkID: item.LinkID, ItemText: item.Text,
				Ordinal: ordinal, Label: in.LabelOf(ordinal), Source: sources[item.LinkID],
				EvidenceSpan: spans[item.LinkID]})
		}
	}

	detail := assessDetail{
		RunID: run.ID, Instrument: run.InstrumentCode, InstrumentVersion: run.InstrumentVersion,
		Purpose: run.Purpose, Status: run.Status, Total: run.TotalScore, BandCode: run.BandCode,
		BandLabel: e.AssessCatalog.BandLabel(run.BandCode), SafetyStatus: run.SafetyStatus,
		SafetyItem: run.SafetyItem, StartedAt: isoOrEmpty(&run.StartedAt),
		SubmittedAt: isoOrZero(run.SubmittedAt), Answers: rows,
	}
	if inErr == nil {
		maxTotal := in.MaxTotal()
		detail.MaxTotal = &maxTotal
		if band, ok := in.Band(run.BandCode); ok {
			detail.BandEvidence = band.Evidence
		}
	}
	writeJSON(w, http.StatusOK, detail)
}

type draftBody struct {
	JSON string `json:"json"`
}

func (s *Server) internalAssessDraft(w http.ResponseWriter, r *http.Request) {
	e := s.ext()
	if e == nil || e.AssessCatalog == nil {
		writeError(w, errNotImplemented)
		return
	}
	if _, ok := s.requireInternal(w, r, domain.PermOpsContent); !ok {
		return
	}
	code := r.PathValue("code")
	text, err := e.AssessCatalog.DraftJSON(code)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"code": code, "json": text})
}

// internalAssessSaveDraft 保存为新版本（待签字）。
// 刻意不接受"直接发布"：出题链上唯一不能省的一步，是有人核过题干与阈值出处。
func (s *Server) internalAssessSaveDraft(w http.ResponseWriter, r *http.Request) {
	e := s.ext()
	if e == nil || e.AssessCatalog == nil {
		writeError(w, errNotImplemented)
		return
	}
	op, ok := s.requireInternal(w, r, domain.PermOpsContent)
	if !ok {
		return
	}
	var body draftBody
	if err := decodeJSON(r, &body); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity,
			apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	if body.JSON == "" {
		writeError(w, domain.Invalid("没有要保存的内容"))
		return
	}
	who := "内部令牌"
	if op.Name != "" {
		who = op.Name
	}
	cand, err := e.AssessCatalog.SaveDraft(body.JSON, who)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cand)
}

type reviewBody struct {
	Decision string `json:"decision"`
	Note     string `json:"note"`
}

// 签字：approve 立刻发布，reject 只是把它挡在门外，配置仍留在目录里可改再审。
func (s *Server) internalAssessReview(w http.ResponseWriter, r *http.Request) {
	e := s.ext()
	if e == nil || e.AssessCatalog == nil {
		writeError(w, errNotImplemented)
		return
	}
	op, ok := s.requireInternal(w, r, domain.PermContentReview)
	if !ok {
		return
	}
	var body reviewBody
	_ = decodeJSON(r, &body)
	who := "内部令牌"
	if op.Name != "" {
		who = op.Name
	}
	cand, err := e.AssessCatalog.Review(r.PathValue("code"), r.PathValue("version"),
		body.Decision, who, body.Note)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cand)
}
