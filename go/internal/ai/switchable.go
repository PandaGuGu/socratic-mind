package ai

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/socraticmind/psychd/internal/domain"
)

// SwitchableChat 让"后台改模型配置"立刻生效。
//
// Java 版是 SwitchableChatPort：保存后换掉内部适配器。这里同理——
// 每个请求按当前配置取一次适配器，换配置不需要重启进程。
// 换的是"这一次调用用谁"，不是"历史数据"：所以向量维度变化仍需重建索引，见 README。
type SwitchableChat struct {
	store  *ConfigStore
	suffix string
	// fallback 是配置里什么都没填时的兜底（桩模型）。
	fallback domain.ChatPort

	mu    sync.Mutex
	cache map[string]domain.ChatPort
}

// NewSwitchableChat 装配可切换的对话端口。
func NewSwitchableChat(store *ConfigStore, fallback domain.ChatPort, suffix string) *SwitchableChat {
	return &SwitchableChat{store: store, suffix: suffix, fallback: fallback,
		cache: map[string]domain.ChatPort{}}
}

// ModelID 返回当前生效模型的标识，供轨迹与桩判断使用。
func (s *SwitchableChat) ModelID() string { return s.active().ModelID() }

// Chat 转发给当前生效的适配器。
func (s *SwitchableChat) Chat(ctx context.Context, system, user, profile string) (string, error) {
	return s.active().Chat(ctx, system, user, profile)
}

func (s *SwitchableChat) active() domain.ChatPort {
	cfg := s.store.Current()
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
	// 没填地址或明确选了桩，就走兜底：不让"保存了一个空配置"把对话能力关掉。
	if base == "" || mode == "stub" {
		return s.fallback
	}
	if !strings.HasSuffix(base, "/chat/completions") {
		base += "/chat/completions"
	}
	key := base + "|" + cfg.ChatModel + "|" + cfg.APIKey
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.cache[key]; ok {
		return c
	}
	// 只缓存少量组合：改配置时旧客户端留在表里也无害，键里带着 BaseURL 与模型。
	if len(s.cache) > 8 {
		s.cache = map[string]domain.ChatPort{}
	}
	c := NewOpenAI(base, cfg.APIKey, orDefaultModel(cfg.ChatModel), 180*time.Second)
	c.SetSuffix(s.suffix)
	s.cache[key] = c
	return c
}

func orDefaultModel(model string) string {
	if strings.TrimSpace(model) == "" {
		return "qwen3-8b"
	}
	return model
}
