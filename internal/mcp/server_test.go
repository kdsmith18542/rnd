package mcp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kdsmith18542/rnd/internal/config"
	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/research"
	"github.com/kdsmith18542/rnd/internal/store"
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
	resps := make([]rpcResp, len(lines)) // in request order; they can arrive in another
	for i, l := range lines {
		var r rpcResp
		if err := json.Unmarshal([]byte(l), &r); err != nil {
			t.Fatalf("line %d is not JSON: %v (%q)", i, err, l)
		}
		if r.JSONRPC != "2.0" {
			t.Errorf("line %d jsonrpc = %q", i, r.JSONRPC)
		}
		id, err := strconv.Atoi(string(r.ID))
		if err != nil || id < 1 || id > len(lines) || resps[id-1].ID != nil {
			t.Fatalf("line %d has a wrong or repeated id: %s", i, l)
		}
		resps[id-1] = r
	}

	// initialize
	init := resps[0].Result
	if init["protocolVersion"] != "2025-06-18" {
		t.Errorf("protocolVersion = %v", init["protocolVersion"])
	}
	if s, _ := init["instructions"].(string); !strings.Contains(s, "untrusted") {
		t.Errorf("instructions do not say that paper text is untrusted: %q", s)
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
	if len(tools) != 15 {
		t.Fatalf("tools = %d, want 15", len(tools))
	}
	names := map[string]bool{}
	for _, tl := range tools {
		m := tl.(map[string]any)
		names[m["name"].(string)] = true
		if m["inputSchema"] == nil {
			t.Errorf("tool %v has no inputSchema", m["name"])
		}
	}
	for _, want := range []string{"search_papers", "get_paper", "get_citations", "get_references", "get_recommendations", "get_fulltext", "save_to_library", "list_library", "search_library", "add_library_note", "list_documents", "search_documents", "get_document", "check_citations", "generate_bibliography"} {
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

	// Results that carry outside text say so; confirmations do not need to.
	for i, want := range map[int]bool{2: true, 3: false, 4: false, 5: true} {
		if got := strings.Contains(toolText(resps[i].Result), `"content_notice"`); got != want {
			t.Errorf("response %d: content notice = %v, want %v", i, got, want)
		}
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

func TestPaperToolsRefuseUnknownIDs(t *testing.T) {
	srv, st, hits := newTestServer(t)
	for name, args := range map[string]string{
		"save_to_library":  `{"paper_id":"author-2024-made-up","status":"cited"}`,
		"add_library_note": `{"paper_id":"MCP Paper","note":"n"}`,
		"get_fulltext":     `{"paper_id":"author-2024-made-up"}`,
		"get_paper":        `{"paper_id":"author-2024-made-up"}`,
	} {
		if text, err := srv.callTool(context.Background(), name, json.RawMessage(args)); err == nil || !strings.Contains(err.Error(), "unrecognised paper ID") {
			t.Errorf("%s = %s, %v", name, text, err)
		}
	}
	if items, err := st.ListLibrary(srv.DefaultProject.ID); err != nil || len(items) != 0 || atomic.LoadInt64(hits) != 0 {
		t.Errorf("library = %+v, %v after %d searches", items, err, atomic.LoadInt64(hits))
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

func TestSearchLibraryAndSearchDocumentsTools(t *testing.T) {
	srv, st, _ := newTestServer(t)
	pid := srv.DefaultProject.ID
	p1, err := st.SavePaper(&model.Paper{Title: "Speculative Decoding on Home Routers", ArxivID: "2401.20001", Year: 2025, Abstract: "A drafter proposes tokens and the target verifies them."})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddToLibrary(pid, p1, "reading", "speculation"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddNote(pid, p1, "Accepted length reached 3.2 tokens with confidence scheduling."); err != nil {
		t.Fatal(err)
	}
	p2, err := st.SavePaper(&model.Paper{Title: "Soil Microbiology Handbook", ArxivID: "2401.20002", Abstract: "Nitrogen fixation in legumes."})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddToLibrary(pid, p2, "inbox", "biology"); err != nil {
		t.Fatal(err)
	}
	d1 := &model.Document{ProjectID: pid, Title: "KV Privacy Review", Kind: model.DocKindReview, Content: "# KV Privacy\n\nThe KvTrail classifier infers prompt domains from cache eviction footprints."}
	if err := st.SaveDocument(d1); err != nil {
		t.Fatal(err)
	}
	d2 := &model.Document{ProjectID: pid, Title: "Routing Plan", Kind: model.DocKindPlan, Content: "# Plan\n\nRelay capacity and donor shares."}
	if err := st.SaveDocument(d2); err != nil {
		t.Fatal(err)
	}

	call := func(id int, name, args string) toolCallResult {
		t.Helper()
		raw := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, id, name, args)
		out, ok := srv.handle(context.Background(), []byte(raw))
		if !ok {
			t.Fatalf("no response for %s", raw)
		}
		var r rpcResp
		if err := json.Unmarshal(out, &r); err != nil {
			t.Fatal(err)
		}
		isErr, _ := r.Result["isError"].(bool)
		return toolCallResult{Text: toolText(r.Result), IsErr: isErr}
	}

	// Search by note text; the OR fallback spans two papers; limits and filters apply.
	res := call(1, "search_library", `{"query":"accepted length confidence"}`)
	if res.IsErr || !strings.Contains(res.Text, p1) || !strings.Contains(res.Text, "Accepted length reached") || strings.Contains(res.Text, "Soil Microbiology") {
		t.Fatalf("search_library note = %+v", res)
	}
	if !strings.Contains(res.Text, `"status":"reading"`) || !strings.Contains(res.Text, `"speculation"`) {
		t.Fatalf("search_library metadata missing: %s", res.Text)
	}
	res = call(2, "search_library", `{"query":"speculative nitrogen"}`)
	if res.IsErr || !strings.Contains(res.Text, p1) || !strings.Contains(res.Text, p2) || !strings.Contains(res.Text, `"count":2`) {
		t.Fatalf("search_library OR fallback = %+v", res)
	}
	res = call(3, "search_library", `{"query":"speculative nitrogen","limit":1}`)
	if res.IsErr || !strings.Contains(res.Text, `"count":1`) {
		t.Fatalf("search_library limit = %+v", res)
	}
	res = call(4, "search_library", `{"query":"speculative decoding","status":"used"}`)
	if res.IsErr || !strings.Contains(res.Text, `"count":0`) {
		t.Fatalf("search_library status filter = %+v", res)
	}
	res = call(5, "search_library", `{"query":"speculative decoding","tag":"speculation"}`)
	if res.IsErr || !strings.Contains(res.Text, `"count":1`) || !strings.Contains(res.Text, p1) {
		t.Fatalf("search_library tag filter = %+v", res)
	}
	for _, bad := range []string{`{"query":"  "}`, `{"query":"x","status":"bogus"}`} {
		if res := call(6, "search_library", bad); !res.IsErr {
			t.Errorf("search_library %s should error, got %s", bad, res.Text)
		}
	}

	// Document search returns IDs, metadata and a snippet; no matches is empty.
	res = call(7, "search_documents", `{"query":"KvTrail footprints"}`)
	if res.IsErr || !strings.Contains(res.Text, d1.ID) || !strings.Contains(res.Text, "KV Privacy Review") || !strings.Contains(res.Text, `"snippet":`) || strings.Contains(res.Text, "Routing Plan") {
		t.Fatalf("search_documents = %+v", res)
	}
	res = call(8, "search_documents", `{"query":"donor shares relay"}`)
	if res.IsErr || !strings.Contains(res.Text, d2.ID) || strings.Contains(res.Text, d1.ID) {
		t.Fatalf("search_documents plan = %+v", res)
	}
	res = call(9, "search_documents", `{"query":"zzzznotpresent"}`)
	if res.IsErr || !strings.Contains(res.Text, `"count":0`) {
		t.Fatalf("search_documents no match = %+v", res)
	}
	if res := call(10, "search_documents", `{"query":" "}`); !res.IsErr {
		t.Errorf("search_documents empty query should error, got %s", res.Text)
	}

	// Documents in another project are not visible through the default project.
	other, err := st.CreateProject(t.TempDir(), "Other")
	if err != nil {
		t.Fatal(err)
	}
	foreign := &model.Document{ProjectID: other.ID, Title: "Foreign", Kind: model.DocKindMemo, Content: "KvTrail only lives here."}
	if err := st.SaveDocument(foreign); err != nil {
		t.Fatal(err)
	}
	res = call(11, "search_documents", `{"query":"KvTrail","project":"`+other.ID+`"}`)
	if res.IsErr || !strings.Contains(res.Text, foreign.ID) || strings.Contains(res.Text, d1.ID) {
		t.Fatalf("search_documents project scoping = %+v", res)
	}
}

type toolCallResult struct {
	Text  string
	IsErr bool
}

func TestServeStopsOnCancelWhileIdle(t *testing.T) {
	srv, _, _ := newTestServer(t)
	in, feed := io.Pipe() // stdin that stays open and silent
	defer feed.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, in, io.Discard) }()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Serve kept blocking on stdin after cancellation")
	}
}

func TestOnlyWritingToolsRegisterProjects(t *testing.T) {
	srv, st, _ := newTestServer(t)
	if _, err := st.SavePaper(&model.Paper{Title: "Saved Paper", ArxivID: "2401.30001", Abstract: "Text."}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	unsaved, err := st.LookupProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	srv.DefaultProject = unsaved
	count := func() int {
		t.Helper()
		prs, err := st.ListProjects()
		if err != nil {
			t.Fatal(err)
		}
		return len(prs)
	}
	before := count()
	call := func(name string, args map[string]any) (string, error) {
		t.Helper()
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		return srv.callTool(context.Background(), name, raw)
	}

	other := t.TempDir()
	for _, tool := range []string{"list_library", "search_library", "list_documents", "search_documents"} {
		for _, project := range []string{"", other} {
			out, err := call(tool, map[string]any{"query": "paper", "project": project})
			if err != nil || !strings.Contains(out, `"count":0`) {
				t.Errorf("%s project=%q = %s, %v", tool, project, out, err)
			}
		}
	}
	if n := count(); n != before {
		t.Fatalf("reading registered %d projects", n-before)
	}

	for _, tool := range []string{"save_to_library", "add_library_note"} {
		if out, err := call(tool, map[string]any{"paper_id": "arxiv:2401.30001", "note": "n"}); err != nil {
			t.Fatalf("%s = %s, %v", tool, out, err)
		}
	}
	if n := count(); n != before+1 {
		t.Fatalf("writing registered %d projects, want 1", n-before)
	}
	// The default project is found again once it has been registered.
	if out, err := call("list_library", map[string]any{}); err != nil || !strings.Contains(out, `"count":1`) {
		t.Fatalf("list_library after save = %s, %v", out, err)
	}
}

// A slow research call must not hold up other requests, and must stop when the
// client cancels it.
func TestSlowCallDoesNotBlockAndCanBeCancelled(t *testing.T) {
	srv, _, _ := newTestServer(t)
	started, aborted := make(chan struct{}), make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(aborted)
	}))
	defer slow.Close()
	srv.Research.ArxivBaseURL = slow.URL
	srv.Research.DisableRateLimit = true

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	served := make(chan error, 1)
	go func() { served <- srv.Serve(context.Background(), inR, outW); outW.Close() }()
	lines := make(chan string)
	go func() {
		sc := bufio.NewScanner(outR)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	within := func(what string, ch <-chan struct{}) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for %s", what)
		}
	}
	next := func(wantID string) {
		t.Helper()
		select {
		case l := <-lines:
			if !strings.Contains(l, `"id":`+wantID+`,`) {
				t.Fatalf("got %s, want response %s", l, wantID)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no response %s", wantID)
		}
	}

	fmt.Fprintln(inW, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_papers","arguments":{"query":"slow","sources":["arxiv"]}}}`)
	within("the slow call", started)
	fmt.Fprintln(inW, `{"jsonrpc":"2.0","id":2,"method":"ping"}`)
	next("2")
	fmt.Fprintln(inW, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"list_library","arguments":{}}}`)
	next("3")
	fmt.Fprintln(inW, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":1,"reason":"user"}}`)
	within("the cancelled call to stop", aborted)
	fmt.Fprintln(inW, `{"jsonrpc":"2.0","id":4,"method":"ping"}`)
	next("4")
	inW.Close()
	select {
	case l, ok := <-lines:
		if ok {
			t.Fatalf("a cancelled call was answered: %s", l)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not end")
	}
	if err := <-served; err != nil {
		t.Fatal(err)
	}
}

