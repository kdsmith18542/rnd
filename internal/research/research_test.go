package research

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/kdsmith18542/rnd/internal/model"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kdsmith18542/rnd/internal/config"
	"github.com/kdsmith18542/rnd/internal/store"
)

const s2PaperJSON = `{
  "paperId": "s2aaa",
  "title": "Shared Paper",
  "abstract": "s2 abstract",
  "year": 2024,
  "venue": "S2 Venue",
  "publicationDate": "2024-05-01",
  "citationCount": 10,
  "influentialCitationCount": 2,
  "referenceCount": 5,
  "externalIds": {"ArXiv": "2401.00001", "DOI": "10.1000/shared", "CorpusId": 123},
  "openAccessPdf": {"url": "https://example.org/a.pdf", "status": "GREEN"},
  "tldr": {"model": "test", "text": "shared tldr"},
  "authors": [{"authorId": "1", "name": "Alice"}],
  "fieldsOfStudy": ["Computer Science"],
  "url": "https://www.semanticscholar.org/paper/s2aaa"
}`

const arxivFeedXML = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom" xmlns:arxiv="http://arxiv.org/schemas/atom">
  <entry>
    <id>http://arxiv.org/abs/2401.00001v1</id>
    <title>Shared Paper</title>
    <summary>arxiv abstract</summary>
    <published>2024-01-01T00:00:00Z</published>
    <author><name>Alice</name></author>
    <link href="https://arxiv.org/abs/2401.00001v1" rel="alternate" type="text/html"/>
    <link title="pdf" href="https://arxiv.org/pdf/2401.00001v1" rel="related" type="application/pdf"/>
  </entry>
  <entry>
    <id>http://arxiv.org/abs/2401.00004v2</id>
    <title>ArXiv Only Paper</title>
    <summary>An arXiv only abstract.</summary>
    <published>2024-02-02T00:00:00Z</published>
    <author><name>Carol</name></author>
    <arxiv:primary_category term="cs.CL"/>
  </entry>
</feed>`

func workJSON(id, title, arxiv, doi, pdf string, year, cited int, refs, related []string, inv map[string][]int) map[string]any {
	ids := map[string]any{"openalex": "https://openalex.org/" + id}
	if arxiv != "" {
		ids["arxiv"] = "https://arxiv.org/abs/" + arxiv
	}
	if doi != "" {
		ids["doi"] = "https://doi.org/" + doi
	}
	w := map[string]any{
		"id":                      "https://openalex.org/" + id,
		"display_name":            title,
		"title":                   title,
		"publication_year":        year,
		"ids":                     ids,
		"cited_by_count":          cited,
		"referenced_works_count":  len(refs),
		"authorships":             []any{map[string]any{"author": map[string]any{"id": "https://openalex.org/A1", "display_name": "Alice"}}},
		"abstract_inverted_index": inv,
		"primary_topic":           map[string]any{"display_name": "Topic", "field": map[string]any{"display_name": "Computer Science"}},
	}
	if doi != "" {
		w["doi"] = "https://doi.org/" + doi
	}
	if pdf != "" {
		w["best_oa_location"] = map[string]any{"pdf_url": pdf, "landing_page_url": "https://landing.example/x"}
	}
	if len(refs) > 0 {
		w["referenced_works"] = refs
	}
	if len(related) > 0 {
		w["related_works"] = related
	}
	return w
}

type fakeBackends struct {
	s2, oa, arxiv, crossref, pubmed *httptest.Server
	dblp, hf                        *httptest.Server
	s2Count, oaCount, arxivCount    atomic.Int64
	crossrefCount, pubmedCount      atomic.Int64
	dblpCount, hfCount              atomic.Int64
	s2Status                        atomic.Int64 // 0 => 200, otherwise forced HTTP status
}

func newFakeBackends(t *testing.T) *fakeBackends {
	t.Helper()
	fb := &fakeBackends{}
	workA := workJSON("W1", "Shared Paper", "2401.00001", "10.1000/shared", "https://example.org/oa-a.pdf", 2024, 12,
		[]string{"https://openalex.org/W3"}, []string{"https://openalex.org/W3"},
		map[string][]int{"OpenAlex": {0}, "abstract": {1}, "text": {2}})
	workB := workJSON("W2", "OpenAlex Only Paper", "", "10.2000/b", "https://example.org/b.pdf", 2023, 7, nil, nil,
		map[string][]int{"Only": {0}, "OpenAlex": {1}})
	workC := workJSON("W3", "Citing Paper", "2401.00003", "", "https://example.org/c.pdf", 2025, 3, nil, nil,
		map[string][]int{"Citing": {0}, "work": {1}})

	fb.s2 = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fb.s2Count.Add(1)
		if st := fb.s2Status.Load(); st != 0 {
			http.Error(w, `{"message":"forced failure"}`, int(st))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/paper/search":
			fmt.Fprintf(w, `{"data":[%s],"total":1}`, s2PaperJSON)
		case strings.HasPrefix(r.URL.Path, "/paper/ARXIV:2401.00001"):
			fmt.Fprint(w, s2PaperJSON)
		default:
			http.Error(w, `{"message":"paper not found"}`, http.StatusNotFound)
		}
	}))
	fb.oa = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fb.oaCount.Add(1)
		q := r.URL.Query()
		filter := q.Get("filter")
		w.Header().Set("Content-Type", "application/json")
		write := func(items ...map[string]any) {
			_ = json.NewEncoder(w).Encode(map[string]any{"results": items})
		}
		switch {
		case r.URL.Path == "/works/W1":
			_ = json.NewEncoder(w).Encode(workA)
		case r.URL.Path == "/works/W2":
			_ = json.NewEncoder(w).Encode(workB)
		case r.URL.Path == "/works/W3":
			_ = json.NewEncoder(w).Encode(workC)
		case q.Get("search") != "":
			write(workA, workB)
		case strings.HasPrefix(filter, "doi:"):
			write(workA)
		case strings.HasPrefix(filter, "ids."):
			write(workA)
		case strings.HasPrefix(filter, "cites:"):
			write(workC)
		case strings.HasPrefix(filter, "openalex_id:"):
			write(workC)
		default:
			write()
		}
	}))
	fb.arxiv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fb.arxivCount.Add(1)
		w.Header().Set("Content-Type", "application/atom+xml")
		fmt.Fprint(w, arxivFeedXML)
	}))
	fb.crossref = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fb.crossrefCount.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"status":"ok","message":{"items":[]}}`)
	}))
	fb.pubmed = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fb.pubmedCount.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"hitCount":0,"resultList":{"result":[]}}`)
	}))
	fb.dblp = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fb.dblpCount.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"result":{"hits":{}}}`)
	}))
	fb.hf = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fb.hfCount.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `[]`)
	}))
	t.Cleanup(func() {
		fb.s2.Close()
		fb.oa.Close()
		fb.arxiv.Close()
		fb.crossref.Close()
		fb.pubmed.Close()
		fb.dblp.Close()
		fb.hf.Close()
	})
	return fb
}

