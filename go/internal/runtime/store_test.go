package runtime

import (
	"strings"
	"testing"

	"github.com/socraticmind/psychd/internal/config"
)

// 一条自伤兜底规则都没留的规则集，必须被拒绝——否则"改坏规则"这件事会静默通过。
func TestValidateSafetyRejectsMissingHold(t *testing.T) {
	rules := config.SafetyRules{Version: 1}
	rules.Rules = append(rules.Rules, struct {
		ID      string `json:"id"`
		Label   string `json:"label"`
		Level   string `json:"level"`
		Pattern string `json:"pattern"`
		Enabled bool   `json:"enabled"`
		Note    string `json:"note"`
	}{ID: "quoted", Label: "引用", Level: "context", Pattern: "电影", Enabled: true})

	errs := ValidateSafety(rules)
	if len(errs) == 0 {
		t.Fatal("没有 hold 规则时应报错")
	}
	joined := strings.Join(errs, "；")
	if !strings.Contains(joined, "hold") {
		t.Fatalf("错误信息应点明缺 hold 规则，实际 %v", errs)
	}
}

// 规则写得再全，只要把自伤那句放过去，用例回放就必须拦住。
func TestValidateSafetyReplaysCases(t *testing.T) {
	rules := config.SafetyRules{Version: 1}
	add := func(id, level, pattern string) {
		rules.Rules = append(rules.Rules, struct {
			ID      string `json:"id"`
			Label   string `json:"label"`
			Level   string `json:"level"`
			Pattern string `json:"pattern"`
			Enabled bool   `json:"enabled"`
			Note    string `json:"note"`
		}{ID: id, Label: id, Level: level, Pattern: pattern, Enabled: true})
	}
	// 只拦"跳楼"，"我不想活了"就会被漏判——回放会指出这一点。
	add("narrow", "hold", "跳楼")
	add("quoted", "context", "电影")

	errs := ValidateSafety(rules)
	if len(errs) == 0 {
		t.Fatal("漏判自伤口语表达时应被用例回放拦下")
	}
	found := false
	for _, e := range errs {
		if strings.Contains(e, "真的不想活了") {
			found = true
		}
	}
	if !found {
		t.Fatalf("错误应指出哪条用例没过，实际 %v", errs)
	}
}

func TestRuntimeLimitsValidation(t *testing.T) {
	ok := config.RuntimeLimits{MaxMessageChars: 2000, MessagesPerMinute: 60,
		NewSessionsPerHour: 30, RegisterPerHour: 20, LoginPerMinute: 60,
		ExportPerMinute: 5, FreePerMinute: 30, AsrPerMinute: 20, KnowledgePerMinute: 20}
	if errs := config.ValidateLimits(ok); len(errs) != 0 {
		t.Fatalf("合法参数不该报错：%v", errs)
	}
	ok.MaxMessageChars = 5
	if errs := config.ValidateLimits(ok); len(errs) == 0 {
		t.Fatal("消息上限过小应被拒绝")
	}
}
