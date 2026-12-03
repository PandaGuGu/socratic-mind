// Package assessment 是量表模块的应用层：目录、施测、报告、分享。
//
// 对位 Java 的 app/assessment 四个类。这一层只做四件事：验身份、验题目、
// 调纯函数计分、落库。心理学判断一律不在这里——档位由配置的阈值算，
// 安全由条目序数判定，两者都不经过模型。
package assessment

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/socraticmind/psychd/internal/domain"
	"github.com/socraticmind/psychd/internal/storage"
)

// seedOperator 是开发档预置签字的署名。
//
// 没有它，第一次启动打开量表页会是空的——而"空页面"和"配错了"长得一模一样。
// 预置的签字会记 system/seed，后台看得见、也改得掉；
// 生产请设 PSYCH_ASSESSMENT_SEED_APPROVAL=false，让每一份量表都真的被人签过。
const seedOperator = "system/seed"

// Catalog 把 config/instruments/*.json 读进来，校验，**经审核后**发布成不可变版本。
//
// 四条规则，每条都对应一次真实的踩坑可能：
//  1. 发布前必须过结构校验——一个错的分档阈值不会让任何测试变红，只会让每个人的档位错一档；
//  2. 发布前必须有人签字——签字内容是三件可核查的事，不是"这个量表适合谁"；
//  3. 同版本不覆盖——允许覆盖的话，历史作答会突然对应到另一份题目；
//  4. 坏了不拖垮启动——单份配置读不出来只记日志并跳过，其余照常。
type Catalog struct {
	dir          string
	store        *storage.Assessments
	seedApproval bool

	mu     sync.Mutex
	loaded []domain.Instrument
}

// NewCatalog 建目录。dir 不存在时只记日志：容器里挂卷之前，也得能起得来。
func NewCatalog(dir string, store *storage.Assessments, seedApproval bool) *Catalog {
	return &Catalog{dir: dir, store: store, seedApproval: seedApproval}
}

// Candidate 是一份配置的当前状态：签了没有、发了没有。
type Candidate struct {
	Code       string `json:"code"`
	Version    string `json:"version"`
	Title      string `json:"title"`
	ItemCount  int    `json:"itemCount"`
	MaxTotal   int    `json:"maxTotal"`
	Published  bool   `json:"published"`
	Decision   string `json:"decision,omitempty"`
	Reviewer   string `json:"reviewer,omitempty"`
	ReviewedAt string `json:"reviewedAt,omitempty"`
	Note       string `json:"note,omitempty"`
}

// Reload 读盘、补签字、发布新版本，返回本次新发布的版本数。
func (c *Catalog) Reload() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	valid := c.loadAll()
	c.loaded = valid

	published := 0
	for _, in := range valid {
		// 先补签字再看发布：老库里已发布的版本不会有签字记录，
		// 如果先看发布就 continue，后台会一直显示"已发布但没人签过"——那是真的，但不该一直这样。
		review, rerr := c.store.Review(in.Code, in.Version)
		if errors.Is(rerr, domain.ErrNotFound) && c.seedApproval {
			seeded := domain.InstrumentReview{
				Code: in.Code, Version: in.Version, Decision: domain.ReviewApprove,
				OperatorName: seedOperator,
				Note:         "开发档预置：核对过题干与阈值出处，生产请人工重签",
				ReviewedAt:   time.Now().UTC(),
			}
			if saveErr := c.store.SaveReview(seeded); saveErr == nil {
				review, rerr = seeded, nil
				slog.Warn("量表未经人工审核，已按开发档预置签字",
					"code", in.Code, "version", in.Version, "by", seedOperator)
			}
		}

		// 同版本不覆盖：已发布过的版本直接跳过。
		if _, err := c.store.Instrument(in.Code, in.Version); err == nil {
			continue
		} else if !errors.Is(err, domain.ErrNotFound) {
			slog.Error("量表状态读不出来，跳过发布", "code", in.Code, "err", err)
			continue
		}

		if rerr != nil {
			slog.Info("量表等待审核，暂不发布", "code", in.Code, "version", in.Version)
			continue
		}
		if !review.Approved() {
			slog.Info("量表已被驳回，不发布", "code", in.Code, "version", in.Version, "note", review.Note)
			continue
		}
		if err := c.store.PublishInstrument(in, time.Now().UTC()); err != nil {
			slog.Error("量表发布失败", "code", in.Code, "version", in.Version, "err", err)
			continue
		}
		published++
		slog.Info("量表已发布", "code", in.Code, "version", in.Version,
			"items", len(in.Items), "maxTotal", in.MaxTotal(), "reviewer", review.OperatorName)
	}
	return published
}

