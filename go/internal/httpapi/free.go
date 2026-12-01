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
