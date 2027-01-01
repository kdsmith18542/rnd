package cite

import (
	"fmt"
	"strings"
)

// Line sums up a report in one line, such as "5 papers: 3 in the library, 1 not
// saved, 1 unknown to rnd; 1 with different details".
func (r *Report) Line() string {
	s := r.Summary
	if s.Papers == 0 && s.Unmatched == 0 && r.Matched == 0 {
		return "no citations found"
	}
	line := "no papers cited by identifier"
	if s.Papers > 0 {
		line = count(s.Papers, "paper") + ": " + fmt.Sprintf("%d in the library", s.Saved)
		if s.NotSaved > 0 {
			line += fmt.Sprintf(", %d not saved", s.NotSaved)
		}
		if s.Unknown > 0 {
			line += fmt.Sprintf(", %d unknown to rnd", s.Unknown)
		}
	}
	if s.Differs > 0 {
		line += fmt.Sprintf("; %d with different details", s.Differs)
	}
	if s.Unmatched > 0 {
		line += fmt.Sprintf("; %d without an identifier or a match", s.Unmatched)
	}
	return line
}

func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// maxBriefItems limits how many problems Brief lists.
const maxBriefItems = 25

// Brief is the form of a report that tools return to a model: the counts and
// what needs attention.
func (r *Report) Brief() map[string]any {
	out := map[string]any{"summary": r.Line(), "issues": r.Issues()}
	if r.Issues() == 0 {
		return out
	}
	left := maxBriefItems
	var papers []CitedPaper
	for _, p := range r.Papers {
		if (p.Status != StatusSaved || len(p.Differences) > 0) && left > 0 {
			papers = append(papers, p)
			left--
		}
	}
	unmatched := r.Unmatched[:min(left, len(r.Unmatched))]
	if len(papers) > 0 {
		out["papers"] = papers
	}
	if len(unmatched) > 0 {
		out["unmatched"] = unmatched
	}
	if hidden := r.Issues() - len(papers) - len(unmatched); hidden > 0 {
		out["not_listed"] = hidden
	}
	out["meaning"] = "differences: the title, author or year written next to the identifier does not fit the paper it belongs to. " +
		"unknown: rnd has no record of the identifier, so look it up before you rely on it. " +
		"not_saved: rnd has seen the paper, but it is not in this project's library. " +
		"unmatched: no identifier is given and no paper with that author and year, or title, was found. " +
		"The check uses only what rnd has stored and does not show whether a paper supports a claim."
	return out
}

// Text renders a report for a terminal.
func (r *Report) Text() string {
	var b strings.Builder
	section := func(title string, match func(CitedPaper) bool) {
		first := true
		for _, p := range r.Papers {
			if !match(p) {
				continue
			}
			if first {
				fmt.Fprintf(&b, "\n%s\n", title)
				first = false
			}
			fmt.Fprintf(&b, "  %s (%s)%s\n", p.Ref, lineList(p.Lines), describePaper(p, len(p.Differences) > 0))
			for _, d := range p.Differences {
				fmt.Fprintf(&b, "    line %d, %s: %q, but the record says %q\n", d.Line, d.Field, d.Written, d.Recorded)
			}
		}
	}
	section("Details that do not fit the identifier:", func(p CitedPaper) bool { return len(p.Differences) > 0 })
	section("Unknown to rnd. Look them up with `rnd paper <id>`:", func(p CitedPaper) bool { return p.Status == StatusUnknown })
	section("Not saved in this project. Add them with `rnd library add <id>`:", func(p CitedPaper) bool { return p.Status == StatusNotSaved && len(p.Differences) == 0 })
	if len(r.Unmatched) > 0 {
		b.WriteString("\nNo identifier, and no match by author and year or by title:\n")
		for _, u := range r.Unmatched {
			fmt.Fprintf(&b, "  %s (%s)\n", u.Text, lineList(u.Lines))
		}
	}
	return b.String()
}

func describePaper(p CitedPaper, withStatus bool) string {
	if p.Title == "" {
		return ""
	}
	out := "  " + p.Title
	if p.AuthorYear != "" {
		out += " (" + p.AuthorYear + ")"
	}
	if withStatus && p.Status == StatusNotSaved {
		out += ", not saved"
	}
	return out
}

func lineList(lines []int) string {
	parts := make([]string, 0, 5)
	for i, n := range lines {
		if i == 5 {
			parts = append(parts, fmt.Sprintf("and %d more", len(lines)-i))
			break
		}
		parts = append(parts, fmt.Sprint(n))
	}
	if len(lines) == 1 {
		return "line " + parts[0]
	}
	return "lines " + strings.Join(parts, ", ")
}
