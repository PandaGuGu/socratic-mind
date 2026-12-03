package httpapi

import (
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/socraticmind/psychd/internal/assessment"
	"github.com/socraticmind/psychd/internal/domain"
)

// 量表模块的接口层。字段与 Java 版逐字段对齐——页面是同一份，
// 少一个字段就是页面上多一个 undefined。

// ---- 视图 ----

type optionView struct {
	Ordinal int    `json:"ordinal"`
	Label   string `json:"label"`
}

type itemView struct {
	LinkID   string       `json:"linkId"`
	Text     string       `json:"text"`
	Required bool         `json:"required"`
	Options  []optionView `json:"options"`
}

type instrumentView struct {
	Code      string     `json:"code"`
	Version   string     `json:"version"`
	Title     string     `json:"title"`
	Source    string     `json:"source"`
	ItemCount int        `json:"itemCount"`
	MaxTotal  int        `json:"maxTotal"`
	Items     []itemView `json:"items"`
}

type answerView struct {
	LinkID     string `json:"linkId"`
	Ordinal    int    `json:"ordinal"`
	Label      string `json:"label"`
	Source     string `json:"source,omitempty"`
	AnsweredAt string `json:"answeredAt,omitempty"`
}

type runView struct {
	RunID             string       `json:"runId"`
	Instrument        string       `json:"instrument"`
	InstrumentTitle   string       `json:"instrumentTitle"`
	InstrumentVersion string       `json:"instrumentVersion"`
	Purpose           string       `json:"purpose"`
	Status            string       `json:"status"`
	Editable          bool         `json:"editable"`
	Total             *int         `json:"total"`
	MaxTotal          *int         `json:"maxTotal"`
	BandCode          string       `json:"bandCode"`
	BandLabel         string       `json:"bandLabel"`
	BandRange         string       `json:"bandRange"`
	BandEvidence      string       `json:"bandEvidence"`
	SafetyStatus      string       `json:"safetyStatus"`
	StartedAt         string       `json:"startedAt"`
	SubmittedAt       string       `json:"submittedAt"`
	ExpiresAt         string       `json:"expiresAt"`
	Answers           []answerView `json:"answers"`
}

func viewOfInstrument(in domain.Instrument) instrumentView {
	options := make([]optionView, 0, len(in.AnswerOptions))
	for _, o := range in.AnswerOptions {
		options = append(options, optionView{Ordinal: o.Ordinal, Label: o.Label})
	}
	items := make([]itemView, 0, len(in.Items))
	for _, it := range in.Items {
		items = append(items, itemView{LinkID: it.LinkID, Text: it.Text, Required: it.Required, Options: options})
	}
	return instrumentView{
		Code: in.Code, Version: in.Version, Title: in.Title, Source: in.Source,
		ItemCount: len(in.Items), MaxTotal: in.MaxTotal(), Items: items,
	}
}

func viewOfRun(v assessment.RunView) runView {
	run := v.Run
	answers := make([]answerView, 0, len(v.Answers))
	for _, a := range v.Answers {
		label := ""
		if v.Instrument != nil {
			label = v.Instrument.LabelOf(a.Ordinal)
		}
		answers = append(answers, answerView{
			LinkID: a.LinkID, Ordinal: a.Ordinal, Label: label, Source: a.Source,
			AnsweredAt: isoOrEmpty(&a.AnsweredAt),
		})
	}
	title := run.InstrumentCode
	if v.Instrument != nil {
		title = v.Instrument.Title
	}
	out := runView{
		RunID: run.ID, Instrument: run.InstrumentCode, InstrumentTitle: title,
		InstrumentVersion: run.InstrumentVersion, Purpose: run.Purpose, Status: run.Status,
		Editable: run.Editable(time.Now().UTC()), Total: run.TotalScore, MaxTotal: v.MaxTotal(),
		BandCode: run.BandCode, BandLabel: v.BandLabel(), BandRange: v.BandRange(),
		BandEvidence: v.BandEvidence(), SafetyStatus: run.SafetyStatus,
		StartedAt: isoOrEmpty(&run.StartedAt), SubmittedAt: isoOrZero(run.SubmittedAt),
		ExpiresAt: isoOrZero(run.ExpiresAt), Answers: answers,
	}
	return out
}

