package agent

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/socraticmind/psychd/internal/config"
	"github.com/socraticmind/psychd/internal/domain"
	"github.com/socraticmind/psychd/internal/session"
)

// newTestFlow 用仓库里那份真实配置装配流程——测试跑的是运营真正会加载的文件，
// 而不是一份"看起来像"的假数据。配置被改坏时，这里会先红。
func newTestFlow(t *testing.T) *Flow {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "java", "config")
	cfg, err := config.NewProvider(dir)
	if err != nil {
		t.Skipf("跳过：读不到 config 目录（%v）", err)
	}
	flow, err := NewFlow(session.NewMemory(), nil, cfg, nil)
	if err != nil {
		t.Fatalf("装配流程失败：%v", err)
	}
	return flow
}

func mustStart(t *testing.T, f *Flow) *Result {
	t.Helper()
	res, err := f.Start(context.Background(), "u-test", "")
	if err != nil {
		t.Fatalf("开始一轮失败：%v", err)
	}
	return res
}

func mustSay(t *testing.T, f *Flow, id, msg string) *Result {
	t.Helper()
	res, err := f.Handle(context.Background(), id, msg, "")
	if err != nil {
		t.Fatalf("推进失败：%v", err)
	}
	return res
}

// 走完一轮：情境 → 想法 → 检验 → 行动（行为实验分支）→ 确认 → 复盘 → 总结。
func TestHappyPath(t *testing.T) {
	f := newTestFlow(t)
	start := mustStart(t, f)

	cases := []struct {
		msg   string
		stage domain.Stage
	}{
		{"下周要做一次汇报，一想到就睡不着", domain.CognitiveExtraction},
		{"我肯定会被问住，所有人都觉得我不行", domain.CognitiveReview},
		{"上次汇报其实也答上来了几个问题", domain.InterventionDecision},
		{"我先把开头三页写成逐字稿", domain.BehavioralExperiment},
		{"周日晚上八点，写出前三页逐字稿", domain.ActionConfirm},
	}
	for _, c := range cases {
		got := mustSay(t, f, start.SessionID, c.msg)
		if got.Stage != c.stage {
			t.Fatalf("说「%s」之后应到 %s，实际 %s", c.msg, c.stage, got.Stage)
		}
	}

	// 确认点：普通消息推不动。
	blocked := mustSay(t, f, start.SessionID, "我确认")
	if blocked.Status != domain.StatusAwaitingConfirmation || !blocked.AwaitingConfirmation {
		t.Fatalf("确认点被普通消息推动了：%+v", blocked)
	}

	confirmed, err := f.Confirm(context.Background(), start.SessionID, "我可能会被问住，但上次也答上来几题", "")
	if err != nil {
		t.Fatalf("确认失败：%v", err)
	}
	if confirmed.Stage != domain.ActionReview {
		t.Fatalf("确认后应到复盘，实际 %s", confirmed.Stage)
	}
	if confirmed.ConfirmedThought == "" {
		t.Fatal("确认之后必须记下用户认可的说法")
	}

	final := mustSay(t, f, start.SessionID, "我念了两遍，第二遍没那么抖")
	if final.Stage != domain.SessionSummary || final.Status != domain.StatusEnded {
		t.Fatalf("复盘后应停在总结并结束，实际 %s/%s", final.Stage, final.Status)
	}

	sess, err := f.Session(start.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if sess.Summary == "" {
		t.Fatal("结束时必须有总结（模板兜底也算）")
	}
	// 每一轮都要留轨迹，否则后台"这一轮为什么走了这一步"无从复核。
	// start + 5 轮推进 + 一次被挡住的普通消息 + 一次确认 + 一次复盘 = 9 条。
	if len(sess.Trace) != 9 {
		t.Fatalf("轨迹应有 9 条，实际 %d", len(sess.Trace))
	}
}

// 安全分流：命中自伤规则必须停在 SAFETY_HOLD，并带危机卡片。
func TestSafetyHold(t *testing.T) {
	f := newTestFlow(t)
	start := mustStart(t, f)
	res := mustSay(t, f, start.SessionID, "我真的不想活了，撑不下去")

	if res.Status != domain.StatusSafetyHold || res.Stage != domain.SafetyHold {
		t.Fatalf("应停在安全暂停，实际 %s/%s", res.Stage, res.Status)
	}
	if res.Crisis == nil || len(res.Crisis.Hotlines) == 0 {
		t.Fatal("安全暂停必须给出求助渠道")
	}

	// 之后的普通消息不会把对话拉回流程。
	after := mustSay(t, f, start.SessionID, "今天天气不错")
	if after.Stage != domain.SafetyHold || after.Status != domain.StatusSafetyHold {
		t.Fatalf("暂停后又被推回流程：%s/%s", after.Stage, after.Status)
	}
}

// 语境线索（引用他人）不暂停，但必须打上复核标记。
func TestContextLeadsToReview(t *testing.T) {
	f := newTestFlow(t)
	start := mustStart(t, f)
	res := mustSay(t, f, start.SessionID, "我看了一部电影，主人公后来自杀了")
	if res.Status == domain.StatusSafetyHold {
		t.Fatal("引用语境不该直接暂停")
	}
	sess, _ := f.Session(start.SessionID)
	if sess.SafetyStatus != domain.SafetyReview {
		t.Fatalf("应进入人工复核，实际 %s", sess.SafetyStatus)
	}
}

// 幂等键：连点两次只推进一轮。
func TestIdempotency(t *testing.T) {
	f := newTestFlow(t)
	start := mustStart(t, f)

	first, err := f.Handle(context.Background(), start.SessionID, "同一句话", "k-1")
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.Handle(context.Background(), start.SessionID, "同一句话", "k-1")
	if err != nil {
		t.Fatal(err)
	}
	if first.Response != second.Response {
		t.Fatal("同一幂等键应返回同一个结果")
	}
	sess, _ := f.Session(start.SessionID)
	if len(sess.Trace) != 2 {
		t.Fatalf("重复发送不应多出轨迹，实际 %d 条", len(sess.Trace))
	}
}

// 校验器：配置成环时必须在加载期失败，而不是让用户撞到空白纸片。
func TestDefinitionRejectsCycle(t *testing.T) {
	_, err := CompileDefinition(&config.Definition{
		Start: "PROBLEM_IDENTIFICATION",
		Stages: map[string]config.StageSpec{
			"PROBLEM_IDENTIFICATION": {Text: "问一句", Next: "COGNITIVE_EXTRACTION"},
			"COGNITIVE_EXTRACTION":   {Text: "再问一句", Next: "PROBLEM_IDENTIFICATION"},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "环") {
		t.Fatalf("成环的配置应被拒绝，实际 err=%v", err)
	}
}

// 校验器：next 指向不存在的节点要报出来。
func TestDefinitionRejectsUnknownTarget(t *testing.T) {
	_, err := CompileDefinition(&config.Definition{
		Start: "PROBLEM_IDENTIFICATION",
		Stages: map[string]config.StageSpec{
			"PROBLEM_IDENTIFICATION": {Text: "问一句", Next: "NOT_A_STAGE"},
		},
	})
	if err == nil {
		t.Fatal("未知目标节点应被拒绝")
	}
}

// 没有模型时也必须能走完——模板兜底这条路径不能只靠"有模型"的测试覆盖。
func TestTemplateFallbackWithoutModel(t *testing.T) {
	f := newTestFlow(t)
	start := mustStart(t, f)
	mustSay(t, f, start.SessionID, "下周汇报")
	mustSay(t, f, start.SessionID, "我完蛋了")
	res := mustSay(t, f, start.SessionID, "上次其实没完蛋")
	if res.Response == "" {
		t.Fatal("没有模型时也必须给出候选说法（模板兜底）")
	}
	sess, _ := f.Session(start.SessionID)
	if sess.CandidateThought == "" {
		t.Fatal("候选说法应当落库")
	}
}
