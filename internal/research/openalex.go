package research

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kdsmith18542/rnd/internal/model"
)

const oaSelect = "id,doi,title,display_name,publication_year,publication_date,ids,authorships,primary_location,best_oa_location,open_access,cited_by_count,referenced_works_count,referenced_works,related_works,abstract_inverted_index,primary_topic,content_urls,has_fulltext,type"

type oaWork struct {
	ID          string         `json:"id"`
	DOI         string         `json:"doi"`
	Title       string         `json:"title"`
	DisplayName string         `json:"display_name"`
	Year        int            `json:"publication_year"`
	PubDate     string         `json:"publication_date"`
	IDs         map[string]any `json:"ids"`
	Authorships []struct {
		Author struct {
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
		} `json:"author"`
	} `json:"authorships"`
	PrimaryLocation *struct {
		LandingPageURL string `json:"landing_page_url"`
		PDFURL         string `json:"pdf_url"`
		Source         *struct {
			DisplayName string `json:"display_name"`
		} `json:"source"`
	} `json:"primary_location"`
	BestOALocation *struct {
		PDFURL         string `json:"pdf_url"`
		LandingPageURL string `json:"landing_page_url"`
	} `json:"best_oa_location"`
	OpenAccess *struct {
		OAURL string `json:"oa_url"`
		IsOA  bool   `json:"is_oa"`
	} `json:"open_access"`
	CitedByCount         int              `json:"cited_by_count"`
	ReferencedWorksCount int              `json:"referenced_works_count"`
	ReferencedWorks      []string         `json:"referenced_works"`
	RelatedWorks         []string         `json:"related_works"`
	AbstractInv          map[string][]int `json:"abstract_inverted_index"`
	PrimaryTopic         *struct {
		DisplayName string `json:"display_name"`
		Field       *struct {
			DisplayName string `json:"display_name"`
		} `json:"field"`
		Domain *struct {
			DisplayName string `json:"display_name"`
		} `json:"domain"`
	} `json:"primary_topic"`
	ContentURLs map[string]string `json:"content_urls"`
	HasFulltext bool              `json:"has_fulltext"`
	Type        string            `json:"type"`
}

func openAlexIDFromURL(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "/"); i >= 0 {
		s = s[i+1:]
	}
	return strings.ToUpper(strings.TrimSpace(s))
}

func reconstructAbstract(inv map[string][]int) string {
	if len(inv) == 0 {
		return ""
	}
	max := -1
	for _, pos := range inv {
		for _, p := range pos {
			if p > max {
				max = p
			}
		}
	}
	if max < 0 || max > 500000 {
		return ""
	}
	words := make([]string, max+1)
	for w, pos := range inv {
		for _, p := range pos {
			if p >= 0 && p <= max {
				words[p] = w
			}
		}
	}
	return strings.Join(strings.Fields(strings.Join(words, " ")), " ")
}

