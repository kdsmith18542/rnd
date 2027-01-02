package cite

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/store"
)

// BibliographyEntry is one formatted reference for a paper cited in a document.
type BibliographyEntry struct {
	PaperID string   `json:"paper_id"`
	Ref     string   `json:"ref"`
	Title   string   `json:"title"`
	Authors []string `json:"authors,omitempty"`
	Year    int      `json:"year,omitempty"`
	Venue   string   `json:"venue,omitempty"`
	URL     string   `json:"url,omitempty"`
	DOI     string   `json:"doi,omitempty"`
	ArxivID string   `json:"arxiv_id,omitempty"`
	Text    string   `json:"text"` // one Markdown reference line without the list marker
}

// Bibliography is the generated reference list for a document. Unresolved
// lists citations that could not be turned into an entry (unknown identifiers
// or citations without an identifier or match).
type Bibliography struct {
	Entries    []BibliographyEntry `json:"entries"`
	Unresolved []string            `json:"unresolved,omitempty"`
}

// BuildBibliography finds the papers a document cites and formats reference
// entries for every paper rnd knows. It uses only stored records.
func BuildBibliography(st *store.Store, doc *model.Document) (*Bibliography, error) {
	if st == nil || doc == nil {
		return nil, errors.New("store and document are required")
	}
	report, err := CheckDocument(st, doc)
	if err != nil {
		return nil, err
	}
	bib := &Bibliography{Entries: []BibliographyEntry{}}
	for _, cp := range report.Papers {
		if cp.PaperID == "" {
			bib.Unresolved = append(bib.Unresolved, cp.Ref)
			continue
		}
		paper, err := st.GetPaperByAlias(cp.PaperID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				bib.Unresolved = append(bib.Unresolved, cp.Ref)
				continue
			}
			return nil, err
		}
		bib.Entries = append(bib.Entries, newBibliographyEntry(cp.Ref, paper))
	}
	for _, u := range report.Unmatched {
		bib.Unresolved = append(bib.Unresolved, u.Text)
	}
	sort.SliceStable(bib.Entries, func(i, j int) bool {
		a, b := bib.Entries[i], bib.Entries[j]
		ka, kb := sortKey(a), sortKey(b)
		if ka != kb {
			return ka < kb
		}
		if a.Year != b.Year {
			return a.Year < b.Year
		}
		return strings.ToLower(a.Title) < strings.ToLower(b.Title)
	})
	return bib, nil
}

func sortKey(e BibliographyEntry) string {
	if len(e.Authors) > 0 {
		return strings.ToLower(lastName(e.Authors[0]))
	}
	return strings.ToLower(e.Title)
}

// formatAuthors returns the author list used in a reference entry. Very long
// author lists are shortened with "et al.".
func formatAuthors(authors []model.Author) []string {
	out := make([]string, 0, len(authors))
	for _, a := range authors {
		name := strings.Join(strings.Fields(a.Name), " ")
		if name == "" {
			continue
		}
		if len(out) == 6 {
			out = append(out, "et al.")
			break
		}
		out = append(out, name)
	}
	return out
}

func newBibliographyEntry(ref string, p *model.Paper) BibliographyEntry {
	title := strings.Join(strings.Fields(p.Title), " ")
	venue := strings.Join(strings.Fields(p.Venue), " ")
	url := bibliographyURL(p)
	e := BibliographyEntry{
		PaperID: p.ID,
		Ref:     ref,
		Title:   title,
		Authors: formatAuthors(p.Authors),
		Year:    p.Year,
		Venue:   venue,
		URL:     url,
		DOI:     p.DOI,
		ArxivID: p.ArxivID,
	}
	var b strings.Builder
	if len(e.Authors) > 0 {
		b.WriteString(strings.Join(e.Authors, ", "))
		b.WriteString(" ")
	}
	if e.Year > 0 {
		fmt.Fprintf(&b, "(%d). ", e.Year)
	} else {
		b.WriteString("(n.d.). ")
	}
	b.WriteString(title)
	if !strings.HasSuffix(title, ".") && !strings.HasSuffix(title, "?") && !strings.HasSuffix(title, "!") {
		b.WriteString(".")
	}
	if venue != "" {
		b.WriteString(" ")
		b.WriteString(venue)
		if !strings.HasSuffix(venue, ".") {
			b.WriteString(".")
		}
	}
	if e.URL != "" {
		b.WriteString(" ")
		b.WriteString(e.URL)
	}
	e.Text = b.String()
	return e
}

func bibliographyURL(p *model.Paper) string {
	if p.DOI != "" {
		return "https://doi.org/" + p.DOI
	}
	if p.ArxivID != "" {
		return "https://arxiv.org/abs/" + p.ArxivID
	}
	return p.URL
}

