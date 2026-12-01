package rag

import (
	"strings"
	"testing"

	"github.com/socraticmind/psychd/internal/domain"
	"github.com/socraticmind/psychd/internal/text"
)

func TestSequentialClaimNeedsCitation(t *testing.T) {
	pack := EvidencePack{Items: []PackItem{
		{Citation: domain.Citation{Number: 1, DocumentTitle: "认知模型"}},
	}}
	verifier := Verifier{}

	bad := verifier.Verify("自动思维是情境与情绪之间的那一层[1]。它会直接影响你的行为。", pack)
	// AllCitationsValid 只回答"有没有越界编号"；"有没有句子缺出处"看 UnsupportedClaims 与覆盖率。
	if len(bad.UnsupportedClaims) != 1 {
		t.Fatalf("应指出一条无据主张，实际 %v", bad.UnsupportedClaims)
	}
	if bad.CitationCoverage >= 1 {
		t.Fatalf("覆盖率应小于 1，实际 %.2f", bad.CitationCoverage)
	}

	good := verifier.Verify("自动思维是情境与情绪之间的那一层[1]。", pack)
	if !good.AllCitationsValid {
		t.Fatal("只有一句且带引用，应当判为有效")
	}
}

func TestVerifierRejectsOutOfRangeCitation(t *testing.T) {
	pack := EvidencePack{Items: []PackItem{{Citation: domain.Citation{Number: 1}}}}
	v := Verifier{}.Verify("这句话引用了一个不存在的编号[7]。", pack)
	if v.AllCitationsValid {
		t.Fatal("越界引用必须判为无效")
	}
	if len(v.InvalidCitationNums) != 1 || v.InvalidCitationNums[0] != 7 {
		t.Fatalf("应报出越界编号 7，实际 %v", v.InvalidCitationNums)
	}
}

func TestRewriteKeepsOriginal(t *testing.T) {
	got := Rewrite("睡不着")
	if !strings.HasPrefix(got, "睡不着") {
		t.Fatalf("改写应保留原问题，实际 %q", got)
	}
	if !strings.Contains(got, "失眠") {
		t.Fatalf("应当补上知识库里更可能出现的说法，实际 %q", got)
	}
}

func TestClassify(t *testing.T) {
	cases := map[string]string{
		"什么是自动思维":      "cbt_technique",
		"PHQ-9 怎么评分":   "scale",
		"什么人适合做 CBT":   "scope",
		"认知模型的理论基础是什么": "theory",
		"最近焦虑怎么办":      "popular",
	}
	for q, want := range cases {
		if got := Classify(q); got != want {
			t.Fatalf("%q 应归类 %s，实际 %s", q, want, got)
		}
	}
}

func TestAssemblerRefusesWeakOverlap(t *testing.T) {
	// 没有 store 的组装器无法补文档信息，这里只验"相关性判断"的阈值逻辑。
	a := &Assembler{semanticVectors: false}
	hits := []Hit{{
		Chunk: domain.Chunk{ID: "c1", DocumentID: "d1", Content: "完全无关的一段话，讲的是天气预报。"},
		Score: 0.5, Via: "both",
	}}
	pack := a.Assemble("认知行为疗法的核心信念是什么", hits)
	if pack.Sufficient {
		t.Fatalf("词法重合度不足时应判为证据不足：%s", pack.Reason)
	}
	if text.LexicalScore("认知行为疗法", "", "天气预报") != 0 {
		t.Fatal("无关文本的词法分应为 0")
	}
}
