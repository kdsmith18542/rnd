package server

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/kdsmith18542/rnd/internal/cite"
	"github.com/kdsmith18542/rnd/internal/model"
)

func (a *App) handleListLibrary(w http.ResponseWriter, r *http.Request) {
	pr, ok := a.projectFromPath(w, r)
	if !ok {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q != "" {
		limit := queryIntClamped(r, "limit", 30, 100)
		items, err := a.Store.SearchLibrary(pr.ID, q, limit)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items, "query": q})
		return
	}
	items, err := a.Store.ListLibrary(pr.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (a *App) handleExportLibrary(w http.ResponseWriter, r *http.Request) {
	pr, ok := a.projectFromPath(w, r)
	if !ok {
		return
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	switch format {
	case "", "bib", "biblatex", "bibtex":
		format = "bibtex"
	case "ris":
	default:
		writeErr(w, http.StatusBadRequest, "format must be bibtex or ris")
		return
	}
	status := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("status")))
	if !validStatus(status) {
		writeErr(w, http.StatusBadRequest, "invalid status")
		return
	}
	tag := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("tag")))
	items, err := a.Store.ListLibrary(pr.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	papers := make([]*model.Paper, 0, len(items))
	for _, it := range items {
		if status != "" && it.Status != status {
			continue
		}
		if tag != "" {
			found := false
			for _, t := range it.Tags {
				if strings.EqualFold(t, tag) {
					found = true
					break
				}
			}
			if !found {
				continue
			}
		}
		papers = append(papers, it.Paper)
	}
	var out, ctype, ext string
	if format == "ris" {
		out = cite.ExportRIS(papers)
		ctype = "application/x-research-info-systems; charset=utf-8"
		ext = "ris"
	} else {
		out = cite.ExportBibTeX(papers)
		ctype = "application/x-bibtex; charset=utf-8"
		ext = "bib"
	}
	w.Header().Set("Content-Type", ctype)
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", `attachment; filename="rnd-library.`+ext+`"`)
	}
	_, _ = w.Write([]byte(out))
}

func (a *App) handleAddLibrary(w http.ResponseWriter, r *http.Request) {
	pr, ok := a.projectFromPath(w, r)
	if !ok {
		return
	}
	var body struct {
		Ref    string   `json:"ref"`
		Status string   `json:"status"`
		Tags   []string `json:"tags"`
		Note   string   `json:"note"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(body.Ref) == "" {
		writeErr(w, http.StatusBadRequest, "ref is required")
		return
	}
	status := strings.ToLower(strings.TrimSpace(body.Status))
	if !validStatus(status) {
		writeErr(w, http.StatusBadRequest, "invalid status")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	p, err := a.Research.GetPaper(ctx, body.Ref, false)
	if err != nil {
		respondErr(w, err)
		return
	}
	if err := a.Store.AddToLibrary(pr.ID, p.ID, status, strings.Join(body.Tags, ",")); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if strings.TrimSpace(body.Note) != "" {
		if _, err := a.Store.AddNote(pr.ID, p.ID, body.Note); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	item, err := a.Store.GetLibraryItem(pr.ID, p.ID)
	if err != nil {
		respondErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"item": item})
}

func (a *App) handleUpdateLibrary(w http.ResponseWriter, r *http.Request) {
	pr, ok := a.projectFromPath(w, r)
	if !ok {
		return
	}
	var body struct {
		PaperID string    `json:"paper_id"`
		Status  *string   `json:"status"`
		Tags    *[]string `json:"tags"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(body.PaperID) == "" {
		writeErr(w, http.StatusBadRequest, "paper_id is required")
		return
	}
	item, err := a.Store.GetLibraryItem(pr.ID, body.PaperID)
	if err != nil {
		respondErr(w, err)
		return
	}
	status := item.Status
	if body.Status != nil {
		s := strings.ToLower(strings.TrimSpace(*body.Status))
		if s == "" {
			s = "inbox"
		}
		if !validStatus(s) {
			writeErr(w, http.StatusBadRequest, "invalid status")
			return
		}
		status = s
	}
	tags := item.Tags
	if body.Tags != nil {
		tags = cleanStringList(*body.Tags)
	}
	if err := a.Store.SetLibraryItem(pr.ID, body.PaperID, status, strings.Join(tags, ",")); err != nil {
		respondErr(w, err)
		return
	}
	updated, err := a.Store.GetLibraryItem(pr.ID, body.PaperID)
	if err != nil {
		respondErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"item": updated})
}

func (a *App) handleRemoveLibrary(w http.ResponseWriter, r *http.Request) {
	pr, ok := a.projectFromPath(w, r)
	if !ok {
		return
	}
	paperID := strings.TrimSpace(r.URL.Query().Get("paper_id"))
	if paperID == "" {
		writeErr(w, http.StatusBadRequest, "paper_id is required")
		return
	}
	if err := a.Store.RemoveFromLibrary(pr.ID, paperID); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleAddNote(w http.ResponseWriter, r *http.Request) {
	pr, ok := a.projectFromPath(w, r)
	if !ok {
		return
	}
	var body struct {
		PaperID string `json:"paper_id"`
		Body    string `json:"body"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(body.PaperID) == "" || strings.TrimSpace(body.Body) == "" {
		writeErr(w, http.StatusBadRequest, "paper_id and body are required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	p, err := a.Research.GetPaper(ctx, body.PaperID, false)
	if err != nil {
		respondErr(w, err)
		return
	}
	if err := a.Store.AddToLibrary(pr.ID, p.ID, "", ""); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	note, err := a.Store.AddNote(pr.ID, p.ID, body.Body)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"note": note, "paper_id": p.ID})
}
