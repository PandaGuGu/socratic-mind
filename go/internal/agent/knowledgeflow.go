package agent

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/socraticmind/psychd/internal/domain"
	"github.com/socraticmind/psychd/internal/rag"
	"github.com/socraticmind/psychd/internal/text"
)

// 知识问答的默认条数。
const defaultTopK = 4

// SelfRefusal 判断模型是不是自己说了"资料不足"。
//
// 不能只靠提示词自觉：模型说"未提及"时，状态必须改判为拒答，
// 否则页面会把它当成一条有出处的回答展示。
func SelfRefusal(answer string) bool {
	if answer == "" {
		return false
	}
	head := strings.TrimLeft(strings.TrimSpace(answer), " \t\n\"“”‘’「」『』()（）[]【】。，、！？!?.,:：;；-—")
	for _, marker := range []string{"现有资料不足", "资料不足", "不足以回答", "无法回答",
		"提供的证据未提及", "未提及", "没有相关信息"} {
		if strings.HasPrefix(head, marker) {
			return true
		}
	}
	return false
}

// KnowledgeFlow 是知识问答的编排：分类 → 改写 → 检索 → 证据 → 生成 → 校验 → 留痕。
type KnowledgeFlow struct {
	service *rag.Service
	store   domain.KnowledgeStore
	eval    *OnlineEval
	prompts domain.PromptSettings
}

// NewKnowledgeFlow 装配知识问答。
func NewKnowledgeFlow(service *rag.Service, store domain.KnowledgeStore, eval *OnlineEval, prompts domain.PromptSettings) *KnowledgeFlow {
	return &KnowledgeFlow{service: service, store: store, eval: eval, prompts: prompts}
}

