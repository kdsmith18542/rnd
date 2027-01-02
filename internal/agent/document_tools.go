package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/kdsmith18542/rnd/internal/cite"
	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/store"
)

// ---- Document tools ----

func (tb *Toolbox) writeDocumentTool() *Tool {
	return &Tool{
		Name:        "write_document",
		Description: "Create or update a Markdown deliverable for the selected project: research_paper, design_doc, plan, literature_review or memo. The document is stored in the project's Documents (visible in the GUI, exportable to the project folder). Pass document_id to replace an existing document's title/kind/content. Write complete, well-structured, citation-grounded documents; never write production code (architecture, algorithms in prose and evaluation plans are fine). The result includes a check of the document's citations against the library.",
		Parameters: mustSchema(`{
			"type":"object",
			"properties":{
				"document_id":{"type":"string","description":"Existing document ID to update; omit to create a new document"},
				"title":{"type":"string","description":"Document title (required for new documents)"},
				"kind":{"type":"string","enum":["research_paper","design_doc","plan","literature_review","memo"],"description":"Document kind (default memo for new documents)"},
				"content":{"type":"string","description":"Complete Markdown content of the document"},
				"filename":{"type":"string","description":"Optional file name (without path) used when exporting, e.g. rag-for-code-design.md"}
			},
			"required":["content"],
			"additionalProperties":false
		}`),
		Run: func(tc *ToolContext, args json.RawMessage) (*ToolResult, error) {
			var a struct {
				DocumentID string `json:"document_id"`
				Title      string `json:"title"`
				Kind       string `json:"kind"`
				Content    string `json:"content"`
				Filename   string `json:"filename"`
			}
			if err := unmarshalArgs(args, &a); err != nil {
				return nil, err
			}
			if strings.TrimSpace(a.Content) == "" {
				return nil, errors.New("content is required")
			}
			if len(a.Content) > 400_000 {
				return nil, errors.New("content is too large (limit 400k characters)")
			}
			var doc *model.Document
			isNew := false
			if id := strings.TrimSpace(a.DocumentID); id != "" {
				existing, err := tb.Store.GetDocument(id)
				if err != nil {
					return nil, fmt.Errorf("document %q not found", id)
				}
				if existing.ProjectID != tc.Project.ID {
					return nil, fmt.Errorf("document %q belongs to another project", id)
				}
				doc = existing
				if strings.TrimSpace(a.Title) != "" {
					doc.Title = strings.TrimSpace(a.Title)
				}
				if strings.TrimSpace(a.Kind) != "" {
					doc.Kind = store.NormalizeDocKind(a.Kind)
				}
				if strings.TrimSpace(a.Filename) != "" {
					doc.Filename = a.Filename
				}
				doc.Content = a.Content
				doc.SessionID = tc.Session.ID
			} else {
				isNew = true
				title := strings.TrimSpace(a.Title)
				if title == "" {
					return nil, errors.New("title is required when creating a new document")
				}
				doc = &model.Document{
					ProjectID: tc.Project.ID,
					SessionID: tc.Session.ID,
					Title:     title,
					Kind:      store.NormalizeDocKind(a.Kind),
					Filename:  a.Filename,
					Content:   a.Content,
				}
			}
			if err := tb.Store.SaveDocument(doc); err != nil {
				return nil, err
			}
			out := map[string]any{
				"ok":          true,
				"document_id": doc.ID,
				"title":       doc.Title,
				"kind":        doc.Kind,
				"filename":    doc.Filename,
				"bytes":       len(doc.Content),
				"updated":     !isNew,
				"note":        "Saved to the project's Documents tab (the user can read and export it there).",
			}
			if report, err := cite.CheckDocument(tb.Store, doc); err != nil {
				out["citations"] = map[string]any{"error": "the document is saved, but its citations could not be checked: " + err.Error()}
			} else {
				out["citations"] = report.Brief()
			}
			meta := map[string]any{
				"document_id": doc.ID,
				"title":       doc.Title,
				"kind":        doc.Kind,
				"filename":    doc.Filename,
				"bytes":       len(doc.Content),
				"updated":     !isNew,
				"session_id":  doc.SessionID,
				"updated_at":  doc.UpdatedAt,
			}
			return &ToolResult{Output: jsonOut(out), Metadata: meta}, nil
		},
	}
}

func (tb *Toolbox) readDocumentTool() *Tool {
	return &Tool{
		Name:        "read_document",
		Description: "Read a full document from the selected project's Documents (for revising or extending it with write_document + document_id).",
		Parameters: mustSchema(`{
			"type":"object",
			"properties":{"document_id":{"type":"string","description":"Document ID"}},
			"required":["document_id"],
			"additionalProperties":false
		}`),
		Run: func(tc *ToolContext, args json.RawMessage) (*ToolResult, error) {
			var a struct {
				DocumentID string `json:"document_id"`
			}
			if err := unmarshalArgs(args, &a); err != nil {
				return nil, err
			}
			doc, err := tb.Store.GetDocument(strings.TrimSpace(a.DocumentID))
			if err != nil {
				return nil, fmt.Errorf("document not found: %s", a.DocumentID)
			}
			if doc.ProjectID != tc.Project.ID {
				return nil, errors.New("document belongs to another project")
			}
			return &ToolResult{Output: jsonOut(map[string]any{
				"document_id": doc.ID, "title": doc.Title, "kind": doc.Kind, "filename": doc.Filename,
				"content": truncRunes(doc.Content, 120000), "bytes": len(doc.Content),
			})}, nil
		},
	}
}