func newTestService(t *testing.T, fb *fakeBackends, s2Key string) (*Service, *store.Store) {
	t.Helper()
	t.Setenv("RND_CONFIG_DIR", t.TempDir())
	t.Setenv("RND_DATA_DIR", t.TempDir())
	t.Setenv("SEMANTIC_SCHOLAR_API_KEY", s2Key)
	t.Setenv("OPENALEX_EMAIL", "")
	t.Setenv("OPENCODE_API_KEY", "")
	t.Setenv("OPENROUTER_API_KEY", "")
	t.Setenv("MIMO_API_KEY", "")
	cfg, err := config.LoadManager()
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	svc := New(cfg, st)
	svc.S2BaseURL = fb.s2.URL
	svc.S2RecBaseURL = fb.s2.URL
	svc.OpenAlexBaseURL = fb.oa.URL
	svc.ArxivBaseURL = fb.arxiv.URL
	svc.CrossrefBaseURL = fb.crossref.URL
	svc.PubmedBaseURL = fb.pubmed.URL
	svc.DBLPBaseURL = fb.dblp.URL
	svc.HuggingFaceBaseURL = fb.hf.URL
	svc.DisableRateLimit = true // fake backends need no pacing
	return svc, st
}

func TestSearchMergesSourcesAndCaches(t *testing.T) {
	fb := newFakeBackends(t)
	svc, st := newTestService(t, fb, "")

	res, err := svc.Search(context.Background(), "shared topic", SearchOptions{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Papers) != 3 {
		t.Fatalf("got %d papers, want 3: %+v", len(res.Papers), res.Papers)
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", res.Warnings)
	}
	first := res.Papers[0]
	if first.Title != "Shared Paper" {
		t.Fatalf("first = %q", first.Title)
	}
	if first.ID != "arxiv:2401.00001" {
		t.Fatalf("first ID = %q", first.ID)
	}
	if first.TLDR != "shared tldr" || first.CitationCnt != 12 || first.ArxivID != "2401.00001" || first.OpenAlexID != "W1" {
		t.Fatalf("merged fields wrong: %+v", first)
	}
	srcs := strings.Join(first.Sources, ",")
	for _, want := range []string{"s2", "openalex", "arxiv"} {
		if !strings.Contains(srcs, want) {
			t.Errorf("sources %q missing %q", srcs, want)
		}
	}
	if res.Papers[1].Title != "OpenAlex Only Paper" || res.Papers[1].Abstract != "Only OpenAlex" || res.Papers[1].ID != "doi:10.2000/b" {
		t.Fatalf("second paper wrong: %+v", res.Papers[1])
	}
	if res.Papers[2].Title != "ArXiv Only Paper" || res.Papers[2].ID != "arxiv:2401.00004" || res.Papers[2].Year != 2024 {
		t.Fatalf("third paper wrong: %+v", res.Papers[2])
	}
	if res.PerSource["s2"] != 1 || res.PerSource["openalex"] != 2 || res.PerSource["arxiv"] != 2 {
		t.Fatalf("per_source = %v", res.PerSource)
	}
	// Papers were stored with stable aliases.
	if p, err := st.GetPaperByAlias("doi:10.2000/b"); err != nil || p.Title != "OpenAlex Only Paper" {
		t.Fatalf("stored paper lookup: %+v, %v", p, err)
	}
	// Second identical call must be fully served from the SQLite cache.
	s2n, oan, arxivn := fb.s2Count.Load(), fb.oaCount.Load(), fb.arxivCount.Load()
	crn, pmn := fb.crossrefCount.Load(), fb.pubmedCount.Load()
	dblpn, hfn := fb.dblpCount.Load(), fb.hfCount.Load()
	if _, err := svc.Search(context.Background(), "shared topic", SearchOptions{Limit: 10}); err != nil {
		t.Fatal(err)
	}
	if fb.s2Count.Load() != s2n || fb.oaCount.Load() != oan || fb.arxivCount.Load() != arxivn ||
		fb.crossrefCount.Load() != crn || fb.pubmedCount.Load() != pmn ||
		fb.dblpCount.Load() != dblpn || fb.hfCount.Load() != hfn {
		t.Fatalf("expected cache hit, requests changed: s2 %d->%d oa %d->%d arxiv %d->%d crossref %d->%d pubmed %d->%d dblp %d->%d hf %d->%d",
			s2n, fb.s2Count.Load(), oan, fb.oaCount.Load(), arxivn, fb.arxivCount.Load(),
			crn, fb.crossrefCount.Load(), pmn, fb.pubmedCount.Load(), dblpn, fb.dblpCount.Load(), hfn, fb.hfCount.Load())
	}
	// Fresh bypasses the cache.
	if _, err := svc.Search(context.Background(), "shared topic", SearchOptions{Limit: 10, Fresh: true}); err != nil {
		t.Fatal(err)
	}
	if fb.oaCount.Load() == oan {
		t.Fatal("fresh search did not hit the network")
	}
}

func TestSearchPartialFailure(t *testing.T) {
	fb := newFakeBackends(t)
	fb.s2Status.Store(http.StatusBadRequest)
	svc, _ := newTestService(t, fb, "")

	res, err := svc.Search(context.Background(), "shared topic", SearchOptions{Limit: 5})
	if err != nil {
		t.Fatalf("partial failure should not fail the search: %v", err)
	}
	if len(res.Warnings) != 1 || !strings.HasPrefix(res.Warnings[0], "s2:") {
		t.Fatalf("warnings = %v", res.Warnings)
	}
	if len(res.Papers) != 3 {
		t.Fatalf("papers = %d", len(res.Papers))
	}

	// All sources failing is an error.
	_, err = svc.Search(context.Background(), "shared topic", SearchOptions{Sources: []string{"s2"}, Limit: 5, Fresh: true})
	if err == nil || !strings.Contains(err.Error(), "all research sources failed") {
		t.Fatalf("expected all-sources failure, got %v", err)
	}
	// Unknown source is validated up front.
	if _, err := svc.Search(context.Background(), "x", SearchOptions{Sources: []string{"nope"}}); err == nil {
		t.Fatal("expected unknown source error")
	}
	if _, err := svc.Search(context.Background(), "   ", SearchOptions{}); err == nil {
		t.Fatal("expected empty query error")
	}
}

func TestCrossrefSearch(t *testing.T) {
	const body = `{"status":"ok","message":{"items":[
	  {"DOI":"https://doi.org/10.1234/CR-1","title":["<i>Fast</i> Retrieval &amp; Memory"],
	   "author":[{"given":"Ada","family":"Lovelace"},{"name":"Consortium"}],
	   "published":{"date-parts":[[2024,5,2]]},
	   "container-title":["Journal of Tests"],
	   "abstract":"<jats:p>We <jats:italic>test</jats:italic> things.</jats:p>",
	   "URL":"https://example.org/paper",
	   "link":[{"URL":"https://example.org/paper.pdf","content-type":"application/pdf"}],
	   "subject":["Computer Science"],"is-referenced-by-count":42,"reference-count":7},
	  {"DOI":"10.1234/no-title","title":[""]}
	]}}`
	var hits atomic.Int64
	var lastQuery atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		lastQuery.Store(r.URL.Query())
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, body)
	}))
	defer srv.Close()

	svc, _ := newTestService(t, newFakeBackends(t), "")
	svc.CrossrefBaseURL = srv.URL
	res, err := svc.Search(context.Background(), "fast retrieval", SearchOptions{Sources: []string{"crossref"}, Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Papers) != 1 {
		t.Fatalf("papers = %d: %+v", len(res.Papers), res.Papers)
	}
	p := res.Papers[0]
	if p.Title != "Fast Retrieval & Memory" || p.DOI != "10.1234/cr-1" || p.ID != "doi:10.1234/cr-1" ||
		p.Abstract != "We test things." || p.Venue != "Journal of Tests" || p.Year != 2024 || p.PubDate != "2024-05-02" ||
		p.CitationCnt != 42 || p.RefCount != 7 || p.PDFURL != "https://example.org/paper.pdf" {
		t.Fatalf("paper = %+v", p)
	}
	if len(p.Authors) != 2 || p.Authors[0].Name != "Ada Lovelace" || p.Authors[1].Name != "Consortium" {
		t.Fatalf("authors = %+v", p.Authors)
	}
	if len(p.Fields) != 1 || p.Fields[0] != "Computer Science" || len(p.Sources) != 1 || p.Sources[0] != "crossref" {
		t.Fatalf("fields/sources = %+v / %+v", p.Fields, p.Sources)
	}
	q := lastQuery.Load().(url.Values)
	if q.Get("query") != "fast retrieval" || q.Get("rows") != "5" {
		t.Fatalf("query params = %v", q)
	}
	// A second identical search is served from cache; --fresh hits the network again.
	if _, err := svc.Search(context.Background(), "fast retrieval", SearchOptions{Sources: []string{"crossref"}, Limit: 5}); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Fatalf("cached search hit crossref %d times", hits.Load())
	}
	if _, err := svc.Search(context.Background(), "fast retrieval", SearchOptions{Sources: []string{"crossref"}, Limit: 5, Fresh: true}); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 2 {
		t.Fatalf("fresh search hits = %d", hits.Load())
	}
}

