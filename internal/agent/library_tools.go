package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/kdsmith18542/rnd/internal/model"
)

// ---- Library tools ----

var validStatuses = []string{"inbox", "reading", "used", "cited", "discarded"}

func normalizeStatus(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return "", nil
	}
	for _, v := range validStatuses {
		if s == v {
			return s, nil
		}
	}
	return "", fmt.Errorf("invalid status %q (valid: %s)", s, strings.Join(validStatuses, ", "))
}

func (tb *Toolbox) librarySaveTool() *Tool {
	return &Tool{
		Name:        "library_save",
		Description: "Save a paper to the selected project's persistent research library, with optional reading status, tags and a note explaining why it matters to the project. The library and its notes are carried into every future session for this project (this is how research compounds). Saves are idempotent updates.",
		Parameters: mustSchema(`{
			"type":"object",
			"properties":{
				"paper_id":{"type":"string","description":"Paper identifier"},
				"status":{"type":"string","enum":["inbox","reading","used","cited","discarded"],"description":"Reading status (default: keep existing, or inbox for new)"},
				"tags":{"type":"array","items":{"type":"string"},"description":"Short topic tags"},
				"note":{"type":"string","description":"Why this paper matters / key findings to remember"}
			},
			"required":["paper_id"],
			"additionalProperties":false
		}`),
		Run: func(tc *ToolContext, args json.RawMessage) (*ToolResult, error) {
			var a struct {
				PaperID string   `json:"paper_id"`
				Status  string   `json:"status"`
				Tags    []string `json:"tags"`
				Note    string   `json:"note"`
			}
			if err := unmarshalArgs(args, &a); err != nil {
				return nil, err
			}
			if strings.TrimSpace(a.PaperID) == "" {
				return nil, errors.New("paper_id is required")
			}
			status, err := normalizeStatus(a.Status)
			if err != nil {
				return nil, err
			}
			p, err := tb.Research.GetPaper(tc.Ctx, a.PaperID, false)
			if err != nil {
				return nil, err
			}
			if err := tb.Store.AddToLibrary(tc.Project.ID, p.ID, status, strings.Join(a.Tags, ",")); err != nil {
				return nil, err
			}
			if strings.TrimSpace(a.Note) != "" {
				if _, err := tb.Store.AddNote(tc.Project.ID, p.ID, a.Note); err != nil {
					return nil, err
				}
			}
			item, _ := tb.Store.GetLibraryItem(tc.Project.ID, p.ID)
			out := map[string]any{"ok": true, "paper_id": p.ID, "title": p.Title}
			if item != nil {
				out["status"] = item.Status
				out["tags"] = item.Tags
				out["notes_count"] = len(item.Notes)
			}
			return &ToolResult{Output: jsonOut(out), Metadata: map[string]any{"paper_id": p.ID, "status": status}}, nil
		},
	}
}

func libraryItemSummary(it *model.LibraryItem) map[string]any {
	m := compactPaper(it.Paper, false)
	m["paper_id"] = it.Paper.ID
	m["status"] = it.Status
	if len(it.Tags) > 0 {
		m["tags"] = it.Tags
	}
	if len(it.Notes) > 0 {
		notes := make([]string, 0, len(it.Notes))
		for _, n := range it.Notes {
			notes = append(notes, truncRunes(n.Body, 500))
		}
		m["notes"] = notes
	}
	return m
}

func (tb *Toolbox) libraryListTool() *Tool {
	return &Tool{
		Name:        "library_list",
		Description: "List papers saved in this project's research library, including notes and status. Optionally filter by status or tag.",
		Parameters: mustSchema(`{
			"type":"object",
			"properties":{
				"status":{"type":"string","enum":["inbox","reading","used","cited","discarded"],"description":"Filter by status"},
				"tag":{"type":"string","description":"Filter by tag"}
			},
			"additionalProperties":false
		}`),
		Run: func(tc *ToolContext, args json.RawMessage) (*ToolResult, error) {
			var a struct {
				Status string `json:"status"`
				Tag    string `json:"tag"`
			}
			if err := unmarshalArgs(args, &a); err != nil {
				return nil, err
			}
			items, err := tb.Store.ListLibrary(tc.Project.ID)
			if err != nil {
				return nil, err
			}
			tag := strings.ToLower(strings.TrimSpace(a.Tag))
			status := strings.ToLower(strings.TrimSpace(a.Status))
			out := make([]any, 0, len(items))
			for _, it := range items {
				if status != "" && it.Status != status {
					continue
				}
				if tag != "" && !containsFold(it.Tags, tag) {
					continue
				}
				out = append(out, libraryItemSummary(it))
				if len(out) >= 60 {
					break
				}
			}
			return &ToolResult{Output: jsonOut(map[string]any{"count": len(out), "items": out}), Metadata: map[string]any{"count": len(out)}}, nil
		},
	}
}

