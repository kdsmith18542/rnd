package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/kdsmith18542/rnd/internal/cite"
	"github.com/kdsmith18542/rnd/internal/config"
	"github.com/kdsmith18542/rnd/internal/export"
	"github.com/kdsmith18542/rnd/internal/github"
	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/research"
	"github.com/kdsmith18542/rnd/internal/store"
	"github.com/kdsmith18542/rnd/internal/version"
)

func (a *App) registerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/health", a.handleHealth)
	mux.HandleFunc("POST "+redeemPath, a.handleRedeem)
	mux.HandleFunc("GET /api/config", a.handleGetConfig)
	mux.HandleFunc("PUT /api/config", a.handlePutConfig)
	mux.HandleFunc("GET /api/providers", a.handleProviders)
	mux.HandleFunc("GET /api/models", a.handleModels)
	mux.HandleFunc("GET /api/usage", a.handleUsage)

	mux.HandleFunc("GET /api/projects", a.handleListProjects)
	mux.HandleFunc("POST /api/projects", a.handleCreateProject)
	mux.HandleFunc("PATCH /api/projects/{id}", a.handleUpdateProject)
	mux.HandleFunc("DELETE /api/projects/{id}", a.handleDeleteProject)
	mux.HandleFunc("GET /api/projects/{id}/git", a.handleProjectGit)

	mux.HandleFunc("GET /api/research/search", a.handleSearch)
	mux.HandleFunc("GET /api/research/paper", a.handlePaper)
	mux.HandleFunc("GET /api/research/citations", a.handleRelated("citations"))
	mux.HandleFunc("GET /api/research/references", a.handleRelated("references"))
	mux.HandleFunc("GET /api/research/recommend", a.handleRecommend)
	mux.HandleFunc("POST /api/research/fulltext", a.handleFulltext)

	mux.HandleFunc("GET /api/projects/{id}/library", a.handleListLibrary)
	mux.HandleFunc("GET /api/projects/{id}/library/export", a.handleExportLibrary)
	mux.HandleFunc("POST /api/projects/{id}/library", a.handleAddLibrary)
	mux.HandleFunc("PATCH /api/projects/{id}/library", a.handleUpdateLibrary)
	mux.HandleFunc("DELETE /api/projects/{id}/library", a.handleRemoveLibrary)
	mux.HandleFunc("POST /api/projects/{id}/library/notes", a.handleAddNote)

	mux.HandleFunc("GET /api/projects/{id}/documents", a.handleListDocuments)
	mux.HandleFunc("GET /api/documents/{id}", a.handleGetDocument)
	mux.HandleFunc("PATCH /api/documents/{id}", a.handleUpdateDocument)
	mux.HandleFunc("DELETE /api/documents/{id}", a.handleDeleteDocument)
	mux.HandleFunc("GET /api/documents/{id}/versions", a.handleListDocumentVersions)
	mux.HandleFunc("GET /api/documents/{id}/versions/{version}", a.handleGetDocumentVersion)
	mux.HandleFunc("POST /api/documents/{id}/versions/{version}/restore", a.handleRestoreDocumentVersion)
	mux.HandleFunc("POST /api/documents/{id}/export", a.handleExportDocument)
	mux.HandleFunc("GET /api/documents/{id}/download", a.handleDownloadDocument)
	mux.HandleFunc("GET /api/documents/{id}/citations", a.handleCheckCitations)

	mux.HandleFunc("GET /api/projects/{id}/sessions", a.handleListSessions)
	mux.HandleFunc("POST /api/projects/{id}/sessions", a.handleCreateSession)
	mux.HandleFunc("GET /api/sessions/{id}", a.handleGetSession)
	mux.HandleFunc("PATCH /api/sessions/{id}", a.handlePatchSession)
	mux.HandleFunc("DELETE /api/sessions/{id}", a.handleDeleteSession)
	mux.HandleFunc("POST /api/sessions/{id}/prompt", a.handlePrompt)
	mux.HandleFunc("POST /api/sessions/{id}/interrupt", a.handleInterrupt)

	mux.HandleFunc("GET /api/events", a.handleEvents)
}

