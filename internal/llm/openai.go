package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kdsmith18542/rnd/internal/config"
	"github.com/kdsmith18542/rnd/internal/model"
)

// ---- OpenAI-compatible provider ----

type OpenAIProvider struct {
	cfg  *config.Manager
	id   string
	name string

	keyFn            func(config.Config) string
	baseURLFn        func(config.Config) string
	headersFn        func(config.Config, string) map[string]string
	fallbackModelsFn func(config.Config) []model.ModelInfo
	parseModelsFn    func(raw []byte, providerID string, c config.Config) ([]model.ModelInfo, error)
	usageFn          func(ctx context.Context, p *OpenAIProvider, c config.Config) (*model.ProviderUsage, error)

	usageSupported bool
	note           string
	idle           time.Duration // overrides idleTimeout in tests

	modelsMu    sync.Mutex
	modelsCache []model.ModelInfo
	modelsAt    time.Time
}

func (p *OpenAIProvider) ID() string   { return p.id }
func (p *OpenAIProvider) Name() string { return p.name }
func (p *OpenAIProvider) Configured() bool {
	return strings.TrimSpace(p.keyFn(p.cfg.Get())) != ""
}
func (p *OpenAIProvider) BaseURL() string { return p.baseURLFn(p.cfg.Get()) }
func (p *OpenAIProvider) Note() string    { return p.note }
func (p *OpenAIProvider) UsageSupported() bool {
	return p.usageSupported
}

func (p *OpenAIProvider) idleLimit() time.Duration {
	if p.idle > 0 {
		return p.idle
	}
	return idleTimeout
}

// APIError is a structured error from a provider endpoint.
type APIError struct {
	Provider string
	Status   int
	Message  string
	Body     string
}

func (e *APIError) Error() string {
	msg := strings.TrimSpace(e.Message)
	if msg == "" {
		msg = strings.TrimSpace(e.Body)
		if len(msg) > 240 {
			msg = msg[:240] + "…"
		}
	}
	if e.Status == 0 {
		if msg == "" {
			msg = "request failed"
		}
		return fmt.Sprintf("%s: %s", e.Provider, msg)
	}
	out := fmt.Sprintf("%s: HTTP %d", e.Provider, e.Status)
	if msg != "" {
		out += ": " + msg
	}
	if e.Status == 401 || e.Status == 403 {
		out += " (check the API key in Settings)"
	}
	return out
}

func newAPIError(provider string, status int, raw []byte) *APIError {
	msg := ""
	var env struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
		Detail  string          `json:"detail"`
	}
	if json.Unmarshal(raw, &env) == nil {
		if len(env.Error) > 0 {
			var obj struct {
				Message string `json:"message"`
				Type    string `json:"type"`
			}
			var s string
			if json.Unmarshal(env.Error, &obj) == nil && obj.Message != "" {
				msg = obj.Message
			} else if json.Unmarshal(env.Error, &s) == nil && s != "" {
				msg = s
			}
		}
		if msg == "" && env.Message != "" {
			msg = env.Message
		}
		if msg == "" && env.Detail != "" {
			msg = env.Detail
		}
	}
	if msg == "" {
		msg = string(raw)
	}
	return &APIError{Provider: provider, Status: status, Message: strings.TrimSpace(msg), Body: string(raw)}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

type apiFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

type apiTool struct {
	Type     string      `json:"type"`
	Function apiFunction `json:"function"`
}

type apiFuncCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type apiToolCall struct {
	ID       string      `json:"id"`
	Type     string      `json:"type"`
	Function apiFuncCall `json:"function"`
}

type apiMessage struct {
	Role       string        `json:"role"`
	Content    any           `json:"content"`
	ToolCalls  []apiToolCall `json:"tool_calls,omitempty"`
	ToolCallID string        `json:"tool_call_id,omitempty"`
}

