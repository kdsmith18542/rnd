package store

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/kdsmith18542/rnd/internal/model"
)

// ---- Documents ----

func slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		case r == ' ' || r == '-' || r == '_' || r == '.' || r == '/' || r == ':':
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 70 {
		out = strings.Trim(out[:70], "-")
	}
	if out == "" {
		out = "document"
	}
	return out
}

// ParseDocKind maps a free-form kind name or alias to one of the supported
// document kinds. ok is false for unrecognised names.
func ParseDocKind(kind string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "research_paper", "paper", "research":
		return model.DocKindPaper, true
	case "design_doc", "design", "engineering_doc", "engineering_design", "architecture", "spec":
		return model.DocKindDesign, true
	case "plan", "implementation_plan", "roadmap", "project_plan":
		return model.DocKindPlan, true
	case "literature_review", "review", "survey":
		return model.DocKindReview, true
	case "memo", "note", "notes":
		return model.DocKindMemo, true
	default:
		return "", false
	}
}

// NormalizeDocKind maps free-form kinds onto the supported document kinds,
// defaulting empty or unrecognised values to memo.
func NormalizeDocKind(kind string) string {
	if k, ok := ParseDocKind(kind); ok {
		return k
	}
	return model.DocKindMemo
}

func normalizeFilename(name, title, fallbackID string) string {
	name = strings.TrimSpace(name)
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.TrimSuffix(name, ".md")
	if name == "" || name == "." || name == "/" {
		name = slugify(title)
	} else {
		name = slugify(name)
	}
	return name + ".md"
}

func (s *Store) uniqueFilename(projectID, base, excludeID string) string {
	stem := strings.TrimSuffix(base, ".md")
	candidate := base
	for i := 2; i < 1000; i++ {
		var other string
		err := s.db.QueryRow(`SELECT id FROM documents WHERE project_id=? AND filename=? AND id<>?`, projectID, candidate, excludeID).Scan(&other)
		if errors.Is(err, sql.ErrNoRows) {
			return candidate
		}
		candidate = fmt.Sprintf("%s-%d.md", stem, i)
	}
	return fmt.Sprintf("%s-%s.md", stem, newID(""))
}

