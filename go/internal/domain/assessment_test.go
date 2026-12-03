package domain

import (
	"strings"
	"testing"
)

// phq9Like 是一份最小的合法量表：两题、四档、一档安全题都没有。
// 测试用真实结构的极简版，而不是把生产配置抄进测试——
// 抄进来的那个副本迟早会和真配置走散。
func phq9Like() Instrument {
	return Instrument{
		Code: "demo", Version: "1", Locale: "zh-CN", Title: "示例量表", Source: "测试用，不可作临床依据",
		AnswerOptions: []AnswerOption{
			{Code: "A0", Label: "完全不会", Ordinal: 0, Cues: []string{"完全没有", "从没"}},
			{Code: "A1", Label: "好几天", Ordinal: 1, Cues: []string{"好几天", "偶尔"}},
			{Code: "A2", Label: "一半以上", Ordinal: 2, Cues: []string{"一半", "经常"}},
			{Code: "A3", Label: "几乎每天", Ordinal: 3, Cues: []string{"几乎每天", "每天"}},
		},
		Items: []Item{
			{LinkID: "q1", ItemCode: "1", Text: "提不起劲", Required: true, Scored: true},
			{LinkID: "q2", ItemCode: "2", Text: "想伤害自己", Required: true, Scored: true, Safety: "hold"},
		},
		Scoring: Scoring{Type: "sum", TotalCode: "T"},
		Bands: []Band{
			{Code: "minimal", Label: "无或极轻", Max: 2, Evidence: "示例出处 1"},
			{Code: "mild", Label: "轻度", Max: 4, Evidence: "示例出处 2"},
			{Code: "severe", Label: "重度", Max: 6, Evidence: "示例出处 3"},
		},
	}
}

func TestValidateInstrumentAcceptsGoodConfig(t *testing.T) {
	if errs := ValidateInstrument(phq9Like()); len(errs) > 0 {
		t.Fatalf("合法配置被拦下：%v", errs)
	}
}

func TestValidateInstrumentRejectsBrokenBands(t *testing.T) {
	in := phq9Like()
	// 最后一档不覆盖满分：最高分落在档外，界面会显示一个空档位。
	in.Bands[2].Max = 5
	errs := ValidateInstrument(in)
	if len(errs) == 0 {
		t.Fatal("最后一档不覆盖满分应被拒绝")
	}
	if !strings.Contains(strings.Join(errs, "；"), "理论最高分") {
		t.Fatalf("错误信息没说清是哪条规则：%v", errs)
	}
}

func TestValidateInstrumentRequiresSafetyItemRequired(t *testing.T) {
	in := phq9Like()
	in.Items[1].Required = false
	errs := strings.Join(ValidateInstrument(in), "；")
	if !strings.Contains(errs, "必须 required") {
		t.Fatalf("安全题允许跳过应被拒绝：%v", errs)
	}
}

func TestScoreCompleteAndBand(t *testing.T) {
	in := phq9Like()
	res := Score(in, map[string]int{"q1": 3, "q2": 0})
	if !res.Complete() {
		t.Fatalf("答全了却算不完整：%v", res.Missing)
	}
	if res.Total != 3 {
		t.Fatalf("总分应为 3，实际 %d", res.Total)
	}
	if !res.HasBand || res.Band.Code != "mild" {
		t.Fatalf("3 分应落在 mild：%+v", res.Band)
	}
}

func TestScoreMissingIsNotComplete(t *testing.T) {
	in := phq9Like()
	res := Score(in, map[string]int{"q1": 0})
	if res.Complete() {
		t.Fatal("缺一题却算完整——少答几题反而更健康，正是这类模块最典型的错误")
	}
	if res.HasBand {
		t.Fatal("不完整时不该给档位")
	}
}

func TestScoreSafetyUsesRawOrdinal(t *testing.T) {
	in := phq9Like()
	// 反向计分不影响安全判断：安全语义跟着题目走。
	in.Items[1].Reverse = true
	res := Score(in, map[string]int{"q1": 0, "q2": 1})
	if !res.SafetyTriggered() {
		t.Fatal("安全条目答出非零应触发")
	}
}

func TestBandRange(t *testing.T) {
	in := phq9Like()
	cases := map[string]string{"minimal": "0-2", "mild": "3-4", "severe": "5-6"}
	for code, want := range cases {
		if got := in.BandRange(code); got != want {
			t.Errorf("%s 的区间应为 %s，实际 %s", code, want, got)
		}
	}
}

func TestInterpretUsesCues(t *testing.T) {
	in := phq9Like()
	out, ok := Interpret(in, "最近几乎每天都提不起劲")
	if !ok || out.Ordinal != 3 {
		t.Fatalf("应映射到最高档：%+v ok=%v", out, ok)
	}
	if !out.Confident || out.Span != "几乎每天" {
		t.Fatalf("命中片段不对：%+v", out)
	}
}

func TestInterpretRespectsNegation(t *testing.T) {
	in := phq9Like()
	out, ok := Interpret(in, "不是每天，只是偶尔")
	if !ok {
		t.Fatal("应识别出频率词")
	}
	if out.Ordinal == 3 {
		t.Fatalf("“不是每天”里的“每天”不该算命中：%+v", out)
	}
	if out.Ordinal != 1 {
		t.Fatalf("应落在“偶尔”那一档：%+v", out)
	}
}

func TestInterpretHesitatesWhenTwoBandsHit(t *testing.T) {
	in := phq9Like()
	out, ok := Interpret(in, "偶尔吧，一半以上的天数都这样")
	if !ok {
		t.Fatal("应识别出频率词")
	}
	if out.Confident {
		t.Fatalf("两个不同档位被命中时不该给确定结论：%+v", out)
	}
	if out.Ask == "" {
		t.Fatal("不确定时要反问一句，而不是取最大值蒙一个")
	}
}

func TestInterpretTreatsDegreeWordsAsNotNegation(t *testing.T) {
	in := phq9Like()
	out, ok := Interpret(in, "差不多每天吧")
	if !ok || out.Ordinal != 3 {
		t.Fatalf("“差不多每天”应算每天：%+v ok=%v", out, ok)
	}
}

func TestInterpretWithoutFrequencyWord(t *testing.T) {
	in := phq9Like()
	if _, ok := Interpret(in, "我就是很累"); ok {
		t.Fatal("没有频次词时不该猜——那是情绪，不是频率")
	}
}