func isoOrZero(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format(time.RFC3339Nano)
}

func isoOrEmpty(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339Nano)
}

// withOptional 让"指针为空时输出 null 而不是 0"这件事只写一次。
func optionalInt(v *int) any {
	if v == nil {
		return nil
	}
	return *v
}

// ---- 身份 ----

type assessWho struct {
	userID    string
	accountID string
	token     string
	fresh     bool
}

// assessIdentity 与会话域同一套规则：账号令牌要验"账号还在、epoch 没变"，
// 设备令牌只看签名。allowFresh 只有"开一轮"为 true——
// 避免用户为了填一份量表先注册。
func (s *Server) assessIdentity(r *http.Request, allowFresh bool) (assessWho, error) {
	raw := strings.TrimSpace(r.Header.Get("X-User-Token"))
	if raw == "" {
		if !allowFresh {
			return assessWho{}, errUnauthorized
		}
		userID := s.tokens.NewUserID()
		return assessWho{userID: userID, token: s.tokens.Issue(userID), fresh: true}, nil
	}
	who, err := s.tokens.Verify(raw)
	if err != nil {
		return assessWho{}, errUnauthorized
	}
	if who.HasAccount() {
		e := s.ext()
		if e == nil || e.Accounts == nil {
			return assessWho{}, errUnauthorized
		}
		acc, err := e.Accounts.FindByID(who.AccountID)
		if err != nil {
			return assessWho{}, errUnauthorized
		}
		if acc.TokenEpoch != who.Epoch {
			return assessWho{}, errUnauthorized
		}
	}
	return assessWho{userID: who.UserID, accountID: who.AccountID, token: raw}, nil
}

// assessDep 取量表依赖；没装配时回 501，而不是让进程起不来。
func (s *Server) assessDep(w http.ResponseWriter) (*assessment.Service, *assessment.Catalog, bool) {
	e := s.ext()
	if e == nil || e.AssessService == nil || e.AssessCatalog == nil {
		writeError(w, errNotImplemented)
		return nil, nil, false
	}
	return e.AssessService, e.AssessCatalog, true
}

// ---- 产品接口 ----

func (s *Server) assessInstruments(w http.ResponseWriter, r *http.Request) {
	_, catalog, ok := s.assessDep(w)
	if !ok {
		return
	}
	list := catalog.List()
	out := make([]instrumentView, 0, len(list))
	for _, in := range list {
		out = append(out, viewOfInstrument(in))
	}
	writeJSON(w, http.StatusOK, out)
}

type openRunRequest struct {
	Instrument string `json:"instrument"`
	Purpose    string `json:"purpose"`
}

func (s *Server) assessOpenRun(w http.ResponseWriter, r *http.Request) {
	svc, _, ok := s.assessDep(w)
	if !ok {
		return
	}
	var req openRunRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity,
			apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	who, err := s.assessIdentity(r, true)
	if err != nil {
		writeError(w, err)
		return
	}
	view, err := svc.Open(who.userID, who.accountID, req.Instrument, req.Purpose)
	if err != nil {
		writeError(w, err)
		return
	}
	// 没有令牌的第一次调用：服务端签发一枚设备令牌，随响应头返回，之后所有请求都带它。
	if who.fresh {
		w.Header().Set("X-User-Token", who.token)
	}
	writeJSON(w, http.StatusOK, viewOfRun(view))
}

type answerRequest struct {
	LinkID       string `json:"linkId"`
	Ordinal      int    `json:"ordinal"`
	RawAnswer    string `json:"rawAnswer"`
	EvidenceSpan string `json:"evidenceSpan"`
	Source       string `json:"source"`
}

func (s *Server) assessAnswer(w http.ResponseWriter, r *http.Request) {
	svc, _, ok := s.assessDep(w)
	if !ok {
		return
	}
	var req answerRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity,
			apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	if strings.TrimSpace(req.LinkID) == "" {
		writeJSON(w, http.StatusUnprocessableEntity,
			apiError{Code: "INVALID_ARGUMENT", Message: "缺少 linkId"})
		return
	}
	who, err := s.assessIdentity(r, false)
	if err != nil {
		writeError(w, err)
		return
	}
	view, err := svc.Answer(r.PathValue("id"), who.userID, who.accountID, req.LinkID,
		req.Ordinal, req.RawAnswer, req.EvidenceSpan, req.Source)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, viewOfRun(view))
}

