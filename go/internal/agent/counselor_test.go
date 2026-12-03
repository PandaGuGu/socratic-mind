package agent

import (
	"strings"
	"testing"
)

// TestCounselorInjection 保证"共享前言只有一处事实来源"这件事是可替换的：
// main 把 Java 那份 counselor.md 读进来注入，system() 必须原样拼在最前面。
func TestCounselorInjection(t *testing.T) {
	flow := &Flow{counselor: defaultCounselor}
	if !strings.Contains(flow.system("任务说明"), defaultCounselor) {
		t.Fatal("默认应带上内置前言")
	}

	shared := "## 你是谁\n你不是医生，不诊断、不用药、不承诺疗效。"
	flow.SetCounselor(shared)
	got := flow.system("任务说明")
	if !strings.HasPrefix(got, shared) {
		t.Fatalf("注入的前言应拼在最前面：%q", got)
	}
	if strings.Contains(got, "你在协助一个人做 CBT 自助练习") {
		t.Fatal("注入后不该再出现内置短版")
	}
}

func TestEmptyCounselorIgnored(t *testing.T) {
	flow := &Flow{counselor: defaultCounselor}
	flow.SetCounselor("   ")
	if flow.Counselor() != defaultCounselor {
		t.Fatal("空字符串不该把边界清掉")
	}
}
