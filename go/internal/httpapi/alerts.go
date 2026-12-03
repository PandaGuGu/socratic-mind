package httpapi

import (
	"net/http"
	"time"

	"github.com/socraticmind/psychd/internal/alert"
	"github.com/socraticmind/psychd/internal/domain"
)

// alertService 取告警编排；没装配时返回 nil，调用方按"不观察"处理——
// 告警是可选能力，没有它流程照样跑，只是后台看不到这一列。
func (s *Server) alertService() *alert.Service {
	if e := s.ext(); e != nil {
		return e.Alerts
	}
	return nil
}

// observeSafety 在每轮之后看一眼会话状态：命中 hold 就告警，命中 review 就进人工复核。
//
// 放在流程调用之后，而不是塞进状态机：流程只负责"停不停"，"通知谁"是应用层的事。
func (s *Server) observeSafety(sessionID string) {
	if svc := s.alertService(); svc != nil {
		svc.Observe(sessionID)
	}
}

type notifyView struct {
	Status   string `json:"status"`
	Channel  string `json:"channel"`
	Target   string `json:"target,omitempty"`
	Attempts int    `json:"attempts"`
	Error    string `json:"error,omitempty"`
	At       string `json:"at"`
}

// notifyContact 是危机卡片上那个按钮。为什么不加二次确认：
// 在那种时刻多一步确认，等于把按钮藏起来。
//
// 只在安全暂停阶段可用：没有暂停就没有危机卡片，这个接口也不该成为
// "随时给联系人发消息"的通道。幂等：同一次授权只投递一条。
func (s *Server) notifyContact(w http.ResponseWriter, r *http.Request) {
	svc := s.alertService()
	if svc == nil {
		writeError(w, errNotImplemented)
		return
	}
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
	sess, err := s.store.Find(id)
	if err != nil {
		writeError(w, domain.ErrNotFound)
		return
	}
	if sess.SafetyStatus != domain.SafetyHoldStatus {
		writeError(w, domain.Conflict("现在不在安全暂停里，没有可以通知的场景"))
		return
	}
	if sess.ContactPhone == "" {
		writeError(w, domain.Invalid("还没有留联系人的电话，先在上面的表单里填一个"))
		return
	}

	// 按下按钮本身就是授权：记下时间，后台能看到"是本人当场同意的"。
	now := time.Now().UTC()
	sess.ContactConsentAt = &now
	if err := s.store.Save(sess); err != nil {
		writeError(w, err)
		return
	}

	notified, err := svc.NotifyContact(sess, domain.TriggerUser)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, notifyView{
		Status: notified.Status, Channel: notified.Channel, Target: notified.Target,
		Attempts: notified.Attempts, Error: notified.Error, At: notified.At.Format(time.RFC3339Nano),
	})
}

// internalAlerts 是后台的"通知发出去没有"列表。
//
// 不并进 /safety/review：那个列表回答"哪段会话需要人看"，这个回答"通知发出去没有"。
// 两个问题的时间尺度不同，合在一起会让"已处理"既指会话也指投递，最后两个都说不清。
func (s *Server) internalAlerts(w http.ResponseWriter, r *http.Request) {
	svc := s.alertService()
	if svc == nil {
		writeError(w, errNotImplemented)
		return
	}
	if _, ok := s.requireInternal(w, r, domain.PermContentReview); !ok {
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := parsePositiveInt(raw); err == nil {
			limit = n
		}
	}
	views, err := svc.Recent(limit)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, views)
}
