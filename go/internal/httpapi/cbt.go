package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/socraticmind/psychd/internal/domain"
)

// 会话不存在：不区分"没这条"与"不是你的"，避免把 id 变成可探测的信息。
const msgSessionNotFound = "会话不存在"

// identity 解析请求身份。required=false 时缺失不算错误，返回 ok=false。
//
// 令牌有效 + 账号仍然存在，才算登录。第二句在账号体系接进来后要补：
// 无状态签名串本来删了账号也照样能验签，注销必须同时成为"吊销全部账号令牌"。
func (s *Server) identity(r *http.Request, required bool) (Identity, bool) {
	raw := r.Header.Get("X-User-Token")
	who, err := s.tokens.Verify(raw)
	if err != nil {
		return Identity{}, false
	}
	if required && who.UserID == "" {
		return Identity{}, false
	}
	return who, true
}

// owned 证明"这条会话是你的"，否则按不存在处理。
func (s *Server) owned(sessionID string, who Identity) (*domain.Session, error) {
	sess, err := s.store.Find(sessionID)
	if err != nil {
		return nil, domain.ErrNotFound
	}
	// 门外（stage=FREE）不是"这一轮"：它没有阶段也没有确认点，走错门就当不存在。
	if sess.Stage == domain.Free || !canSee(sess, who) {
		return nil, domain.ErrNotFound
	}
	return sess, nil
}

// canSee 实现"两条路但不叠加"。
//
// 账号令牌里也签了设备 id；如果继续放行设备归属，同一个浏览器换个账号登录，
// 就能读到前一个账号在这台设备上开的会话。
func canSee(sess *domain.Session, who Identity) bool {
	if who.HasAccount() {
		return sess.AccountID == who.AccountID
	}
	return sess.UserID == who.UserID
}

type startRequest struct {
	// userId 只为兼容旧客户端；服务端一律忽略，身份由令牌决定。
	UserID string `json:"userId"`
}

// startSession 新开一轮。第一次调用不带令牌：服务端生成设备身份并回发令牌。
func (s *Server) startSession(w http.ResponseWriter, r *http.Request) {
	lim := s.limitsOf()
	if !s.limiter.Allow("start:"+ipOf(r), lim.NewSessionsPerHour, time.Hour) {
		writeError(w, errRateLimited)
		return
	}

	var req startRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}

	who, ok := s.identity(r, false)
	fresh := !ok
	if fresh {
		who = Identity{UserID: s.tokens.NewUserID()}
	}

	result, err := s.flow.Start(r.Context(), who.UserID, who.AccountID)
	if err != nil {
		writeError(w, err)
		return
	}
	if fresh {
		w.Header().Set("X-User-Token", s.tokens.Issue(who.UserID))
	}
	writeJSON(w, http.StatusOK, result)
}

type messageRequest struct {
	Message         string `json:"message"`
	ClientMessageID string `json:"clientMessageId"`
}

