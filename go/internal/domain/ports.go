package domain

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound 统一"不存在"语义：不属于你的会话也走这里，避免把"这个 id 存在"变成可探测的信息。
var ErrNotFound = errors.New("会话不存在")

// ErrModelDisabled 表示没有接入模型。流程必须把它当作"用模板兜底"，而不是故障。
var ErrModelDisabled = errors.New("模型未启用")

// SessionStore 是会话状态的持久化端口。
//
// 和 Java 版一样按"归属"拆查询：设备令牌只认 UserID，账号令牌只认 AccountID。
// 两条路不叠加——否则同一个浏览器换个账号登录就能读到上一个账号的会话。
type SessionStore interface {
	Find(id string) (*Session, error)
	Save(s *Session) error

	// List 返回某一归属下的 CBT 会话（不含门外），按创建时间倒序。
	// accountID 为空表示"设备视图"。
	List(userID, accountID string) ([]*Session, error)

	// ListPage 是游标分页：offset 在"一边翻一边新开一轮"时会重复或漏条。
	ListPage(userID, accountID string, before time.Time, beforeID string, limit int) ([]*Session, error)

	// ListFree 列出"门外"的几段对话，按最近更新倒序。
	// 单独一个方法而不是在 List 上开参数：门外的读法（标题取第一句、预览取最后一句）
	// 与屋里完全不同，混在一个返回值里会让调用方每次都再筛一遍。
	ListFree(userID, accountID string, limit int) ([]*Session, error)

	// ListAll 是后台视图：跨用户列出全部会话（含门外），只给内部接口用。
	ListAll(limit int) ([]*Session, error)

	// FindOpenFree 找门外那一段还开着的对话。
	FindOpenFree(userID, accountID string) (*Session, error)

	// CountClaimable 数这台设备上还没被账号认领的会话。
	CountClaimable(userID string) (int, error)
	// Claim 登录时把本机未认领的会话挂到账号下，返回条数。
	Claim(userID, accountID string) (int, error)
	// ReleaseAccount 注销账号时把会话还给设备：账号可以消失，记录不必随之消失。
	ReleaseAccount(accountID string) (int, error)

	Close() error
}

// ChatPort 是模型端口。桩、Ollama、OpenAI 兼容服务都实现它，流程层不关心是哪一个。
type ChatPort interface {
	Chat(ctx context.Context, system, user, profile string) (string, error)
	// ModelID 用来区分桩与真模型：门外对话与证据充分性都按它分流。
	ModelID() string
}

// EmbeddingPort 是向量端口。
//
// 一次只处理一段文本：入库是逐块调用，检索只嵌入一次查询。
// 批量接口等真接了远端模型再加（批处理省的是网络往返，不是本地计算）。
type EmbeddingPort interface {
	Embed(ctx context.Context, text string) ([]float32, error)
	Dimension() int
	ModelID() string
}

// RateLimiter 是限流端口。单体用内存固定窗口，多实例换成 SQLite/Redis 实现即可。
type RateLimiter interface {
	Allow(key string, limit int, window time.Duration) bool
}
