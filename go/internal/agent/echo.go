package agent

import (
	"regexp"
	"strings"
)

// EchoReply 是门外"桩模式"的接话逻辑。
//
// 它不做语义理解，也不假装理解：先认常见的几句（问候、道谢、告别、问"你是不是人"），
// 再按情绪词与句式挑一个可回答的问题。目的只有一个——让门外在断网、没模型时
// 仍然是一个"能继续说下去"的地方，而不是一句固定占位话。
var (
	echoGreeting = regexp.MustCompile(`^(你好|您好|hi|hello|嗨|哈喽|在吗|在么|早|早上好|午安|下午好|晚上好)[\s!！。,.，~～?？]*$`)
	echoAboutMe  = regexp.MustCompile(`(你是人吗|你是真人|你是不是人|你是机器人|你是ai|你是AI|你是程序|你是谁)`)
	echoThanks   = regexp.MustCompile(`^(谢谢|多谢|谢了|thanks|thx|辛苦了)[\s!！。,.，~～]*$`)
	echoBye      = regexp.MustCompile(`^(晚安|再见|拜拜|bye|先这样|下次聊)[\s!！。,.，~～]*$`)
	echoPunct    = regexp.MustCompile(`[，。！？、；：,.!?;:…\s"'“”‘’]+`)
	echoDoubt    = regexp.MustCompile(`(没用|不行|废物|失败|不够好|很差劲|讨厌自己|看不起自己|配不上|很蠢|很笨)`)
	echoEvent    = regexp.MustCompile(`(的时候|那会儿|那次|当时|昨天|今天|上周|刚才|开会|上班|下班|会议|面试|回家)`)
)

var echoEmotions = []struct {
	words  []string
	answer string
}{
	{[]string{"累", "乏", "撑不住"}, "累了就先说累，不用先找一个说得过去的理由。"},
	{[]string{"难受", "难过", "心里堵"}, "嗯。难受的时候，不用急着讲道理。"},
	{[]string{"焦虑", "慌", "紧张", "害怕"}, "慌的时候，先感觉一下脚底下踩着的东西。"},
	{[]string{"睡不着", "没睡着", "没睡好", "睡不好", "失眠"}, "睡不着的人往往不是不困，是脑子不肯停。"},
	{[]string{"委屈", "想哭"}, "委屈就说委屈，这儿不用端着。"},
	{[]string{"心里空", "空落落", "空虚"}, "空着也是一种状态，不用马上把它填满。"},
	{[]string{"没意思", "麻木", "提不起劲"}, "没意思的时候，不用硬找意义。"},
	{[]string{"烦", "生气", "气死"}, "生气是有理由的，先说那个理由。"},
}

var echoEventQuestions = []string{
	"那时候，你脑子里冒出来的第一句话是什么？",
	"那一刻身体有什么反应？",
	"旁边有人吗？",
	"后来你是怎么从那儿走开的？",
}

var echoQuestions = []string{
	"那件事里，最让你卡住的是哪一刻？",
	"当时你人在哪儿？",
	"这句话，你跟别人说过吗？",
	"如果它有个形状，会是什么样？",
	"你现在身上哪儿最紧？",
	"这两天有没有哪一小段，它是轻一点的？",
	"你希望它最后变成什么样？",
}

var echoPlain = []string{
	"我先不给建议，你慢慢说。",
	"能说出来，已经花了不少力气。",
	"听上去不是一句两句能说完的。",
	"嗯。我在。",
	"这事搁了挺久了吧。",
}

// EchoReply 按内容挑一句回应。turn 只用于变化，不影响语义。
func EchoReply(raw string, turn int) string {
	text := strings.TrimSpace(raw)
	plain := echoPunct.ReplaceAllString(text, "")
	if plain == "" {
		return "嗯，我在。"
	}
	if echoGreeting.MatchString(text) {
		return "在。不用急着说正事。"
	}
	if echoAboutMe.MatchString(text) {
		return "不是人，是个陪你说话的程序。你要是不想跟程序说，也很正常。"
	}
	if echoThanks.MatchString(text) {
		return "不用谢。我在这儿。"
	}
	if echoBye.MatchString(text) {
		return "嗯，晚安。"
	}
	if m := echoDoubt.FindStringSubmatch(plain); m != nil {
		return "「" + m[1] + "」这个词，是你自己下的，还是别人说的？"
	}
	emotion := ""
	for _, row := range echoEmotions {
		for _, w := range row.words {
			if strings.Contains(plain, w) {
				emotion = row.answer
				break
			}
		}
		if emotion != "" {
			break
		}
	}
	if emotion != "" {
		return emotion
	}
	if echoEvent.MatchString(plain) {
		return echoEventQuestions[turn%len(echoEventQuestions)]
	}
	if len([]rune(plain)) < 4 {
		return echoPlain[turn%len(echoPlain)]
	}
	return echoQuestions[turn%len(echoQuestions)]
}
