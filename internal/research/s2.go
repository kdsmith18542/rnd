package research

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/kdsmith18542/rnd/internal/model"
)

const (
	s2SearchFields = "title,abstract,year,venue,publicationDate,citationCount,influentialCitationCount,referenceCount,externalIds,openAccessPdf,tldr,authors,fieldsOfStudy,url"
	s2ListFields   = "title,year,venue,publicationDate,citationCount,influentialCitationCount,referenceCount,externalIds,openAccessPdf,tldr,authors,fieldsOfStudy,url"
)

type s2Author struct {
	AuthorID string `json:"authorId"`
	Name     string `json:"name"`
}

type s2Paper struct {
	PaperID                  string         `json:"paperId"`
	Title                    string         `json:"title"`
	Abstract                 *string        `json:"abstract"`
	Year                     *int           `json:"year"`
	Venue                    string         `json:"venue"`
	PublicationDate          string         `json:"publicationDate"`
	CitationCount            int            `json:"citationCount"`
	InfluentialCitationCount int            `json:"influentialCitationCount"`
	ReferenceCount           int            `json:"referenceCount"`
	ExternalIDs              map[string]any `json:"externalIds"`
	OpenAccessPDF            *struct {
		URL    string `json:"url"`
		Status string `json:"status"`
	} `json:"openAccessPdf"`
	TLDR *struct {
		Text string `json:"text"`
	} `json:"tldr"`
	Authors       []s2Author `json:"authors"`
	FieldsOfStudy []string   `json:"fieldsOfStudy"`
	URL           string     `json:"url"`
}

func (p *s2Paper) toModel() *model.Paper {
	if p == nil {
		return nil
	}
	ext := func(k string) string {
		if p.ExternalIDs == nil {
			return ""
		}
		return strings.TrimSpace(anyToString(p.ExternalIDs[k]))
	}
	out := &model.Paper{
		Title:       strings.TrimSpace(p.Title),
		Abstract:    strings.TrimSpace(derefStr(p.Abstract)),
		Year:        derefInt(p.Year),
		PubDate:     p.PublicationDate,
		Venue:       p.Venue,
		CitationCnt: p.CitationCount,
		RefCount:    p.ReferenceCount,
		Influential: p.InfluentialCitationCount,
		Fields:      p.FieldsOfStudy,
		URL:         p.URL,
		S2ID:        p.PaperID,
		DOI:         model.NormalizeDOI(ext("DOI")),
		ArxivID:     model.NormalizeArxivID(ext("ArXiv")),
		CorpusID:    strings.TrimSpace(ext("CorpusId")),
		PubMedID:    strings.TrimSpace(ext("PubMed")),
		Sources:     []string{"s2"},
	}
	if p.TLDR != nil {
		out.TLDR = strings.TrimSpace(p.TLDR.Text)
	}
	if p.OpenAccessPDF != nil {
		out.PDFURL = strings.TrimSpace(p.OpenAccessPDF.URL)
	}
	for _, a := range p.Authors {
		out.Authors = append(out.Authors, model.Author{Name: a.Name, ID: a.AuthorID})
	}
	if out.DOI != "" && strings.HasPrefix(out.DOI, "10.48550/arxiv.") {
		// arXiv's DataCite DOI is redundant with the arXiv ID.
		if out.ArxivID == "" {
			out.ArxivID = model.NormalizeArxivID(strings.TrimPrefix(out.DOI, "10.48550/arxiv."))
		}
		out.DOI = ""
	}
	if out.URL == "" && p.PaperID != "" {
		out.URL = "https://www.semanticscholar.org/paper/" + p.PaperID
	}
	out.ID = model.CanonicalID(out)
	return out
}

// escapeS2ID keeps ':' and '/' (as used in DOI:10.x/y paper IDs) but escapes
// characters that would break the URL path.
func escapeS2ID(id string) string {
	return strings.NewReplacer(" ", "%20", "#", "%23", "?", "%3F").Replace(id)
}

// s2RefToID converts a normalised reference into a Semantic Scholar paper ID.
func s2RefToID(norm string) string {
	switch {
	case strings.HasPrefix(norm, "doi:"):
		return "DOI:" + strings.TrimPrefix(norm, "doi:")
	case strings.HasPrefix(norm, "arxiv:"):
		return "ARXIV:" + strings.TrimPrefix(norm, "arxiv:")
	case strings.HasPrefix(norm, "s2:"):
		return strings.TrimPrefix(norm, "s2:")
	case strings.HasPrefix(norm, "corpusid:"):
		return "CorpusId:" + strings.TrimPrefix(norm, "corpusid:")
	case strings.HasPrefix(norm, "pubmed:"):
		return "PMID:" + strings.TrimPrefix(norm, "pubmed:")
	default:
		return ""
	}
}

