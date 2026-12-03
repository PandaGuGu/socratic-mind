package agent

import (
	"regexp"
	"strings"
)

// 模型提示词。
//
// 共享前言（"不诊断 / 不用药 / 不承诺疗效 / 不替代求助 / 不制造依赖 / 不评判"）
// 与 Java 版是**同一份文件**：`java/psych-agent/src/main/resources/prompts/cbt/counselor.md`。
// 启动时由 main 读进来注入（见 SetCounselor），两套实现的边界只有一处事实来源；
// 读不到文件时才退回下面这个短版，并在日志里明说"只剩演示级约束"。
//
// 接真模型时只改两处：PSYCH_CHAT_URL 指向 OpenAI 兼容端点，以及重签这份前言——流程代码不用动。
const defaultCounselor = `你在协助一个人做 CBT 自助练习。你不做诊断、不给药物或治疗建议、不承诺疗效。
你不评价这个人，也不替这个人下结论。你只负责把已经发生的事说清楚。`

// SetCounselor 注入共享前言。空字符串被忽略：宁可保留短版，也不要变成"没有边界"。
func (f *Flow) SetCounselor(text string) {
	if t := strings.TrimSpace(text); t != "" {
		f.counselor = t
	}
}

// Counselor 返回当前生效的前言，供自检与日志判断"到底加载了哪一版"。
func (f *Flow) Counselor() string { return f.counselor }

const balanceTask = `你在协助一个人做 CBT 的认知检验。
给定"原想法"和"新信息"，写一句更接近事实的说法，不超过 40 个字。
要求：保留原想法的关切，但不要下结论式断言；不要安慰、不要说教、不要用"你应该"；
不要添加给定信息里没有的内容；只输出这句话本身，不要引号或解释。`

const summaryTask = `你是一个 CBT 练习的记录整理者。
只根据用户提供的字段写一段不超过 120 字的中文总结：
陈述事实（情境、当时的想法、后来看到的信息、行动），不评价、不建议、不诊断。
不要使用"你应该""你必须"这类句式。不要添加字段里没有的内容。`

// system 把共享前言拼在每处任务说明前面。改边界只改一个地方。
func (f *Flow) system(task string) string {
	return f.counselor + "\n\n---\n\n" + task
}

// distortionRules 的顺序即优先级。"偏差名 → 触发句式"。
//
// 词表是故意"笨"的：宁可漏（用户自己会说），不可乱（把"我必须去上班"标成应该式，
// 反而干扰检验）。所以每条规则都要求一个相对明确的句式，而不是单个虚词。
var distortionRules = []struct {
	name     string
	patterns []*regexp.Regexp
}{
	{"灾难化", compileAll(
		`(一定|肯定|必然|注定)(会)?(完蛋|搞砸|失败|被开除|被拒绝|做不好)`,
		`(全完|毁了|没救了|来不及了|彻底(完|废))`,
		`(永远|再也)(不会|不能|好不了|改不了)`)},
	{"以偏概全", compileAll(
		`(总是|每次|从来(都)?(不|没)|一直(都)?(不|没))`,
		`(所有人|大家|没有人|谁)(都)?(觉得|认为|讨厌|看不起)`)},
	{"非黑即白", compileAll(
		`(要么|不是).{0,12}(就是|而是)`,
		`(必须|只能)(做到)?(完美|最好|第一)`,
		`(一无是处|一文不值|什么都不行)`)},
	{"读心", compileAll(
		`(他们|别人|大家|同事|领导)(一定|肯定|应该)(觉得|认为|在笑|看不起)`,
		`(肯定|一定)(看出来|觉得我|在背后)`)},
	{"算命", compileAll(
		`(迟早|早晚)(会|要)`,
		`(肯定|一定)(不会|通不过|轮不到我)`)},
	{"应该式", compileAll(
		`(我|他|她|他们)(应该|必须|本来就该)`,
		`(不得不|不能不做|必须得)`)},
	{"个人化", compileAll(
		`(都怪我|是我的错|因为我(才|所以)|是我害)`,
		`(我(要|再)?(是)?(不|没).{0,8}(就|才)(会|导致))`)},
	{"情绪化推理", compileAll(
		`(我觉得|我感觉).{0,20}(所以|说明|肯定)`,
		`(心里没底|感觉不对).{0,10}(一定|说明)`)},
	{"贴标签", compileAll(
		`(我(就)?是(个)?)(废物|失败者|loser|多余的人|累赘)`,
		`(我)(真|太)?(没用|无能|愚蠢|很差劲)`)},
}

func compileAll(patterns ...string) []*regexp.Regexp {
	out := make([]*regexp.Regexp, 0, len(patterns))
	for _, p := range patterns {
		// 词表是内置常量，编译失败说明代码写错了，直接 panic 比静默跳过更容易发现。
		out = append(out, regexp.MustCompile(p))
	}
	return out
}

// TagDistortions 从自动思维里标出**候选**偏差，最多 3 个，按固定顺序。
//
// 三条边界：是候选不是判定；只跑用户原话，不推断上下文；全返回等于没重点，
// 而 CBT 一次只检验一个想法。
func TagDistortions(thought string) []string {
	if thought == "" {
		return nil
	}
	found := make([]string, 0, 3)
	for _, rule := range distortionRules {
		for _, p := range rule.patterns {
			if p.MatchString(thought) {
				found = append(found, rule.name)
				break
			}
		}
		if len(found) >= 3 {
			break
		}
	}
	return found
}
