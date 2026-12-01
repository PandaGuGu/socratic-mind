package runtime

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/socraticmind/psychd/internal/config"
)

// CanvasMeta 是一块画布的元信息。
// publishedVersion/draftVersion 分开报：页面要显示"草稿 v11、线上还是 v10"。
type CanvasMeta struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Description      string `json:"description,omitempty"`
	CreatedAt        string `json:"createdAt,omitempty"`
	UpdatedAt        string `json:"updatedAt,omitempty"`
	PublishedVersion int    `json:"publishedVersion"`
	DraftVersion     int    `json:"draftVersion"`
	Active           bool   `json:"active"`
}

// Canvases 列出全部画布（含版本号）。读不到文件时版本记 0，页面据此提示"还没落盘"。
func (s *Store) Canvases() []CanvasMeta {
	idx := s.Index()
	out := make([]CanvasMeta, 0, len(idx.Canvases))
	for _, c := range idx.Canvases {
		meta := CanvasMeta{ID: c.ID, Name: c.Name, Description: c.Description,
			CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt, Active: c.ID == idx.ActiveID}
		if def, err := s.loadFlow(c.ID, "published"); err == nil {
			meta.PublishedVersion = def.Version
		}
		if def, err := s.loadFlow(c.ID, "draft"); err == nil {
			meta.DraftVersion = def.Version
		}
		out = append(out, meta)
	}
	return out
}

// CanvasMetaOf 取单块画布。
func (s *Store) CanvasMetaOf(id string) (CanvasMeta, error) {
	for _, c := range s.Canvases() {
		if c.ID == id {
			return c, nil
		}
	}
	return CanvasMeta{}, fmt.Errorf("没有这张画布：%s", id)
}

// DraftOf 读指定画布的草稿；没有草稿时退回发布版。
func (s *Store) DraftOf(id string) (config.Definition, error) {
	if def, err := s.loadFlow(id, "draft"); err == nil {
		return def, nil
	}
	return s.loadFlow(id, "published")
}

// PublishedOf 读指定画布的发布版。
func (s *Store) PublishedOf(id string) (config.Definition, error) {
	return s.loadFlow(id, "published")
}

// SaveDraftFor 保存指定画布的草稿。页面按 canvasId 提交，不能想当然用"当前生效"那块。
func (s *Store) SaveDraftFor(id string, def config.Definition, actor string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if errs := ValidateFlow(def); len(errs) > 0 {
		return fmt.Errorf("%s", joinErrs(errs))
	}
	if _, err := s.CanvasMetaOf(id); err != nil {
		return err
	}
	def.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	def.UpdatedBy = actorOr(actor)
	return s.writeJSONLocked(filepath.Join("flows", id, "draft.json"), def)
}

// PublishCanvas 发布指定画布：草稿 → 发布版，版本号 = 旧发布版 + 1。
func (s *Store) PublishCanvas(id, actor string) (config.Definition, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.CanvasMetaOf(id); err != nil {
		return config.Definition{}, err
	}
	draft, err := s.loadFlow(id, "draft")
	if err != nil {
		return config.Definition{}, err
	}
	if errs := ValidateFlow(draft); len(errs) > 0 {
		return config.Definition{}, fmt.Errorf("%s", joinErrs(errs))
	}
	cur, _ := s.loadFlow(id, "published")
	draft.Version = cur.Version + 1
	draft.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	draft.UpdatedBy = actorOr(actor)
	if err := s.writeJSONLocked(filepath.Join("flows", id, "published.json"), draft); err != nil {
		return config.Definition{}, err
	}
	s.snapshotFlowLocked(id, draft.Version)
	return draft, nil
}

// SetCanvasMeta 改名字与描述。两者都可空：只改一个时另一个保持原值。
func (s *Store) SetCanvasMeta(id, name, description string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.Index()
	for i := range idx.Canvases {
		if idx.Canvases[i].ID != id {
			continue
		}
		if name != "" {
			idx.Canvases[i].Name = name
		}
		idx.Canvases[i].Description = description
		idx.Canvases[i].UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		return s.writeJSONLocked("flows/index.json", idx)
	}
	return fmt.Errorf("画布不存在：%s", id)
}