func (tb *Toolbox) librarySearchTool() *Tool {
	return &Tool{
		Name:        "library_search",
		Description: "Full-text search this project's saved research library: paper titles, abstracts, TLDRs, tags and notes. Use it first whenever a question may connect to papers or findings saved in earlier sessions — it searches the compounded memory cheaply instead of listing everything. Returns matching papers with status, tags, notes and IDs. Papers matching all terms come first, followed by any-term matches ranked by relevance.",
		Parameters: mustSchema(`{
			"type":"object",
			"properties":{
				"query":{"type":"string","description":"Search terms: method name, benchmark, acronym, concept or phrase"},
				"status":{"type":"string","enum":["inbox","reading","used","cited","discarded"],"description":"Optional reading-status filter"},
				"tag":{"type":"string","description":"Optional tag filter"},
				"limit":{"type":"integer","minimum":1,"maximum":25,"description":"Maximum results (default 10)"}
			},
			"required":["query"],
			"additionalProperties":false
		}`),
		Run: func(tc *ToolContext, args json.RawMessage) (*ToolResult, error) {
			var a struct {
				Query  string `json:"query"`
				Status string `json:"status"`
				Tag    string `json:"tag"`
				Limit  int    `json:"limit"`
			}
			if err := unmarshalArgs(args, &a); err != nil {
				return nil, err
			}
			if strings.TrimSpace(a.Query) == "" {
				return nil, errors.New("query is required")
			}
			if a.Limit <= 0 {
				a.Limit = 10
			}
			if a.Limit > 25 {
				a.Limit = 25
			}
			status, err := normalizeStatus(a.Status)
			if err != nil {
				return nil, err
			}
			tag := strings.TrimSpace(a.Tag)
			fetchLimit := a.Limit
			if status != "" || tag != "" {
				fetchLimit = 100
			}
			items, err := tb.Store.SearchLibrary(tc.Project.ID, a.Query, fetchLimit)
			if err != nil {
				return nil, err
			}
			out := make([]any, 0, len(items))
			for _, it := range items {
				if status != "" && it.Status != status {
					continue
				}
				if tag != "" && !containsFold(it.Tags, tag) {
					continue
				}
				out = append(out, libraryItemSummary(it))
				if len(out) >= a.Limit {
					break
				}
			}
			return &ToolResult{
				Output:   jsonOut(map[string]any{"query": a.Query, "count": len(out), "items": out}),
				Metadata: map[string]any{"count": len(out)},
			}, nil
		},
	}
}

func (tb *Toolbox) searchDocumentsTool() *Tool {
	return &Tool{
		Name:        "search_documents",
		Description: "Full-text search this project's saved documents (research papers, design docs, plans, literature reviews, memos) by title or content. Returns document IDs, metadata and a highlighted snippet around the match; follow with read_document to read a full document or write_document with document_id to revise it. Use this to build on prior deliverables instead of duplicating them.",
		Parameters: mustSchema(`{
			"type":"object",
			"properties":{
				"query":{"type":"string","description":"Search terms to find in document titles or content"},
				"limit":{"type":"integer","minimum":1,"maximum":10,"description":"Maximum documents (default 5)"}
			},
			"required":["query"],
			"additionalProperties":false
		}`),
		Run: func(tc *ToolContext, args json.RawMessage) (*ToolResult, error) {
			var a struct {
				Query string `json:"query"`
				Limit int    `json:"limit"`
			}
			if err := unmarshalArgs(args, &a); err != nil {
				return nil, err
			}
			if strings.TrimSpace(a.Query) == "" {
				return nil, errors.New("query is required")
			}
			if a.Limit <= 0 {
				a.Limit = 5
			}
			if a.Limit > 10 {
				a.Limit = 10
			}
			docs, err := tb.Store.SearchDocuments(tc.Project.ID, a.Query, a.Limit)
			if err != nil {
				return nil, err
			}
			out := make([]any, 0, len(docs))
			for _, d := range docs {
				out = append(out, map[string]any{
					"document_id": d.ID, "title": d.Title, "kind": d.Kind, "filename": d.Filename,
					"bytes": d.Bytes, "updated_at": d.UpdatedAt, "snippet": d.Snippet,
				})
			}
			return &ToolResult{
				Output:   jsonOut(map[string]any{"query": a.Query, "count": len(out), "documents": out}),
				Metadata: map[string]any{"count": len(out)},
			}, nil
		},
	}
}

func containsFold(list []string, v string) bool {
	for _, x := range list {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}

func (tb *Toolbox) libraryNoteTool() *Tool {
	return &Tool{
		Name:        "library_note",
		Description: "Append a finding, method detail, number or limitation to a paper's notes in the project library (adds the paper to the library if needed). Use this to compound specific evidence for later sessions and documents.",
		Parameters: mustSchema(`{
			"type":"object",
			"properties":{
				"paper_id":{"type":"string","description":"Paper identifier"},
				"note":{"type":"string","description":"The note to store, with enough context to be useful later"}
			},
			"required":["paper_id","note"],
			"additionalProperties":false
		}`),
		Run: func(tc *ToolContext, args json.RawMessage) (*ToolResult, error) {
			var a struct {
				PaperID string `json:"paper_id"`
				Note    string `json:"note"`
			}
			if err := unmarshalArgs(args, &a); err != nil {
				return nil, err
			}
			if strings.TrimSpace(a.Note) == "" {
				return nil, errors.New("note is required")
			}
			p, err := tb.Research.GetPaper(tc.Ctx, a.PaperID, false)
			if err != nil {
				return nil, err
			}
			if err := tb.Store.AddToLibrary(tc.Project.ID, p.ID, "", ""); err != nil {
				return nil, err
			}
			n, err := tb.Store.AddNote(tc.Project.ID, p.ID, a.Note)
			if err != nil {
				return nil, err
			}
			return &ToolResult{Output: jsonOut(map[string]any{"ok": true, "paper_id": p.ID, "note_id": n.ID})}, nil
		},
	}
}
