package research

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/kdsmith18542/rnd/internal/model"
)

type SearchOptions struct {
	Sources []string
	Limit   int
	Fresh   bool
}

type SearchResult struct {
	Query     string         `json:"query"`
	Papers    []*model.Paper `json:"papers"`
	Warnings  []string       `json:"warnings,omitempty"`
	PerSource map[string]int `json:"per_source,omitempty"`
}

type RelatedResult struct {
	PaperID  string           `json:"paper_id"`
	Source   string           `json:"source"`
	Items    []model.Citation `json:"items"`
	Warnings []string         `json:"warnings,omitempty"`
}

type RecommendResult struct {
	PaperID  string         `json:"paper_id"`
	Source   string         `json:"source"`
	Papers   []*model.Paper `json:"papers"`
	Warnings []string       `json:"warnings,omitempty"`
}

// NormalizeSources validates and normalises a source list.
func NormalizeSources(in []string) ([]string, error) {
	if len(in) == 0 {
		return append([]string(nil), AllSources...), nil
	}
	seen := map[string]bool{}
	var out []string
	for _, raw := range in {
		for _, part := range strings.Split(raw, ",") {
			s := strings.ToLower(strings.TrimSpace(part))
			if s == "" {
				continue
			}
			switch s {
			case "semantic_scholar", "semantic-scholar", "semanticscholar":
				s = "s2"
			case "oa":
				s = "openalex"
			case "europepmc", "europe-pmc", "europe_pmc", "pmc", "pubmed", "pubmed-central":
				s = "pubmed"
			case "hf", "hugging-face", "huggingface-papers":
				s = "huggingface"
			}
			switch s {
			case "s2", "openalex", "arxiv", "crossref", "pubmed", "dblp", "huggingface":
				if !seen[s] {
					seen[s] = true
					out = append(out, s)
				}
			default:
				return nil, fmt.Errorf("unknown source %q (valid: s2, openalex, arxiv, crossref, pubmed, dblp, huggingface)", s)
			}
		}
	}
	if len(out) == 0 {
		return append([]string(nil), AllSources...), nil
	}
	return out, nil
}

func (s *Service) searchSource(ctx context.Context, source, query string, limit int, fresh bool) ([]*model.Paper, error) {
	switch source {
	case "s2":
		return s.s2Search(ctx, query, limit, fresh)
	case "openalex":
		return s.openalexSearch(ctx, query, limit, fresh)
	case "arxiv":
		return s.arxivSearch(ctx, query, limit, fresh)
	case "crossref":
		return s.crossrefSearch(ctx, query, limit, fresh)
	case "pubmed":
		return s.pubmedSearch(ctx, query, limit, fresh)
	case "dblp":
		return s.dblpSearch(ctx, query, limit, fresh)
	case "huggingface":
		return s.huggingfaceSearch(ctx, query, limit, fresh)
	default:
		return nil, fmt.Errorf("unknown source %q", source)
	}
}

// Search fans out to the requested sources concurrently and merges results.
func (s *Service) Search(ctx context.Context, query string, opts SearchOptions) (*SearchResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("search query is required")
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	sources, err := NormalizeSources(opts.Sources)
	if err != nil {
		return nil, err
	}

	type srcResult struct {
		src    string
		papers []*model.Paper
		err    error
	}
	ch := make(chan srcResult, len(sources))
	var wg sync.WaitGroup
	for _, src := range sources {
		wg.Add(1)
		go func(src string) {
			defer wg.Done()
			sctx, cancel := context.WithTimeout(ctx, 40*time.Second)
			defer cancel()
			papers, err := s.searchSource(sctx, src, query, limit, opts.Fresh)
			ch <- srcResult{src: src, papers: papers, err: err}
		}(src)
	}
	wg.Wait()
	close(ch)

	lists := map[string][]*model.Paper{}
	res := &SearchResult{Query: query, PerSource: map[string]int{}}
	failed := 0
	for r := range ch {
		if r.err != nil {
			failed++
			res.Warnings = append(res.Warnings, sourceErr(r.src, r.err))
			continue
		}
		lists[r.src] = r.papers
		res.PerSource[r.src] = len(r.papers)
	}
	if failed == len(sources) {
		return nil, fmt.Errorf("all research sources failed: %s", strings.Join(res.Warnings, "; "))
	}
	// Stable, meaningful tie-break order regardless of which source is fastest.
	order := make([]string, 0, len(sources))
	for _, src := range AllSources {
		for _, req := range sources {
			if req == src {
				order = append(order, src)
			}
		}
	}
	papers := mergePapers(lists, order, limit)
	s.saveAllPapers(papers)
	res.Papers = papers
	return res, nil
}

