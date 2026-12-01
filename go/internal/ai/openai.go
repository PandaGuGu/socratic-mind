// Package ai 是模型适配层：把"哪个模型"关在这里，流程层只认 domain.ChatPort。
// 对位 Java 的 psych-infrastructure/ai。
package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// OpenAI 是 OpenAI 兼容协议的客户端。
//
// 用同一个适配器可以接 Ollama（/v1）、vLLM、DeepSeek、通义……只要能说这套请求体。
// 关键点是它只实现 ChatPort 一个方法：换模型不该牵动状态机。
type OpenAI struct {
	endpoint string
	key      string
	model    string
	http     *http.Client
	// suffix 追加到用户消息末尾。用来关掉"思考模式"——
	// qwen3 这类模型在思考模式下只回 reasoning、不回 content，接口 200 但正文是空的。
	suffix string
}

// NewOpenAI 建一个客户端。endpoint 形如 http://localhost:11434/v1/chat/completions。
func NewOpenAI(endpoint, key, model string, timeout time.Duration) *OpenAI {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	return &OpenAI{
		endpoint: strings.TrimRight(endpoint, "/"),
		key:      key,
		model:    model,
		http:     &http.Client{Timeout: timeout},
	}
}

type chatRequest struct {
	Model       string        `json:"model"`
	Messages    []chatMessage `json:"messages"`
	Temperature float64       `json:"temperature"`
	MaxTokens   int           `json:"max_tokens,omitempty"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatResponse struct {
	Choices []struct {
		Message chatMessage `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// SetSuffix 设置追加在用户消息末尾的提示词（例如 " /no_think"）。
func (c *OpenAI) SetSuffix(suffix string) { c.suffix = suffix }

// ModelID 返回当前模型名。
func (c *OpenAI) ModelID() string { return c.model }

// Chat 实现 domain.ChatPort。profile 只用于日志与后续按策略选模型，这里不参与请求体。
func (c *OpenAI) Chat(ctx context.Context, system, user, profile string) (string, error) {
	// qwen3 默认开"思考模式"：只回 reasoning、content 为空。
	// 后台配置页没有"后缀"这一项，所以对这种模型自动补上软开关，避免切过去就只会兜底。
	suffix := c.suffix
	if suffix == "" && strings.HasPrefix(strings.ToLower(c.model), "qwen3") {
		suffix = " /no_think"
	}
	body := chatRequest{
		Model: c.model,
		Messages: []chatMessage{
			{Role: "system", Content: system},
			{Role: "user", Content: user},
		},
		// 低温度：这个产品要的是"更接近事实的说法"，不是文采。
		Temperature: 0.3,
		MaxTokens:   800,
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.key != "" {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}

	res, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("调用模型失败：%w", err)
	}
	defer res.Body.Close()

	if res.StatusCode/100 != 2 {
		return "", fmt.Errorf("模型返回 %d", res.StatusCode)
	}
	var parsed chatResponse
	if err := json.NewDecoder(res.Body).Decode(&parsed); err != nil {
		return "", fmt.Errorf("解析模型响应失败：%w", err)
	}
	if parsed.Error != nil {
		return "", fmt.Errorf("模型报错：%s", parsed.Error.Message)
	}
	if len(parsed.Choices) == 0 {
		return "", fmt.Errorf("模型没有返回内容")
	}
	return parsed.Choices[0].Message.Content, nil
}
