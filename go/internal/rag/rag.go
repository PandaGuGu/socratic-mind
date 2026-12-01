// Package rag 是检索增强：分类 → 改写 → 混合召回 → 重排 → 证据组装 → 引用校验。
//
// 它不生成"没有出处的结论"：证据不够就返回资料不足，这是正常结果而不是故障。
package rag

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/socraticmind/psychd/internal/domain"
	"github.com/socraticmind/psychd/internal/text"
)

// Classify 按关键词给问题归类，只用于留痕与后续策略，不改变回答。
func Classify(question string) string {
	rules := []struct {
		name  string
		words []string
	}{
		{"cbt_technique", []string{"自动思维", "核心信念", "认知重构", "行为实验", "苏格拉底", "记录表", "暴露", "作业"}},
		{"scale", []string{"量表", "评分", "PHQ", "GAD", "得分", "几分"}},
		{"scope", []string{"适用", "适合", "什么人", "能不能用于", "禁忌", "不适合"}},
		{"theory", []string{"理论", "模型", "原理", "机制", "为什么", "定义", "是什么", "区别"}},
		{"popular", []string{"怎么办", "如何缓解", "怎么调整", "有什么方法", "小技巧"}},
	}
	for _, rule := range rules {
		for _, w := range rule.words {
			if strings.Contains(question, w) {
				return rule.name
			}
		}
	}
	return "popular"
}

// Rewrite 把口语词补成知识库里更可能出现的说法。
// 不改写原问题：原文与扩写一起检索，避免"改写后反而搜不到"。
func Rewrite(question string) string {
	q := strings.TrimSpace(question)
	if q == "" {
		return ""
	}
	terms := []struct{ from, to string }{
		{"CBT", "认知行为疗法"},
		{"认知行为", "认知行为疗法 认知模型"},
		{"自动思维", "负性自动思维 认知模型"},
		{"核心信念", "中间信念 核心信念 认知层次"},
		{"睡不着", "失眠 睡眠"},
		{"焦虑", "焦虑 紧张 担忧"},
		{"社恐", "社交焦虑"},
		{"拖延", "拖延 回避 行为激活"},
		{"自我批评", "自我批评 自我评价 核心信念"},
	}
	var b strings.Builder
	b.WriteString(q)
	for _, t := range terms {
		if strings.Contains(q, t.from) {
			b.WriteString(" ")
			b.WriteString(t.to)
		}
	}
	if !text.HasCJK(q) {
		b.WriteString(" ")
		b.WriteString(q)
	}
	return strings.TrimSpace(b.String())
}

// Hit 是一条召回结果，保留三路分数以便事后解释"它为什么排在这里"。
type Hit struct {
	Chunk       domain.Chunk
	Score       float64
	Via         string
	VectorScore float64
	TextScore   float64
	RerankScore float64 // <0 表示没有判断
}

// Reranked 判断这条是否被重排打过分的。
func (h Hit) Reranked() bool { return h.RerankScore >= 0 }

// WithRerank 返回带重排分数的副本。
func (h Hit) WithRerank(score float64) Hit {
	h.RerankScore = score
	return h
}

const rrfK = 60

// Hybrid 是混合召回：向量与词法各召回，再用 RRF 融合。
//
// RRF 只看名次不看分数，好处是两路分数量纲不同也不用归一化；
// 代价是丢了"第一名比第二名强多少"的信息，所以重排层还要再看一遍原文。
type Hybrid struct {
	store domain.KnowledgeStore
	embed domain.EmbeddingPort
}

// NewHybrid 装配混合召回。
func NewHybrid(store domain.KnowledgeStore, embed domain.EmbeddingPort) *Hybrid {
	return &Hybrid{store: store, embed: embed}
}