// Run 回答一个问题。证据不够或引用不成立时返回拒答，而不是硬答。
func (k *KnowledgeFlow) Run(ctx context.Context, question string, scopes map[string]bool) domain.RagAnswer {
	start := time.Now()
	trace := make([]string, 0, 8)

	kind := rag.Classify(question)
	trace = append(trace, "classify_query → "+kind)
	rewritten := rag.Rewrite(question)
	trace = append(trace, "rewrite_query → "+text.Truncate(rewritten, 40))

	topK := defaultTopK
	if k.prompts != nil {
		if v := k.prompts.Get().KnowledgeTopK; v > 0 {
			topK = v
		}
	}
	if topK > 20 {
		topK = 20
	}

	hits, err := k.service.Retrieve(ctx, rewritten, topK, scopes)
	if err != nil {
		trace = append(trace, "retrieve_evidence → error: "+err.Error())
		answer := domain.RagAnswer{Query: question, Status: domain.AnswerInsufficient,
			Answer: "检索这一步没有成功，暂时不能给出有出处的回答。", Citations: []domain.Citation{},
			Evidence: []domain.EvidenceItem{}, Verification: domain.EmptyVerification(),
			GeneratedBy: k.service.ModelID(), Trace: trace}
		k.record(answer, "", nil, time.Since(start).Milliseconds())
		return answer
	}
	trace = append(trace, "retrieve_evidence → "+itoa(len(hits))+" hits")
	trace = append(trace, "rerank → "+k.service.RerankModelID())

	pack := k.service.Assemble(rewritten, hits)
	trace = append(trace, "evaluate_evidence → sufficient="+boolText(pack.Sufficient)+" ("+pack.Reason+")")

	if !pack.Sufficient {
		trace = append(trace, "branch → insufficient", "format_response")
		answer := domain.RagAnswer{Query: question, Status: domain.AnswerInsufficient,
			Answer: insufficientAnswer(pack), Citations: []domain.Citation{},
			Evidence: evidenceOf(pack), Verification: domain.EmptyVerification(),
			GeneratedBy: k.service.ModelID(), Trace: trace}
		k.record(answer, "", &pack, time.Since(start).Milliseconds())
		return answer
	}

	generated, genErr := k.service.Generate(ctx, question, pack)
	if genErr != nil {
		trace = append(trace, "generate_answer → failed: "+genErr.Error())
		if strings.Contains(genErr.Error(), "模型未启用") {
			// 证据够但没接模型：明说"检索到了、没生成"，而不是说"资料不足"。
			trace = append(trace, "format_response")
			answer := domain.RagAnswer{Query: question, Status: domain.AnswerInsufficient,
				Answer: modelMissingAnswer(pack), Citations: []domain.Citation{},
				Evidence: evidenceOf(pack), Verification: domain.EmptyVerification(),
				GeneratedBy: "none", Trace: trace}
			k.record(answer, "", &pack, time.Since(start).Milliseconds())
			return answer
		}
		trace = append(trace, "format_response")
		answer := domain.RagAnswer{Query: question, Status: domain.AnswerInsufficient,
			Answer: insufficientAnswer(pack), Citations: []domain.Citation{},
			Evidence: evidenceOf(pack), Verification: domain.EmptyVerification(),
			GeneratedBy: k.service.ModelID(), Trace: trace}
		k.record(answer, "", &pack, time.Since(start).Milliseconds())
		return answer
	}
	trace = append(trace, "generate_answer → "+itoa(len([]rune(generated)))+" chars, by "+k.service.ModelID())

	if SelfRefusal(generated) {
		trace = append(trace, "branch → model_self_refusal", "format_response")
		answer := domain.RagAnswer{Query: question, Status: domain.AnswerInsufficient,
			Answer: generated, Citations: []domain.Citation{},
			Evidence: evidenceOf(pack), Verification: domain.EmptyVerification(),
			GeneratedBy: k.service.ModelID(), Trace: trace}
		k.record(answer, generated, &pack, time.Since(start).Milliseconds())
		return answer
	}

	verification := k.service.Verify(generated, pack)
	trace = append(trace, "verify_citations → valid="+boolText(verification.AllCitationsValid)+
		" coverage="+floatText(verification.CitationCoverage))

	used := k.service.Referenced(generated)
	var citations []domain.Citation
	if len(used) == 0 {
		for _, item := range pack.Items {
			citations = append(citations, item.Citation)
		}
	} else {
		for _, item := range pack.Items {
			if used[item.Citation.Number] {
				citations = append(citations, item.Citation)
			}
		}
	}
	trace = append(trace, "format_response")
	answer := domain.RagAnswer{Query: question, Status: domain.AnswerAnswered,
		Answer: generated, Citations: citations, Evidence: evidenceOf(pack),
		Verification: verification, GeneratedBy: k.service.ModelID(), Trace: trace}
	k.record(answer, generated, &pack, time.Since(start).Milliseconds())
	return answer
}

func (k *KnowledgeFlow) record(answer domain.RagAnswer, answerText string, pack *rag.EvidencePack, latencyMs int64) {
	if k.eval == nil {
		return
	}
	sufficient := pack != nil && pack.Sufficient
	hits := 0
	if pack != nil {
		hits = len(pack.Items)
	}
	outcome := domain.QueryOutcome{
		Query: answer.Query, Status: answer.Status, Sufficient: sufficient,
		CitationsValid: answer.Status == domain.AnswerAnswered && answer.Verification.AllCitationsValid,
		Coverage:       answer.Verification.CitationCoverage,
		Hits:           hits, LatencyMs: 0, At: time.Now().UTC(),
	}
	k.eval.Record(outcome, answerText)
}

// SearchHit 是检索接口返回的一条。
type SearchHit struct {
	ChunkID     string  `json:"chunkId"`
	DocumentID  string  `json:"documentId"`
	Title       string  `json:"title"`
	Section     string  `json:"section,omitempty"`
	Score       float64 `json:"score"`
	VectorScore float64 `json:"vectorScore"`
	TextScore   float64 `json:"textScore"`
	Via         string  `json:"via"`
	Preview     string  `json:"preview"`
}

// SearchResult 是检索接口的完整结果。
type SearchResult struct {
	Query     string      `json:"query"`
	Type      string      `json:"type"`
	Rewritten string      `json:"rewritten"`
	Hits      []SearchHit `json:"hits"`
}

