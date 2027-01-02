package cite

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/store"
)

func TestBuildBibliography(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	pr, err := st.CreateProject(t.TempDir(), "Bibliography")
	if err != nil {
		t.Fatal(err)
	}
	attn := &model.Paper{
		Title: "Attention Is All You Need", Year: 2017, Venue: "NeurIPS",
		ArxivID: "1706.03762", DOI: "10.5555/attention",
		Authors: []model.Author{{Name: "Ashish Vaswani"}, {Name: "Noam Shazeer"}},
	}
	if _, err := st.SavePaper(attn); err != nil {
		t.Fatal(err)
	}
	if err := st.AddToLibrary(pr.ID, attn.ID, "used", ""); err != nil {
		t.Fatal(err)
	}
	known := &model.Paper{
		Title: "A Known But Unsaved Paper", Year: 2023, Venue: "Journal of Tests",
		DOI: "10.5555/known", Authors: []model.Author{{Name: "Ada Lovelace"}},
	}
	if _, err := st.SavePaper(known); err != nil {
		t.Fatal(err)
	}
	doc := &model.Document{
		ProjectID: pr.ID, Title: "Review", Kind: model.DocKindReview,
		Content: "# Review\n\nWe use attention (Vaswani et al., 2017, arXiv:1706.03762), " +
			"a known paper (Lovelace, 2023, DOI: 10.5555/known), " +
			"an unknown paper (Nobody, 2021, arXiv:2101.99999) and (Missing et al., 2020).\n",
	}
	if err := st.SaveDocument(doc); err != nil {
		t.Fatal(err)
	}
	bib, err := BuildBibliography(st, doc)
	if err != nil {
		t.Fatal(err)
	}
	if len(bib.Entries) != 2 {
		t.Fatalf("entries = %+v", bib.Entries)
	}
	// Sorted by first author's surname: Lovelace before Vaswani.
	first, second := bib.Entries[0], bib.Entries[1]
	if first.PaperID != known.ID || first.Title != "A Known But Unsaved Paper" ||
		first.Year != 2023 || first.Venue != "Journal of Tests" || first.URL != "https://doi.org/10.5555/known" {
		t.Fatalf("first entry = %+v", first)
	}
	if first.Text != "Ada Lovelace (2023). A Known But Unsaved Paper. Journal of Tests. https://doi.org/10.5555/known" {
		t.Fatalf("first text = %q", first.Text)
	}
	if second.PaperID != attn.ID || len(second.Authors) != 2 ||
		!strings.Contains(second.Text, "Ashish Vaswani, Noam Shazeer (2017). Attention Is All You Need. NeurIPS.") ||
		!strings.Contains(second.Text, "https://doi.org/10.5555/attention") {
		t.Fatalf("second entry = %+v", second)
	}
	joined := strings.Join(bib.Unresolved, "|")
	if !strings.Contains(joined, "arxiv:2101.99999") || !strings.Contains(joined, "Missing et al., 2020") {
		t.Fatalf("unresolved = %v", bib.Unresolved)
	}
	if !strings.HasPrefix(bib.Markdown(), "- Ada Lovelace (2023).") || !strings.Contains(bib.Markdown(), "\n- Ashish Vaswani, Noam Shazeer (2017).") {
		t.Fatalf("markdown = %q", bib.Markdown())
	}

	// The generated entries check cleanly against the library/records: the
	// previously unsaved paper is reported as not saved, not as unknown.
	updated := doc
	updated.Content = InsertBibliography(doc.Content, bib)
	report, err := CheckDocument(st, updated)
	if err != nil {
		t.Fatal(err)
	}
	if report.Summary.Unknown != 1 || report.Summary.NotSaved != 1 || report.Summary.Papers != 3 {
		t.Fatalf("check after insert = %+v", report.Summary)
	}
}

func TestInsertBibliography(t *testing.T) {
	bib := &Bibliography{Entries: []BibliographyEntry{
		{Text: "Ada Lovelace (2023). A Paper. Venue. https://doi.org/10.1/a"},
		{Text: "Grace Hopper (2024). Another Paper. https://arxiv.org/abs/2401.00001"},
	}}
	// Appends a section when none exists.
	got := InsertBibliography("# Notes\n\nSome text.\n", bib)
	if !strings.HasPrefix(got, "# Notes\n\nSome text.\n\n## References\n\n- Ada Lovelace") {
		t.Fatalf("append = %q", got)
	}

	// Replaces an existing reference section and keeps the following section.
	withRefs := "# Notes\n\nSome text.\n\n## References\n\n- Old manual entry\n\n## Appendix\n\nMore text.\n"
	got = InsertBibliography(withRefs, bib)
	if strings.Contains(got, "Old manual entry") || !strings.Contains(got, "- Ada Lovelace (2023)") ||
		!strings.Contains(got, "\n\n## Appendix\n\nMore text.") {
		t.Fatalf("replace = %q", got)
	}
	if strings.Count(got, "## References") != 1 {
		t.Fatalf("reference headings = %d: %q", strings.Count(got, "## References"), got)
	}

	// A fake heading inside a fenced code block is ignored.
	code := "# Notes\n\n```md\n## References\nnot a real section\n```\n\nText.\n"
	got = InsertBibliography(code, bib)
	if !strings.Contains(got, "not a real section") || !strings.Contains(got, "\n\n## References\n\n- Ada Lovelace") {
		t.Fatalf("code = %q", got)
	}

	// An empty bibliography leaves the document alone.
	if got := InsertBibliography("unchanged", &Bibliography{}); got != "unchanged" {
		t.Fatalf("empty = %q", got)
	}
	if got := (&Bibliography{}).Markdown(); got != "" {
		t.Fatalf("empty markdown = %q", got)
	}
}
