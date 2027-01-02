package research

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kdsmith18542/rnd/internal/model"
)

type crDate struct {
	DateParts [][]int `json:"date-parts"`
}

type crAuthor struct {
	Given  string `json:"given"`
	Family string `json:"family"`
	Name   string `json:"name"`
}

type crLink struct {
	URL         string `json:"URL"`
	ContentType string `json:"content-type"`
}

type crWork struct {
	DOI          string     `json:"DOI"`
	Title        []string   `json:"title"`
	Author       []crAuthor `json:"author"`
	Issued       crDate     `json:"issued"`
	Published    crDate     `json:"published"`
	Container    []string   `json:"container-title"`
	Abstract     string     `json:"abstract"`
	URL          string     `json:"URL"`
	Links        []crLink   `json:"link"`
	Subject      []string   `json:"subject"`
	IsReferenced int        `json:"is-referenced-by-count"`
	RefCount     int        `json:"reference-count"`
}

type crResponse struct {
	Status  string `json:"status"`
	Message struct {
		Items []crWork `json:"items"`
	} `json:"message"`
}

var reTags = regexp.MustCompile(`<[^>]*>`)

// stripMarkup turns JATS/HTML markup into plain text, keeping the words inside.
func stripMarkup(s string) string {
	if s == "" {
		return ""
	}
	s = reTags.ReplaceAllString(s, " ")
	return collapseSpace(html.UnescapeString(s))
}

func (d crDate) day() (int, int, int, string) {
	if len(d.DateParts) == 0 || len(d.DateParts[0]) == 0 {
		return 0, 0, 0, ""
	}
	parts := d.DateParts[0]
	year := parts[0]
	month, day := 0, 0
	if len(parts) > 1 {
		month = parts[1]
	}
	if len(parts) > 2 {
		day = parts[2]
	}
	if year <= 0 {
		return 0, 0, 0, ""
	}
	date := strconv.Itoa(year)
	if month > 0 {
		date += fmt.Sprintf("-%02d", month)
		if day > 0 {
			date += fmt.Sprintf("-%02d", day)
		}
	}
	return year, month, day, date
}

func (w *crWork) toModel() *model.Paper {
	if w == nil {
		return nil
	}
	title := ""
	if len(w.Title) > 0 {
		title = stripMarkup(w.Title[0])
	}
	doi := model.NormalizeDOI(w.DOI)
	if title == "" && doi == "" {
		return nil
	}
	out := &model.Paper{
		Title:       title,
		Abstract:    stripMarkup(w.Abstract),
		DOI:         doi,
		CitationCnt: w.IsReferenced,
		RefCount:    w.RefCount,
		URL:         strings.TrimSpace(w.URL),
		Sources:     []string{"crossref"},
	}
	if out.URL == "" && doi != "" {
		out.URL = "https://doi.org/" + doi
	}
	if y, _, _, date := w.Published.day(); y > 0 {
		out.Year, out.PubDate = y, date
	} else if y, _, _, date := w.Issued.day(); y > 0 {
		out.Year, out.PubDate = y, date
	}
	if len(w.Container) > 0 {
		out.Venue = stripMarkup(w.Container[0])
	}
	for _, a := range w.Author {
		name := collapseSpace(strings.TrimSpace(strings.Join([]string{a.Given, a.Family}, " ")))
		if name == "" {
			name = collapseSpace(a.Name)
		}
		if name != "" {
			out.Authors = append(out.Authors, model.Author{Name: name})
		}
	}
	for _, s := range w.Subject {
		if s = collapseSpace(s); s != "" {
			out.Fields = append(out.Fields, s)
		}
	}
	for _, l := range w.Links {
		u := strings.TrimSpace(l.URL)
		if u == "" {
			continue
		}
		if strings.Contains(strings.ToLower(l.ContentType), "pdf") || strings.HasSuffix(strings.ToLower(u), ".pdf") {
			out.PDFURL = u
			break
		}
	}
	out.ID = model.CanonicalID(out)
	return out
}

func (s *Service) crossrefSearch(ctx context.Context, query string, limit int, fresh bool) ([]*model.Paper, error) {
	q := url.Values{}
	q.Set("query", query)
	q.Set("rows", strconv.Itoa(limit))
	if email := strings.TrimSpace(s.cfg.Get().OpenAlexEmail); email != "" {
		q.Set("mailto", email)
	}
	u := s.CrossrefBaseURL + "/works?" + q.Encode()
	key := "crossref:search:" + sha1hex(fmt.Sprintf("%s|%d", strings.ToLower(strings.Join(strings.Fields(query), " ")), limit))
	raw, err := s.getCached(ctx, "crossref", u, nil, key, 24*time.Hour, fresh)
	if err != nil {
		return nil, err
	}
	var resp crResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("crossref: decode search response: %w", err)
	}
	out := make([]*model.Paper, 0, len(resp.Message.Items))
	for i := range resp.Message.Items {
		if p := resp.Message.Items[i].toModel(); p != nil && p.Title != "" {
			out = append(out, p)
		}
	}
	return out, nil
}