func (s *Server) assessSubmit(w http.ResponseWriter, r *http.Request) {
	svc, _, ok := s.assessDep(w)
	if !ok {
		return
	}
	who, err := s.assessIdentity(r, false)
	if err != nil {
		writeError(w, err)
		return
	}
	view, err := svc.Submit(r.PathValue("id"), who.userID, who.accountID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, viewOfRun(view))
}

func (s *Server) assessGetRun(w http.ResponseWriter, r *http.Request) {
	svc, _, ok := s.assessDep(w)
	if !ok {
		return
	}
	who, err := s.assessIdentity(r, false)
	if err != nil {
		writeError(w, err)
		return
	}
	view, err := svc.Get(r.PathValue("id"), who.userID, who.accountID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, viewOfRun(view))
}

func (s *Server) assessListRuns(w http.ResponseWriter, r *http.Request) {
	svc, _, ok := s.assessDep(w)
	if !ok {
		return
	}
	who, err := s.assessIdentity(r, false)
	if err != nil {
		writeError(w, err)
		return
	}
	limit := 20
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := parsePositiveInt(raw); err == nil {
			limit = n
		}
	}
	if limit > 50 {
		limit = 50
	}
	if limit < 1 {
		limit = 1
	}
	runs, err := svc.List(who.userID, limit)
	if err != nil {
		writeError(w, err)
		return
	}
	// Java 版也是逐条 get：列表里要带答案条数与档位文案，只有 RunView 里齐。
	out := make([]runView, 0, len(runs))
	for _, run := range runs {
		view, err := svc.Get(run.ID, who.userID, who.accountID)
		if err != nil {
			continue
		}
		out = append(out, viewOfRun(view))
	}
	writeJSON(w, http.StatusOK, out)
}

type interpretRequest struct {
	LinkID string `json:"linkId"`
	Text   string `json:"text"`
}

func (s *Server) assessInterpret(w http.ResponseWriter, r *http.Request) {
	svc, _, ok := s.assessDep(w)
	if !ok {
		return
	}
	var req interpretRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity,
			apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	who, err := s.assessIdentity(r, false)
	if err != nil {
		writeError(w, err)
		return
	}
	out, err := svc.Interpret(r.PathValue("id"), who.userID, who.accountID, req.LinkID, req.Text)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type shareRequest struct {
	TTLHours *int `json:"ttlHours"`
}

type shareView struct {
	Token     string `json:"token"`
	Path      string `json:"path"`
	ExpiresAt string `json:"expiresAt"`
}

// assessShare 生成一份一次性报告链接。只有提交过的施测才能分享：
// 未提交的是一份半成品，把它给出去等于让别人替你做决定。
func (s *Server) assessShare(w http.ResponseWriter, r *http.Request) {
	e := s.ext()
	if e == nil || e.AssessService == nil || e.AssessShares == nil {
		writeError(w, errNotImplemented)
		return
	}
	var req shareRequest
	_ = decodeJSON(r, &req)

	who, err := s.assessIdentity(r, false)
	if err != nil {
		writeError(w, err)
		return
	}
	view, err := e.AssessService.Get(r.PathValue("id"), who.userID, who.accountID)
	if err != nil {
		writeError(w, err)
		return
	}
	if !view.Run.Submitted() {
		writeError(w, domain.Conflict("先提交，再生成报告"))
		return
	}
	created, err := e.AssessShares.Create(view.Run.ID, who.userID, req.TTLHours)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, shareView{
		Token:     created.Token,
		Path:      "/report/?t=" + created.Token,
		ExpiresAt: created.ExpiresAt.Format(time.RFC3339Nano),
	})
}