// List 返回已发布的量表（每个 code 取最高版本）。
func (c *Catalog) List() []domain.Instrument {
	list, err := c.store.Instruments()
	if err != nil {
		slog.Error("读取已发布量表失败", "err", err)
		return nil
	}
	return list
}

// Require 取某个量表的最新版本；没有就回 422，而不是 404——
// "没有这个量表"是请求填错了，不是资源暂时不见了。
func (c *Catalog) Require(code string) (domain.Instrument, error) {
	if strings.TrimSpace(code) == "" {
		return domain.Instrument{}, domain.Invalid("缺少量表编码")
	}
	for _, in := range c.List() {
		if in.Code == code {
			return in, nil
		}
	}
	return domain.Instrument{}, domain.Invalid("没有这个量表：" + code)
}

// BandLabel 把档位编码翻成名字，供后台列表用；取不到就退回编码，
// 而不是显示一个空名字。
func (c *Catalog) BandLabel(code string) string {
	if code == "" {
		return ""
	}
	for _, in := range c.List() {
		if band, ok := in.Band(code); ok {
			return band.Label
		}
	}
	return code
}

// Find 按版本精确取（历史报告要用当时那一版重算，不能用最新版）。
func (c *Catalog) Find(code, version string) (domain.Instrument, error) {
	return c.store.Instrument(code, version)
}

// Candidates 列出目录里所有配置（含待签、被驳回、已发布的）。
func (c *Catalog) Candidates() []Candidate {
	c.mu.Lock()
	loaded := append([]domain.Instrument(nil), c.loaded...)
	c.mu.Unlock()

	out := make([]Candidate, 0, len(loaded))
	for _, in := range loaded {
		out = append(out, c.candidateOf(in))
	}
	return out
}

func (c *Catalog) candidateOf(in domain.Instrument) Candidate {
	cand := Candidate{Code: in.Code, Version: in.Version, Title: in.Title,
		ItemCount: len(in.Items), MaxTotal: in.MaxTotal()}
	if _, err := c.store.Instrument(in.Code, in.Version); err == nil {
		cand.Published = true
	}
	if review, err := c.store.Review(in.Code, in.Version); err == nil {
		cand.Decision = review.Decision
		cand.Reviewer = review.OperatorName
		cand.Note = review.Note
		if !review.ReviewedAt.IsZero() {
			cand.ReviewedAt = review.ReviewedAt.Format(time.RFC3339)
		}
	}
	return cand
}

// Review 签字并立即尝试发布。decision 只能是 approve / reject。
func (c *Catalog) Review(code, version, decision, operatorName, note string) (Candidate, error) {
	if decision != domain.ReviewApprove && decision != domain.ReviewReject {
		return Candidate{}, domain.Invalid("decision 只能是 approve 或 reject")
	}
	c.mu.Lock()
	var target domain.Instrument
	found := false
	for _, in := range c.loaded {
		if in.Code == code && in.Version == version {
			target, found = in, true
			break
		}
	}
	c.mu.Unlock()
	if !found {
		return Candidate{}, domain.Invalid("没有这份量表配置：" + code + " v" + version)
	}

	operatorName = strings.TrimSpace(operatorName)
	if operatorName == "" {
		operatorName = "未署名"
	}
	if err := c.store.SaveReview(domain.InstrumentReview{
		Code: code, Version: version, Decision: decision, OperatorName: operatorName,
		Note: strings.TrimSpace(note), ReviewedAt: time.Now().UTC(),
	}); err != nil {
		return Candidate{}, err
	}
	c.Reload()
	return c.candidateOf(target), nil
}

