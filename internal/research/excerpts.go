package research

import (
	"sort"
	"strings"
	"unicode/utf8"
)

// TruncateText truncates s to at most n runes, appending an ellipsis when cut.
func TruncateText(s string, n int) string {
	if n <= 0 || utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}

// PageExcerpt is a matching passage from extracted PDF text with its 1-based
// PDF page number (pdftotext separates pages with form feeds).
type PageExcerpt struct {
	Page int    `json:"page"`
	Text string `json:"text"`
}

// PageCount returns the number of pages implied by pdftotext page breaks.
func PageCount(text string) int {
	if text == "" {
		return 0
	}
	return strings.Count(text, "\f") + 1
}

func excerptTerms(query string) []string {
	var terms []string
	for _, w := range strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-')
	}) {
		if len(w) > 2 && !containsString(terms, w) {
			terms = append(terms, w)
		}
	}
	return terms
}

type pageParagraph struct {
	text string
	page int
}

func paragraphsWithPages(text string) []pageParagraph {
	var out []pageParagraph
	for i, pageText := range strings.Split(text, "\f") {
		for _, p := range SplitParagraphs(pageText) {
			out = append(out, pageParagraph{text: p, page: i + 1})
		}
	}
	return out
}

// FindPageExcerpts returns up to max passages from text that best match the
// query terms, in document order, with 1-based page numbers. It is a
// lightweight keyword search used to pull relevant passages out of extracted
// paper text.
func FindPageExcerpts(text, query string, max int) []PageExcerpt {
	terms := excerptTerms(query)
	if len(terms) == 0 {
		return nil
	}
	paras := paragraphsWithPages(text)
	type scored struct {
		idx   int
		score int
	}
	var hits []scored
	for i, p := range paras {
		low := strings.ToLower(p.text)
		score := 0
		for _, t := range terms {
			if strings.Contains(low, t) {
				score++
			}
		}
		if score > 0 {
			hits = append(hits, scored{i, score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		return hits[i].idx < hits[j].idx
	})
	if len(hits) > max {
		hits = hits[:max]
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].idx < hits[j].idx })
	out := make([]PageExcerpt, 0, len(hits))
	for _, h := range hits {
		para := paras[h.idx]
		p := strings.Join(strings.Fields(para.text), " ")
		if len(p) < 60 && h.idx+1 < len(paras) && paras[h.idx+1].page == para.page {
			p = p + " " + strings.Join(strings.Fields(paras[h.idx+1].text), " ")
		}
		out = append(out, PageExcerpt{Page: para.page, Text: TruncateText(p, 1600)})
	}
	return out
}

// FindExcerpts returns up to max paragraphs from text that best match the
// query terms, in document order. It is a lightweight keyword search used to
// pull relevant passages out of extracted paper text.
func FindExcerpts(text, query string, max int) []string {
	pageExcerpts := FindPageExcerpts(text, query, max)
	if len(pageExcerpts) == 0 {
		return nil
	}
	out := make([]string, len(pageExcerpts))
	for i, e := range pageExcerpts {
		out[i] = e.Text
	}
	return out
}

// SplitParagraphs splits extracted PDF text into paragraph-like chunks,
// dropping blank lines and bare page numbers.
func SplitParagraphs(text string) []string {
	var out []string
	var cur []string
	flush := func() {
		if len(cur) > 0 {
			out = append(out, strings.Join(cur, " "))
			cur = nil
		}
	}
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || isPageNumber(t) {
			flush()
			continue
		}
		cur = append(cur, t)
		if len(cur) >= 14 {
			flush()
		}
	}
	flush()
	return out
}

func isPageNumber(line string) bool {
	if len(line) == 0 || len(line) > 4 {
		return false
	}
	for _, r := range line {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func containsString(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
