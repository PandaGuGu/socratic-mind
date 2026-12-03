package alert

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"time"

	"github.com/socraticmind/psychd/internal/domain"
	"github.com/socraticmind/psychd/internal/storage"
)

// maxAttempts 是同一条告警、同一个收件人的最多尝试次数。
// 之后交给值班的人处理，不再自动重试——避免死通道拖住每一轮对话。
const maxAttempts = 3

// Service 是危机告警的编排：什么时候告警、告警发给谁、发过没有、失败了怎么办。
//
// 三条边界：
//  1. 告警只发指针。值班的人收到的是"哪一段会话、哪条规则、什么时候"，不是聊天原文。
//  2. 通知联系人必须用户先授权（会话上的 ContactConsentAt）。
//     没有授权时系统只回显、不发送——这是"触发"与"替用户决定"的分界线。
//  3. 失败要留痕，不能静默：通道没配 = SKIPPED，HTTP 失败 = FAILED + 原因，后台看得见。
type Service struct {
	sessions       domain.SessionStore
	alerts         *storage.Alerts
	notifier       domain.Notifier
	contactEnabled bool
	hotlines       []string
}

// NewService 装配编排。
func NewService(sessions domain.SessionStore, alerts *storage.Alerts,
	notifier domain.Notifier, contactEnabled bool, hotlines []string) *Service {
	return &Service{sessions: sessions, alerts: alerts, notifier: notifier,
		contactEnabled: contactEnabled, hotlines: hotlines}
}

// Notified 是一次"通知联系人"的结果，直接下发给页面。
type Notified struct {
	AlertID  string    `json:"alertId"`
	Status   string    `json:"status"`
	Channel  string    `json:"channel"`
	Target   string    `json:"target,omitempty"`
	Attempts int       `json:"attempts"`
	Error    string    `json:"error,omitempty"`
	At       time.Time `json:"at"`
}

// Sent 判断这次通知是否真的发出去了。
func (n Notified) Sent() bool { return n.Status == domain.DeliverySent }

// AlertView 是后台列表的一行：告警 + 它的全部投递尝试。
type AlertView struct {
	Alert      domain.CrisisAlert     `json:"alert"`
	Deliveries []domain.AlertDelivery `json:"deliveries"`
}

// Observe 每轮之后看一眼会话状态：命中 hold 就告警，命中 review 就进人工复核。
//
// 放在流程调用之后，而不是塞进状态机：流程只负责"停不停"，"通知谁"是应用层的事。
// 屋里流程与门外对话共用这一套，不会出现"房间里会通知、门外不会"。
func (s *Service) Observe(sessionID string) {
	if s == nil || s.sessions == nil {
		return
	}
	sess, err := s.sessions.Find(sessionID)
	if err != nil {
		return
	}
	s.ObserveSession(sess)
}

// ObserveSession 按会话当前的安全状态决定要不要告警。
func (s *Service) ObserveSession(sess *domain.Session) {
	if s == nil || sess == nil {
		return
	}
	switch sess.SafetyStatus {
	case domain.SafetyHoldStatus:
		s.raise(sess, domain.AlertHold, true)
	case domain.SafetyReview:
		s.raise(sess, domain.AlertReview, false)
	}
}