func (s *Service) s2Search(ctx context.Context, query string, limit int, fresh bool) ([]*model.Paper, error) {
	q := url.Values{}
	q.Set("query", query)
	q.Set("limit", strconv.Itoa(limit))
	q.Set("fields", s2SearchFields)
	u := s.S2BaseURL + "/paper/search?" + q.Encode()
	key := "s2:search:" + sha1hex(fmt.Sprintf("%s|%d", strings.ToLower(strings.Join(strings.Fields(query), " ")), limit))
	raw, err := s.getCached(ctx, "s2", u, s.s2Headers(), key, 24*time.Hour, fresh)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Data  []s2Paper `json:"data"`
		Total int       `json:"total"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("s2: decode search response: %w", err)
	}
	out := make([]*model.Paper, 0, len(resp.Data))
	for i := range resp.Data {
		if p := resp.Data[i].toModel(); p != nil {
			out = append(out, p)
		}
	}
	return out, nil
}

func (s *Service) s2GetPaper(ctx context.Context, s2id string, fresh bool) (*model.Paper, error) {
	q := url.Values{}
	q.Set("fields", s2SearchFields)
	u := s.S2BaseURL + "/paper/" + escapeS2ID(s2id) + "?" + q.Encode()
	raw, err := s.getCached(ctx, "s2", u, s.s2Headers(), "s2:paper:"+sha1hex(s2id), 7*24*time.Hour, fresh)
	if err != nil {
		return nil, err
	}
	var sp s2Paper
	if err := json.Unmarshal(raw, &sp); err != nil {
		return nil, fmt.Errorf("s2: decode paper: %w", err)
	}
	p := sp.toModel()
	if p == nil || p.Title == "" {
		return nil, fmt.Errorf("%w: s2 paper %s", ErrNotFound, s2id)
	}
	return p, nil
}

type s2CitationRow struct {
	Contexts      []string `json:"contexts"`
	Intents       []string `json:"intents"`
	IsInfluential bool     `json:"isInfluential"`
	CitingPaper   *s2Paper `json:"citingPaper"`
	CitedPaper    *s2Paper `json:"citedPaper"`
	Paper         *s2Paper `json:"paper"`
}

func (s *Service) s2Related(ctx context.Context, s2id, kind string, limit, offset int, fresh bool) ([]model.Citation, error) {
	q := url.Values{}
	q.Set("fields", s2ListFields)
	q.Set("limit", strconv.Itoa(limit))
	q.Set("offset", strconv.Itoa(offset))
	u := s.S2BaseURL + "/paper/" + escapeS2ID(s2id) + "/" + kind + "?" + q.Encode()
	key := fmt.Sprintf("s2:%s:%s:%d:%d", kind, sha1hex(s2id), limit, offset)
	raw, err := s.getCached(ctx, "s2", u, s.s2Headers(), key, 72*time.Hour, fresh)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Data []s2CitationRow `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("s2: decode %s: %w", kind, err)
	}
	out := make([]model.Citation, 0, len(resp.Data))
	for _, row := range resp.Data {
		sp := row.CitingPaper
		if sp == nil {
			sp = row.CitedPaper
		}
		if sp == nil {
			sp = row.Paper
		}
		if sp == nil {
			continue
		}
		p := sp.toModel()
		if p == nil || p.Title == "" {
			continue
		}
		out = append(out, model.Citation{
			Paper:         p,
			Contexts:      row.Contexts,
			Intents:       row.Intents,
			IsInfluential: row.IsInfluential,
			Source:        "s2",
		})
	}
	return out, nil
}

func (s *Service) s2Recommend(ctx context.Context, s2id string, limit int, fresh bool) ([]*model.Paper, error) {
	q := url.Values{}
	q.Set("fields", s2ListFields)
	q.Set("limit", strconv.Itoa(limit))
	u := s.S2RecBaseURL + "/papers/forpaper/" + escapeS2ID(s2id) + "?" + q.Encode()
	key := fmt.Sprintf("s2:recommend:%s:%d", sha1hex(s2id), limit)
	raw, err := s.getCached(ctx, "s2", u, s.s2Headers(), key, 7*24*time.Hour, fresh)
	if err != nil {
		return nil, err
	}
	var resp struct {
		RecommendedPapers []s2Paper `json:"recommendedPapers"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("s2: decode recommendations: %w", err)
	}
	out := make([]*model.Paper, 0, len(resp.RecommendedPapers))
	for i := range resp.RecommendedPapers {
		if p := resp.RecommendedPapers[i].toModel(); p != nil && p.Title != "" {
			out = append(out, p)
		}
	}
	return out, nil
}
