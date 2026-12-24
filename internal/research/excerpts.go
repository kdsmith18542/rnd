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

// FindExcerpts returns up to max paragraphs from text that best match the
// query terms, in document order. It is a lightweight keyword search used to
// pull relevant passages out of extracted paper text.
func FindExcerpts(text, query string, max int) []string {
	var terms []string
	for _, w := range strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-')
	}) {
		if len(w) > 2 && !containsString(terms, w) {
			terms = append(terms, w)
		}
	}
	if len(terms) == 0 {
		return nil
	}
	paras := SplitParagraphs(text)
	type scored struct {
		idx   int
		score int
	}
	var hits []scored
	for i, p := range paras {
		low := strings.ToLower(p)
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
	out := make([]string, 0, len(hits))
	for _, h := range hits {
		p := strings.Join(strings.Fields(paras[h.idx]), " ")
		if len(p) < 60 && h.idx+1 < len(paras) {
			p = p + " " + strings.Join(strings.Fields(paras[h.idx+1]), " ")
		}
		out = append(out, TruncateText(p, 1600))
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