func queryInt(r *http.Request, key string, def int) int {
	v := strings.TrimSpace(r.URL.Query().Get(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

// queryIntClamped parses an integer query parameter, defaults it, and clamps
// the result to [1, max].
func queryIntClamped(r *http.Request, key string, def, max int) int {
	n := queryInt(r, key, def)
	if n < 1 {
		n = 1
	}
	if n > max {
		n = max
	}
	return n
}

func queryBool(r *http.Request, key string) bool {
	v := strings.ToLower(strings.TrimSpace(r.URL.Query().Get(key)))
	return v == "1" || v == "true" || v == "yes"
}

// ---- Health / config ----

func (a *App) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": "rnd", "version": version.Version})
}

type publicConfig struct {
	S2KeySet          bool     `json:"semantic_scholar_api_key_set"`
	S2KeyHint         string   `json:"semantic_scholar_api_key_hint,omitempty"`
	OpenAlexKeySet    bool     `json:"openalex_api_key_set"`
	OpenAlexKeyHint   string   `json:"openalex_api_key_hint,omitempty"`
	OpenAlexEmail     string   `json:"openalex_email"`
	OpenCodeKeySet    bool     `json:"opencode_api_key_set"`
	OpenCodeKeyHint   string   `json:"opencode_api_key_hint,omitempty"`
	OpenCodeBaseURL   string   `json:"opencode_base_url"`
	OpenRouterKeySet  bool     `json:"openrouter_api_key_set"`
	OpenRouterKeyHint string   `json:"openrouter_api_key_hint,omitempty"`
	OpenRouterBaseURL string   `json:"openrouter_base_url"`
	MimoKeySet        bool     `json:"mimo_api_key_set"`
	MimoKeyHint       string   `json:"mimo_api_key_hint,omitempty"`
	MimoBaseURL       string   `json:"mimo_base_url"`
	MimoModels        []string `json:"mimo_models,omitempty"`
	DefaultModel      string   `json:"default_model,omitempty"`
	ConfigPath        string   `json:"config_path"`
	DataDir           string   `json:"data_dir"`
	EnableMock        bool     `json:"enable_mock"`
}

func (a *App) publicConfig() publicConfig {
	c := a.Cfg.Get()
	return publicConfig{
		S2KeySet:          c.S2APIKey != "",
		S2KeyHint:         config.MaskSecret(c.S2APIKey),
		OpenAlexKeySet:    c.OpenAlexAPIKey != "",
		OpenAlexKeyHint:   config.MaskSecret(c.OpenAlexAPIKey),
		OpenAlexEmail:     c.OpenAlexEmail,
		OpenCodeKeySet:    c.OpenCodeAPIKey != "",
		OpenCodeKeyHint:   config.MaskSecret(c.OpenCodeAPIKey),
		OpenCodeBaseURL:   c.OpenCodeBaseURL,
		OpenRouterKeySet:  c.OpenRouterAPIKey != "",
		OpenRouterKeyHint: config.MaskSecret(c.OpenRouterAPIKey),
		OpenRouterBaseURL: c.OpenRouterBaseURL,
		MimoKeySet:        c.MimoAPIKey != "",
		MimoKeyHint:       config.MaskSecret(c.MimoAPIKey),
		MimoBaseURL:       c.MimoBaseURL,
		MimoModels:        c.MimoModels,
		DefaultModel:      c.DefaultModel,
		ConfigPath:        a.Cfg.ConfigPath(),
		DataDir:           a.Cfg.DataDir(),
		EnableMock:        c.EnableMock,
	}
}

func (a *App) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.publicConfig())
}

