package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"unicode"

	"github.com/kdsmith18542/rnd/internal/model"
)

// ---- Full-text search (SQLite FTS5) ----

var ftsStopwords = map[string]bool{
	"a": true, "an": true, "the": true, "of": true, "for": true, "and": true, "or": true,
	"to": true, "in": true, "on": true, "with": true, "via": true, "using": true, "based": true,
	"toward": true, "towards": true, "from": true, "by": true, "is": true, "are": true, "be": true,
	"as": true, "at": true, "into": true, "over": true, "under": true, "about": true, "how": true,
	"what": true, "why": true, "when": true, "where": true, "which": true, "who": true, "whom": true,
	"whose": true, "that": true, "this": true, "these": true, "those": true, "it": true, "its": true,
	"we": true, "you": true, "your": true, "our": true, "they": true, "their": true, "them": true,
	"there": true, "here": true, "than": true, "then": true, "so": true, "if": true, "but": true,
	"not": true, "no": true, "do": true, "does": true, "did": true, "done": true, "have": true,
	"has": true, "had": true, "been": true, "being": true, "was": true, "were": true, "will": true,
	"would": true, "could": true, "should": true, "can": true, "may": true, "might": true, "must": true,
	"also": true, "more": true, "most": true, "some": true, "any": true, "all": true, "each": true,
	"please": true, "need": true, "needs": true, "want": true, "make": true, "made": true, "use": true,
	"used": true, "help": true, "find": true, "show": true, "give": true, "tell": true, "write": true,
	"draft": true, "create": true, "look": true, "know": true, "think": true, "explain": true,
	"summarize": true, "summary": true, "compare": true, "list": true, "within": true,
	"without": true, "between": true, "among": true, "across": true, "during": true, "before": true,
	"after": true, "above": true, "below": true, "again": true, "further": true, "once": true,
}

// HasSearchTerms reports whether a query contains at least one token the
// full-text indexes can match (two or more letters/digits, not a stopword).
func HasSearchTerms(query string) bool { return len(ftsTokens(query)) > 0 }

// ftsTokens lowercases a query into indexable tokens, dropping stopwords.
func ftsTokens(q string) []string {
	var out []string
	seen := map[string]bool{}
	for _, f := range strings.FieldsFunc(strings.ToLower(q), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r >= 0x80 && unicode.IsLetter(r))
	}) {
		if len(f) < 2 || ftsStopwords[f] || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return out
}

// ftsExpr builds a safe FTS5 MATCH expression from tokens (tokens contain only
// letters and digits, so quoting prevents syntax errors). Terms of three or
// more characters use prefix matching; shorter ones are matched exactly.
func ftsExpr(tokens []string, op string) string {
	parts := make([]string, len(tokens))
	for i, t := range tokens {
		if len([]rune(t)) >= 3 {
			parts[i] = `"` + t + `"*`
		} else {
			parts[i] = `"` + t + `"`
		}
	}
	return strings.Join(parts, " "+op+" ")
}