func TestPubmedSearchAndLookup(t *testing.T) {
	const body = `{"hitCount":2,"resultList":{"result":[
	  {"id":"111","source":"MED","pmid":"12345678","pmcid":"PMC123",
	   "doi":"10.1000/PM-1","title":"Clinical <i>Evidence</i>",
	   "authorString":"Smith J, Doe A.","pubYear":"2023","firstPublicationDate":"2023-04-05",
	   "abstractText":"<h4>Background</h4><p>Useful &amp; safe.</p>",
	   "citedByCount":9,"isOpenAccess":"Y",
	   "authorList":{"author":[{"fullName":"Jane Smith"},{"firstName":"Ann","lastName":"Doe"}]},
	   "journalInfo":{"journal":{"title":"Test Journal"},"yearOfPublication":2023},
	   "fullTextUrlList":{"fullTextUrl":[{"availability":"Open access","documentStyle":"pdf","url":"https://europepmc.org/pdf/123.pdf"}]},
	   "keywordList":{"keyword":["medicine","testing"]}},
	  {"id":"222","source":"MED","authorString":"No Title","pubYear":"2022"}
	]}}`
	var hits atomic.Int64
	var lastQuery atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		lastQuery.Store(r.URL.Query())
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, body)
	}))
	defer srv.Close()

	svc, _ := newTestService(t, newFakeBackends(t), "")
	svc.PubmedBaseURL = srv.URL
	res, err := svc.Search(context.Background(), "clinical evidence", SearchOptions{Sources: []string{"pubmed"}, Limit: 4})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Papers) != 1 {
		t.Fatalf("papers = %d: %+v", len(res.Papers), res.Papers)
	}
	p := res.Papers[0]
	if p.Title != "Clinical Evidence" || p.DOI != "10.1000/pm-1" || p.PubMedID != "12345678" ||
		p.ID != "doi:10.1000/pm-1" || p.Abstract != "Background Useful & safe." ||
		p.Venue != "Test Journal" || p.Year != 2023 || p.PubDate != "2023-04-05" ||
		p.CitationCnt != 9 || p.URL != "https://pubmed.ncbi.nlm.nih.gov/12345678/" ||
		p.PDFURL != "https://europepmc.org/pdf/123.pdf" {
		t.Fatalf("paper = %+v", p)
	}
	if len(p.Authors) != 2 || p.Authors[0].Name != "Jane Smith" || p.Authors[1].Name != "Ann Doe" {
		t.Fatalf("authors = %+v", p.Authors)
	}
	if len(p.Fields) != 2 || p.Fields[0] != "medicine" || len(p.Sources) != 1 || p.Sources[0] != "pubmed" {
		t.Fatalf("fields/sources = %+v / %+v", p.Fields, p.Sources)
	}
	q := lastQuery.Load().(url.Values)
	if q.Get("query") != "clinical evidence" || q.Get("pageSize") != "4" || q.Get("resultType") != "core" || q.Get("format") != "json" {
		t.Fatalf("query params = %v", q)
	}

	// A PMID can be fetched directly, using the same Europe PMC source.
	got, err := svc.pubmedLookup(context.Background(), "12345678", true)
	if err != nil || got.PubMedID != "12345678" || got.Title != "Clinical Evidence" {
		t.Fatalf("lookup = %+v, %v", got, err)
	}
	q = lastQuery.Load().(url.Values)
	if q.Get("query") != "EXT_ID:12345678 AND SRC:MED" {
		t.Fatalf("lookup query = %q", q.Get("query"))
	}
	if hits.Load() != 2 {
		t.Fatalf("hits = %d, want 2 (search, lookup)", hits.Load())
	}
}

