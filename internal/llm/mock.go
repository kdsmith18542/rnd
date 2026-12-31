package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/kdsmith18542/rnd/internal/config"
	"github.com/kdsmith18542/rnd/internal/model"
)

// MockProvider is an offline provider used for tests and for demoing the app
// without API keys. It never makes network calls.
type MockProvider struct {
	cfg *config.Manager
}

func newMock(cfg *config.Manager) *MockProvider { return &MockProvider{cfg: cfg} }

func (m *MockProvider) ID() string           { return "mock" }
func (m *MockProvider) Name() string         { return "Mock (offline demo)" }
func (m *MockProvider) BaseURL() string      { return "" }
func (m *MockProvider) UsageSupported() bool { return false }
func (m *MockProvider) Note() string {
	return "Offline demo provider. Enable with RND_ENABLE_MOCK=1 or enable_mock=true in config."
}
func (m *MockProvider) Configured() bool { return m.cfg.Get().EnableMock }

func (m *MockProvider) Models(ctx context.Context) ([]model.ModelInfo, error) {
	return []model.ModelInfo{
		{Ref: "mock/echo", Provider: "mock", ID: "echo", Name: "Mock: Echo", ContextLength: 128000},
		{Ref: "mock/analyst", Provider: "mock", ID: "analyst", Name: "Mock: R&D analyst (tools demo)", ContextLength: 128000},
	}, nil
}

func (m *MockProvider) Usage(ctx context.Context) (*model.ProviderUsage, error) {
	return &model.ProviderUsage{Provider: "mock", Name: m.Name(), Configured: true, Note: "Mock provider has no quota."}, nil
}

func mockEstimateTokens(msgs []model.Message) int {
	n := 0
	for _, x := range msgs {
		n += len(x.Content) + len(x.Reasoning)
		for _, tc := range x.ToolCalls {
			n += len(tc.Name) + len(tc.Arguments)
		}
	}
	return n/4 + 8*len(msgs)
}

func streamMockText(ctx context.Context, text string, h ChatHandler) error {
	if text == "" {
		return nil
	}
	words := strings.SplitAfter(text, " ")
	var buf strings.Builder
	for i, w := range words {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		buf.WriteString(w)
		if i%4 == 3 || i == len(words)-1 {
			if h.OnText != nil {
				h.OnText(buf.String())
			}
			buf.Reset()
			if err := sleepCtx(ctx, 10*time.Millisecond); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *MockProvider) Chat(ctx context.Context, req ChatRequest, h ChatHandler) (*ChatResult, error) {
	if !m.Configured() {
		return nil, fmt.Errorf("mock provider is disabled (set RND_ENABLE_MOCK=1 to enable it)")
	}
	var last *model.Message
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role != "system" {
			last = &req.Messages[i]
			break
		}
	}
	if last == nil {
		return nil, fmt.Errorf("mock: no messages")
	}
	reasoning := "(mock) thinking about the next step…"
	if h.OnReasoning != nil {
		h.OnReasoning(reasoning)
	}
	usage := model.Usage{PromptTokens: mockEstimateTokens(req.Messages)}
	finish := func(res *ChatResult) (*ChatResult, error) {
		res.Reasoning = reasoning
		res.Usage = usage
		return res, nil
	}

	modelID := strings.ToLower(req.Model)
	lastUser := ""
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == "user" {
			lastUser = req.Messages[i].Content
			break
		}
	}

	// Echo model: plain streaming echo.
	if modelID == "echo" || strings.HasSuffix(modelID, "/echo") {
		text := "Echo: " + lastUser
		if err := streamMockText(ctx, text, h); err != nil {
			return nil, err
		}
		usage.CompletionTokens = len(text) / 4
		usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
		finishReason := "stop"
		return finish(&ChatResult{Content: text, FinishReason: finishReason})
	}

	// Analyst model: one tool call, then a final answer once the tool result arrives.
	if last.Role == "tool" {
		var text string
		switch last.Name {
		case "write_document":
			text = "I drafted the document and saved it to this project's Documents tab (offline mock response). Configure a cloud provider in Settings for a real, citation-grounded draft."
		case "research_search", "research_paper", "research_citations", "research_references", "research_recommend", "research_fulltext":
			text = "Here is a mock synthesis of the research tool output above. The tool call worked end to end; configure OpenCode Go, OpenRouter or MiMo in Settings to have a real analyst ground its synthesis in the literature."
		default:
			text = "Mock tool result received (" + last.Name + "). Configure a cloud provider in Settings for real analysis."
		}
		if err := streamMockText(ctx, text, h); err != nil {
			return nil, err
		}
		usage.CompletionTokens = len(text) / 4
		usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
		return finish(&ChatResult{Content: text, FinishReason: "stop"})
	}

	lower := strings.ToLower(lastUser)
	if last.Role == "user" && (strings.Contains(lower, "document") || strings.Contains(lower, "plan") || strings.Contains(lower, "design doc") || strings.Contains(lower, "paper")) {
		lead := "I'll draft a document for this and save it to the project.\n\n"
		if err := streamMockText(ctx, lead, h); err != nil {
			return nil, err
		}
		title := strings.TrimSpace(lastUser)
		if len(title) > 60 {
			title = title[:60] + "…"
		}
		kind := "plan"
		if strings.Contains(lower, "paper") {
			kind = "research_paper"
		} else if strings.Contains(lower, "design") {
			kind = "design_doc"
		}
		content := fmt.Sprintf("# %s\n\n> Draft generated by the offline mock provider (no cloud API call).\n\n## Objective\n%s\n\n## Context\nThis draft demonstrates the document pipeline. With a real provider configured, the analyst fills this in from papers stored in the project library and live research lookups.\n\n## Key findings\n- Replace with grounded findings and citations.\n\n## Proposed approach\n1. Describe the approach.\n2. List risks and open questions.\n\n## References\n- (cite papers by ID and title)\n", title, strings.TrimSpace(lastUser))
		args, _ := json.Marshal(map[string]any{"title": title, "kind": kind, "content": content})
		tc := model.ToolCall{ID: fmt.Sprintf("call_mock_%d", time.Now().UnixNano()), Name: "write_document", Arguments: string(args)}
		usage.CompletionTokens = len(lead) / 4
		usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
		return finish(&ChatResult{Content: lead, ToolCalls: []model.ToolCall{tc}, FinishReason: "tool_calls"})
	}
	if last.Role == "user" {
		lead := "Let me search the literature for this first.\n\n"
		if err := streamMockText(ctx, lead, h); err != nil {
			return nil, err
		}
		args, _ := json.Marshal(map[string]any{"query": lastUser, "limit": 3})
		tc := model.ToolCall{ID: fmt.Sprintf("call_mock_%d", time.Now().UnixNano()), Name: "research_search", Arguments: string(args)}
		usage.CompletionTokens = len(lead) / 4
		usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
		return finish(&ChatResult{Content: lead, ToolCalls: []model.ToolCall{tc}, FinishReason: "tool_calls"})
	}

	text := "Mock response: acknowledged."
	_ = streamMockText(ctx, text, h)
	usage.CompletionTokens = len(text) / 4
	usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	return finish(&ChatResult{Content: text, FinishReason: "stop"})
}
