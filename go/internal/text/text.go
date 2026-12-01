// Package text 是几段共用的文本处理：归一化、分词、词法打分、余弦。
//
// 为什么不引分词库：这个产品的语料是中文短句，二字组（bigram）已经把召回做到饱和；
// 引一个词典反而要多维护一份词表，还会让"为什么这条没召回"变得难以解释。
package text

import (
	"math"
	"strings"
	"unicode"
)

// Normalize 去掉标点、压平空白、转小写。
func Normalize(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := true
	for _, r := range strings.ToLower(s) {
		if unicode.IsPunct(r) || unicode.IsSpace(r) || isCJKPunct(r) {
			if !lastSpace {
				b.WriteRune(' ')
				lastSpace = true
			}
			continue
		}
		b.WriteRune(r)
		lastSpace = false
	}
	return strings.TrimSpace(b.String())
}

func isCJKPunct(r rune) bool {
	switch r {
	case '，', '。', '！', '？', '；', '：', '、', '“', '”', '‘', '’', '（', '）', '《', '》',
		'【', '】', '…', '—', '·', '～', '`', '「', '」':
		return true
	}
	return false
}

// HasCJK 判断是否含汉字。
func HasCJK(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

// Tokens 把文本切成检索用词：汉字取二字组（连续单字也保留），英文按词。
func Tokens(s string) []string {
	norm := Normalize(s)
	out := make([]string, 0, len(norm)/2)
	seen := map[string]bool{}
	var cjk []rune
	var latin []rune

	flushCJK := func() {
		if len(cjk) == 1 {
			w := string(cjk)
			if !seen[w] {
				seen[w] = true
				out = append(out, w)
			}
		} else {
			for i := 0; i+1 < len(cjk); i++ {
				w := string(cjk[i : i+2])
				if !seen[w] {
					seen[w] = true
					out = append(out, w)
				}
			}
		}
		cjk = cjk[:0]
	}
	flushLatin := func() {
		if len(latin) >= 2 {
			w := string(latin)
			if !seen[w] {
				seen[w] = true
				out = append(out, w)
			}
		}
		latin = latin[:0]
	}

	for _, r := range norm {
		switch {
		case unicode.Is(unicode.Han, r):
			flushLatin()
			cjk = append(cjk, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			flushCJK()
			latin = append(latin, r)
		default:
			flushCJK()
			flushLatin()
		}
	}
	flushCJK()
	flushLatin()
	return out
}

// LexicalScore 是标题加权后的词法相关度（0–1）。
// 标题命中算半分：它比正文短，命中一次的信息量更大，但不该压过正文。
func LexicalScore(query, titlePath, content string) float64 {
	q := Tokens(query)
	if len(q) == 0 {
		return 0
	}
	c := Normalize(content)
	t := Normalize(titlePath)
	hit := 0
	weighted := 0.0
	for _, tok := range q {
		inContent := strings.Contains(c, tok)
		inTitle := strings.Contains(t, tok)
		if inContent || inTitle {
			hit++
		}
		if inContent {
			weighted += 1.0
		}
		if inTitle {
			weighted += 0.5
		}
	}
	if hit == 0 {
		return 0
	}
	score := (weighted / float64(len(q))) / 1.5
	if score > 1 {
		return 1
	}
	return score
}

// Cosine 是两枚向量的余弦相似度。
func Cosine(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// Sentences 按句号类标点切句，短于 6 字的碎片丢掉。
func Sentences(s string) []string {
	var out []string
	var cur strings.Builder
	flush := func() {
		t := strings.TrimSpace(cur.String())
		if len([]rune(t)) >= 6 {
			out = append(out, t)
		}
		cur.Reset()
	}
	for _, r := range s {
		if r == '。' || r == '！' || r == '？' || r == '；' || r == '\n' {
			flush()
			continue
		}
		cur.WriteRune(r)
	}
	flush()
	return out
}

// Truncate 按字符截断，超出补省略号。
func Truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

// OrFallback 返回第一个非空值。
func OrFallback(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}
