package server

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/kdsmith18542/rnd/internal/research"
)

// ---- Research ----

func (a *App) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeErr(w, http.StatusBadRequest, "query parameter q is required")
		return
	}
	var sources []string
	if s := strings.TrimSpace(r.URL.Query().Get("sources")); s != "" {
		sources = strings.Split(s, ",")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	res, err := a.Research.Search(ctx, q, research.SearchOptions{
		Sources: sources,
		Limit:   queryInt(r, "limit", 10),
		Fresh:   queryBool(r, "fresh"),
	})
	if err != nil {
		respondErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (a *App) handlePaper(w http.ResponseWriter, r *http.Request) {
	ref := strings.TrimSpace(r.URL.Query().Get("ref"))
	if ref == "" {
		writeErr(w, http.StatusBadRequest, "query parameter ref is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	p, err := a.Research.PaperDetails(ctx, ref, queryBool(r, "fresh"))
	if err != nil {
		respondErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"paper": p})
}

func (a *App) handleRelated(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ref := strings.TrimSpace(r.URL.Query().Get("ref"))
		if ref == "" {
			writeErr(w, http.StatusBadRequest, "query parameter ref is required")
			return
		}
		limit := queryInt(r, "limit", 20)
		offset := queryInt(r, "offset", 0)
		fresh := queryBool(r, "fresh")
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		var res *research.RelatedResult
		var err error
		if kind == "citations" {
			res, err = a.Research.Citations(ctx, ref, limit, offset, fresh)
		} else {
			res, err = a.Research.References(ctx, ref, limit, offset, fresh)
		}
		if err != nil {
			respondErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}
}

func (a *App) handleRecommend(w http.ResponseWriter, r *http.Request) {
	ref := strings.TrimSpace(r.URL.Query().Get("ref"))
	if ref == "" {
		writeErr(w, http.StatusBadRequest, "query parameter ref is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	res, err := a.Research.Recommend(ctx, ref, queryInt(r, "limit", 10), queryBool(r, "fresh"))
	if err != nil {
		respondErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (a *App) handleFulltext(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Ref      string `json:"ref"`
		Fresh    bool   `json:"fresh"`
		MaxChars int    `json:"max_chars"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(body.Ref) == "" {
		writeErr(w, http.StatusBadRequest, "ref is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 180*time.Second)
	defer cancel()
	ft, err := a.Research.FullText(ctx, body.Ref, body.Fresh)
	if err != nil {
		respondErr(w, err)
		return
	}
	max := body.MaxChars
	if max <= 0 {
		max = 20000
	}
	if max > 60000 {
		max = 60000
	}
	text := research.TruncateText(ft.Text, max)
	writeJSON(w, http.StatusOK, map[string]any{
		"paper_id":  ft.PaperID,
		"title":     ft.Title,
		"pdf_url":   ft.PDFURL,
		"pdf_path":  ft.PDFPath,
		"text":      text,
		"chars":     ft.Chars,
		"pages":     ft.Pages,
		"truncated": ft.Chars > max,
	})
}
