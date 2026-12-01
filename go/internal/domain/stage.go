// Package domain 是内核：只有数据结构与端口，不依赖 HTTP、数据库或模型。
// 对位 Java 的 psych-common + psych-session 两个模块。
package domain

// Stage 是 CBT 阶段。对外压到 5 段（界面上那五颗石子），内部保留更细的节点，
// 因为"用户确认"与"行动计划"是两件事，混在一段里就无法表达中断。
type Stage string

const (
	ProblemIdentification Stage = "PROBLEM_IDENTIFICATION"
	CognitiveExtraction   Stage = "COGNITIVE_EXTRACTION"
	CognitiveReview       Stage = "COGNITIVE_REVIEW"
	InterventionDecision  Stage = "INTERVENTION_DECISION"
	// 可选分支：行为实验，由"行动"按干预类型路由进来，不改变可见段位。
	BehavioralExperiment Stage = "BEHAVIORAL_EXPERIMENT"
	// 可选分支：现实问题解决，与行为实验互斥。
	PracticalProblemSolving Stage = "PRACTICAL_PROBLEM_SOLVING"
	// 可选判断节点：不算话术节点，路由完就继续，不等待用户输入。
	Condition      Stage = "CONDITION"
	ActionConfirm  Stage = "ACTION_CONFIRM"
	ActionReview   Stage = "ACTION_REVIEW"
	SessionSummary Stage = "SESSION_SUMMARY"
	SafetyHold     Stage = "SAFETY_HOLD"
	Ended          Stage = "ENDED"
	// 门外：不走流程的自由对话。放进同一套枚举是为了复用会话存储与历史，
	// 而不是为了让它出现在状态机里。
	Free Stage = "FREE"
)

type stageMeta struct {
	label        string
	visibleIndex int
}

var stageMetas = map[Stage]stageMeta{
	ProblemIdentification:   {"情境", 0},
	CognitiveExtraction:     {"想法", 1},
	CognitiveReview:         {"检验", 2},
	InterventionDecision:    {"行动", 3},
	BehavioralExperiment:    {"行为实验", 3},
	PracticalProblemSolving: {"问题解决", 3},
	Condition:               {"判断", 3},
	ActionConfirm:           {"确认", 3},
	ActionReview:            {"复盘", 4},
	SessionSummary:          {"总结", 4},
	SafetyHold:              {"暂停", -1},
	Ended:                   {"结束", -1},
	Free:                    {"门外", -1},
}

// Label 返回中文段名；未知阶段回退到原始枚举名，避免界面出现空白。
func (s Stage) Label() string {
	if m, ok := stageMetas[s]; ok {
		return m.label
	}
	return string(s)
}

// VisibleIndex 是 0~4；安全暂停与结束返回 -1（界面上不显示进度）。
func (s Stage) VisibleIndex() int {
	if m, ok := stageMetas[s]; ok {
		return m.visibleIndex
	}
	return -1
}

// Terminal 表示流程不会再往下走。
func (s Stage) Terminal() bool {
	return s == Ended || s == SafetyHold
}

// Valid 判断配置里写的阶段名是否存在——比 Java 的 valueOf 多一层显式判断，
// 让"流程配置指向未知节点"的错误在加载期就能报出来。
func (s Stage) Valid() bool {
	_, ok := stageMetas[s]
	return ok
}

// Stones 是界面上那五颗石子：一段一颗，同一段里的分支、确认、总结不再占新石子。
// 由 GET /api/content 下发，前端不再各存一份拷贝。
var Stones = []Stage{
	ProblemIdentification, CognitiveExtraction, CognitiveReview,
	InterventionDecision, ActionReview,
}