func buildChatBody(req ChatRequest, includeStreamOptions, stream bool) ([]byte, error) {
	msgs := make([]apiMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		switch m.Role {
		case "assistant":
			am := apiMessage{Role: "assistant"}
			if m.Content != "" {
				am.Content = m.Content
			} else if len(m.ToolCalls) > 0 {
				am.Content = nil
			} else {
				am.Content = ""
			}
			for _, tc := range m.ToolCalls {
				args := tc.Arguments
				if strings.TrimSpace(args) == "" {
					args = "{}"
				}
				am.ToolCalls = append(am.ToolCalls, apiToolCall{ID: tc.ID, Type: "function", Function: apiFuncCall{Name: tc.Name, Arguments: args}})
			}
			msgs = append(msgs, am)
		case "tool":
			msgs = append(msgs, apiMessage{Role: "tool", Content: m.Content, ToolCallID: m.ToolCallID})
		default:
			msgs = append(msgs, apiMessage{Role: m.Role, Content: m.Content})
		}
	}
	body := map[string]any{
		"model":    req.Model,
		"messages": msgs,
		"stream":   stream,
	}
	if stream && includeStreamOptions {
		body["stream_options"] = map[string]any{"include_usage": true}
	}
	if len(req.Tools) > 0 {
		tools := make([]apiTool, 0, len(req.Tools))
		for _, t := range req.Tools {
			params := t.Parameters
			if len(params) == 0 {
				params = json.RawMessage(`{"type":"object","properties":{}}`)
			}
			tools = append(tools, apiTool{Type: "function", Function: apiFunction{Name: t.Name, Description: t.Description, Parameters: params}})
		}
		body["tools"] = tools
		body["tool_choice"] = "auto"
	}
	return json.Marshal(body)
}

func parseRetryAfter(h string) time.Duration {
	h = strings.TrimSpace(h)
	if h == "" {
		return 0
	}
	var secs int
	if _, err := fmt.Sscanf(h, "%d", &secs); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(h); err == nil {
		return time.Until(t)
	}
	return 0
}

// Chat performs a streaming chat completion (with SSE) and falls back to
// non-streaming JSON if the endpoint replies with a plain completion.
func (p *OpenAIProvider) Chat(ctx context.Context, req ChatRequest, h ChatHandler) (*ChatResult, error) {
	c := p.cfg.Get()
	key := strings.TrimSpace(p.keyFn(c))
	if key == "" {
		return nil, fmt.Errorf("%s: API key is not configured (add it in Settings or set the matching environment variable)", p.name)
	}
	base := strings.TrimRight(p.baseURLFn(c), "/")
	if base == "" {
		return nil, fmt.Errorf("%s: base URL is not configured", p.name)
	}

	reqCtx, watch := watchIdle(ctx, p.id, p.idleLimit())
	defer watch.stop()
	// stopped explains a failure that the caller or the idle watch caused.
	stopped := func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if reqCtx.Err() != nil {
			return context.Cause(reqCtx)
		}
		return nil
	}

	includeSO := true
	for attempt := 0; attempt < 4; attempt++ {
		watch.touch()
		bodyBytes, err := buildChatBody(req, includeSO, true)
		if err != nil {
			return nil, err
		}
		httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, base+"/chat/completions", bytes.NewReader(bodyBytes))
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Accept", "text/event-stream")
		httpReq.Header.Set("User-Agent", userAgent)
		httpReq.Header.Set("Authorization", "Bearer "+key)
		if p.headersFn != nil {
			for k, v := range p.headersFn(c, req.SessionID) {
				if v != "" {
					httpReq.Header.Set(k, v)
				}
			}
		}
		resp, err := http.DefaultClient.Do(httpReq)
		if err != nil {
			if serr := stopped(); serr != nil {
				return nil, serr
			}
			if attempt < 2 {
				if serr := sleepCtx(ctx, time.Duration(1500*(attempt+1))*time.Millisecond); serr != nil {
					return nil, serr
				}
				continue
			}
			return nil, fmt.Errorf("%s: request failed: %w", p.name, err)
		}

		body := watch.reader(resp.Body)
		if resp.StatusCode != http.StatusOK {
			raw, _ := io.ReadAll(io.LimitReader(body, 64<<10))
			resp.Body.Close()
			if serr := stopped(); serr != nil {
				return nil, serr
			}
			low := strings.ToLower(string(raw))
			if resp.StatusCode == http.StatusBadRequest && includeSO && strings.Contains(low, "stream_options") {
				includeSO = false
				continue
			}
			if (resp.StatusCode == 429 || resp.StatusCode >= 500) && attempt < 2 {
				wait := time.Duration(1500*(attempt+1)) * time.Millisecond
				if ra := parseRetryAfter(resp.Header.Get("Retry-After")); ra > 0 && ra < 10*time.Second {
					wait = ra
				}
				if serr := sleepCtx(ctx, wait); serr != nil {
					return nil, serr
				}
				continue
			}
			return nil, newAPIError(p.id, resp.StatusCode, raw)
		}

		ct := strings.ToLower(resp.Header.Get("Content-Type"))
		if strings.Contains(ct, "text/event-stream") {
			res, perr := parseSSEStream(p.id, body, h)
			resp.Body.Close()
			if perr != nil {
				if serr := stopped(); serr != nil {
					return nil, serr
				}
				return nil, perr
			}
			return res, nil
		}

		raw, rerr := io.ReadAll(io.LimitReader(body, 32<<20))
		resp.Body.Close()
		if rerr != nil {
			if serr := stopped(); serr != nil {
				return nil, serr
			}
			return nil, fmt.Errorf("%s: read response: %w", p.name, rerr)
		}
		if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("data:")) {
			return parseSSEStream(p.id, bytes.NewReader(raw), h)
		}
		return parseCompletionJSON(p.id, raw, h)
	}
	return nil, fmt.Errorf("%s: request failed after retries", p.name)
}