func TestDBLPSearch(t *testing.T) {
	const body = `{"result":{"status":{"@code":"200","text":"ok"},"hits":{"@total":"2","@sent":"2","@first":"0","hit":[
	  {"@id":"DBLP:conf/x/1","info":{
	    "title":"Retrieval-Augmented Generation for Code.",
	    "authors":{"author":[{"@pid":"1/1","text":"Ada Lovelace"},{"text":"Grace Hopper"}]},
	    "venue":"NeurIPS","year":"2024","type":"Conference and Workshop Papers",
	    "doi":"10.5555/DBLP-1","ee":["https://doi.org/10.5555/DBLP-1","https://example.org/paper.pdf"],
	    "url":"https://dblp.org/rec/conf/x/1"}},
	  {"@id":"DBLP:journals/y/2","info":{
	    "title":"Single Object Hit","authors":{"author":{"@pid":"2/2","text":"Alan Turing"}},
	    "venue":"JMLR","year":2022,"ee":"https://example.org/other.pdf"}}
	]}}}`
	var hits atomic.Int64
	var lastQuery atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		lastQuery.Store(r.URL.Query())
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, body)
	}))
	defer srv.Close()

	svc, _ := newTestService(t, newFakeBackends(t), "")
	svc.DBLPBaseURL = srv.URL
	res, err := svc.Search(context.Background(), "retrieval augmented", SearchOptions{Sources: []string{"dblp"}, Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Papers) != 2 {
		t.Fatalf("papers = %d: %+v", len(res.Papers), res.Papers)
	}
	p := res.Papers[0]
	if p.Title != "Retrieval-Augmented Generation for Code" || p.DOI != "10.5555/dblp-1" || p.ID != "doi:10.5555/dblp-1" ||
		p.Venue != "NeurIPS" || p.Year != 2024 || p.URL != "https://doi.org/10.5555/DBLP-1" ||
		p.PDFURL != "https://example.org/paper.pdf" {
		t.Fatalf("paper = %+v", p)
	}
	if len(p.Authors) != 2 || p.Authors[0].Name != "Ada Lovelace" || p.Authors[1].Name != "Grace Hopper" {
		t.Fatalf("authors = %+v", p.Authors)
	}
	if len(p.Sources) != 1 || p.Sources[0] != "dblp" {
		t.Fatalf("sources = %v", p.Sources)
	}
	second := res.Papers[1]
	if second.Title != "Single Object Hit" || len(second.Authors) != 1 || second.Authors[0].Name != "Alan Turing" ||
		second.Year != 2022 || second.URL != "https://example.org/other.pdf" {
		t.Fatalf("second paper = %+v", second)
	}
	q := lastQuery.Load().(url.Values)
	if q.Get("q") != "retrieval augmented" || q.Get("format") != "json" || q.Get("h") != "3" {
		t.Fatalf("query params = %v", q)
	}
	if _, err := svc.Search(context.Background(), "retrieval augmented", SearchOptions{Sources: []string{"dblp"}, Limit: 3}); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Fatalf("cached search hit DBLP %d times", hits.Load())
	}
}

func TestHuggingFaceSearch(t *testing.T) {
	const body = `[
	  {"id":"1706.03762","title":"Attention Is All You Need","summary":"The dominant sequence transduction models...",
	   "ai_summary":"A Transformer based purely on attention.","ai_keywords":["attention","transformer"],
	   "publishedAt":"2017-06-12T17:57:34.000Z","upvotes":155,"projectPage":"https://example.org/transformer",
	   "authors":[{"name":"Ashish Vaswani"},{"name":"Noam Shazeer"}]},
	  {"id":"aclanthology-2024","title":"Non ArXiv HF Paper","summary":"Summary text",
	   "publishedAt":"2024-02-03T00:00:00.000Z","authors":[{"name":"Test Author"}]}
	]`
	var hits atomic.Int64
	var lastQuery atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		lastQuery.Store(r.URL.Query())
		if r.URL.Path != "/papers" {
			t.Errorf("path = %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, body)
	}))
	defer srv.Close()

	svc, _ := newTestService(t, newFakeBackends(t), "")
	svc.HuggingFaceBaseURL = srv.URL
	res, err := svc.Search(context.Background(), "attention", SearchOptions{Sources: []string{"huggingface"}, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Papers) != 2 {
		t.Fatalf("papers = %d: %+v", len(res.Papers), res.Papers)
	}
	p := res.Papers[0]
	if p.Title != "Attention Is All You Need" || p.ArxivID != "1706.03762" || p.ID != "arxiv:1706.03762" ||
		p.Abstract != "The dominant sequence transduction models..." || p.TLDR != "A Transformer based purely on attention." ||
		p.URL != "https://example.org/transformer" || p.PDFURL != "https://arxiv.org/pdf/1706.03762" ||
		p.Year != 2017 || p.PubDate != "2017-06-12" || len(p.Authors) != 2 || p.Authors[0].Name != "Ashish Vaswani" ||
		len(p.Fields) != 2 || p.Fields[0] != "attention" || len(p.Sources) != 1 || p.Sources[0] != "huggingface" {
		t.Fatalf("paper = %+v", p)
	}
	second := res.Papers[1]
	if second.Title != "Non ArXiv HF Paper" || second.ArxivID != "" || !strings.HasPrefix(second.ID, "title:") ||
		second.URL != "https://huggingface.co/papers/aclanthology-2024" || second.Year != 2024 {
		t.Fatalf("second paper = %+v", second)
	}
	q := lastQuery.Load().(url.Values)
	if q.Get("search") != "attention" || q.Get("limit") != "2" {
		t.Fatalf("query params = %v", q)
	}
	if _, err := svc.Search(context.Background(), "attention", SearchOptions{Sources: []string{"huggingface"}, Limit: 2}); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Fatalf("cached search hit Hugging Face %d times", hits.Load())
	}
}

