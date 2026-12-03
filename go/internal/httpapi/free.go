package httpapi

import (
	"net/http"
	"strings"
	"time"

	"github.com/socraticmind/psychd/internal/agent"
	"github.com/socraticmind/psychd/internal/domain"
)

// freeStart 走到门外。第一次来的设备在这里领一枚令牌；已经在门外的人回到上一段。
func (s *Server) freeStart(w http.ResponseWriter, r *http.Request) {
	who, ok := s.identity(r, false)
	fresh := !ok
	if fresh {
		who = Identity{UserID: s.tokens.NewUserID()}
	}
	turn, err := s.free.Start(r.Context(), who.UserID, who.AccountID)
	if err != nil {
		writeError(w, err)
		return
	}
	if fresh {
		w.Header().Set("X-User-Token", s.tokens.Issue(who.UserID))
	}
	writeJSON(w, http.StatusOK, turn)
}

// freeNew 明确"开一段新的"。
//
// 与 freeStart 的区别只在语义：start 会接着上一段（点门回来接着聊），
// new 一定新开。没有这个区分，"想换个话题"就只能把旧的那段聊到 hold。
func (s *Server) freeNew(w http.ResponseWriter, r *http.Request) {
	who, ok := s.identity(r, false)
	fresh := !ok
	if fresh {
		who = Identity{UserID: s.tokens.NewUserID()}
	}
	turn, err := s.free.NewThread(r.Context(), who.UserID, who.AccountID)
	if err != nil {
		writeError(w, err)
		return
	}
	if fresh {
		w.Header().Set("X-User-Token", s.tokens.Issue(who.UserID))
	}
	writeJSON(w, http.StatusOK, turn)
}

// threadView 是门外的一段对话在列表里长什么样。
//
// 标题取**第一句我说的话**，不是模型总结的：总结会随模型版本漂移，
// 而"我当时是怎么开口的"是这段对话最可辨认的东西。
type threadView struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Preview   string `json:"preview"`
	Turns     int    `json:"turns"`
	Status    string `json:"status"`
	UpdatedAt string `json:"updatedAt"`
}

// freeSessions 是门外记录列表。只列 stage = FREE 的会话：
// 屋里那五步不是"门外记录"，混进来会让人以为门外也能接着走流程。
func (s *Server) freeSessions(w http.ResponseWriter, r *http.Request) {
	who, ok := s.identity(r, true)
	if !ok {
		writeError(w, errUnauthorized)
		return
	}
	limit := 30
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := parsePositiveInt(raw); err == nil {
			limit = n
		}
	}
	if limit > 100 {
		limit = 100
	}
	list, err := s.store.ListFree(who.UserID, who.AccountID, limit)
	if err != nil {
		writeError(w, err)
		return
	}

	out := make([]threadView, 0, len(list))
	for _, sess := range list {
		title := "（还没说话）"
		for _, m := range sess.Messages {
			if m.Role == "user" && strings.TrimSpace(m.Content) != "" {
				title = clipRunes(m.Content, 28)
				break
			}
		}
		preview := ""
		if n := len(sess.Messages); n > 0 {
			preview = clipRunes(sess.Messages[n-1].Content, 42)
		}
		status := "open"
		if sess.SafetyStatus == domain.SafetyHoldStatus {
			status = "hold"
		}
		at := sess.UpdatedAt
		if at.IsZero() {
			at = sess.CreatedAt
		}
		out = append(out, threadView{
			ID: sess.ID, Title: title, Preview: preview,
			Turns: len(sess.Messages) / 2, Status: status,
			UpdatedAt: at.Format(time.RFC3339Nano),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// clipRunes 按"字"截断，超长补省略号——按字节截会把中文切成半个字。
func clipRunes(text string, max int) string {
	r := []rune(strings.TrimSpace(text))
	if len(r) <= max {
		return string(r)
	}
	return string(r[:max]) + "…"
}

// freeSay 说一句。安全筛查与屋里同一套。
func (s *Server) freeSay(w http.ResponseWriter, r *http.Request) {
	who, ok := s.identity(r, true)
	if !ok {
		writeError(w, errUnauthorized)
		return
	}
	id := r.PathValue("id")
	sess, err := s.store.Find(id)
	if err != nil || sess.Stage != domain.Free || !canSee(sess, who) {
		writeError(w, agent.ErrFreeNotFound)
		return
	}

	var req messageRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	if strings.TrimSpace(req.Message) == "" {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "message 不能为空"})
		return
	}
	if !s.limiter.Allow("free:"+who.UserID, s.limitsOf().MessagesPerMinute, time.Minute) {
		writeError(w, errRateLimited)
		return
	}

	turn, err := s.free.Say(r.Context(), id, req.Message)
	if err != nil {
		writeError(w, err)
		return
	}
	// 门外与屋里共用同一套安全分流，也就该共用同一套告警。
	s.observeSafety(id)
	writeJSON(w, http.StatusOK, turn)
}

// freeCurrent 取门外还开着的那一段；没有就 404，前端会自己开一段。
func (s *Server) freeCurrent(w http.ResponseWriter, r *http.Request) {
	who, ok := s.identity(r, true)
	if !ok {
		writeError(w, errUnauthorized)
		return
	}
	turn, err := s.free.Current(who.UserID, who.AccountID)
	if err != nil {
		writeError(w, domain.ErrNotFound)
		return
	}
	writeJSON(w, http.StatusOK, turn)
}

func (s *Server) freeGet(w http.ResponseWriter, r *http.Request) {
	who, ok := s.identity(r, true)
	if !ok {
		writeError(w, errUnauthorized)
		return
	}
	sess, err := s.store.Find(r.PathValue("id"))
	if err != nil || sess.Stage != domain.Free || !canSee(sess, who) {
		writeError(w, agent.ErrFreeNotFound)
		return
	}
	turn, err := s.free.Get(sess.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, turn)
}

// content 下发"页面需要、但不该由页面自己写死"的那点东西：
// 五步叫什么、情绪刻度多长、示例回答与推荐问题。
//
// 公开接口、不带身份：这些内容本来就印在每个访客看到的页面上。
func (s *Server) content(w http.ResponseWriter, r *http.Request) {
	type stageMeta struct {
		Stage        domain.Stage `json:"stage"`
		Label        string       `json:"label"`
		VisibleIndex int          `json:"visibleIndex"`
	}
	stages := make([]stageMeta, 0, len(domain.Stones))
	for _, stage := range domain.Stones {
		stages = append(stages, stageMeta{
			Stage:        stage,
			Label:        stage.Label(),
			VisibleIndex: stage.VisibleIndex(),
		})
	}
	prompts := s.cfg.Current().Prompts

	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, http.StatusOK, map[string]any{
		"stages":               stages,
		"moodMin":              domain.MoodMin,
		"moodMax":              domain.MoodMax,
		"moodWatchAt":          domain.MoodWatchAt,
		"roomSeeds":            []string{},
		"knowledgeSuggestions": []string{},
		"freeGreeting":         prompts.FreeGreeting,
	})
}