// Markdown renders the reference list as a Markdown bullet list, without a
// heading. An empty bibliography renders as an empty string.
func (b *Bibliography) Markdown() string {
	if b == nil || len(b.Entries) == 0 {
		return ""
	}
	var out strings.Builder
	for _, e := range b.Entries {
		out.WriteString("- ")
		out.WriteString(e.Text)
		out.WriteString("\n")
	}
	return out.String()
}

// InsertBibliography replaces an existing References/Bibliography section in
// the Markdown document with the generated list, or appends one when the
// document has none. When the bibliography has no entries the content is
// returned unchanged.
func InsertBibliography(content string, b *Bibliography) string {
	if b == nil || len(b.Entries) == 0 {
		return content
	}
	section := "## References\n\n" + b.Markdown()
	content = strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(content, "\n")
	start, heading, end := findReferenceSection(lines)
	if start >= 0 {
		replacement := heading + "\n\n" + b.Markdown()
		var out []string
		out = append(out, lines[:start]...)
		for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
			out = out[:len(out)-1]
		}
		if len(out) > 0 {
			out = append(out, "")
		}
		out = append(out, strings.Split(strings.TrimRight(replacement, "\n"), "\n")...)
		rest := lines[end:]
		hasRest := false
		for _, l := range rest {
			if strings.TrimSpace(l) != "" {
				hasRest = true
				break
			}
		}
		if hasRest {
			out = append(out, "")
			out = append(out, rest...)
		}
		return strings.Join(out, "\n")
	}
	trimmed := strings.TrimRight(content, "\n")
	if trimmed == "" {
		return section
	}
	return trimmed + "\n\n" + section
}

// findReferenceSection returns the line range of the first reference heading
// and the heading line itself (without its trailing newline). The range ends
// before the next heading of the same or a higher level.
func findReferenceSection(lines []string) (start int, heading string, end int) {
	fence := ""
	for i, line := range lines {
		bare := strings.TrimLeft(line, "> \t")
		if m := reFence.FindStringSubmatch(bare); m != nil {
			if fence == "" && !(m[1][0] == '`' && strings.Contains(m[2], "`")) {
				fence = m[1]
			} else if fence != "" && strings.HasPrefix(m[1], fence) && strings.TrimSpace(m[2]) == "" {
				fence = ""
			}
			continue
		}
		if fence != "" {
			continue
		}
		level := 0
		title := ""
		if m := reHeading.FindStringSubmatch(line); m != nil {
			level = len(m[1])
			title = m[2]
		} else if m := reUnderline.FindStringSubmatch(line); m != nil && i > 0 {
			prev := lines[i-1]
			if !strings.HasPrefix(strings.TrimSpace(prev), "- ") && !strings.HasPrefix(strings.TrimSpace(prev), "* ") {
				level = 1
				if m[1][0] == '-' {
					level = 2
				}
				title = strings.TrimSpace(prev)
				// The underlined heading starts one line earlier.
				if isReferenceHeading(title) {
					start = i - 1
					heading = prev + "\n" + line
					return start, heading, referenceSectionEnd(lines, i+1, level)
				}
			}
		} else if m := reBoldLine.FindStringSubmatch(line); m != nil && isReferenceHeading(m[1]) {
			level = 7
			title = m[1]
		}
		if level > 0 && isReferenceHeading(title) {
			start = i
			heading = line
			return start, heading, referenceSectionEnd(lines, i+1, level)
		}
	}
	return -1, "", -1
}

func referenceSectionEnd(lines []string, from, level int) int {
	fence := ""
	for i := from; i < len(lines); i++ {
		line := lines[i]
		bare := strings.TrimLeft(line, "> \t")
		if m := reFence.FindStringSubmatch(bare); m != nil {
			if fence == "" && !(m[1][0] == '`' && strings.Contains(m[2], "`")) {
				fence = m[1]
			} else if fence != "" && strings.HasPrefix(m[1], fence) && strings.TrimSpace(m[2]) == "" {
				fence = ""
			}
			continue
		}
		if fence != "" {
			continue
		}
		if m := reHeading.FindStringSubmatch(line); m != nil && len(m[1]) <= level {
			return trimTrailingBlank(lines, i)
		}
		if m := reBoldLine.FindStringSubmatch(line); m != nil && level >= 7 && isReferenceHeading(m[1]) {
			return trimTrailingBlank(lines, i)
		}
	}
	return len(lines)
}

func trimTrailingBlank(lines []string, i int) int {
	for i > 0 && strings.TrimSpace(lines[i-1]) == "" {
		i--
	}
	return i
}
