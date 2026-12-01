package domain

import (
	"context"
	"time"
)

// AccountStore 是账号端口。
type AccountStore interface {
	FindByID(id string) (Account, error)
	FindByEmail(email string) (Account, error)
	Save(a Account) error
	TouchLogin(id string, at time.Time) error
	UpdateSecurity(a Account) error
	FindAll() ([]Account, error)
	FindContact(accountID string) (EmergencyContact, error)
	SaveContact(accountID string, c EmergencyContact) error
	Delete(id string) error
}

// OrgStore 是组织与后台登录端口：租户 → 团队 → 成员，外加会话与登录留痕。
type OrgStore interface {
	CreateTenant(name string) (Tenant, error)
	CreateTeam(tenantID, name string) (Team, error)
	CreateMember(tenantID, teamID, name, role string) (Member, string, error)
	CreateMemberWithToken(tenantID, teamID, name, role, rawToken string) (Member, string, error)
	Tenants() ([]Tenant, error)
	Teams(tenantID string) ([]Team, error)
	Members(tenantID string) ([]Member, error)
	FindByToken(rawToken string) (Operator, error)
	RevokeMember(id string) (bool, error)
	TeamExists(tenantID, teamID string) (bool, error)
	IsEmpty() (bool, error)

	Credential(username string) (Credential, error)
	CredentialByMember(memberID string) (Credential, error)
	UsernameOf(memberID string) (string, error)
	SetCredential(memberID, username, passwordHash string) error
	UpdatePassword(memberID, hash string) error

	CreateSession(memberID, csrf string, expiresAt time.Time) (string, error)
	FindSession(rawSID string) (SessionInfo, error)
	RevokeSession(rawSID string) (bool, error)
	RevokeSessionsOf(memberID string) error
	BumpEpoch(memberID string) error
	RecordLogin(username string, ok bool, reason string) error
	LoginAttempts(limit int) ([]LoginAttempt, error)
	Bootstrap(tenantID, username, passwordHash string) error
}

// ShareLinkStore 是一次性分享链接端口。
type ShareLinkStore interface {
	Save(l ShareLink) error
	Find(tokenHash string) (ShareLink, error)
	MarkUsed(tokenHash string, at time.Time) (bool, error)
	RevokeBySession(sessionID, ownerUserID string, at time.Time) (int, error)
}

// EvalStore 是在线评测端口。
type EvalStore interface {
	Record(o QueryOutcome) error
	Recent(since time.Time) ([]QueryOutcome, error)
	AddBadCase(query, answer, reason, source string) (BadCase, error)
	BadCases(unresolvedOnly bool) ([]BadCase, error)
	ResolveBadCase(id string) (bool, error)
	OpenBadCases() int
	Clear() error
}

// KnowledgeStore 是知识库端口。RAG 只依赖它，不依赖具体数据库。
type KnowledgeStore interface {
	Save(doc KnowledgeDocument, chunks []Chunk, evidence []EvidenceItem) error
	UpdateDocumentStatus(documentID, status string) error
	FindDocuments() ([]KnowledgeDocument, error)
	FindDocument(id string) (KnowledgeDocument, error)
	FindByExternalKey(key string) (KnowledgeDocument, error)
	FindVisibleDocumentIDs(scopes map[string]bool) (map[string]bool, error)
	DeleteChunksOf(documentID string) error
	MarkDeleted(documentID string, at time.Time) error
	UpdateACL(documentID, acl string) error
	PurgeDeletedBefore(cutoff time.Time) (int, error)

	SearchVector(query []float32, limit int, allowed map[string]bool) ([]RetrievedChunk, error)
	SearchText(query string, limit int, allowed map[string]bool) ([]RetrievedChunk, error)
	ChunksByIDs(ids []string) ([]Chunk, error)
	ListChunks(documentID string) ([]Chunk, error)
	EvidenceOfChunks(chunkIDs []string) ([]EvidenceItem, error)
	CountChunks() (int64, error)
	Clear() error
}

// RerankPort 是重排端口。none/lexical/fixture/http 都实现它。
type RerankPort interface {
	ModelID() string
	Active() bool
	BlendWithPrior() bool
	// Score 返回与 passages 等长的分数；某个位置为负表示"没有判断"。
	Score(query string, passages []string) ([]float64, error)
}

// PromptConfig 是可运营的话术。
type PromptConfig struct {
	Version         int    `json:"version"`
	UpdatedAt       string `json:"updatedAt,omitempty"`
	UpdatedBy       string `json:"updatedBy,omitempty"`
	FreeChat        string `json:"freeChat"`
	KnowledgeAnswer string `json:"knowledgeAnswer"`
	KnowledgeTopK   int    `json:"knowledgeTopK"`
	FreeGreeting    string `json:"freeGreeting"`
}

// PromptSettings 是"取当前话术"的端口，实现方负责热加载。
type PromptSettings interface {
	Get() PromptConfig
}

// EmbeddingPort 已在 ports.go 定义（Embed/ Dimension）。这里补一个模型标识的口径说明：
// 向量维度只有这一个来源，必须与 embedding 模型的实际输出一致（哈希桩 256 / bge-m3 1024）。

// EmbeddingModelID 让适配器能报告自己是桩还是真模型——证据充分性的判定要区分这两者。
type EmbeddingModelID interface {
	ModelID() string
}

var _ = context.Background // 保留 context 依赖，便于后续加超时端口