type apiUsage struct {
	PromptTokens            int `json:"prompt_tokens"`
	CompletionTokens        int `json:"completion_tokens"`
	TotalTokens             int `json:"total_tokens"`
	CompletionTokensDetails *struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
	Cost *float64 `json:"cost"`
}

func (u *apiUsage) toModel() model.Usage {
	if u == nil {
		return model.Usage{}
	}
	out := model.Usage{PromptTokens: u.PromptTokens, CompletionTokens: u.CompletionTokens, TotalTokens: u.TotalTokens}
	if out.TotalTokens == 0 {
		out.TotalTokens = out.PromptTokens + out.CompletionTokens
	}
	if u.CompletionTokensDetails != nil {
		out.ReasoningTokens = u.CompletionTokensDetails.ReasoningTokens
	}
	if u.Cost != nil {
		out.Cost = *u.Cost
	}
	return out
}

func contentToString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		var b strings.Builder
		for _, item := range t {
			if m, ok := item.(map[string]any); ok {
				if s, ok := m["text"].(string); ok {
					b.WriteString(s)
				}
			}
		}
		return b.String()
	default:
		return ""
	}
}

type streamToolDelta struct {
	Index    int    `json:"index"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type streamChunk struct {
	Choices []struct {
		Index int `json:"index"`
		Delta struct {
			Content          any               `json:"content"`
			Reasoning        string            `json:"reasoning"`
			ReasoningContent string            `json:"reasoning_content"`
			ToolCalls        []streamToolDelta `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *apiUsage `json:"usage"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    any    `json:"code"`
	} `json:"error"`
}

type toolAcc struct {
	id   string
	name strings.Builder
	args strings.Builder
}

type completionAccumulator struct {
	provider  string
	content   strings.Builder
	reasoning strings.Builder
	tools     map[int]*toolAcc
	finish    string
	usage     model.Usage
	hasUsage  bool
}

func newAccumulator(provider string) *completionAccumulator {
	return &completionAccumulator{provider: provider, tools: map[int]*toolAcc{}}
}

func (a *completionAccumulator) addChunk(ch *streamChunk, h ChatHandler) error {
	if ch.Error != nil && (ch.Error.Message != "" || ch.Error.Type != "") {
		return &APIError{Provider: a.provider, Status: 0, Message: ch.Error.Message}
	}
	if ch.Usage != nil {
		a.usage = ch.Usage.toModel()
		a.hasUsage = true
	}
	for _, choice := range ch.Choices {
		if choice.Delta.Content != nil {
			if txt := contentToString(choice.Delta.Content); txt != "" {
				a.content.WriteString(txt)
				if h.OnText != nil {
					h.OnText(txt)
				}
			}
		}
		rd := choice.Delta.Reasoning
		if rd == "" {
			rd = choice.Delta.ReasoningContent
		}
		if rd != "" {
			a.reasoning.WriteString(rd)
			if h.OnReasoning != nil {
				h.OnReasoning(rd)
			}
		}
		for _, tc := range choice.Delta.ToolCalls {
			acc := a.tools[tc.Index]
			if acc == nil {
				acc = &toolAcc{}
				a.tools[tc.Index] = acc
			}
			if tc.ID != "" {
				acc.id = tc.ID
			}
			if tc.Function.Name != "" {
				acc.name.WriteString(tc.Function.Name)
			}
			if tc.Function.Arguments != "" {
				acc.args.WriteString(tc.Function.Arguments)
			}
		}
		if choice.FinishReason != nil && *choice.FinishReason != "" {
			a.finish = *choice.FinishReason
		}
	}
	return nil
}

func (a *completionAccumulator) result() *ChatResult {
	res := &ChatResult{
		Content:      a.content.String(),
		Reasoning:    a.reasoning.String(),
		Usage:        a.usage,
		FinishReason: a.finish,
	}
	indices := make([]int, 0, len(a.tools))
	for i := range a.tools {
		indices = append(indices, i)
	}
	sort.Ints(indices)
	for n, i := range indices {
		acc := a.tools[i]
		name := strings.TrimSpace(acc.name.String())
		if name == "" {
			continue
		}
		id := acc.id
		if id == "" {
			id = fmt.Sprintf("call_%d", n+1)
		}
		args := strings.TrimSpace(acc.args.String())
		if args == "" {
			args = "{}"
		}
		res.ToolCalls = append(res.ToolCalls, model.ToolCall{ID: id, Name: name, Arguments: args})
	}
	if res.FinishReason == "" && len(res.ToolCalls) > 0 {
		res.FinishReason = "tool_calls"
	}
	return res
}

func parseSSEStream(provider string, r io.Reader, h ChatHandler) (*ChatResult, error) {
	acc := newAccumulator(provider)
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	var dataLines []string
	done := false

	process := func() error {
		if len(dataLines) == 0 {
			return nil
		}
		payload := strings.TrimSpace(strings.Join(dataLines, "\n"))
		dataLines = dataLines[:0]
		if payload == "" {
			return nil
		}
		if payload == "[DONE]" {
			done = true
			return nil
		}
		var ch streamChunk
		if err := json.Unmarshal([]byte(payload), &ch); err != nil {
			// Some gateways emit keep-alive JSON that is not a chunk; ignore only if it has no choices.
			if strings.Contains(payload, "\"choices\"") {
				return fmt.Errorf("%s: decode stream chunk: %w", provider, err)
			}
			return nil
		}
		return acc.addChunk(&ch, h)
	}

	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if err := process(); err != nil {
				return nil, err
			}
			if done {
				break
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue // comment / keep-alive (e.g. OpenRouter "PROCESSING")
		}
		if strings.HasPrefix(line, "data:") {
			d := strings.TrimPrefix(line, "data:")
			d = strings.TrimPrefix(d, " ")
			dataLines = append(dataLines, d)
		}
		// event:, id:, retry: lines are ignored.
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("%s: stream read error: %w", provider, err)
	}
	if !done {
		if err := process(); err != nil {
			return nil, err
		}
	}
	if !done && acc.finish == "" {
		// Neither [DONE] nor a finish_reason: the connection dropped mid-reply.
		// Treating it as complete would store a cut-off answer or run a tool call
		// with partial arguments.
		return nil, &APIError{Provider: provider, Message: "the response stream ended before the reply was complete; try again"}
	}
	return acc.result(), nil
}

func parseCompletionJSON(provider string, raw []byte, h ChatHandler) (*ChatResult, error) {
	var comp struct {
		Choices []struct {
			Message struct {
				Content          any    `json:"content"`
				Reasoning        string `json:"reasoning"`
				ReasoningContent string `json:"reasoning_content"`
				ToolCalls        []struct {
					ID       string `json:"id"`
					Type     string `json:"type"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage *apiUsage `json:"usage"`
		Error *struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &comp); err != nil {
		return nil, &APIError{Provider: provider, Status: 0, Message: "unexpected non-JSON response", Body: string(raw)}
	}
	if comp.Error != nil && comp.Error.Message != "" {
		return nil, &APIError{Provider: provider, Status: 0, Message: comp.Error.Message}
	}
	if len(comp.Choices) == 0 {
		return nil, &APIError{Provider: provider, Status: 0, Message: "response contained no choices", Body: string(raw)}
	}
	ch := comp.Choices[0]
	res := &ChatResult{FinishReason: ch.FinishReason}
	if comp.Usage != nil {
		res.Usage = comp.Usage.toModel()
	}
	text := contentToString(ch.Message.Content)
	res.Content = text
	res.Reasoning = ch.Message.Reasoning
	if res.Reasoning == "" {
		res.Reasoning = ch.Message.ReasoningContent
	}
	if text != "" && h.OnText != nil {
		h.OnText(text)
	}
	if res.Reasoning != "" && h.OnReasoning != nil {
		h.OnReasoning(res.Reasoning)
	}
	for i, tc := range ch.Message.ToolCalls {
		name := strings.TrimSpace(tc.Function.Name)
		if name == "" {
			continue
		}
		id := tc.ID
		if id == "" {
			id = fmt.Sprintf("call_%d", i+1)
		}
		args := strings.TrimSpace(tc.Function.Arguments)
		if args == "" {
			args = "{}"
		}
		res.ToolCalls = append(res.ToolCalls, model.ToolCall{ID: id, Name: name, Arguments: args})
	}
	return res, nil
}