// Retrieve 返回融合后的候选，按分数稳定排序。
func (h *Hybrid) Retrieve(ctx context.Context, query string, topK int, scopes map[string]bool) ([]Hit, error) {
	if topK < 1 {
		topK = 1
	}
	perRoute := topK * 2
	var allowed map[string]bool
	if scopes != nil {
		ids, err := h.store.FindVisibleDocumentIDs(scopes)
		if err != nil {
			return nil, err
		}
		allowed = ids
	}

	var queryVector []float32
	if h.embed != nil {
		vec, err := h.embed.Embed(ctx, query)
		if err != nil {
			return nil, err
		}
		queryVector = vec
	}
	vectorHits, err := h.store.SearchVector(queryVector, perRoute, allowed)
	if err != nil {
		return nil, err
	}
	textHits, err := h.store.SearchText(query, perRoute, allowed)
	if err != nil {
		return nil, err
	}

	fused := map[string]float64{}
	chunks := map[string]domain.Chunk{}
	routes := map[string][2]bool{}
	vectorScores := map[string]float64{}
	textScores := map[string]float64{}

	for i, rc := range vectorHits {
		id := rc.Chunk.ID
		fused[id] += 1.0 / float64(rrfK+i+1)
		if _, ok := chunks[id]; !ok {
			chunks[id] = rc.Chunk
		}
		r := routes[id]
		r[0] = true
		routes[id] = r
		if rc.Score > vectorScores[id] {
			vectorScores[id] = rc.Score
		}
	}
	for i, rc := range textHits {
		id := rc.Chunk.ID
		fused[id] += 1.0 / float64(rrfK+i+1)
		if _, ok := chunks[id]; !ok {
			chunks[id] = rc.Chunk
		}
		r := routes[id]
		r[1] = true
		routes[id] = r
		if rc.Score > textScores[id] {
			textScores[id] = rc.Score
		}
	}

	hits := make([]Hit, 0, len(fused))
	for id, score := range fused {
		via := "both"
		switch r := routes[id]; {
		case r[0] && !r[1]:
			via = "vector"
		case !r[0] && r[1]:
			via = "text"
		}
		hits = append(hits, Hit{Chunk: chunks[id], Score: score, Via: via,
			VectorScore: vectorScores[id], TextScore: textScores[id], RerankScore: -1})
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		if hits[i].VectorScore != hits[j].VectorScore {
			return hits[i].VectorScore > hits[j].VectorScore
		}
		return stableKey(hits[i].Chunk) < stableKey(hits[j].Chunk)
	})
	if len(hits) > topK {
		hits = hits[:topK]
	}
	return hits, nil
}

func stableKey(c domain.Chunk) string {
	return c.TitlePath + "|" + c.SectionPath + "|" + c.Content
}

// Reranking 在混合召回之上加一层重排。
//
// 候选池要放大再重排：只在截断后的名单里换位置，救不回被截掉的正确段落。
type Reranking struct {
	hybrid     *Hybrid
	rerank     domain.RerankPort
	poolFactor int
}

// NewReranking 装配重排层。
func NewReranking(hybrid *Hybrid, rerank domain.RerankPort, poolFactor int) *Reranking {
	if poolFactor < 1 {
		poolFactor = 3
	}
	return &Reranking{hybrid: hybrid, rerank: rerank, poolFactor: poolFactor}
}

// Retrieve 取 topK；没有启用的重排器时退化为混合召回。
func (r *Reranking) Retrieve(ctx context.Context, query string, topK int, scopes map[string]bool) ([]Hit, error) {
	if r.rerank == nil || !r.rerank.Active() {
		return r.hybrid.Retrieve(ctx, query, topK, scopes)
	}
	pool := topK * r.poolFactor
	candidates, err := r.hybrid.Retrieve(ctx, query, pool, scopes)
	if err != nil || len(candidates) <= 1 {
		return candidates, err
	}
	passages := make([]string, len(candidates))
	for i, h := range candidates {
		passages[i] = h.Chunk.TitlePath + " " + h.Chunk.SectionPath + "\n" + h.Chunk.Content
	}
	scores, err := r.rerank.Score(query, passages)
	if err != nil || len(scores) != len(candidates) {
		if len(candidates) > topK {
			return candidates[:topK], nil
		}
		return candidates, nil
	}

	maxPrior := 0.0
	for _, h := range candidates {
		if h.Score > maxPrior {
			maxPrior = h.Score
		}
	}
	type ranked struct {
		hit    Hit
		index  int
		judged bool
		score  float64
	}
	list := make([]ranked, 0, len(candidates))
	for i, h := range candidates {
		raw := scores[i]
		if math.IsNaN(raw) || raw < 0 {
			list = append(list, ranked{hit: h.WithRerank(-1), index: i, judged: false, score: -1})
			continue
		}
		prior := 0.0
		if maxPrior > 0 {
			prior = h.Score / maxPrior
		}
		combined := raw
		if r.rerank.BlendWithPrior() {
			combined = 0.6*raw + 0.4*prior
		}
		list = append(list, ranked{hit: h.WithRerank(combined), index: i, judged: true, score: combined})
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].judged != list[j].judged {
			return list[i].judged
		}
		if list[i].score != list[j].score {
			return list[i].score > list[j].score
		}
		return list[i].index < list[j].index
	})
	out := make([]Hit, 0, min(topK, len(list)))
	for i := 0; i < len(list) && i < topK; i++ {
		out = append(out, list[i].hit)
	}
	return out, nil
}