// sendMessage 推进一轮。
func (s *Server) sendMessage(w http.ResponseWriter, r *http.Request) {
	who, ok := s.identity(r, true)
	if !ok {
		writeError(w, errUnauthorized)
		return
	}
	id := r.PathValue("id")
	if _, err := s.owned(id, who); err != nil {
		writeError(w, err)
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
	lim := s.limitsOf()
	if !s.limiter.Allow("msg:"+who.UserID, lim.MessagesPerMinute, time.Minute) {
		writeError(w, errRateLimited)
		return
	}

	result, err := s.flow.Handle(r.Context(), id, req.Message, req.ClientMessageID)
	if err != nil {
		writeError(w, err)
		return
	}
	// 每轮之后看一眼要不要告警：命中 hold / review 就在这里落一条，
	// 不必等后台刷新列表才发现"有人在等"。
	s.observeSafety(id)
	writeJSON(w, http.StatusOK, result)
}

type confirmRequest struct {
	Thought         string `json:"thought"`
	ClientMessageID string `json:"clientMessageId"`
}

// confirm 是唯一的确认入口。前端不能通过 messages 推进这一节点。
func (s *Server) confirm(w http.ResponseWriter, r *http.Request) {
	who, ok := s.identity(r, true)
	if !ok {
		writeError(w, errUnauthorized)
		return
	}
	id := r.PathValue("id")
	if _, err := s.owned(id, who); err != nil {
		writeError(w, err)
		return
	}

	var req confirmRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	result, err := s.flow.Confirm(r.Context(), id, req.Thought, req.ClientMessageID)
	if err != nil {
		writeError(w, err)
		return
	}
	s.observeSafety(id)
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) getSession(w http.ResponseWriter, r *http.Request) {
	who, ok := s.identity(r, true)
	if !ok {
		writeError(w, errUnauthorized)
		return
	}
	id := r.PathValue("id")
	sess, err := s.store.Find(id)
	if err != nil || sess.Stage == domain.Free || !canSee(sess, who) {
		writeJSON(w, http.StatusNotFound, apiError{Code: "NOT_FOUND", Message: msgSessionNotFound})
		return
	}
	writeJSON(w, http.StatusOK, viewOf(sess, s.hotlines))
}

func (s *Server) history(w http.ResponseWriter, r *http.Request) {
	who, ok := s.identity(r, true)
	if !ok {
		writeError(w, errUnauthorized)
		return
	}
	id := r.PathValue("id")
	if _, err := s.owned(id, who); err != nil {
		writeError(w, err)
		return
	}
	msgs, err := s.flow.History(id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, msgs)
}

type moodRequest struct {
	Score int `json:"score"`
}

// mood 记一次情绪自评。低频自评（≤3）进"关注"，只影响后台标记与下次提示，
// 不改变流程、不触发安全暂停——分数低不等于危机，这条边界不能混。
func (s *Server) mood(w http.ResponseWriter, r *http.Request) {
	who, ok := s.identity(r, true)
	if !ok {
		writeError(w, errUnauthorized)
		return
	}
	id := r.PathValue("id")
	if _, err := s.owned(id, who); err != nil {
		writeError(w, err)
		return
	}
	var req moodRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	if req.Score < domain.MoodMin || req.Score > domain.MoodMax {
		writeJSON(w, http.StatusUnprocessableEntity,
			apiError{Code: "INVALID_ARGUMENT", Message: "情绪自评必须在 0–10 之间"})
		return
	}

	sess, err := s.store.Find(id)
	if err != nil {
		writeError(w, domain.ErrNotFound)
		return
	}
	sess.AddMood(req.Score, len(sess.Trace))
	if req.Score <= domain.MoodWatchAt && sess.SafetyStatus != domain.SafetyHoldStatus {
		sess.SafetyStatus = domain.SafetyWatch
		sess.SafetyReason = "自评 " + itoa(req.Score) + "/" + itoa(domain.MoodMax) + "，进入关注（不是危机判定）"
	}
	if err := s.store.Save(sess); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, viewOf(sess, s.hotlines))
}

type contactRequest struct {
	Name     string `json:"name"`
	Phone    string `json:"phone"`
	Relation string `json:"relation"`
}

// contact 设置紧急联系人。允许随时改、允许只填称呼不填号码。
// 手机号只做基本清洗，不做格式校验——校验失败不该让人填不进去。
func (s *Server) contact(w http.ResponseWriter, r *http.Request) {
	who, ok := s.identity(r, true)
	if !ok {
		writeError(w, errUnauthorized)
		return
	}
	id := r.PathValue("id")
	if _, err := s.owned(id, who); err != nil {
		writeError(w, err)
		return
	}
	var req contactRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}

	sess, err := s.store.Find(id)
	if err != nil {
		writeError(w, domain.ErrNotFound)
		return
	}
	previousPhone := sess.ContactPhone
	sess.ContactName = trimOrEmpty(req.Name)
	sess.ContactPhone = trimOrEmpty(cleanPhone(req.Phone))
	sess.ContactRelation = trimOrEmpty(req.Relation)
	// 改号码即撤回授权：授权是"同意通知这个人"，换了人就不再有效。
	if sess.ContactPhone != previousPhone {
		sess.ContactConsentAt = nil
	}
	sess.UpdatedAt = time.Now().UTC()
	if err := s.store.Save(sess); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, viewOf(sess, s.hotlines))
}

