package domain

import (
	"strings"
	"time"
)

// 文档状态。未到 published 的文档不得进入检索候选集。
const (
	DocDraft     = "draft"
	DocReviewing = "reviewing"
	DocPublished = "published"
	DocArchived  = "archived"
)

// KnowledgeDocument 是一篇资料。后四个字段是一组"生命周期 + 权限"契约：
// 内容指纹用于跳过重复向量化；外部键用于同步时认定同一篇；ACL 决定谁能在检索里看到它；
// 软删除让删错的资料还能捞回来。
type KnowledgeDocument struct {
	ID          string     `json:"id"`
	Collection  string     `json:"collection,omitempty"`
	Title       string     `json:"title"`
	Source      string     `json:"source,omitempty"`
	SourceURL   string     `json:"sourceUrl,omitempty"`
	Version     string     `json:"version,omitempty"`
	Language    string     `json:"language,omitempty"`
	Status      string     `json:"status"`
	CreatedAt   time.Time  `json:"createdAt"`
	ACLScope    string     `json:"aclScope,omitempty"`
	ContentHash string     `json:"contentHash,omitempty"`
	ExternalKey string     `json:"externalKey,omitempty"`
	DeletedAt   *time.Time `json:"deletedAt,omitempty"`
	UpdatedAt   *time.Time `json:"updatedAt,omitempty"`
}

// Deleted 判断是否已软删除。
func (d KnowledgeDocument) Deleted() bool { return d.DeletedAt != nil }

// Chunk 是知识块。父子两级：父块承载章节上下文，子块是可检索的最小单元。
type Chunk struct {
	ID                string    `json:"id"`
	DocumentID        string    `json:"documentId"`
	DocumentVersionID string    `json:"documentVersionId"`
	ParentID          string    `json:"parentId,omitempty"`
	Index             int       `json:"index"`
	TitlePath         string    `json:"titlePath,omitempty"`
	SectionPath       string    `json:"sectionPath,omitempty"`
	Content           string    `json:"content"`
	Embedding         []float32 `json:"-"`
	PageStart         *int      `json:"pageStart,omitempty"`
	PageEnd           *int      `json:"pageEnd,omitempty"`
	Language          string    `json:"language,omitempty"`
	Parent            bool      `json:"parent"`
}

// Location 是"这篇在哪一段"的一行描述，用于引用展示。
func (c Chunk) Location() string {
	parts := make([]string, 0, 3)
	if c.TitlePath != "" {
		parts = append(parts, c.TitlePath)
	}
	if c.SectionPath != "" {
		parts = append(parts, c.SectionPath)
	}
	if c.PageStart != nil {
		parts = append(parts, "P."+itoa(*c.PageStart))
	}
	return strings.Join(parts, " · ")
}

// EvidenceItem 把普通文本转成带证据属性的知识单元。无法确认的字段一律空——不允许模型补全。
type EvidenceItem struct {
	ID                     string   `json:"id"`
	ChunkID                string   `json:"chunkId"`
	EvidenceType           string   `json:"evidenceType,omitempty"`
	Condition              string   `json:"condition,omitempty"`
	Population             string   `json:"population,omitempty"`
	Intervention           string   `json:"intervention,omitempty"`
	RecommendationStrength string   `json:"recommendationStrength,omitempty"`
	EvidenceQuality        string   `json:"evidenceQuality,omitempty"`
	Limitations            []string `json:"limitations,omitempty"`
	ReviewStatus           string   `json:"reviewStatus"`
}

// PlainEvidence 是抽不出结构化字段时的兜底。
func PlainEvidence(id, chunkID, status string) EvidenceItem {
	return EvidenceItem{ID: id, ChunkID: chunkID, EvidenceType: "descriptive_text",
		Limitations: []string{}, ReviewStatus: status}
}

// Citation 是回答里第 n 条引用指向哪一条证据、哪一页。
type Citation struct {
	Number        int    `json:"number"`
	EvidenceID    string `json:"evidenceId"`
	ChunkID       string `json:"chunkId"`
	DocumentID    string `json:"documentId"`
	DocumentTitle string `json:"documentTitle,omitempty"`
	Source        string `json:"source,omitempty"`
	Page          *int   `json:"page,omitempty"`
	Section       string `json:"section,omitempty"`
	SourceURL     string `json:"sourceUrl,omitempty"`
}

// Display 是引用在页面上的那一行。
func (c Citation) Display() string {
	sb := strings.Builder{}
	if c.DocumentTitle == "" {
		sb.WriteString("未命名资料")
	} else {
		sb.WriteString(c.DocumentTitle)
	}
	if c.Section != "" {
		sb.WriteString(" · " + c.Section)
	}
	if c.Page != nil {
		sb.WriteString(" · P." + itoa(*c.Page))
	}
	return sb.String()
}

// RetrievedChunk 是召回结果。
type RetrievedChunk struct {
	Chunk Chunk
	Score float64
	Via   string
}