// ModelID 返回重排器标识，写进轨迹。
func (r *Reranking) ModelID() string {
	if r.rerank == nil {
		return "none"
	}
	return r.rerank.ModelID()
}

// Active 报告重排是否启用。
func (r *Reranking) Active() bool { return r.rerank != nil && r.rerank.Active() }

// ---- 证据组装 ----

const (
	maxItems           = 4
	parentContextChars = 320
	minVectorRelevance = 0.55
)

// PackItem 是一条可引用的证据。
type PackItem struct {
	Citation      domain.Citation
	Evidence      domain.EvidenceItem
	Chunk         domain.Chunk
	ParentContext string
}

// EvidencePack 是组装后的证据包；Sufficient=false 时调用方必须拒答。
type EvidencePack struct {
	Query      string
	Items      []PackItem
	Sufficient bool
	Reason     string
}

// Assembler 把召回结果转成"能引用的证据"。
type Assembler struct {
	store           domain.KnowledgeStore
	semanticVectors bool
}

// NewAssembler 装配证据组装器。桩向量与真向量的可信度不同，阈值要分开。
func NewAssembler(store domain.KnowledgeStore, embed domain.EmbeddingPort) *Assembler {
	semantic := false
	if embed != nil {
		semantic = !strings.HasPrefix(embed.ModelID(), "stub")
	}
	return &Assembler{store: store, semanticVectors: semantic}
}

