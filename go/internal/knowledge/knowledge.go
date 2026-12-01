// Package knowledge 是入库管道：解析 Markdown → 父子块切分 → 证据抽取 → 向量化 → 落库。
package knowledge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/socraticmind/psychd/internal/domain"
	"github.com/socraticmind/psychd/internal/support"
	"github.com/socraticmind/psychd/internal/text"
)

// Section 是一个标题下的正文。
type Section struct {
	Level       int
	Heading     string
	TitlePath   string
	SectionPath string
	Body        string
}

// Parsed 是解析结果：标题可能被一级标题覆盖。
type Parsed struct {
	Title    string
	Language string
	Sections []Section
}

var headingLine = regexp.MustCompile(`^(#{1,6})\s*(.*)$`)

// ParseMarkdown 按标题层级切段，并维护"标题路径 / 章节路径"。
//
// 这里不追求完整的 Markdown 语义（表格、代码块都按正文处理）：
// 知识库要的是"这段话出自哪一节"，而不是把 Markdown 渲染出来。
func ParseMarkdown(fallbackTitle, raw string) Parsed {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	out := Parsed{Title: fallbackTitle}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	type stackItem struct {
		level   int
		heading string
	}
	var stack []stackItem
	var body strings.Builder
	currentLevel := 0
	currentHeading := ""

	flush := func() {
		content := strings.TrimSpace(body.String())
		body.Reset()
		if content == "" {
			return
		}
		titlePath := ""
		if len(stack) > 0 {
			titlePath = stack[0].heading
		}
		parts := make([]string, 0, len(stack))
		for i := 1; i < len(stack); i++ {
			parts = append(parts, stack[i].heading)
		}
		sectionPath := strings.Join(parts, " > ")
		if sectionPath == "" && len(stack) > 0 {
			sectionPath = stack[len(stack)-1].heading
		}
		out.Sections = append(out.Sections, Section{
			Level:       currentLevel,
			Heading:     currentHeading,
			TitlePath:   titlePath,
			SectionPath: sectionPath,
			Body:        content,
		})
	}

	for _, line := range strings.Split(raw, "\n") {
		if strings.HasPrefix(line, "#") {
			m := headingLine.FindStringSubmatch(line)
			if m == nil {
				body.WriteString(line + "\n")
				continue
			}
			flush()
			level := len(m[1])
			heading := strings.TrimSpace(m[2])
			if strings.TrimSpace(out.Title) == "" {
				out.Title = heading
			}
			// 一级标题即文档标题；否则第一段标题会变成"资料名"。
			if level == 1 && len(stack) == 0 {
				out.Title = heading
			}
			for len(stack) > 0 && stack[len(stack)-1].level >= level {
				stack = stack[:len(stack)-1]
			}
			stack = append(stack, stackItem{level: level, heading: heading})
			currentLevel, currentHeading = level, heading
			continue
		}
		body.WriteString(line + "\n")
	}
	flush()
	if strings.TrimSpace(out.Title) == "" {
		out.Title = fallbackTitle
	}
	return out
}

const (
	targetChars = 260
	maxChars    = 420
)

// Chunk 把每节切成一个父块 + 若干子块。
// 父块承载章节上下文（不参与向量检索），子块是可检索的最小单元。
func Chunk(documentID, versionID, language string, sections []Section) (chunks []domain.Chunk, parents, children int) {
	parentIndex, childIndex := 0, 0
	for _, section := range sections {
		parentID := support.ID("pc")
		parentContent := "# " + section.SectionPath + "\n" + section.Body
		chunks = append(chunks, domain.Chunk{
			ID: parentID, DocumentID: documentID, DocumentVersionID: versionID,
			Index: parentIndex, TitlePath: section.TitlePath, SectionPath: section.SectionPath,
			Content: parentContent, Language: language, Parent: true,
		})
		parentIndex++
		for _, para := range SplitParagraphs(section.Body) {
			chunks = append(chunks, domain.Chunk{
				ID: support.ID("c"), DocumentID: documentID, DocumentVersionID: versionID,
				ParentID: parentID, Index: childIndex, TitlePath: section.TitlePath,
				SectionPath: section.SectionPath, Content: para, Language: language,
			})
			childIndex++
		}
	}
	return chunks, parentIndex, childIndex
}

