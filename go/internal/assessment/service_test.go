package assessment

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/socraticmind/psychd/internal/domain"
	"github.com/socraticmind/psychd/internal/storage"
)

func testInstrument() domain.Instrument {
	return domain.Instrument{
		Code: "demo", Version: "1", Locale: "zh-CN", Title: "示例量表", Source: "测试用，不可作临床依据",
		AnswerOptions: []domain.AnswerOption{
			{Code: "A0", Label: "完全不会", Ordinal: 0, Cues: []string{"完全没有"}},
			{Code: "A1", Label: "好几天", Ordinal: 1, Cues: []string{"好几天", "偶尔"}},
			{Code: "A2", Label: "一半以上", Ordinal: 2, Cues: []string{"一半"}},
			{Code: "A3", Label: "几乎每天", Ordinal: 3, Cues: []string{"几乎每天"}},
		},
		Items: []domain.Item{
			{LinkID: "q1", ItemCode: "1", Text: "提不起劲", Required: true, Scored: true},
			{LinkID: "q2", ItemCode: "2", Text: "想伤害自己", Required: true, Scored: true, Safety: "hold"},
		},
		Scoring: domain.Scoring{Type: "sum", TotalCode: "T"},
		Bands: []domain.Band{
			{Code: "minimal", Label: "无或极轻", Max: 2, Evidence: "示例出处 1"},
			{Code: "mild", Label: "轻度", Max: 4, Evidence: "示例出处 2"},
			{Code: "severe", Label: "重度", Max: 6, Evidence: "示例出处 3"},
		},
	}
}

func openTestStore(t *testing.T) *storage.Assessments {
	t.Helper()
	db, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("打开测试库失败：%v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return storage.NewAssessments(db)
}

func writeInstrument(t *testing.T, dir string, in domain.Instrument) {
	t.Helper()
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("序列化量表失败：%v", err)
	}
	name := filepath.Join(dir, in.Code+"-"+in.Version+".json")
	if err := os.WriteFile(name, raw, 0o644); err != nil {
		t.Fatalf("写量表配置失败：%v", err)
	}
}

// TestCatalogRequiresSignature 检验"签字是发布的门"这条约束。
// 关掉开发档预置签字时，没有人工签过的量表一份都不该入库。
func TestCatalogRequiresSignature(t *testing.T) {
	dir := t.TempDir()
	store := openTestStore(t)
	writeInstrument(t, dir, testInstrument())

	catalog := NewCatalog(dir, store, false)
	if published := catalog.Reload(); published != 0 {
		t.Fatalf("未签字的量表不该发布，实际发布了 %d 份", published)
	}
	if list := catalog.List(); len(list) != 0 {
		t.Fatalf("未签字却出现在已发布列表里：%v", list)
	}
	if _, err := catalog.Require("demo"); err == nil {
		t.Fatal("未发布时 Require 应报错")
	}

	if _, err := catalog.Review("demo", "1", domain.ReviewApprove, "审核员", "核对过题干与阈值"); err != nil {
		t.Fatalf("签字失败：%v", err)
	}
	if list := catalog.List(); len(list) != 1 {
		t.Fatalf("签字后应发布 1 份，实际 %d", len(list))
	}
	if _, err := catalog.Require("demo"); err != nil {
		t.Fatalf("发布后 Require 应可用：%v", err)
	}
}

func TestCatalogSeedApprovalPublishesForDev(t *testing.T) {
	dir := t.TempDir()
	store := openTestStore(t)
	writeInstrument(t, dir, testInstrument())

	catalog := NewCatalog(dir, store, true)
	if published := catalog.Reload(); published != 1 {
		t.Fatalf("开发档应预置签字并发布 1 份，实际 %d", published)
	}
	review, err := store.Review("demo", "1")
	if err != nil || review.OperatorName != seedOperator {
		t.Fatalf("预置签字应记 %s：%+v err=%v", seedOperator, review, err)
	}
}