// Assemble 逐条补上文档标题、页码与父块上下文，并判断证据够不够。
func (a *Assembler) Assemble(query string, hits []Hit) EvidencePack {
	if len(hits) == 0 {
		return EvidencePack{Query: query, Reason: "没有检索到任何知识块"}
	}
	items := make([]PackItem, 0, maxItems)
	number := 0
	for _, hit := range hits {
		if len(items) >= maxItems {
			break
		}
		chunk := hit.Chunk
		var evidences []domain.EvidenceItem
		if a.store != nil {
			evidences, _ = a.store.EvidenceOfChunks([]string{chunk.ID})
		}
		var evidence domain.EvidenceItem
		if len(evidences) == 0 {
			evidence = domain.PlainEvidence("ev_"+chunk.ID, chunk.ID, "pending")
		} else {
			evidence = evidences[0]
		}
		var doc domain.KnowledgeDocument
		if a.store != nil {
			doc, _ = a.store.FindDocument(chunk.DocumentID)
		}
		title := doc.Title
		if title == "" {
			title = "未命名资料"
		}
		parentContext := ""
		if chunk.ParentID != "" && a.store != nil {
			if parents, _ := a.store.ChunksByIDs([]string{chunk.ParentID}); len(parents) > 0 {
				parentContext = text.Truncate(parents[0].Content, parentContextChars)
			}
		}
		number++
		items = append(items, PackItem{
			Citation: domain.Citation{
				Number: number, EvidenceID: evidence.ID, ChunkID: chunk.ID,
				DocumentID: chunk.DocumentID, DocumentTitle: title,
				Source: doc.Source, Page: chunk.PageStart, Section: chunk.SectionPath,
				SourceURL: doc.SourceURL,
			},
			Evidence: evidence, Chunk: chunk, ParentContext: parentContext,
		})
	}
	if len(items) == 0 {
		return EvidencePack{Query: query, Reason: "候选块无法组装为证据"}
	}

	bestOverlap := 0.0
	itemIDs := map[string]bool{}
	for _, item := range items {
		itemIDs[item.Chunk.ID] = true
		if s := text.LexicalScore(query, item.Chunk.TitlePath+" "+item.Chunk.SectionPath, item.Chunk.Content); s > bestOverlap {
			bestOverlap = s
		}
	}
	bestVector := 0.0
	dualRoute := false
	for _, h := range hits {
		if !itemIDs[h.Chunk.ID] {
			continue
		}
		if h.VectorScore > bestVector {
			bestVector = h.VectorScore
		}
		if h.Via == "both" {
			dualRoute = true
		}
	}
	relevant := bestOverlap >= 0.12 || (a.semanticVectors && bestVector >= minVectorRelevance)
	sufficient := relevant && (dualRoute || len(items) >= 2)
	reason := ""
	if sufficient {
		reason = fmt.Sprintf("命中 %d 条，词法 %.2f，向量 %.2f，双路一致=%v",
			len(items), round2(bestOverlap), round2(bestVector), dualRoute)
	} else {
		reason = fmt.Sprintf("相关性不足（词法 %.2f，向量 %.2f，命中 %d 条），按保守策略降级",
			round2(bestOverlap), round2(bestVector), len(items))
	}
	return EvidencePack{Query: query, Items: items, Sufficient: sufficient, Reason: reason}
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

// ---- 引用校验 ----

// Verifier 检查回答里的引用编号是否真的来自证据，并算出引用覆盖率。
type Verifier struct{}

// Referenced 取回答里出现过的引用编号。
func (Verifier) Referenced(answer string) map[int]bool {
	out := map[int]bool{}
	for _, n := range refNumbers(answer) {
		out[n] = true
	}
	return out
}

// Verify 逐句判断"这句有没有出处"。
// 疑问句与建议句不算无据主张——它们本来就不该带引用。
func (v Verifier) Verify(answer string, pack EvidencePack) domain.Verification {
	if strings.TrimSpace(answer) == "" {
		return domain.Verification{AllCitationsValid: false, InvalidCitationNums: []int{},
			UnsupportedClaims: []string{"回答为空"}}
	}
	valid := map[int]bool{}
	for i := 1; i <= len(pack.Items); i++ {
		valid[i] = true
	}
	var invalid []int
	referenced := map[int]bool{}
	for _, n := range refNumbers(answer) {
		if valid[n] {
			referenced[n] = true
		} else {
			invalid = append(invalid, n)
		}
	}

	var claims, unsupported []string
	cited := 0
	for _, sentence := range sentencesWithRefs(answer) {
		if len([]rune(sentence)) < 8 {
			continue
		}
		if strings.HasPrefix(sentence, "（") || strings.HasPrefix(sentence, "(") {
			continue
		}
		if len(refNumbers(sentence)) > 0 {
			claims = append(claims, sentence)
			cited++
			continue
		}
		if strings.HasSuffix(sentence, "？") || strings.HasSuffix(sentence, "?") || isOffer(sentence) {
			continue
		}
		claims = append(claims, sentence)
		unsupported = append(unsupported, text.Truncate(sentence, 40))
	}
	coverage := 0.0
	if len(claims) > 0 {
		coverage = float64(cited) / float64(len(claims))
	}
	return domain.Verification{
		AllCitationsValid:   len(invalid) == 0 && len(referenced) > 0,
		CitationCoverage:    math.Round(coverage*100) / 100,
		InvalidCitationNums: append([]int{}, invalid...),
		UnsupportedClaims:   append([]string{}, unsupported...),
	}
}

var offerPrefixes = []string{"如果", "你可以", "要不要", "需要我", "建议你", "欢迎", "希望", "不妨", "你也可以", "要不要我"}

func isOffer(sentence string) bool {
	for _, p := range offerPrefixes {
		if strings.HasPrefix(sentence, p) {
			return true
		}
	}
	return false
}

// refNumbers 解析 [1] 与【1】两种写法。
func refNumbers(s string) []int {
	var out []int
	for i := 0; i < len(s); i++ {
		if s[i] != '[' && !strings.HasPrefix(s[i:], "【") {
			continue
		}
		start := i + 1
		closer := "]"
		if strings.HasPrefix(s[i:], "【") {
			start = i + len("【")
			closer = "】"
		}
		end := strings.Index(s[start:], closer)
		if end < 0 {
			continue
		}
		numText := s[start : start+end]
		n, ok := atoi(numText)
		if ok {
			out = append(out, n)
		}
		i = start + end
	}
	return out
}

func atoi(s string) (int, bool) {
	if s == "" || len(s) > 4 {
		return 0, false
	}
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
		n = n*10 + int(r-'0')
	}
	return n, true
}

