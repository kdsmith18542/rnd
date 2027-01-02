package research

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kdsmith18542/rnd/internal/model"
)

type hfPaper struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Summary     string   `json:"summary"`
	AISummary   string   `json:"ai_summary"`
	AIKeywords  []string `json:"ai_keywords"`
	PublishedAt string   `json:"publishedAt"`
	ProjectPage string   `json:"projectPage"`
	GitHubRepo  string   `json:"githubRepo"`
	Upvotes     int      `json:"upvotes"`
	Authors     []struct {
		Name string `json:"name"`
	} `json:"authors"`
}

var (
	reHFNewArxiv = regexp.MustCompile(`^\d{4}\.\d{4,5}(?:v\d+)?$`)
	reHFOldArxiv = regexp.MustCompile(`^[a-z][a-z-]*(?:\.[A-Z]{2})?/\d{7}(?:v\d+)?$`)
)

func looksLikeArxivID(id string) bool {
	return reHFNewArxiv.MatchString(id) || reHFOldArxiv.MatchString(id)
}

func (p *hfPaper) toModel() *model.Paper {
	if p == nil {
		return nil
	}
	id := strings.TrimSpace(p.ID)
	title := collapseSpace(p.Title)
	if title == "" {
		return nil
	}
	out := &model.Paper{
		Title:    title,
		Abstract: collapseSpace(p.Summary),
		TLDR:     collapseSpace(p.AISummary),
		URL:      strings.TrimSpace(p.ProjectPage),
		Sources:  []string{"huggingface"},
	}
	if id != "" {
		if looksLikeArxivID(id) {
			out.ArxivID = model.NormalizeArxivID(id)
			out.PDFURL = "https://arxiv.org/pdf/" + out.ArxivID
		}
		if out.URL == "" {
			out.URL = "https://huggingface.co/papers/" + url.PathEscape(id)
		}
	}
	if out.URL == "" && strings.TrimSpace(p.GitHubRepo) != "" {
		out.URL = strings.TrimSpace(p.GitHubRepo)
	}
	if len(p.PublishedAt) >= 10 {
		out.PubDate = p.PublishedAt[:10]
		if y, err := strconv.Atoi(p.PublishedAt[:4]); err == nil {
			out.Year = y
		}
	}
	for _, a := range p.Authors {
		if name := collapseSpace(a.Name); name != "" {
			out.Authors = append(out.Authors, model.Author{Name: name})
		}
	}
	for _, kw := range p.AIKeywords {
		if kw = collapseSpace(kw); kw != "" {
			out.Fields = append(out.Fields, kw)
		}
	}
	out.ID = model.CanonicalID(out)
	return out
}

func (s *Service) huggingfaceSearch(ctx context.Context, query string, limit int, fresh bool) ([]*model.Paper, error) {
	q := url.Values{}
	q.Set("search", query)
	q.Set("limit", strconv.Itoa(limit))
	u := s.HuggingFaceBaseURL + "/papers?" + q.Encode()
	key := "huggingface:search:" + sha1hex(fmt.Sprintf("%s|%d", strings.ToLower(strings.Join(strings.Fields(query), " ")), limit))
	raw, err := s.getCached(ctx, "huggingface", u, nil, key, 24*time.Hour, fresh)
	if err != nil {
		return nil, err
	}
	var items []hfPaper
	if err := json.Unmarshal(raw, &items); err != nil {
		// Some error responses are objects rather than arrays.
		var obj struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &obj) == nil && obj.Error != "" {
			return nil, fmt.Errorf("huggingface: %s", obj.Error)
		}
		return nil, fmt.Errorf("huggingface: decode search response: %w", err)
	}
	out := make([]*model.Paper, 0, len(items))
	for i := range items {
		if p := items[i].toModel(); p != nil {
			out = append(out, p)
		}
	}
	return out, nil
}