func (tb *Toolbox) listDocumentsTool() *Tool {
	return &Tool{
		Name:        "list_documents",
		Description: "List the documents already in the selected project's Documents (id, title, kind, filename, size, updated time) so you can build on or update them instead of duplicating work.",
		Parameters:  mustSchema(`{"type":"object","properties":{},"additionalProperties":false}`),
		Run: func(tc *ToolContext, args json.RawMessage) (*ToolResult, error) {
			docs, err := tb.Store.ListDocuments(tc.Project.ID)
			if err != nil {
				return nil, err
			}
			out := make([]any, 0, len(docs))
			for _, d := range docs {
				out = append(out, map[string]any{
					"document_id": d.ID, "title": d.Title, "kind": d.Kind, "filename": d.Filename,
					"bytes": d.Bytes, "updated_at": d.UpdatedAt,
				})
			}
			return &ToolResult{Output: jsonOut(map[string]any{"count": len(out), "documents": out})}, nil
		},
	}
}

func (tb *Toolbox) checkCitationsTool() *Tool {
	return &Tool{
		Name:        "check_citations",
		Description: "Check the citations of a saved document against this project's library: which cited papers are saved, which are not or are unknown to rnd, and where a title, author or year does not fit the identifier next to it. Uses only stored records. write_document already returns this check; use the tool for existing documents, or after saving papers.",
		Parameters: mustSchema(`{
			"type":"object",
			"properties":{"document_id":{"type":"string","description":"Document ID"}},
			"required":["document_id"],
			"additionalProperties":false
		}`),
		Run: func(tc *ToolContext, args json.RawMessage) (*ToolResult, error) {
			var a struct {
				DocumentID string `json:"document_id"`
			}
			if err := unmarshalArgs(args, &a); err != nil {
				return nil, err
			}
			doc, err := tb.Store.GetDocument(strings.TrimSpace(a.DocumentID))
			if err != nil {
				return nil, fmt.Errorf("document not found: %s", a.DocumentID)
			}
			if doc.ProjectID != tc.Project.ID {
				return nil, errors.New("document belongs to another project")
			}
			report, err := cite.CheckDocument(tb.Store, doc)
			if err != nil {
				return nil, err
			}
			return &ToolResult{Output: jsonOut(map[string]any{"document_id": doc.ID, "title": doc.Title, "citations": report.Brief()})}, nil
		},
	}
}

func (tb *Toolbox) documentBibliographyTool() *Tool {
	return &Tool{
		Name:        "document_bibliography",
		Description: "Generate a reference list from the papers a saved document cites by identifier, using stored records only, and optionally insert it as the document's References section. Use insert=true to append or refresh the References section; unresolved citations are reported and left out.",
		Parameters: mustSchema(`{
			"type":"object",
			"properties":{
				"document_id":{"type":"string","description":"Document ID"},
				"insert":{"type":"boolean","description":"Insert/replace the References section in the document (default false: preview only)"}
			},
			"required":["document_id"],
			"additionalProperties":false
		}`),
		Run: func(tc *ToolContext, args json.RawMessage) (*ToolResult, error) {
			var a struct {
				DocumentID string `json:"document_id"`
				Insert     bool   `json:"insert"`
			}
			if err := unmarshalArgs(args, &a); err != nil {
				return nil, err
			}
			doc, err := tb.Store.GetDocument(strings.TrimSpace(a.DocumentID))
			if err != nil {
				return nil, fmt.Errorf("document not found: %s", a.DocumentID)
			}
			if doc.ProjectID != tc.Project.ID {
				return nil, errors.New("document belongs to another project")
			}
			bib, err := cite.BuildBibliography(tb.Store, doc)
			if err != nil {
				return nil, err
			}
			inserted := false
			if a.Insert {
				if len(bib.Entries) == 0 {
					return nil, errors.New("no cited papers could be resolved; nothing was inserted")
				}
				content := cite.InsertBibliography(doc.Content, bib)
				if content != doc.Content {
					doc.Content = content
					if err := tb.Store.SaveDocument(doc); err != nil {
						return nil, err
					}
					inserted = true
				}
			}
			out := map[string]any{
				"document_id": doc.ID, "title": doc.Title, "count": len(bib.Entries),
				"entries": bib.Entries, "unresolved": bib.Unresolved, "markdown": bib.Markdown(),
				"inserted": inserted, "bytes": len(doc.Content),
			}
			return &ToolResult{Output: jsonOut(out), Metadata: map[string]any{"document_id": doc.ID, "count": len(bib.Entries), "inserted": inserted}}, nil
		},
	}
}

// summarizeToolCall makes a short human-readable label for a tool invocation.