func cleanStringList(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func (a *App) handlePutConfig(w http.ResponseWriter, r *http.Request) {
	var u struct {
		S2APIKey          *string   `json:"semantic_scholar_api_key"`
		OpenAlexAPIKey    *string   `json:"openalex_api_key"`
		OpenAlexEmail     *string   `json:"openalex_email"`
		OpenCodeAPIKey    *string   `json:"opencode_api_key"`
		OpenRouterAPIKey  *string   `json:"openrouter_api_key"`
		MimoAPIKey        *string   `json:"mimo_api_key"`
		MimoBaseURL       *string   `json:"mimo_base_url"`
		MimoModels        *[]string `json:"mimo_models"`
		OpenCodeBaseURL   *string   `json:"opencode_base_url"`
		OpenRouterBaseURL *string   `json:"openrouter_base_url"`
		DefaultModel      *string   `json:"default_model"`
		EnableMock        *bool     `json:"enable_mock"`
	}
	if err := decodeBody(r, &u); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	_, err := a.Cfg.Update(func(c *config.Config) error {
		prev := *c
		set := func(dst *string, v *string) {
			if v != nil {
				*dst = strings.TrimSpace(*v)
			}
		}
		set(&c.S2APIKey, u.S2APIKey)
		set(&c.OpenAlexAPIKey, u.OpenAlexAPIKey)
		set(&c.OpenAlexEmail, u.OpenAlexEmail)
		set(&c.OpenCodeAPIKey, u.OpenCodeAPIKey)
		set(&c.OpenRouterAPIKey, u.OpenRouterAPIKey)
		set(&c.MimoAPIKey, u.MimoAPIKey)
		if u.MimoBaseURL != nil {
			c.MimoBaseURL = strings.TrimRight(strings.TrimSpace(*u.MimoBaseURL), "/")
		}
		if u.OpenCodeBaseURL != nil {
			c.OpenCodeBaseURL = strings.TrimRight(strings.TrimSpace(*u.OpenCodeBaseURL), "/")
		}
		if u.OpenRouterBaseURL != nil {
			c.OpenRouterBaseURL = strings.TrimRight(strings.TrimSpace(*u.OpenRouterBaseURL), "/")
		}
		if u.MimoModels != nil {
			c.MimoModels = cleanStringList(*u.MimoModels)
		}
		if u.DefaultModel != nil {
			c.DefaultModel = strings.TrimSpace(*u.DefaultModel)
		}
		if u.EnableMock != nil {
			c.EnableMock = *u.EnableMock
		}
		return config.CheckKeyAddresses(&prev, c, map[string]bool{
			"opencode_api_key":   u.OpenCodeAPIKey != nil,
			"openrouter_api_key": u.OpenRouterAPIKey != nil,
			"mimo_api_key":       u.MimoAPIKey != nil,
		})
	})
	var keyAddress *config.KeyAddressError
	if errors.As(err, &keyAddress) {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	a.Registry.ResetCaches()
	writeJSON(w, http.StatusOK, a.publicConfig())
}

// ---- Providers / models / usage ----

func (a *App) handleProviders(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"providers": a.Registry.Statuses()})
}

func (a *App) handleModels(w http.ResponseWriter, r *http.Request) {
	pid := strings.TrimSpace(r.URL.Query().Get("provider"))
	if pid != "" {
		p := a.Registry.Get(pid)
		if p == nil {
			writeErr(w, http.StatusNotFound, "unknown provider")
			return
		}
		if !p.Configured() {
			writeErr(w, http.StatusBadRequest, "provider is not configured")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		models, err := p.Models(ctx)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"models": models})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	models, errs, _ := a.Registry.AllModels(ctx)
	writeJSON(w, http.StatusOK, map[string]any{"models": models, "errors": errs})
}

func (a *App) handleUsage(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"providers": a.Registry.Usage(r.Context())})
}

// ---- Projects ----

func (a *App) handleListProjects(w http.ResponseWriter, r *http.Request) {
	projects, err := a.Store.ListProjects()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"projects": projects})
}

func (a *App) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
		Name string `json:"name"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(body.Path) == "" {
		writeErr(w, http.StatusBadRequest, "path is required")
		return
	}
	pr, err := a.Store.CreateProject(body.Path, body.Name)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "already exists") {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if remote := github.RemoteURL(pr.Path); remote != "" {
		pr.RepoURL = remote
		_ = a.Store.UpdateProject(pr)
	}
	writeJSON(w, http.StatusCreated, map[string]any{"project": pr})
}

func (a *App) handleUpdateProject(w http.ResponseWriter, r *http.Request) {
	pr, err := a.Store.GetProject(r.PathValue("id"))
	if err != nil {
		respondErr(w, err)
		return
	}
	var body struct {
		Name         *string `json:"name"`
		DefaultModel *string `json:"default_model"`
		RepoURL      *string `json:"repo_url"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Name != nil && strings.TrimSpace(*body.Name) != "" {
		pr.Name = strings.TrimSpace(*body.Name)
	}
	if body.DefaultModel != nil {
		dm := strings.TrimSpace(*body.DefaultModel)
		if dm != "" {
			if _, _, err := a.Registry.Resolve(dm); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
		}
		pr.DefaultModel = dm
	}
	if body.RepoURL != nil {
		pr.RepoURL = github.StripCredentials(*body.RepoURL)
	}
	if err := a.Store.UpdateProject(pr); err != nil {
		respondErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"project": pr})
}

