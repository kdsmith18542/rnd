package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/keith/rnd/internal/config"
	"github.com/keith/rnd/internal/events"
	"github.com/keith/rnd/internal/llm"
	"github.com/keith/rnd/internal/model"
	"github.com/keith/rnd/internal/research"
	"github.com/keith/rnd/internal/store"
)

const fakeArxivFeed = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom" xmlns:arxiv="http://arxiv.org/schemas/atom">
  <entry>
    <id>http://arxiv.org/abs/2401.00077v1</id>
    <title>Grounded Paper</title>
    <summary>Grounded abstract about retrieval for code.</summary>
    <published>2024-03-03T00:00:00Z</published>
    <author><name>Dana Researcher</name></author>
  </entry>
</feed>`

type scriptedProvider struct {
	id       string
	mu       sync.Mutex
	script   []*llm.ChatResult
	calls    int
	requests []llm.ChatRequest
	block    bool
	models   []model.ModelInfo
}

func (p *scriptedProvider) ID() string   { return p.id }
func (p *scriptedProvider) Name() string { return "Scripted" }
func (p *scriptedProvider) Configured() bool {
	return true
}
func (p *scriptedProvider) Models(ctx context.Context) ([]model.ModelInfo, error) {
	if p.models != nil {
		return p.models, nil
	}
	return []model.ModelInfo{{Ref: p.id + "/chat", Provider: p.id, ID: "chat", ContextLength: 128000}}, nil
}
func (p *scriptedProvider) Usage(ctx context.Context) (*model.ProviderUsage, error) {
	return &model.ProviderUsage{Provider: p.id, Configured: true}, nil
}
func (p *scriptedProvider) Chat(ctx context.Context, req llm.ChatRequest, h llm.ChatHandler) (*llm.ChatResult, error) {
	if p.block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.requests = append(p.requests, req)
	if p.calls >= len(p.script) {
		return &llm.ChatResult{Content: "done"}, nil
	}
	res := p.script[p.calls]
	p.calls++
	if h.OnText != nil && res.Content != "" {
		h.OnText(res.Content)
	}
	return res, nil
}

type testEnv struct {
	t           *testing.T
	cfg         *config.Manager
	store       *store.Store
	research    *research.Service
	reg         *llm.Registry
	hub         *events.Hub
	runner      *Runner
	prov        *scriptedProvider
	project     *model.Project
	rootDir     string
	projectDir  string
	arxivServer *httptest.Server
	arxivHits   atomic.Int64
}

func newTestEnv(t *testing.T, script ...*llm.ChatResult) *testEnv {
	t.Helper()
	t.Setenv("RND_CONFIG_DIR", t.TempDir())
	t.Setenv("RND_DATA_DIR", t.TempDir())
	for _, k := range []string{"SEMANTIC_SCHOLAR_API_KEY", "OPENCODE_API_KEY", "OPENROUTER_API_KEY", "MIMO_API_KEY", "RND_ENABLE_MOCK", "RND_DEFAULT_MODEL"} {
		t.Setenv(k, "")
	}
	cfg, err := config.LoadManager()
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	env := &testEnv{t: t, cfg: cfg, store: st}

	env.arxivServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		env.arxivHits.Add(1)
		w.Header().Set("Content-Type", "application/atom+xml")
		fmt.Fprint(w, fakeArxivFeed)
	}))
	t.Cleanup(env.arxivServer.Close)

	rs := research.New(cfg, st)
	rs.ArxivBaseURL = env.arxivServer.URL
	env.research = rs

	env.reg = llm.NewRegistry(cfg)
	env.prov = &scriptedProvider{id: "fake", script: script}
	env.reg.Register(env.prov)
	env.hub = events.NewHub()
	env.runner = NewRunner(st, rs, env.reg, cfg, env.hub)

	env.rootDir = t.TempDir()
	env.projectDir = filepath.Join(env.rootDir, "proj")
	if err := os.MkdirAll(filepath.Join(env.projectDir, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(env.projectDir, "README.md"), "# Demo Project\n\nA demo coding project about compilers.\n")
	writeFile(t, filepath.Join(env.projectDir, "AGENTS.md"), "# Agent notes\n\nKeep designs grounded in evidence.\n")
	writeFile(t, filepath.Join(env.projectDir, "docs", "notes.md"), "design notes line one\nsecond line about retrieval\n")
	writeFile(t, filepath.Join(env.rootDir, "secret.txt"), "TOPSECRET")

	pr, err := st.CreateProject(env.projectDir, "Demo Project")
	if err != nil {
		t.Fatal(err)
	}
	env.project = pr
	return env
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (e *testEnv) newSession(modelRef string) *model.Session {
	e.t.Helper()
	sess := &model.Session{ProjectID: e.project.ID, Title: "New research session", Model: modelRef}
	if err := e.store.CreateSession(sess); err != nil {
		e.t.Fatal(err)
	}
	return sess
}

func (e *testEnv) collectEvents() (*[]model.Event, func()) {
	ch, unsub := e.hub.Subscribe()
	var mu sync.Mutex
	var out []model.Event
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ev := range ch {
			mu.Lock()
			out = append(out, ev)
			mu.Unlock()
		}
	}()
	return &out, func() {
		unsub()
		<-done
	}
}

func eventTypes(events []model.Event) map[string]int {
	m := map[string]int{}
	for _, ev := range events {
		m[ev.Type]++
	}
	return m
}

func TestRunWritesDocumentThroughWriteDocument(t *testing.T) {
	env := newTestEnv(t,
		&llm.ChatResult{
			Content: "I'll draft the plan.",
			ToolCalls: []model.ToolCall{{
				ID:        "call_1",
				Name:      "write_document",
				Arguments: `{"title":"RAG Plan","kind":"plan","content":"# RAG Plan\n\nA grounded plan."}`,
			}},
			Usage: model.Usage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15},
		},
		&llm.ChatResult{Content: "Plan saved to Documents.", Usage: model.Usage{PromptTokens: 20, CompletionTokens: 6, TotalTokens: 26}},
	)
	sess := env.newSession("fake/chat")
	evs, stop := env.collectEvents()

	if err := env.runner.Run(context.Background(), sess.ID, "Draft a plan for retrieval in our compiler"); err != nil {
		t.Fatalf("run: %v", err)
	}
	stop()

	if env.prov.calls != 2 {
		t.Fatalf("provider calls = %d, want 2", env.prov.calls)
	}
	// The second request must include the assistant tool call and the tool result.
	if len(env.prov.requests) != 2 {
		t.Fatalf("requests = %d", len(env.prov.requests))
	}
	msgs := env.prov.requests[1].Messages
	var sawToolResult bool
	for _, m := range msgs {
		if m.Role == "tool" && m.ToolCallID == "call_1" && strings.Contains(m.Content, `"document_id"`) && strings.Contains(m.Content, `"ok":true`) {
			sawToolResult = true
		}
	}
	if !sawToolResult {
		t.Fatalf("second request missing tool result: %+v", msgs)
	}
	if len(env.prov.requests[1].Tools) < 10 {
		t.Fatalf("expected research/document tools in request, got %d", len(env.prov.requests[1].Tools))
	}

	// Stored messages: user, assistant(tool call), tool, assistant(final).
	stored, err := env.store.ListMessages(sess.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	roles := make([]string, 0, len(stored))
	for _, m := range stored {
		roles = append(roles, m.Role)
	}
	if strings.Join(roles, ",") != "user,assistant,tool,assistant" {
		t.Fatalf("stored roles = %v", roles)
	}
	if stored[2].Name != "write_document" || stored[2].ToolCallID != "call_1" {
		t.Fatalf("tool message = %+v", stored[2])
	}
	if stored[1].Usage == nil || stored[1].Usage.TotalTokens != 15 {
		t.Fatalf("usage not persisted: %+v", stored[1].Usage)
	}

	// Document persisted.
	docs, err := env.store.ListDocuments(env.project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 1 || docs[0].Title != "RAG Plan" || docs[0].Kind != model.DocKindPlan || docs[0].Filename != "rag-plan.md" {
		t.Fatalf("docs = %+v", docs)
	}
	full, _ := env.store.GetDocument(docs[0].ID)
	if full == nil || !strings.Contains(full.Content, "A grounded plan.") || full.SessionID != sess.ID {
		t.Fatalf("document = %+v", full)
	}

	// Session got auto-titled.
	updated, _ := env.store.GetSession(sess.ID)
	if updated.Title != "Draft a plan for retrieval in our compiler" {
		t.Fatalf("session title = %q", updated.Title)
	}

	// Events.
	types := eventTypes(*evs)
	for _, want := range []string{"message", "text.delta", "tool.started", "tool.finished", "document.updated", "session.status", "session.updated", "usage"} {
		if types[want] == 0 {
			t.Errorf("missing event type %q (have %v)", want, types)
		}
	}
	var docTitle string
	for _, ev := range *evs {
		if ev.Type == "document.updated" {
			if d, ok := ev.Data["document"].(map[string]any); ok {
				docTitle, _ = d["title"].(string)
			}
		}
	}
	if docTitle != "RAG Plan" {
		t.Fatalf("document.updated title = %q", docTitle)
	}

	// The analyst never writes into the project folder.
	entries, _ := os.ReadDir(env.projectDir)
	if len(entries) != 3 { // docs/, README.md, AGENTS.md
		t.Fatalf("project dir unexpectedly changed: %v", entries)
	}
}

func TestResearchToolCallsFakeArxiv(t *testing.T) {
	env := newTestEnv(t,
		&llm.ChatResult{ToolCalls: []model.ToolCall{{ID: "c1", Name: "research_search", Arguments: `{"query":"grounded topic","sources":["arxiv"],"limit":3}`}}},
		&llm.ChatResult{Content: "I found Grounded Paper."},
	)
	sess := env.newSession("fake/chat")
	if err := env.runner.Run(context.Background(), sess.ID, "look up grounded work"); err != nil {
		t.Fatal(err)
	}
	stored, _ := env.store.ListMessages(sess.ID, 0)
	if len(stored) != 4 || stored[2].Role != "tool" || stored[2].Name != "research_search" {
		t.Fatalf("stored = %+v", stored)
	}
	out := stored[2].Content
	if !strings.Contains(out, "arxiv:2401.00077") || !strings.Contains(out, "Grounded Paper") || !strings.Contains(out, `"count":1`) {
		t.Fatalf("research_search output = %s", out)
	}
	if env.arxivHits.Load() == 0 {
		t.Fatal("expected fake arXiv backend to be called")
	}
	saved, err := env.store.GetPaperByAlias("arxiv:2401.00077")
	if err != nil || saved.Title != "Grounded Paper" {
		t.Fatalf("paper not stored: %+v, %v", saved, err)
	}
	// System prompt for the second call advertises the research library section.
	sys := env.prov.requests[1].Messages[0].Content
	if !strings.Contains(sys, "Project research library") || !strings.Contains(sys, "README") || !strings.Contains(sys, "Demo Project") {
		t.Fatalf("system prompt missing context: %s", sys[:200])
	}
}

func TestProjectToolsAreReadOnlyAndConfined(t *testing.T) {
	calls := []model.ToolCall{
		{ID: "c1", Name: "project_read", Arguments: `{"path":"docs/notes.md"}`},
		{ID: "c2", Name: "project_read", Arguments: `{"path":"../secret.txt"}`},
		{ID: "c3", Name: "project_read", Arguments: `{"path":"/etc/passwd"}`},
		{ID: "c4", Name: "project_files", Arguments: `{"glob":"**/*.md"}`},
		{ID: "c5", Name: "project_search", Arguments: `{"pattern":"TOPSECRET"}`},
		{ID: "c6", Name: "project_search", Arguments: `{"pattern":"retrieval","glob":"*.md"}`},
		{ID: "c7", Name: "project_files", Arguments: `{"glob":"README*"}`},
	}
	env := newTestEnv(t,
		&llm.ChatResult{ToolCalls: calls},
		&llm.ChatResult{Content: "Reviewed the project."},
	)
	sess := env.newSession("fake/chat")
	if err := env.runner.Run(context.Background(), sess.ID, "inspect project"); err != nil {
		t.Fatal(err)
	}
	stored, _ := env.store.ListMessages(sess.ID, 0)
	results := map[string]string{}
	for _, m := range stored {
		if m.Role == "tool" {
			results[m.ToolCallID] = m.Content
		}
	}
	if !strings.Contains(results["c1"], "design notes line one") || !strings.Contains(results["c1"], "docs/notes.md") {
		t.Fatalf("c1 read output = %q", results["c1"])
	}
	for _, id := range []string{"c2", "c3"} {
		if !strings.HasPrefix(results[id], "Error:") || strings.Contains(results[id], "TOPSECRET") || strings.Contains(results[id], "root:") {
			t.Fatalf("%s should be denied, got %q", id, results[id])
		}
	}
	if !strings.Contains(results["c4"], "README.md") || !strings.Contains(results["c4"], "docs/notes.md") || strings.Contains(results["c4"], "secret.txt") {
		t.Fatalf("c4 files = %q", results["c4"])
	}
	if !strings.Contains(results["c7"], "README.md") || strings.Contains(results["c7"], "notes.md") || strings.Contains(results["c7"], "AGENTS.md") {
		t.Fatalf("c7 glob = %q", results["c7"])
	}
	var c5 struct {
		Count int      `json:"count"`
		Lines []string `json:"lines"`
	}
	if err := json.Unmarshal([]byte(results["c5"]), &c5); err != nil || c5.Count != 0 {
		t.Fatalf("c5 search outside project leaked? %q (err %v)", results["c5"], err)
	}
	if !strings.Contains(results["c6"], "docs/notes.md:2:") {
		t.Fatalf("c6 search = %q", results["c6"])
	}

	// There are deliberately no code-editing or shell tools.
	tb := NewToolbox(env.store, env.research)
	for _, forbidden := range []string{"bash", "shell", "edit", "write_file", "write", "apply_patch", "delete_file"} {
		if tb.Get(forbidden) != nil {
			t.Errorf("toolbox must not contain coding tool %q", forbidden)
		}
	}
	wantTools := []string{"research_search", "research_paper", "research_citations", "research_references", "research_recommend", "research_fulltext", "library_save", "library_list", "library_note", "project_files", "project_read", "project_search", "write_document", "read_document", "list_documents"}
	for _, name := range wantTools {
		if tb.Get(name) == nil {
			t.Errorf("missing expected tool %q", name)
		}
	}
	if len(tb.Order) != len(wantTools) {
		t.Errorf("tool count = %d, want %d (%v)", len(tb.Order), len(wantTools), tb.Order)
	}
}

func TestSystemPromptCompoundsLibraryAndDocuments(t *testing.T) {
	env := newTestEnv(t)
	pid, err := env.store.SavePaper(&model.Paper{Title: "Compounding Paper", ArxivID: "2401.00009", Year: 2024, CitationCnt: 4})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.store.AddToLibrary(env.project.ID, pid, "reading", "rag,memory"); err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.AddNote(env.project.ID, pid, "Key finding: iterative retrieval beats single-shot by 6 points."); err != nil {
		t.Fatal(err)
	}
	doc := &model.Document{ProjectID: env.project.ID, Title: "Previous Design Doc", Kind: model.DocKindDesign, Content: "# v1"}
	if err := env.store.SaveDocument(doc); err != nil {
		t.Fatal(err)
	}
	sess := env.newSession("fake/chat")
	sys := env.runner.buildSystemPrompt(sess, env.project)
	for _, want := range []string{"Compounding Paper", "arxiv:2401.00009", "iterative retrieval beats single-shot", "Previous Design Doc", doc.ID, "Keep designs grounded in evidence", "A demo coding project about compilers"} {
		if !strings.Contains(sys, want) {
			t.Errorf("system prompt missing %q", want)
		}
	}
	if !strings.Contains(sys, "do NOT write or modify production code") && !strings.Contains(sys, "You do NOT write or modify production code") {
		t.Error("system prompt should forbid code changes")
	}
}

func TestValidateAndInterrupt(t *testing.T) {
	env := newTestEnv(t)
	sess := env.newSession("fake/chat")

	if err := env.runner.Start(sess.ID, "   "); err == nil || !strings.Contains(err.Error(), "prompt is empty") {
		t.Fatalf("empty prompt err = %v", err)
	}
	if err := env.runner.Start("ses_missing", "hello"); err == nil || !strings.Contains(err.Error(), "session not found") {
		t.Fatalf("missing session err = %v", err)
	}
	locked := env.newSession("openrouter/vendor/model")
	if err := env.runner.Start(locked.ID, "hello"); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("unconfigured model err = %v", err)
	}
	nomodel := env.newSession("")
	if err := env.runner.Start(nomodel.ID, "hello"); err == nil || !strings.Contains(err.Error(), "no model selected") {
		t.Fatalf("no model err = %v", err)
	}

	// Interrupting a blocking provider yields an idle/interrupted status and leaves the runner free.
	env.prov.block = true
	evs, stop := env.collectEvents()
	if err := env.runner.Start(sess.ID, "long running task"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for !env.runner.IsRunning(sess.ID) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if err := env.runner.Start(sess.ID, "second prompt"); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("expected already running error, got %v", err)
	}
	if !env.runner.Interrupt(sess.ID) {
		t.Fatal("Interrupt returned false for a running session")
	}
	for env.runner.IsRunning(sess.ID) && time.Now().Before(deadline.Add(2*time.Second)) {
		time.Sleep(5 * time.Millisecond)
	}
	if env.runner.IsRunning(sess.ID) {
		t.Fatal("session still running after interrupt")
	}
	stop()
	foundInterrupted := false
	for _, ev := range *evs {
		if ev.Type == "session.status" && ev.Data["status"] == "idle" {
			if intr, _ := ev.Data["interrupted"].(bool); intr {
				foundInterrupted = true
			}
		}
	}
	if !foundInterrupted {
		t.Fatalf("expected interrupted idle status, events: %v", eventTypes(*evs))
	}
	// The user prompt was persisted before the interruption.
	msgs, _ := env.store.ListMessages(sess.ID, 0)
	if len(msgs) != 1 || msgs[0].Role != "user" || msgs[0].Content != "long running task" {
		t.Fatalf("messages after interrupt = %+v", msgs)
	}
}

func TestConvertMessagesRepairsToolPairs(t *testing.T) {
	msgs := []*model.Message{
		{ID: 1, Role: "user", Content: "hi"},
		{ID: 2, Role: "assistant", ToolCalls: []model.ToolCall{{ID: "a", Name: "list_documents", Arguments: "{}"}, {ID: "b", Name: "library_list", Arguments: "{}"}}},
		{ID: 3, Role: "tool", ToolCallID: "a", Name: "list_documents", Content: `{"count":0}`},
		{ID: 4, Role: "tool", ToolCallID: "orphan", Name: "x", Content: "orphan"},
		{ID: 5, Role: "assistant", Content: "   "},
		{ID: 6, Role: "assistant", Content: "final"},
	}
	out := convertMessages(msgs)
	if len(out) != 5 {
		t.Fatalf("converted %d messages: %+v", len(out), out)
	}
	if out[0].Role != "user" || out[1].Role != "assistant" || len(out[1].ToolCalls) != 2 {
		t.Fatalf("out[1] = %+v", out[1])
	}
	if out[2].Role != "tool" || out[2].ToolCallID != "a" {
		t.Fatalf("out[2] = %+v", out[2])
	}
	if out[3].Role != "tool" || out[3].ToolCallID != "b" || !strings.Contains(out[3].Content, "interrupted") {
		t.Fatalf("missing synthetic tool result: %+v", out[3])
	}
	if out[4].Role != "assistant" || out[4].Content != "final" {
		t.Fatalf("out[4] = %+v", out[4])
	}
}

func TestCompactionTriggersAndSummarizes(t *testing.T) {
	summary := &llm.ChatResult{Content: "## Summary\nUser wants a plan. Paper arxiv:2401.00077 discussed."}
	env := newTestEnv(t, summary, &llm.ChatResult{Content: "continuing with the summary"})
	env.prov.models = []model.ModelInfo{{Ref: "fake/chat", Provider: "fake", ID: "chat", ContextLength: 8000}}
	sess := env.newSession("fake/chat")
	// Seed a long conversation (> 70% of 8000 tokens ≈ 5600 tokens ≈ 22k chars).
	for i := 0; i < 6; i++ {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		if err := env.store.AddMessage(&model.Message{SessionID: sess.ID, Role: role, Content: fmt.Sprintf("message %d: %s", i, strings.Repeat("research context ", 220))}); err != nil {
			t.Fatal(err)
		}
	}
	if err := env.runner.Run(context.Background(), sess.ID, "now write the plan"); err != nil {
		t.Fatal(err)
	}
	if env.prov.calls < 2 {
		t.Fatalf("expected a compaction call plus the main call, calls=%d", env.prov.calls)
	}
	// First call is compaction (no tools, user transcript); second is the main call with summary.
	first := env.prov.requests[0]
	if len(first.Tools) != 0 || len(first.Messages) != 2 || !strings.Contains(first.Messages[0].Content, "compress research conversations") {
		t.Fatalf("first call was not compaction: %+v", first.Messages[0].Role)
	}
	second := env.prov.requests[1]
	joined := ""
	for _, m := range second.Messages {
		joined += m.Role + ":" + m.Content + "\n"
	}
	if !strings.Contains(joined, "Summary of earlier conversation") || !strings.Contains(joined, "User wants a plan") || !strings.Contains(joined, "now write the plan") {
		t.Fatalf("compacted context missing summary or latest prompt: %s", joined[:300])
	}
	updated, _ := env.store.GetSession(sess.ID)
	if updated.Summary == "" || updated.SummaryUpto == 0 {
		t.Fatalf("summary not persisted: %+v", updated)
	}
}
