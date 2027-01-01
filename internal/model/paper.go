package model

import (
	"crypto/sha1"
	"encoding/hex"
	"regexp"
	"strings"
)

var (
	reArxivVersion = regexp.MustCompile(`v\d+$`)
	reArxivNew     = regexp.MustCompile(`^\d{4}\.\d{4,5}$`)
	reArxivOld     = regexp.MustCompile(`^[a-z][a-z-]*(?:\.[A-Z]{2})?/\d{7}$`)
	reOpenAlexID   = regexp.MustCompile(`^[Ww]\d{4,}$`)
	reS2Hash       = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)
	reNonAlnum     = regexp.MustCompile(`[^a-z0-9]+`)
)

// NormalizeDOI strips URL/prefix decorations and lowercases a DOI.
func NormalizeDOI(s string) string {
	s = strings.TrimSpace(s)
	low := strings.ToLower(s)
	for _, p := range []string{"https://doi.org/", "http://doi.org/", "https://dx.doi.org/", "http://dx.doi.org/", "doi:"} {
		if strings.HasPrefix(low, p) {
			s = s[len(p):]
			low = strings.ToLower(s)
			break
		}
	}
	return strings.TrimSpace(low)
}

// NormalizeArxivID strips URL/prefix decorations, version suffix and lowercases.
func NormalizeArxivID(s string) string {
	s = strings.TrimSpace(s)
	low := strings.ToLower(s)
	for _, p := range []string{"https://arxiv.org/abs/", "http://arxiv.org/abs/", "https://arxiv.org/pdf/", "http://arxiv.org/pdf/", "https://export.arxiv.org/abs/", "arxiv.org/abs/", "arxiv.org/pdf/", "arxiv:"} {
		if strings.HasPrefix(low, p) {
			s = s[len(p):]
			low = strings.ToLower(s)
			break
		}
	}
	s = strings.TrimSuffix(s, ".pdf")
	s = reArxivVersion.ReplaceAllString(s, "")
	return strings.ToLower(strings.TrimSpace(s))
}

// NormalizeOpenAlexID returns just the W... identifier.
func NormalizeOpenAlexID(s string) string {
	s = strings.TrimSpace(s)
	low := strings.ToLower(s)
	for _, p := range []string{"https://openalex.org/", "http://openalex.org/", "openalex.org/", "openalex:"} {
		if strings.HasPrefix(low, p) {
			s = s[len(p):]
			break
		}
	}
	return strings.ToUpper(strings.TrimSpace(s))
}

func NormalizeTitle(t string) string {
	t = strings.ToLower(t)
	t = reNonAlnum.ReplaceAllString(t, " ")
	return strings.Join(strings.Fields(t), " ")
}

func titleHash(title string) string {
	h := sha1.Sum([]byte(NormalizeTitle(title)))
	return hex.EncodeToString(h[:])[:12]
}

// CanonicalID picks a stable, human-meaningful canonical ID for a paper.
// Preference: arXiv > DOI > S2 > OpenAlex > CorpusId > PubMed > title hash.
func CanonicalID(p *Paper) string {
	if p == nil {
		return ""
	}
	if p.ArxivID != "" {
		return "arxiv:" + NormalizeArxivID(p.ArxivID)
	}
	if p.DOI != "" && !strings.HasPrefix(strings.ToLower(p.DOI), "10.48550/arxiv.") {
		return "doi:" + NormalizeDOI(p.DOI)
	}
	if p.S2ID != "" {
		return "s2:" + p.S2ID
	}
	if p.OpenAlexID != "" {
		return "openalex:" + NormalizeOpenAlexID(p.OpenAlexID)
	}
	if p.CorpusID != "" {
		return "corpusid:" + p.CorpusID
	}
	if p.PubMedID != "" {
		return "pubmed:" + p.PubMedID
	}
	if strings.TrimSpace(p.Title) != "" {
		return "title:" + titleHash(p.Title)
	}
	return ""
}

// Aliases returns every identifier that should resolve to this paper.
func Aliases(p *Paper) []string {
	if p == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	add(CanonicalID(p))
	if p.DOI != "" {
		add("doi:" + NormalizeDOI(p.DOI))
	}
	if p.ArxivID != "" {
		add("arxiv:" + NormalizeArxivID(p.ArxivID))
	}
	if p.S2ID != "" {
		add("s2:" + p.S2ID)
	}
	if p.OpenAlexID != "" {
		add("openalex:" + NormalizeOpenAlexID(p.OpenAlexID))
	}
	if p.CorpusID != "" {
		add("corpusid:" + p.CorpusID)
	}
	if p.PubMedID != "" {
		add("pubmed:" + p.PubMedID)
	}
	return out
}