func TestGetPaperRoutes(t *testing.T) {
	fb := newFakeBackends(t)
	svc, st := newTestService(t, fb, "")

	// Without an S2 key, DOI lookups go to OpenAlex first and never touch S2.
	p, err := svc.GetPaper(context.Background(), "10.1000/shared", true)
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "arxiv:2401.00001" || p.OpenAlexID != "W1" || p.CitationCnt != 12 {
		t.Fatalf("paper = %+v", p)
	}
	if fb.s2Count.Load() != 0 {
		t.Fatalf("S2 should not be called without a key for DOI refs, count=%d", fb.s2Count.Load())
	}
	// Cached on the second (non-fresh) call.
	oan := fb.oaCount.Load()
	if _, err := svc.GetPaper(context.Background(), "10.1000/shared", false); err != nil {
		t.Fatal(err)
	}
	if fb.oaCount.Load() != oan {
		t.Fatal("expected GetPaper to use the store/cache")
	}
	// Only ResolveTitle searches by title; it leaves identifiers alone.
	if id, err := svc.ResolveTitle(context.Background(), "OpenAlex Only Paper", false); err != nil || id != "doi:10.2000/b" {
		t.Fatalf("title = %q, %v", id, err)
	}
	if id, err := svc.ResolveTitle(context.Background(), "arXiv:2401.99999", false); err != nil || id != "arXiv:2401.99999" {
		t.Fatalf("identifier = %q, %v", id, err)
	}
	for _, ref := range []string{"vaswani-2017-attention", "OpenAlex Only Paper", "title:0123456789ab"} {
		for _, fresh := range []bool{false, true} {
			if p, err := svc.GetPaper(context.Background(), ref, fresh); !errors.Is(err, ErrUnsupported) {
				t.Errorf("GetPaper(%q, %v) = %+v, %v; want an unsupported error", ref, fresh, p, err)
			}
		}
	}
	// A stored paper without any identifier stays reachable by its own ID.
	id, err := st.SavePaper(&model.Paper{Title: "No identifiers"})
	if err != nil {
		t.Fatal(err)
	}
	for _, fresh := range []bool{false, true} {
		if p, err := svc.GetPaper(context.Background(), id, fresh); err != nil || p.Title != "No identifiers" {
			t.Errorf("GetPaper(%q, %v) = %+v, %v", id, fresh, p, err)
		}
	}
	// Unsupported URL is rejected.
	if _, err := svc.GetPaper(context.Background(), "https://example.org/paper", false); err == nil {
		t.Fatal("expected unsupported URL error")
	}
}

func TestGetPaperWithS2Key(t *testing.T) {
	fb := newFakeBackends(t)
	svc, _ := newTestService(t, fb, "test-key")

	p, err := svc.GetPaper(context.Background(), "arxiv:2401.00001", true)
	if err != nil {
		t.Fatal(err)
	}
	if p.S2ID != "s2aaa" || p.TLDR != "shared tldr" || p.ID != "arxiv:2401.00001" {
		t.Fatalf("paper = %+v", p)
	}
	if fb.s2Count.Load() == 0 {
		t.Fatal("expected S2 to be used when a key is configured")
	}
	if fb.oaCount.Load() != 0 {
		t.Fatalf("OpenAlex should not be needed when S2 succeeds, count=%d", fb.oaCount.Load())
	}
}

