package research

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/kdsmith18542/rnd/internal/model"
)

type flexString string

func (s *flexString) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		*s = ""
		return nil
	}
	if b[0] == '"' {
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*s = flexString(v)
		return nil
	}
	// DBLP sometimes returns year numbers as JSON numbers.
	var n json.Number
	if err := json.Unmarshal(b, &n); err == nil {
		*s = flexString(n.String())
		return nil
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*s = flexString(fmt.Sprint(v))
	return nil
}

type flexStrings []string

func (s *flexStrings) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		*s = nil
		return nil
	}
	if b[0] == '[' {
		var raw []json.RawMessage
		if err := json.Unmarshal(b, &raw); err != nil {
			return err
		}
		out := make([]string, 0, len(raw))
		for _, item := range raw {
			var str string
			if err := json.Unmarshal(item, &str); err == nil {
				if str != "" {
					out = append(out, str)
				}
				continue
			}
			var obj struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal(item, &obj); err == nil && obj.Text != "" {
				out = append(out, obj.Text)
			}
		}
		*s = out
		return nil
	}
	if b[0] == '{' {
		var obj struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal(b, &obj); err != nil {
			return err
		}
		if obj.Text != "" {
			*s = flexStrings{obj.Text}
		}
		return nil
	}
	var str string
	if err := json.Unmarshal(b, &str); err != nil {
		return err
	}
	if str != "" {
		*s = flexStrings{str}
	}
	return nil
}

type dblpAuthors []string

func (a *dblpAuthors) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		*a = nil
		return nil
	}
	if b[0] == '{' {
		var wrap struct {
			Author json.RawMessage `json:"author"`
		}
		if err := json.Unmarshal(b, &wrap); err == nil && len(wrap.Author) > 0 {
			var list flexStrings
			if err := json.Unmarshal(wrap.Author, &list); err != nil {
				return err
			}
			*a = dblpAuthors(list)
			return nil
		}
	}
	var list flexStrings
	if err := json.Unmarshal(b, &list); err != nil {
		return err
	}
	*a = dblpAuthors(list)
	return nil
}

type dblpInfo struct {
	Title   string      `json:"title"`
	Authors dblpAuthors `json:"authors"`
	Venue   flexString  `json:"venue"`
	Year    flexString  `json:"year"`
	DOI     string      `json:"doi"`
	EE      flexStrings `json:"ee"`
	URL     string      `json:"url"`
}

type dblpHit struct {
	Info dblpInfo `json:"info"`
}

type dblpResponse struct {
	Result struct {
		Hits struct {
			Hit []dblpHit `json:"hit"`
		} `json:"hits"`
	} `json:"result"`
}

func (h *dblpHit) toModel() *model.Paper {
	if h == nil {
		return nil
	}
	w := h.Info
	title := collapseSpace(w.Title)
	// DBLP ends titles with a period by convention.
	title = strings.TrimSpace(strings.TrimSuffix(title, "."))
	if title == "" {
		return nil
	}
	out := &model.Paper{
		Title:   title,
		Venue:   collapseSpace(string(w.Venue)),
		DOI:     model.NormalizeDOI(w.DOI),
		Sources: []string{"dblp"},
	}
	if y, err := strconv.Atoi(strings.TrimSpace(string(w.Year))); err == nil && y > 0 {
		out.Year = y
	}
	for _, name := range w.Authors {
		if name = collapseSpace(name); name != "" {
			out.Authors = append(out.Authors, model.Author{Name: name})
		}
	}
	for _, ee := range w.EE {
		u := strings.TrimSpace(ee)
		if u == "" {
			continue
		}
		if out.URL == "" {
			out.URL = u
		}
		low := strings.ToLower(u)
		if out.PDFURL == "" && (strings.HasSuffix(low, ".pdf") || strings.Contains(low, "/pdf/")) {
			out.PDFURL = u
		}
	}
	if out.URL == "" {
		out.URL = strings.TrimSpace(w.URL)
	}
	if out.URL == "" && out.DOI != "" {
		out.URL = "https://doi.org/" + out.DOI
	}
	out.ID = model.CanonicalID(out)
	return out
}

func (s *Service) dblpSearch(ctx context.Context, query string, limit int, fresh bool) ([]*model.Paper, error) {
	q := url.Values{}
	q.Set("q", query)
	q.Set("format", "json")
	q.Set("h", strconv.Itoa(limit))
	u := s.DBLPBaseURL + "/search/publ/api?" + q.Encode()
	key := "dblp:search:" + sha1hex(fmt.Sprintf("%s|%d", strings.ToLower(strings.Join(strings.Fields(query), " ")), limit))
	raw, err := s.getCached(ctx, "dblp", u, map[string]string{"Accept": "application/json"}, key, 24*time.Hour, fresh)
	if err != nil {
		return nil, err
	}
	var resp dblpResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("dblp: decode search response: %w", err)
	}
	out := make([]*model.Paper, 0, len(resp.Result.Hits.Hit))
	for i := range resp.Result.Hits.Hit {
		if p := resp.Result.Hits.Hit[i].toModel(); p != nil {
			out = append(out, p)
		}
	}
	return out, nil
}
