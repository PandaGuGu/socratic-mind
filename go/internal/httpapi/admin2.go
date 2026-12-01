package httpapi

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/socraticmind/psychd/internal/config"
	"github.com/socraticmind/psychd/internal/domain"
	"github.com/socraticmind/psychd/internal/guard"
)

// 这一组是"按页面契约返回"的视图接口。
//
// 教训：只对齐路由不够。前端读的是 `view.limits`、`view.definition`、`history[].version`，
// 返回裸对象会让页面显示 undefined——接口 200 但功能是坏的。这里逐个对齐 Java 的 *View 记录。

// ---- 限流 ----

func (s *Server) limitsView(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	e := s.ext()
	if e == nil || e.Runtime == nil {
		writeError(w, errNotImplemented)
		return
	}
	lim := e.Runtime.Limits()
	writeJSON(w, http.StatusOK, map[string]any{
		"limits":  lim,
		"path":    e.RuntimePath("limits.json"),
		"history": e.Runtime.History("limits"),
	})
}

// ---- 话术 ----

func (s *Server) promptsView(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	e := s.ext()
	if e == nil || e.Runtime == nil {
		writeError(w, errNotImplemented)
		return
	}
	writeJSON(w, http.StatusOK, promptsPayload(e.Runtime.Prompts(), e.RuntimePath("prompts.json")))
}

func promptsPayload(p config.Prompts, path string) map[string]any {
	return map[string]any{
		"version": p.Version, "updatedAt": p.UpdatedAt, "updatedBy": p.UpdatedBy,
		"freeChat": p.FreeChat, "knowledgeAnswer": p.KnowledgeAnswer,
		"knowledgeTopK": p.KnowledgeTopK, "freeGreeting": p.FreeGreeting,
		"path": path, "persisted": path != "",
	}
}