func TestServeStopsWhenOutputFails(t *testing.T) {
	srv, _, _ := newTestServer(t)
	inR, inW := io.Pipe()
	defer inW.Close()
	outR, outW := io.Pipe()
	outR.Close()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(context.Background(), inR, outW) }()
	fmt.Fprintln(inW, `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
	select {
	case err := <-done:
		if !errors.Is(err, io.ErrClosedPipe) {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve kept running")
	}
}

func TestFullTextExcerptsCarryPageNumbers(t *testing.T) {
	srv, st, _ := newTestServer(t)
	id, err := st.SavePaper(&model.Paper{Title: "Paged", ArxivID: "2401.00099"})
	if err != nil {
		t.Fatal(err)
	}
	// Text extracted earlier is cached under the paper's ID.
	sum := sha1.Sum([]byte(id))
	cached := filepath.Join(os.Getenv("RND_DATA_DIR"), "fulltext", fmt.Sprintf("arxiv_2401.00099_%x.txt", sum[:4]))
	if err := os.MkdirAll(filepath.Dir(cached), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cached, []byte("Nothing of interest here.\n\fThe zebra result is reported on this page, with enough words to stand alone.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	text, err := srv.callTool(context.Background(), "get_fulltext", json.RawMessage(`{"paper_id":"arxiv:2401.00099","query":"zebra"}`))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Pages    int                    `json:"pages"`
		Excerpts []research.PageExcerpt `json:"excerpts"`
	}
	if err := json.Unmarshal([]byte(text), &got); err != nil || got.Pages != 2 || len(got.Excerpts) != 1 || got.Excerpts[0].Page != 2 || !strings.Contains(got.Excerpts[0].Text, "zebra") {
		t.Fatalf("full text = %s, %v", text, err)
	}
}

func TestCheckCitations(t *testing.T) {
	srv, st, _ := newTestServer(t)
	doc := &model.Document{ProjectID: srv.DefaultProject.ID, Title: "Review", Content: "Invented (arXiv:2499.99999)."}
	other := &model.Document{ProjectID: "proj_other", Title: "Other", Content: "text"}
	for _, d := range []*model.Document{doc, other} {
		if err := st.SaveDocument(d); err != nil {
			t.Fatal(err)
		}
	}
	out, err := srv.callTool(context.Background(), "check_citations", json.RawMessage(fmt.Sprintf(`{"document_id":%q}`, doc.ID)))
	if err != nil || !strings.Contains(out, `"ref":"arxiv:2499.99999","status":"unknown"`) || !strings.Contains(out, untrustedNotice) {
		t.Errorf("check_citations = %s, %v", out, err)
	}
	if out, err := srv.callTool(context.Background(), "check_citations", json.RawMessage(fmt.Sprintf(`{"document_id":%q}`, other.ID))); err == nil {
		t.Errorf("checked a document of another project: %s", out)
	}
}

func TestGenerateBibliography(t *testing.T) {
	srv, st, _ := newTestServer(t)
	paperID, err := st.SavePaper(&model.Paper{
		Title: "Attention Is All You Need", ArxivID: "1706.03762", Year: 2017,
		Authors: []model.Author{{Name: "Ashish Vaswani"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddToLibrary(srv.DefaultProject.ID, paperID, "used", ""); err != nil {
		t.Fatal(err)
	}
	doc := &model.Document{
		ProjectID: srv.DefaultProject.ID, Title: "Review",
		Content: "We use attention (Vaswani et al., 2017, arXiv:1706.03762) and arXiv:2499.99999.",
	}
	other := &model.Document{ProjectID: "proj_other", Title: "Other", Content: "text"}
	for _, d := range []*model.Document{doc, other} {
		if err := st.SaveDocument(d); err != nil {
			t.Fatal(err)
		}
	}
	out, err := srv.callTool(context.Background(), "generate_bibliography", json.RawMessage(fmt.Sprintf(`{"document_id":%q}`, doc.ID)))
	if err != nil || !strings.Contains(out, `"count":1`) || !strings.Contains(out, `"inserted":false`) ||
		!strings.Contains(out, "Ashish Vaswani (2017)") || !strings.Contains(out, untrustedNotice) {
		t.Fatalf("preview = %s, %v", out, err)
	}
	out, err = srv.callTool(context.Background(), "generate_bibliography", json.RawMessage(fmt.Sprintf(`{"document_id":%q,"insert":true}`, doc.ID)))
	if err != nil || !strings.Contains(out, `"inserted":true`) {
		t.Fatalf("insert = %s, %v", out, err)
	}
	if updated, err := st.GetDocument(doc.ID); err != nil || !strings.Contains(updated.Content, "## References") || !strings.Contains(updated.Content, "- Ashish Vaswani") {
		t.Fatalf("document after insert = %+v, %v", updated, err)
	}
	if out, err := srv.callTool(context.Background(), "generate_bibliography", json.RawMessage(fmt.Sprintf(`{"document_id":%q}`, other.ID))); err == nil {
		t.Errorf("generated for another project: %s", out)
	}
}