func TestRelatedAndRecommendFallBackToOpenAlex(t *testing.T) {
	fb := newFakeBackends(t)
	svc, _ := newTestService(t, fb, "")
	ctx := context.Background()

	cits, err := svc.Citations(ctx, "arxiv:2401.00001", 10, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if cits.Source != "openalex" || len(cits.Items) != 1 || cits.Items[0].Paper.Title != "Citing Paper" || cits.Items[0].Paper.ID != "arxiv:2401.00003" {
		t.Fatalf("citations = %+v", cits)
	}
	refs, err := svc.References(ctx, "arxiv:2401.00001", 10, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if refs.Source != "openalex" || len(refs.Items) != 1 || refs.Items[0].Paper.Title != "Citing Paper" {
		t.Fatalf("references = %+v", refs)
	}
	rec, err := svc.Recommend(ctx, "arxiv:2401.00001", 5, false)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Source != "openalex" || len(rec.Papers) != 1 || rec.Papers[0].Title != "Citing Paper" {
		t.Fatalf("recommend = %+v", rec)
	}
}

func TestExcerptsAndTruncate(t *testing.T) {
	text := "Intro paragraph about compilers.\n\nRetrieval augmented generation improves code generation by fetching evidence. This paragraph has both terms.\n\nAnother paragraph mentions retrieval only.\n\n12\n\nFinal retrieval augmented generation note."
	ex := FindPageExcerpts(text, "retrieval augmented generation", 2)
	if len(ex) != 2 {
		t.Fatalf("excerpts = %v", ex)
	}
	if !strings.Contains(ex[0].Text, "improves code generation") {
		t.Fatalf("top excerpt = %q", ex[0].Text)
	}
	if got := TruncateText("hello world", 5); got != "hello…" {
		t.Fatalf("TruncateText = %q", got)
	}
	if got := TruncateText("hello", 10); got != "hello" {
		t.Fatalf("TruncateText short = %q", got)
	}
	if len(FindPageExcerpts(text, "zzz", 3)) != 0 {
		t.Fatal("expected no excerpts")
	}
}

func TestBuildArxivQueries(t *testing.T) {
	qs, err := buildArxivQueries("Qwen4 gated deltanet: sparse attention for MoE")
	if err != nil {
		t.Fatal(err)
	}
	if len(qs) != 2 {
		t.Fatalf("queries = %v", qs)
	}
	// Stopwords are dropped and punctuation is stripped in the strict (AND) form.
	if qs[0] != "all:Qwen4 AND all:gated AND all:deltanet AND all:sparse AND all:attention AND all:MoE" {
		t.Fatalf("primary = %q", qs[0])
	}
	if !strings.Contains(qs[1], " OR ") || !strings.Contains(qs[1], "all:sparse") {
		t.Fatalf("fallback = %q", qs[1])
	}
	// A single significant term produces only one query.
	one, err := buildArxivQueries("speculative decoding")
	if err != nil || len(one) != 2 || one[0] != "all:speculative AND all:decoding" {
		t.Fatalf("two terms = %v, %v", one, err)
	}
	single, err := buildArxivQueries("transformers")
	if err != nil || len(single) != 1 || single[0] != "all:transformers" {
		t.Fatalf("single term = %v, %v", single, err)
	}
	if _, err := buildArxivQueries("the of for"); err != nil {
		t.Fatalf("stopword-only query should fall back to all terms, got %v", err)
	}
	if _, err := buildArxivQueries("!!! ..."); err == nil {
		t.Fatal("expected empty query error")
	}
}

func TestNormalizeSources(t *testing.T) {
	got, err := NormalizeSources([]string{"s2, arxiv", "semantic_scholar"})
	if err != nil || strings.Join(got, ",") != "s2,arxiv" {
		t.Fatalf("NormalizeSources = %v, %v", got, err)
	}
	def, err := NormalizeSources(nil)
	if err != nil || strings.Join(def, ",") != "s2,openalex,arxiv,crossref,pubmed,dblp,huggingface" {
		t.Fatalf("default sources = %v, %v", def, err)
	}
	aliases, err := NormalizeSources([]string{"europepmc, Europe-PMC", "pmc", "crossref", "hf, huggingface-papers"})
	if err != nil || strings.Join(aliases, ",") != "pubmed,crossref,huggingface" {
		t.Fatalf("aliases = %v, %v", aliases, err)
	}
	if _, err := NormalizeSources([]string{"bogus"}); err == nil {
		t.Fatal("expected error for unknown source")
	}
}

func TestOpenAlexKeyIsSentAsHeader(t *testing.T) {
	fb := newFakeBackends(t)
	svc, _ := newTestService(t, fb, "")
	var auth, query atomic.Value
	oa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth.Store(r.Header.Get("Authorization"))
		query.Store(r.URL.RawQuery)
		w.Header().Set("Retry-After", "36000")
		http.Error(w, `{"error":"Rate limit exceeded"}`, http.StatusTooManyRequests)
	}))
	defer oa.Close()
	svc.OpenAlexBaseURL = oa.URL
	sleeps := 0
	svc.sleepFn = func(context.Context, time.Duration) error { sleeps++; return nil }
	if _, err := svc.cfg.Update(func(c *config.Config) error {
		c.OpenAlexAPIKey, c.OpenAlexEmail = "oa-secret", "me@example.org"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	_, err := svc.openalexSearch(context.Background(), "x", 5, true)
	if err == nil || !strings.Contains(err.Error(), "OpenAlex API key") || strings.Contains(err.Error(), "oa-secret") {
		t.Fatalf("err = %v", err)
	}
	if auth.Load() != "Bearer oa-secret" {
		t.Fatalf("authorization = %v", auth.Load())
	}
	if q := query.Load().(string); strings.Contains(q, "oa-secret") || strings.Contains(q, "example.org") {
		t.Fatalf("private value in query: %s", q)
	}
	if sleeps != 0 {
		t.Fatalf("retried %d times despite a 10 h Retry-After", sleeps)
	}
}

func TestOpenAlexPaging(t *testing.T) {
	fb := newFakeBackends(t)
	svc, _ := newTestService(t, fb, "")
	const total = 130
	work := func(n int) map[string]any {
		return workJSON(fmt.Sprintf("W%d", 1000+n), fmt.Sprintf("Paper number %d", n), "", "", "", 2020, 1, nil, nil, nil)
	}
	var refs []string
	for i := range total {
		refs = append(refs, fmt.Sprintf("https://openalex.org/W%d", 1000+i))
	}
	oa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		var out []map[string]any
		switch filter := q.Get("filter"); {
		case r.URL.Path == "/works/W1":
			_ = json.NewEncoder(w).Encode(workJSON("W1", "Root", "", "", "", 2020, 1, refs, nil, nil))
			return
		case strings.HasPrefix(filter, "cites:"):
			per, _ := strconv.Atoi(q.Get("per-page"))
			page := max(1, func() int { n, _ := strconv.Atoi(q.Get("page")); return n }())
			for i := (page - 1) * per; i < min(page*per, total); i++ {
				out = append(out, work(i))
			}
		case strings.HasPrefix(filter, "openalex_id:"):
			for _, id := range strings.Split(strings.TrimPrefix(filter, "openalex_id:"), "|") {
				n, _ := strconv.Atoi(strings.TrimPrefix(id, "W"))
				out = append(out, work(n-1000))
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": out})
	}))
	defer oa.Close()
	svc.OpenAlexBaseURL = oa.URL
	ctx := context.Background()
	for _, c := range []struct{ limit, offset, want int }{
		{20, 0, 20}, {20, 20, 20}, {20, 7, 20}, {100, 0, 100}, {50, 100, 30}, {20, 125, 5}, {20, 500, 0},
	} {
		for kind, fetch := range map[string]func(context.Context, string, int, int, bool) (*RelatedResult, error){
			"citations": svc.Citations, "references": svc.References,
		} {
			res, err := fetch(ctx, "openalex:W1", c.limit, c.offset, false)
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Items) != c.want {
				t.Fatalf("%s limit=%d offset=%d: %d items, want %d", kind, c.limit, c.offset, len(res.Items), c.want)
			}
			for i, it := range res.Items {
				if want := fmt.Sprintf("Paper number %d", c.offset+i); it.Paper.Title != want {
					t.Fatalf("%s limit=%d offset=%d item %d = %q, want %q", kind, c.limit, c.offset, i, it.Paper.Title, want)
				}
			}
		}
	}
}

func TestMergePapersJoinsBridgedEntries(t *testing.T) {
	lists := map[string][]*model.Paper{
		"s2":       {{Title: "Published title of it", DOI: "10.1/x"}},
		"openalex": {{Title: "Preprint name of it", ArxivID: "2401.00009"}, {Title: "Another paper", DOI: "10.1/y"}},
		"arxiv":    {{Title: "Third spelling of it", DOI: "10.1/x", ArxivID: "2401.00009"}},
	}
	got := mergePapers(lists, AllSources, 10)
	if len(got) != 2 || got[0].DOI != "10.1/x" || got[0].ArxivID != "2401.00009" {
		t.Fatalf("merged = %+v", got)
	}
}