func (s *Server) promptsSave(w http.ResponseWriter, r *http.Request) {
	op, ok := s.requireInternal(w, r, domain.PermContentReview)
	if !ok {
		return
	}
	e := s.ext()
	var in struct {
		FreeChat        string `json:"freeChat"`
		KnowledgeAnswer string `json:"knowledgeAnswer"`
		KnowledgeTopK   int    `json:"knowledgeTopK"`
		FreeGreeting    string `json:"freeGreeting"`
		UpdatedBy       string `json:"updatedBy"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	cur := e.Runtime.Prompts()
	next := cur
	next.FreeChat, next.KnowledgeAnswer = in.FreeChat, in.KnowledgeAnswer
	next.KnowledgeTopK, next.FreeGreeting = in.KnowledgeTopK, in.FreeGreeting
	saved, err := e.Runtime.SavePrompts(next, actorOr(in.UpdatedBy, op.Display()))
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, promptsPayload(saved, e.RuntimePath("prompts.json")))
}

// ---- 流程画布 ----

func (s *Server) flowView(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	e := s.ext()
	canvasID := r.URL.Query().Get("canvasId")
	writeJSON(w, http.StatusOK, s.flowPayload(e, canvasID))
}

func (s *Server) flowPayload(e *Extras, canvasID string) map[string]any {
	rt := e.Runtime
	idx := rt.Index()
	if strings.TrimSpace(canvasID) == "" {
		canvasID = idx.ActiveID
	}
	meta, err := rt.CanvasMetaOf(canvasID)
	if err != nil {
		// 画布不存在时退回当前生效那块，页面至少能显示点什么。
		meta, _ = rt.CanvasMetaOf(idx.ActiveID)
		canvasID = idx.ActiveID
	}
	def, _ := rt.DraftOf(canvasID)
	hints := []string{"节点可以拖动摆位，去向只能从允许的集合里选；启用前会跑一遍结构校验。"}
	if meta.PublishedVersion == 0 {
		hints = append(hints, "这块画布还没有发布版，当前显示的是草稿。")
	}
	if meta.DraftVersion != meta.PublishedVersion {
		hints = append(hints, "当前显示的是草稿 v"+strconv.Itoa(meta.DraftVersion)+
			"，线上仍是 v"+strconv.Itoa(meta.PublishedVersion)+"；点「启用」后才会切换。")
	}
	return map[string]any{
		"definition":       def,
		"path":             rt.RuntimePath("flows/" + canvasID + "/draft.json"),
		"persisted":        meta.PublishedVersion > 0,
		"hints":            hints,
		"rules":            flowRules(def),
		"canvasId":         canvasID,
		"canvasName":       meta.Name,
		"canvases":         rt.Canvases(),
		"publishedVersion": meta.PublishedVersion,
		"draftUnpublished": meta.DraftVersion != meta.PublishedVersion,
	}
}

// flowRules 是画布编辑器要的"可选集合"：能连到哪、能用哪种模型、能挂哪种分支。
// 给全集的坏处是页面会允许画出跑不通的图；这里是保守集合。
func flowRules(def config.Definition) map[string]any {
	stages := make([]string, 0, len(def.Stages))
	allowedNext := map[string][]string{}
	allowedModel := map[string][]string{}
	allowedBranch := map[string][]string{}
	startable := make([]string, 0, len(def.Stages))
	optional := make([]map[string]string, 0, 3)

	questionStages := []string{}
	for name, spec := range def.Stages {
		stages = append(stages, name)
		targets := make([]string, 0, 1)
		if spec.Next != "" {
			targets = append(targets, spec.Next)
		}
		allowedNext[name] = append(allowedNext[name], targets...)
		allowedModel[name] = []string{"none", "cbt_balance", "cbt_summary", "free_chat", "rag_answer"}
		allowedBranch[name] = []string{"confirmed", "not_confirmed", "else",
			"intervention=behavioral_experiment", "intervention=cognitive_restructuring",
			"intervention=self_monitoring"}
		if strings.TrimSpace(spec.Text) != "" {
			startable = append(startable, name)
			questionStages = append(questionStages, name)
		}
	}
	optional = append(optional,
		map[string]string{"id": "CONDITION", "label": "判断（路由节点，无话术）"},
		map[string]string{"id": "BEHAVIORAL_EXPERIMENT", "label": "行为实验分支"},
		map[string]string{"id": "PRACTICAL_PROBLEM_SOLVING", "label": "问题解决分支"})

	return map[string]any{
		"stages":        stages,
		"allowedNext":   allowedNext,
		"allowedModel":  allowedModel,
		"allowedBranch": allowedBranch,
		"optionalNodes": optional,
		"startable":     startable,
		"defaultStart":  def.Start,
		"placeholders":  []string{"thought", "plan", "situation", "evidence"},
		"interventionTypes": []string{"behavioral_experiment", "cognitive_restructuring",
			"self_monitoring"},
		"predicates": []map[string]string{
			{"when": "intervention=behavioral_experiment", "label": "干预类型 = 行为实验"},
			{"when": "intervention=cognitive_restructuring", "label": "干预类型 = 认知重构"},
			{"when": "intervention=self_monitoring", "label": "干预类型 = 自我观察"},
			{"when": "confirmed", "label": "用户已确认说法"},
			{"when": "not_confirmed", "label": "用户尚未确认"},
			{"when": "else", "label": "其它情况（兜底）"},
		},
	}
}

func (s *Server) flowSave(w http.ResponseWriter, r *http.Request) {
	op, ok := s.requireInternal(w, r, domain.PermContentReview)
	if !ok {
		return
	}
	e := s.ext()
	// 页面提交 {canvasId, definition, updatedBy}；老写法直接提交定义。
	// 两种都收：内嵌 Definition 接平铺字段，DefinitionPtr 接包一层的写法。
	var req struct {
		CanvasID      string             `json:"canvasId"`
		DefinitionPtr *config.Definition `json:"definition"`
		UpdatedBy     string             `json:"updatedBy"`
		config.Definition
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	def := req.DefinitionPtr
	if def == nil {
		def = &req.Definition
	}
	if len(def.Stages) == 0 {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "流程定义没有 stages"})
		return
	}
	canvasID := req.CanvasID
	if strings.TrimSpace(canvasID) == "" {
		canvasID = e.Runtime.Index().ActiveID
	}
	if err := e.Runtime.SaveDraftFor(canvasID, *def, actorOr(req.UpdatedBy, op.Display())); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, s.flowPayload(e, canvasID))
}

func (s *Server) flowPublish(w http.ResponseWriter, r *http.Request) {
	op, ok := s.requireInternal(w, r, domain.PermContentReview)
	if !ok {
		return
	}
	e := s.ext()
	var req struct {
		CanvasID  string `json:"canvasId"`
		UpdatedBy string `json:"updatedBy"`
	}
	_ = decodeJSON(r, &req)
	canvasID := req.CanvasID
	if strings.TrimSpace(canvasID) == "" {
		canvasID = e.Runtime.Index().ActiveID
	}
	if _, err := e.Runtime.PublishCanvas(canvasID, actorOr(req.UpdatedBy, op.Display())); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, s.flowPayload(e, canvasID))
}

func (s *Server) flowMessages(w http.ResponseWriter, r *http.Request) {
	op, ok := s.requireInternal(w, r, domain.PermContentReview)
	if !ok {
		return
	}
	e := s.ext()
	var req struct {
		Messages  map[string]string `json:"messages"`
		CanvasID  string            `json:"canvasId"`
		UpdatedBy string            `json:"updatedBy"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	if len(req.Messages) == 0 {
		writeJSON(w, http.StatusUnprocessableEntity,
			apiError{Code: "INVALID_ARGUMENT", Message: "话术表是空的：要改哪一句就只提交那一句，清空请走回滚"})
		return
	}
	canvasID := req.CanvasID
	if strings.TrimSpace(canvasID) == "" {
		canvasID = e.Runtime.Index().ActiveID
	}
	if _, err := e.Runtime.SaveMessagesFor(canvasID, req.Messages, actorOr(req.UpdatedBy, op.Display())); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, s.flowPayload(e, canvasID))
}

type canvasRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	CopyFrom    string `json:"copyFrom"`
	UpdatedBy   string `json:"updatedBy"`
}

func (s *Server) canvasCreate(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermContentReview); !ok {
		return
	}
	var req canvasRequest
	_ = decodeJSON(r, &req)
	id, err := s.ext().Runtime.CloneCanvas(req.Name, req.Description, req.CopyFrom)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id})
}

func (s *Server) canvasUpdate(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermContentReview); !ok {
		return
	}
	var req canvasRequest
	_ = decodeJSON(r, &req)
	if err := s.ext().Runtime.SetCanvasMeta(r.PathValue("id"), req.Name, req.Description); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) canvasDelete(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermContentReview); !ok {
		return
	}
	if err := s.ext().Runtime.DeleteCanvas(r.PathValue("id")); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) canvasActivate(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermContentReview); !ok {
		return
	}
	if err := s.ext().Runtime.ActivateCanvas(r.PathValue("id")); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- 安全规则 / 策略 ----

func (s *Server) safetyRulesView(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	e := s.ext()
	rules := s.cfg.Current().Safety
	writeJSON(w, http.StatusOK, map[string]any{
		"definition": rules,
		"path":       e.RuntimePath("safety-rules.json"),
		"history":    e.Runtime.History("safety"),
		"cases":      len(e.Runtime.SafetyCases()),
	})
}

func (s *Server) policyView(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	e := s.ext()
	writeJSON(w, http.StatusOK, map[string]any{
		"policy":    e.Runtime.Policy(),
		"path":      e.RuntimePath("output-policy.json"),
		"persisted": true,
		"hints": []string{
			"规则在服务端生效，保存即热加载，不需要重启；文件可以直接进 git、review 与回滚。",
		},
	})
}

func (s *Server) policySave(w http.ResponseWriter, r *http.Request) {
	op, ok := s.requireInternal(w, r, domain.PermContentReview)
	if !ok {
		return
	}
	e := s.ext()
	var req struct {
		Policy   *config.OutputPolicy            `json:"policy"`
		Profiles map[string]config.PolicyProfile `json:"profiles"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	in := config.OutputPolicy{}
	if req.Policy != nil {
		in = *req.Policy
	} else if len(req.Profiles) > 0 {
		in.Profiles = req.Profiles
	} else {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "策略不能为空"})
		return
	}
	saved, err := e.Runtime.SavePolicy(in, op.Display())
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"policy": saved, "persisted": true})
}

// policyTest 返回页面要的四个字段：ok / guarded / novelty / violations。
func (s *Server) policyTest(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	e := s.ext()
	var req struct {
		Profile string                `json:"profile"`
		Text    string                `json:"text"`
		Source  string                `json:"source"`
		Rule    *config.PolicyProfile `json:"rule"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	if req.Profile == "" {
		req.Profile = "cbt_balance"
	}
	rule := req.Rule
	if rule == nil {
		if p, ok := e.Runtime.Policy().Profiles[req.Profile]; ok {
			rule = &p
		}
	}
	guarded := rule != nil && rule.Enabled
	violations := []map[string]string{}
	if guarded {
		checker := guard.FromPolicy(*rule, req.Profile)
		if v := checker.Inspect(req.Text, req.Source, e.Runtime.Lexicon()); v != nil {
			violations = append(violations, map[string]string{"rule": v.Rule, "detail": v.Message})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         len(violations) == 0,
		"profile":    req.Profile,
		"guarded":    guarded,
		"novelty":    guard.Novelty(req.Text, req.Source),
		"violations": violations,
	})
}

// ---- 配置历史 ----

func (s *Server) configHistory(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermView); !ok {
		return
	}
	e := s.ext()
	out := map[string]any{}
	for _, kind := range []string{"flow", "safety", "limits", "policy", "prompts", "lexicon"} {
		out[kind] = e.Runtime.HistoryEntries(kind)
	}
	writeJSON(w, http.StatusOK, out)
}

// ---- 小工具 ----

func actorOr(v, fallback string) string {
	if strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return fallback
}

var _ = time.Now

// RuntimePath 让视图层问"这个配置写到哪个文件"，而不必知道 runtime 的内部布局。
func (e *Extras) RuntimePath(name string) string {
	if e == nil || e.Runtime == nil {
		return ""
	}
	return e.Runtime.RuntimePath(name)
}