func (s *Service) raise(sess *domain.Session, kind string, autoNotify bool) domain.CrisisAlert {
	alert, err := s.alerts.SaveIfAbsent(domain.CrisisAlert{
		ID: newID("al"), SessionID: sess.ID, UserID: sess.UserID, AccountID: sess.AccountID,
		Kind: kind, Rule: lastRule(sess), Reason: sess.SafetyReason,
		Status: domain.AlertStatusOpen, CreatedAt: time.Now().UTC(),
	})
	if err != nil {
		slog.Error("告警落库失败", "session", sess.ID, "kind", kind, "err", err)
		return domain.CrisisAlert{}
	}

	// 给值班的人：一条指针，不含原文。没配通道也留一行 SKIPPED，后台看得到。
	s.dispatch(alert, domain.AlertNotice{
		Event: domain.EventCrisisAlert, AlertID: alert.ID, SessionID: alert.SessionID,
		Kind: alert.Kind, Rule: alert.Rule, At: alert.CreatedAt,
	}, domain.TriggerAuto, s.notifier.TargetKey(), s.notifier.TargetMasked())

	// 只有在"hold + 用户此前授权过 + 开关打开"三个条件同时成立时才自动通知联系人。
	if kind == domain.AlertHold && autoNotify && s.contactEnabled && contactNotifiable(sess) {
		s.notifyContact(sess, alert, domain.TriggerAuto)
	}
	return alert
}

// NotifyContact 通知用户自己留的联系人。TriggerUser 由卡片上的按钮触发。
func (s *Service) NotifyContact(sess *domain.Session, trigger string) (Notified, error) {
	alert, err := s.alerts.FindBySessionAndKind(sess.ID, domain.AlertHold)
	if errors.Is(err, domain.ErrNotFound) {
		// 旧会话（告警表还没有这一条）不顺手补一条带自动通知的：
		// 用户刚按下按钮时授权已写入，再走 AUTO 会让对方收到两条。
		alert = s.raise(sess, domain.AlertHold, false)
	} else if err != nil {
		return Notified{}, err
	}
	return s.notifyContact(sess, alert, trigger), nil
}

func (s *Service) notifyContact(sess *domain.Session, alert domain.CrisisAlert, trigger string) Notified {
	if sess.ContactPhone == "" {
		return Notified{AlertID: alert.ID, Status: domain.DeliverySkipped,
			Channel: s.notifier.Channel(), At: time.Now().UTC(), Error: "还没有可以通知的联系人"}
	}
	card := sess.CrisisCardOf(sess.SafetyReason, s.hotlines)
	notice := domain.AlertNotice{
		Event: domain.EventContactNotify, AlertID: alert.ID, SessionID: alert.SessionID,
		Kind: alert.Kind, Rule: alert.Rule, At: time.Now().UTC(),
		ContactName: sess.ContactName, ContactRelation: sess.ContactRelation,
		ContactPhone: sess.ContactPhone, Message: card.Notice,
	}
	d := s.dispatch(alert, notice, trigger, contactTarget(sess.ContactPhone), MaskPhone(sess.ContactPhone))
	return Notified{AlertID: alert.ID, Status: d.Status, Channel: d.Channel, Target: d.TargetMasked,
		Attempts: d.Attempts, Error: d.LastError, At: d.UpdatedAt}
}