// Search 只检索、不生成，用于后台核对"为什么这条被召回"。
func (k *KnowledgeFlow) Search(ctx context.Context, question string, topK int, scopes map[string]bool) SearchResult {
	kind := rag.Classify(question)
	rewritten := rag.Rewrite(question)
	if topK < 1 {
		topK = 1
	}
	if topK > 20 {
		topK = 20
	}
	hits, _ := k.service.Retrieve(ctx, rewritten, topK, scopes)
	out := SearchResult{Query: question, Type: kind, Rewritten: rewritten, Hits: make([]SearchHit, 0, len(hits))}
	for _, h := range hits {
		title := "-"
		if doc, err := k.store.FindDocument(h.Chunk.DocumentID); err == nil && doc.Title != "" {
			title = doc.Title
		}
		out.Hits = append(out.Hits, SearchHit{
			ChunkID: h.Chunk.ID, DocumentID: h.Chunk.DocumentID, Title: title,
			Section: h.Chunk.SectionPath, Score: round4(h.Score),
			VectorScore: round4(h.VectorScore), TextScore: round4(h.TextScore), Via: h.Via,
			Preview: text.Truncate(h.Chunk.Content, 60),
		})
	}
	return out
}

// modelMissingAnswer 用于"检索到了但没有生成模型"：把检索结果摊开，让人知道管道通了。
func modelMissingAnswer(pack rag.EvidencePack) string {
	var b strings.Builder
	b.WriteString("检索到了相关资料，但这一版还没有接入生成模型，所以不能给出成句的回答。\n\n")
	for i, item := range pack.Items {
		if i >= 2 {
			break
		}
		b.WriteString("· " + item.Citation.Display() + "\n")
		b.WriteString("  " + text.Truncate(item.Chunk.Content, 80) + "\n")
	}
	b.WriteString("\n接上模型（PSYCH_CHAT_URL）之后，这里会是一段带引用的回答。")
	return b.String()
}

func insufficientAnswer(pack rag.EvidencePack) string {
	var b strings.Builder
	b.WriteString("现有资料不足以回答这一点。\n\n")
	b.WriteString("原因：" + pack.Reason + "。\n")
	if len(pack.Items) > 0 {
		b.WriteString("最接近的内容是这份资料的相关段落，但它不能直接支持结论：\n")
		b.WriteString("· " + pack.Items[0].Citation.Display() + "\n")
	}
	b.WriteString("\n可以换个问法，或到知识库里补一份对应资料。")
	return b.String()
}

func evidenceOf(pack rag.EvidencePack) []domain.EvidenceItem {
	out := make([]domain.EvidenceItem, 0, len(pack.Items))
	for _, item := range pack.Items {
		out = append(out, item.Evidence)
	}
	return out
}

func round4(v float64) float64 {
	return float64(int(v*10000+0.5)) / 10000
}