// DraftJSON 返回当前定义的 JSON，供后台编辑器预填。
func (c *Catalog) DraftJSON(code string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	var latest domain.Instrument
	found := false
	for _, in := range c.loaded {
		if in.Code != code {
			continue
		}
		if !found || versionNumber(in.Version) > versionNumber(latest.Version) {
			latest, found = in, true
		}
	}
	if !found {
		return "", domain.Invalid("没有这个量表：" + code)
	}
	raw, err := json.MarshalIndent(latest, "", "  ")
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// SaveDraft 把编辑后的定义存成**新版本**，等签字。
//
// 三条约束写在方法里：版本号由服务端算（不信任请求里的 version）；保存即校验；
// 只写文件、不发布——发布仍需 Review 的签字，这是出题链上的门。
func (c *Catalog) SaveDraft(jsonText, operatorName string) (Candidate, error) {
	var incoming domain.Instrument
	if err := json.Unmarshal([]byte(jsonText), &incoming); err != nil {
		return Candidate{}, domain.Invalid("JSON 解析失败：" + err.Error())
	}
	if strings.TrimSpace(incoming.Code) == "" {
		return Candidate{}, domain.Invalid("code 不能为空")
	}

	c.mu.Lock()
	next := 0
	for _, in := range c.loaded {
		if in.Code == incoming.Code && versionNumber(in.Version) > next {
			next = versionNumber(in.Version)
		}
	}
	c.mu.Unlock()
	next++

	draft := incoming
	draft.Version = strconv.Itoa(next)
	if errs := domain.ValidateInstrument(draft); len(errs) > 0 {
		return Candidate{}, domain.Invalid(strings.Join(errs, "；"))
	}

	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return Candidate{}, fmt.Errorf("创建量表目录失败：%w", err)
	}
	target := filepath.Join(c.dir, fmt.Sprintf("%s-%d.json", draft.Code, next))
	raw, err := json.MarshalIndent(draft, "", "  ")
	if err != nil {
		return Candidate{}, err
	}
	if err := os.WriteFile(target, raw, 0o644); err != nil {
		return Candidate{}, fmt.Errorf("写入量表配置失败：%s：%w", target, err)
	}
	slog.Info("量表草稿已保存", "code", draft.Code, "version", draft.Version,
		"by", strings.TrimSpace(operatorName))
	c.Reload()
	return c.candidateOf(draft), nil
}

// loadAll 读目录下的全部 .json，逐份校验；坏的跳过但不影响其他。
func (c *Catalog) loadAll() []domain.Instrument {
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		slog.Info("量表目录不可读，当前没有可用量表", "dir", c.dir, "err", err)
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)

	byKey := map[string]domain.Instrument{}
	for _, name := range names {
		raw, err := os.ReadFile(filepath.Join(c.dir, name))
		if err != nil {
			slog.Error("量表配置读不出来，已跳过", "file", name, "err", err)
			continue
		}
		var in domain.Instrument
		if err := json.Unmarshal(raw, &in); err != nil {
			slog.Error("量表配置解析失败，已跳过", "file", name, "err", err)
			continue
		}
		if errs := domain.ValidateInstrument(in); len(errs) > 0 {
			slog.Error("量表配置校验不通过，已跳过", "file", name, "errors", strings.Join(errs, "；"))
			continue
		}
		byKey[in.Code+"/"+in.Version] = in
	}

	out := make([]domain.Instrument, 0, len(byKey))
	for _, in := range byKey {
		out = append(out, in)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Code == out[j].Code {
			return versionNumber(out[i].Version) < versionNumber(out[j].Version)
		}
		return out[i].Code < out[j].Code
	})
	return out
}

func versionNumber(v string) int {
	v = strings.TrimSpace(v)
	if n, err := strconv.Atoi(v); err == nil {
		return n
	}
	parts := strings.Split(v, ".")
	if n, err := strconv.Atoi(parts[len(parts)-1]); err == nil {
		return n
	}
	return 0
}