func TestMergePapersByTitle(t *testing.T) {
	by := func(name string) []model.Author { return []model.Author{{Name: name}} }
	for name, tc := range map[string]struct {
		a, b model.Paper
		want int
	}{
		"different DOIs": {
			model.Paper{DOI: "10.1/a", Year: 2001, Authors: by("Ann Lee")},
			model.Paper{DOI: "10.1/b", Year: 2001, Authors: by("Ann Lee"), ArxivID: "2401.00002", Abstract: "b"}, 2},
		"different arXiv IDs":              {model.Paper{ArxivID: "2401.00001", Year: 2024}, model.Paper{ArxivID: "2401.00002", Year: 2024}, 2},
		"same year, different authors":     {model.Paper{DOI: "10.1/a", Year: 2001, Authors: by("Ann Lee")}, model.Paper{OpenAlexID: "W12345", Year: 2001, Authors: by("Bo Ray")}, 2},
		"same author, years apart":         {model.Paper{DOI: "10.1/a", Year: 2001, Authors: by("Ann Lee")}, model.Paper{OpenAlexID: "W12345", Year: 2015, Authors: by("Ann Lee")}, 2},
		"nothing to compare":               {model.Paper{DOI: "10.1/a"}, model.Paper{OpenAlexID: "W12345"}, 2},
		"preprint and published version":   {model.Paper{DOI: "10.1/a", Year: 2019, Authors: by("Ann Lee")}, model.Paper{DOI: "10.48550/arXiv.1706.00001", ArxivID: "1706.00001", Year: 2017, Authors: by("A. Lee")}, 1},
		"same year, one without authors":   {model.Paper{DOI: "10.1/a", Year: 2001, Authors: by("Ann Lee")}, model.Paper{OpenAlexID: "W12345", Year: 2001}, 1},
		"surname first, accents, initials": {model.Paper{DOI: "10.1/a", Authors: by("Müller, Jörg")}, model.Paper{OpenAlexID: "W12345", Authors: by("J. Muller")}, 1},
		"surname before initial":           {model.Paper{DOI: "10.1/a", Authors: by("Lovelace A")}, model.Paper{OpenAlexID: "W12345", Authors: by("A. Smith")}, 2},
	} {
		tc.a.Title, tc.b.Title = "Introduction", "Introduction."
		for _, lists := range []map[string][]*model.Paper{
			{"s2": {&tc.a}, "openalex": {&tc.b}},
			{"s2": {&tc.b}, "openalex": {&tc.a}},
			{"s2": {&tc.a, &tc.b}},
		} {
			if got := mergePapers(lists, AllSources, 10); len(got) != tc.want {
				t.Errorf("%s: %d papers, want %d", name, len(got), tc.want)
			}
		}
	}

	// A third source joins the right one of two papers that share a title.
	got := mergePapers(map[string][]*model.Paper{
		"s2":       {{Title: "Introduction", DOI: "10.1/a", Year: 2001, Authors: by("Ann Lee")}, {Title: "Introduction", DOI: "10.1/b", Year: 2010, Authors: by("Bo Ray")}},
		"openalex": {{Title: "Introduction", OpenAlexID: "W12345", Year: 2010, Authors: by("B. Ray"), Abstract: "Ray's abstract"}},
	}, AllSources, 10)
	if len(got) != 2 || got[0].DOI != "10.1/b" || got[0].Abstract != "Ray's abstract" || got[1].Abstract != "" || got[1].OpenAlexID != "" {
		t.Errorf("third source: %+v, %+v", got[0], got[len(got)-1])
	}

	// A record that links two entries by identifier still folds them, including
	// by a DOI that the merged record does not keep.
	got = mergePapers(map[string][]*model.Paper{
		"s2":       {{Title: "One name", DOI: "10.1/a", ArxivID: "1706.00001"}},
		"openalex": {{Title: "Another name", DOI: "10.48550/arxiv.1706.00001", ArxivID: "1706.00001"}},
		"arxiv":    {{Title: "A third name", DOI: "10.48550/arxiv.1706.00001"}},
	}, AllSources, 10)
	if len(got) != 1 {
		t.Errorf("linked records: %d papers, want 1", len(got))
	}
}

func TestPaperDetailsFetchesMissingAbstractOnce(t *testing.T) {
	fb := newFakeBackends(t)
	svc, st := newTestService(t, fb, "")
	if _, err := st.SavePaper(&model.Paper{Title: "Shared Paper", ArxivID: "2401.00001"}); err != nil {
		t.Fatal(err)
	}
	p, err := svc.PaperDetails(context.Background(), "arxiv:2401.00001", false)
	if err != nil || p.Abstract != "arxiv abstract" {
		t.Fatalf("details = %+v, %v", p, err)
	}
	// When no source has one, the lookup is not repeated.
	if _, err := st.SavePaper(&model.Paper{Title: "No abstract", S2ID: "none"}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := svc.PaperDetails(context.Background(), "s2:none", false); err != nil {
			t.Fatal(err)
		}
	}
	if n := fb.arxivCount.Load() + fb.oaCount.Load() + fb.s2Count.Load(); n != 1 {
		t.Fatalf("upstream calls = %d, want 1", n)
	}
}

func TestFetchPDFFallsBackToArxiv(t *testing.T) {
	fb := newFakeBackends(t)
	svc, st := newTestService(t, fb, "")
	files := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/arxiv/2401.00055" {
			fmt.Fprint(w, "%PDF-1.4 fake body")
			return
		}
		fmt.Fprint(w, "<html>landing page</html>")
	}))
	defer files.Close()
	svc.ArxivPDFBaseURL = files.URL + "/arxiv"
	svc.dl = newPDFClient(func(netip.Addr) bool { return true })
	if _, err := st.SavePaper(&model.Paper{Title: "Blocked", ArxivID: "2401.00055", PDFURL: files.URL + "/publisher"}); err != nil {
		t.Fatal(err)
	}
	path, p, err := svc.DownloadPDF(context.Background(), "arxiv:2401.00055", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if p.PDFURL != files.URL+"/arxiv/2401.00055" {
		t.Fatalf("pdf url = %s", p.PDFURL)
	}
	if raw, _ := os.ReadFile(path); !strings.HasPrefix(string(raw), "%PDF-") {
		t.Fatalf("content = %q", raw)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*.tmp")); len(left) != 0 {
		t.Fatalf("temp files left behind: %v", left)
	}
}