// SplitParagraphs 先按空行分块，再把相邻短块合并到目标长度。
// 列表、表格、引用各自独立成块——它们本来就是结构，不该被合并打散。
func SplitParagraphs(body string) []string {
	var blocks []string
	var cur strings.Builder
	for _, line := range strings.Split(body, "\n") {
		if strings.TrimSpace(line) == "" {
			if cur.Len() > 0 {
				blocks = append(blocks, strings.TrimSpace(cur.String()))
				cur.Reset()
			}
			continue
		}
		if cur.Len() > 0 {
			cur.WriteString("\n")
		}
		cur.WriteString(line)
	}
	if cur.Len() > 0 {
		blocks = append(blocks, strings.TrimSpace(cur.String()))
	}

	var merged []string
	var buffer strings.Builder
	for _, block := range blocks {
		if structural(block) {
			if buffer.Len() > 0 {
				merged = append(merged, strings.TrimSpace(buffer.String()))
				buffer.Reset()
			}
			merged = append(merged, block)
			continue
		}
		if buffer.Len()+len(block) > maxChars && buffer.Len() >= targetChars/2 {
			merged = append(merged, strings.TrimSpace(buffer.String()))
			buffer.Reset()
		}
		if buffer.Len() > 0 {
			buffer.WriteString("\n\n")
		}
		buffer.WriteString(block)
		if buffer.Len() >= targetChars {
			merged = append(merged, strings.TrimSpace(buffer.String()))
			buffer.Reset()
		}
	}
	if buffer.Len() > 0 {
		merged = append(merged, strings.TrimSpace(buffer.String()))
	}
	return merged
}

func structural(block string) bool {
	first := block
	if i := strings.IndexByte(block, '\n'); i >= 0 {
		first = block[:i]
	}
	first = strings.TrimSpace(first)
	if strings.HasPrefix(first, "|") || strings.HasPrefix(first, "- ") ||
		strings.HasPrefix(first, "* ") || strings.HasPrefix(first, ">") {
		return true
	}
	return orderedItem.MatchString(first)
}

var orderedItem = regexp.MustCompile(`^\d+[.)、]`)

var (
	populationPattern = regexp.MustCompile(`(成人|青少年|儿童|老年|孕妇|产后|学生|大学生|职场|患者)`)
	limitationHints   = []string{"但", "限制", "除外", "不宜", "注意", "并非", "不能替代"}
)

// ExtractEvidence 把普通文本转成带证据属性的单元。
// 抽不出的字段一律留空——不允许模型补全，这是"每条结论能指回证据"的前提。
func ExtractEvidence(c domain.Chunk, reviewStatus string) domain.EvidenceItem {
	content := c.Content
	sentences := text.Sentences(content)
	item := domain.EvidenceItem{
		ID:           support.ID("ev"),
		ChunkID:      c.ID,
		EvidenceType: classifyEvidence(content),
		Limitations:  []string{},
		ReviewStatus: reviewStatus,
	}
	for _, s := range sentences {
		if strings.Contains(s, "适用于") || strings.Contains(s, "适用范围") || strings.Contains(s, "对于") {
			item.Condition = text.Truncate(s, 160)
			break
		}
	}
	if m := populationPattern.FindStringSubmatch(content); m != nil {
		item.Population = m[1]
	}
	for _, s := range sentences {
		for _, hint := range limitationHints {
			if strings.Contains(s, hint) {
				if len(item.Limitations) < 3 {
					item.Limitations = append(item.Limitations, text.Truncate(s, 160))
				}
				break
			}
		}
	}
	return item
}

func classifyEvidence(content string) string {
	switch {
	case strings.Contains(content, "不推荐"), strings.Contains(content, "不建议"):
		return "recommendation_against"
	case strings.Contains(content, "推荐"), strings.Contains(content, "建议"):
		return "recommendation"
	case strings.Contains(content, "适用于"), strings.Contains(content, "适用范围"):
		return "scope"
	case strings.Contains(content, "定义"), strings.Contains(content, "是指"), strings.Contains(content, "指的是"):
		return "definition"
	}
	return "descriptive_text"
}

// IngestCommand 是一次入库请求。
type IngestCommand struct {
	Collection string `json:"collection"`
	Title      string `json:"title"`
	Source     string `json:"source"`
	SourceURL  string `json:"sourceUrl"`
	Language   string `json:"language"`
	Publish    bool   `json:"publish"`
	Content    string `json:"content"`
}

// IngestResult 是入库结果。
type IngestResult struct {
	DocumentID    string `json:"documentId"`
	VersionID     string `json:"versionId"`
	ParentChunks  int    `json:"parentChunks"`
	ChildChunks   int    `json:"childChunks"`
	EvidenceCount int    `json:"evidenceCount"`
	Status        string `json:"status"`
}

// Ingester 是入库服务。
type Ingester struct {
	store domain.KnowledgeStore
	embed domain.EmbeddingPort
}

// NewIngester 装配入库管道。
func NewIngester(store domain.KnowledgeStore, embed domain.EmbeddingPort) *Ingester {
	return &Ingester{store: store, embed: embed}
}

// Ingest 新建一篇文档。
func (i *Ingester) Ingest(ctx context.Context, cmd IngestCommand) (IngestResult, error) {
	status := domain.DocDraft
	if cmd.Publish {
		status = domain.DocReviewing
	}
	return i.IngestAs(ctx, cmd, support.ID("doc"), "", sha256Hex(cmd.Content), status)
}

