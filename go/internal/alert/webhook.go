// Package alert 是危机告警的编排与通道：什么时候告警、发给谁、发过没有、失败了怎么办。
package alert

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/socraticmind/psychd/internal/domain"
)

// Webhook 是一条通用告警通道：企业微信机器人、钉钉、自建告警网关都能接。
//
// 三条硬约束：
//  1. 不发聊天原文——payload 只有会话指针、规则、时间与用户自己写的那段求助话；
//  2. 默认不发完整手机号——webhook 是给值班系统看的，默认只带脱敏号；
//  3. 有签名——配了 token 就带 HMAC-SHA256，接收方可以确认"这条确实来自本系统"。
type Webhook struct {
	url          string
	token        string
	timeout      time.Duration
	phoneVisible bool
	client       *http.Client
}

// NewWebhook 建通道。url 为空表示"没配"：此时 Available() 为假，投递记为 SKIPPED，
// 而不是假装发成功——"演示时通知成功、真实部署时没人收到"是最坏的一种实现。
func NewWebhook(endpoint, token string, timeoutMs int, phoneVisible bool) *Webhook {
	d := time.Duration(timeoutMs) * time.Millisecond
	if d < 200*time.Millisecond {
		d = 200 * time.Millisecond
	}
	if d > 10*time.Second {
		d = 10 * time.Second
	}
	connect := d
	if connect > time.Second {
		connect = time.Second
	}
	return &Webhook{
		url: strings.TrimSpace(endpoint), token: token, timeout: d, phoneVisible: phoneVisible,
		client: &http.Client{Timeout: d},
	}
}

// Channel 是通道名，与投递记录的 channel 列一致。
func (w *Webhook) Channel() string { return "webhook" }

// Available 判断通道是否配置。
func (w *Webhook) Available() bool { return w.url != "" }

// TargetKey 是端点 URL 的 SHA-256：用摘要而不是明文，
// 既能让"同一条告警发往同一个端点"可判重，也避免库被读走时泄露机器人 key。
func (w *Webhook) TargetKey() string {
	if w.url == "" {
		return "none"
	}
	sum := sha256.Sum256([]byte(w.url))
	return hex.EncodeToString(sum[:])
}

// TargetMasked 只露出主机名。
func (w *Webhook) TargetMasked() string {
	if w.url == "" {
		return "未配置通道"
	}
	u, err := url.Parse(w.url)
	if err != nil || u.Host == "" {
		return "已配置端点"
	}
	return u.Host
}

// Send 发一次。HTTP 2xx 算成功，其余把状态码与响应体前 120 字带回去。
func (w *Webhook) Send(ctx context.Context, notice domain.AlertNotice) domain.SendResult {
	if !w.Available() {
		return domain.SendResult{Status: domain.DeliverySkipped, Error: "未配置告警通道（PSYCH_ALERT_WEBHOOK_URL）"}
	}
	body, err := json.Marshal(w.payload(notice))
	if err != nil {
		return domain.SendResult{Status: domain.DeliveryFailed, Error: "payload 序列化失败：" + err.Error()}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.url, bytes.NewReader(body))
	if err != nil {
		return domain.SendResult{Status: domain.DeliveryFailed, Error: "端点地址无效：" + err.Error()}
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	if w.token != "" {
		req.Header.Set("X-Psych-Signature", "sha256="+w.hmac(body))
	}

	res, err := w.client.Do(req)
	if err != nil {
		slog.Warn("告警投递失败", "channel", w.Channel(), "alert", notice.AlertID, "err", err)
		return domain.SendResult{Status: domain.DeliveryFailed, Error: shorten(err.Error())}
	}
	defer res.Body.Close()
	if res.StatusCode/100 == 2 {
		return domain.SendResult{Status: domain.DeliverySent}
	}
	return domain.SendResult{Status: domain.DeliveryFailed,
		Error: "HTTP " + strconv.Itoa(res.StatusCode) + "：" + shorten(res.Status)}
}

func (w *Webhook) payload(n domain.AlertNotice) map[string]any {
	body := map[string]any{
		"source":    "socratic-mind",
		"event":     n.Event,
		"alertId":   n.AlertID,
		"sessionId": n.SessionID,
		"kind":      n.Kind,
		"rule":      n.Rule,
		"at":        n.At.Format(time.RFC3339),
	}
	if n.ToContact() {
		phone := maskPhone(n.ContactPhone)
		if w.phoneVisible {
			phone = n.ContactPhone
		}
		body["contact"] = map[string]any{
			"name":     n.ContactName,
			"relation": n.ContactRelation,
			"phone":    phone,
		}
		body["message"] = n.Message
	}
	return body
}

func (w *Webhook) hmac(body []byte) string {
	mac := hmac.New(sha256.New, []byte(w.token))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

// MaskPhone 与前端一致的脱敏：前 3 后 2，中间固定四个星号。
func MaskPhone(phone string) string { return maskPhone(phone) }

func maskPhone(phone string) string {
	r := []rune(phone)
	if len(r) < 7 {
		return phone
	}
	return string(r[:3]) + "****" + string(r[len(r)-2:])
}

func shorten(text string) string {
	t := strings.Join(strings.Fields(text), " ")
	if len([]rune(t)) <= 120 {
		return t
	}
	return string([]rune(t)[:120]) + "…"
}
