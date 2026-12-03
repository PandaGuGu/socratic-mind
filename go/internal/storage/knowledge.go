package storage

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/socraticmind/psychd/internal/domain"
	"github.com/socraticmind/psychd/internal/text"
)

// Knowledge 是知识库存储。
//
// 两种方言共用一套 SQL 与一套分数公式，只在两处分叉：
// 写向量时按方言编码（BLOB / pgvector 文本），召回时 PostgreSQL+pgvector 先由库排序挑候选。
// 上层端口不变，所以"换库"不影响 RAG 的任何判断。
type Knowledge struct{ db *DB }

// NewKnowledge 返回知识库存储。
func NewKnowledge(db *DB) *Knowledge { return &Knowledge{db: db} }

// Save 用一次事务写入"文档 + 块 + 证据"，旧块先删——否则改版后旧段落会永远留在索引里。
func (k *Knowledge) Save(doc domain.KnowledgeDocument, chunks []domain.Chunk, evidence []domain.EvidenceItem) error {
	tx, err := k.db.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DELETE FROM kb_evidence WHERE chunk_id IN
(SELECT id FROM kb_chunk WHERE document_id = ?)`, doc.ID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM kb_chunk WHERE document_id = ?`, doc.ID); err != nil {
		return err
	}

	_, err = tx.Exec(`INSERT INTO kb_document
(id, collection, title, source, source_url, version, language, status, created_at,
 content_hash, external_key, acl_scope, deleted_at, updated_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET
  collection=excluded.collection, title=excluded.title, source=excluded.source,
  source_url=excluded.source_url, version=excluded.version, language=excluded.language,
  status=excluded.status, content_hash=excluded.content_hash,
  external_key=excluded.external_key, acl_scope=excluded.acl_scope,
  deleted_at=excluded.deleted_at, updated_at=excluded.updated_at`,
		doc.ID, nullText(doc.Collection), doc.Title, nullText(doc.Source), nullText(doc.SourceURL),
		nullText(doc.Version), orDefault(doc.Language, "zh"), doc.Status, doc.CreatedAt.UnixNano(),
		nullText(doc.ContentHash), nullText(doc.ExternalKey), nullText(doc.ACLScope),
		nullTime(doc.DeletedAt), time.Now().UnixNano())
	if err != nil {
		return err
	}

	for _, c := range chunks {
		var vec any
		if len(c.Embedding) > 0 {
			vec = k.db.vectorArg(c.Embedding)
		}
		if _, err := tx.Exec(`INSERT INTO kb_chunk
(id, document_id, document_version_id, parent_id, chunk_index, title_path, section_path,
 content, embedding, page_start, page_end, language, is_parent)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			c.ID, c.DocumentID, c.DocumentVersionID, nullText(c.ParentID), c.Index,
			nullText(c.TitlePath), nullText(c.SectionPath), c.Content, vec,
			nullInt(c.PageStart), nullInt(c.PageEnd), orDefault(c.Language, "zh"),
			boolInt(c.Parent)); err != nil {
			return err
		}
	}
	for _, e := range evidence {
		if _, err := tx.Exec(`INSERT INTO kb_evidence
(id, chunk_id, evidence_type, condition_text, population, intervention,
 recommendation_strength, evidence_quality, limitations, review_status)
VALUES (?,?,?,?,?,?,?,?,?,?)`,
			e.ID, e.ChunkID, nullText(e.EvidenceType), nullText(e.Condition), nullText(e.Population),
			nullText(e.Intervention), nullText(e.RecommendationStrength), nullText(e.EvidenceQuality),
			joinList(e.Limitations), orDefault(e.ReviewStatus, "pending")); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (k *Knowledge) UpdateDocumentStatus(documentID, status string) error {
	_, err := k.db.sql.Exec(`UPDATE kb_document SET status = ?, updated_at = ? WHERE id = ?`,
		status, time.Now().UnixNano(), documentID)
	return err
}

const docCols = `id, collection, title, source, source_url, version, language, status,
created_at, content_hash, external_key, acl_scope, deleted_at, updated_at`

func scanDoc(row interface{ Scan(...any) error }) (domain.KnowledgeDocument, error) {
	var (
		d              domain.KnowledgeDocument
		collection     sql.NullString
		source, srcURL sql.NullString
		version, lang  sql.NullString
		created        int64
		hash, extKey   sql.NullString
		acl            sql.NullString
		deleted        sql.NullInt64
		updated        sql.NullInt64
	)
	err := row.Scan(&d.ID, &collection, &d.Title, &source, &srcURL, &version, &lang, &d.Status,
		&created, &hash, &extKey, &acl, &deleted, &updated)
	if err != nil {
		return d, err
	}
	d.Collection, d.Source, d.SourceURL = collection.String, source.String, srcURL.String
	d.Version, d.Language = version.String, lang.String
	d.CreatedAt = fromNanos(created)
	d.ContentHash, d.ExternalKey, d.ACLScope = hash.String, extKey.String, acl.String
	if deleted.Valid {
		t := fromNanos(deleted.Int64)
		d.DeletedAt = &t
	}
	if updated.Valid {
		t := fromNanos(updated.Int64)
		d.UpdatedAt = &t
	}
	return d, nil
}

func (k *Knowledge) FindDocuments() ([]domain.KnowledgeDocument, error) {
	rows, err := k.db.sql.Query(`SELECT ` + docCols + ` FROM kb_document ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.KnowledgeDocument, 0, 16)
	for rows.Next() {
		d, err := scanDoc(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (k *Knowledge) FindDocument(id string) (domain.KnowledgeDocument, error) {
	row := k.db.sql.QueryRow(`SELECT `+docCols+` FROM kb_document WHERE id = ?`, id)
	d, err := scanDoc(row)
	if errors.Is(err, sql.ErrNoRows) {
		return d, domain.ErrNotFound
	}
	return d, err
}

func (k *Knowledge) FindByExternalKey(key string) (domain.KnowledgeDocument, error) {
	row := k.db.sql.QueryRow(`SELECT `+docCols+` FROM kb_document WHERE external_key = ?`, key)
	d, err := scanDoc(row)
	if errors.Is(err, sql.ErrNoRows) {
		return d, domain.ErrNotFound
	}
	return d, err
}

// FindVisibleDocumentIDs 把权限判断放在检索之前，而不是生成之后。
func (k *Knowledge) FindVisibleDocumentIDs(scopes map[string]bool) (map[string]bool, error) {
	docs, err := k.FindDocuments()
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, d := range docs {
		if domain.Visible(d, scopes) {
			out[d.ID] = true
		}
	}
	return out, nil
}

func (k *Knowledge) DeleteChunksOf(documentID string) error {
	if _, err := k.db.sql.Exec(`DELETE FROM kb_evidence WHERE chunk_id IN
(SELECT id FROM kb_chunk WHERE document_id = ?)`, documentID); err != nil {
		return err
	}
	_, err := k.db.sql.Exec(`DELETE FROM kb_chunk WHERE document_id = ?`, documentID)
	return err
}

func (k *Knowledge) MarkDeleted(documentID string, at time.Time) error {
	_, err := k.db.sql.Exec(`UPDATE kb_document SET status = 'archived', deleted_at = ?, updated_at = ?
WHERE id = ?`, at.UnixNano(), at.UnixNano(), documentID)
	return err
}

func (k *Knowledge) UpdateACL(documentID, acl string) error {
	_, err := k.db.sql.Exec(`UPDATE kb_document SET acl_scope = ?, updated_at = ? WHERE id = ?`,
		nullText(acl), time.Now().UnixNano(), documentID)
	return err
}

func (k *Knowledge) PurgeDeletedBefore(cutoff time.Time) (int, error) {
	rows, err := k.db.sql.Query(`SELECT id FROM kb_document WHERE deleted_at IS NOT NULL AND deleted_at <= ?`,
		cutoff.UnixNano())
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if err := k.DeleteChunksOf(id); err != nil {
			return 0, err
		}
		if _, err := k.db.sql.Exec(`DELETE FROM kb_document WHERE id = ?`, id); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}

// SearchVector 做向量召回。
//
// PostgreSQL + pgvector：先让库按 <=> 距离挑候选（这一步才有 ANN 的意义），
// 再在 Go 侧用同一条余弦公式重算分数——两种库的分数因此完全一致，
// 换库不会让"同一句话检索出的排序"变样。
// SQLite（或没装 pgvector 的 PG）：直接取候选块在 Go 侧算余弦。几千块是毫秒级。
func (k *Knowledge) SearchVector(query []float32, limit int, allowed map[string]bool) ([]domain.RetrievedChunk, error) {
	if len(query) == 0 {
		return nil, nil
	}
	if k.db.dialect == DialectPostgres && k.db.hasVector {
		return k.searchVectorPG(query, limit, allowed)
	}
	chunks, err := k.childChunks(allowed)
	if err != nil {
		return nil, err
	}
	type scored struct {
		chunk domain.Chunk
		score float64
	}
	list := make([]scored, 0, len(chunks))
	for _, c := range chunks {
		if len(c.Embedding) == 0 {
			continue
		}
		s := text.Cosine(query, c.Embedding)
		list = append(list, scored{chunk: c, score: s})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].score == list[j].score {
			return list[i].chunk.ID < list[j].chunk.ID
		}
		return list[i].score > list[j].score
	})
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	out := make([]domain.RetrievedChunk, 0, len(list))
	for _, item := range list {
		out = append(out, domain.RetrievedChunk{Chunk: item.chunk, Score: item.score, Via: "vector"})
	}
	return out, nil
}

// searchVectorPG 让库先按余弦距离挑候选，再在 Go 侧重算分数。
// 取回的数量是 limit 的四倍：ACL 过滤发生在取回之后，留出余量不会因为
// "前 20 条都在别的机构的文档里"而返回空。
func (k *Knowledge) searchVectorPG(query []float32, limit int, allowed map[string]bool) ([]domain.RetrievedChunk, error) {
	if limit <= 0 {
		limit = 20
	}
	probe := limit * 4
	if probe < 40 {
		probe = 40
	}
	rows, err := k.db.sql.Query(`SELECT c.id FROM kb_chunk c
JOIN kb_document d ON d.id = c.document_id
WHERE c.is_parent = 0 AND d.status = 'published' AND d.deleted_at IS NULL AND c.embedding IS NOT NULL
ORDER BY c.embedding <=> ?::vector
LIMIT ?`, encodeVectorText(query), probe)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, probe)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	chunks, err := k.ChunksByIDs(ids)
	if err != nil {
		return nil, err
	}
	type scored struct {
		chunk domain.Chunk
		score float64
	}
	list := make([]scored, 0, len(chunks))
	for _, c := range chunks {
		if len(c.Embedding) == 0 {
			continue
		}
		if allowed != nil && !allowed[c.DocumentID] {
			continue
		}
		list = append(list, scored{chunk: c, score: text.Cosine(query, c.Embedding)})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].score == list[j].score {
			return list[i].chunk.ID < list[j].chunk.ID
		}
		return list[i].score > list[j].score
	})
	if len(list) > limit {
		list = list[:limit]
	}
	out := make([]domain.RetrievedChunk, 0, len(list))
	for _, item := range list {
		out = append(out, domain.RetrievedChunk{Chunk: item.chunk, Score: item.score, Via: "vector"})
	}
	return out, nil
}

