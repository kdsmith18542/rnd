package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/kdsmith18542/rnd/internal/config"
	"github.com/kdsmith18542/rnd/internal/model"
)

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// ---- OpenCode Go ----

func newOpenCodeGo(cfg *config.Manager) *OpenAIProvider {
	return &OpenAIProvider{
		cfg:  cfg,
		id:   "opencode-go",
		name: "OpenCode Go",
		keyFn: func(c config.Config) string {
			return c.OpenCodeAPIKey
		},
		baseURLFn: func(c config.Config) string {
			return strings.TrimRight(firstNonEmpty(c.OpenCodeBaseURL, config.DefaultOpenCodeBaseURL), "/")
		},
		headersFn: func(c config.Config, sessionID string) map[string]string {
			h := map[string]string{}
			if sessionID != "" {
				h["x-opencode-session"] = sessionID
			}
			return h
		},
		parseModelsFn:  parseOpenCodeGoModels,
		usageFn:        usageOpenCodeGo,
		usageSupported: true,
		note:           "OpenCode Go subscription (curated coding/analysis models). Create an API key in the OpenCode Console.",
	}
}

func parseOpenCodeGoModels(raw []byte, providerID string, c config.Config) ([]model.ModelInfo, error) {
	var resp struct {
		Data []struct {
			ID           string `json:"id"`
			Name         string `json:"name"`
			Type         string `json:"type"`
			Capabilities struct {
				Tools struct {
					Supported *bool `json:"supported"`
				} `json:"tools"`
			} `json:"capabilities"`
			Limit struct {
				Context int `json:"context"`
			} `json:"limit"`
			Pricing struct {
				Text struct {
					Input struct {
						Price float64 `json:"price"`
					} `json:"input"`
					Output struct {
						Price float64 `json:"price"`
					} `json:"output"`
				} `json:"text"`
			} `json:"pricing"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("opencode-go: decode models: %w", err)
	}
	out := make([]model.ModelInfo, 0, len(resp.Data))
	for _, m := range resp.Data {
		if m.ID == "" {
			continue
		}
		if m.Type != "" && m.Type != "chat" {
			continue
		}
		if m.Capabilities.Tools.Supported != nil && !*m.Capabilities.Tools.Supported {
			continue
		}
		name := m.Name
		if name == "" {
			name = m.ID
		}
		out = append(out, model.ModelInfo{
			Ref:           providerID + "/" + m.ID,
			Provider:      providerID,
			ID:            m.ID,
			Name:          name,
			ContextLength: m.Limit.Context,
			InputPrice:    m.Pricing.Text.Input.Price,
			OutputPrice:   m.Pricing.Text.Output.Price,
		})
	}
	return out, nil
}

func usageOpenCodeGo(ctx context.Context, p *OpenAIProvider, c config.Config) (*model.ProviderUsage, error) {
	base := strings.TrimRight(p.baseURLFn(c), "/")
	key := strings.TrimSpace(p.keyFn(c))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/usage", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("User-Agent", userAgent)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, newAPIError("opencode-go", resp.StatusCode, raw)
	}
	var parsed struct {
		Usage map[string]struct {
			Status   string  `json:"status"`
			Percent  float64 `json:"percent"`
			ResetsAt string  `json:"resetsAt"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("opencode-go: decode usage: %w", err)
	}
	labels := map[string]string{"rolling": "5-hour window", "weekly": "Weekly", "monthly": "Monthly"}
	out := &model.ProviderUsage{Provider: "opencode-go", Name: p.name, Configured: true}
	for _, k := range []string{"rolling", "weekly", "monthly"} {
		if m, ok := parsed.Usage[k]; ok {
			out.Meters = append(out.Meters, model.UsageMeter{Label: labels[k], Kind: "percent", Percent: m.Percent, Status: m.Status, ResetsAt: m.ResetsAt})
		}
	}
	if len(out.Meters) == 0 {
		out.Note = "No usage meters returned."
	}
	return out, nil
}

// ---- OpenRouter ----

func newOpenRouter(cfg *config.Manager) *OpenAIProvider {
	return &OpenAIProvider{
		cfg:  cfg,
		id:   "openrouter",
		name: "OpenRouter",
		keyFn: func(c config.Config) string {
			return c.OpenRouterAPIKey
		},
		baseURLFn: func(c config.Config) string {
			return strings.TrimRight(firstNonEmpty(c.OpenRouterBaseURL, config.DefaultOpenRouterBaseURL), "/")
		},
		headersFn: func(c config.Config, sessionID string) map[string]string {
			return map[string]string{"X-Title": "rnd"}
		},
		parseModelsFn:  parseOpenRouterModels,
		usageFn:        usageOpenRouter,
		usageSupported: true,
		note:           "OpenRouter gives one API key access to hundreds of models.",
	}
}

func parsePrice(s string) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
		return 0
	}
	return f
}