func boolText(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

func floatText(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// ---- 在线评测 ----

// OnlineEval 把"每一轮到底发生了什么"留痕，并把可疑样本挑出来。
type OnlineEval struct {
	store domain.EvalStore
}

// NewOnlineEval 装配评测服务。
func NewOnlineEval(store domain.EvalStore) *OnlineEval { return &OnlineEval{store: store} }

// Record 记一轮；可疑就顺手开一条待复核。
func (e *OnlineEval) Record(o domain.QueryOutcome, answerText string) {
	if e.store == nil {
		return
	}
	_ = e.store.Record(o)
	reason := ""
	switch {
	case o.Status == "error":
		reason = "pipeline_error"
	case o.Status == domain.AnswerInsufficient:
		reason = "insufficient_evidence"
	case !o.CitationsValid:
		reason = "citation_invalid"
	}
	if reason == "" {
		return
	}
	// 同一个问题只开一条，避免同一个坑被记几十遍。
	for _, b := range e.mustBadCases(true) {
		if b.Query == o.Query {
			return
		}
	}
	_, _ = e.store.AddBadCase(o.Query, answerText, reason, domain.BadCaseAuto)
}

func (e *OnlineEval) mustBadCases(unresolved bool) []domain.BadCase {
	if e.store == nil {
		return nil
	}
	list, _ := e.store.BadCases(unresolved)
	return list
}

// Summarize 算一段时间的指标。刻意不合成"总分"。
func (e *OnlineEval) Summarize(days int) domain.EvalSummary {
	if days < 1 {
		days = 1
	}
	since := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	all, _ := e.store.Recent(since)

	answered, refused := 0, 0
	validCitations, answeredTotal := 0, 0
	byStatus := map[string]int{}
	latencies := make([]int64, 0, len(all))
	for _, o := range all {
		byStatus[o.Status]++
		latencies = append(latencies, o.LatencyMs)
		switch o.Status {
		case domain.AnswerAnswered:
			answered++
			answeredTotal++
			if o.CitationsValid {
				validCitations++
			}
		case domain.AnswerInsufficient:
			refused++
		}
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })

	refusedQueries := topQueries(all, func(o domain.QueryOutcome) bool {
		return o.Status == domain.AnswerInsufficient
	})
	uncitedQueries := topQueries(all, func(o domain.QueryOutcome) bool {
		return o.Status == domain.AnswerAnswered && !o.CitationsValid
	})

	return domain.EvalSummary{
		Days: days, Total: len(all), Answered: answered, Refused: refused,
		Failed:            len(all) - answered - refused,
		AnsweredRate:      rate(answered, len(all)),
		RefusalRate:       rate(refused, len(all)),
		CitationValidRate: rate(validCitations, answeredTotal),
		P50LatencyMs:      percentile(latencies, 50),
		P95LatencyMs:      percentile(latencies, 95),
		OpenBadCases:      e.store.OpenBadCases(),
		ByStatus:          byStatus,
		TopRefusedQueries: refusedQueries,
		TopUncitedQueries: uncitedQueries,
	}
}

// Sample 均匀抽几条出来给人看。
func (e *OnlineEval) Sample(days, n int) []domain.QueryOutcome {
	if days < 1 {
		days = 1
	}
	all, _ := e.store.Recent(time.Now().Add(-time.Duration(days) * 24 * time.Hour))
	if len(all) == 0 || n <= 0 {
		return []domain.QueryOutcome{}
	}
	step := len(all) / n
	if step < 1 {
		step = 1
	}
	out := make([]domain.QueryOutcome, 0, n)
	for i := 0; i < len(all) && len(out) < n; i += step {
		out = append(out, all[i])
	}
	return out
}

// BadCases 列出待复核样本。
func (e *OnlineEval) BadCases(unresolvedOnly bool) []domain.BadCase {
	list, _ := e.store.BadCases(unresolvedOnly)
	if list == nil {
		return []domain.BadCase{}
	}
	return list
}

// Resolve 标记一条已处理。
func (e *OnlineEval) Resolve(id string) bool {
	ok, _ := e.store.ResolveBadCase(id)
	return ok
}

// Report 人工点出的一条可疑样本。
func (e *OnlineEval) Report(query, answer, note string) domain.BadCase {
	if note == "" {
		note = "manual"
	}
	b, _ := e.store.AddBadCase(query, answer, note, domain.BadCaseManual)
	return b
}

func rate(part, total int) float64 {
	if total == 0 {
		return 0
	}
	return float64(int(float64(part)/float64(total)*1000+0.5)) / 1000
}

func percentile(sorted []int64, p int) int64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := (p*len(sorted)+99)/100 - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func topQueries(all []domain.QueryOutcome, keep func(domain.QueryOutcome) bool) []string {
	counts := map[string]int{}
	for _, o := range all {
		if keep(o) {
			counts[o.Query]++
		}
	}
	type kv struct {
		key string
		n   int
	}
	list := make([]kv, 0, len(counts))
	for k, n := range counts {
		list = append(list, kv{k, n})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].n != list[j].n {
			return list[i].n > list[j].n
		}
		return list[i].key < list[j].key
	})
	out := make([]string, 0, 5)
	for i := 0; i < len(list) && i < 5; i++ {
		out = append(out, list[i].key)
	}
	return out
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
