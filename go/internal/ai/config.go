package ai

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// RuntimeConfig 是后台「模型」页保存的接入配置。
// apiKey 只落文件、不回显；view 里用 apiKeySet 表示"存过没有"。
type RuntimeConfig struct {
	Mode           string `json:"mode,omitempty"` // local | http | stub
	Provider       string `json:"provider,omitempty"`
	BaseURL        string `json:"baseUrl,omitempty"`
	ChatModel      string `json:"chatModel,omitempty"`
	EmbeddingModel string `json:"embeddingModel,omitempty"`
	Dimension      int    `json:"dimension,omitempty"`
	APIKey         string `json:"apiKey,omitempty"`
	RerankModel    string `json:"rerankModel,omitempty"`
	UpdatedAt      string `json:"updatedAt,omitempty"`
	UpdatedBy      string `json:"updatedBy,omitempty"`
}

// View 是给页面看的配置：密钥只报"有没有"，不回显。
type View struct {
	Mode           string `json:"mode"`
	Provider       string `json:"provider"`
	BaseURL        string `json:"baseUrl"`
	ChatModel      string `json:"chatModel"`
	EmbeddingModel string `json:"embeddingModel"`
	Dimension      int    `json:"dimension"`
	APIKeySet      bool   `json:"apiKeySet"`
	ModelID        string `json:"modelId"`
	RerankModel    string `json:"rerankModel,omitempty"`
	UpdatedAt      string `json:"updatedAt,omitempty"`
	UpdatedBy      string `json:"updatedBy,omitempty"`
}

// TestResult 是一次连通性探测的结果。
type TestResult struct {
	OK        bool   `json:"ok"`
	Message   string `json:"message"`
	Model     string `json:"model,omitempty"`
	LatencyMs int64  `json:"latencyMs"`
}

// LocalStatus 是本机模型端口的状态。
type LocalStatus struct {
	BaseURL string   `json:"baseUrl"`
	Online  bool     `json:"online"`
	Models  []string `json:"models,omitempty"`
	Error   string   `json:"error,omitempty"`
}

// ConfigStore 把接入配置落在一个 JSON 文件里。密钥不进数据库，只在这个文件里。
type ConfigStore struct {
	mu   sync.Mutex
	path string
	cur  RuntimeConfig
}

// NewConfigStore 读配置；文件不存在就用进程启动时的环境变量当默认值。
func NewConfigStore(path string, fallback RuntimeConfig) *ConfigStore {
	s := &ConfigStore{path: path, cur: fallback}
	if raw, err := os.ReadFile(path); err == nil {
		var v RuntimeConfig
		if json.Unmarshal(raw, &v) == nil {
			if v.APIKey == "" {
				v.APIKey = fallback.APIKey
			}
			s.cur = v
		}
	}
	return s
}

// Current 返回当前配置。
func (s *ConfigStore) Current() RuntimeConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cur
}

// View 返回脱敏后的配置。
func (s *ConfigStore) View() View { return viewOf(s.Current()) }

// Save 写入配置并返回脱敏视图。
func (s *ConfigStore) Save(in RuntimeConfig, actor string) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	in.APIKey = strings.TrimSpace(in.APIKey)
	if in.APIKey == "" {
		in.APIKey = s.cur.APIKey // 留空表示"不改"
	}
	in.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	in.UpdatedBy = actor
	if dir := filepath.Dir(s.path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return View{}, err
		}
	}
	raw, err := json.MarshalIndent(in, "", "  ")
	if err != nil {
		return View{}, err
	}
	if err := os.WriteFile(s.path, raw, 0o600); err != nil {
		return View{}, err
	}
	s.cur = in
	return viewOf(in), nil
}

// viewOf 把配置脱敏成页面视图。
func viewOf(c RuntimeConfig) View {
	mode := c.Mode
	if mode == "" {
		mode = "stub"
	}
	model := c.ChatModel
	if model == "" {
		model = "stub"
	}
	return View{Mode: mode, Provider: c.Provider, BaseURL: c.BaseURL, ChatModel: c.ChatModel,
		EmbeddingModel: c.EmbeddingModel, Dimension: c.Dimension, APIKeySet: c.APIKey != "",
		ModelID: model, RerankModel: c.RerankModel, UpdatedAt: c.UpdatedAt, UpdatedBy: c.UpdatedBy}
}

// Test 探测一次模型端点。只打 /models，不真的生成——测试按钮不该花掉一次推理。
func (s *ConfigStore) Test(in *RuntimeConfig) TestResult {
	cfg := s.Current()
	if in != nil {
		merged := *in
		if merged.APIKey == "" {
			merged.APIKey = cfg.APIKey
		}
		cfg = merged
	}
	if strings.TrimSpace(cfg.BaseURL) == "" {
		return TestResult{OK: false, Message: "还没有填写 Base URL"}
	}
	start := time.Now()
	models, err := listModels(cfg.BaseURL, cfg.APIKey, 5*time.Second)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return TestResult{OK: false, Message: err.Error(), LatencyMs: latency}
	}
	return TestResult{OK: true, Message: "连上了，可用模型 " + fmt.Sprint(len(models)) + " 个",
		Model: cfg.ChatModel, LatencyMs: latency}
}

// LocalStatus 查本机 Ollama 是否在线。
func (s *ConfigStore) LocalStatus(baseURL string) LocalStatus {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = "http://localhost:11434/v1"
	}
	models, err := listModels(baseURL, "", 3*time.Second)
	if err != nil {
		return LocalStatus{BaseURL: baseURL, Online: false, Error: err.Error()}
	}
	return LocalStatus{BaseURL: baseURL, Online: true, Models: models}
}

// LocalStart 在 Go 版里不代启进程：拉起别的程序属于部署动作，不该藏在静态页面的按钮后面。
func (s *ConfigStore) LocalStart(baseURL string) LocalStatus {
	status := s.LocalStatus(baseURL)
	if status.Online {
		return status
	}
	status.Error = "Go 版不代启本机模型；请先运行 ollama serve（或把服务地址填到 Base URL）"
	return status
}

func listModels(baseURL, key string, timeout time.Duration) ([]string, error) {
	url := strings.TrimRight(baseURL, "/")
	if !strings.HasSuffix(url, "/v1") && !strings.Contains(url, "/v1/") {
		url += "/v1"
	}
	url += "/models"
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	client := &http.Client{Timeout: timeout}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return nil, fmt.Errorf("端点返回 %d", res.StatusCode)
	}
	var parsed struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&parsed); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(parsed.Data))
	for _, d := range parsed.Data {
		if d.ID != "" {
			out = append(out, d.ID)
		}
	}
	return out, nil
}
