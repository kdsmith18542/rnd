package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/keith/rnd/internal/config"
	"github.com/keith/rnd/internal/model"
	"github.com/keith/rnd/internal/research"
	"github.com/keith/rnd/internal/store"
)

const mcpArxivFeed = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <entry>
    <id>http://arxiv.org/abs/2401.00088v1</id>
    <title>MCP Paper</title>
    <summary>An abstract served by the fake arXiv server.</summary>
    <published>2024-04-04T00:00:00Z</published>
    <author><name>MCP Author</name></author>
  </entry>
</feed>`

type rpcResp struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  map[string]any  `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func newTestServer(t *testing.T) (*Server, *store.Store, *int64) {
	t.Helper()
	t.Setenv("RND_CONFIG_DIR", t.TempDir())
	t.Setenv("RND_DATA_DIR", t.TempDir())
	for _, k := range []string{"SEMANTIC_SCHOLAR_API_KEY", "OPENCODE_API_KEY", "OPENROUTER_API_KEY", "MIMO_API_KEY", "RND_ENABLE_MOCK"} {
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

	var hits int64
	arxiv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&hits, 1)
		w.Header().Set("Content-Type", "application/atom+xml")
		fmt.Fprint(w, mcpArxivFeed)
	}))
	t.Cleanup(arxiv.Close)

	rs := research.New(cfg, st)
	rs.ArxivBaseURL = arxiv.URL
	pr, err := st.CreateProject(t.TempDir(), "MCP Project")
	if err != nil {
		t.Fatal(err)
	}
	return New(st, rs, pr), st, &hits
}