// IngestAs 是入库的唯一实现：文档 id 由调用方定（同步时沿用旧 id）。
func (i *Ingester) IngestAs(ctx context.Context, cmd IngestCommand, documentID, externalKey, contentHash, status string) (IngestResult, error) {
	if strings.TrimSpace(cmd.Content) == "" {
		return IngestResult{}, errors.New("content 不能为空")
	}
	existing, err := i.store.FindDocument(documentID)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return IngestResult{}, err
	}
	version := nextVersion(existing.Version)
	versionID := documentID + "_" + version
	language := cmd.Language
	if language == "" {
		language = "zh"
	}
	target := status
	if target == "" {
		target = domain.DocDraft
		if cmd.Publish {
			target = domain.DocReviewing
		}
	}

	parsed := ParseMarkdown(cmd.Title, cmd.Content)
	chunks, parents, children := Chunk(documentID, versionID, language, parsed.Sections)

	evidence := make([]domain.EvidenceItem, 0, children)
	for idx := range chunks {
		if chunks[idx].Parent {
			continue
		}
		retrievalText := chunks[idx].TitlePath + " " + chunks[idx].SectionPath + "\n" + chunks[idx].Content
		vec, err := i.embed.Embed(ctx, retrievalText)
		if err != nil {
			return IngestResult{}, fmt.Errorf("向量化失败：%w", err)
		}
		chunks[idx].Embedding = vec
		evidence = append(evidence, ExtractEvidence(chunks[idx], "pending"))
	}

	source := cmd.Source
	if source == "" {
		source = "未标注来源"
	}
	doc := domain.KnowledgeDocument{
		ID:          documentID,
		Collection:  cmd.Collection,
		Title:       parsed.Title,
		Source:      source,
		SourceURL:   cmd.SourceURL,
		Version:     version,
		Language:    language,
		Status:      target,
		CreatedAt:   existing.CreatedAt,
		ACLScope:    existing.ACLScope,
		ContentHash: contentHash,
		ExternalKey: externalKey,
	}
	if existing.ID == "" || existing.CreatedAt.IsZero() {
		doc.CreatedAt = nowUTC()
	}
	if err := i.store.Save(doc, chunks, evidence); err != nil {
		return IngestResult{}, err
	}
	return IngestResult{
		DocumentID: documentID, VersionID: versionID,
		ParentChunks: parents, ChildChunks: children,
		EvidenceCount: len(evidence), Status: target,
	}, nil
}

// SyncResult 是同步结果。
type SyncResult struct {
	DocumentID  string `json:"documentId"`
	Action      string `json:"action"`
	Changed     bool   `json:"changed"`
	NeedsReview bool   `json:"needsReview"`
	Status      string `json:"status"`
	Version     string `json:"version"`
	ChildChunks int    `json:"childChunks"`
}

// Sync 按外部键增量同步：内容没变就不重新切分与向量化。
func (i *Ingester) Sync(ctx context.Context, externalKey string, cmd IngestCommand) (SyncResult, error) {
	if strings.TrimSpace(externalKey) == "" {
		return SyncResult{}, errors.New("externalKey 不能为空：没有它就无法判断是同一篇资料")
	}
	if strings.TrimSpace(cmd.Content) == "" {
		return SyncResult{}, errors.New("content 不能为空")
	}
	hash := sha256Hex(cmd.Content)
	existing, err := i.store.FindByExternalKey(externalKey)
	if errors.Is(err, domain.ErrNotFound) {
		res, err := i.IngestAs(ctx, cmd, support.ID("doc"), externalKey, hash, "")
		if err != nil {
			return SyncResult{}, err
		}
		return SyncResult{DocumentID: res.DocumentID, Action: "created", Changed: true,
			NeedsReview: true, Status: res.Status, Version: versionOf(res.VersionID),
			ChildChunks: res.ChildChunks}, nil
	}
	if err != nil {
		return SyncResult{}, err
	}
	if !existing.Deleted() && hash == existing.ContentHash {
		return SyncResult{DocumentID: existing.ID, Action: "unchanged", Changed: false,
			NeedsReview: false, Status: existing.Status, Version: existing.Version}, nil
	}
	if err := i.store.DeleteChunksOf(existing.ID); err != nil {
		return SyncResult{}, err
	}
	res, err := i.IngestAs(ctx, cmd, existing.ID, externalKey, hash, domain.DocReviewing)
	if err != nil {
		return SyncResult{}, err
	}
	return SyncResult{DocumentID: existing.ID, Action: "updated", Changed: true, NeedsReview: true,
		Status: res.Status, Version: versionOf(res.VersionID), ChildChunks: res.ChildChunks}, nil
}

func nextVersion(current string) string {
	if strings.TrimSpace(current) == "" {
		return "v1"
	}
	n := 0
	for _, r := range current {
		if r >= '0' && r <= '9' {
			n = n*10 + int(r-'0')
		}
	}
	return "v" + itoa(n+1)
}

func versionOf(versionID string) string {
	if i := strings.LastIndex(versionID, "_"); i >= 0 && i < len(versionID)-1 {
		return versionID[i+1:]
	}
	return versionID
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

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

func nowUTC() (t time.Time) { return time.Now().UTC() }
