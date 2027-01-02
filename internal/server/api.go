package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kdsmith18542/rnd/internal/config"
	"github.com/kdsmith18542/rnd/internal/github"
	"github.com/kdsmith18542/rnd/internal/model"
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
	mux.HandleFunc("GET /api/documents/{id}/bibliography", a.handleGetBibliography)
	mux.HandleFunc("POST /api/documents/{id}/bibliography", a.handleInsertBibliography)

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
	FallbackModels    []string `json:"fallback_models"`
	MaxRunTokens      int      `json:"max_run_tokens"`
	MaxRunCost        float64  `json:"max_run_cost"`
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
		FallbackModels:    c.FallbackModels,
		MaxRunTokens:      c.MaxRunTokens,
		MaxRunCost:        c.MaxRunCost,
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
		FallbackModels    *[]string `json:"fallback_models"`
		MaxRunTokens      *int      `json:"max_run_tokens"`
		MaxRunCost        *float64  `json:"max_run_cost"`
		EnableMock        *bool     `json:"enable_mock"`
	}
	if err := decodeBody(r, &u); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var fallback []string
	if u.FallbackModels != nil {
		fallback = cleanStringList(*u.FallbackModels)
		for _, ref := range fallback {
			if _, _, err := a.Registry.Resolve(ref); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
		}
	}
	if u.MaxRunTokens != nil && *u.MaxRunTokens < 0 {
		writeErr(w, http.StatusBadRequest, "max_run_tokens must be a non-negative integer")
		return
	}
	if u.MaxRunCost != nil && *u.MaxRunCost < 0 {
		writeErr(w, http.StatusBadRequest, "max_run_cost must be a non-negative number")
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
		if u.FallbackModels != nil {
			c.FallbackModels = fallback
		}
		if u.MaxRunTokens != nil {
			c.MaxRunTokens = *u.MaxRunTokens
		}
		if u.MaxRunCost != nil {
			c.MaxRunCost = *u.MaxRunCost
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
