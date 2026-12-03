package assessment

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"log/slog"
	"strings"
	"time"

	"github.com/socraticmind/psychd/internal/domain"
	"github.com/socraticmind/psychd/internal/storage"
)

const (
	shareTokenBytes = 24
	defaultTTLHours = 24
	maxTTLHours     = 24 * 7
)

// Shares 是量表报告的一次性分享：把"这一次施测"交给某一个人看。
//
// 规则与对话分享完全一致，不因为对象变了就放宽：
// 明文 token 只返回一次、库里只有 SHA-256、只能看一次、本人可撤回、最长 7 天。
// 不能撤回的分享等于永久公开——所以 Revoke 是必需的，不是"以后再说"的功能。
type Shares struct {
	store *storage.AssessmentShares
}

// NewShares 装配分享服务。
func NewShares(store *storage.AssessmentShares) *Shares { return &Shares{store: store} }

// Created 是一次签发的结果。Token 只在这里出现一次。
type Created struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// Opened 是一次成功打开。
type Opened struct {
	RunID     string
	ExpiresAt time.Time
}

// Create 生成链接。ttlHours 超出范围时夹紧到 1–168 小时，而不是报错——
// 用户点"生成"时不该因为一个可选参数被挡回来。
func (s *Shares) Create(runID, ownerUserID string, ttlHours *int) (Created, error) {
	hours := defaultTTLHours
	if ttlHours != nil {
		hours = *ttlHours
	}
	if hours < 1 {
		hours = 1
	}
	if hours > maxTTLHours {
		hours = maxTTLHours
	}
	now := time.Now().UTC()
	expires := now.Add(time.Duration(hours) * time.Hour)

	buf := make([]byte, shareTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return Created{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(buf)

	if err := s.store.Save(domain.AssessmentShareLink{
		TokenHash: hashToken(token), RunID: runID, OwnerUserID: ownerUserID,
		CreatedAt: now, ExpiresAt: expires,
	}); err != nil {
		return Created{}, err
	}
	slog.Info("生成量表报告分享链接", "run", runID, "hours", hours)
	return Created{Token: token, ExpiresAt: expires}, nil
}

// Open 打开一次：成功即占用；已用、过期、撤回都回 false，不区分具体原因。
func (s *Shares) Open(token string) (Opened, bool) {
	if strings.TrimSpace(token) == "" {
		return Opened{}, false
	}
	hash := hashToken(token)
	link, err := s.store.Find(hash)
	if err != nil {
		return Opened{}, false
	}
	now := time.Now().UTC()
	if !link.Usable(now) {
		return Opened{}, false
	}
	ok, err := s.store.MarkUsed(hash, now)
	if err != nil || !ok {
		return Opened{}, false
	}
	return Opened{RunID: link.RunID, ExpiresAt: link.ExpiresAt}, true
}

// Revoke 撤回这一轮的所有未使用链接。
func (s *Shares) Revoke(runID, ownerUserID string) (int, error) {
	return s.store.RevokeByRun(runID, ownerUserID, time.Now().UTC())
}

// hashToken 与会话分享同一算法：SHA-256 十六进制，
// 库被读走也拿不到能直接打开的链接。
func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
