// Package research implements free scholarly sources (Semantic Scholar,
// OpenAlex, arXiv, Crossref, PubMed/Europe PMC, DBLP and Hugging Face) behind
// a normalised, cached and rate-limited service.
package research

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kdsmith18542/rnd/internal/config"
	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/store"
	"github.com/kdsmith18542/rnd/internal/version"
)

const (
	DefaultS2BaseURL          = "https://api.semanticscholar.org/graph/v1"
	DefaultS2RecBaseURL       = "https://api.semanticscholar.org/recommendations/v1"
	DefaultOpenAlexBaseURL    = "https://api.openalex.org"
	DefaultArxivBaseURL       = "https://export.arxiv.org/api"
	DefaultArxivPDFBaseURL    = "https://arxiv.org/pdf"
	DefaultCrossrefBaseURL    = "https://api.crossref.org"
	DefaultPubmedBaseURL      = "https://www.ebi.ac.uk/europepmc/webservices/rest"
	DefaultDBLPBaseURL        = "https://dblp.org"
	DefaultHuggingFaceBaseURL = "https://huggingface.co/api"
)

var userAgent = "rnd/" + version.Version + " (research workbench; https://github.com/kdsmith18542/rnd)"

var (
	ErrNotFound    = errors.New("not found")
	ErrUnsupported = errors.New("unsupported")
)

// AllSources is the default source order.
var AllSources = []string{"s2", "openalex", "arxiv", "crossref", "pubmed", "dblp", "huggingface"}

// Service is the shared research layer used by the CLI, MCP server, GUI API
// and the built-in agent.
type Service struct {
	cfg   *config.Manager
	store *store.Store

	// Base URLs are fields so tests can point them at httptest servers.
	S2BaseURL          string
	S2RecBaseURL       string
	OpenAlexBaseURL    string
	ArxivBaseURL       string
	ArxivPDFBaseURL    string
	CrossrefBaseURL    string
	PubmedBaseURL      string
	DBLPBaseURL        string
	HuggingFaceBaseURL string

	client  *http.Client
	dl      *http.Client
	sleepFn func(ctx context.Context, d time.Duration) error

	// DisableRateLimit turns off per-source pacing (used by tests with fake backends).
	DisableRateLimit bool
}

