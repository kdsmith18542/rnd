package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/kdsmith18542/rnd/internal/cite"
	"github.com/kdsmith18542/rnd/internal/research"
)

func (s *Server) callTool(ctx context.Context, name string, rawArgs json.RawMessage) (string, error) {
	if len(strings.TrimSpace(string(rawArgs))) == 0 {
		rawArgs = json.RawMessage("{}")
	}
	switch name {
	case "search_papers":
		var a struct {
			Query   string   `json:"query"`
			Sources []string `json:"sources"`
			Limit   int      `json:"limit"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return "", fmt.Errorf("invalid arguments: %v", err)
		}
		if strings.TrimSpace(a.Query) == "" {
			return "", errors.New("query is required")
		}
		if a.Limit <= 0 {
			a.Limit = 10
		}
		if a.Limit > 50 {
			a.Limit = 50
		}
		res, err := s.Research.Search(ctx, a.Query, research.SearchOptions{Sources: a.Sources, Limit: a.Limit})
		if err != nil {
			return "", err
		}
		papers := make([]any, 0, len(res.Papers))
		for _, p := range res.Papers {
			papers = append(papers, briefPaper(p, false))
		}
		out := map[string]any{"query": res.Query, "count": len(papers), "papers": papers, "per_source": res.PerSource}
		if len(res.Warnings) > 0 {
			out["warnings"] = res.Warnings
		}
		return externalText(out)

	case "get_paper":
		var a struct {
			PaperID string `json:"paper_id"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return "", fmt.Errorf("invalid arguments: %v", err)
		}
		if strings.TrimSpace(a.PaperID) == "" {
			return "", errors.New("paper_id is required")
		}
		p, err := s.Research.PaperDetails(ctx, a.PaperID, false)
		if err != nil {
			return "", err
		}
		var authors []string
		for _, au := range p.Authors {
			authors = append(authors, au.Name)
		}
		out := map[string]any{
			"paper_id": p.ID, "title": p.Title, "abstract": p.Abstract, "tldr": p.TLDR,
			"year": p.Year, "publication_date": p.PubDate, "venue": p.Venue, "authors": authors,
			"citation_count": p.CitationCnt, "influential_citation_count": p.Influential, "reference_count": p.RefCount,
			"fields_of_study": p.Fields, "url": p.URL, "pdf_url": p.PDFURL, "doi": p.DOI,
			"arxiv_id": p.ArxivID, "s2_id": p.S2ID, "openalex_id": p.OpenAlexID, "corpus_id": p.CorpusID,
			"pubmed_id": p.PubMedID, "sources": p.Sources,
		}
		return externalText(out)

	case "get_citations", "get_references":
		var a struct {
			PaperID string `json:"paper_id"`
			Limit   int    `json:"limit"`
			Offset  int    `json:"offset"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return "", fmt.Errorf("invalid arguments: %v", err)
		}
		if strings.TrimSpace(a.PaperID) == "" {
			return "", errors.New("paper_id is required")
		}
		if a.Limit <= 0 {
			a.Limit = 20
		}
		if a.Limit > 100 {
			a.Limit = 100
		}
		var res *research.RelatedResult
		var err error
		if name == "get_citations" {
			res, err = s.Research.Citations(ctx, a.PaperID, a.Limit, a.Offset, false)
		} else {
			res, err = s.Research.References(ctx, a.PaperID, a.Limit, a.Offset, false)
		}
		if err != nil {
			return "", err
		}
		items := make([]any, 0, len(res.Items))
		for _, c := range res.Items {
			if c.Paper == nil {
				continue
			}
			m := briefPaper(c.Paper, false)
			if len(c.Contexts) > 0 {
				var ctxs []string
				for i, x := range c.Contexts {
					if i >= 3 {
						break
					}
					ctxs = append(ctxs, research.TruncateText(strings.TrimSpace(x), 300))
				}
				m["citation_contexts"] = ctxs
			}
			if len(c.Intents) > 0 {
				m["intents"] = c.Intents
			}
			if c.IsInfluential {
				m["influential"] = true
			}
			items = append(items, m)
		}
		out := map[string]any{"paper_id": res.PaperID, "source": res.Source, "count": len(items), "items": items}
		if len(res.Warnings) > 0 {
			out["warnings"] = res.Warnings
		}
		return externalText(out)

	case "get_recommendations":
		var a struct {
			PaperID string `json:"paper_id"`
			Limit   int    `json:"limit"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return "", fmt.Errorf("invalid arguments: %v", err)
		}
		if strings.TrimSpace(a.PaperID) == "" {
			return "", errors.New("paper_id is required")
		}
		if a.Limit <= 0 {
			a.Limit = 10
		}
		if a.Limit > 50 {
			a.Limit = 50
		}
		res, err := s.Research.Recommend(ctx, a.PaperID, a.Limit, false)
		if err != nil {
			return "", err
		}
		papers := make([]any, 0, len(res.Papers))
		for _, p := range res.Papers {
			papers = append(papers, briefPaper(p, false))
		}
		out := map[string]any{"paper_id": res.PaperID, "source": res.Source, "count": len(papers), "papers": papers}
		if len(res.Warnings) > 0 {
			out["warnings"] = res.Warnings
		}
		return externalText(out)

	case "get_fulltext":
		var a struct {
			PaperID  string `json:"paper_id"`
			Query    string `json:"query"`
			MaxChars int    `json:"max_chars"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return "", fmt.Errorf("invalid arguments: %v", err)
		}
		if strings.TrimSpace(a.PaperID) == "" {
			return "", errors.New("paper_id is required")
		}
		if a.MaxChars <= 0 {
			a.MaxChars = 15000
		}
		if a.MaxChars > 50000 {
			a.MaxChars = 50000
		}
		ft, err := s.Research.FullText(ctx, a.PaperID, false)
		if err != nil {
			return "", err
		}
		out := map[string]any{"paper_id": ft.PaperID, "title": ft.Title, "pdf_url": ft.PDFURL, "total_chars": ft.Chars, "pages": ft.Pages}
		if q := strings.TrimSpace(a.Query); q != "" {
			ex := research.FindPageExcerpts(ft.Text, q, 6)
			out["query"] = q
			out["excerpts"] = ex
			if len(ex) == 0 {
				out["note"] = "No paragraphs matched the query; returning the opening text instead."
				out["text"] = research.TruncateText(ft.Text, a.MaxChars)
			}
		} else {
			out["text"] = research.TruncateText(ft.Text, a.MaxChars)
			out["truncated"] = utf8.RuneCountInString(ft.Text) > a.MaxChars
		}
		return externalText(out)

	case "save_to_library":
		var a struct {
			PaperID string   `json:"paper_id"`
			Status  string   `json:"status"`
			Tags    []string `json:"tags"`
			Note    string   `json:"note"`
			Project string   `json:"project"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return "", fmt.Errorf("invalid arguments: %v", err)
		}
		pr, err := s.projectFor(a.Project)
		if err != nil {
			return "", err
		}
		status := strings.ToLower(strings.TrimSpace(a.Status))
		if status != "" {
			ok := false
			for _, v := range []string{"inbox", "reading", "used", "cited", "discarded"} {
				if status == v {
					ok = true
				}
			}
			if !ok {
				return "", fmt.Errorf("invalid status %q", a.Status)
			}
		}
		p, err := s.Research.GetPaper(ctx, a.PaperID, false)
		if err != nil {
			return "", err
		}
		if pr, err = s.Store.RegisterProject(pr); err != nil {
			return "", err
		}
		if err := s.Store.AddToLibrary(pr.ID, p.ID, status, strings.Join(a.Tags, ",")); err != nil {
			return "", err
		}
		if strings.TrimSpace(a.Note) != "" {
			if _, err := s.Store.AddNote(pr.ID, p.ID, a.Note); err != nil {
				return "", err
			}
		}
		return jsonText(map[string]any{"ok": true, "project_id": pr.ID, "paper_id": p.ID, "title": p.Title})

	case "list_library":
		var a struct {
			Status  string `json:"status"`
			Tag     string `json:"tag"`
			Project string `json:"project"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return "", fmt.Errorf("invalid arguments: %v", err)
		}
		pr, err := s.projectFor(a.Project)
		if err != nil {
			return "", err
		}
		items, err := s.Store.ListLibrary(pr.ID)
		if err != nil {
			return "", err
		}
		out := make([]any, 0, len(items))
		for _, it := range items {
			if a.Status != "" && it.Status != strings.ToLower(strings.TrimSpace(a.Status)) {
				continue
			}
			if a.Tag != "" {
				found := false
				for _, t := range it.Tags {
					if strings.EqualFold(t, strings.TrimSpace(a.Tag)) {
						found = true
					}
				}
				if !found {
					continue
				}
			}
			out = append(out, libraryEntry(it))
		}
		return externalText(map[string]any{"project_id": pr.ID, "count": len(out), "items": out})

	case "search_library":
		var a struct {
			Query   string `json:"query"`
			Status  string `json:"status"`
			Tag     string `json:"tag"`
			Limit   int    `json:"limit"`
			Project string `json:"project"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return "", fmt.Errorf("invalid arguments: %v", err)
		}
		if strings.TrimSpace(a.Query) == "" {
			return "", errors.New("query is required")
		}
		if a.Limit <= 0 {
			a.Limit = 10
		}
		if a.Limit > 25 {
			a.Limit = 25
		}
		status := strings.ToLower(strings.TrimSpace(a.Status))
		if status != "" {
			ok := false
			for _, v := range []string{"inbox", "reading", "used", "cited", "discarded"} {
				if status == v {
					ok = true
				}
			}
			if !ok {
				return "", fmt.Errorf("invalid status %q", a.Status)
			}
		}
		tag := strings.TrimSpace(a.Tag)
		pr, err := s.projectFor(a.Project)
		if err != nil {
			return "", err
		}
		fetchLimit := a.Limit
		if status != "" || tag != "" {
			fetchLimit = 100
		}
		items, err := s.Store.SearchLibrary(pr.ID, a.Query, fetchLimit)
		if err != nil {
			return "", err
		}
		out := make([]any, 0, len(items))
		for _, it := range items {
			if status != "" && it.Status != status {
				continue
			}
			if tag != "" {
				found := false
				for _, t := range it.Tags {
					if strings.EqualFold(t, tag) {
						found = true
					}
				}
				if !found {
					continue
				}
			}
			out = append(out, libraryEntry(it))
			if len(out) >= a.Limit {
				break
			}
		}
		return externalText(map[string]any{"project_id": pr.ID, "query": a.Query, "count": len(out), "items": out})

	case "add_library_note":
		var a struct {
			PaperID string `json:"paper_id"`
			Note    string `json:"note"`
			Project string `json:"project"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return "", fmt.Errorf("invalid arguments: %v", err)
		}
		if strings.TrimSpace(a.Note) == "" {
			return "", errors.New("note is required")
		}
		pr, err := s.projectFor(a.Project)
		if err != nil {
			return "", err
		}
		p, err := s.Research.GetPaper(ctx, a.PaperID, false)
		if err != nil {
			return "", err
		}
		if pr, err = s.Store.RegisterProject(pr); err != nil {
			return "", err
		}
		if err := s.Store.AddToLibrary(pr.ID, p.ID, "", ""); err != nil {
			return "", err
		}
		n, err := s.Store.AddNote(pr.ID, p.ID, a.Note)
		if err != nil {
			return "", err
		}
		return jsonText(map[string]any{"ok": true, "paper_id": p.ID, "note_id": n.ID})

	case "list_documents":
		var a struct {
			Project string `json:"project"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return "", fmt.Errorf("invalid arguments: %v", err)
		}
		pr, err := s.projectFor(a.Project)
		if err != nil {
			return "", err
		}
		docs, err := s.Store.ListDocuments(pr.ID)
		if err != nil {
			return "", err
		}
		out := make([]any, 0, len(docs))
		for _, d := range docs {
			out = append(out, map[string]any{"document_id": d.ID, "title": d.Title, "kind": d.Kind, "filename": d.Filename, "bytes": d.Bytes, "updated_at": d.UpdatedAt})
		}
		return externalText(map[string]any{"project_id": pr.ID, "count": len(out), "documents": out})

	case "search_documents":
		var a struct {
			Query   string `json:"query"`
			Limit   int    `json:"limit"`
			Project string `json:"project"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return "", fmt.Errorf("invalid arguments: %v", err)
		}
		if strings.TrimSpace(a.Query) == "" {
			return "", errors.New("query is required")
		}
		if a.Limit <= 0 {
			a.Limit = 5
		}
		if a.Limit > 10 {
			a.Limit = 10
		}
		pr, err := s.projectFor(a.Project)
		if err != nil {
			return "", err
		}
		docs, err := s.Store.SearchDocuments(pr.ID, a.Query, a.Limit)
		if err != nil {
			return "", err
		}
		out := make([]any, 0, len(docs))
		for _, d := range docs {
			out = append(out, map[string]any{
				"document_id": d.ID, "title": d.Title, "kind": d.Kind, "filename": d.Filename,
				"bytes": d.Bytes, "updated_at": d.UpdatedAt, "snippet": d.Snippet,
			})
		}
		return externalText(map[string]any{"project_id": pr.ID, "query": a.Query, "count": len(out), "documents": out})

	case "get_document", "check_citations":
		var a struct {
			DocumentID string `json:"document_id"`
			Project    string `json:"project"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return "", fmt.Errorf("invalid arguments: %v", err)
		}
		pr, err := s.projectFor(a.Project)
		if err != nil {
			return "", err
		}
		doc, err := s.Store.GetDocument(strings.TrimSpace(a.DocumentID))
		if err != nil {
			return "", fmt.Errorf("document not found: %s", a.DocumentID)
		}
		if doc.ProjectID != pr.ID {
			return "", errors.New("document belongs to another project")
		}
		if name == "check_citations" {
			report, err := cite.CheckDocument(s.Store, doc)
			if err != nil {
				return "", err
			}
			return externalText(map[string]any{"document_id": doc.ID, "title": doc.Title, "citations": report.Brief()})
		}
		return externalText(map[string]any{
			"document_id": doc.ID, "title": doc.Title, "kind": doc.Kind, "filename": doc.Filename,
			"content": doc.Content, "bytes": len(doc.Content), "updated_at": doc.UpdatedAt,
		})

	case "generate_bibliography":
		var a struct {
			DocumentID string `json:"document_id"`
			Insert     bool   `json:"insert"`
			Project    string `json:"project"`
		}
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return "", fmt.Errorf("invalid arguments: %v", err)
		}
		pr, err := s.projectFor(a.Project)
		if err != nil {
			return "", err
		}
		doc, err := s.Store.GetDocument(strings.TrimSpace(a.DocumentID))
		if err != nil {
			return "", fmt.Errorf("document not found: %s", a.DocumentID)
		}
		if doc.ProjectID != pr.ID {
			return "", errors.New("document belongs to another project")
		}
		bib, err := cite.BuildBibliography(s.Store, doc)
		if err != nil {
			return "", err
		}
		inserted := false
		if a.Insert {
			if len(bib.Entries) == 0 {
				return "", errors.New("no cited papers could be resolved; nothing was inserted")
			}
			content := cite.InsertBibliography(doc.Content, bib)
			if content != doc.Content {
				doc.Content = content
				if err := s.Store.SaveDocument(doc); err != nil {
					return "", err
				}
				inserted = true
			}
		}
		return externalText(map[string]any{
			"document_id": doc.ID, "title": doc.Title, "count": len(bib.Entries),
			"entries": bib.Entries, "unresolved": bib.Unresolved, "markdown": bib.Markdown(),
			"inserted": inserted, "bytes": len(doc.Content),
		})
	default:
		return "", fmt.Errorf("unknown tool %q", name)
	}
}