// ---- Models ----

func (p *OpenAIProvider) Models(ctx context.Context) ([]model.ModelInfo, error) {
	p.modelsMu.Lock()
	if p.modelsCache != nil && time.Since(p.modelsAt) < 10*time.Minute {
		out := append([]model.ModelInfo(nil), p.modelsCache...)
		p.modelsMu.Unlock()
		return out, nil
	}
	p.modelsMu.Unlock()

	c := p.cfg.Get()
	base := strings.TrimRight(p.baseURLFn(c), "/")
	key := strings.TrimSpace(p.keyFn(c))
	var models []model.ModelInfo
	var lastErr error

	if base != "" {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
		if err == nil {
			req.Header.Set("Accept", "application/json")
			req.Header.Set("User-Agent", userAgent)
			if key != "" {
				req.Header.Set("Authorization", "Bearer "+key)
			}
			if p.headersFn != nil {
				for k, v := range p.headersFn(c, "") {
					if v != "" {
						req.Header.Set(k, v)
					}
				}
			}
			if resp, derr := http.DefaultClient.Do(req); derr == nil {
				raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
				resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					if ms, perr := p.parseModelsFn(raw, p.id, c); perr == nil {
						models = ms
					} else {
						lastErr = perr
					}
				} else {
					lastErr = newAPIError(p.id, resp.StatusCode, raw)
				}
			} else {
				lastErr = derr
			}
		} else {
			lastErr = err
		}
	}
	if len(models) == 0 && p.fallbackModelsFn != nil {
		models = p.fallbackModelsFn(c)
	}
	if len(models) == 0 && lastErr != nil {
		return nil, lastErr
	}
	for i := range models {
		models[i].Provider = p.id
		if models[i].Ref == "" {
			models[i].Ref = p.id + "/" + models[i].ID
		}
	}
	if models == nil {
		models = []model.ModelInfo{}
	}
	p.modelsMu.Lock()
	p.modelsCache = append([]model.ModelInfo(nil), models...)
	p.modelsAt = time.Now()
	p.modelsMu.Unlock()
	return append([]model.ModelInfo(nil), models...), nil
}

// ResetModelCache forces the next Models call to refetch.
func (p *OpenAIProvider) ResetModelCache() {
	p.modelsMu.Lock()
	p.modelsCache = nil
	p.modelsAt = time.Time{}
	p.modelsMu.Unlock()
}

type genericModelsResponse struct {
	Data []struct {
		ID            string `json:"id"`
		Name          string `json:"name"`
		ContextLength int    `json:"context_length"`
		Type          string `json:"type"`
	} `json:"data"`
}

func (p *OpenAIProvider) Usage(ctx context.Context) (*model.ProviderUsage, error) {
	if p.usageFn == nil {
		return &model.ProviderUsage{Provider: p.id, Name: p.name, Configured: true, Note: p.note}, nil
	}
	return p.usageFn(ctx, p, p.cfg.Get())
}

var errNoUsage = errors.New("usage not supported")