// SaveDocument creates or updates a document. On create doc.ID is assigned. An
// update that changes the title, kind or content keeps the previous state as a
// version (see ListDocumentVersions).
func (s *Store) SaveDocument(doc *model.Document) error {
	if doc == nil {
		return errors.New("nil document")
	}
	now := time.Now()
	doc.Kind = NormalizeDocKind(doc.Kind)
	doc.Title = strings.TrimSpace(doc.Title)
	if doc.Title == "" {
		doc.Title = "Untitled document"
	}
	if doc.ID == "" {
		doc.ID = newID("doc_")
		doc.CreatedAt = now
		doc.UpdatedAt = now
		doc.Filename = s.uniqueFilename(doc.ProjectID, normalizeFilename(doc.Filename, doc.Title, doc.ID), doc.ID)
		_, err := s.db.Exec(`INSERT INTO documents(id, project_id, session_id, title, kind, filename, content, created_at, updated_at)
			VALUES(?,?,?,?,?,?,?,?,?)`,
			doc.ID, doc.ProjectID, doc.SessionID, doc.Title, doc.Kind, doc.Filename, doc.Content, ms(doc.CreatedAt), ms(doc.UpdatedAt))
		if err == nil {
			_ = s.reindexDocument(doc.ID)
		}
		return err
	}
	existing, err := s.GetDocument(doc.ID)
	if err != nil {
		return err
	}
	doc.CreatedAt = existing.CreatedAt
	doc.UpdatedAt = now
	if doc.ProjectID == "" {
		doc.ProjectID = existing.ProjectID
	}
	if doc.SessionID == "" {
		doc.SessionID = existing.SessionID
	}
	if strings.TrimSpace(doc.Filename) == "" {
		doc.Filename = existing.Filename
	} else {
		doc.Filename = s.uniqueFilename(doc.ProjectID, normalizeFilename(doc.Filename, doc.Title, doc.ID), doc.ID)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Archive the row as it is now rather than the copy read above, so that a
	// concurrent save from another process still ends up in the history.
	if _, err := tx.Exec(`INSERT INTO document_versions(document_id, version, session_id, title, kind, content, saved_at)
		SELECT id, (SELECT COALESCE(MAX(version), 0) + 1 FROM document_versions WHERE document_id=d.id),
			session_id, title, kind, content, updated_at
		FROM documents d WHERE id=? AND (title<>? OR kind<>? OR content<>?)`,
		doc.ID, doc.Title, doc.Kind, doc.Content); err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE documents SET title=?, kind=?, filename=?, content=?, session_id=?, updated_at=? WHERE id=?`,
		doc.Title, doc.Kind, doc.Filename, doc.Content, doc.SessionID, ms(doc.UpdatedAt), doc.ID)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	_ = s.reindexDocument(doc.ID)
	return nil
}

// ListDocumentVersions returns a document's earlier versions, newest first,
// without their content.
func (s *Store) ListDocumentVersions(docID string) ([]*model.DocumentVersion, error) {
	rows, err := s.db.Query(`SELECT version, session_id, title, kind, LENGTH(CAST(content AS BLOB)), saved_at
		FROM document_versions WHERE document_id=? ORDER BY version DESC`, docID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*model.DocumentVersion{}
	for rows.Next() {
		v := &model.DocumentVersion{DocumentID: docID}
		var saved int64
		if err := rows.Scan(&v.Version, &v.SessionID, &v.Title, &v.Kind, &v.Bytes, &saved); err != nil {
			return nil, err
		}
		v.SavedAt = fromMS(saved)
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) GetDocumentVersion(docID string, version int) (*model.DocumentVersion, error) {
	v := &model.DocumentVersion{DocumentID: docID, Version: version}
	var saved int64
	err := s.db.QueryRow(`SELECT session_id, title, kind, content, saved_at FROM document_versions WHERE document_id=? AND version=?`,
		docID, version).Scan(&v.SessionID, &v.Title, &v.Kind, &v.Content, &saved)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	v.Bytes = len(v.Content)
	v.SavedAt = fromMS(saved)
	return v, nil
}

// RestoreDocumentVersion makes an earlier version current again. The state it
// replaces becomes a version itself, so a restore can be undone. The export
// file name is left alone.
func (s *Store) RestoreDocumentVersion(docID string, version int) (*model.Document, error) {
	v, err := s.GetDocumentVersion(docID, version)
	if err != nil {
		return nil, err
	}
	doc, err := s.GetDocument(docID)
	if err != nil {
		return nil, err
	}
	doc.Title, doc.Kind, doc.Content = v.Title, v.Kind, v.Content
	if err := s.SaveDocument(doc); err != nil {
		return nil, err
	}
	return doc, nil
}

func scanDocument(sc interface{ Scan(...any) error }, withContent bool) (*model.Document, error) {
	var d model.Document
	var created, updated int64
	if err := sc.Scan(&d.ID, &d.ProjectID, &d.SessionID, &d.Title, &d.Kind, &d.Filename, &d.Content, &created, &updated); err != nil {
		return nil, err
	}
	d.CreatedAt = fromMS(created)
	d.UpdatedAt = fromMS(updated)
	return &d, nil
}

func (s *Store) GetDocument(id string) (*model.Document, error) {
	row := s.db.QueryRow(`SELECT id, project_id, session_id, title, kind, filename, content, created_at, updated_at FROM documents WHERE id=?`, id)
	d, err := scanDocument(row, true)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return d, err
}

func (s *Store) ListDocuments(projectID string) ([]*model.DocumentSummary, error) {
	rows, err := s.db.Query(`SELECT id, project_id, session_id, title, kind, filename, LENGTH(CAST(content AS BLOB)), created_at, updated_at
		FROM documents WHERE project_id=? ORDER BY updated_at DESC`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*model.DocumentSummary{}
	for rows.Next() {
		var d model.DocumentSummary
		var created, updated int64
		if err := rows.Scan(&d.ID, &d.ProjectID, &d.SessionID, &d.Title, &d.Kind, &d.Filename, &d.Bytes, &created, &updated); err != nil {
			return nil, err
		}
		d.CreatedAt = fromMS(created)
		d.UpdatedAt = fromMS(updated)
		out = append(out, &d)
	}
	return out, rows.Err()
}

func (s *Store) DeleteDocument(id string) error {
	if _, err := s.db.Exec(`DELETE FROM documents WHERE id=?`, id); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM document_versions WHERE document_id=?`, id); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM documents_fts WHERE document_id=?`, id)
	return err
}
