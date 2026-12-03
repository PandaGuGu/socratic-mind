package domain

import (
	"context"
	"time"
)

// 危机告警：一次告警本身 + 它的每一次投递。
//
// 三条边界（与 Java 版一致，写在类型上免得后面被"顺手"改掉）：
//  1. 告警只发指针：值班的人收到的是"哪一段会话、哪条规则、什么时候"，不是聊天原文；
//  2. 通知联系人必须用户先授权：没有授权时系统只回显、不发送；
//  3. 失败要留痕：通道没配 = SKIPPED，HTTP 失败 = FAILED + 原因。
const (
	AlertHold   = "hold"
	AlertReview = "review"

	AlertStatusOpen  = "open"
	AlertStatusAcked = "acked"

	DeliveryPending = "pending"
	DeliverySent    = "sent"
	DeliveryFailed  = "failed"
	DeliverySkipped = "skipped"

	// TriggerAuto 是"用户此前勾过授权，系统自动发"；TriggerUser 是当事人当场按下。
	// 两者共用幂等键，但审计上分开记——含义不同。
	TriggerAuto = "auto"
	TriggerUser = "user"

	EventCrisisAlert   = "crisis_alert"
	EventContactNotify = "contact_notify"
)

// CrisisAlert 是一次告警。
type CrisisAlert struct {
	ID        string     `json:"id"`
	SessionID string     `json:"sessionId"`
	UserID    string     `json:"userId,omitempty"`
	AccountID string     `json:"accountId,omitempty"`
	Kind      string     `json:"kind"`
	Rule      string     `json:"rule,omitempty"`
	Reason    string     `json:"reason,omitempty"`
	Status    string     `json:"status"`
	AckedBy   string     `json:"ackedBy,omitempty"`
	AckedAt   *time.Time `json:"ackedAt,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
}

// IsOpen 判断这条告警还没被处理。
func (a CrisisAlert) IsOpen() bool { return a.Status == AlertStatusOpen }

// AlertDelivery 是一次投递尝试。
// TargetKey 是收件地址的 SHA-256（手机号或 webhook 端点），TargetMasked 才是给人看的那一行。
type AlertDelivery struct {
	ID           string    `json:"id"`
	AlertID      string    `json:"alertId"`
	Channel      string    `json:"channel"`
	TargetKey    string    `json:"targetKey"`
	TargetMasked string    `json:"targetMasked,omitempty"`
	Trigger      string    `json:"trigger"`
	Status       string    `json:"status"`
	Attempts     int       `json:"attempts"`
	LastError    string    `json:"lastError,omitempty"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

// Sent 判断这次投递成功了。
func (d AlertDelivery) Sent() bool { return d.Status == DeliverySent }

// AlertNotice 是要发出去的内容。它不含聊天原文，只含指针与用户自己写的那段求助话。
type AlertNotice struct {
	Event           string    `json:"event"`
	AlertID         string    `json:"alertId"`
	SessionID       string    `json:"sessionId"`
	Kind            string    `json:"kind"`
	Rule            string    `json:"rule,omitempty"`
	At              time.Time `json:"at"`
	ContactName     string    `json:"contactName,omitempty"`
	ContactRelation string    `json:"contactRelation,omitempty"`
	ContactPhone    string    `json:"contactPhone,omitempty"`
	Message         string    `json:"message,omitempty"`
}

// ToContact 判断这条通知是发给用户的联系人（而不是值班系统）。
func (n AlertNotice) ToContact() bool { return n.Event == EventContactNotify }

// SendResult 是一次发送的结果。Status 取 DeliverySent / DeliveryFailed / DeliverySkipped。
type SendResult struct {
	Status string
	Error  string
}

// Notifier 是告警通道。
//
// 为什么默认只做通用 webhook、不做短信/外呼：那需要服务商资质与实名通道，
// 写一个假实现比不写更糟——演示时"通知成功"、真实部署时没人收到。
// 配了 webhook 就是真发；没配就是 SKIPPED，后台看得见"没配通道"，不假装成功。
type Notifier interface {
	Channel() string
	Available() bool
	// TargetKey 是端点的摘要，用来判"同一条告警发往同一个端点"只投一次。
	TargetKey() string
	TargetMasked() string
	Send(ctx context.Context, notice AlertNotice) SendResult
}