// A rate limit must be reported as one even when the deadline ends the retries.
func TestRateLimitSurvivesDeadline(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "Rate exceeded.", http.StatusTooManyRequests)
	}))
	defer srv.Close()
	svc, _ := newTestService(t, newFakeBackends(t), "")
	svc.ArxivBaseURL = srv.URL
	svc.sleepFn = func(context.Context, time.Duration) error { return context.DeadlineExceeded }
	_, err := svc.arxivSearch(context.Background(), "padding", 5, true)
	if err == nil || !strings.Contains(err.Error(), "arxiv rate limited (HTTP 429)") {
		t.Fatalf("err = %v", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("deadline not wrapped: %v", err)
	}
}

func TestCleanPDFText(t *testing.T) {
	if got := cleanPDFText("a\x00b\x03\tc\r\n\fd\xff é\u0085"); got != "ab\tc\r\n\fd é" {
		t.Fatalf("got %q", got)
	}
}

func TestPageExcerpts(t *testing.T) {
	text := "Intro paragraph about compilers.\n\nRetrieval augmented generation improves code generation by fetching evidence.\n\f\n12\n\nOn page two retrieval augmented generation reduces hallucinations in long answers, with acceptance rates reported in Table 2."
	if got := PageCount(text); got != 2 {
		t.Fatalf("PageCount = %d", got)
	}
	if got := PageCount(""); got != 0 {
		t.Fatalf("PageCount empty = %d", got)
	}
	ex := FindPageExcerpts(text, "retrieval augmented generation", 2)
	if len(ex) != 2 {
		t.Fatalf("excerpts = %+v", ex)
	}
	if ex[0].Page != 1 || !strings.Contains(ex[0].Text, "improves code generation") {
		t.Errorf("excerpt 0 = %+v", ex[0])
	}
	if ex[1].Page != 2 || !strings.Contains(ex[1].Text, "acceptance rates") {
		t.Errorf("excerpt 1 = %+v", ex[1])
	}
	if got := FindPageExcerpts(text, "zzz", 3); len(got) != 0 {
		t.Errorf("unexpected excerpts: %+v", got)
	}
	// A short paragraph should not merge with a paragraph on the next page.
	edge := "Short match here.\f\nShort match continuation on next page with retrieval augmented generation details that make it long enough to stand alone."
	ex = FindPageExcerpts(edge, "match", 1)
	if len(ex) != 1 || ex[0].Page != 1 || strings.Contains(ex[0].Text, "continuation") {
		t.Errorf("cross-page merge = %+v", ex)
	}
}

// testPDF builds a small, valid PDF with one text line per page.
func testPDF(pages ...string) []byte {
	if len(pages) == 0 {
		pages = []string{""}
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := map[int]int{}
	obj := func(n int, body string) {
		offsets[n] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", n, body)
	}
	n := len(pages)
	fontObj := 3 + 2*n
	kids := make([]string, n)
	for i := range pages {
		kids[i] = fmt.Sprintf("%d 0 R", 3+i)
	}
	obj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	obj(2, fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), n))
	for i, text := range pages {
		pageObj, contentObj := 3+i, 3+n+i
		obj(pageObj, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents %d 0 R /Resources << /Font << /F1 %d 0 R >> >> >>", contentObj, fontObj))
		stream := fmt.Sprintf("BT /F1 12 Tf 72 720 Td (%s) Tj ET", text)
		obj(contentObj, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream))
	}
	obj(fontObj, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n", fontObj+1)
	b.WriteString("0000000000 65535 f \n")
	for i := 1; i <= fontObj; i++ {
		fmt.Fprintf(&b, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", fontObj+1, xref)
	return b.Bytes()
}

func TestBuiltinPDFTextFallback(t *testing.T) {
	dir := t.TempDir()
	pdfPath := filepath.Join(dir, "in.pdf")
	if err := os.WriteFile(pdfPath, testPDF("Hello PDF Fallback", "Second page text"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Without pdftotext on PATH, extraction uses the pure-Go reader and keeps
	// page breaks for page citations.
	t.Setenv("PATH", t.TempDir())
	out := filepath.Join(dir, "out.txt")
	if err := extractPDFText(context.Background(), pdfPath, out); err != nil {
		t.Fatalf("fallback extraction: %v", err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, "Hello PDF Fallback") || !strings.Contains(text, "Second page text") || PageCount(text) != 2 {
		t.Fatalf("fallback text = %q (pages %d)", text, PageCount(text))
	}

	// A pdftotext that fails also falls back instead of losing the text.
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "pdftotext"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	out2 := filepath.Join(dir, "out2.txt")
	if err := extractPDFText(context.Background(), pdfPath, out2); err != nil {
		t.Fatalf("failed-tool fallback: %v", err)
	}
	if raw, err := os.ReadFile(out2); err != nil || !strings.Contains(string(raw), "Hello PDF Fallback") {
		t.Fatalf("fallback after tool failure = %q, %v", raw, err)
	}

	// A file that is not a valid PDF reports the built-in reader error.
	bad := filepath.Join(dir, "bad.pdf")
	if err := os.WriteFile(bad, []byte("not a pdf"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := extractPDFText(context.Background(), bad, filepath.Join(dir, "bad.txt")); err == nil || !strings.Contains(err.Error(), "built-in PDF reader failed") {
		t.Fatalf("bad PDF err = %v", err)
	}
}

func TestPDFTextHasATimeLimit(t *testing.T) {
	bin := t.TempDir()
	// The child process keeps the output open after the script is stopped.
	if err := os.WriteFile(filepath.Join(bin, "pdftotext"), []byte("#!/bin/sh\nsleep 30 &\nwait\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	defer func(d time.Duration) { pdfTextTimeout = d }(pdfTextTimeout)
	pdfTextTimeout = 100 * time.Millisecond

	start := time.Now()
	err := extractPDFText(context.Background(), "in.pdf", filepath.Join(t.TempDir(), "out.txt"))
	if err == nil || !strings.Contains(err.Error(), "did not finish within") || time.Since(start) > 10*time.Second {
		t.Fatalf("err = %v after %s", err, time.Since(start))
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := extractPDFText(ctx, "in.pdf", filepath.Join(t.TempDir(), "out.txt")); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}