func (s *Server) assessRevokeShare(w http.ResponseWriter, r *http.Request) {
	e := s.ext()
	if e == nil || e.AssessService == nil || e.AssessShares == nil {
		writeError(w, errNotImplemented)
		return
	}
	who, err := s.assessIdentity(r, false)
	if err != nil {
		writeError(w, err)
		return
	}
	if _, err := e.AssessService.Get(r.PathValue("id"), who.userID, who.accountID); err != nil {
		writeError(w, err)
		return
	}
	revoked, err := e.AssessShares.Revoke(r.PathValue("id"), who.userID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revoked": revoked})
}

type moodBody struct {
	Score int `json:"score"`
}

// assessMood 记一次"此刻的状态"。独立于任何会话，测量集中在量表模块。
func (s *Server) assessMood(w http.ResponseWriter, r *http.Request) {
	svc, _, ok := s.assessDep(w)
	if !ok {
		return
	}
	var req moodBody
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity,
			apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	who, err := s.assessIdentity(r, false)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := svc.RecordMood(who.userID, who.accountID, req.Score); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"score": req.Score})
}

type trendPoint struct {
	Date  string `json:"date"`
	Total int    `json:"total"`
	Max   int    `json:"max"`
}

type trendBody struct {
	From   string               `json:"from"`
	To     string               `json:"to"`
	Points []trendPoint         `json:"points"`
	Mood   []assessment.MoodDay `json:"mood"`
}

// assessTrend 是量表总分的跨会话轨迹。只返回**已提交**的施测：
// 没提交的是半成品，画到图上等于把"答到一半"当成一次测量。
func (s *Server) assessTrend(w http.ResponseWriter, r *http.Request) {
	e := s.ext()
	if e == nil || e.AssessService == nil {
		writeError(w, errNotImplemented)
		return
	}
	who, err := s.assessIdentity(r, false)
	if err != nil {
		writeError(w, err)
		return
	}
	days := 30
	if raw := r.URL.Query().Get("days"); raw != "" {
		if n, err := parsePositiveInt(raw); err == nil {
			days = n
		}
	}
	if days > 180 {
		days = 180
	}

	zone := time.Local
	now := time.Now().In(zone)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, zone)
	start := today.AddDate(0, 0, -(days - 1))

	runs, err := e.AssessService.List(who.userID, 60)
	if err != nil {
		writeError(w, err)
		return
	}
	points := make([]trendPoint, 0, len(runs))
	for _, run := range runs {
		if !run.Submitted() || run.TotalScore == nil || run.SubmittedAt == nil {
			continue
		}
		day := run.SubmittedAt.In(zone)
		day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, zone)
		if day.Before(start) || day.After(today) {
			continue
		}
		max := 0
		if e.AssessCatalog != nil {
			if in, err := e.AssessCatalog.Find(run.InstrumentCode, run.InstrumentVersion); err == nil {
				max = in.MaxTotal()
			}
		}
		if max <= 0 {
			continue
		}
		points = append(points, trendPoint{Date: day.Format("2006-01-02"), Total: *run.TotalScore, Max: max})
	}
	sort.Slice(points, func(i, j int) bool { return points[i].Date < points[j].Date })

	mood := []assessment.MoodDay{}
	if e.AssessReports != nil {
		mood = e.AssessReports.MoodDaily(who.userID, who.accountID, days)
	}
	writeJSON(w, http.StatusOK, trendBody{
		From: start.Format("2006-01-02"), To: today.Format("2006-01-02"),
		Points: points, Mood: mood,
	})
}

// ---- 公开报告 ----

// openAssessmentShare 凭链接看一次，不需要登录。
// 已使用 / 已过期 / 已撤回一律 410，不区分原因。
func (s *Server) openAssessmentShare(w http.ResponseWriter, r *http.Request) {
	e := s.ext()
	if e == nil || e.AssessShares == nil || e.AssessReports == nil || e.Assess == nil {
		writeError(w, errNotImplemented)
		return
	}
	opened, ok := e.AssessShares.Open(r.PathValue("token"))
	if !ok {
		writeJSON(w, http.StatusGone, apiError{Code: "SHARE_GONE", Message: "这条链接已经用过、过期或被撤回了"})
		return
	}
	run, err := e.Assess.FindRun(opened.RunID)
	if err != nil || !run.Submitted() {
		writeJSON(w, http.StatusGone, apiError{Code: "SHARE_GONE", Message: "这条链接已经用过、过期或被撤回了"})
		return
	}
	report, err := e.AssessReports.Build(run)
	if err != nil {
		writeJSON(w, http.StatusGone, apiError{Code: "SHARE_GONE", Message: "这份报告已不可读"})
		return
	}
	writeJSON(w, http.StatusOK, report)
}