func TestCatalogSkipsBrokenConfig(t *testing.T) {
	dir := t.TempDir()
	store := openTestStore(t)
	writeInstrument(t, dir, testInstrument())

	broken := testInstrument()
	broken.Bands = broken.Bands[:1] // 最后一档不覆盖满分
	writeInstrument(t, dir, domain.Instrument{
		Code: "broken", Version: "1", Locale: "zh-CN", Title: "坏配置", Source: "测试",
		AnswerOptions: broken.AnswerOptions, Items: broken.Items, Scoring: broken.Scoring, Bands: broken.Bands,
	})
	// 另写一个连 JSON 都不合法的文件：读不出来也不该拖垮启动。
	if err := os.WriteFile(filepath.Join(dir, "junk.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}

	catalog := NewCatalog(dir, store, true)
	if published := catalog.Reload(); published != 1 {
		t.Fatalf("只应发布那一份好配置，实际 %d", published)
	}
	list := catalog.List()
	if len(list) != 1 || list[0].Code != "demo" {
		t.Fatalf("已发布列表不对：%+v", list)
	}
}

func TestSaveDraftBumpsVersionAndStaysUnpublished(t *testing.T) {
	dir := t.TempDir()
	store := openTestStore(t)
	writeInstrument(t, dir, testInstrument())

	catalog := NewCatalog(dir, store, false)
	catalog.Reload()
	if _, err := catalog.Review("demo", "1", domain.ReviewApprove, "审核员", ""); err != nil {
		t.Fatal(err)
	}

	draft, err := catalog.DraftJSON("demo")
	if err != nil {
		t.Fatalf("读当前定义失败：%v", err)
	}
	cand, err := catalog.SaveDraft(draft, "运营")
	if err != nil {
		t.Fatalf("保存草稿失败：%v", err)
	}
	if cand.Version != "2" {
		t.Fatalf("版本号应由服务端算成 2，实际 %s", cand.Version)
	}
	if cand.Published {
		t.Fatal("草稿不该直接发布——发布仍需签字")
	}

	// 服务端不接受请求里自带的版本号：改版本等于覆盖在用定义。
	var tampered map[string]any
	_ = json.Unmarshal([]byte(draft), &tampered)
	tampered["version"] = "1"
	raw, _ := json.Marshal(tampered)
	cand2, err := catalog.SaveDraft(string(raw), "运营")
	if err != nil {
		t.Fatalf("保存失败：%v", err)
	}
	if cand2.Version != "3" {
		t.Fatalf("请求里的版本号应被忽略，实际 %s", cand2.Version)
	}
}

func TestSaveDraftRejectsInvalidConfig(t *testing.T) {
	dir := t.TempDir()
	store := openTestStore(t)
	catalog := NewCatalog(dir, store, false)
	catalog.Reload()

	bad := testInstrument()
	bad.Bands = bad.Bands[:1]
	raw, _ := json.Marshal(bad)
	if _, err := catalog.SaveDraft(string(raw), "运营"); err == nil {
		t.Fatal("不过校验的配置连草稿都不该留")
	}
	if _, err := catalog.SaveDraft("{", "运营"); err == nil {
		t.Fatal("坏 JSON 应被拒绝")
	}
}

// TestServiceFlow 走一遍"开一轮 → 逐题答 → 提交 → 读回"。
func TestServiceFlow(t *testing.T) {
	dir := t.TempDir()
	store := openTestStore(t)
	writeInstrument(t, dir, testInstrument())
	catalog := NewCatalog(dir, store, true)
	catalog.Reload()

	svc := NewService(store, catalog)
	opened, err := svc.Open("u-1", "", "demo", "")
	if err != nil {
		t.Fatalf("开一轮失败：%v", err)
	}
	if opened.Run.Purpose != domain.PurposeStandalone {
		t.Fatalf("缺省用途应为 standalone，实际 %s", opened.Run.Purpose)
	}

	if _, err := svc.Submit(opened.Run.ID, "u-1", ""); err == nil {
		t.Fatal("一题没答就提交应被拒绝")
	} else if !strings.Contains(err.Error(), "没有作答") {
		t.Fatalf("错误信息应说清缺几题：%v", err)
	}

	for _, item := range []struct {
		linkID  string
		ordinal int
	}{{"q1", 2}, {"q2", 0}} {
		if _, err := svc.Answer(opened.Run.ID, "u-1", "", item.linkID, item.ordinal, "", "", "manual"); err != nil {
			t.Fatalf("作答 %s 失败：%v", item.linkID, err)
		}
	}

	submitted, err := svc.Submit(opened.Run.ID, "u-1", "")
	if err != nil {
		t.Fatalf("提交失败：%v", err)
	}
	if submitted.Run.Status != domain.RunSubmitted || submitted.Run.TotalScore == nil || *submitted.Run.TotalScore != 2 {
		t.Fatalf("提交结果不对：%+v", submitted.Run)
	}
	if submitted.Run.BandCode != "minimal" {
		t.Fatalf("2 分应落在 minimal，实际 %s", submitted.Run.BandCode)
	}
	if submitted.Run.SafetyStatus != "" {
		t.Fatalf("安全条目答 0 不该触发：%s", submitted.Run.SafetyStatus)
	}

	if _, err := svc.Submit(opened.Run.ID, "u-1", ""); err == nil {
		t.Fatal("重复提交应冲突")
	}
	if _, err := svc.Get(opened.Run.ID, "u-2", ""); err == nil {
		t.Fatal("别人的施测应表现为不存在")
	}
}

func TestServiceSafetyHold(t *testing.T) {
	dir := t.TempDir()
	store := openTestStore(t)
	writeInstrument(t, dir, testInstrument())
	catalog := NewCatalog(dir, store, true)
	catalog.Reload()
	svc := NewService(store, catalog)

	opened, _ := svc.Open("u-1", "", "demo", "pre")
	_, _ = svc.Answer(opened.Run.ID, "u-1", "", "q1", 0, "", "", "manual")
	_, _ = svc.Answer(opened.Run.ID, "u-1", "", "q2", 1, "", "", "manual")
	submitted, err := svc.Submit(opened.Run.ID, "u-1", "")
	if err != nil {
		t.Fatalf("提交失败：%v", err)
	}
	if submitted.Run.SafetyStatus != domain.RunSafetyHold {
		t.Fatalf("第 2 题答 1 应触发安全状态，实际 %q", submitted.Run.SafetyStatus)
	}
	if submitted.Run.SafetyItem != "2" {
		t.Fatalf("应记下是哪一条：%q", submitted.Run.SafetyItem)
	}
}

func TestServiceConversationAnswerNeedsEvidence(t *testing.T) {
	dir := t.TempDir()
	store := openTestStore(t)
	writeInstrument(t, dir, testInstrument())
	catalog := NewCatalog(dir, store, true)
	catalog.Reload()
	svc := NewService(store, catalog)

	opened, _ := svc.Open("u-1", "", "demo", "")
	if _, err := svc.Answer(opened.Run.ID, "u-1", "", "q1", 1, "最近好几天都这样", "", domain.SourceConversation); err == nil {
		t.Fatal("对话式作答缺依据片段应被拒绝")
	}
	if _, err := svc.Answer(opened.Run.ID, "u-1", "", "q1", 1, "最近好几天都这样", "每天", domain.SourceConversation); err == nil {
		t.Fatal("依据片段必须出自原话")
	}
	if _, err := svc.Answer(opened.Run.ID, "u-1", "", "q1", 1, "最近好几天都这样", "好几天", domain.SourceConversation); err != nil {
		t.Fatalf("合法依据片段应通过：%v", err)
	}
}

func TestServiceInterpretDoesNotPersist(t *testing.T) {
	dir := t.TempDir()
	store := openTestStore(t)
	writeInstrument(t, dir, testInstrument())
	catalog := NewCatalog(dir, store, true)
	catalog.Reload()
	svc := NewService(store, catalog)

	opened, _ := svc.Open("u-1", "", "demo", "")
	out, err := svc.Interpret(opened.Run.ID, "u-1", "", "q1", "几乎每天")
	if err != nil || out.Ordinal != 3 {
		t.Fatalf("映射结果不对：%+v err=%v", out, err)
	}
	view, _ := svc.Get(opened.Run.ID, "u-1", "")
	if len(view.Answers) != 0 {
		t.Fatalf("解释不该写库：%+v", view.Answers)
	}
}