func parseOpenRouterModels(raw []byte, providerID string, c config.Config) ([]model.ModelInfo, error) {
	var resp struct {
		Data []struct {
			ID            string `json:"id"`
			Name          string `json:"name"`
			ContextLength int    `json:"context_length"`
			Architecture  struct {
				OutputModalities []string `json:"output_modalities"`
			} `json:"architecture"`
			Pricing struct {
				Prompt     string `json:"prompt"`
				Completion string `json:"completion"`
			} `json:"pricing"`
			TopProvider struct {
				ContextLength int `json:"context_length"`
			} `json:"top_provider"`
			SupportedParameters []string `json:"supported_parameters"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("openrouter: decode models: %w", err)
	}
	out := make([]model.ModelInfo, 0, len(resp.Data))
	for _, m := range resp.Data {
		if m.ID == "" {
			continue
		}
		if len(m.SupportedParameters) > 0 && !containsFold(m.SupportedParameters, "tools") {
			continue
		}
		textOut := len(m.Architecture.OutputModalities) == 0
		for _, mod := range m.Architecture.OutputModalities {
			if strings.EqualFold(mod, "text") {
				textOut = true
			}
		}
		if !textOut {
			continue
		}
		name := m.Name
		if name == "" {
			name = m.ID
		}
		ctxLen := m.TopProvider.ContextLength
		if ctxLen == 0 {
			ctxLen = m.ContextLength
		}
		out = append(out, model.ModelInfo{
			Ref:           providerID + "/" + m.ID,
			Provider:      providerID,
			ID:            m.ID,
			Name:          name,
			ContextLength: ctxLen,
			InputPrice:    parsePrice(m.Pricing.Prompt) * 1e6,
			OutputPrice:   parsePrice(m.Pricing.Completion) * 1e6,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		ni, nj := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if ni != nj {
			return ni < nj
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func containsFold(list []string, v string) bool {
	for _, x := range list {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}

func round2(f float64) float64 { return math.Round(f*100) / 100 }

func orGet(ctx context.Context, url, key string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return raw, resp.StatusCode, nil
}

func usageOpenRouter(ctx context.Context, p *OpenAIProvider, c config.Config) (*model.ProviderUsage, error) {
	base := strings.TrimRight(p.baseURLFn(c), "/")
	key := strings.TrimSpace(p.keyFn(c))
	out := &model.ProviderUsage{Provider: "openrouter", Name: p.name, Configured: true}
	var errs []string

	raw, st, err := orGet(ctx, base+"/credits", key)
	if err != nil {
		errs = append(errs, err.Error())
	} else if st != http.StatusOK {
		errs = append(errs, newAPIError("openrouter", st, raw).Error())
	} else {
		var cr struct {
			Data struct {
				TotalCredits *float64 `json:"total_credits"`
				TotalUsage   *float64 `json:"total_usage"`
			} `json:"data"`
		}
		if json.Unmarshal(raw, &cr) == nil && cr.Data.TotalCredits != nil {
			total := *cr.Data.TotalCredits
			used := 0.0
			if cr.Data.TotalUsage != nil {
				used = *cr.Data.TotalUsage
			}
			out.Meters = append(out.Meters, model.UsageMeter{
				Label:  "Credits",
				Kind:   "credits",
				Used:   round2(used),
				Limit:  round2(total),
				Detail: fmt.Sprintf("$%.2f used of $%.2f purchased credits", used, total),
			})
		}
	}

	raw, st, err = orGet(ctx, base+"/key", key)
	if err != nil {
		errs = append(errs, err.Error())
	} else if st != http.StatusOK {
		errs = append(errs, newAPIError("openrouter", st, raw).Error())
	} else {
		var kr struct {
			Data struct {
				Label          string   `json:"label"`
				Limit          *float64 `json:"limit"`
				LimitRemaining *float64 `json:"limit_remaining"`
				Usage          *float64 `json:"usage"`
				IsFreeTier     bool     `json:"is_free_tier"`
			} `json:"data"`
		}
		if json.Unmarshal(raw, &kr) == nil {
			d := kr.Data
			if d.Limit != nil && *d.Limit > 0 {
				used := 0.0
				if d.Usage != nil {
					used = *d.Usage
				}
				detail := fmt.Sprintf("$%.2f used of $%.2f key limit", used, *d.Limit)
				if d.LimitRemaining != nil {
					detail += fmt.Sprintf(" ($%.2f remaining)", *d.LimitRemaining)
				}
				out.Meters = append(out.Meters, model.UsageMeter{Label: "API key limit", Kind: "credits", Used: round2(used), Limit: round2(*d.Limit), Detail: detail})
			}
			if d.IsFreeTier {
				out.Note = "Free-tier key"
			}
		}
	}

	if len(out.Meters) == 0 && len(errs) > 0 {
		return nil, fmt.Errorf("openrouter: %s", strings.Join(errs, "; "))
	}
	if len(out.Meters) == 0 {
		out.Note = "No usage data returned by OpenRouter."
	}
	return out, nil
}

// ---- MiMo Token Plan ----

func newMimo(cfg *config.Manager) *OpenAIProvider {
	return &OpenAIProvider{
		cfg:  cfg,
		id:   "mimo",
		name: "MiMo Token Plan",
		keyFn: func(c config.Config) string {
			return c.MimoAPIKey
		},
		baseURLFn: func(c config.Config) string {
			return strings.TrimRight(firstNonEmpty(c.MimoBaseURL, config.DefaultMimoBaseURL), "/")
		},
		headersFn: func(c config.Config, sessionID string) map[string]string {
			return map[string]string{"X-Title": "rnd"}
		},
		fallbackModelsFn: mimoFallbackModels,
		parseModelsFn:    parseGenericModels,
		usageFn: func(ctx context.Context, p *OpenAIProvider, c config.Config) (*model.ProviderUsage, error) {
			return &model.ProviderUsage{Provider: "mimo", Name: p.name, Configured: true, Note: "MiMo Token Plan quota is shown in the MiMo console (Token Plan → Usage)."}, nil
		},
		usageSupported: false,
		note:           "Xiaomi MiMo Token Plan (OpenAI-compatible). Use the cluster base URL from your plan page (sgp / ams / cn).",
	}
}

func mimoFallbackModels(c config.Config) []model.ModelInfo {
	out := []model.ModelInfo{
		{ID: "mimo-v2.6-pro", Name: "MiMo-V2.6-Pro", ContextLength: 1048576},
		{ID: "mimo-v2.6-flash", Name: "MiMo-V2.6-Flash", ContextLength: 1048576},
	}
	seen := map[string]bool{"mimo-v2.6-pro": true, "mimo-v2.6-flash": true}
	for _, id := range c.MimoModels {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ctxLen := 262144
		if strings.Contains(strings.ToLower(id), "v2.6") {
			ctxLen = 1048576
		}
		out = append(out, model.ModelInfo{ID: id, Name: id, ContextLength: ctxLen})
	}
	return out
}

func parseGenericModels(raw []byte, providerID string, c config.Config) ([]model.ModelInfo, error) {
	var resp genericModelsResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("%s: decode models: %w", providerID, err)
	}
	out := make([]model.ModelInfo, 0, len(resp.Data))
	for _, m := range resp.Data {
		if m.ID == "" {
			continue
		}
		if m.Type != "" && m.Type != "chat" {
			continue
		}
		name := m.Name
		if name == "" {
			name = m.ID
		}
		out = append(out, model.ModelInfo{ID: m.ID, Name: name, ContextLength: m.ContextLength})
	}
	return out, nil
}