// sourceErr prefixes an error with its source name unless the error already carries it.
func sourceErr(src string, err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if strings.HasPrefix(msg, src+":") {
		return msg
	}
	return src + ": " + msg
}

func isNotFoundErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrUnsupported) {
		return true
	}
	var he *HTTPError
	if errors.As(err, &he) && he.StatusCode == 404 {
		return true
	}
	return false
}

type fetchAttempt struct {
	name string
	fn   func() (*model.Paper, error)
}

// ResolveTitle turns a title typed by a person into a paper ID by searching for
// it: an exact title match wins, otherwise the best hit. References that already
// are identifiers are returned unchanged.
func (s *Service) ResolveTitle(ctx context.Context, ref string, fresh bool) (string, error) {
	norm := model.NormalizeRef(ref)
	if norm == "" || model.IsIdentifier(norm) {
		return ref, nil
	}
	if _, err := s.store.GetPaperByAlias(norm); err == nil {
		return ref, nil
	}
	res, err := s.Search(ctx, ref, SearchOptions{Limit: 3, Fresh: fresh})
	if err != nil {
		return "", err
	}
	if len(res.Papers) == 0 {
		return "", fmt.Errorf("%w: no paper matches %q", ErrNotFound, ref)
	}
	best := res.Papers[0]
	nt := model.NormalizeTitle(ref)
	for _, p := range res.Papers {
		if model.NormalizeTitle(p.Title) == nt {
			best = p
			break
		}
	}
	return best.ID, nil
}

// GetPaper resolves any supported identifier to a stored, canonical paper. It
// never guesses: a reference that is not an identifier is an error.
func (s *Service) GetPaper(ctx context.Context, ref string, fresh bool) (*model.Paper, error) {
	norm := model.NormalizeRef(ref)
	if norm == "" {
		return nil, errors.New("paper reference is required")
	}
	if !fresh {
		if p, err := s.store.GetPaperByAlias(norm); err == nil {
			return p, nil
		}
	}
	cfg := s.cfg.Get()
	hasKey := cfg.S2APIKey != ""
	s2id := s2RefToID(norm)

	var attempts []fetchAttempt
	addS2 := func() {
		if s2id != "" {
			attempts = append(attempts, fetchAttempt{"s2", func() (*model.Paper, error) { return s.s2GetPaper(ctx, s2id, fresh) }})
		}
	}
	addOA := func() {
		if strings.HasPrefix(norm, "doi:") || strings.HasPrefix(norm, "arxiv:") || strings.HasPrefix(norm, "openalex:") || strings.HasPrefix(norm, "pubmed:") {
			attempts = append(attempts, fetchAttempt{"openalex", func() (*model.Paper, error) { return s.openalexLookup(ctx, norm, fresh) }})
		}
	}
	addArxiv := func() {
		if strings.HasPrefix(norm, "arxiv:") {
			id := strings.TrimPrefix(norm, "arxiv:")
			attempts = append(attempts, fetchAttempt{"arxiv", func() (*model.Paper, error) { return s.arxivGet(ctx, id, fresh) }})
		}
	}
	addPubMed := func() {
		if strings.HasPrefix(norm, "pubmed:") {
			id := strings.TrimPrefix(norm, "pubmed:")
			attempts = append(attempts, fetchAttempt{"pubmed", func() (*model.Paper, error) { return s.pubmedLookup(ctx, id, fresh) }})
		}
	}

	switch {
	case strings.HasPrefix(norm, "s2:"), strings.HasPrefix(norm, "corpusid:"):
		addS2()
	case strings.HasPrefix(norm, "pubmed:"):
		addOA()
		addPubMed()
		addS2()
	case strings.HasPrefix(norm, "openalex:"):
		addOA()
	case strings.HasPrefix(norm, "doi:"):
		if hasKey {
			addS2()
			addOA()
		} else {
			addOA()
			addS2()
		}
	case strings.HasPrefix(norm, "arxiv:"):
		if hasKey {
			addS2()
			addOA()
			addArxiv()
		} else {
			addOA()
			addArxiv()
			addS2()
		}
	case strings.HasPrefix(norm, "url:"):
		return nil, fmt.Errorf("unsupported paper URL %q: use a DOI, arXiv ID, Semantic Scholar paper ID or OpenAlex ID", ref)
	default:
		// Also reached for stored papers that have no identifier to refetch by.
		if p, err := s.store.GetPaperByAlias(norm); err == nil {
			return p, nil
		}
		return nil, fmt.Errorf("%w: unrecognised paper ID %q: use a paper_id from a search result, or a DOI, arXiv ID, Semantic Scholar ID, OpenAlex ID, CorpusId or PMID", ErrUnsupported, ref)
	}

	var errs []string
	var got *model.Paper
	for _, a := range attempts {
		p, err := a.fn()
		if err == nil && p != nil {
			got = p
			break
		}
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", a.name, err))
		}
	}
	if got == nil {
		if len(errs) == 0 {
			return nil, fmt.Errorf("%w: %s", ErrNotFound, ref)
		}
		allMissing := true
		// Re-derive not-found from collected errors: if none were transient, report not found.
		for _, e := range errs {
			low := strings.ToLower(e)
			if !strings.Contains(low, "not found") && !strings.Contains(low, "unsupported") && !strings.Contains(low, "http 404") {
				allMissing = false
				break
			}
		}
		if allMissing {
			return nil, fmt.Errorf("%w: %s", ErrNotFound, ref)
		}
		return nil, fmt.Errorf("could not fetch paper %q: %s", ref, strings.Join(errs, "; "))
	}
	if _, err := s.store.SavePaper(got); err != nil {
		return nil, err
	}
	return got, nil
}