func TestServeProtocol(t *testing.T) {
	srv, st, hits := newTestServer(t)
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"search_papers","arguments":{"query":"mcp topic","sources":["arxiv"],"limit":2}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"save_to_library","arguments":{"paper_id":"arxiv:2401.00088","status":"reading","tags":["mcp","search"],"note":"saved from MCP"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"add_library_note","arguments":{"paper_id":"arxiv:2401.00088","note":"second note"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"list_library","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"write_document","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"bogus/method"}`,
		`{"jsonrpc":"2.0","id":9,"method":"ping"}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := srv.Serve(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("serve: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 9 {
		t.Fatalf("got %d response lines (notification must not get one):\n%s", len(lines), out.String())
	}
	resps := make([]rpcResp, len(lines))
	for i, l := range lines {
		if err := json.Unmarshal([]byte(l), &resps[i]); err != nil {
			t.Fatalf("line %d is not JSON: %v (%q)", i, err, l)
		}
		if resps[i].JSONRPC != "2.0" {
			t.Errorf("line %d jsonrpc = %q", i, resps[i].JSONRPC)
		}
	}

	// initialize
	init := resps[0].Result
	if init["protocolVersion"] != "2025-06-18" {
		t.Errorf("protocolVersion = %v", init["protocolVersion"])
	}
	si, _ := init["serverInfo"].(map[string]any)
	if si["name"] != "rnd" {
		t.Errorf("serverInfo = %v", init["serverInfo"])
	}
	if _, ok := init["capabilities"].(map[string]any)["tools"]; !ok {
		t.Errorf("capabilities missing tools: %v", init["capabilities"])
	}

	// tools/list
	tools, _ := resps[1].Result["tools"].([]any)
	if len(tools) != 11 {
		t.Fatalf("tools = %d, want 11", len(tools))
	}
	names := map[string]bool{}
	for _, tl := range tools {
		m := tl.(map[string]any)
		names[m["name"].(string)] = true
		if m["inputSchema"] == nil {
			t.Errorf("tool %v has no inputSchema", m["name"])
		}
	}
	for _, want := range []string{"search_papers", "get_paper", "get_citations", "get_references", "get_recommendations", "get_fulltext", "save_to_library", "list_library", "add_library_note", "list_documents", "get_document"} {
		if !names[want] {
			t.Errorf("missing tool %q", want)
		}
	}
	for _, forbidden := range []string{"write_document", "bash", "edit", "write_file"} {
		if names[forbidden] {
			t.Errorf("unexpected tool %q exposed over MCP", forbidden)
		}
	}

	// tools/call search_papers
	if isErr, _ := resps[2].Result["isError"].(bool); isErr {
		t.Fatalf("search_papers returned error: %v", resps[2].Result)
	}
	searchText := toolText(resps[2].Result)
	if !strings.Contains(searchText, "arxiv:2401.00088") || !strings.Contains(searchText, "MCP Paper") || atomic.LoadInt64(hits) == 0 {
		t.Fatalf("search_papers text = %s (arxiv hits %d)", searchText, atomic.LoadInt64(hits))
	}

	// save + note + list
	if isErr, _ := resps[3].Result["isError"].(bool); isErr {
		t.Fatalf("save_to_library error: %s", toolText(resps[3].Result))
	}
	if isErr, _ := resps[4].Result["isError"].(bool); isErr {
		t.Fatalf("add_library_note error: %s", toolText(resps[4].Result))
	}
	listText := toolText(resps[5].Result)
	if !strings.Contains(listText, "saved from MCP") || !strings.Contains(listText, "second note") || !strings.Contains(listText, `"status":"reading"`) {
		t.Fatalf("list_library = %s", listText)
	}

	// unknown tool -> isError result
	if isErr, _ := resps[6].Result["isError"].(bool); !isErr {
		t.Fatalf("unknown tool should set isError: %v", resps[6].Result)
	}
	if !strings.Contains(toolText(resps[6].Result), "unknown tool") {
		t.Fatalf("unknown tool text = %s", toolText(resps[6].Result))
	}

	// bogus method -> JSON-RPC error
	if resps[7].Error == nil || resps[7].Error.Code != -32601 {
		t.Fatalf("bogus method response = %+v", resps[7])
	}
	// ping
	if resps[8].Error != nil || resps[8].Result == nil {
		t.Fatalf("ping response = %+v", resps[8])
	}

	// Project library really contains the saved paper.
	items, err := st.ListLibrary(srv.DefaultProject.ID)
	if err != nil || len(items) != 1 || len(items[0].Notes) != 2 || items[0].Status != "reading" {
		t.Fatalf("library = %+v, %v", items, err)
	}
}

func toolText(result map[string]any) string {
	content, _ := result["content"].([]any)
	if len(content) == 0 {
		return ""
	}
	m, _ := content[0].(map[string]any)
	s, _ := m["text"].(string)
	return s
}

func TestDocumentsAndProtocolVersionNegotiation(t *testing.T) {
	srv, st, _ := newTestServer(t)
	doc := &model.Document{ProjectID: srv.DefaultProject.ID, Title: "Grounded Plan", Kind: model.DocKindPlan, Content: "# Grounded Plan\n\nBody."}
	if err := st.SaveDocument(doc); err != nil {
		t.Fatal(err)
	}

	call := func(raw string) rpcResp {
		t.Helper()
		out, ok := srv.handle(context.Background(), []byte(raw))
		if !ok {
			t.Fatalf("expected a response for %s", raw)
		}
		var r rpcResp
		if err := json.Unmarshal(out, &r); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		return r
	}
	// Unknown protocol versions fall back to the server default.
	r := call(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`)
	if r.Result["protocolVersion"] != defaultProtocolVersion {
		t.Errorf("protocolVersion = %v", r.Result["protocolVersion"])
	}
	// Known older version is echoed back.
	r = call(`{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`)
	if r.Result["protocolVersion"] != "2024-11-05" {
		t.Errorf("negotiated protocolVersion = %v", r.Result["protocolVersion"])
	}
	// Notifications never get a response, even for unknown methods.
	if _, ok := srv.handle(context.Background(), []byte(`{"jsonrpc":"2.0","method":"notifications/cancelled"}`)); ok {
		t.Error("notification should not produce a response")
	}
	// Invalid JSON -> parse error.
	if _, ok := srv.handle(context.Background(), []byte(`{nope`)); !ok {
		t.Error("parse error should produce a response")
	}

	r = call(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"list_documents","arguments":{}}}`)
	if txt := toolText(r.Result); !strings.Contains(txt, "Grounded Plan") || !strings.Contains(txt, doc.ID) {
		t.Fatalf("list_documents = %s", txt)
	}
	r = call(fmt.Sprintf(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"get_document","arguments":{"document_id":%q}}}`, doc.ID))
	if txt := toolText(r.Result); !strings.Contains(txt, "# Grounded Plan") {
		t.Fatalf("get_document = %s", txt)
	}
	// Invalid arguments are reported as a tool error, not a crash.
	r = call(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"save_to_library","arguments":{"paper_id":"arxiv:2401.00088","status":"bogus"}}}`)
	if isErr, _ := r.Result["isError"].(bool); !isErr || !strings.Contains(toolText(r.Result), "invalid status") {
		t.Fatalf("invalid status result = %+v", r.Result)
	}
}
