package cite

import (
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/kdsmith18542/rnd/internal/model"
)

// identifier is a paper identifier found in text.
type identifier struct {
	start, end int
	kind       string   // arxiv, doi, openalex, s2, corpusid, pubmed or title
	refs       []string // normalised forms to look up, the most likely first
}

const (
	arxivPattern = `(\d{4}\.\d{3,7}|[a-z][a-z-]*(?:\.[a-z]{2})?/\d{7})(?:v\d+)?\b`
	doiPattern   = `10\.\d{4,9}/(?:\(sici\)\S+|[^\s<>"“”’…–—|` + "`" + `]+)`
)

var (
	reURL = regexp.MustCompile(`(?i)(?:https?://|\b(?:www\.|export\.|dx\.|api\.)?(?:arxiv|doi|openalex|semanticscholar)\.org/)[^\s<>"|` + "`" + `\x01-\x03]+`)

	reURLArxiv    = regexp.MustCompile(`(?i)^(?:[a-z0-9-]+\.)*(?:ar5iv|arxiv)\.org/(?:abs|pdf|html)/` + arxivPattern)
	reURLOpenAlex = regexp.MustCompile(`(?i)^(?:[a-z0-9-]+\.)*openalex\.org/(?:works/)?(w\d{4,})\b`)
	reURLS2       = regexp.MustCompile(`(?i)^(?:[a-z0-9-]+\.)*semanticscholar\.org/(?:paper|arxiv|reader)/(?:[^?#]*/)?([0-9a-f]{40})\b`)
	reURLCorpus   = regexp.MustCompile(`(?i)^(?:[a-z0-9-]+\.)*semanticscholar\.org/corpusid:(\d+)`)
	reURLPubMed   = regexp.MustCompile(`(?i)^(?:pubmed\.ncbi\.nlm\.nih\.gov|(?:www\.)?ncbi\.nlm\.nih\.gov/pubmed)/(\d+)`)
	reDOI         = regexp.MustCompile(`(?i)` + doiPattern)

	reNextDOI = regexp.MustCompile(`[,;](?:doi:)?10\.\d{4,9}/`) // a list without spaces

	// Publisher pages add these to the DOI in their addresses.
	reDOIPageSuffix = regexp.MustCompile(`(?i)(?:/(?:full|pdf|epdf|abstract|abs|meta|html|fulltext|references)|\.(?:full|pdf|abstract|html)|v\d+)+$`)

	rePlain = []struct {
		kind string
		re   *regexp.Regexp
	}{
		{"arxiv", regexp.MustCompile(`(?i)\barxiv(?:id)?[\s:]*(?:preprint|identifier|id)?[\s:]*` + arxivPattern)},
		{"doi", regexp.MustCompile(`(?i)(?:\bdoi[\s:]*)?\b(` + doiPattern + `)`)},
		{"openalex", regexp.MustCompile(`(?i)\bopenalex[\s:]*(?:id)?[\s:]*(w\d{4,})\b`)},
		{"s2", regexp.MustCompile(`(?i)\b(?:s2|paperid):\s*([0-9a-f]{40})\b`)},
		{"corpusid", regexp.MustCompile(`(?i)\bcorpus\s?id:\s*(\d+)\b`)},
		{"pubmed", regexp.MustCompile(`(?i)\b(?:pmid|pubmed)[\s:]+(?:id)?[\s:]*(\d{4,9})\b`)},
		{"title", regexp.MustCompile(`\btitle:([0-9a-f]{12})\b`)},
	}
)

// trimReference cuts the punctuation that surrounds an identifier or address in
// running text: a closing bracket without its opening one, and trailing marks.
func trimReference(s string) string {
	var open []rune
	closer := map[rune]rune{')': '(', ']': '[', '}': '{', '>': '<'}
scan:
	for i, r := range s {
		switch r {
		case '(', '[', '{', '<':
			open = append(open, r)
		case ')', ']', '}', '>':
			if len(open) == 0 || open[len(open)-1] != closer[r] {
				s = s[:i]
				break scan
			}
			open = open[:len(open)-1]
		}
	}
	return strings.TrimRight(s, `.,;:!?'"*_~\([{<’”…`)
}