func (s *Server) endSession(w http.ResponseWriter, r *http.Request) {
	who, ok := s.identity(r, true)
	if !ok {
		writeError(w, errUnauthorized)
		return
	}
	id := r.PathValue("id")
	if _, err := s.owned(id, who); err != nil {
		writeError(w, err)
		return
	}
	result, err := s.flow.End(r.Context(), id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) listSessions(w http.ResponseWriter, r *http.Request) {
	who, ok := s.identity(r, true)
	if !ok {
		writeError(w, errUnauthorized)
		return
	}
	rows, err := s.store.List(who.UserID, who.AccountID)
	if err != nil {
		writeError(w, err)
		return
	}
	out := make([]SessionView, 0, len(rows))
	for _, sess := range rows {
		out = append(out, viewOf(sess, s.hotlines))
	}
	writeJSON(w, http.StatusOK, out)
}

// pageSessions 是游标分页版列表。窗外只加载"看得见的一屏"。
func (s *Server) pageSessions(w http.ResponseWriter, r *http.Request) {
	who, ok := s.identity(r, true)
	if !ok {
		writeError(w, errUnauthorized)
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
	before, beforeID, ok := decodeCursor(r.URL.Query().Get("cursor"))
	if !ok {
		writeJSON(w, http.StatusUnprocessableEntity,
			apiError{Code: "INVALID_ARGUMENT", Message: "游标无效，请重新打开窗外"})
		return
	}

	// 多取一条用来判断还有没有下一页，比 count(*) 便宜。
	rows, err := s.store.ListPage(who.UserID, who.AccountID, before, beforeID, limit+1)
	if err != nil {
		writeError(w, err)
		return
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	view := PageView{Items: make([]SessionView, 0, len(rows)), HasMore: hasMore}
	for _, sess := range rows {
		view.Items = append(view.Items, viewOf(sess, s.hotlines))
	}
	if len(rows) > 0 {
		view.NextCursor = encodeCursor(rows[len(rows)-1])
	}
	writeJSON(w, http.StatusOK, view)
}

// moodTrend 把本人（设备或账号）所有会话里用户自己点的分按天聚合。
func (s *Server) moodTrend(w http.ResponseWriter, r *http.Request) {
	who, ok := s.identity(r, true)
	if !ok {
		writeError(w, errUnauthorized)
		return
	}
	days := 30
	if raw := r.URL.Query().Get("days"); raw != "" {
		if n, err := parsePositiveInt(raw); err == nil {
			days = n
		}
	}
	rows, err := s.store.List(who.UserID, who.AccountID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, buildTrend(rows, days))
}

// shareSession 还没接：一次性链接需要独立的令牌表与撤回语义，
// 骨架阶段先明确回 501，而不是给一个假链接。
func (s *Server) shareSession(w http.ResponseWriter, r *http.Request) {
	writeError(w, errNotImplemented)
}

func (s *Server) revokeShares(w http.ResponseWriter, r *http.Request) {
	writeError(w, errNotImplemented)
}

// currentAccount 目前没有账号体系：设备令牌一律 401，前端会退回"未登录"分支。
func (s *Server) currentAccount(w http.ResponseWriter, r *http.Request) {
	if who, ok := s.identity(r, false); ok && who.HasAccount() {
		writeJSON(w, http.StatusOK, map[string]any{"accountId": who.AccountID, "userId": who.UserID})
		return
	}
	writeJSON(w, http.StatusUnauthorized, apiError{Code: "UNAUTHORIZED", Message: "未登录"})
}

// internalHint 给页面一个"后台入口在不在"的答案；骨架里恒为关闭。
func (s *Server) internalHint(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
}

type knowledgeChatRequest struct {
	Message string `json:"message"`
}

// knowledgeChat 在 RAG 还没接进来时，返回"资料不足"——这正是没有证据时应有的结果，
// 而不是让页面报一个 500。
func (s *Server) knowledgeChat(w http.ResponseWriter, r *http.Request) {
	var req knowledgeChatRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	if strings.TrimSpace(req.Message) == "" {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "message 不能为空"})
		return
	}
	if !s.limiter.Allow("knowledge:"+ipOf(r), s.limitsOf().KnowledgePerMinute, time.Minute) {
		writeError(w, errRateLimited)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"query":        req.Message,
		"status":       "insufficient_evidence",
		"answer":       "知识库里没有能支持这个结论的资料。",
		"citations":    []any{},
		"evidence":     []any{},
		"verification": map[string]any{"passed": false, "reason": "检索层未接入（Go 骨架）"},
		"generatedBy":  "none",
		"trace":        []string{"retrieval: skipped"},
	})
}

// ---- 小工具 ----

func parsePositiveInt(raw string) (int, error) {
	n := 0
	for _, r := range raw {
		if r < '0' || r > '9' {
			return 0, errors.New("不是正整数")
		}
		n = n*10 + int(r-'0')
		if n > 1_000_000 {
			return 0, errors.New("数值过大")
		}
	}
	if n == 0 {
		return 0, errors.New("不是正整数")
	}
	return n, nil
}

func trimOrEmpty(v string) string { return strings.TrimSpace(v) }

// cleanPhone 只保留数字、加号、减号与空格。
func cleanPhone(v string) string {
	var b strings.Builder
	for _, r := range v {
		if (r >= '0' && r <= '9') || r == '+' || r == '-' || r == ' ' {
			b.WriteRune(r)
		}
	}
	return b.String()
}