func (a *App) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := a.Store.GetProject(id); err != nil {
		respondErr(w, err)
		return
	}
	if sessions, err := a.Store.ListSessions(id); err == nil {
		for _, s := range sessions {
			a.Runner.Interrupt(s.ID)
		}
	}
	if err := a.Store.DeleteProject(id); err != nil {
		respondErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleProjectGit(w http.ResponseWriter, r *http.Request) {
	pr, err := a.Store.GetProject(r.PathValue("id"))
	if err != nil {
		respondErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, inspectGit(r.Context(), pr.Path))
}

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

// ---- Library ----

func (a *App) projectFromPath(w http.ResponseWriter, r *http.Request) (*model.Project, bool) {
	pr, err := a.Store.GetProject(r.PathValue("id"))
	if err != nil {
		respondErr(w, err)
		return nil, false
	}
	return pr, true
}

func validStatus(s string) bool {
	switch s {
	case "", "inbox", "reading", "used", "cited", "discarded":
		return true
	}
	return false
}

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

// ---- Sessions ----

func (a *App) handleListSessions(w http.ResponseWriter, r *http.Request) {
	pr, ok := a.projectFromPath(w, r)
	if !ok {
		return
	}
	sessions, err := a.Store.ListSessions(pr.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, s := range sessions {
		s.Running = a.Runner.IsRunning(s.ID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": sessions})
}

func (a *App) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	pr, ok := a.projectFromPath(w, r)
	if !ok {
		return
	}
	var body struct {
		Model string `json:"model"`
		Title string `json:"title"`
	}
	if r.ContentLength != 0 {
		if err := decodeBody(r, &body); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	modelRef := strings.TrimSpace(body.Model)
	explicit := modelRef != ""
	if !explicit {
		if strings.TrimSpace(pr.DefaultModel) != "" {
			modelRef = strings.TrimSpace(pr.DefaultModel)
		} else if dm := strings.TrimSpace(a.Cfg.Get().DefaultModel); dm != "" {
			modelRef = dm
		}
	}
	if modelRef != "" {
		if _, _, err := a.Registry.Resolve(modelRef); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if explicit {
			if _, _, err := a.Registry.ResolveConfigured(modelRef); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
		}
	}
	title := strings.TrimSpace(body.Title)
	if title == "" {
		title = "New research session"
	}
	sess := &model.Session{ProjectID: pr.ID, Title: title, Model: modelRef}
	if err := a.Store.CreateSession(sess); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"session": sess})
}

func (a *App) handleGetSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sess, err := a.Store.GetSession(id)
	if err != nil {
		respondErr(w, err)
		return
	}
	msgs, err := a.Store.ListMessages(id, 0)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	sess.Running = a.Runner.IsRunning(id)
	writeJSON(w, http.StatusOK, map[string]any{"session": sess, "messages": msgs})
}

func (a *App) handlePatchSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sess, err := a.Store.GetSession(id)
	if err != nil {
		respondErr(w, err)
		return
	}
	if a.Runner.IsRunning(id) {
		writeErr(w, http.StatusConflict, "session is running; interrupt it before changing settings")
		return
	}
	var body struct {
		Title *string `json:"title"`
		Model *string `json:"model"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Title != nil && strings.TrimSpace(*body.Title) != "" {
		sess.Title = strings.TrimSpace(*body.Title)
	}
	if body.Model != nil {
		m := strings.TrimSpace(*body.Model)
		if m != "" {
			if _, _, err := a.Registry.ResolveConfigured(m); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
		} else {
			writeErr(w, http.StatusBadRequest, "model cannot be empty")
			return
		}
		sess.Model = m
	}
	if err := a.Store.UpdateSession(sess); err != nil {
		respondErr(w, err)
		return
	}
	sess.Running = false
	a.Hub.Emit("session.updated", sess.ID, sess.ProjectID, map[string]any{"session": sess})
	writeJSON(w, http.StatusOK, map[string]any{"session": sess})
}

func (a *App) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := a.Store.GetSession(id); err != nil {
		respondErr(w, err)
		return
	}
	if a.Runner.IsRunning(id) {
		a.Runner.Interrupt(id)
		deadline := time.Now().Add(3 * time.Second)
		for a.Runner.IsRunning(id) && time.Now().Before(deadline) {
			time.Sleep(50 * time.Millisecond)
		}
		if a.Runner.IsRunning(id) {
			writeErr(w, http.StatusConflict, "session is still stopping; try again")
			return
		}
	}
	if err := a.Store.DeleteSession(id); err != nil {
		respondErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handlePrompt(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Text string `json:"text"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(body.Text) == "" {
		writeErr(w, http.StatusBadRequest, "text is required")
		return
	}
	if err := a.Runner.Start(id, body.Text); err != nil {
		msg := err.Error()
		switch {
		case errors.Is(err, store.ErrNotFound) || strings.Contains(msg, "session not found"):
			writeErr(w, http.StatusNotFound, msg)
		case strings.Contains(msg, "already running"):
			writeErr(w, http.StatusConflict, msg)
		default:
			writeErr(w, http.StatusBadRequest, msg)
		}
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
}

func (a *App) handleInterrupt(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := a.Store.GetSession(id); err != nil {
		respondErr(w, err)
		return
	}
	ok := a.Runner.Interrupt(id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": ok})
}