// SearchText 是词法召回。分数为 0 的块不进候选——它们只是"同在一个库里"，不是命中。
func (k *Knowledge) SearchText(query string, limit int, allowed map[string]bool) ([]domain.RetrievedChunk, error) {
	chunks, err := k.childChunks(allowed)
	if err != nil {
		return nil, err
	}
	type scored struct {
		chunk domain.Chunk
		score float64
	}
	list := make([]scored, 0, len(chunks))
	for _, c := range chunks {
		s := text.LexicalScore(query, c.TitlePath+" "+c.SectionPath, c.Content)
		if s <= 0 {
			continue
		}
		list = append(list, scored{chunk: c, score: s})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].score == list[j].score {
			return list[i].chunk.ID < list[j].chunk.ID
		}
		return list[i].score > list[j].score
	})
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	out := make([]domain.RetrievedChunk, 0, len(list))
	for _, item := range list {
		out = append(out, domain.RetrievedChunk{Chunk: item.chunk, Score: item.score, Via: "text"})
	}
	return out, nil
}

// childChunks 读参与检索的块（is_parent = 0，且属于 published 未删除的文档）。
func (k *Knowledge) childChunks(allowed map[string]bool) ([]domain.Chunk, error) {
	rows, err := k.db.sql.Query(`SELECT c.id, c.document_id, c.document_version_id, c.parent_id,
c.chunk_index, c.title_path, c.section_path, c.content, c.embedding, c.page_start, c.page_end,
c.language, c.is_parent
FROM kb_chunk c JOIN kb_document d ON d.id = c.document_id
WHERE c.is_parent = 0 AND d.status = 'published' AND d.deleted_at IS NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.Chunk, 0, 64)
	for rows.Next() {
		c, err := scanChunk(rows)
		if err != nil {
			return nil, err
		}
		if allowed != nil && !allowed[c.DocumentID] {
			continue
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (k *Knowledge) ChunksByIDs(ids []string) ([]domain.Chunk, error) {
	out := make([]domain.Chunk, 0, len(ids))
	for _, id := range ids {
		row := k.db.sql.QueryRow(`SELECT id, document_id, document_version_id, parent_id,
chunk_index, title_path, section_path, content, embedding, page_start, page_end, language, is_parent
FROM kb_chunk WHERE id = ?`, id)
		c, err := scanChunk(row)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// ListChunks 只给管理侧看：含父块，按章节与序号排序。
func (k *Knowledge) ListChunks(documentID string) ([]domain.Chunk, error) {
	rows, err := k.db.sql.Query(`SELECT id, document_id, document_version_id, parent_id,
chunk_index, title_path, section_path, content, embedding, page_start, page_end, language, is_parent
FROM kb_chunk WHERE document_id = ?
ORDER BY section_path ASC, is_parent DESC, chunk_index ASC`, documentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.Chunk, 0, 16)
	for rows.Next() {
		c, err := scanChunk(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (k *Knowledge) EvidenceOfChunks(chunkIDs []string) ([]domain.EvidenceItem, error) {
	out := make([]domain.EvidenceItem, 0, len(chunkIDs))
	for _, id := range chunkIDs {
		var e domain.EvidenceItem
		var typ, cond, pop, interv, strength, quality, limitations sql.NullString
		err := k.db.sql.QueryRow(`SELECT id, chunk_id, evidence_type, condition_text, population,
intervention, recommendation_strength, evidence_quality, limitations, review_status
FROM kb_evidence WHERE chunk_id = ?`, id).
			Scan(&e.ID, &e.ChunkID, &typ, &cond, &pop, &interv, &strength, &quality, &limitations, &e.ReviewStatus)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		e.EvidenceType, e.Condition, e.Population = typ.String, cond.String, pop.String
		e.Intervention, e.RecommendationStrength = interv.String, strength.String
		e.EvidenceQuality = quality.String
		e.Limitations = splitList(limitations.String)
		out = append(out, e)
	}
	return out, nil
}

func (k *Knowledge) CountChunks() (int64, error) {
	var n int64
	err := k.db.sql.QueryRow(`SELECT count(*) FROM kb_chunk WHERE is_parent = 0`).Scan(&n)
	return n, err
}

func (k *Knowledge) Clear() error {
	for _, q := range []string{`DELETE FROM kb_evidence`, `DELETE FROM kb_chunk`, `DELETE FROM kb_document`} {
		if _, err := k.db.sql.Exec(q); err != nil {
			return err
		}
	}
	return nil
}

func scanChunk(row interface{ Scan(...any) error }) (domain.Chunk, error) {
	var (
		c                  domain.Chunk
		parentID           sql.NullString
		titlePath, section sql.NullString
		embedding          []byte
		pageStart, pageEnd sql.NullInt64
		language           sql.NullString
		isParent           int
	)
	err := row.Scan(&c.ID, &c.DocumentID, &c.DocumentVersionID, &parentID, &c.Index,
		&titlePath, &section, &c.Content, &embedding, &pageStart, &pageEnd, &language, &isParent)
	if err != nil {
		return c, err
	}
	c.ParentID, c.TitlePath, c.SectionPath = parentID.String, titlePath.String, section.String
	c.Language = language.String
	c.Parent = isParent == 1
	if len(embedding) > 0 {
		c.Embedding = decodeVector(embedding)
	}
	if pageStart.Valid {
		v := int(pageStart.Int64)
		c.PageStart = &v
	}
	if pageEnd.Valid {
		v := int(pageEnd.Int64)
		c.PageEnd = &v
	}
	return c, nil
}

// encodeVector 用 float32 小端字节序存向量（SQLite 档）。
func encodeVector(v []float32) []byte {
	buf := new(bytes.Buffer)
	buf.Grow(len(v) * 4)
	for _, f := range v {
		_ = binary.Write(buf, binary.LittleEndian, math.Float32bits(f))
	}
	return buf.Bytes()
}

// encodeVectorText 是 pgvector 的文本格式：[1.5,2,3]。
// 之所以不用二进制：pgx 对 vector 这个类型没有编解码器，文本是唯一两端都认的写法，
// 而它同时也让"没有 pgvector、列退化成 TEXT"的那条路不用改代码。
func encodeVectorText(v []float32) string {
	var b strings.Builder
	b.Grow(len(v) * 8)
	b.WriteByte('[')
	for i, f := range v {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(float64(f), 'g', -1, 32))
	}
	b.WriteByte(']')
	return b.String()
}

// decodeVector 同时认两种格式：二进制（SQLite）与 pgvector 文本（PostgreSQL）。
// 用首尾字符判定，而不是看列类型——调用方拿到的是 []byte，没有类型信息。
func decodeVector(raw []byte) []float32 {
	if len(raw) >= 2 && raw[0] == '[' && raw[len(raw)-1] == ']' {
		return decodeVectorText(string(raw))
	}
	n := len(raw) / 4
	out := make([]float32, n)
	for i := 0; i < n; i++ {
		bits := binary.LittleEndian.Uint32(raw[i*4:])
		out[i] = math.Float32frombits(bits)
	}
	return out
}

func decodeVectorText(raw string) []float32 {
	body := strings.TrimSuffix(strings.TrimPrefix(raw, "["), "]")
	if body == "" {
		return nil
	}
	parts := strings.Split(body, ",")
	out := make([]float32, 0, len(parts))
	for _, p := range parts {
		f, err := strconv.ParseFloat(strings.TrimSpace(p), 32)
		if err != nil {
			return out
		}
		out = append(out, float32(f))
	}
	return out
}

// vectorArg 按方言决定写库时的参数形态。
func (d *DB) vectorArg(v []float32) any {
	if d.dialect == DialectPostgres {
		return encodeVectorText(v)
	}
	return encodeVector(v)
}

func nullInt(v *int) any {
	if v == nil {
		return nil
	}
	return *v
}

func orDefault(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

func joinList(list []string) any {
	if len(list) == 0 {
		return nil
	}
	out := ""
	for i, s := range list {
		if i > 0 {
			out += "\x1f"
		}
		out += s
	}
	return out
}

func splitList(raw string) []string {
	if raw == "" {
		return nil
	}
	var out []string
	cur := ""
	for _, r := range raw {
		if r == 0x1f {
			out = append(out, cur)
			cur = ""
			continue
		}
		cur += string(r)
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

var _ domain.KnowledgeStore = (*Knowledge)(nil)
