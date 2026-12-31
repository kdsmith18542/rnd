package cli

import (
	"strings"

	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/research"
)

// briefPaper renders a compact, harness-friendly paper summary for --brief
// JSON output: no abstract, at most four authors and short identifiers. It
// mirrors the summaries returned by the analyst and MCP tools.
func briefPaper(p *model.Paper) map[string]any {
	m := map[string]any{"paper_id": p.ID, "title": p.Title}
	if p.Year > 0 {
		m["year"] = p.Year
	}
	if p.Venue != "" {
		m["venue"] = p.Venue
	}
	if p.CitationCnt > 0 {
		m["citations"] = p.CitationCnt
	}
	if p.TLDR != "" {
		m["tldr"] = p.TLDR
	}
	if len(p.Authors) > 0 {
		names := make([]string, 0, 5)
		for i, a := range p.Authors {
			if i >= 4 {
				names = append(names, "et al.")
				break
			}
			names = append(names, a.Name)
		}
		m["authors"] = strings.Join(names, ", ")
	}
	if p.ArxivID != "" {
		m["arxiv_id"] = p.ArxivID
	}
	if p.DOI != "" {
		m["doi"] = p.DOI
	}
	if p.PDFURL != "" {
		m["pdf_url"] = p.PDFURL
	}
	if len(p.Sources) > 0 {
		m["sources"] = strings.Join(p.Sources, ",")
	}
	return m
}

// briefPapers converts a paper list for --brief JSON output.
func briefPapers(papers []*model.Paper) []map[string]any {
	out := make([]map[string]any, 0, len(papers))
	for _, p := range papers {
		out = append(out, briefPaper(p))
	}
	return out
}

// briefLibraryItem is the --brief form of a saved library item: compact paper
// metadata plus status, tags and notes trimmed to 500 characters.
func briefLibraryItem(it *model.LibraryItem) map[string]any {
	m := briefPaper(it.Paper)
	m["status"] = it.Status
	if len(it.Tags) > 0 {
		m["tags"] = it.Tags
	}
	if len(it.Notes) > 0 {
		notes := make([]string, 0, len(it.Notes))
		for _, n := range it.Notes {
			notes = append(notes, research.TruncateText(n.Body, 500))
		}
		m["notes"] = notes
	}
	return m
}

func briefLibraryItems(items []*model.LibraryItem) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		out = append(out, briefLibraryItem(it))
	}
	return out
}

// briefRelated converts citation/reference results for --brief JSON output,
// keeping up to three short citation contexts per item.
func briefRelated(res *research.RelatedResult) map[string]any {
	items := make([]map[string]any, 0, len(res.Items))
	for _, c := range res.Items {
		if c.Paper == nil {
			continue
		}
		m := briefPaper(c.Paper)
		if len(c.Contexts) > 0 {
			ctxs := make([]string, 0, 3)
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
	return out
}
