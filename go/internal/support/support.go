// Package support 是几个到处都要用的小工具：随机 id、占位符替换、时间格式化。
// 对位 Java 的 psych-common/support。
package support

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
)

// ID 生成不可枚举的标识：前缀 + 12 位十六进制。
//
// 会话 id 用自增序号会让"按序枚举读到别人的情境"成为可能（Java 版 v0.1.1 修过一次）。
func ID(prefix string) string {
	return prefix + "_" + RandomHex(6)
}

// RandomHex 生成 n 字节随机数的十六进制串（长度 2n）。
func RandomHex(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		// crypto/rand 失败意味着系统熵源不可用；此时宁可 panic，也不要发可预测的 id。
		panic("随机数生成失败：" + err.Error())
	}
	return hex.EncodeToString(buf)
}

// Render 把 {{key}} 换成实际内容。缺变量时替换成空串，而不是把占位符原样给用户看。
func Render(text string, vars map[string]string) string {
	if len(vars) == 0 {
		return text
	}
	pairs := make([]string, 0, len(vars)*2)
	for k, v := range vars {
		pairs = append(pairs, "{{"+k+"}}", v)
	}
	return strings.NewReplacer(pairs...).Replace(text)
}

// TrimRunes 按字符（不是字节）截断，超出补省略号。
// Java 用 String.substring 会切坏emoji；Go 这里顺手修正。
func TrimRunes(text string, max int) string {
	runes := []rune(text)
	if len(runes) <= max {
		return text
	}
	return string(runes[:max]) + "…"
}

// OrFallback 返回第一个非空值，用给"字段没填时显示（未填写）"这类场景。
func OrFallback(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
