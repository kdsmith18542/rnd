package research

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kdsmith18542/rnd/internal/model"
)

const arxivNS = "http://arxiv.org/schemas/atom"

var reSafeArxivTerm = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

type arxivEntry struct {
	ID        string `xml:"id"`
	Title     string `xml:"title"`
	Summary   string `xml:"summary"`
	Published string `xml:"published"`
	Updated   string `xml:"updated"`
	Authors   []struct {
		Name string `xml:"name"`
	} `xml:"author"`
	DOI        string `xml:"http://arxiv.org/schemas/atom doi"`
	JournalRef string `xml:"http://arxiv.org/schemas/atom journal_ref"`
	PrimaryCat struct {
		Term string `xml:"term,attr"`
	} `xml:"http://arxiv.org/schemas/atom primary_category"`
	Links []struct {
		Href  string `xml:"href,attr"`
		Rel   string `xml:"rel,attr"`
		Title string `xml:"title,attr"`
		Type  string `xml:"type,attr"`
	} `xml:"link"`
}

type arxivFeed struct {
	Entries []arxivEntry `xml:"entry"`
}

func collapseSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func arxivIDFromEntryID(id string) string {
	s := id
	if i := strings.LastIndex(s, "/abs/"); i >= 0 {
		s = s[i+len("/abs/"):]
	}
	return model.NormalizeArxivID(s)
}

func (e *arxivEntry) toModel() *model.Paper {
	aid := arxivIDFromEntryID(e.ID)
	if aid == "" {
		return nil
	}
	out := &model.Paper{
		Title:    collapseSpace(e.Title),
		Abstract: collapseSpace(e.Summary),
		Venue:    "arXiv",
		URL:      "https://arxiv.org/abs/" + aid,
		PDFURL:   "https://arxiv.org/pdf/" + aid,
		ArxivID:  aid,
		Sources:  []string{"arxiv"},
	}
	for _, l := range e.Links {
		if l.Title == "pdf" || (strings.Contains(l.Type, "pdf") && l.Rel == "related") {
			if l.Href != "" {
				out.PDFURL = l.Href
			}
		}
	}
	if len(e.Published) >= 10 {
		out.PubDate = e.Published[:10]
		if y, err := strconv.Atoi(e.Published[:4]); err == nil {
			out.Year = y
		}
	} else if len(e.Updated) >= 10 {
		out.PubDate = e.Updated[:10]
		if y, err := strconv.Atoi(e.Updated[:4]); err == nil {
			out.Year = y
		}
	}
	if e.DOI != "" {
		out.DOI = model.NormalizeDOI(e.DOI)
	}
	if jr := strings.TrimSpace(e.JournalRef); jr != "" {
		out.Venue = jr
	}
	for _, a := range e.Authors {
		if n := strings.TrimSpace(a.Name); n != "" {
			out.Authors = append(out.Authors, model.Author{Name: n})
		}
	}
	if e.PrimaryCat.Term != "" {
		out.Fields = append(out.Fields, e.PrimaryCat.Term)
	}
	out.ID = model.CanonicalID(out)
	return out
}

var arxivStopwords = map[string]bool{
	"a": true, "an": true, "the": true, "of": true, "for": true, "and": true, "or": true,
	"to": true, "in": true, "on": true, "with": true, "via": true, "using": true, "based": true,
	"towards": true, "toward": true, "from": true, "by": true, "is": true, "are": true, "be": true,
	"as": true, "at": true, "into": true, "over": true, "under": true, "about": true, "how": true,
	"what": true, "why": true, "when": true,
}

// buildArxivQueries turns a natural-language query into an ordered list of
// arXiv search expressions: first an AND over the significant terms (stopwords
// dropped), then an OR fallback for when the strict form returns nothing. Long
// queries such as "Qwen4 gated deltanet sparse attention MoE" otherwise return
// zero results from arXiv even though plenty of matching papers exist.
func buildArxivQueries(query string) ([]string, error) {
	raw := strings.Fields(query)
	var all, sig []string
	seen := map[string]bool{}
	for _, t := range raw {
		t = reSafeArxivTerm.ReplaceAllString(t, "")
		if t == "" {
			continue
		}
		key := strings.ToLower(t)
		if seen[key] {
			continue
		}
		seen[key] = true
		all = append(all, t)
		if !arxivStopwords[key] {
			sig = append(sig, t)
		}
	}
	if len(all) == 0 {
		return nil, fmt.Errorf("empty arXiv query")
	}
	terms := sig
	if len(terms) == 0 {
		terms = all
	}
	build := func(op string) string {
		parts := make([]string, 0, len(terms))
		for _, t := range terms {
			parts = append(parts, "all:"+t)
		}
		return strings.Join(parts, " "+op+" ")
	}
	out := []string{build("AND")}
	if len(terms) > 1 {
		out = append(out, build("OR"))
	}
	return out, nil
}

func (s *Service) arxivFetch(ctx context.Context, q url.Values, cacheKey string, ttl time.Duration, fresh bool) ([]*model.Paper, error) {
	u := s.ArxivBaseURL + "/query?" + q.Encode()
	raw, err := s.getCached(ctx, "arxiv", u, map[string]string{"Accept": "application/atom+xml, application/xml"}, cacheKey, ttl, fresh)
	if err != nil {
		return nil, err
	}
	var feed arxivFeed
	if err := xml.Unmarshal(raw, &feed); err != nil {
		return nil, fmt.Errorf("arxiv: decode feed: %w", err)
	}
	out := make([]*model.Paper, 0, len(feed.Entries))
	for i := range feed.Entries {
		if p := feed.Entries[i].toModel(); p != nil && p.Title != "" {
			out = append(out, p)
		}
	}
	return out, nil
}

func (s *Service) arxivSearch(ctx context.Context, query string, limit int, fresh bool) ([]*model.Paper, error) {
	queries, err := buildArxivQueries(query)
	if err != nil {
		return nil, err
	}
	var last []*model.Paper
	for _, aq := range queries {
		q := url.Values{}
		q.Set("search_query", aq)
		q.Set("start", "0")
		q.Set("max_results", strconv.Itoa(limit))
		q.Set("sortBy", "relevance")
		q.Set("sortOrder", "descending")
		key := "arxiv:search:" + sha1hex(fmt.Sprintf("%s|%d", aq, limit))
		papers, ferr := s.arxivFetch(ctx, q, key, 12*time.Hour, fresh)
		if ferr != nil {
			return nil, ferr
		}
		if len(papers) > 0 {
			return papers, nil
		}
		last = papers
	}
	return last, nil
}

func (s *Service) arxivGet(ctx context.Context, arxivID string, fresh bool) (*model.Paper, error) {
	id := model.NormalizeArxivID(arxivID)
	if id == "" {
		return nil, fmt.Errorf("%w: empty arXiv id", ErrNotFound)
	}
	q := url.Values{}
	q.Set("id_list", id)
	papers, err := s.arxivFetch(ctx, q, "arxiv:paper:"+sha1hex(id), 7*24*time.Hour, fresh)
	if err != nil {
		return nil, err
	}
	if len(papers) == 0 {
		return nil, fmt.Errorf("%w: arxiv %s", ErrNotFound, id)
	}
	return papers[0], nil
}
