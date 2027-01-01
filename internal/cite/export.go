// Package cite formats saved papers as BibTeX and RIS bibliographies.
package cite

import (
	"fmt"
	"strings"

	"github.com/kdsmith18542/rnd/internal/model"
)

var titleStopwords = map[string]bool{
	"a": true, "an": true, "the": true, "on": true, "of": true, "for": true,
	"and": true, "in": true, "with": true, "via": true, "from": true, "to": true,
	"by": true, "at": true, "as": true, "is": true, "are": true, "or": true,
	"toward": true, "towards": true, "into": true, "over": true, "under": true,
}

func asciiLetters(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func lastName(name string) string {
	fields := strings.Fields(name)
	if len(fields) == 0 {
		return ""
	}
	return fields[len(fields)-1]
}

func firstTitleWord(title string) string {
	for _, f := range strings.Fields(strings.ToLower(title)) {
		w := asciiLetters(f)
		if w == "" || titleStopwords[w] {
			continue
		}
		return w
	}
	return ""
}

// BaseKey returns a citation key candidate such as "leviathan2023fast".
func BaseKey(p *model.Paper) string {
	if p == nil {
		return "paper"
	}
	author := "anon"
	if len(p.Authors) > 0 {
		if a := asciiLetters(lastName(p.Authors[0].Name)); a != "" {
			author = a
		}
	}
	year := "nd"
	if p.Year > 0 {
		year = fmt.Sprintf("%d", p.Year)
	}
	word := firstTitleWord(p.Title)
	if word == "" {
		word = "paper"
	}
	return author + year + word
}

func alphaSuffix(n int) string {
	// 1 -> a, 26 -> z, 27 -> aa, ...
	var b []byte
	for n > 0 {
		n--
		b = append([]byte{byte('a' + n%26)}, b...)
		n /= 26
	}
	return string(b)
}

// Keys returns unique citation keys for papers, appending a, b, ... to
// collisions while preserving order.
func Keys(papers []*model.Paper) []string {
	used := make(map[string]bool, len(papers))
	keys := make([]string, len(papers))
	for i, p := range papers {
		base := BaseKey(p)
		key := base
		if used[key] {
			for n := 1; ; n++ {
				candidate := base + alphaSuffix(n)
				if !used[candidate] {
					key = candidate
					break
				}
			}
		}
		used[key] = true
		keys[i] = key
	}
	return keys
}

func cleanField(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// escapeBib escapes text for a BibTeX field that LaTeX typesets.
func escapeBib(s string) string {
	s = cleanField(s)
	// BibTeX counts braces even when they are escaped, so a field whose braces
	// do not pair up needs commands instead.
	open, closing := `\{`, `\}`
	if !balancedBraces(s) {
		open, closing = `\textbraceleft{}`, `\textbraceright{}`
	}
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '{':
			b.WriteString(open)
		case '}':
			b.WriteString(closing)
		case '\\':
			b.WriteString(`\textbackslash{}`)
		case '~':
			b.WriteString(`\textasciitilde{}`)
		case '^':
			b.WriteString(`\textasciicircum{}`)
		case '&', '%', '$', '#', '_':
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func balancedBraces(s string) bool {
	depth := 0
	for _, r := range s {
		switch r {
		case '{':
			depth++
		case '}':
			if depth--; depth < 0 {
				return false
			}
		}
	}
	return depth == 0
}

// bibLink prepares a URL or identifier, which BibTeX styles print as is. Only
// characters that would break the entry are changed, to their URL encoding.
func bibLink(s string) string {
	return strings.NewReplacer("{", "%7B", "}", "%7D", `\`, "%5C").Replace(cleanField(s))
}

func bibURL(p *model.Paper) string {
	u := strings.TrimSpace(p.URL)
	if u == "" && p.DOI != "" {
		u = "https://doi.org/" + strings.TrimSpace(p.DOI)
	}
	if u == "" && p.ArxivID != "" {
		u = "https://arxiv.org/abs/" + strings.TrimSpace(p.ArxivID)
	}
	return cleanField(u)
}

func bibEntry(key string, p *model.Paper) string {
	entryType := "misc"
	if strings.TrimSpace(p.Venue) != "" {
		entryType = "article"
	}
	var fields []string
	add := func(name, value string) {
		value = strings.TrimSpace(value)
		if value != "" {
			fields = append(fields, fmt.Sprintf("  %s = {%s}", name, value))
		}
	}
	if len(p.Authors) > 0 {
		names := make([]string, 0, len(p.Authors))
		for _, a := range p.Authors {
			if name := escapeBib(a.Name); name != "" {
				names = append(names, name)
			}
		}
		add("author", strings.Join(names, " and "))
	}
	add("title", escapeBib(p.Title))
	if p.Year > 0 {
		add("year", fmt.Sprintf("%d", p.Year))
	}
	if entryType == "article" {
		add("journal", escapeBib(p.Venue))
	}
	if p.DOI != "" {
		add("doi", bibLink(p.DOI))
	}
	if p.ArxivID != "" {
		add("eprint", bibLink(p.ArxivID))
		add("archivePrefix", "arXiv")
	}
	if u := bibURL(p); u != "" {
		add("url", bibLink(u))
	}
	if p.Abstract != "" {
		add("abstract", escapeBib(p.Abstract))
	}
	return fmt.Sprintf("@%s{%s,\n%s\n}\n", entryType, key, strings.Join(fields, ",\n"))
}

// ExportBibTeX renders papers as BibTeX entries with unique citation keys.
func ExportBibTeX(papers []*model.Paper) string {
	keys := Keys(papers)
	var b strings.Builder
	for i, p := range papers {
		if p == nil {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(bibEntry(keys[i], p))
	}
	return b.String()
}

func risValue(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func risLine(tag, value string) string {
	value = risValue(value)
	if value == "" {
		return ""
	}
	return fmt.Sprintf("%s  - %s\n", tag, value)
}

func risRecord(p *model.Paper) string {
	var b strings.Builder
	typ := "GEN"
	if strings.TrimSpace(p.Venue) != "" || p.DOI != "" {
		typ = "JOUR"
	}
	b.WriteString(risLine("TY", typ))
	b.WriteString(risLine("TI", p.Title))
	for _, a := range p.Authors {
		b.WriteString(risLine("AU", a.Name))
	}
	if p.Year > 0 {
		b.WriteString(risLine("PY", fmt.Sprintf("%d", p.Year)))
	}
	b.WriteString(risLine("JO", p.Venue))
	b.WriteString(risLine("DO", p.DOI))
	b.WriteString(risLine("UR", p.URL))
	if p.URL == "" && p.ArxivID != "" {
		b.WriteString(risLine("UR", "https://arxiv.org/abs/"+p.ArxivID))
	}
	b.WriteString(risLine("AB", p.Abstract))
	for _, f := range p.Fields {
		b.WriteString(risLine("KW", f))
	}
	b.WriteString("ER  - \n")
	return b.String()
}

// ExportRIS renders papers as RIS records.
func ExportRIS(papers []*model.Paper) string {
	var b strings.Builder
	for _, p := range papers {
		if p == nil {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(risRecord(p))
	}
	return b.String()
}

// FirstAuthorYear returns a compact human-readable citation hint, e.g.
// "Leviathan et al., 2023".
func FirstAuthorYear(p *model.Paper) string {
	if p == nil {
		return ""
	}
	author := ""
	if len(p.Authors) > 0 {
		author = strings.TrimSpace(lastName(p.Authors[0].Name))
		if len(p.Authors) > 1 {
			author += " et al."
		}
	}
	year := ""
	if p.Year > 0 {
		year = fmt.Sprintf("%d", p.Year)
	}
	switch {
	case author != "" && year != "":
		return author + ", " + year
	case author != "":
		return author
	case year != "":
		return year
	default:
		return ""
	}
}
