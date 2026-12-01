package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/socraticmind/psychd/internal/text"
)

// HashEmbedding 是零依赖的哈希向量桩：把词哈希到固定维度，归一化后输出。
//
// 它不是语义向量，只保证"同一段话得到同一个向量、字面相近的段落离得近"。
// 用途是让整条管道（切分、入库、召回、重排、引用校验）在断网时也能跑通、能回归。
type HashEmbedding struct {
	dim   int
	model string
}

// NewHashEmbedding 建一个 256 维的桩向量器，与 Java 版默认维度一致。
func NewHashEmbedding(dim int) *HashEmbedding {
	if dim <= 0 {
		dim = 256
	}
	return &HashEmbedding{dim: dim, model: "stub-hash-256"}
}

func (h *HashEmbedding) Dimension() int  { return h.dim }
func (h *HashEmbedding) ModelID() string { return h.model }

// Embed 用词袋哈希：二字组命中一次加一，最后做 L2 归一化。
func (h *HashEmbedding) Embed(_ context.Context, input string) ([]float32, error) {
	vec := make([]float64, h.dim)
	for _, token := range text.Tokens(input) {
		f := fnv.New32a()
		_, _ = f.Write([]byte(token))
		idx := int(f.Sum32() % uint32(h.dim))
		vec[idx] += 1
	}
	var norm float64
	for _, v := range vec {
		norm += v * v
	}
	out := make([]float32, h.dim)
	if norm == 0 {
		return out, nil
	}
	norm = math.Sqrt(norm)
	for i, v := range vec {
		out[i] = float32(v / norm)
	}
	return out, nil
}

// HTTPEmbedding 走 OpenAI 兼容的 /embeddings 端点。
type HTTPEmbedding struct {
	endpoint string
	key      string
	model    string
	dim      int
	client   *http.Client
}

// NewHTTPEmbedding 建远端向量器。dim 必须与模型实际输出一致，否则库里的列宽会对不上。
func NewHTTPEmbedding(endpoint, key, model string, dim int, timeout time.Duration) *HTTPEmbedding {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	return &HTTPEmbedding{endpoint: strings.TrimRight(endpoint, "/"), key: key,
		model: model, dim: dim, client: &http.Client{Timeout: timeout}}
}

func (h *HTTPEmbedding) Dimension() int  { return h.dim }
func (h *HTTPEmbedding) ModelID() string { return h.model }

func (h *HTTPEmbedding) Embed(ctx context.Context, input string) ([]float32, error) {
	body, err := json.Marshal(map[string]any{"model": h.model, "input": input})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if h.key != "" {
		req.Header.Set("Authorization", "Bearer "+h.key)
	}
	res, err := h.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("调用向量模型失败：%w", err)
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return nil, fmt.Errorf("向量模型返回 %d", res.StatusCode)
	}
	var parsed struct {
		Data []struct {
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&parsed); err != nil {
		return nil, err
	}
	if len(parsed.Data) == 0 {
		return nil, fmt.Errorf("向量模型没有返回结果")
	}
	vec := parsed.Data[0].Embedding
	if h.dim > 0 && len(vec) != h.dim {
		return nil, fmt.Errorf("向量维度不符：模型给 %d，配置是 %d", len(vec), h.dim)
	}
	return vec, nil
}