// CloneCanvas 从另一块画布复制一份（页面"另存为"用）。
func (s *Store) CloneCanvas(name, description, copyFrom string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.Index()
	if copyFrom == "" {
		copyFrom = idx.ActiveID
	}
	base, err := s.loadFlow(copyFrom, "published")
	if err != nil {
		base, err = s.loadFlow(copyFrom, "draft")
	}
	if err != nil {
		return "", err
	}
	id := "cv-" + fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000)
	now := time.Now().UTC().Format(time.RFC3339)
	if err := s.writeJSONLocked(filepath.Join("flows", id, "published.json"), base); err != nil {
		return "", err
	}
	if err := s.writeJSONLocked(filepath.Join("flows", id, "draft.json"), base); err != nil {
		return "", err
	}
	idx.Canvases = append(idx.Canvases, struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
		CreatedAt   string `json:"createdAt,omitempty"`
		UpdatedAt   string `json:"updatedAt,omitempty"`
	}{ID: id, Name: orDefault(name, "新画布"), Description: description, CreatedAt: now, UpdatedAt: now})
	return id, s.writeJSONLocked("flows/index.json", idx)
}

// snapshotFlowLocked 给指定画布留一份发布历史。
func (s *Store) snapshotFlowLocked(id string, version int) {
	if s.histDir == "" || version <= 0 {
		return
	}
	dir := filepath.Join(s.histDir, "flow")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	if raw, err := os.ReadFile(filepath.Join(s.dir, "flows", id, "published.json")); err == nil {
		_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("v%d.json", version)), raw, 0o644)
	}
}

func joinErrs(errs []string) string {
	out := ""
	for i, e := range errs {
		if i > 0 {
			out += "；"
		}
		out += e
	}
	return out
}

// RuntimePath 返回配置文件路径（页面要显示"写到哪儿了"）。
func (s *Store) RuntimePath(name string) string { return s.path(name) }

// HistoryEntries 把历史版本号翻成页面要的 {version, updatedAt, updatedBy}。
//
// 只给版本号数字是没用的：回滚列表要显示"什么时候、谁改的"，
// 否则运维面对一排 v3/v2/v1 根本不知道要回到哪一版。
func (s *Store) HistoryEntries(kind string) []map[string]any {
	versions := s.History(kind)
	out := make([]map[string]any, 0, len(versions))
	for i, v := range versions {
		if i >= 50 {
			break
		}
		entry := map[string]any{"version": v}
		if raw, err := s.Snapshot(kind, v); err == nil {
			var probe struct {
				Version   int    `json:"version"`
				UpdatedAt string `json:"updatedAt"`
				UpdatedBy string `json:"updatedBy"`
			}
			if json.Unmarshal(raw, &probe) == nil {
				entry["updatedAt"] = probe.UpdatedAt
				entry["updatedBy"] = probe.UpdatedBy
				if probe.Version > 0 {
					entry["version"] = probe.Version
				}
			}
		}
		out = append(out, entry)
	}
	return out
}

// SaveMessagesFor 只改指定画布的系统话术，不碰节点与分支。
func (s *Store) SaveMessagesFor(id string, messages map[string]string, actor string) (config.Definition, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.CanvasMetaOf(id); err != nil {
		return config.Definition{}, err
	}
	cur, err := s.loadFlow(id, "published")
	if err != nil {
		cur, err = s.loadFlow(id, "draft")
	}
	if err != nil {
		return config.Definition{}, err
	}
	merged := map[string]string{}
	for k, v := range cur.Messages {
		merged[k] = v
	}
	for k, v := range messages {
		merged[k] = v
	}
	cur.Messages = merged
	cur.Version++
	cur.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	cur.UpdatedBy = actorOr(actor)
	if errs := ValidateFlow(cur); len(errs) > 0 {
		return config.Definition{}, fmt.Errorf("%s", joinErrs(errs))
	}
	if err := s.writeJSONLocked(filepath.Join("flows", id, "published.json"), cur); err != nil {
		return config.Definition{}, err
	}
	if err := s.writeJSONLocked(filepath.Join("flows", id, "draft.json"), cur); err != nil {
		return config.Definition{}, err
	}
	s.snapshotFlowLocked(id, cur.Version)
	return cur, nil
}