func (w *oaWork) toModel() *model.Paper {
	if w == nil {
		return nil
	}
	title := strings.TrimSpace(w.Title)
	if title == "" {
		title = strings.TrimSpace(w.DisplayName)
	}
	out := &model.Paper{
		Title:       title,
		Abstract:    reconstructAbstract(w.AbstractInv),
		Year:        w.Year,
		PubDate:     w.PubDate,
		CitationCnt: w.CitedByCount,
		RefCount:    w.ReferencedWorksCount,
		OpenAlexID:  openAlexIDFromURL(w.ID),
		DOI:         model.NormalizeDOI(w.DOI),
		Fields:      nil,
		Sources:     []string{"openalex"},
	}
	if out.OpenAlexID == "" {
		out.OpenAlexID = openAlexIDFromURL(anyToString(w.IDs["openalex"]))
	}
	if v := anyToString(w.IDs["arxiv"]); v != "" {
		out.ArxivID = model.NormalizeArxivID(v)
	}
	if out.ArxivID == "" {
		if v := anyToString(w.IDs["doi"]); strings.Contains(strings.ToLower(v), "10.48550/arxiv.") {
			idx := strings.LastIndex(strings.ToLower(v), "arxiv.")
			out.ArxivID = model.NormalizeArxivID(v[idx+len("arxiv."):])
		}
	}
	if v := anyToString(w.IDs["pmid"]); v != "" {
		out.PubMedID = strings.TrimPrefix(v, "https://pubmed.ncbi.nlm.nih.gov/")
		out.PubMedID = strings.Trim(out.PubMedID, "/")
	}
	if out.DOI != "" && strings.HasPrefix(out.DOI, "10.48550/arxiv.") {
		if out.ArxivID == "" {
			out.ArxivID = model.NormalizeArxivID(strings.TrimPrefix(out.DOI, "10.48550/arxiv."))
		}
		out.DOI = ""
	}
	for _, a := range w.Authorships {
		if a.Author.DisplayName != "" {
			out.Authors = append(out.Authors, model.Author{Name: a.Author.DisplayName, ID: openAlexIDFromURL(a.Author.ID)})
		}
	}
	if w.PrimaryLocation != nil {
		if w.PrimaryLocation.Source != nil {
			out.Venue = w.PrimaryLocation.Source.DisplayName
		}
		out.URL = w.PrimaryLocation.LandingPageURL
		out.PDFURL = w.PrimaryLocation.PDFURL
	}
	if w.BestOALocation != nil {
		if w.BestOALocation.PDFURL != "" {
			out.PDFURL = w.BestOALocation.PDFURL
		}
		if out.URL == "" {
			out.URL = w.BestOALocation.LandingPageURL
		}
	}
	if out.PDFURL == "" && w.OpenAccess != nil && w.OpenAccess.OAURL != "" {
		out.PDFURL = w.OpenAccess.OAURL
	}
	if out.PDFURL == "" && w.ContentURLs != nil && w.ContentURLs["pdf"] != "" && w.HasFulltext {
		out.PDFURL = w.ContentURLs["pdf"]
	}
	if out.URL == "" && out.DOI != "" {
		out.URL = "https://doi.org/" + out.DOI
	}
	if out.URL == "" && out.OpenAlexID != "" {
		out.URL = "https://openalex.org/" + out.OpenAlexID
	}
	if w.PrimaryTopic != nil {
		if w.PrimaryTopic.Field != nil && w.PrimaryTopic.Field.DisplayName != "" {
			out.Fields = append(out.Fields, w.PrimaryTopic.Field.DisplayName)
		}
		if w.PrimaryTopic.DisplayName != "" {
			out.Fields = append(out.Fields, w.PrimaryTopic.DisplayName)
		}
	}
	out.ID = model.CanonicalID(out)
	return out
}

// oaHeaders authenticates OpenAlex calls. The key goes in a header rather than
// the api_key query parameter so it cannot leak through URLs in error messages.
func (s *Service) oaHeaders() map[string]string {
	if key := strings.TrimSpace(s.cfg.Get().OpenAlexAPIKey); key != "" {
		return map[string]string{"Authorization": "Bearer " + key}
	}
	return nil
}

func (s *Service) oaGet(ctx context.Context, path string, q url.Values, cacheKey string, ttl time.Duration, fresh bool) ([]byte, error) {
	u := s.OpenAlexBaseURL + path
	if enc := q.Encode(); enc != "" {
		u += "?" + enc
	}
	return s.getCached(ctx, "openalex", u, s.oaHeaders(), cacheKey, ttl, fresh)
}

