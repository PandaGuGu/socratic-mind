package agent

import (
	"fmt"
	"sort"
	"strings"

	"github.com/socraticmind/psychd/internal/config"
	"github.com/socraticmind/psychd/internal/domain"
)

// Definition 是校验过的流程定义。
//
// 校验放在加载期而不是运行期：配置写着 "next": "COGNITVE_REVIEW"（少一个字母）时，
// 宁可启动失败，也不要让用户在第三轮撞上一张空白纸片。
type Definition struct {
	raw    *config.Definition
	stages map[domain.Stage]config.StageSpec
	start  domain.Stage
}

// CompileDefinition 做结构校验 + 环检测，并索引成按阶段直接查的表。
func CompileDefinition(raw *config.Definition) (*Definition, error) {
	if raw == nil {
		return nil, fmt.Errorf("流程定义为空")
	}
	d := &Definition{raw: raw, stages: map[domain.Stage]config.StageSpec{}}
	if len(raw.Stages) == 0 {
		return nil, fmt.Errorf("流程定义没有 stages")
	}

	for name, spec := range raw.Stages {
		stage := domain.Stage(name)
		if !stage.Valid() {
			return nil, fmt.Errorf("流程里有未知节点：%s", name)
		}
		// CONDITION 只做路由，SESSION_SUMMARY 由流程写入总结，两者本来就没有话术。
		if strings.TrimSpace(spec.Text) == "" && stage != domain.Condition && stage != domain.SessionSummary {
			return nil, fmt.Errorf("节点 %s 没有配置话术", name)
		}
		d.stages[stage] = spec
	}

	start := domain.Stage(raw.Start)
	if !start.Valid() {
		return nil, fmt.Errorf("起点不是合法节点：%q", raw.Start)
	}
	if _, ok := d.stages[start]; !ok {
		return nil, fmt.Errorf("起点 %s 不在 stages 里", raw.Start)
	}
	if start.Terminal() {
		return nil, fmt.Errorf("起点不能是终态：%s", raw.Start)
	}
	d.start = start

	for name, spec := range raw.Stages {
		if spec.Next != "" {
			next := domain.Stage(spec.Next)
			if !next.Valid() {
				return nil, fmt.Errorf("节点 %s 的 next 指向未知节点：%s", name, spec.Next)
			}
		}
		for _, br := range spec.Branches {
			if domain.Stage(br.To) == "" || !domain.Stage(br.To).Valid() {
				return nil, fmt.Errorf("节点 %s 的分支指向未知节点：%q", name, br.To)
			}
			if !knownWhen(br.When) {
				return nil, fmt.Errorf("节点 %s 的分支条件不可识别：%q", name, br.When)
			}
		}
	}

	if cycle := d.findCycle(); cycle != "" {
		return nil, fmt.Errorf("流程配置存在环：%s", cycle)
	}
	return d, nil
}

// knownWhen 列出全部支持的谓词。配置不能写表达式——判断能力不交给数据库里的字符串。
func knownWhen(when string) bool {
	switch when {
	case "confirmed", "not_confirmed", "else":
		return true
	}
	return strings.HasPrefix(when, "intervention=")
}

// findCycle 在 next/branch 这张图上做一次 DFS。返回空串表示无环。
func (d *Definition) findCycle() string {
	const (
		white = 0
		gray  = 1
		black = 2
	)
	color := map[domain.Stage]int{}
	var stack []domain.Stage
	var visit func(domain.Stage) string

	visit = func(stage domain.Stage) string {
		color[stage] = gray
		stack = append(stack, stage)

		spec := d.stages[stage]
		targets := make([]domain.Stage, 0, len(spec.Branches)+1)
		if spec.Next != "" {
			targets = append(targets, domain.Stage(spec.Next))
		}
		for _, br := range spec.Branches {
			targets = append(targets, domain.Stage(br.To))
		}
		for _, next := range targets {
			switch color[next] {
			case gray:
				names := make([]string, 0, len(stack)+1)
				for _, s := range stack {
					names = append(names, string(s))
				}
				names = append(names, string(next))
				return strings.Join(names, " → ")
			case white:
				if got := visit(next); got != "" {
					return got
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[stage] = black
		return ""
	}

	names := make([]string, 0, len(d.stages))
	for stage := range d.stages {
		names = append(names, string(stage))
	}
	sort.Strings(names) // 报错顺序稳定，便于回归测试对比
	for _, name := range names {
		stage := domain.Stage(name)
		if color[stage] == white {
			if got := visit(stage); got != "" {
				return got
			}
		}
	}
	return ""
}

// StartStage 返回画布维护的起点。
func (d *Definition) StartStage() domain.Stage { return d.start }

// Spec 取一个阶段的话术与路由配置。
func (d *Definition) Spec(stage domain.Stage) (config.StageSpec, bool) {
	spec, ok := d.stages[stage]
	return spec, ok
}

// TextOf 返回这个阶段的提问话术；CONDITION 之类没有话术的节点返回空串。
func (d *Definition) TextOf(stage domain.Stage) string {
	return d.stages[stage].Text
}

// ModelOf 返回这个阶段挂的输出策略名；"none" 表示不调模型。
func (d *Definition) ModelOf(stage domain.Stage) string {
	if m := d.stages[stage].Model; m != "" {
		return m
	}
	return "none"
}

// Message 取一句系统话术并替换占位符；配置漏了就用内置默认，不让用户看到空白。
func (d *Definition) Message(key string, vars map[string]string) string {
	text, ok := d.raw.Messages[key]
	if !ok || strings.TrimSpace(text) == "" {
		text = defaultMessages[key]
	}
	return renderText(text, vars)
}

// StartQuestion 是开一轮时的第一句。
func (d *Definition) StartQuestion() string {
	return d.TextOf(d.start)
}

var defaultMessages = map[string]string{
	"stage_ended":      "这一轮已经结束了。如果想继续，开一轮新的。",
	"confirm_required": "这句话我先没写进记录——它需要你确认。",
	"confirm_ack":      "好，已经记下：\n· 你的说法：「{{thought}}」\n· 行动计划：「{{plan}}」",
	"balance_template": "「{{thought}}」是一个预测，不是事实。从现有信息看，另一种可能是：{{evidence}}。",
	"summary_template": "这一轮：情境是「{{situation}}」，当时的想法是「{{thought}}」，你后来看到「{{evidence}}」。行动计划：{{plan}}。",
	"end":              "这一轮结束了。",
}