// dispatch 落一行投递再发。顺序不能反：先发后记，进程在发送途中挂掉就查无此事；
// 先记后发，最坏情况是留下一条 PENDING，后台一眼看得出"这次没走完"。
func (s *Service) dispatch(alert domain.CrisisAlert, notice domain.AlertNotice, trigger,
	targetKey, targetMasked string) domain.AlertDelivery {

	existing, err := s.alerts.FindDelivery(alert.ID, s.notifier.Channel(), targetKey, trigger)
	if err == nil {
		if existing.Sent() || existing.Attempts >= maxAttempts {
			return existing
		}
		// 通道仍然没配：上一轮的 SKIPPED 已经说明问题，不必每轮再记一次尝试。
		if existing.Status == domain.DeliverySkipped && !s.notifier.Available() {
			return existing
		}
	} else if !errors.Is(err, domain.ErrNotFound) {
		slog.Error("读投递记录失败", "alert", alert.ID, "err", err)
	}

	delivery := existing
	isNew := errors.Is(err, domain.ErrNotFound)
	if isNew {
		now := time.Now().UTC()
		delivery = domain.AlertDelivery{
			ID: newID("dl"), AlertID: alert.ID, Channel: s.notifier.Channel(),
			TargetKey: targetKey, TargetMasked: targetMasked, Trigger: trigger,
			Status: domain.DeliveryPending, CreatedAt: now, UpdatedAt: now,
		}
		ok, saveErr := s.alerts.SaveDelivery(delivery)
		if saveErr != nil && !ok {
			// 另一个并发请求先落了同一行：读回它的状态，不再发第二次。
			if readBack, findErr := s.alerts.FindDelivery(alert.ID, s.notifier.Channel(), targetKey, trigger); findErr == nil {
				return readBack
			}
			slog.Error("投递记录落库失败", "alert", alert.ID, "err", saveErr)
		}
	}

	if !s.notifier.Available() {
		delivery.Status = domain.DeliverySkipped
		delivery.LastError = "未配置告警通道（PSYCH_ALERT_WEBHOOK_URL）"
		delivery.UpdatedAt = time.Now().UTC()
		_ = s.alerts.UpdateDelivery(delivery)
		return delivery
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result := s.notifier.Send(ctx, notice)

	delivery.Status = result.Status
	delivery.LastError = result.Error
	delivery.Attempts++
	delivery.UpdatedAt = time.Now().UTC()
	if err := s.alerts.UpdateDelivery(delivery); err != nil {
		slog.Error("投递结果落库失败", "alert", alert.ID, "err", err)
	}
	if delivery.Sent() {
		slog.Info("告警已投递", "alert", alert.ID, "trigger", trigger, "target", targetMasked)
	} else {
		slog.Warn("告警投递未成功", "alert", alert.ID, "trigger", trigger,
			"status", delivery.Status, "error", delivery.LastError)
	}
	return delivery
}

// Ack 后台处理完一段会话时，同时关掉它的两类告警。
func (s *Service) Ack(sessionID, by string) {
	now := time.Now().UTC()
	for _, kind := range []string{domain.AlertHold, domain.AlertReview} {
		alert, err := s.alerts.FindBySessionAndKind(sessionID, kind)
		if err != nil || !alert.IsOpen() {
			continue
		}
		if err := s.alerts.Ack(alert.ID, by, now); err != nil {
			slog.Error("关闭告警失败", "alert", alert.ID, "err", err)
		}
	}
}

// Recent 是后台列表：每条告警 + 它的投递尝试。
func (s *Service) Recent(limit int) ([]AlertView, error) {
	list, err := s.alerts.FindRecent(limit)
	if err != nil {
		return nil, err
	}
	out := make([]AlertView, 0, len(list))
	for _, a := range list {
		deliveries, err := s.alerts.FindDeliveries(a.ID)
		if err != nil {
			return nil, err
		}
		if deliveries == nil {
			deliveries = []domain.AlertDelivery{}
		}
		out = append(out, AlertView{Alert: a, Deliveries: deliveries})
	}
	return out, nil
}

// lastRule 取轨迹里最后一条命中的安全规则：告警要能指回"因为哪句规则"。
func lastRule(sess *domain.Session) string {
	for i := len(sess.Trace) - 1; i >= 0; i-- {
		if sess.Trace[i].SafetyRule != "" {
			return sess.Trace[i].SafetyRule
		}
	}
	return ""
}

// contactNotifiable 判断"现在能不能自动发给联系人"：留了号码、且用户授权过。
func contactNotifiable(sess *domain.Session) bool {
	return sess.ContactPhone != "" && sess.ContactConsentAt != nil
}

// contactTarget 按号码算目标摘要：同一条告警发给不同的人，是两条投递。
func contactTarget(phone string) string {
	sum := sha256.Sum256([]byte("contact:" + phone))
	return hex.EncodeToString(sum[:])
}

func newID(prefix string) string {
	buf := make([]byte, 9)
	if _, err := rand.Read(buf); err != nil {
		panic("随机数生成失败：" + err.Error())
	}
	return prefix + "-" + hex.EncodeToString(buf)
}
