package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/socraticmind/psychd/internal/domain"
	"github.com/socraticmind/psychd/internal/knowledge"
	"github.com/socraticmind/psychd/internal/text"
)

// ---- 知识库管理 ----

func (s *Server) knowledgeStats(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermOpsContent); !ok {
		return
	}
	e := s.ext()
	docs, _ := e.Knowledge.FindDocuments()
	count, _ := e.Knowledge.CountChunks()
	byStatus := map[string]int{}
	for _, d := range docs {
		byStatus[d.Status]++
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"documents": len(docs), "chunks": count, "byStatus": byStatus,
		"reviewed": s.reviewedCount(),
	})
}

func (s *Server) reviewedCount() int {
	e := s.ext()
	if e == nil || e.Reviews == nil {
		return 0
	}
	list, err := e.Reviews.All()
	if err != nil {
		return 0
	}
	return len(list)
}

func (s *Server) knowledgeDocuments(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermOpsContent); !ok {
		return
	}
	e := s.ext()
	docs, err := e.Knowledge.FindDocuments()
	if err != nil {
		writeError(w, err)
		return
	}
	out := make([]map[string]any, 0, len(docs))
	for _, d := range docs {
		row := map[string]any{
			"id": d.ID, "title": d.Title, "source": d.Source, "status": d.Status,
			"version": d.Version, "collection": d.Collection, "language": d.Language,
			"aclScope": d.ACLScope, "createdAt": d.CreatedAt, "externalKey": d.ExternalKey,
			"contentHash": d.ContentHash, "deletedAt": d.DeletedAt,
		}
		if e.Reviews != nil {
			if rev, ok := e.Reviews.Latest(d.ID); ok {
				row["review"] = rev
				row["needsReview"] = rev.Version != d.Version || rev.Decision != "approved"
			} else {
				row["needsReview"] = d.Status != domain.DocPublished
			}
		}
		out = append(out, row)
	}
	writeJSON(w, http.StatusOK, out)
}

type ingestRequest struct {
	Title       string `json:"title"`
	Content     string `json:"content"`
	Source      string `json:"source"`
	SourceURL   string `json:"sourceUrl"`
	Language    string `json:"language"`
	Collection  string `json:"collection"`
	Publish     bool   `json:"publish"`
	ExternalKey string `json:"externalKey"`
}

func (s *Server) knowledgeUpload(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermOpsContent); !ok {
		return
	}
	e := s.ext()
	var req ingestRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	if strings.TrimSpace(req.Content) == "" {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "content 不能为空"})
		return
	}
	if strings.TrimSpace(req.Title) == "" {
		req.Title = "未命名资料"
	}
	res, err := e.Ingester.Ingest(r.Context(), knowledge.IngestCommand{
		Collection: orDefaultStr(req.Collection, "default"), Title: req.Title, Source: req.Source,
		SourceURL: req.SourceURL, Language: req.Language, Publish: req.Publish, Content: req.Content,
	})
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) knowledgeReplace(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermOpsContent); !ok {
		return
	}
	e := s.ext()
	id := r.PathValue("id")
	doc, err := e.Knowledge.FindDocument(id)
	if err != nil {
		writeError(w, domain.ErrNotFound)
		return
	}
	var req ingestRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	if strings.TrimSpace(req.Content) == "" {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "content 不能为空"})
		return
	}
	if err := e.Knowledge.DeleteChunksOf(id); err != nil {
		writeError(w, err)
		return
	}
	res, err := e.Ingester.IngestAs(r.Context(), knowledge.IngestCommand{
		Collection: doc.Collection, Title: orDefaultStr(req.Title, doc.Title), Source: orDefaultStr(req.Source, doc.Source),
		SourceURL: orDefaultStr(req.SourceURL, doc.SourceURL), Language: orDefaultStr(req.Language, doc.Language),
		Content: req.Content,
	}, id, doc.ExternalKey, text.OrFallback(doc.ContentHash, ""), domain.DocReviewing)
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: err.Error()})
		return
	}
	// 内容变了必须重新审核：旧结论是人对旧文本签的字。
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) knowledgeSync(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermOpsContent); !ok {
		return
	}
	e := s.ext()
	var req ingestRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	res, err := e.Ingester.Sync(r.Context(), req.ExternalKey, knowledge.IngestCommand{
		Collection: orDefaultStr(req.Collection, "default"), Title: orDefaultStr(req.Title, "未命名资料"),
		Source: req.Source, SourceURL: req.SourceURL, Language: req.Language, Content: req.Content,
	})
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) knowledgeDelete(w http.ResponseWriter, r *http.Request) {
	op, ok := s.requireInternal(w, r, domain.PermOpsContent)
	if !ok {
		return
	}
	e := s.ext()
	id := r.PathValue("id")
	if _, err := e.Knowledge.FindDocument(id); err != nil {
		writeError(w, domain.ErrNotFound)
		return
	}
	if err := e.Knowledge.MarkDeleted(id, time.Now().UTC()); err != nil {
		writeError(w, err)
		return
	}
	if e.Reviews != nil {
		_ = e.Reviews.Save(storageReview(id, "deleted", "", "archived", op.ID, op.Display(), "", "软删除", time.Now().UTC()))
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "deleted": true})
}