func (s *Service) openalexSearch(ctx context.Context, query string, limit int, fresh bool) ([]*model.Paper, error) {
	q := url.Values{}
	q.Set("search", query)
	q.Set("per-page", strconv.Itoa(limit))
	q.Set("select", oaSelect)
	key := "openalex:search:" + sha1hex(fmt.Sprintf("%s|%d", strings.ToLower(strings.Join(strings.Fields(query), " ")), limit))
	raw, err := s.oaGet(ctx, "/works", q, key, 24*time.Hour, fresh)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Results []oaWork `json:"results"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("openalex: decode search response: %w", err)
	}
	out := make([]*model.Paper, 0, len(resp.Results))
	for i := range resp.Results {
		if p := resp.Results[i].toModel(); p != nil && p.Title != "" {
			out = append(out, p)
		}
	}
	return out, nil
}

// openalexLookup resolves a normalised reference (openalex:, doi:, arxiv:, pubmed:) to a work.
func (s *Service) openalexLookup(ctx context.Context, norm string, fresh bool) (*model.Paper, error) {
	key := "openalex:lookup:" + sha1hex(norm)
	switch {
	case strings.HasPrefix(norm, "openalex:"):
		id := strings.TrimPrefix(norm, "openalex:")
		q := url.Values{}
		q.Set("select", oaSelect)
		raw, err := s.oaGet(ctx, "/works/"+url.PathEscape(id), q, key, 7*24*time.Hour, fresh)
		if err != nil {
			return nil, err
		}
		var w oaWork
		if err := json.Unmarshal(raw, &w); err != nil {
			return nil, fmt.Errorf("openalex: decode work: %w", err)
		}
		if w.ID == "" {
			return nil, fmt.Errorf("%w: openalex %s", ErrNotFound, id)
		}
		return w.toModel(), nil
	case strings.HasPrefix(norm, "doi:"):
		return s.openalexFilterOne(ctx, "doi:"+strings.TrimPrefix(norm, "doi:"), key, norm, fresh)
	case strings.HasPrefix(norm, "arxiv:"):
		return s.openalexFilterOne(ctx, "ids.arxiv:"+strings.TrimPrefix(norm, "arxiv:"), key, norm, fresh)
	case strings.HasPrefix(norm, "pubmed:"):
		return s.openalexFilterOne(ctx, "ids.pmid:"+strings.TrimPrefix(norm, "pubmed:"), key, norm, fresh)
	default:
		return nil, fmt.Errorf("%w: openalex cannot resolve %q", ErrUnsupported, norm)
	}
}

func (s *Service) openalexFilterOne(ctx context.Context, filter, cacheKey, norm string, fresh bool) (*model.Paper, error) {
	q := url.Values{}
	q.Set("filter", filter)
	q.Set("per-page", "1")
	q.Set("select", oaSelect)
	raw, err := s.oaGet(ctx, "/works", q, cacheKey, 7*24*time.Hour, fresh)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Results []oaWork `json:"results"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("openalex: decode works: %w", err)
	}
	if len(resp.Results) == 0 {
		return nil, fmt.Errorf("%w: openalex %s", ErrNotFound, norm)
	}
	return resp.Results[0].toModel(), nil
}

func (s *Service) openalexBatch(ctx context.Context, ids []string, fresh bool) (map[string]*model.Paper, error) {
	out := map[string]*model.Paper{}
	if len(ids) == 0 {
		return out, nil
	}
	if len(ids) > 50 {
		ids = ids[:50]
	}
	q := url.Values{}
	q.Set("filter", "openalex_id:"+strings.Join(ids, "|"))
	q.Set("per-page", strconv.Itoa(len(ids)))
	q.Set("select", oaSelect)
	key := "openalex:batch:" + sha1hex(strings.Join(ids, "|"))
	raw, err := s.oaGet(ctx, "/works", q, key, 7*24*time.Hour, fresh)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Results []oaWork `json:"results"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("openalex: decode batch: %w", err)
	}
	for i := range resp.Results {
		if p := resp.Results[i].toModel(); p != nil && p.OpenAlexID != "" {
			out[p.OpenAlexID] = p
		}
	}
	return out, nil
}

// openalexCitations returns citing works [offset, offset+limit). OpenAlex only
// pages in multiples of the page size, so an unaligned offset spans two pages.
func (s *Service) openalexCitations(ctx context.Context, workID string, limit, offset int, fresh bool) ([]model.Citation, error) {
	page, skip := offset/limit+1, offset%limit
	out, err := s.openalexCitationsPage(ctx, workID, limit, page, fresh)
	if err != nil || skip == 0 {
		return out, err
	}
	full := len(out) == limit
	out = out[min(skip, len(out)):]
	if full {
		next, err := s.openalexCitationsPage(ctx, workID, limit, page+1, fresh)
		if err != nil {
			return nil, err
		}
		out = append(out, next[:min(skip, len(next))]...)
	}
	return out, nil
}

func (s *Service) openalexCitationsPage(ctx context.Context, workID string, limit, page int, fresh bool) ([]model.Citation, error) {
	q := url.Values{}
	q.Set("filter", "cites:"+workID)
	q.Set("per-page", strconv.Itoa(limit))
	q.Set("sort", "cited_by_count:desc")
	q.Set("select", oaSelect)
	if page > 1 {
		q.Set("page", strconv.Itoa(page))
	}
	key := fmt.Sprintf("openalex:citations:%s:%d:%d", workID, limit, page)
	raw, err := s.oaGet(ctx, "/works", q, key, 72*time.Hour, fresh)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Results []oaWork `json:"results"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("openalex: decode citations: %w", err)
	}
	out := make([]model.Citation, 0, len(resp.Results))
	for i := range resp.Results {
		p := resp.Results[i].toModel()
		if p == nil || p.Title == "" {
			continue
		}
		out = append(out, model.Citation{Paper: p, Source: "openalex"})
	}
	return out, nil
}

