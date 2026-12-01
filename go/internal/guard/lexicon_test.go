package guard

import "testing"

func TestLexiconBlocksAndMasks(t *testing.T) {
	lex := ParseLexicon(`
# 注释
both|拉客|block|加微信
out|夸大|mask|包治百病
in|脏话|review|测试脏词
`)
	if hits := lex.ScanInput("加 微·信聊"); len(hits) == 0 {
		t.Fatal("归一化后应当命中「加微信」（全角/标点/空格都不该绕过）")
	}
	if hits := lex.ScanInput("包治百病"); len(hits) != 0 {
		t.Fatal("只作用于输出侧的词不该在输入侧命中")
	}
	var reviewHit bool
	for _, h := range lex.ScanInput("这里有测试脏词") {
		if h.Action == ActionReview {
			reviewHit = true
		}
	}
	if !reviewHit {
		t.Fatal("review 级别的词应当命中并标记")
	}
}

func TestLexiconAsciiBoundary(t *testing.T) {
	lex := ParseLexicon("both|英文|block|sex")
	if hits := lex.ScanInput("sussex 是一条地名"); len(hits) != 0 {
		t.Fatal("纯 ASCII 短词不该命中粘连的其他单词")
	}
	if hits := lex.ScanInput("sex"); len(hits) == 0 {
		t.Fatal("独立成词时应当命中")
	}
}

func TestNoveltyDetectsFabrication(t *testing.T) {
	source := "上次汇报其实也答上来了几个问题"
	copyScore := Novelty("上次汇报答上来了几个问题", source)
	newScore := Novelty("这说明你天生适合做咨询行业并且应该立刻转行", source)
	if copyScore <= newScore {
		t.Fatalf("复述输入的分数应高于凭空加戏：%.2f vs %.2f", copyScore, newScore)
	}
}