// sentencesWithRefs 切句时保留句尾的引用标记，否则"这句有没有出处"会判错。
func sentencesWithRefs(answer string) []string {
	var out []string
	var cur strings.Builder
	flush := func() {
		t := strings.TrimSpace(cur.String())
		if t != "" {
			out = append(out, t)
		}
		cur.Reset()
	}
	for _, r := range answer {
		cur.WriteRune(r)
		switch r {
		case '。', '！', '？', '\n':
			flush()
		}
	}
	flush()
	return out
}

// ---- 生成 ----

// Service 是知识问答的门面：检索、组装、生成、校验。
type Service struct {
	retriever *Reranking
	assembler *Assembler
	verifier  Verifier
	chat      domain.ChatPort
	prompts   domain.PromptSettings
}

// NewService 装配问答服务。
func NewService(retriever *Reranking, assembler *Assembler, chat domain.ChatPort, prompts domain.PromptSettings) *Service {
	return &Service{retriever: retriever, assembler: assembler, verifier: Verifier{}, chat: chat, prompts: prompts}
}

// Retrieve 供检索接口直接使用。
func (s *Service) Retrieve(ctx context.Context, query string, topK int, scopes map[string]bool) ([]Hit, error) {
	return s.retriever.Retrieve(ctx, query, topK, scopes)
}

// RerankModelID 供评测与轨迹记录。
func (s *Service) RerankModelID() string { return s.retriever.ModelID() }

// Assemble 供上层复用一个证据包。
func (s *Service) Assemble(query string, hits []Hit) EvidencePack {
	return s.assembler.Assemble(query, hits)
}

// ModelID 返回生成模型标识。
func (s *Service) ModelID() string {
	if s.chat == nil {
		return "none"
	}
	return s.chat.ModelID()
}

const answerPromptFallback = "只根据给出的证据回答。证据不足时明确说资料不足，不要编造；引用编号必须来自证据。"

// Generate 用证据生成回答。没有模型时返回空串，由上层走拒答分支。
func (s *Service) Generate(ctx context.Context, question string, pack EvidencePack) (string, error) {
	if s.chat == nil {
		return "", domain.ErrModelDisabled
	}
	instruction := answerPromptFallback
	if s.prompts != nil {
		if custom := strings.TrimSpace(s.prompts.Get().KnowledgeAnswer); custom != "" {
			instruction = custom
		}
	}
	return s.chat.Chat(ctx, instruction, buildUserPrompt(question, pack), "rag_answer")
}

func buildUserPrompt(question string, pack EvidencePack) string {
	var b strings.Builder
	b.WriteString("证据：\n")
	for _, item := range pack.Items {
		b.WriteString("[")
		b.WriteString(itoa(item.Citation.Number))
		b.WriteString("] ")
		b.WriteString(item.Citation.Display())
		b.WriteString("\n")
		b.WriteString(strings.TrimSpace(item.Chunk.Content))
		b.WriteString("\n\n")
	}
	b.WriteString("问题：")
	b.WriteString(question)
	b.WriteString("\n")
	return b.String()
}

// Preview 取第一条命中的开头，用于检索调试。
func (s *Service) Preview(ctx context.Context, query string) string {
	hits, err := s.retriever.Retrieve(ctx, query, 4, nil)
	if err != nil || len(hits) == 0 {
		return ""
	}
	return text.Truncate(hits[0].Chunk.Content, 80)
}

// Verify 暴露给上层做校验。
func (s *Service) Verify(answer string, pack EvidencePack) domain.Verification {
	return s.verifier.Verify(answer, pack)
}

// Referenced 暴露给上层做引用裁剪。
func (s *Service) Referenced(answer string) map[int]bool { return s.verifier.Referenced(answer) }

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
