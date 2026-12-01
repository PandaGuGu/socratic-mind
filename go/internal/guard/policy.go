// Package guard 是输出闸门：模型说的话先过一遍长度与禁用词，不合格就退回模板。
//
// 与 Java 版 GuardedChatPort 的分工一致：流程层只管"要不要用这句话"，
// 这里只管"这句话能不能出口"。两件事分开，改策略不用碰状态机。
package guard

import (
	"github.com/socraticmind/psychd/internal/config"
)

// Violation 是一条不合格原因，Rule 用来在轨迹里留痕。
type Violation struct {
	Rule    string
	Message string
}

func (v *Violation) Error() string { return v.Message }

// FromPolicy 把配置里的一个 profile 变成可执行的检查器。
func FromPolicy(p config.PolicyProfile, name string) Checker {
	return Checker{name: name, profile: p}
}

// Checker 是一条输出策略的执行体。
type Checker struct {
	name    string
	profile config.PolicyProfile
}

// Name 返回策略名（如 cbt_balance），写进轨迹。
func (c Checker) Name() string { return c.name }

// repeated 判断一段文字是否由同一个短句反复拼接而成。
func repeated(text string) bool {
	runes := []rune(text)
	for size := 2; size <= len(runes)/2; size++ {
		if len(runes)%size != 0 {
			continue
		}
		ok := true
		for i := size; i < len(runes); i++ {
			if runes[i] != runes[i%size] {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// Registry 按 profile 名取检查器；配置里没有的 profile 视为"不拦"。
type Registry struct {
	profiles map[string]config.PolicyProfile
}

// NewRegistry 从输出策略快照建注册表。
func NewRegistry(policy *config.OutputPolicy) *Registry {
	r := &Registry{profiles: map[string]config.PolicyProfile{}}
	if policy != nil {
		for name, p := range policy.Profiles {
			r.profiles[name] = p
		}
	}
	return r
}

// For 返回指定 profile 的检查器。
func (r *Registry) For(name string) Checker {
	if p, ok := r.profiles[name]; ok {
		return FromPolicy(p, name)
	}
	return Checker{name: name}
}
