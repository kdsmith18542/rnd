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

	"github.com/keith/rnd/internal/model"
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

func buildArxivQuery(query string) (string, error) {
	raw := strings.Fields(query)
	var terms []string
	for _, t := range raw {
		t = reSafeArxivTerm.ReplaceAllString(t, "")
		if t != "" {
			terms = append(terms, t)
		}
	}
	if len(terms) == 0 {
		return "", fmt.Errorf("empty arXiv query")
	}
	parts := make([]string, 0, len(terms))
	for _, t := range terms {
		parts = append(parts, "all:"+t)
	}
	return strings.Join(parts, " AND "), nil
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
	aq, err := buildArxivQuery(query)
	if err != nil {
		return nil, err
	}
	q := url.Values{}
	q.Set("search_query", aq)
	q.Set("start", "0")
	q.Set("max_results", strconv.Itoa(limit))
	q.Set("sortBy", "relevance")
	q.Set("sortOrder", "descending")
	key := "arxiv:search:" + sha1hex(fmt.Sprintf("%s|%d", aq, limit))
	return s.arxivFetch(ctx, q, key, 12*time.Hour, fresh)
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