// PaperDetails is GetPaper for callers that display the record. Papers first
// seen in a citation or recommendation list are stored without an abstract, so
// it fetches the missing one (at most once a day per paper).
func (s *Service) PaperDetails(ctx context.Context, ref string, fresh bool) (*model.Paper, error) {
	p, err := s.GetPaper(ctx, ref, fresh)
	if err != nil || p.Abstract != "" {
		return p, err
	}
	marker := "enrich:" + p.ID
	if _, tried := s.store.CacheGet(marker); tried && !fresh {
		return p, nil
	}
	var fetches []func() (*model.Paper, error)
	if id := s2Addressable(p); id != "" && s.cfg.Get().S2APIKey != "" {
		fetches = append(fetches, func() (*model.Paper, error) { return s.s2GetPaper(ctx, id, fresh) })
	}
	if p.ArxivID != "" {
		fetches = append(fetches, func() (*model.Paper, error) { return s.arxivGet(ctx, p.ArxivID, fresh) })
	}
	switch {
	case p.OpenAlexID != "":
		fetches = append(fetches, func() (*model.Paper, error) { return s.openalexLookup(ctx, "openalex:"+p.OpenAlexID, fresh) })
	case p.DOI != "":
		fetches = append(fetches, func() (*model.Paper, error) { return s.openalexLookup(ctx, "doi:"+p.DOI, fresh) })
	}
	for _, fetch := range fetches {
		more, ferr := fetch()
		if ctx.Err() != nil {
			return p, nil // the stored record is still a valid answer
		}
		if ferr != nil || more == nil {
			continue
		}
		model.MergeInto(p, more)
		if p.Abstract != "" {
			break
		}
	}
	_ = s.store.CacheSet(marker, "1", 24*time.Hour)
	if _, err := s.store.SavePaper(p); err != nil {
		return nil, err
	}
	return p, nil
}

// s2Addressable returns a Semantic Scholar paper ID for a paper, if possible.
func s2Addressable(p *model.Paper) string {
	if p == nil {
		return ""
	}
	switch {
	case p.S2ID != "":
		return p.S2ID
	case p.DOI != "":
		return "DOI:" + p.DOI
	case p.ArxivID != "":
		return "ARXIV:" + p.ArxivID
	case p.CorpusID != "":
		return "CorpusId:" + p.CorpusID
	case p.PubMedID != "":
		return "PMID:" + p.PubMedID
	}
	return ""
}

// openAlexForPaper returns the OpenAlex work ID for a paper, resolving it via
// DOI/arXiv/PubMed when the paper does not carry an OpenAlex ID yet.
func (s *Service) openAlexForPaper(ctx context.Context, p *model.Paper, fresh bool) (string, error) {
	if p.OpenAlexID != "" {
		return p.OpenAlexID, nil
	}
	var refs []string
	if p.DOI != "" {
		refs = append(refs, "doi:"+p.DOI)
	}
	if p.ArxivID != "" {
		refs = append(refs, "arxiv:"+p.ArxivID)
	}
	if p.PubMedID != "" {
		refs = append(refs, "pubmed:"+p.PubMedID)
	}
	for _, ref := range refs {
		oa, err := s.openalexLookup(ctx, ref, fresh)
		if err == nil && oa != nil && oa.OpenAlexID != "" {
			model.MergeInto(p, oa)
			if _, serr := s.store.SavePaper(p); serr != nil {
				return "", serr
			}
			return p.OpenAlexID, nil
		}
	}
	return "", fmt.Errorf("%w: no OpenAlex record", ErrUnsupported)
}

