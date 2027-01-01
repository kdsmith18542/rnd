package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kdsmith18542/rnd/internal/config"
	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/version"
)

func testConfig(t *testing.T, mutate func(*config.Config)) *config.Manager {
	t.Helper()
	t.Setenv("RND_CONFIG_DIR", t.TempDir())
	t.Setenv("RND_DATA_DIR", t.TempDir())
	for _, k := range []string{"OPENCODE_API_KEY", "OPENROUTER_API_KEY", "MIMO_API_KEY", "SEMANTIC_SCHOLAR_API_KEY", "RND_OPENCODE_BASE_URL", "RND_OPENROUTER_BASE_URL", "RND_MIMO_BASE_URL", "RND_ENABLE_MOCK"} {
		t.Setenv(k, "")
	}
	cfg, err := config.LoadManager()
	if err != nil {
		t.Fatal(err)
	}
	if mutate != nil {
		if _, err := cfg.Update(func(c *config.Config) error { mutate(c); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	return cfg
}

func TestOpenAIStreamingToolCallsAndHeaders(t *testing.T) {
	var mu sync.Mutex
	var gotAuth, gotSession, gotAgent string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		mu.Lock()
		gotAuth = r.Header.Get("Authorization")
		gotSession = r.Header.Get("x-opencode-session")
		gotAgent = r.Header.Get("User-Agent")
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		fl, _ := w.(http.Flusher)
		chunks := []string{
			`: keep-alive comment`,
			`{"choices":[{"delta":{"reasoning":"think "}}]}`,
			`{"choices":[{"delta":{"content":"Hel"}}]}`,
			`{"choices":[{"delta":{"content":"lo"}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"write_document","arguments":"{\"title\":"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"Plan\"}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18,"completion_tokens_details":{"reasoning_tokens":3},"cost":0.0123}}`,
		}
		for _, c := range chunks {
			fmt.Fprintf(w, "data: %s\n\n", c)
			if fl != nil {
				fl.Flush()
			}
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	cfg := testConfig(t, func(c *config.Config) {
		c.OpenCodeAPIKey = "oc-key"
		c.OpenCodeBaseURL = srv.URL
	})
	reg := NewRegistry(cfg)
	p, mid, err := reg.ResolveConfigured("opencode-go/kimi-k3")
	if err != nil || mid != "kimi-k3" || p.ID() != "opencode-go" {
		t.Fatalf("resolve: %v %q %v", p, mid, err)
	}
	var text, reasoning strings.Builder
	res, err := p.Chat(context.Background(), ChatRequest{
		Model:     mid,
		SessionID: "ses_123",
		Messages: []model.Message{
			{Role: "system", Content: "sys"},
			{Role: "user", Content: "hi"},
			{Role: "assistant", ToolCalls: []model.ToolCall{{ID: "c0", Name: "list_documents", Arguments: ""}}},
			{Role: "tool", ToolCallID: "c0", Content: "{}"},
		},
		Tools: []ToolDef{{Name: "write_document", Description: "d", Parameters: json.RawMessage(`{"type":"object"}`)}},
	}, ChatHandler{
		OnText:      func(d string) { text.WriteString(d) },
		OnReasoning: func(d string) { reasoning.WriteString(d) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "Hello" || res.Reasoning != "think " || text.String() != "Hello" || reasoning.String() != "think " {
		t.Fatalf("content=%q reasoning=%q streamed=%q/%q", res.Content, res.Reasoning, text.String(), reasoning.String())
	}
	if len(res.ToolCalls) != 1 || res.ToolCalls[0].ID != "call_1" || res.ToolCalls[0].Name != "write_document" || res.ToolCalls[0].Arguments != `{"title":"Plan"}` {
		t.Fatalf("tool calls = %+v", res.ToolCalls)
	}
	if res.FinishReason != "tool_calls" || res.Usage.PromptTokens != 11 || res.Usage.CompletionTokens != 7 || res.Usage.TotalTokens != 18 || res.Usage.ReasoningTokens != 3 || res.Usage.Cost != 0.0123 {
		t.Fatalf("result meta = finish %q usage %+v", res.FinishReason, res.Usage)
	}
	if gotAuth != "Bearer oc-key" || gotSession != "ses_123" || gotAgent != "rnd/"+version.Version {
		t.Fatalf("headers: auth=%q session=%q agent=%q", gotAuth, gotSession, gotAgent)
	}
	if gotBody["stream"] != true || gotBody["model"] != "kimi-k3" {
		t.Fatalf("body = %v", gotBody)
	}
	if _, ok := gotBody["stream_options"]; !ok {
		t.Fatal("expected stream_options in request body")
	}
	msgs := gotBody["messages"].([]any)
	if len(msgs) != 4 {
		t.Fatalf("messages = %d", len(msgs))
	}
	// Assistant tool-call message must serialize tool_calls with arguments "{}" when empty.
	asst := msgs[2].(map[string]any)
	if _, ok := asst["tool_calls"]; !ok {
		t.Fatalf("assistant tool call missing: %v", asst)
	}
}

func TestRetryWithoutStreamOptionsAndNonStreamJSON(t *testing.T) {
	var attempts int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		raw, _ := io.ReadAll(r.Body)
		if strings.Contains(string(raw), "stream_options") {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":{"message":"unknown field stream_options"}}`)
			return
		}
		// Reply with a plain JSON completion even though stream=true was requested.
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"plain reply","tool_calls":[{"id":"t1","type":"function","function":{"name":"library_list","arguments":""}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`)
	}))
	defer srv.Close()

	cfg := testConfig(t, func(c *config.Config) {
		c.OpenRouterAPIKey = "or-key"
		c.OpenRouterBaseURL = srv.URL
	})
	p, _, err := NewRegistry(cfg).ResolveConfigured("openrouter/vendor/model-x")
	if err != nil {
		t.Fatal(err)
	}
	res, err := p.Chat(context.Background(), ChatRequest{Model: "vendor/model-x", Messages: []model.Message{{Role: "user", Content: "hi"}}}, ChatHandler{})
	if err != nil {
		t.Fatal(err)
	}
	if attempts != 2 {
		t.Fatalf("attempts = %d, want 2 (retry without stream_options)", attempts)
	}
	if res.Content != "plain reply" || len(res.ToolCalls) != 1 || res.ToolCalls[0].Arguments != "{}" || res.Usage.TotalTokens != 7 {
		t.Fatalf("result = %+v", res)
	}
}

func TestAPIErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":{"message":"bad key","type":"auth"}}`)
	}))
	defer srv.Close()
	cfg := testConfig(t, func(c *config.Config) {
		c.OpenRouterAPIKey = "wrong"
		c.OpenRouterBaseURL = srv.URL
	})
	p, _, _ := NewRegistry(cfg).ResolveConfigured("openrouter/x")
	_, err := p.Chat(context.Background(), ChatRequest{Model: "x", Messages: []model.Message{{Role: "user", Content: "hi"}}}, ChatHandler{})
	if err == nil {
		t.Fatal("expected error")
	}
	var apiErr *APIError
	if !asAPIError(err, &apiErr) || apiErr.Status != 401 || !strings.Contains(err.Error(), "bad key") || !strings.Contains(err.Error(), "API key") {
		t.Fatalf("err = %v", err)
	}
	// Unconfigured provider gives a clear message.
	cfg2 := testConfig(t, nil)
	p2, _, _ := NewRegistry(cfg2).Resolve("mimo/mimo-v2.6-pro")
	if _, err := p2.Chat(context.Background(), ChatRequest{Model: "mimo-v2.6-pro", Messages: []model.Message{{Role: "user", Content: "hi"}}}, ChatHandler{}); err == nil || !strings.Contains(err.Error(), "API key is not configured") {
		t.Fatalf("expected API key error, got %v", err)
	}
}

func asAPIError(err error, target **APIError) bool {
	if e, ok := err.(*APIError); ok {
		*target = e
		return true
	}
	return false
}

func TestRegistryModelsAndResolution(t *testing.T) {
	var mu sync.Mutex
	var seenAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/models":
			mu.Lock()
			seenAuth = r.Header.Get("Authorization")
			mu.Unlock()
			fmt.Fprint(w, `{"data":[
				{"id":"deepseek-v4.1-flash","name":"DeepSeek Flash","type":"chat","limit":{"context":1000000},"pricing":{"text":{"input":{"price":0.15},"output":{"price":0.6}}},"capabilities":{"tools":{"supported":true}}},
				{"id":"emb","name":"Embed","type":"embedding","limit":{"context":8192}},
				{"id":"no-tools","name":"No Tools","type":"chat","capabilities":{"tools":{"supported":false}}}
			]}`)
		case "/chat/completions":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg := testConfig(t, func(c *config.Config) {
		c.OpenCodeAPIKey = "k1"
		c.OpenCodeBaseURL = srv.URL
	})
	reg := NewRegistry(cfg)
	models, errs, err := reg.AllModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(errs) != 0 {
		t.Fatalf("model errors: %v", errs)
	}
	if len(models) != 1 || models[0].Ref != "opencode-go/deepseek-v4.1-flash" || models[0].ContextLength != 1000000 || models[0].InputPrice != 0.15 {
		t.Fatalf("models = %+v", models)
	}
	if seenAuth != "Bearer k1" {
		t.Fatalf("auth header = %q", seenAuth)
	}
	// Cached second call does not hit the network (server closed would fail otherwise).
	srv.Close()
	if _, err := reg.Get("opencode-go").Models(context.Background()); err != nil {
		t.Fatalf("cached models: %v", err)
	}
	// Validation errors.
	if _, _, err := reg.Resolve("noprefix"); err == nil {
		t.Fatal("expected invalid model error")
	}
	if _, _, err := reg.Resolve("unknown/model"); err == nil {
		t.Fatal("expected unknown provider error")
	}
	if _, _, err := reg.ResolveConfigured("openrouter/vendor/model"); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("expected not configured error, got %v", err)
	}
	statuses := reg.Statuses()
	if len(statuses) != 3 {
		t.Fatalf("statuses = %+v", statuses)
	}
	if !statuses[0].Configured || statuses[1].Configured || statuses[2].Configured {
		t.Fatalf("configured flags wrong: %+v", statuses)
	}
}

func TestOpenRouterModelFiltering(t *testing.T) {
	cfg := testConfig(t, nil)
	raw := `{"data":[
		{"id":"anthropic/claude-x","name":"Anthropic: Claude X","context_length":200000,"architecture":{"output_modalities":["text"]},"pricing":{"prompt":"0.000003","completion":"0.000015"},"supported_parameters":["tools","temperature"]},
		{"id":"image/only","name":"Image Only","context_length":8192,"architecture":{"output_modalities":["image"]},"pricing":{"prompt":"0","completion":"0"},"supported_parameters":["tools"]},
		{"id":"no/tools","name":"No Tools","context_length":8192,"architecture":{"output_modalities":["text"]},"pricing":{"prompt":"0","completion":"0"},"supported_parameters":["temperature"]}
	]}`
	models, err := parseOpenRouterModels([]byte(raw), "openrouter", cfg.Get())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 || models[0].ID != "anthropic/claude-x" || models[0].InputPrice < 2.99 || models[0].OutputPrice < 14.9 || models[0].ContextLength != 200000 {
		t.Fatalf("models = %+v", models)
	}
	// MiMo falls back to its curated models and merges extra IDs from config.
	fallback := mimoFallbackModels(config.Config{MimoModels: []string{"mimo-v2.6-pro", "mimo-custom"}})
	if len(fallback) != 3 || fallback[0].ID != "mimo-v2.6-pro" || fallback[2].ID != "mimo-custom" {
		t.Fatalf("mimo fallback = %+v", fallback)
	}
}

func TestMockProvider(t *testing.T) {
	cfg := testConfig(t, func(c *config.Config) { c.EnableMock = true })
	m := newMock(cfg)
	if !m.Configured() {
		t.Fatal("mock should be configured")
	}
	var out strings.Builder
	res, err := m.Chat(context.Background(), ChatRequest{Model: "analyst", Messages: []model.Message{{Role: "user", Content: "draft a plan document"}}}, ChatHandler{OnText: func(d string) { out.WriteString(d) }})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.ToolCalls) != 1 || res.ToolCalls[0].Name != "write_document" || out.String() != res.Content {
		t.Fatalf("mock result = %+v streamed=%q", res, out.String())
	}
	// After a tool result the analyst finishes without another tool call.
	res2, err := m.Chat(context.Background(), ChatRequest{Model: "analyst", Messages: []model.Message{
		{Role: "user", Content: "draft a plan document"},
		{Role: "assistant", Content: res.Content, ToolCalls: res.ToolCalls},
		{Role: "tool", ToolCallID: res.ToolCalls[0].ID, Name: "write_document", Content: `{"ok":true}`},
	}}, ChatHandler{})
	if err != nil || len(res2.ToolCalls) != 0 || !strings.Contains(res2.Content, "drafted the document") {
		t.Fatalf("mock followup = %+v, %v", res2, err)
	}
}

func TestTruncatedStreamIsAnError(t *testing.T) {
	const chunk = "data: {\"choices\":[{\"delta\":{\"content\":\"half an ans\"}}]}\n\n"
	if res, err := parseSSEStream("p", strings.NewReader(chunk), ChatHandler{}); err == nil {
		t.Fatalf("cut-off stream accepted: %+v", res)
	}
	for _, end := range []string{"data: [DONE]\n\n", "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n"} {
		if res, err := parseSSEStream("p", strings.NewReader(chunk+end), ChatHandler{}); err != nil || res.Content != "half an ans" {
			t.Fatalf("end %q: %+v, %v", end, res, err)
		}
	}
}

func TestChatGivesUpWhenTheProviderGoesSilent(t *testing.T) {
	const limit = 150 * time.Millisecond
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		send := func(s string) { fmt.Fprint(w, s); w.(http.Flusher).Flush() }
		switch {
		case strings.Contains(string(raw), "no-answer"):
		case strings.Contains(string(raw), "stops-midway"):
			w.Header().Set("Content-Type", "text/event-stream")
			send("data: {\"choices\":[{\"delta\":{\"content\":\"Hel\"}}]}\n\n")
		case strings.Contains(string(raw), "silent-error"):
			w.WriteHeader(http.StatusTooManyRequests)
			send("{")
		case strings.Contains(string(raw), "silent-json"):
			w.Header().Set("Content-Type", "application/json")
			send("{")
		default: // slow, but never silent for long
			w.Header().Set("Content-Type", "text/event-stream")
			for range 8 {
				time.Sleep(limit / 3)
				send(": working\n\n")
			}
			send("data: {\"choices\":[{\"delta\":{\"content\":\"done\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			return
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)
	cfg := testConfig(t, func(c *config.Config) { c.OpenRouterAPIKey = "k"; c.OpenRouterBaseURL = srv.URL })
	p := NewRegistry(cfg).Get("openrouter").(*OpenAIProvider)
	p.idle = limit
	chat := func(ctx context.Context, prompt string) (*ChatResult, error) {
		return p.Chat(ctx, ChatRequest{Model: "m", Messages: []model.Message{{Role: "user", Content: prompt}}}, ChatHandler{})
	}
	for _, prompt := range []string{"no-answer", "stops-midway", "silent-error", "silent-json"} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, err := chat(ctx, prompt)
		cancel()
		if err == nil || !strings.Contains(err.Error(), "no data received for 150ms") || errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v", prompt, err)
		}
	}
	if res, err := chat(context.Background(), "slow"); err != nil || res.Content != "done" {
		t.Errorf("slow reply = %+v, %v", res, err)
	}
	// Stopping a session is still reported as that.
	ctx, cancel := context.WithTimeout(context.Background(), limit/3)
	defer cancel()
	if _, err := chat(ctx, "no-answer"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("caller's own deadline: %v", err)
	}
}
