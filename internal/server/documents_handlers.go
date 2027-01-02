package server

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/kdsmith18542/rnd/internal/cite"
	"github.com/kdsmith18542/rnd/internal/export"
	"github.com/kdsmith18542/rnd/internal/store"
)

// ---- Documents ----

func (a *App) handleListDocuments(w http.ResponseWriter, r *http.Request) {
	pr, ok := a.projectFromPath(w, r)
	if !ok {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q != "" {
		limit := queryIntClamped(r, "limit", 20, 50)
		docs, err := a.Store.SearchDocuments(pr.ID, q, limit)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"documents": docs, "query": q})
		return
	}
	docs, err := a.Store.ListDocuments(pr.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"documents": docs})
}

func (a *App) handleGetDocument(w http.ResponseWriter, r *http.Request) {
	doc, err := a.Store.GetDocument(r.PathValue("id"))
	if err != nil {
		respondErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"document": doc})
}

func (a *App) handleUpdateDocument(w http.ResponseWriter, r *http.Request) {
	doc, err := a.Store.GetDocument(r.PathValue("id"))
	if err != nil {
		respondErr(w, err)
		return
	}
	var body struct {
		Title   *string `json:"title"`
		Kind    *string `json:"kind"`
		Content *string `json:"content"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Title != nil {
		title := strings.TrimSpace(*body.Title)
		if title == "" {
			writeErr(w, http.StatusBadRequest, "title must not be empty")
			return
		}
		doc.Title = title
	}
	if body.Kind != nil {
		kind, ok := store.ParseDocKind(*body.Kind)
		if !ok {
			writeErr(w, http.StatusBadRequest, "invalid kind (valid: research_paper, design_doc, plan, literature_review, memo)")
			return
		}
		doc.Kind = kind
	}
	if body.Content != nil {
		doc.Content = *body.Content
	}
	if err := a.Store.SaveDocument(doc); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"document": doc})
}

func (a *App) handleCheckCitations(w http.ResponseWriter, r *http.Request) {
	doc, err := a.Store.GetDocument(r.PathValue("id"))
	if err != nil {
		respondErr(w, err)
		return
	}
	report, err := cite.CheckDocument(a.Store, doc)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"document_id": doc.ID, "citations": report})
}

func (a *App) handleGetBibliography(w http.ResponseWriter, r *http.Request) {
	doc, err := a.Store.GetDocument(r.PathValue("id"))
	if err != nil {
		respondErr(w, err)
		return
	}
	bib, err := cite.BuildBibliography(a.Store, doc)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"document_id": doc.ID, "bibliography": bib, "markdown": bib.Markdown()})
}

func (a *App) handleInsertBibliography(w http.ResponseWriter, r *http.Request) {
	doc, err := a.Store.GetDocument(r.PathValue("id"))
	if err != nil {
		respondErr(w, err)
		return
	}
	bib, err := cite.BuildBibliography(a.Store, doc)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(bib.Entries) == 0 {
		writeErr(w, http.StatusBadRequest, "no cited papers could be resolved; nothing was inserted")
		return
	}
	content := cite.InsertBibliography(doc.Content, bib)
	if content != doc.Content {
		doc.Content = content
		if err := a.Store.SaveDocument(doc); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"document": doc, "bibliography": bib, "markdown": bib.Markdown()})
}

func (a *App) handleDeleteDocument(w http.ResponseWriter, r *http.Request) {
	if err := a.Store.DeleteDocument(r.PathValue("id")); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleListDocumentVersions(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := a.Store.GetDocument(id); err != nil {
		respondErr(w, err)
		return
	}
	versions, err := a.Store.ListDocumentVersions(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"versions": versions})
}

func versionFromPath(w http.ResponseWriter, r *http.Request) (int, bool) {
	n, err := strconv.Atoi(r.PathValue("version"))
	if err != nil || n < 1 {
		writeErr(w, http.StatusBadRequest, "version must be a positive integer")
		return 0, false
	}
	return n, true
}

func (a *App) handleGetDocumentVersion(w http.ResponseWriter, r *http.Request) {
	n, ok := versionFromPath(w, r)
	if !ok {
		return
	}
	v, err := a.Store.GetDocumentVersion(r.PathValue("id"), n)
	if err != nil {
		respondErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"version": v})
}

func (a *App) handleRestoreDocumentVersion(w http.ResponseWriter, r *http.Request) {
	n, ok := versionFromPath(w, r)
	if !ok {
		return
	}
	doc, err := a.Store.RestoreDocumentVersion(r.PathValue("id"), n)
	if err != nil {
		respondErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"document": doc})
}

func (a *App) handleExportDocument(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Overwrite bool `json:"overwrite"`
	}
	if r.ContentLength != 0 {
		if err := decodeBody(r, &body); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	doc, err := a.Store.GetDocument(r.PathValue("id"))
	if err != nil {
		respondErr(w, err)
		return
	}
	pr, err := a.Store.GetProject(doc.ProjectID)
	if err != nil {
		respondErr(w, err)
		return
	}
	st, err := os.Stat(pr.Path)
	if err != nil || !st.IsDir() {
		writeErr(w, http.StatusBadRequest, "project folder no longer exists on disk: "+pr.Path)
		return
	}
	dest, err := export.ToProject(a.Store, pr, doc, body.Overwrite)
	var changed *export.ChangedError
	var badPath *export.PathError
	switch {
	case errors.As(err, &changed):
		writeErr(w, http.StatusConflict, err.Error())
		return
	case errors.As(err, &badPath):
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": dest, "bytes": len(doc.Content)})
}

func (a *App) handleDownloadDocument(w http.ResponseWriter, r *http.Request) {
	doc, err := a.Store.GetDocument(r.PathValue("id"))
	if err != nil {
		respondErr(w, err)
		return
	}
	name := export.FileName(doc)
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	_, _ = w.Write([]byte(doc.Content))
}