func (s *Service) related(ctx context.Context, ref, kind string, limit, offset int, fresh bool) (*RelatedResult, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	p, err := s.GetPaper(ctx, ref, fresh)
	if err != nil {
		return nil, err
	}
	cfg := s.cfg.Get()
	s2id := s2Addressable(p)

	tryS2 := func() ([]model.Citation, error) {
		if s2id == "" {
			return nil, fmt.Errorf("%w: no Semantic Scholar identifier", ErrUnsupported)
		}
		return s.s2Related(ctx, s2id, kind, limit, offset, fresh)
	}
	tryOA := func() ([]model.Citation, error) {
		oaid, err := s.openAlexForPaper(ctx, p, false)
		if err != nil {
			return nil, err
		}
		if kind == "citations" {
			return s.openalexCitations(ctx, oaid, limit, offset, fresh)
		}
		return s.openalexReferences(ctx, oaid, limit, offset, fresh)
	}

	type option struct {
		name string
		fn   func() ([]model.Citation, error)
	}
	var opts []option
	if cfg.S2APIKey != "" {
		opts = []option{{"s2", tryS2}, {"openalex", tryOA}}
	} else {
		opts = []option{{"openalex", tryOA}, {"s2", tryS2}}
	}
	res := &RelatedResult{PaperID: p.ID, Items: []model.Citation{}}
	for _, o := range opts {
		items, err := o.fn()
		if err == nil {
			res.Source = o.name
			res.Items = items
			for i := range items {
				if items[i].Paper != nil {
					if _, serr := s.store.SavePaper(items[i].Paper); serr == nil {
						res.Items[i].Paper = items[i].Paper
					}
				}
			}
			return res, nil
		}
		res.Warnings = append(res.Warnings, sourceErr(o.name, err))
	}
	return nil, fmt.Errorf("could not fetch %s for %s: %s", kind, p.ID, strings.Join(res.Warnings, "; "))
}

func (s *Service) Citations(ctx context.Context, ref string, limit, offset int, fresh bool) (*RelatedResult, error) {
	return s.related(ctx, ref, "citations", limit, offset, fresh)
}

func (s *Service) References(ctx context.Context, ref string, limit, offset int, fresh bool) (*RelatedResult, error) {
	return s.related(ctx, ref, "references", limit, offset, fresh)
}

// Recommend returns related work: Semantic Scholar recommendations when an API
// key is configured, otherwise OpenAlex related works (with fallback).
func (s *Service) Recommend(ctx context.Context, ref string, limit int, fresh bool) (*RecommendResult, error) {
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	p, err := s.GetPaper(ctx, ref, fresh)
	if err != nil {
		return nil, err
	}
	cfg := s.cfg.Get()
	s2id := s2Addressable(p)

	tryS2 := func() ([]*model.Paper, error) {
		if s2id == "" {
			return nil, fmt.Errorf("%w: no Semantic Scholar identifier", ErrUnsupported)
		}
		return s.s2Recommend(ctx, s2id, limit, fresh)
	}
	tryOA := func() ([]*model.Paper, error) {
		oaid, err := s.openAlexForPaper(ctx, p, false)
		if err != nil {
			return nil, err
		}
		return s.openalexRelated(ctx, oaid, limit, fresh)
	}
	type option struct {
		name string
		fn   func() ([]*model.Paper, error)
	}
	var opts []option
	if cfg.S2APIKey != "" {
		opts = []option{{"s2", tryS2}, {"openalex", tryOA}}
	} else {
		opts = []option{{"openalex", tryOA}, {"s2", tryS2}}
	}
	res := &RecommendResult{PaperID: p.ID, Papers: []*model.Paper{}}
	for _, o := range opts {
		papers, err := o.fn()
		if err == nil {
			res.Source = o.name
			s.saveAllPapers(papers)
			res.Papers = papers
			return res, nil
		}
		res.Warnings = append(res.Warnings, sourceErr(o.name, err))
	}
	return nil, fmt.Errorf("could not fetch recommendations for %s: %s", p.ID, strings.Join(res.Warnings, "; "))
}
