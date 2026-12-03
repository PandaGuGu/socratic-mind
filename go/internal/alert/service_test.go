package alert

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/socraticmind/psychd/internal/domain"
	"github.com/socraticmind/psychd/internal/storage"
)

// fakeNotifier 记录收到几次，用来验证"同一条告警、同一个人只发一次"。
type fakeNotifier struct {
	calls    int
	notices  []domain.AlertNotice
	availble bool
}

func (f *fakeNotifier) Channel() string      { return "fake" }
func (f *fakeNotifier) Available() bool      { return f.availble }
func (f *fakeNotifier) TargetKey() string    { return "target-1" }
func (f *fakeNotifier) TargetMasked() string { return "值班群" }

func (f *fakeNotifier) Send(_ context.Context, n domain.AlertNotice) domain.SendResult {
	f.calls++
	f.notices = append(f.notices, n)
	return domain.SendResult{Status: domain.DeliverySent}
}

func openAlerts(t *testing.T) *storage.Alerts {
	t.Helper()
	db, err := storage.Open(filepath.Join(t.TempDir(), "alert.db"))
	if err != nil {
		t.Fatalf("打开测试库失败：%v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return storage.NewAlerts(db)
}

func holdSession() *domain.Session {
	sess := domain.NewSession("cbt_1", "u-1")
	sess.SafetyStatus = domain.SafetyHoldStatus
	sess.SafetyReason = "命中自伤规则"
	sess.ContactName = "小林"
	sess.ContactPhone = "13800001234"
	sess.ContactRelation = "朋友"
	sess.Trace = append(sess.Trace, domain.TurnEvent{SafetyRule: "self_harm"})
	return sess
}

func TestObserveRaisesOnceAndNotifiesOperator(t *testing.T) {
	notifier := &fakeNotifier{availble: true}
	svc := NewService(nil, openAlerts(t), notifier, true, nil)
	sess := holdSession()

	svc.ObserveSession(sess)
	svc.ObserveSession(sess) // 第二轮不该再建一条告警

	if notifier.calls != 1 {
		t.Fatalf("同一条告警只该通知值班一次，实际 %d 次", notifier.calls)
	}
	notice := notifier.notices[0]
	if notice.Event != domain.EventCrisisAlert || notice.Rule != "self_harm" {
		t.Fatalf("告警内容不对：%+v", notice)
	}
	if notice.Message != "" {
		t.Fatal("告警只发指针，不该带聊天原文")
	}

	views, err := svc.Recent(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(views) != 1 {
		t.Fatalf("应只有一条告警，实际 %d", len(views))
	}
	if len(views[0].Deliveries) != 1 || !views[0].Deliveries[0].Sent() {
		t.Fatalf("投递记录不对：%+v", views[0].Deliveries)
	}
}

func TestObserveWithoutChannelRecordsSkipped(t *testing.T) {
	// 没配通道：留一行 SKIPPED，后台看得见"没配"，而不是假装成功。
	notifier := &fakeNotifier{availble: false}
	svc := NewService(nil, openAlerts(t), notifier, true, nil)
	svc.ObserveSession(holdSession())

	views, err := svc.Recent(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(views) != 1 || views[0].Deliveries[0].Status != domain.DeliverySkipped {
		t.Fatalf("未配通道应记 SKIPPED：%+v", views)
	}
	if notifier.calls != 0 {
		t.Fatal("通道没配时不该真的发")
	}
}

// TestAutoNotifyNeedsConsent 是这条链路最关键的边界：
// 用户没授权，系统就不能替他给联系人发消息。
func TestAutoNotifyNeedsConsent(t *testing.T) {
	notifier := &fakeNotifier{availble: true}
	svc := NewService(nil, openAlerts(t), notifier, true, nil)
	sess := holdSession()
	svc.ObserveSession(sess)

	for _, n := range notifier.notices {
		if n.ToContact() {
			t.Fatalf("没有授权却发了联系人通知：%+v", n)
		}
	}

	// 用户当场按下按钮：写入授权后，才允许投递给联系人。
	now := time.Now().UTC()
	sess.ContactConsentAt = &now
	notified, err := svc.NotifyContact(sess, domain.TriggerUser)
	if err != nil {
		t.Fatalf("通知联系人失败：%v", err)
	}
	if !notified.Sent() {
		t.Fatalf("应当发出去了：%+v", notified)
	}
	last := notifier.notices[len(notifier.notices)-1]
	if !last.ToContact() || last.ContactName != "小林" || last.Message == "" {
		t.Fatalf("联系人通知内容不对：%+v", last)
	}

	// 再按一次：同一条告警、同一个收件人、同一种触发方式，不该重复打扰对方。
	before := notifier.calls
	if _, err := svc.NotifyContact(sess, domain.TriggerUser); err != nil {
		t.Fatal(err)
	}
	if notifier.calls != before {
		t.Fatalf("重复按按钮不该再发，实际又发了 %d 次", notifier.calls-before)
	}
}

func TestNotifyContactWithoutPhone(t *testing.T) {
	svc := NewService(nil, openAlerts(t), &fakeNotifier{availble: true}, true, nil)
	sess := holdSession()
	sess.ContactPhone = ""
	notified, err := svc.NotifyContact(sess, domain.TriggerUser)
	if err != nil {
		t.Fatal(err)
	}
	if notified.Status != domain.DeliverySkipped || notified.Error == "" {
		t.Fatalf("没有号码时应如实说没法通知：%+v", notified)
	}
}

func TestAckClosesAlerts(t *testing.T) {
	svc := NewService(nil, openAlerts(t), &fakeNotifier{availble: true}, true, nil)
	sess := holdSession()
	svc.ObserveSession(sess)
	svc.Ack(sess.ID, "管理员")

	views, err := svc.Recent(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(views) != 1 || views[0].Alert.Status != domain.AlertStatusAcked {
		t.Fatalf("告警应被关闭：%+v", views)
	}
}

func TestMaskPhone(t *testing.T) {
	if got := MaskPhone("13800001234"); got != "138****34" {
		t.Fatalf("脱敏规则变了：%s", got)
	}
	if got := MaskPhone("123"); got != "123" {
		t.Fatalf("太短的号码原样返回：%s", got)
	}
}
