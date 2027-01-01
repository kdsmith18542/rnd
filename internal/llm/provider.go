// Package llm contains a small OpenAI-compatible chat client and the provider
// registry for OpenCode Go, OpenRouter, MiMo Token Plan and an offline mock.
package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/kdsmith18542/rnd/internal/config"
	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/version"
)

// userAgent identifies rnd to model providers.
var userAgent = "rnd/" + version.Version

type ToolDef struct {
	Name        string
	Description string
	Parameters  json.RawMessage
}

type ChatRequest struct {
	Model     string // model ID without the provider prefix
	Messages  []model.Message
	Tools     []ToolDef
	SessionID string
}

type ChatHandler struct {
	OnText      func(delta string)
	OnReasoning func(delta string)
}

type ChatResult struct {
	Content      string
	Reasoning    string
	ToolCalls    []model.ToolCall
	Usage        model.Usage
	FinishReason string
}

// Provider is one chat completion backend.
type Provider interface {
	ID() string
	Name() string
	Configured() bool
	Chat(ctx context.Context, req ChatRequest, h ChatHandler) (*ChatResult, error)
	Models(ctx context.Context) ([]model.ModelInfo, error)
	Usage(ctx context.Context) (*model.ProviderUsage, error)
}

// statusProvider is optionally implemented by providers to expose metadata.
type statusProvider interface {
	BaseURL() string
	UsageSupported() bool
	Note() string
}

// Registry owns all providers and resolves "provider/model" references.
type Registry struct {
	cfg       *config.Manager
	providers map[string]Provider
	order     []string
}

func NewRegistry(cfg *config.Manager) *Registry {
	r := &Registry{cfg: cfg, providers: map[string]Provider{}}
	for _, p := range []Provider{newOpenCodeGo(cfg), newOpenRouter(cfg), newMimo(cfg), newMock(cfg)} {
		r.providers[p.ID()] = p
		r.order = append(r.order, p.ID())
	}
	return r
}

// Register adds a provider (or replaces one with the same ID). It is used for
// the offline mock provider, tests and future extensions.
func (r *Registry) Register(p Provider) {
	if p == nil {
		return
	}
	if _, exists := r.providers[p.ID()]; !exists {
		r.order = append(r.order, p.ID())
	}
	r.providers[p.ID()] = p
}

// List returns providers usable right now (mock only when enabled).
func (r *Registry) List() []Provider {
	out := make([]Provider, 0, len(r.order))
	for _, id := range r.order {
		p := r.providers[id]
		if id == "mock" && !p.Configured() {
			continue
		}
		out = append(out, p)
	}
	return out
}

func (r *Registry) Get(id string) Provider { return r.providers[id] }

// Resolve splits "provider/model" and returns the provider and model ID.
func (r *Registry) Resolve(ref string) (Provider, string, error) {
	ref = strings.TrimSpace(ref)
	i := strings.Index(ref, "/")
	if i <= 0 || i == len(ref)-1 {
		return nil, "", fmt.Errorf("invalid model %q: use provider/model (e.g. opencode-go/kimi-k3, openrouter/anthropic/claude-sonnet-5.5, mimo/mimo-v2.6-pro)", ref)
	}
	pid, mid := ref[:i], ref[i+1:]
	p := r.providers[pid]
	if p == nil {
		return nil, "", fmt.Errorf("unknown provider %q in model %q (available: %s)", pid, ref, strings.Join(r.order, ", "))
	}
	return p, mid, nil
}

// ResolveConfigured resolves a model reference and checks the provider has credentials.
func (r *Registry) ResolveConfigured(ref string) (Provider, string, error) {
	p, mid, err := r.Resolve(ref)
	if err != nil {
		return nil, "", err
	}
	if !p.Configured() {
		return nil, "", fmt.Errorf("provider %q is not configured: add its API key in Settings (or set the matching environment variable)", p.ID())
	}
	return p, mid, nil
}

// AllModels lists models for all configured providers, in provider order.
func (r *Registry) AllModels(ctx context.Context) ([]model.ModelInfo, map[string]string, error) {
	type res struct {
		id     string
		models []model.ModelInfo
		err    error
	}
	var providers []Provider
	for _, p := range r.List() {
		if p.Configured() {
			providers = append(providers, p)
		}
	}
	ch := make(chan res, len(providers))
	var wg sync.WaitGroup
	for _, p := range providers {
		wg.Add(1)
		go func(p Provider) {
			defer wg.Done()
			mctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			ms, err := p.Models(mctx)
			ch <- res{p.ID(), ms, err}
		}(p)
	}
	wg.Wait()
	close(ch)
	byProv := map[string][]model.ModelInfo{}
	errs := map[string]string{}
	for x := range ch {
		if x.err != nil {
			errs[x.id] = x.err.Error()
			continue
		}
		byProv[x.id] = x.models
	}
	models := []model.ModelInfo{}
	for _, p := range providers {
		models = append(models, byProv[p.ID()]...)
	}
	return models, errs, nil
}

// ResetCaches clears cached provider model lists.
func (r *Registry) ResetCaches() {
	for _, p := range r.providers {
		if op, ok := p.(*OpenAIProvider); ok {
			op.ResetModelCache()
		}
	}
}

// Statuses returns the public status of each provider.
func (r *Registry) Statuses() []model.ProviderStatus {
	out := []model.ProviderStatus{}
	for _, p := range r.List() {
		st := model.ProviderStatus{ID: p.ID(), Name: p.Name(), Configured: p.Configured()}
		if sp, ok := p.(statusProvider); ok {
			st.BaseURL = sp.BaseURL()
			st.UsageSupported = sp.UsageSupported()
			st.Note = sp.Note()
		}
		out = append(out, st)
	}
	return out
}

// Usage collects quota/usage meters for configured providers concurrently.
func (r *Registry) Usage(ctx context.Context) []model.ProviderUsage {
	var providers []Provider
	for _, p := range r.List() {
		if p.Configured() {
			providers = append(providers, p)
		}
	}
	out := make([]model.ProviderUsage, len(providers))
	var wg sync.WaitGroup
	for i, p := range providers {
		wg.Add(1)
		go func(i int, p Provider) {
			defer wg.Done()
			uctx, cancel := context.WithTimeout(ctx, 12*time.Second)
			defer cancel()
			u, err := p.Usage(uctx)
			if err != nil {
				out[i] = model.ProviderUsage{Provider: p.ID(), Name: p.Name(), Configured: true, Error: err.Error()}
				return
			}
			if u == nil {
				u = &model.ProviderUsage{Provider: p.ID(), Name: p.Name(), Configured: true}
			}
			u.Provider = p.ID()
			if u.Name == "" {
				u.Name = p.Name()
			}
			u.Configured = true
			out[i] = *u
		}(i, p)
	}
	wg.Wait()
	return out
}