func (s *Service) openalexWork(ctx context.Context, workID string, fresh bool) (*oaWork, error) {
	q := url.Values{}
	q.Set("select", oaSelect)
	key := "openalex:lookup:" + sha1hex("openalex:"+workID)
	raw, err := s.oaGet(ctx, "/works/"+url.PathEscape(workID), q, key, 7*24*time.Hour, fresh)
	if err != nil {
		return nil, err
	}
	var w oaWork
	if err := json.Unmarshal(raw, &w); err != nil {
		return nil, fmt.Errorf("openalex: decode work: %w", err)
	}
	if w.ID == "" {
		return nil, fmt.Errorf("%w: openalex %s", ErrNotFound, workID)
	}
	return &w, nil
}

func (s *Service) openalexReferences(ctx context.Context, workID string, limit, offset int, fresh bool) ([]model.Citation, error) {
	w, err := s.openalexWork(ctx, workID, fresh)
	if err != nil {
		return nil, err
	}
	refs := w.ReferencedWorks
	refs = refs[min(max(offset, 0), len(refs)):]
	if limit > 0 && len(refs) > limit {
		refs = refs[:limit]
	}
	if len(refs) == 0 {
		return []model.Citation{}, nil
	}
	ids := make([]string, 0, len(refs))
	for _, r := range refs {
		if id := openAlexIDFromURL(r); id != "" {
			ids = append(ids, id)
		}
	}
	batch := map[string]*model.Paper{}
	for chunk := range slices.Chunk(ids, 50) { // openalexBatch resolves at most 50
		part, err := s.openalexBatch(ctx, chunk, fresh)
		if err != nil {
			return nil, err
		}
		maps.Copy(batch, part)
	}
	out := make([]model.Citation, 0, len(ids))
	for _, id := range ids {
		if p, ok := batch[id]; ok && p != nil && p.Title != "" {
			out = append(out, model.Citation{Paper: p, Source: "openalex"})
		}
	}
	return out, nil
}

func (s *Service) openalexRelated(ctx context.Context, workID string, limit int, fresh bool) ([]*model.Paper, error) {
	w, err := s.openalexWork(ctx, workID, fresh)
	if err != nil {
		return nil, err
	}
	rel := w.RelatedWorks
	if len(rel) == 0 {
		return []*model.Paper{}, nil
	}
	if limit > 0 && len(rel) > limit {
		rel = rel[:limit]
	}
	if len(rel) > 50 {
		rel = rel[:50]
	}
	ids := make([]string, 0, len(rel))
	for _, r := range rel {
		if id := openAlexIDFromURL(r); id != "" {
			ids = append(ids, id)
		}
	}
	batch, err := s.openalexBatch(ctx, ids, fresh)
	if err != nil {
		return nil, err
	}
	out := make([]*model.Paper, 0, len(ids))
	for _, id := range ids {
		if p, ok := batch[id]; ok && p != nil && p.Title != "" {
			out = append(out, p)
		}
	}
	return out, nil
}