// MergeInto fills empty fields of dst from src and unions identity sets.
// Returns true if dst changed.
func MergeInto(dst, src *Paper) bool {
	if dst == nil || src == nil {
		return false
	}
	changed := false
	set := func(d *string, v string) {
		if *d == "" && v != "" {
			*d = v
			changed = true
		}
	}
	set(&dst.Title, src.Title)
	set(&dst.Abstract, src.Abstract)
	set(&dst.PubDate, src.PubDate)
	set(&dst.Venue, src.Venue)
	set(&dst.TLDR, src.TLDR)
	set(&dst.URL, src.URL)
	set(&dst.PDFURL, src.PDFURL)
	set(&dst.DOI, src.DOI)
	set(&dst.ArxivID, src.ArxivID)
	set(&dst.S2ID, src.S2ID)
	set(&dst.OpenAlexID, src.OpenAlexID)
	set(&dst.CorpusID, src.CorpusID)
	set(&dst.PubMedID, src.PubMedID)
	if dst.Year == 0 && src.Year != 0 {
		dst.Year = src.Year
		changed = true
	}
	if dst.CitationCnt < src.CitationCnt {
		dst.CitationCnt = src.CitationCnt
		changed = true
	}
	if dst.RefCount < src.RefCount {
		dst.RefCount = src.RefCount
		changed = true
	}
	if dst.Influential < src.Influential {
		dst.Influential = src.Influential
		changed = true
	}
	if len(dst.Authors) == 0 && len(src.Authors) > 0 {
		dst.Authors = src.Authors
		changed = true
	}
	if len(dst.Fields) == 0 && len(src.Fields) > 0 {
		dst.Fields = src.Fields
		changed = true
	}
	for _, s := range src.Sources {
		if !contains(dst.Sources, s) {
			dst.Sources = append(dst.Sources, s)
			changed = true
		}
	}
	return changed
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// NormalizeRef converts user/agent input into a canonical alias form:
// doi:..., arxiv:..., openalex:w..., s2:..., corpusid:..., pubmed:...
func NormalizeRef(ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ""
	}
	low := strings.ToLower(ref)
	for _, p := range []string{"https://doi.org/", "http://doi.org/", "https://dx.doi.org/", "http://dx.doi.org/"} {
		if strings.HasPrefix(low, p) {
			return "doi:" + NormalizeDOI(ref)
		}
	}
	for _, p := range []string{"https://arxiv.org/abs/", "http://arxiv.org/abs/", "https://arxiv.org/pdf/", "http://arxiv.org/pdf/", "https://arxiv.org/html/", "arxiv.org/abs/", "arxiv.org/pdf/"} {
		if strings.HasPrefix(low, p) {
			return "arxiv:" + NormalizeArxivID(ref)
		}
	}
	for _, p := range []string{"https://openalex.org/", "http://openalex.org/", "openalex.org/"} {
		if strings.HasPrefix(low, p) {
			return "openalex:" + NormalizeOpenAlexID(ref)
		}
	}
	if strings.Contains(low, "semanticscholar.org/paper/") {
		parts := strings.Split(strings.TrimRight(ref, "/"), "/")
		last := parts[len(parts)-1]
		if reS2Hash.MatchString(last) {
			return "s2:" + last
		}
	}
	if strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "http://") {
		return "url:" + ref
	}
	if strings.HasPrefix(low, "doi:") {
		return "doi:" + NormalizeDOI(ref)
	}
	if strings.HasPrefix(low, "arxiv:") || strings.HasPrefix(low, "arxivid:") {
		return "arxiv:" + NormalizeArxivID(strings.SplitN(ref, ":", 2)[1])
	}
	if strings.HasPrefix(low, "openalex:") {
		return "openalex:" + NormalizeOpenAlexID(strings.SplitN(ref, ":", 2)[1])
	}
	if strings.HasPrefix(low, "s2:") || strings.HasPrefix(low, "paperid:") {
		return "s2:" + strings.SplitN(ref, ":", 2)[1]
	}
	if strings.HasPrefix(low, "corpusid:") {
		return "corpusid:" + strings.SplitN(ref, ":", 2)[1]
	}
	if strings.HasPrefix(low, "pubmed:") || strings.HasPrefix(low, "pmid:") {
		return "pubmed:" + strings.SplitN(ref, ":", 2)[1]
	}
	if strings.HasPrefix(low, "10.") && strings.Contains(ref, "/") {
		return "doi:" + NormalizeDOI(ref)
	}
	if reArxivNew.MatchString(low) || reArxivOld.MatchString(low) {
		return "arxiv:" + NormalizeArxivID(ref)
	}
	if reOpenAlexID.MatchString(ref) {
		return "openalex:" + NormalizeOpenAlexID(ref)
	}
	if reS2Hash.MatchString(ref) {
		return "s2:" + ref
	}
	return ref
}

// IsIdentifier reports whether a reference normalised by NormalizeRef names a
// paper or URL, rather than being free text.
func IsIdentifier(norm string) bool {
	for _, p := range []string{"doi:", "arxiv:", "openalex:", "s2:", "corpusid:", "pubmed:", "url:"} {
		if strings.HasPrefix(norm, p) {
			return true
		}
	}
	return false
}