// reindexLibraryItem refreshes one row of the library FTS index. It is a no-op
// (deleting the row) when the paper is not in the project's library.
func (s *Store) reindexLibraryItem(projectID, paperID string) error {
	var raw, tags, fulltext string
	err := s.db.QueryRow(`SELECT p.data, pp.tags,
		COALESCE((SELECT f.text FROM paper_fulltext f WHERE f.paper_id = pp.paper_id), '')
		FROM project_papers pp JOIN papers p ON p.id = pp.paper_id
		WHERE pp.project_id=? AND pp.paper_id=?`, projectID, paperID).Scan(&raw, &tags, &fulltext)
	if errors.Is(err, sql.ErrNoRows) {
		_, derr := s.db.Exec(`DELETE FROM library_fts WHERE project_id=? AND paper_id=?`, projectID, paperID)
		return derr
	}
	if err != nil {
		return err
	}
	var p model.Paper
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return nil
	}
	notes, _ := s.ListNotes(projectID, paperID)
	var nb strings.Builder
	for _, n := range notes {
		nb.WriteString(n.Body)
		nb.WriteString("\n")
	}
	if _, err := s.db.Exec(`DELETE FROM library_fts WHERE project_id=? AND paper_id=?`, projectID, paperID); err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO library_fts(paper_id, project_id, title, abstract, tldr, notes, tags, fulltext) VALUES(?,?,?,?,?,?,?,?)`,
		paperID, projectID, p.Title, p.Abstract, p.TLDR, nb.String(), strings.ReplaceAll(tags, ",", " "), fulltext)
	return err
}

func (s *Store) reindexDocument(docID string) error {
	var projectID, title, kind, filename, content string
	err := s.db.QueryRow(`SELECT project_id, title, kind, filename, content FROM documents WHERE id=?`, docID).Scan(&projectID, &title, &kind, &filename, &content)
	if errors.Is(err, sql.ErrNoRows) {
		_, derr := s.db.Exec(`DELETE FROM documents_fts WHERE document_id=?`, docID)
		return derr
	}
	if err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM documents_fts WHERE document_id=?`, docID); err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO documents_fts(document_id, project_id, title, kind, filename, content) VALUES(?,?,?,?,?,?)`,
		docID, projectID, title, kind, filename, content)
	return err
}

// syncFTSIndexes backfills the FTS tables for databases created before the
// index existed (or after an interrupted write).
func (s *Store) syncFTSIndexes() {
	count := func(q string) int {
		var n int
		_ = s.db.QueryRow(q).Scan(&n)
		return n
	}
	if count(`SELECT COUNT(*) FROM project_papers`) != count(`SELECT COUNT(*) FROM library_fts`) {
		s.rebuildLibraryFTS()
	}
	if count(`SELECT COUNT(*) FROM documents`) != count(`SELECT COUNT(*) FROM documents_fts`) {
		s.rebuildDocumentsFTS()
	}
}

func (s *Store) rebuildLibraryFTS() {
	_, _ = s.db.Exec(`DELETE FROM library_fts`)
	type pair struct{ projectID, paperID string }
	var pairs []pair
	rows, err := s.db.Query(`SELECT project_id, paper_id FROM project_papers`)
	if err == nil {
		for rows.Next() {
			var x pair
			if rows.Scan(&x.projectID, &x.paperID) == nil {
				pairs = append(pairs, x)
			}
		}
		rows.Close()
	}
	for _, x := range pairs {
		_ = s.reindexLibraryItem(x.projectID, x.paperID)
	}
}

func (s *Store) rebuildDocumentsFTS() {
	_, _ = s.db.Exec(`DELETE FROM documents_fts`)
	var ids []string
	rows, err := s.db.Query(`SELECT id FROM documents`)
	if err == nil {
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
	}
	for _, id := range ids {
		_ = s.reindexDocument(id)
	}
}

// SearchLibrary runs a full-text search over a project's saved papers,
// abstracts, TLDRs, tags and notes. Documents matching all significant terms
// come first; remaining any-term matches (ranked by SQLite bm25) fill the rest
// of the limit. Results come back with notes attached.
func (s *Store) SearchLibrary(projectID, query string, limit int) ([]*model.LibraryItem, error) {
	tokens := ftsTokens(query)
	if len(tokens) == 0 {
		return []*model.LibraryItem{}, nil
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > 100 {
		limit = 100
	}
	ids, err := s.ftsIDs(`SELECT paper_id FROM library_fts WHERE library_fts MATCH ? AND project_id=? ORDER BY bm25(library_fts) LIMIT ?`, projectID, tokens, limit)
	if err != nil {
		return nil, err
	}
	items := make([]*model.LibraryItem, 0, len(ids))
	for _, id := range ids {
		it, ierr := s.GetLibraryItem(projectID, id)
		if ierr == nil {
			it.Snippet = s.fulltextSnippet(projectID, id, tokens)
			items = append(items, it)
		}
	}
	return items, nil
}

// fulltextSnippet returns a highlighted excerpt from a paper's indexed full
// text when the search matched that column, or "" otherwise.
func (s *Store) fulltextSnippet(projectID, paperID string, tokens []string) string {
	var snip string
	err := s.db.QueryRow(`SELECT snippet(library_fts, 7, '', '', '…', 24) FROM library_fts
		WHERE library_fts MATCH ? AND project_id=? AND paper_id=? LIMIT 1`,
		ftsExpr(tokens, "OR"), projectID, paperID).Scan(&snip)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(snip)
}

func (s *Store) ftsIDs(q, projectID string, tokens []string, limit int) ([]string, error) {
	run := func(op string) ([]string, error) {
		rows, err := s.db.Query(q, ftsExpr(tokens, op), projectID, limit)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return nil, err
			}
			ids = append(ids, id)
		}
		return ids, rows.Err()
	}
	ids, err := run("AND")
	if err != nil {
		return nil, err
	}
	if len(tokens) < 2 || len(ids) >= limit {
		return ids, nil
	}
	// Add any-term matches after the all-term matches. AND alone can return a
	// single document that happens to mention every term while other strongly
	// matching documents exist; OR alone can rank narrow single-term hits ahead
	// of richer matches.
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		seen[id] = true
	}
	any, err := run("OR")
	if err != nil {
		return nil, err
	}
	for _, id := range any {
		if seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
		if len(ids) >= limit {
			break
		}
	}
	return ids, nil
}

// SearchDocuments runs a full-text search over a project's documents (title,
// kind, filename and content). All-term matches come first, then any-term
// matches ranked by bm25. Each result includes a short highlighted snippet
// around the best match.
func (s *Store) SearchDocuments(projectID, query string, limit int) ([]*model.DocumentSummary, error) {
	tokens := ftsTokens(query)
	if len(tokens) == 0 {
		return []*model.DocumentSummary{}, nil
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	type hit struct{ id, snippet string }
	run := func(op string) ([]hit, error) {
		rows, err := s.db.Query(`SELECT document_id, snippet(documents_fts, -1, '[', ']', '…', 24)
			FROM documents_fts WHERE documents_fts MATCH ? AND project_id=? ORDER BY bm25(documents_fts) LIMIT ?`,
			ftsExpr(tokens, op), projectID, limit)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []hit
		for rows.Next() {
			var h hit
			if err := rows.Scan(&h.id, &h.snippet); err != nil {
				return nil, err
			}
			out = append(out, h)
		}
		return out, rows.Err()
	}
	hits, err := run("AND")
	if err != nil {
		return nil, err
	}
	if len(tokens) > 1 && len(hits) < limit {
		seen := make(map[string]bool, len(hits))
		for _, h := range hits {
			seen[h.id] = true
		}
		any, aerr := run("OR")
		if aerr != nil {
			return nil, aerr
		}
		for _, h := range any {
			if seen[h.id] {
				continue
			}
			seen[h.id] = true
			hits = append(hits, h)
			if len(hits) >= limit {
				break
			}
		}
	}
	out := make([]*model.DocumentSummary, 0, len(hits))
	for _, h := range hits {
		var d model.DocumentSummary
		var created, updated int64
		err := s.db.QueryRow(`SELECT id, project_id, session_id, title, kind, filename, LENGTH(CAST(content AS BLOB)), created_at, updated_at
			FROM documents WHERE id=?`, h.id).Scan(&d.ID, &d.ProjectID, &d.SessionID, &d.Title, &d.Kind, &d.Filename, &d.Bytes, &created, &updated)
		if err != nil {
			continue
		}
		d.CreatedAt = fromMS(created)
		d.UpdatedAt = fromMS(updated)
		d.Snippet = h.snippet
		out = append(out, &d)
	}
	return out, nil
}
