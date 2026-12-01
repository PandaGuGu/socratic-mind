package rag

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/socraticmind/psychd/internal/text"
)

// NoopRerank 是不启用重排时的实现。混召回直接用，不额外判分。
type NoopRerank struct{}

func (NoopRerank) ModelID() string      { return "none" }
func (NoopRerank) Active() bool         { return false }
func (NoopRerank) BlendWithPrior() bool { return true }
func (NoopRerank) Score(string, []string) ([]float64, error) {
	return nil, nil
}

// LexicalRerank 用词法重合度重排。
//
// 为什么默认装它：34 条正式集上召回已经饱和，能改的只剩排序；
// 词法重排零延迟、可回归，先把管道跑通，等真模型上了再换 http 档。
type LexicalRerank struct{}

func (LexicalRerank) ModelID() string      { return "lexical" }
func (LexicalRerank) Active() bool         { return true }
func (LexicalRerank) BlendWithPrior() bool { return true }

func (LexicalRerank) Score(query string, passages []string) ([]float64, error) {
	out := make([]float64, len(passages))
	for i, p := range passages {
		out[i] = text.LexicalScore(query, "", p)
	}
	return out, nil
}

// FixtureRerank 读一份离线判好的分（id → 分数），不调模型。
// 用来在没有算力时把重排管道验证完；真模型上线后这份文件退化成回归基准。
type FixtureRerank struct {
	scores map[string]float64
	model  string
}

// NewFixtureRerank 读判分文件。文件不存在或格式不对时返回不启用的实例，
// 而不是让进程起不来——重排是增强项，不是启动前提。
func NewFixtureRerank(path string) *FixtureRerank {
	r := &FixtureRerank{scores: map[string]float64{}, model: "fixture"}
	raw, err := os.ReadFile(path)
	if err != nil {
		return r
	}
	var flat map[string]float64
	if err := json.Unmarshal(raw, &flat); err == nil {
		r.scores = flat
		return r
	}
	var wrapped struct {
		Scores map[string]float64 `json:"scores"`
	}
	if err := json.Unmarshal(raw, &wrapped); err == nil && wrapped.Scores != nil {
		r.scores = wrapped.Scores
	}
	return r
}

func (r *FixtureRerank) ModelID() string      { return r.model }
func (r *FixtureRerank) Active() bool         { return len(r.scores) > 0 }
func (r *FixtureRerank) BlendWithPrior() bool { return true }

// Score 按文本找分：判分文件的键是原文而不是块 id 时也能用。
func (r *FixtureRerank) Score(_ string, passages []string) ([]float64, error) {
	out := make([]float64, len(passages))
	for i, p := range passages {
		if s, ok := r.scores[p]; ok {
			out[i] = s
			continue
		}
		out[i] = -1 // 没判过，交给调用方按"未判断"处理
	}
	return out, nil
}

// HTTPRerank 调一个 cross-encoder 风格的服务。
type HTTPRerank struct {
	URL     string
	APIKey  string
	Model   string
	Timeout time.Duration
	client  *http.Client
}

// NewHTTPRerank 建远端重排器。
func NewHTTPRerank(url, apiKey, model string, timeout time.Duration) *HTTPRerank {
	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	return &HTTPRerank{URL: strings.TrimRight(url, "/"), APIKey: apiKey, Model: model,
		Timeout: timeout, client: &http.Client{Timeout: timeout}}
}

func (r *HTTPRerank) ModelID() string {
	if r.Model == "" {
		return "http"
	}
	return r.Model
}
func (r *HTTPRerank) Active() bool         { return strings.TrimSpace(r.URL) != "" }
func (r *HTTPRerank) BlendWithPrior() bool { return true }

type rerankPassage struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

func (r *HTTPRerank) Score(query string, passages []string) ([]float64, error) {
	if !r.Active() {
		return nil, nil
	}
	items := make([]rerankPassage, len(passages))
	for i, p := range passages {
		items[i] = rerankPassage{ID: fmt.Sprintf("%d", i), Text: p}
	}
	body, err := json.Marshal(map[string]any{"model": r.Model, "query": query, "passages": items})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, r.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if r.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+r.APIKey)
	}
	res, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return nil, fmt.Errorf("重排服务返回 %d", res.StatusCode)
	}
	var parsed struct {
		Scores []float64 `json:"scores"`
		Data   []struct {
			Score float64 `json:"score"`
		} `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&parsed); err != nil {
		return nil, err
	}
	if len(parsed.Scores) == len(passages) {
		return parsed.Scores, nil
	}
	if len(parsed.Data) == len(passages) {
		out := make([]float64, len(passages))
		for i, d := range parsed.Data {
			out[i] = d.Score
		}
		return out, nil
	}
	return nil, fmt.Errorf("重排返回的分数条数不符（期望 %d）", len(passages))
}
