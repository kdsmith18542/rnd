package server

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/store"
)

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