func New(cfg *config.Manager, st *store.Store) *Service {
	return &Service{
		cfg:                cfg,
		store:              st,
		S2BaseURL:          DefaultS2BaseURL,
		S2RecBaseURL:       DefaultS2RecBaseURL,
		OpenAlexBaseURL:    DefaultOpenAlexBaseURL,
		ArxivBaseURL:       DefaultArxivBaseURL,
		ArxivPDFBaseURL:    DefaultArxivPDFBaseURL,
		CrossrefBaseURL:    DefaultCrossrefBaseURL,
		PubmedBaseURL:      DefaultPubmedBaseURL,
		DBLPBaseURL:        DefaultDBLPBaseURL,
		HuggingFaceBaseURL: DefaultHuggingFaceBaseURL,
		client:             &http.Client{Timeout: 45 * time.Second},
		dl:                 newPDFClient(isPublicAddr),
		sleepFn:            sleepCtx,
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func sha1hex(s string) string {
	h := sha1.Sum([]byte(s))
	return hex.EncodeToString(h[:])
}

// waitLimit paces requests per upstream source. Slots are reserved in SQLite
// so repeated CLI invocations (separate processes) share one spacing instead
// of each starting with a fresh burst. With a Semantic Scholar key requests
// are spaced at 1/s; arXiv at one per 3 s; OpenAlex at 10/s.
func (s *Service) waitLimit(ctx context.Context, source string) error {
	if s.DisableRateLimit {
		return nil
	}
	c := s.cfg.Get()
	var key string
	var interval time.Duration
	switch source {
	case "s2":
		if c.S2APIKey != "" {
			key, interval = "s2:key", 1*time.Second
		} else {
			key, interval = "s2:nokey", 1*time.Second
		}
	case "arxiv":
		key, interval = "arxiv", 3*time.Second
	case "openalex":
		key, interval = "openalex", 100*time.Millisecond
	case "crossref":
		key, interval = "crossref", 500*time.Millisecond
	case "pubmed":
		key, interval = "pubmed", 250*time.Millisecond
	case "dblp":
		key, interval = "dblp", 1*time.Second
	case "huggingface":
		key, interval = "huggingface", 500*time.Millisecond
	default:
		return nil
	}
	wait := s.store.ReserveRateSlot(key, interval)
	if wait > 0 {
		return s.sleepFn(ctx, wait)
	}
	return nil
}

// HTTPError is a non-200 response from an upstream source.
type HTTPError struct {
	Source     string
	StatusCode int
	Body       string
	RetryAfter time.Duration
	URL        string
}

func (e *HTTPError) Error() string {
	if e.Source == "s2" && e.StatusCode == 429 {
		return "s2 rate limited (HTTP 429): the shared unauthenticated pool is exhausted. Add a free Semantic Scholar API key in Settings (1 req/s) — https://www.semanticscholar.org/product/api"
	}
	if e.Source == "openalex" && e.StatusCode == 429 {
		return "openalex rate limited (HTTP 429): the daily budget or request rate is used up. Without an API key the budget is very small; add a free OpenAlex API key in Settings — https://openalex.org/settings/api"
	}
	if e.Source == "arxiv" && e.StatusCode == 429 {
		return "arxiv rate limited (HTTP 429): arXiv is refusing requests from this address for now. Wait a few minutes, or search other sources"
	}
	if e.Source == "crossref" && e.StatusCode == 429 {
		return "crossref rate limited (HTTP 429): wait a moment, or search other sources"
	}
	if e.Source == "pubmed" && e.StatusCode == 429 {
		return "pubmed (Europe PMC) rate limited (HTTP 429): wait a moment, or search other sources"
	}
	if e.Source == "dblp" && e.StatusCode == 429 {
		return "dblp rate limited (HTTP 429): DBLP allows about one request per second; wait a moment, or search other sources"
	}
	if e.Source == "huggingface" && e.StatusCode == 429 {
		return "huggingface rate limited (HTTP 429): wait a moment, or search other sources"
	}
	msg := extractErrorMessage(e.Body)
	base := fmt.Sprintf("%s: HTTP %d", e.Source, e.StatusCode)
	if msg != "" {
		base += " (" + msg + ")"
	}
	return base
}

func extractErrorMessage(body string) string {
	b := strings.TrimSpace(body)
	if b == "" {
		return ""
	}
	var m map[string]any
	if json.Unmarshal([]byte(b), &m) == nil {
		if s, ok := m["message"].(string); ok && s != "" {
			return truncate(s, 220)
		}
		if s, ok := m["error"].(string); ok && s != "" {
			return truncate(s, 220)
		}
		if e, ok := m["error"].(map[string]any); ok {
			if s, ok := e["message"].(string); ok && s != "" {
				return truncate(s, 220)
			}
		}
		if s, ok := m["detail"].(string); ok && s != "" {
			return truncate(s, 220)
		}
	}
	return truncate(strings.Join(strings.Fields(b), " "), 220)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}

func retryableStatus(code int) bool {
	return code == 429 || code == 500 || code == 502 || code == 503 || code == 504
}

func parseRetryAfter(h string) time.Duration {
	h = strings.TrimSpace(h)
	if h == "" {
		return 0
	}
	if secs, err := strconv.Atoi(h); err == nil {
		if secs < 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(h); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

// gaveUp reports why a request was abandoned when its context ended. The last
// upstream failure (a rate limit, say) is what the user can act on, so it leads.
func gaveUp(source string, ctxErr, lastErr error) error {
	if lastErr != nil {
		return fmt.Errorf("%w (gave up retrying: %w)", lastErr, ctxErr)
	}
	if errors.Is(ctxErr, context.DeadlineExceeded) {
		return fmt.Errorf("%s: no answer in time: %w", source, ctxErr)
	}
	return ctxErr
}

// doRequest performs a GET with rate limiting and retries on transient errors.
func (s *Service) doRequest(ctx context.Context, source, rawurl string, headers map[string]string) ([]byte, error) {
	c := s.cfg.Get()
	attempts := 3
	baseDelay := 1500 * time.Millisecond
	if source == "s2" && c.S2APIKey == "" {
		// Unauthenticated S2 shares a global pool and is usually 429. Make one
		// quick attempt so merged searches fail over to the other sources at once.
		attempts = 1
	}
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			delay := baseDelay
			var he *HTTPError
			if errors.As(lastErr, &he) && he.RetryAfter > 0 {
				delay = he.RetryAfter
			}
			if delay > 8*time.Second {
				delay = 8 * time.Second
			}
			if err := s.sleepFn(ctx, delay); err != nil {
				return nil, gaveUp(source, err, lastErr)
			}
			baseDelay *= 2
		}
		if err := s.waitLimit(ctx, source); err != nil {
			return nil, gaveUp(source, err, lastErr)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawurl, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", userAgent)
		req.Header.Set("Accept", "application/json")
		for k, v := range headers {
			if v != "" {
				req.Header.Set(k, v)
			}
		}
		resp, err := s.client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, gaveUp(source, ctx.Err(), lastErr)
			}
			lastErr = fmt.Errorf("%s: %w", source, err)
			continue
		}
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, 24<<20))
		resp.Body.Close()
		if rerr != nil {
			lastErr = fmt.Errorf("%s: read response: %w", source, rerr)
			continue
		}
		if resp.StatusCode == http.StatusOK {
			return body, nil
		}
		he := &HTTPError{
			Source:     source,
			StatusCode: resp.StatusCode,
			Body:       string(body),
			RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After")),
			URL:        rawurl,
		}
		lastErr = he
		if !retryableStatus(resp.StatusCode) {
			return nil, he
		}
		if he.RetryAfter > 30*time.Second {
			return nil, he // e.g. a spent daily quota: retrying in a few seconds is pointless
		}
	}
	return nil, lastErr
}

// getCached returns bytes from the SQLite cache, or fetches and caches them.
func (s *Service) getCached(ctx context.Context, source, rawurl string, headers map[string]string, cacheKey string, ttl time.Duration, fresh bool) ([]byte, error) {
	if !fresh && cacheKey != "" {
		if raw, ok := s.store.CacheGet(cacheKey); ok {
			return []byte(raw), nil
		}
	}
	body, err := s.doRequest(ctx, source, rawurl, headers)
	if err != nil {
		return nil, err
	}
	if cacheKey != "" && len(body) < 8<<20 {
		_ = s.store.CacheSet(cacheKey, string(body), ttl)
	}
	return body, nil
}

func (s *Service) s2Headers() map[string]string {
	c := s.cfg.Get()
	if c.S2APIKey != "" {
		return map[string]string{"x-api-key": c.S2APIKey}
	}
	return nil
}

func anyToString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	case json.Number:
		return t.String()
	case bool:
		return strconv.FormatBool(t)
	case nil:
		return ""
	default:
		return fmt.Sprint(v)
	}
}

func derefInt(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// saveAllPapers stores papers and stabilises their IDs in place.
func (s *Service) saveAllPapers(papers []*model.Paper) {
	for _, p := range papers {
		if p == nil {
			continue
		}
		if _, err := s.store.SavePaper(p); err != nil {
			// Storage failure should not break live research results.
			continue
		}
	}
}