// makeRefs returns the lookup forms of an identifier.
func makeRefs(kind, value string) (string, []string) {
	switch kind {
	case "arxiv":
		return kind, []string{"arxiv:" + model.NormalizeArxivID(value)}
	case "openalex":
		return kind, []string{"openalex:" + model.NormalizeOpenAlexID(value)}
	case "doi":
		doi := model.NormalizeDOI(strings.ReplaceAll(value, `\`, ""))
		if id, ok := strings.CutPrefix(doi, "10.48550/arxiv."); ok {
			return "arxiv", []string{"arxiv:" + model.NormalizeArxivID(id), "doi:" + doi}
		}
		return kind, []string{"doi:" + doi}
	}
	return kind, []string{kind + ":" + strings.ToLower(value)}
}

// parseURL reads the identifier from the address of a paper. It reports false
// for any other address.
func parseURL(raw string) (kind string, refs []string, ok bool) {
	addr := raw
	if _, rest, found := strings.Cut(addr, "://"); found {
		addr = rest
	}
	for _, p := range []struct {
		kind string
		re   *regexp.Regexp
	}{{"arxiv", reURLArxiv}, {"openalex", reURLOpenAlex}, {"s2", reURLS2}, {"corpusid", reURLCorpus}, {"pubmed", reURLPubMed}} {
		if m := p.re.FindStringSubmatch(addr); m != nil {
			kind, refs = makeRefs(p.kind, m[1])
			return kind, refs, true
		}
	}
	addr, _, _ = strings.Cut(addr, "?")
	addr, _, _ = strings.Cut(addr, "#")
	if decoded, err := url.PathUnescape(addr); err == nil {
		addr = decoded
	}
	doi := trimReference(reDOI.FindString(addr))
	if doi == "" {
		return "", nil, false
	}
	kind, refs = makeRefs("doi", doi)
	host, _, _ := strings.Cut(strings.ToLower(addr), "/")
	if short := reDOIPageSuffix.ReplaceAllString(doi, ""); short != doi && host != "doi.org" && host != "dx.doi.org" {
		_, more := makeRefs("doi", short)
		refs = append(more, refs...)
	}
	return kind, refs, true
}

// findIdentifiers returns the identifiers in s, in order. Addresses that do not
// name a paper are returned without refs.
func findIdentifiers(s string) []identifier {
	var out []identifier
	at := 0
	for _, m := range reURL.FindAllStringIndex(s, -1) {
		if m[0] < at {
			continue
		}
		out = append(out, findPlain(s, at, m[0])...)
		addr := trimReference(s[m[0]:m[1]])
		id := identifier{start: m[0], end: m[0] + len(addr)}
		id.kind, id.refs, _ = parseURL(addr)
		out = append(out, id)
		at = id.end
	}
	return append(out, findPlain(s, at, len(s))...)
}

// findPlain finds identifiers that are written out rather than linked, within
// s[from:to].
func findPlain(s string, from, to int) []identifier {
	var found []identifier
	for _, p := range rePlain {
		for at := from; at < to; {
			m := p.re.FindStringSubmatchIndex(s[at:to])
			if m == nil {
				break
			}
			value, end := s[at+m[2]:at+m[3]], at+m[1]
			if p.kind == "doi" {
				if cut := reNextDOI.FindStringIndex(value); cut != nil {
					value = value[:cut[0]]
				}
				value = trimReference(value)
				end = at + m[2] + len(value)
			}
			kind, refs := makeRefs(p.kind, value)
			found = append(found, identifier{start: at + m[0], end: end, kind: kind, refs: refs})
			at = end
		}
	}
	slices.SortStableFunc(found, func(a, b identifier) int { return a.start - b.start })
	out := found[:0]
	for _, id := range found {
		if len(out) == 0 || id.start >= out[len(out)-1].end {
			out = append(out, id)
		}
	}
	return out
}