func (s *Server) knowledgeACL(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermOpsContent); !ok {
		return
	}
	e := s.ext()
	var req struct {
		Scopes   []string `json:"scopes"`
		ACLScope string   `json:"aclScope"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	acl := req.ACLScope
	if len(req.Scopes) > 0 {
		acl = strings.Join(req.Scopes, ",")
	}
	acl = domain.NormalizeACL(acl)
	if err := e.Knowledge.UpdateACL(r.PathValue("id"), acl); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": r.PathValue("id"), "aclScope": acl})
}

func (s *Server) knowledgeReview(w http.ResponseWriter, r *http.Request) {
	op, ok := s.requireInternal(w, r, domain.PermContentReview)
	if !ok {
		return
	}
	e := s.ext()
	id := r.PathValue("id")
	doc, err := e.Knowledge.FindDocument(id)
	if err != nil {
		writeError(w, domain.ErrNotFound)
		return
	}
	var req struct {
		Decision string `json:"decision"`
		Note     string `json:"note"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "INVALID_ARGUMENT", Message: "请求体不是合法 JSON"})
		return
	}
	decision := strings.ToLower(strings.TrimSpace(req.Decision))
	status := domain.DocPublished
	switch decision {
	case "approved", "publish", "published":
		decision, status = "approved", domain.DocPublished
	case "rejected", "return":
		decision, status = "rejected", domain.DocDraft
	case "archived":
		status = domain.DocArchived
	default:
		writeJSON(w, http.StatusUnprocessableEntity,
			apiError{Code: "INVALID_ARGUMENT", Message: "decision 必须是 approved / rejected / archived"})
		return
	}
	if err := e.Knowledge.UpdateDocumentStatus(id, status); err != nil {
		writeError(w, err)
		return
	}
	if e.Reviews != nil {
		_ = e.Reviews.Save(storageReview(doc.ID, doc.Version, doc.Title, decision,
			op.ID, op.Display(), doc.ACLScope, req.Note, time.Now().UTC()))
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": doc.ID, "decision": decision, "status": status})
}

func (s *Server) knowledgeChunks(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireInternal(w, r, domain.PermOpsContent); !ok {
		return
	}
	e := s.ext()
	chunks, err := e.Knowledge.ListChunks(r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	out := make([]map[string]any, 0, len(chunks))
	for _, c := range chunks {
		out = append(out, map[string]any{
			"id": c.ID, "documentId": c.DocumentID, "parentId": c.ParentID,
			"index": c.Index, "titlePath": c.TitlePath, "sectionPath": c.SectionPath,
			"content": c.Content, "parent": c.Parent, "hasEmbedding": len(c.Embedding) > 0,
			"location": c.Location(),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func orDefaultStr(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

var errNoIngester = errors.New("入库管道未接入")