// Verification 是引用校验的结果。
type Verification struct {
	AllCitationsValid   bool     `json:"allCitationsValid"`
	CitationCoverage    float64  `json:"citationCoverage"`
	InvalidCitationNums []int    `json:"invalidCitationNums"`
	UnsupportedClaims   []string `json:"unsupportedClaims"`
}

// EmptyVerification 是"没有校验过"的取值。
func EmptyVerification() Verification {
	return Verification{AllCitationsValid: true, CitationCoverage: 0,
		InvalidCitationNums: []int{}, UnsupportedClaims: []string{}}
}

// 回答状态。
const (
	AnswerAnswered     = "answered"
	AnswerInsufficient = "insufficient_evidence"
)

// RagAnswer 是一次知识问答的完整结果：结论、引用、证据、校验、轨迹。
type RagAnswer struct {
	Query        string         `json:"query"`
	Status       string         `json:"status"`
	Answer       string         `json:"answer"`
	Citations    []Citation     `json:"citations"`
	Evidence     []EvidenceItem `json:"evidence"`
	Verification Verification   `json:"verification"`
	GeneratedBy  string         `json:"generatedBy"`
	Trace        []string       `json:"trace"`
}

// QueryOutcome 是评测留痕的一条：每轮一条，用来算回答率、拒答率、引用有效率与延迟分位。
type QueryOutcome struct {
	Query          string    `json:"query"`
	Status         string    `json:"status"`
	Sufficient     bool      `json:"sufficient"`
	CitationsValid bool      `json:"citationsValid"`
	Coverage       float64   `json:"coverage"`
	Hits           int       `json:"hits"`
	LatencyMs      int64     `json:"latencyMs"`
	At             time.Time `json:"at"`
}

// BadCase 是待复核样本。来源只有 auto 与 manual 两种，都要记。
type BadCase struct {
	ID         string     `json:"id"`
	Query      string     `json:"query"`
	Answer     string     `json:"answer,omitempty"`
	Reason     string     `json:"reason,omitempty"`
	Source     string     `json:"source"`
	CreatedAt  time.Time  `json:"createdAt"`
	Resolved   bool       `json:"resolved"`
	ResolvedAt *time.Time `json:"resolvedAt,omitempty"`
}

const (
	BadCaseAuto   = "auto"
	BadCaseManual = "manual"
)

// EvalSummary 刻意不合成一个"总分"：那只会让人以为系统在变好，而看不出哪一段在变差。
type EvalSummary struct {
	Days              int            `json:"days"`
	Total             int            `json:"total"`
	Answered          int            `json:"answered"`
	Refused           int            `json:"refused"`
	Failed            int            `json:"failed"`
	AnsweredRate      float64        `json:"answeredRate"`
	RefusalRate       float64        `json:"refusalRate"`
	CitationValidRate float64        `json:"citationValidRate"`
	P50LatencyMs      int64          `json:"p50LatencyMs"`
	P95LatencyMs      int64          `json:"p95LatencyMs"`
	OpenBadCases      int            `json:"openBadCases"`
	ByStatus          map[string]int `json:"byStatus"`
	TopRefusedQueries []string       `json:"topRefusedQueries"`
	TopUncitedQueries []string       `json:"topUncitedQueries"`
}

// ShareLink 是一次性分享链接。只存 token 摘要，不存明文。
type ShareLink struct {
	TokenHash   string     `json:"-"`
	SessionID   string     `json:"sessionId"`
	OwnerUserID string     `json:"ownerUserId"`
	CreatedAt   time.Time  `json:"createdAt"`
	ExpiresAt   time.Time  `json:"expiresAt"`
	UsedAt      *time.Time `json:"usedAt,omitempty"`
	RevokedAt   *time.Time `json:"revokedAt,omitempty"`
}

// Usable 判断链接还能不能打开：过期、已用、已撤销都表现为"不再可用"。
func (l ShareLink) Usable(now time.Time) bool {
	return l.UsedAt == nil && l.RevokedAt == nil && l.ExpiresAt.After(now)
}

// Visible 判断一篇文档能否进入某人的检索候选集。
func Visible(doc KnowledgeDocument, scopes map[string]bool) bool {
	if doc.Status != DocPublished || doc.Deleted() {
		return false
	}
	if scopes == nil {
		return true
	}
	if strings.TrimSpace(doc.ACLScope) == "" {
		return true
	}
	for _, part := range strings.FieldsFunc(doc.ACLScope, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n'
	}) {
		if scopes[part] {
			return true
		}
	}
	return false
}

// NormalizeACL 归一化可见范围：去重、逗号连接；空串表示公开。
func NormalizeACL(raw string) string {
	seen := make([]string, 0, 4)
	mark := map[string]bool{}
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n'
	}) {
		if part != "" && !mark[part] {
			mark[part] = true
			seen = append(seen, part)
		}
	}
	return strings.Join(seen, ",")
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
