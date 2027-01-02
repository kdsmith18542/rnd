// Package agent implements rnd's built-in R&D analyst: a cloud-LLM loop with
// read-only project context, scholarly research tools, a persistent project
// research library and Markdown document authoring. It never edits code or
// runs shell commands.
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"unicode/utf8"

	"github.com/kdsmith18542/rnd/internal/github"
	"github.com/kdsmith18542/rnd/internal/llm"
	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/research"
	"github.com/kdsmith18542/rnd/internal/store"
)

type ToolContext struct {
	Ctx     context.Context
	Project *model.Project
	Session *model.Session
}

type ToolResult struct {
	Output   string
	Metadata map[string]any
}

type Tool struct {
	Name        string
	Description string
	Parameters  json.RawMessage
	Run         func(tc *ToolContext, args json.RawMessage) (*ToolResult, error)
}

type Toolbox struct {
	Order    []string
	Tools    map[string]*Tool
	Store    *store.Store
	Research *research.Service
	GitHub   *github.Client
}

func NewToolbox(st *store.Store, rs *research.Service) *Toolbox {
	tb := &Toolbox{Tools: map[string]*Tool{}, Store: st, Research: rs, GitHub: github.New()}
	for _, t := range []*Tool{
		tb.researchSearchTool(),
		tb.researchPaperTool(),
		tb.researchCitationsTool(),
		tb.researchReferencesTool(),
		tb.researchRecommendTool(),
		tb.researchFulltextTool(),
		tb.librarySaveTool(),
		tb.libraryListTool(),
		tb.librarySearchTool(),
		tb.libraryNoteTool(),
		tb.projectFilesTool(),
		tb.projectReadTool(),
		tb.projectSearchTool(),
		tb.projectRepoTool(),
		tb.projectIssuesTool(),
		tb.projectPullRequestsTool(),
		tb.writeDocumentTool(),
		tb.readDocumentTool(),
		tb.listDocumentsTool(),
		tb.searchDocumentsTool(),
		tb.checkCitationsTool(),
		tb.documentBibliographyTool(),
	} {
		tb.add(t)
	}
	return tb
}

func (tb *Toolbox) add(t *Tool) {
	tb.Tools[t.Name] = t
	tb.Order = append(tb.Order, t.Name)
}

func (tb *Toolbox) Defs() []llm.ToolDef {
	out := make([]llm.ToolDef, 0, len(tb.Order))
	for _, name := range tb.Order {
		t := tb.Tools[name]
		out = append(out, llm.ToolDef{Name: t.Name, Description: t.Description, Parameters: t.Parameters})
	}
	return out
}

func (tb *Toolbox) Get(name string) *Tool { return tb.Tools[name] }

func mustSchema(s string) json.RawMessage {
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		panic("invalid tool schema: " + err.Error())
	}
	// Compact it so tool definitions stay token-efficient.
	b, _ := json.Marshal(v)
	return b
}

func jsonOut(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf(`{"error":%q}`, err.Error())
	}
	return string(b)
}

func unmarshalArgs(args json.RawMessage, dst any) error {
	raw := bytes.TrimSpace(args)
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("invalid arguments: %v", err)
	}
	return nil
}

func truncRunes(s string, n int) string {
	if n <= 0 || utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}

func summarizeToolCall(name string, args any) string {
	m, ok := args.(map[string]any)
	if !ok {
		return name
	}
	get := func(k string) string {
		if v, ok := m[k]; ok {
			return truncRunes(fmt.Sprint(v), 80)
		}
		return ""
	}
	switch name {
	case "research_search":
		return fmt.Sprintf("Search: %s", get("query"))
	case "research_paper", "research_citations", "research_references", "research_recommend", "research_fulltext":
		if get("query") != "" {
			return fmt.Sprintf("%s %s (%s)", name, get("paper_id"), get("query"))
		}
		return fmt.Sprintf("%s %s", name, get("paper_id"))
	case "library_save", "library_note":
		return fmt.Sprintf("%s %s", name, get("paper_id"))
	case "library_search":
		return fmt.Sprintf("Search library: %s", get("query"))
	case "search_documents":
		return fmt.Sprintf("Search documents: %s", get("query"))
	case "check_citations":
		return "Check citations"
	case "document_bibliography":
		return "Generate bibliography"
	case "project_read":
		return fmt.Sprintf("Read %s", get("path"))
	case "project_search":
		return fmt.Sprintf("Search project: %s", get("pattern"))
	case "write_document":
		if get("title") != "" {
			return fmt.Sprintf("Write document: %s", get("title"))
		}
		return "Update document"
	default:
		return name
	}
}
