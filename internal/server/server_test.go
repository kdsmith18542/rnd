package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kdsmith18542/rnd/internal/agent"
	"github.com/kdsmith18542/rnd/internal/config"
	"github.com/kdsmith18542/rnd/internal/events"
	"github.com/kdsmith18542/rnd/internal/llm"
	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/research"
	"github.com/kdsmith18542/rnd/internal/store"
)

const serverArxivFeed = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <entry>
    <id>http://arxiv.org/abs/2401.00088v1</id>
    <title>Server Paper</title>
    <summary>Abstract from the fake arXiv backend.</summary>
    <published>2024-04-04T00:00:00Z</published>
    <author><name>Server Author</name></author>
  </entry>
</feed>`

type testServer struct {
	t          *testing.T
	app        *App
	ts         *httptest.Server
	st         *store.Store
	cfg        *config.Manager
	projectDir string
	token      string
	arxivHits  atomic.Int64
}

func newTestServer(t *testing.T, mock bool) *testServer {
	t.Helper()
	t.Setenv("RND_CONFIG_DIR", t.TempDir())
	t.Setenv("RND_DATA_DIR", t.TempDir())
	t.Setenv("RND_ENABLE_MOCK", "")
	for _, k := range []string{"SEMANTIC_SCHOLAR_API_KEY", "OPENCODE_API_KEY", "OPENROUTER_API_KEY", "MIMO_API_KEY", "RND_DEFAULT_MODEL", "RND_OPENCODE_BASE_URL", "RND_OPENROUTER_BASE_URL", "RND_MIMO_BASE_URL"} {
		t.Setenv(k, "")
	}
	if mock {
		t.Setenv("RND_ENABLE_MOCK", "1")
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

	s := &testServer{t: t, cfg: cfg, st: st, token: "test-token"}
	arxiv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.arxivHits.Add(1)
		w.Header().Set("Content-Type", "application/atom+xml")
		fmt.Fprint(w, serverArxivFeed)
	}))
	t.Cleanup(arxiv.Close)

	rs := research.New(cfg, st)
	rs.ArxivBaseURL = arxiv.URL
	hub := events.NewHub()
	reg := llm.NewRegistry(cfg)
	runner := agent.NewRunner(st, rs, reg, cfg, hub)
	app := NewApp(cfg, st, rs, reg, hub, runner)
	app.Token = "test-token"
	s.app = app
	s.ts = httptest.NewServer(app.Handler())
	t.Cleanup(s.ts.Close)

	s.projectDir = filepath.Join(t.TempDir(), "proj")
	if err := os.MkdirAll(s.projectDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.projectDir, "README.md"), []byte("# Server Test Project\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *testServer) req(method, path, token string, body any) (int, []byte) {
	s.t.Helper()
	var rdr io.Reader
	if body != nil {
		if raw, ok := body.([]byte); ok {
			rdr = bytes.NewReader(raw)
		} else {
			b, err := json.Marshal(body)
			if err != nil {
				s.t.Fatal(err)
			}
			rdr = bytes.NewReader(b)
		}
	}
	req, err := http.NewRequest(method, s.ts.URL+path, rdr)
	if err != nil {
		s.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

func (s *testServer) jsonReq(method, path string, body any) (int, map[string]any) {
	s.t.Helper()
	code, raw := s.req(method, path, s.token, body)
	var m map[string]any
	if len(raw) > 0 && raw[0] == '{' {
		_ = json.Unmarshal(raw, &m)
	}
	return code, m
}

func (s *testServer) createProject() string {
	s.t.Helper()
	code, m := s.jsonReq(http.MethodPost, "/api/projects", map[string]any{"path": s.projectDir, "name": "Server Test Project"})
	if code != http.StatusCreated {
		s.t.Fatalf("create project: %d %v", code, m)
	}
	return m["project"].(map[string]any)["id"].(string)
}

func TestAuthTokenAndStatic(t *testing.T) {
	s := newTestServer(t, false)

	if code, _ := s.req(http.MethodGet, "/api/health", "", nil); code != http.StatusUnauthorized {
		t.Fatalf("no token: %d", code)
	}
	if code, _ := s.req(http.MethodGet, "/api/health", "wrong", nil); code != http.StatusUnauthorized {
		t.Fatalf("wrong token: %d", code)
	}
	code, raw := s.req(http.MethodGet, "/api/health", s.token, nil)
	if code != http.StatusOK || !strings.Contains(string(raw), `"ok":true`) {
		t.Fatalf("health: %d %s", code, raw)
	}
	if code, _ := s.req(http.MethodGet, "/api/health?token=test-token", "", nil); code != http.StatusOK {
		t.Fatalf("query token: %d", code)
	}
	if code, _ := s.req(http.MethodGet, "/api/does-not-exist", s.token, nil); code != http.StatusNotFound {
		t.Fatalf("unknown api route: %d", code)
	}

	// Static files need no auth, so they must not carry the token.
	code, raw = s.req(http.MethodGet, "/", "", nil)
	if code != http.StatusOK || strings.Contains(string(raw), s.token) {
		t.Fatalf("index: %d, has token: %v", code, strings.Contains(string(raw), s.token))
	}
	if code, _ := s.req(http.MethodGet, "/some/client/route", "", nil); code != http.StatusOK {
		t.Fatalf("SPA fallback: %d", code)
	}
	if code, _ := s.req(http.MethodGet, "/assets/missing.js", "", nil); code != http.StatusNotFound {
		t.Fatalf("missing asset should 404, got %d", code)
	}
}

func TestConfigRoundTripAndMasking(t *testing.T) {
	s := newTestServer(t, false)

	code, raw := s.req(http.MethodPut, "/api/config", s.token, map[string]any{
		"semantic_scholar_api_key": "s2-secret-123456",
		"opencode_api_key":         "oc-secret-abcdef",
		"openalex_email":           "researcher@example.org",
		"mimo_base_url":            "https://token-plan-ams.xiaomimimo.com/v1/",
		"mimo_models":              []string{"mimo-v2.6-pro", " custom-model ", "", "custom-model"},
	})
	if code != http.StatusOK {
		t.Fatalf("put config: %d %s", code, raw)
	}
	body := string(raw)
	if strings.Contains(body, "s2-secret-123456") || strings.Contains(body, "oc-secret-abcdef") {
		t.Fatalf("secret leaked in config response: %s", body)
	}
	var cfg map[string]any
	_ = json.Unmarshal(raw, &cfg)
	if cfg["semantic_scholar_api_key_set"] != true || cfg["opencode_api_key_set"] != true || cfg["openrouter_api_key_set"] != false || cfg["mimo_api_key_set"] != false {
		t.Fatalf("key flags wrong: %v", cfg)
	}
	if cfg["semantic_scholar_api_key_hint"] != "••••3456" || cfg["opencode_api_key_hint"] != "••••cdef" {
		t.Fatalf("hints wrong: %v / %v", cfg["semantic_scholar_api_key_hint"], cfg["opencode_api_key_hint"])
	}
	if cfg["mimo_base_url"] != "https://token-plan-ams.xiaomimimo.com/v1" {
		t.Fatalf("mimo base url = %v", cfg["mimo_base_url"])
	}
	if got := cfg["mimo_models"].([]any); len(got) != 2 || got[1] != "custom-model" {
		t.Fatalf("mimo models = %v", got)
	}
	// GET returns the same public view.
	code, raw = s.req(http.MethodGet, "/api/config", s.token, nil)
	if code != http.StatusOK || strings.Contains(string(raw), "secret-") || !strings.Contains(string(raw), `"opencode_api_key_set":true`) {
		t.Fatalf("get config: %d %s", code, raw)
	}
	// Config file on disk is private and contains the stored values.
	info, err := os.Stat(s.cfg.ConfigPath())
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Fatalf("config file mode: %v, %v", info, err)
	}
	disk, _ := os.ReadFile(s.cfg.ConfigPath())
	if !strings.Contains(string(disk), "oc-secret-abcdef") || !strings.Contains(string(disk), "researcher@example.org") {
		t.Fatalf("config file content wrong: %s", disk)
	}

	// Providers reflect the configured key without leaking it.
	code, raw = s.req(http.MethodGet, "/api/providers", s.token, nil)
	if code != http.StatusOK || strings.Contains(string(raw), "oc-secret") || !strings.Contains(string(raw), `"id":"opencode-go"`) {
		t.Fatalf("providers: %d %s", code, raw)
	}
	var prov struct {
		Providers []model.ProviderStatus `json:"providers"`
	}
	_ = json.Unmarshal(raw, &prov)
	byID := map[string]model.ProviderStatus{}
	for _, p := range prov.Providers {
		byID[p.ID] = p
	}
	if !byID["opencode-go"].Configured || byID["openrouter"].Configured || byID["mimo"].Configured || byID["opencode-go"].BaseURL == "" {
		t.Fatalf("provider statuses = %+v", prov.Providers)
	}

	// Clearing a key works and invalid bodies are rejected.
	code, raw = s.req(http.MethodPut, "/api/config", s.token, map[string]any{"opencode_api_key": ""})
	if code != http.StatusOK || !strings.Contains(string(raw), `"opencode_api_key_set":false`) {
		t.Fatalf("clear key: %d %s", code, raw)
	}
	if code, _ := s.req(http.MethodPut, "/api/config", s.token, []byte("{not json")); code != http.StatusBadRequest {
		t.Fatalf("invalid JSON should be 400, got %d", code)
	}
}

func TestProjectsLifecycle(t *testing.T) {
	s := newTestServer(t, false)

	if code, _ := s.jsonReq(http.MethodPost, "/api/projects", map[string]any{"path": "/definitely/not/a/real/path/xyz"}); code != http.StatusBadRequest {
		t.Fatalf("bad path code = %d", code)
	}
	id := s.createProject()
	if code, _ := s.jsonReq(http.MethodPost, "/api/projects", map[string]any{"path": s.projectDir}); code != http.StatusConflict {
		t.Fatalf("duplicate project code = %d", code)
	}
	code, m := s.jsonReq(http.MethodGet, "/api/projects", nil)
	if code != http.StatusOK || len(m["projects"].([]any)) != 1 {
		t.Fatalf("projects list: %d %v", code, m)
	}
	code, m = s.jsonReq(http.MethodPatch, "/api/projects/"+id, map[string]any{"name": "Renamed", "default_model": "opencode-go/kimi-k3"})
	if code != http.StatusOK || m["project"].(map[string]any)["name"] != "Renamed" || m["project"].(map[string]any)["default_model"] != "opencode-go/kimi-k3" {
		t.Fatalf("patch project: %d %v", code, m)
	}
	if code, _ := s.jsonReq(http.MethodPatch, "/api/projects/"+id, map[string]any{"default_model": "not-a-model"}); code != http.StatusBadRequest {
		t.Fatalf("bad default_model code = %d", code)
	}
	if code, _ := s.jsonReq(http.MethodPatch, "/api/projects/prj_missing", map[string]any{"name": "x"}); code != http.StatusNotFound {
		t.Fatalf("missing project patch code = %d", code)
	}
	if code, _ := s.jsonReq(http.MethodGet, "/api/projects/prj_missing/library", nil); code != http.StatusNotFound {
		t.Fatalf("missing project library code = %d", code)
	}
	code, m = s.jsonReq(http.MethodGet, "/api/projects/"+id+"/git", nil)
	if code != http.StatusOK {
		t.Fatalf("git endpoint: %d", code)
	}
	if _, ok := m["is_git"]; !ok {
		t.Fatalf("git endpoint missing is_git: %v", m)
	}
	if code, _ := s.jsonReq(http.MethodDelete, "/api/projects/"+id, nil); code != http.StatusOK {
		t.Fatalf("delete project code = %d", code)
	}
	_, m = s.jsonReq(http.MethodGet, "/api/projects", nil)
	if len(m["projects"].([]any)) != 0 {
		t.Fatalf("project not deleted: %v", m)
	}
}

func TestResearchLibraryAndDocumentsFlow(t *testing.T) {
	s := newTestServer(t, false)
	pid := s.createProject()

	code, res := s.jsonReq(http.MethodGet, "/api/research/search?q=server%20topic&sources=arxiv&limit=3", nil)
	if code != http.StatusOK {
		t.Fatalf("search: %d %v", code, res)
	}
	papers := res["papers"].([]any)
	if len(papers) != 1 || papers[0].(map[string]any)["id"] != "arxiv:2401.00088" || s.arxivHits.Load() == 0 {
		t.Fatalf("search papers = %v", papers)
	}
	code, res = s.jsonReq(http.MethodGet, "/api/research/paper?ref=arxiv:2401.00088", nil)
	if code != http.StatusOK || res["paper"].(map[string]any)["title"] != "Server Paper" {
		t.Fatalf("paper: %d %v", code, res)
	}
	if code, _ := s.jsonReq(http.MethodGet, "/api/research/search?q=", nil); code != http.StatusBadRequest {
		t.Fatalf("empty query code = %d", code)
	}

	// Library add / notes / update / remove.
	code, res = s.jsonReq(http.MethodPost, "/api/projects/"+pid+"/library", map[string]any{
		"ref": "arxiv:2401.00088", "status": "reading", "tags": []string{"rag", "mcp"}, "note": "first note",
	})
	if code != http.StatusOK {
		t.Fatalf("library add: %d %v", code, res)
	}
	item := res["item"].(map[string]any)
	if item["status"] != "reading" || len(item["notes"].([]any)) != 1 {
		t.Fatalf("library item = %v", item)
	}
	if code, _ := s.jsonReq(http.MethodPost, "/api/projects/"+pid+"/library", map[string]any{"ref": "arxiv:2401.00088", "status": "bogus"}); code != http.StatusBadRequest {
		t.Fatalf("invalid status code = %d", code)
	}
	code, res = s.jsonReq(http.MethodPatch, "/api/projects/"+pid+"/library", map[string]any{"paper_id": "arxiv:2401.00088", "status": "used", "tags": []string{}})
	if code != http.StatusOK {
		t.Fatalf("library patch: %d %v", code, res)
	}
	item = res["item"].(map[string]any)
	if item["status"] != "used" || item["tags"] != nil && len(item["tags"].([]any)) != 0 {
		t.Fatalf("patched item = %v", item)
	}
	if code, _ := s.jsonReq(http.MethodPost, "/api/projects/"+pid+"/library/notes", map[string]any{"paper_id": "arxiv:2401.00088", "body": "second note"}); code != http.StatusOK {
		t.Fatalf("add note code = %d", code)
	}
	_, res = s.jsonReq(http.MethodGet, "/api/projects/"+pid+"/library", nil)
	items := res["items"].([]any)
	if len(items) != 1 || len(items[0].(map[string]any)["notes"].([]any)) != 2 {
		t.Fatalf("library list = %v", res)
	}
	if code, _ := s.jsonReq(http.MethodDelete, "/api/projects/"+pid+"/library?paper_id=arxiv:2401.00088", nil); code != http.StatusOK {
		t.Fatalf("library remove code = %d", code)
	}
	_, res = s.jsonReq(http.MethodGet, "/api/projects/"+pid+"/library", nil)
	if len(res["items"].([]any)) != 0 {
		t.Fatalf("library not empty: %v", res)
	}

	// Documents: create via the store (the analyst tool does this), list, read, export, download, delete.
	doc := &model.Document{ProjectID: pid, Title: "Server Plan", Kind: model.DocKindPlan, Content: "# Server Plan\n\nExport me."}
	if err := s.st.SaveDocument(doc); err != nil {
		t.Fatal(err)
	}
	code, res = s.jsonReq(http.MethodGet, "/api/projects/"+pid+"/documents", nil)
	if code != http.StatusOK || len(res["documents"].([]any)) != 1 {
		t.Fatalf("documents list: %d %v", code, res)
	}
	code, res = s.jsonReq(http.MethodGet, "/api/documents/"+doc.ID, nil)
	if code != http.StatusOK || !strings.Contains(res["document"].(map[string]any)["content"].(string), "Export me.") {
		t.Fatalf("document get: %d %v", code, res)
	}
	code, res = s.jsonReq(http.MethodPost, "/api/documents/"+doc.ID+"/export", nil)
	if code != http.StatusOK {
		t.Fatalf("export: %d %v", code, res)
	}
	exported := res["path"].(string)
	wantPath := filepath.Join(s.projectDir, "rnd-docs", "server-plan.md")
	if exported != wantPath {
		// On macOS /var is a symlink to /private/var, so compare resolved paths.
		gotResolved, gotErr := filepath.EvalSymlinks(exported)
		wantResolved, wantErr := filepath.EvalSymlinks(wantPath)
		if gotErr != nil || wantErr != nil || gotResolved != wantResolved {
			t.Fatalf("export path = %q, want %q", exported, wantPath)
		}
	}
	raw, err := os.ReadFile(exported)
	if err != nil || string(raw) != doc.Content {
		t.Fatalf("exported file = %q, %v", raw, err)
	}
	// A file edited in the project is replaced only on request.
	if err := os.WriteFile(exported, []byte("edited by hand"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, res = s.jsonReq(http.MethodPost, "/api/documents/"+doc.ID+"/export", nil); code != http.StatusConflict {
		t.Fatalf("export over an edited file: %d %v", code, res)
	}
	if raw, _ := os.ReadFile(exported); string(raw) != "edited by hand" {
		t.Fatalf("edited file = %q", raw)
	}
	if code, res = s.jsonReq(http.MethodPost, "/api/documents/"+doc.ID+"/export", map[string]any{"overwrite": true}); code != http.StatusOK {
		t.Fatalf("export with overwrite: %d %v", code, res)
	}
	if raw, _ := os.ReadFile(exported); string(raw) != doc.Content {
		t.Fatalf("replaced file = %q", raw)
	}
	// Download works with a query token (used by plain links in the browser).
	code, raw = s.req(http.MethodGet, "/api/documents/"+doc.ID+"/download?token="+s.token, "", nil)
	if code != http.StatusOK || string(raw) != doc.Content {
		t.Fatalf("download: %d %q", code, raw)
	}
	code, _ = s.jsonReq(http.MethodDelete, "/api/documents/"+doc.ID, nil)
	if code != http.StatusOK {
		t.Fatalf("delete doc code = %d", code)
	}
	if code, _ := s.jsonReq(http.MethodGet, "/api/documents/"+doc.ID, nil); code != http.StatusNotFound {
		t.Fatalf("deleted doc code = %d", code)
	}
}

func TestLibraryAndDocumentSearchEndpoints(t *testing.T) {
	s := newTestServer(t, false)
	pid := s.createProject()

	p1, err := s.st.SavePaper(&model.Paper{Title: "Speculative Decoding on Home Routers", ArxivID: "2401.30001", Year: 2025, Abstract: "A drafter proposes tokens; the target verifies."})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.st.AddToLibrary(pid, p1, "reading", "speculation,home"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.AddNote(pid, p1, "Accepted length reached 3.2 tokens with confidence scheduling."); err != nil {
		t.Fatal(err)
	}
	p2, _ := s.st.SavePaper(&model.Paper{Title: "Tomato Gardening", ArxivID: "2401.30002", Abstract: "Soil and water."})
	if err := s.st.AddToLibrary(pid, p2, "inbox", "gardening"); err != nil {
		t.Fatal(err)
	}

	// Library search by note text, with query echoed; limit and filters apply.
	code, res := s.jsonReq(http.MethodGet, "/api/projects/"+pid+"/library?q=confidence%20accepted", nil)
	if code != http.StatusOK || res["query"] != "confidence accepted" {
		t.Fatalf("library search: %d %v", code, res)
	}
	items := res["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["paper"].(map[string]any)["id"] != p1 || items[0].(map[string]any)["status"] != "reading" {
		t.Fatalf("library search items = %v", items)
	}
	code, res = s.jsonReq(http.MethodGet, "/api/projects/"+pid+"/library?q=speculative%20gardening&limit=1", nil)
	if code != http.StatusOK || len(res["items"].([]any)) != 1 {
		t.Fatalf("library search limit: %d %v", code, res)
	}
	// Absent/blank q keeps the full library list.
	code, res = s.jsonReq(http.MethodGet, "/api/projects/"+pid+"/library?q=", nil)
	if code != http.StatusOK || len(res["items"].([]any)) != 2 || res["query"] != nil {
		t.Fatalf("library list fallback: %d %v", code, res)
	}

	// Documents: content search returns a snippet; blank q lists all.
	d1 := &model.Document{ProjectID: pid, Title: "KV Privacy Review", Kind: model.DocKindReview, Content: "# KV Privacy\n\nThe KvTrail classifier infers prompt domains from eviction footprints."}
	if err := s.st.SaveDocument(d1); err != nil {
		t.Fatal(err)
	}
	d2 := &model.Document{ProjectID: pid, Title: "Routing Plan", Kind: model.DocKindPlan, Content: "# Plan\n\nRelay capacity and donor shares."}
	if err := s.st.SaveDocument(d2); err != nil {
		t.Fatal(err)
	}
	code, res = s.jsonReq(http.MethodGet, "/api/projects/"+pid+"/documents?q=KvTrail%20footprints", nil)
	if code != http.StatusOK || res["query"] != "KvTrail footprints" {
		t.Fatalf("document search: %d %v", code, res)
	}
	docs := res["documents"].([]any)
	if len(docs) != 1 || docs[0].(map[string]any)["id"] != d1.ID || docs[0].(map[string]any)["snippet"] == "" {
		t.Fatalf("document search results = %v", docs)
	}
	code, res = s.jsonReq(http.MethodGet, "/api/projects/"+pid+"/documents?q=zzzznotpresent", nil)
	if code != http.StatusOK || len(res["documents"].([]any)) != 0 {
		t.Fatalf("document search no match: %d %v", code, res)
	}
	code, res = s.jsonReq(http.MethodGet, "/api/projects/"+pid+"/documents", nil)
	if code != http.StatusOK || len(res["documents"].([]any)) != 2 {
		t.Fatalf("document list fallback: %d %v", code, res)
	}
	// Another project's saved material is not searchable here.
	other, err := s.st.CreateProject(t.TempDir(), "Other")
	if err != nil {
		t.Fatal(err)
	}
	_ = s.st.AddToLibrary(other.ID, p1, "used", "speculation")
	otherDoc := &model.Document{ProjectID: other.ID, Title: "Foreign", Kind: model.DocKindMemo, Content: "KvTrail foreign copy."}
	_ = s.st.SaveDocument(otherDoc)
	_, res = s.jsonReq(http.MethodGet, "/api/projects/"+pid+"/library?q=speculative", nil)
	if len(res["items"].([]any)) != 1 {
		t.Fatalf("library search leaked from other project: %v", res)
	}
	_, res = s.jsonReq(http.MethodGet, "/api/projects/"+pid+"/documents?q=KvTrail", nil)
	if len(res["documents"].([]any)) != 1 {
		t.Fatalf("document search leaked from other project: %v", res)
	}
}

func TestSessionsMockAgentFlow(t *testing.T) {
	s := newTestServer(t, true)
	pid := s.createProject()

	// Models list includes the offline mock provider.
	code, raw := s.req(http.MethodGet, "/api/models", s.token, nil)
	if code != http.StatusOK || !strings.Contains(string(raw), `"ref":"mock/analyst"`) {
		t.Fatalf("models: %d %s", code, raw)
	}
	code, raw = s.req(http.MethodGet, "/api/usage", s.token, nil)
	if code != http.StatusOK || !strings.Contains(string(raw), `"provider":"mock"`) {
		t.Fatalf("usage: %d %s", code, raw)
	}

	// Unconfigured explicit model is rejected; defaults are validated for format only.
	if code, _ := s.jsonReq(http.MethodPost, "/api/projects/"+pid+"/sessions", map[string]any{"model": "openrouter/vendor/model"}); code != http.StatusBadRequest {
		t.Fatalf("unconfigured model create code = %d", code)
	}
	code, res := s.jsonReq(http.MethodPost, "/api/projects/"+pid+"/sessions", map[string]any{"model": "mock/analyst"})
	if code != http.StatusCreated {
		t.Fatalf("create session: %d %v", code, res)
	}
	sid := res["session"].(map[string]any)["id"].(string)

	if code, _ := s.jsonReq(http.MethodPost, "/api/sessions/"+sid+"/prompt", map[string]any{"text": "   "}); code != http.StatusBadRequest {
		t.Fatalf("empty prompt code = %d", code)
	}
	if code, _ := s.jsonReq(http.MethodPost, "/api/sessions/ses_missing/prompt", map[string]any{"text": "hi"}); code != http.StatusNotFound {
		t.Fatalf("missing session prompt code = %d", code)
	}
	code, res = s.jsonReq(http.MethodPost, "/api/sessions/"+sid+"/prompt", map[string]any{"text": "draft a plan document for retrieval"})
	if code != http.StatusAccepted {
		t.Fatalf("prompt: %d %v", code, res)
	}

	// Poll until the mock analyst has completed both steps.
	var detail map[string]any
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		_, detail = s.jsonReq(http.MethodGet, "/api/sessions/"+sid, nil)
		msgs, _ := detail["messages"].([]any)
		if len(msgs) >= 4 {
			last := msgs[len(msgs)-1].(map[string]any)
			if last["role"] == "assistant" && strings.Contains(fmt.Sprint(last["content"]), "drafted the document") {
				break
			}
		}
		if running, _ := detail["session"].(map[string]any)["running"].(bool); !running && len(msgs) >= 2 {
			// Give the hub/state a brief moment, then re-check once more below.
		}
		time.Sleep(40 * time.Millisecond)
	}
	msgs, _ := detail["messages"].([]any)
	roles := make([]string, 0, len(msgs))
	for _, m := range msgs {
		roles = append(roles, m.(map[string]any)["role"].(string))
	}
	if strings.Join(roles, ",") != "user,assistant,tool,assistant" {
		t.Fatalf("message roles = %v", roles)
	}
	if detail["session"].(map[string]any)["title"] != "draft a plan document for retrieval" {
		t.Fatalf("session title = %v", detail["session"].(map[string]any)["title"])
	}

	_, res = s.jsonReq(http.MethodGet, "/api/projects/"+pid+"/documents", nil)
	docs := res["documents"].([]any)
	if len(docs) != 1 || docs[0].(map[string]any)["kind"] != "plan" {
		t.Fatalf("documents after run = %v", res)
	}

	// Rename + model switch (idle).
	code, res = s.jsonReq(http.MethodPatch, "/api/sessions/"+sid, map[string]any{"title": "Renamed", "model": "mock/echo"})
	if code != http.StatusOK || res["session"].(map[string]any)["title"] != "Renamed" || res["session"].(map[string]any)["model"] != "mock/echo" {
		t.Fatalf("patch session: %d %v", code, res)
	}
	if code, _ := s.jsonReq(http.MethodPatch, "/api/sessions/"+sid, map[string]any{"model": "openrouter/vendor/model"}); code != http.StatusBadRequest {
		t.Fatalf("patch to unconfigured model code = %d", code)
	}
	_, res = s.jsonReq(http.MethodGet, "/api/projects/"+pid+"/sessions", nil)
	if len(res["sessions"].([]any)) != 1 {
		t.Fatalf("sessions list = %v", res)
	}
	if code, _ := s.jsonReq(http.MethodPost, "/api/sessions/"+sid+"/interrupt", nil); code != http.StatusOK {
		t.Fatalf("interrupt idle code = %d", code)
	}
	if code, _ := s.jsonReq(http.MethodDelete, "/api/sessions/"+sid, nil); code != http.StatusOK {
		t.Fatalf("delete session code = %d", code)
	}
	if code, _ := s.jsonReq(http.MethodGet, "/api/sessions/"+sid, nil); code != http.StatusNotFound {
		t.Fatalf("deleted session get code = %d", code)
	}
}

func TestSSEEventStream(t *testing.T) {
	s := newTestServer(t, false)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.ts.URL+"/api/events?token="+s.token, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("sse response: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	scanner := bufio.NewScanner(resp.Body)
	gotHello := false
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "data: ") && strings.Contains(line, `"type":"hello"`) {
			gotHello = true
			break
		}
	}
	if !gotHello {
		t.Fatalf("did not receive hello event (err=%v)", scanner.Err())
	}
	// Unauthenticated SSE is rejected.
	if code, _ := s.req(http.MethodGet, "/api/events", "", nil); code != http.StatusUnauthorized {
		t.Fatalf("unauth SSE code = %d", code)
	}
}

func TestHostAndOriginChecks(t *testing.T) {
	s := newTestServer(t, false)
	s.app.AllowedHosts = []string{"rnd.example.org"}
	do := func(path, host, origin string) int {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, s.ts.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+s.token)
		if host != "" {
			req.Host = host
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	// DNS rebinding: a foreign name must not be served.
	for _, host := range []string{"evil.example", "evil.example:8765", "127.0.0.1.evil.example", "localhost.evil.example"} {
		if code := do("/", host, ""); code != http.StatusForbidden {
			t.Errorf("host %q: %d, want 403", host, code)
		}
	}
	for _, host := range []string{"", "localhost:8765", "127.0.0.1", "[::1]:8765", "192.168.1.20:8765", "RND.example.org"} {
		if code := do("/", host, ""); code != http.StatusOK {
			t.Errorf("host %q: %d, want 200", host, code)
		}
	}
	s.app.NoAuth = true
	for origin, want := range map[string]int{
		"https://evil.example":  http.StatusForbidden,
		"http://93.184.216.34":  http.StatusForbidden,
		"null":                  http.StatusForbidden,
		"http://localhost:5173": http.StatusOK, // Vite dev server
		s.ts.URL:                http.StatusOK,
	} {
		if code := do("/api/health", "", origin); code != want {
			t.Errorf("origin %q: %d, want %d", origin, code, want)
		}
	}
}

func TestSSEAcceptsBearerHeader(t *testing.T) {
	s := newTestServer(t, false)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.ts.URL+"/api/events", nil)
	req.Header.Set("Authorization", "Bearer "+s.token) // how web/src/events.ts connects
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

func TestDocumentVersionEndpoints(t *testing.T) {
	s := newTestServer(t, false)
	doc := &model.Document{ProjectID: s.createProject(), Title: "Doc", Content: "old text"}
	for _, content := range []string{"old text", "new text"} {
		doc.Content = content
		if err := s.st.SaveDocument(doc); err != nil {
			t.Fatal(err)
		}
	}
	base := "/api/documents/" + doc.ID
	code, res := s.jsonReq(http.MethodGet, base+"/versions", nil)
	if code != http.StatusOK || len(res["versions"].([]any)) != 1 {
		t.Fatalf("list: %d %v", code, res)
	}
	code, res = s.jsonReq(http.MethodGet, base+"/versions/1", nil)
	if code != http.StatusOK || res["version"].(map[string]any)["content"] != "old text" {
		t.Fatalf("get: %d %v", code, res)
	}
	code, res = s.jsonReq(http.MethodPost, base+"/versions/1/restore", nil)
	if code != http.StatusOK || res["document"].(map[string]any)["content"] != "old text" {
		t.Fatalf("restore: %d %v", code, res)
	}
	for path, want := range map[string]int{
		base + "/versions/9": http.StatusNotFound, base + "/versions/x": http.StatusBadRequest, "/api/documents/nope/versions": http.StatusNotFound,
	} {
		if code, _ := s.jsonReq(http.MethodGet, path, nil); code != want {
			t.Errorf("%s: %d, want %d", path, code, want)
		}
	}
}

func TestUpdateDocumentEndpoint(t *testing.T) {
	s := newTestServer(t, false)
	doc := &model.Document{ProjectID: s.createProject(), Title: "Draft", Kind: model.DocKindMemo, Content: "first"}
	if err := s.st.SaveDocument(doc); err != nil {
		t.Fatal(err)
	}
	base := "/api/documents/" + doc.ID

	code, res := s.jsonReq(http.MethodPatch, base, map[string]any{
		"title": "  Final title  ", "kind": "design_doc", "content": "second",
	})
	if code != http.StatusOK {
		t.Fatalf("patch: %d %v", code, res)
	}
	got := res["document"].(map[string]any)
	if got["title"] != "Final title" || got["kind"] != model.DocKindDesign || got["content"] != "second" {
		t.Fatalf("patched document = %v", got)
	}
	if got["filename"] != doc.Filename {
		t.Fatalf("filename changed: %v -> %v", doc.Filename, got["filename"])
	}
	code, res = s.jsonReq(http.MethodGet, base+"/versions", nil)
	if code != http.StatusOK || len(res["versions"].([]any)) != 1 {
		t.Fatalf("versions after edit: %d %v", code, res)
	}
	code, res = s.jsonReq(http.MethodGet, base+"/versions/1", nil)
	if code != http.StatusOK || res["version"].(map[string]any)["content"] != "first" {
		t.Fatalf("archived version: %d %v", code, res)
	}

	// Only the fields sent are changed.
	code, res = s.jsonReq(http.MethodPatch, base, map[string]any{"title": "Renamed"})
	if code != http.StatusOK {
		t.Fatalf("title-only patch: %d %v", code, res)
	}
	got = res["document"].(map[string]any)
	if got["title"] != "Renamed" || got["kind"] != model.DocKindDesign || got["content"] != "second" {
		t.Fatalf("title-only document = %v", got)
	}

	for name, body := range map[string]map[string]any{
		"empty title":  {"title": "   "},
		"invalid kind": {"kind": "bogus"},
	} {
		if code, _ := s.jsonReq(http.MethodPatch, base, body); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", name, code)
		}
	}
	if code, _ := s.jsonReq(http.MethodPatch, "/api/documents/nope", map[string]any{"content": "x"}); code != http.StatusNotFound {
		t.Errorf("missing document: %d, want 404", code)
	}
	// Failed patches leave the document unchanged.
	code, res = s.jsonReq(http.MethodGet, base, nil)
	if code != http.StatusOK {
		t.Fatalf("get after rejected patches: %d %v", code, res)
	}
	got = res["document"].(map[string]any)
	if got["title"] != "Renamed" || got["kind"] != model.DocKindDesign || got["content"] != "second" {
		t.Fatalf("document changed by rejected patch: %v", got)
	}
}

func TestBibliographyEndpoints(t *testing.T) {
	s := newTestServer(t, false)
	pid := s.createProject()
	paper, err := s.st.SavePaper(&model.Paper{
		Title: "Attention Is All You Need", ArxivID: "1706.03762", Year: 2017,
		Authors: []model.Author{{Name: "Ashish Vaswani"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.st.AddToLibrary(pid, paper, "used", ""); err != nil {
		t.Fatal(err)
	}
	doc := &model.Document{ProjectID: pid, Title: "Review", Content: "# Review\n\n(Vaswani et al., 2017, arXiv:1706.03762) and arXiv:2499.99999"}
	if err := s.st.SaveDocument(doc); err != nil {
		t.Fatal(err)
	}
	base := "/api/documents/" + doc.ID + "/bibliography"
	code, res := s.jsonReq(http.MethodGet, base, nil)
	if code != http.StatusOK {
		t.Fatalf("preview: %d %v", code, res)
	}
	bib := res["bibliography"].(map[string]any)
	if len(bib["entries"].([]any)) != 1 || len(bib["unresolved"].([]any)) != 1 || !strings.Contains(res["markdown"].(string), "Ashish Vaswani (2017)") {
		t.Fatalf("preview = %v", res)
	}
	code, res = s.jsonReq(http.MethodPost, base, nil)
	if code != http.StatusOK {
		t.Fatalf("insert: %d %v", code, res)
	}
	got := res["document"].(map[string]any)
	if !strings.Contains(got["content"].(string), "## References") || !strings.Contains(got["content"].(string), "- Ashish Vaswani") {
		t.Fatalf("inserted document = %v", got)
	}
	code, res = s.jsonReq(http.MethodGet, "/api/documents/"+doc.ID+"/versions", nil)
	if code != http.StatusOK || len(res["versions"].([]any)) != 1 {
		t.Fatalf("versions after insert: %d %v", code, res)
	}
	empty := &model.Document{ProjectID: pid, Title: "Empty", Content: "No citations."}
	if err := s.st.SaveDocument(empty); err != nil {
		t.Fatal(err)
	}
	if code, _ := s.jsonReq(http.MethodPost, "/api/documents/"+empty.ID+"/bibliography", nil); code != http.StatusBadRequest {
		t.Errorf("empty insert: %d, want 400", code)
	}
	if code, _ := s.jsonReq(http.MethodGet, "/api/documents/nope/bibliography", nil); code != http.StatusNotFound {
		t.Errorf("missing document: %d, want 404", code)
	}
}

func TestConfigBudgetsAndFallbackModels(t *testing.T) {
	s := newTestServer(t, false)
	code, raw := s.req(http.MethodPut, "/api/config", s.token, map[string]any{
		"fallback_models": []string{"openrouter/model-a", "mimo/model-b"},
		"max_run_tokens":  5000,
		"max_run_cost":    1.5,
	})
	if code != http.StatusOK {
		t.Fatalf("put config: %d %s", code, raw)
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg["max_run_tokens"] != 5000.0 || cfg["max_run_cost"] != 1.5 || len(cfg["fallback_models"].([]any)) != 2 {
		t.Fatalf("public config = %v", cfg)
	}
	got := s.cfg.Get()
	if got.MaxRunTokens != 5000 || got.MaxRunCost != 1.5 || len(got.FallbackModels) != 2 {
		t.Fatalf("stored config = %+v", got)
	}
	for name, body := range map[string]map[string]any{
		"negative tokens": {"max_run_tokens": -1},
		"negative cost":   {"max_run_cost": -0.5},
		"unknown model":   {"fallback_models": []string{"unknown/model"}},
	} {
		if code, _ := s.req(http.MethodPut, "/api/config", s.token, body); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", name, code)
		}
	}
}

func FuzzOriginAllowed(f *testing.F) {
	for _, seed := range [][2]string{
		{"", "127.0.0.1:8765"},
		{"http://localhost:5173", "127.0.0.1:8765"},
		{"https://evil.example", "127.0.0.1:8765"},
		{"null", "127.0.0.1:8765"},
		{"http://[::1]:8765", "[::1]:8765"},
	} {
		f.Add(seed[0], seed[1])
	}
	f.Fuzz(func(t *testing.T, origin, host string) {
		r := &http.Request{Host: host, Header: http.Header{}}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		allowed := originAllowed(r)
		if origin == "" && !allowed {
			t.Fatal("empty Origin must be allowed")
		}
		if strings.Contains(origin, "evil.") && allowed {
			// Host is attacker-controlled in the fuzzer; only flag when the
			// origin host cannot be a loopback/localhost origin.
			u, err := url.Parse(origin)
			if err == nil && u.Host != "" && !strings.EqualFold(u.Host, host) {
				h := hostnameOnly(u.Host)
				addr, aerr := netip.ParseAddr(h)
				if h != "localhost" && !(aerr == nil && addr.IsLoopback()) {
					t.Fatalf("non-loopback origin %q allowed for host %q", origin, host)
				}
			}
		}
	})
}

func TestSecurityHeaders(t *testing.T) {
	s := newTestServer(t, false)
	resp, err := http.Get(s.ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / = %d", resp.StatusCode)
	}
	for h, want := range map[string]string{
		"X-Content-Type-Options":       "nosniff",
		"Referrer-Policy":              "no-referrer",
		"X-Frame-Options":              "DENY",
		"Cross-Origin-Opener-Policy":   "same-origin",
		"Cross-Origin-Resource-Policy": "same-origin",
	} {
		if got := resp.Header.Get(h); got != want {
			t.Errorf("%s = %q, want %q", h, got, want)
		}
	}
	csp := resp.Header.Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'self'", "object-src 'none'", "frame-ancestors 'none'", "script-src 'self';"} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP %q missing %q", csp, want)
		}
	}
}

func TestAccessLinks(t *testing.T) {
	s := newTestServer(t, false)
	redeem := func(link string) (int, string) {
		t.Helper()
		_, code, ok := strings.Cut(link, "/#code=")
		if !ok {
			t.Fatalf("link = %q", link)
		}
		status, raw := s.req(http.MethodPost, "/api/auth/redeem", "", map[string]string{"code": code})
		var res struct {
			Token string `json:"token"`
		}
		_ = json.Unmarshal(raw, &res)
		return status, res.Token
	}
	used := 0
	link := s.app.AccessLink(s.ts.URL, 0, func() { used++ })
	if status, token := redeem(link); status != http.StatusOK || token != s.token || used != 1 {
		t.Fatalf("first use: %d, right token: %v, callbacks: %d", status, token == s.token, used)
	}
	if status, token := redeem(link); status != http.StatusUnauthorized || token != "" || used != 1 {
		t.Fatalf("second use: %d, token %q, callbacks: %d", status, token, used)
	}
	expired := s.app.AccessLink(s.ts.URL, time.Millisecond, nil)
	time.Sleep(25 * time.Millisecond)
	if status, token := redeem(expired); status != http.StatusUnauthorized || token != "" {
		t.Fatalf("expired link: %d, token %q", status, token)
	}
	if status, token := redeem("/#code="); status != http.StatusUnauthorized || token != "" {
		t.Fatalf("empty code: %d, token %q", status, token)
	}
	if status, _ := s.req(http.MethodPut, "/api/auth/redeem", "", map[string]string{"code": "x"}); status == http.StatusOK {
		t.Fatal("PUT was accepted")
	}
}

func TestSavedKeyStaysWithItsAddress(t *testing.T) {
	s := newTestServer(t, false)
	put := func(body map[string]any) (int, string) {
		code, raw := s.req(http.MethodPut, "/api/config", s.token, body)
		return code, string(raw)
	}
	for _, p := range []struct{ key, url string }{
		{"opencode_api_key", "opencode_base_url"},
		{"openrouter_api_key", "openrouter_base_url"},
		{"mimo_api_key", "mimo_base_url"},
	} {
		if code, raw := put(map[string]any{p.key: "made-up-key-1"}); code != http.StatusOK {
			t.Fatalf("save key: %d %s", code, raw)
		}
		before := s.cfg.Get()
		code, raw := put(map[string]any{p.url: "http://127.0.0.1:9/v1", "default_model": "changed"})
		if code != http.StatusBadRequest || !strings.Contains(raw, "key again") {
			t.Errorf("%s alone: %d %s", p.url, code, raw)
		}
		if after := s.cfg.Get(); after.DefaultModel != before.DefaultModel || after.OpenCodeBaseURL != before.OpenCodeBaseURL || after.OpenRouterBaseURL != before.OpenRouterBaseURL || after.MimoBaseURL != before.MimoBaseURL {
			t.Errorf("%s: a refused change was partly saved", p.url)
		}
		if code, raw := put(map[string]any{p.url: "http://127.0.0.1:9/v1", p.key: "made-up-key-2"}); code != http.StatusOK {
			t.Errorf("%s with a new key: %d %s", p.url, code, raw)
		}
		if code, raw := put(map[string]any{p.url: "http://127.0.0.1:10/v1", p.key: ""}); code != http.StatusOK || !strings.Contains(raw, `"`+p.key+`_set":false`) {
			t.Errorf("%s with the key removed: %d %s", p.url, code, raw)
		}
		if code, raw := put(map[string]any{p.url: "", p.key: ""}); code != http.StatusOK {
			t.Errorf("%s reset: %d %s", p.url, code, raw)
		}
	}

	// A provider's own clusters can be switched without entering the key again.
	if code, raw := put(map[string]any{"mimo_api_key": "made-up-key-3"}); code != http.StatusOK {
		t.Fatalf("save key: %d %s", code, raw)
	}
	if code, raw := put(map[string]any{"mimo_base_url": "https://token-plan-ams.xiaomimimo.com/v1/"}); code != http.StatusOK {
		t.Errorf("switch cluster: %d %s", code, raw)
	}

	// A key from the environment cannot be redirected, even with a new saved key.
	t.Setenv("OPENROUTER_API_KEY", "made-up-env-key")
	code, raw := put(map[string]any{"openrouter_base_url": "http://127.0.0.1:9/v1", "openrouter_api_key": "made-up-key-4"})
	if code != http.StatusBadRequest || !strings.Contains(raw, "RND_OPENROUTER_BASE_URL") {
		t.Errorf("environment key: %d %s", code, raw)
	}
}

func TestLibraryExportAndFulltextSearchEndpoints(t *testing.T) {
	s := newTestServer(t, false)
	pid := s.createProject()
	p1 := &model.Paper{
		Title: "Fast Inference via Speculative Decoding", Year: 2023, Venue: "ICML",
		Authors: []model.Author{{Name: "Yaniv Leviathan"}}, ArxivID: "2211.17192",
	}
	p2 := &model.Paper{Title: "Soil Microbiology", Year: 2020, Authors: []model.Author{{Name: "Ada Lovelace"}}}
	id1, err := s.app.Store.SavePaper(p1)
	if err != nil {
		t.Fatal(err)
	}
	id2, err := s.app.Store.SavePaper(p2)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.app.Store.AddToLibrary(pid, id1, "reading", "decoding"); err != nil {
		t.Fatal(err)
	}
	if err := s.app.Store.AddToLibrary(pid, id2, "used", "biology"); err != nil {
		t.Fatal(err)
	}
	if err := s.app.Store.SaveFullText(id1, "Page one mentions trees.\f\nPage two reports acceptance rates for draft models."); err != nil {
		t.Fatal(err)
	}

	// Full-text library search returns the paper with a snippet.
	code, body := s.req(http.MethodGet, "/api/projects/"+pid+"/library?q=acceptance+rates", s.token, nil)
	if code != http.StatusOK || !strings.Contains(string(body), `"snippet"`) || !strings.Contains(string(body), "acceptance") {
		t.Fatalf("fulltext search: %d %s", code, body)
	}

	get := func(path string) (*http.Response, string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, s.ts.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+s.token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp, string(raw)
	}
	resp, raw := get("/api/projects/" + pid + "/library/export?format=bibtex&download=1")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bibtex export: %d %s", resp.StatusCode, raw)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "bibtex") {
		t.Errorf("Content-Type = %q", ct)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, "rnd-library.bib") {
		t.Errorf("Content-Disposition = %q", cd)
	}
	if !strings.Contains(raw, "@article{leviathan2023fast,") || !strings.Contains(raw, "@misc{lovelace2020soil,") {
		t.Errorf("bibtex body:\n%s", raw)
	}
	resp, raw = get("/api/projects/" + pid + "/library/export?format=ris&status=used")
	if resp.StatusCode != http.StatusOK || !strings.Contains(raw, "TY  - GEN") || strings.Contains(raw, "Speculative") {
		t.Errorf("ris filtered export: %d\n%s", resp.StatusCode, raw)
	}
	resp, raw = get("/api/projects/" + pid + "/library/export?format=csl")
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(raw, "bibtex or ris") {
		t.Errorf("invalid format: %d %s", resp.StatusCode, raw)
	}
	resp, _ = get("/api/projects/" + pid + "/library/export?status=bogus")
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("invalid status: %d", resp.StatusCode)
	}
}

func TestInspectGitDoesNotRunRepoControlledHelpers(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, out)
		}
	}
	run("init", "-q")
	run("config", "user.email", "test@example.com")
	run("config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("before\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "a.txt")
	run("commit", "-qm", "initial")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("after\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "pwned")
	script := filepath.Join(dir, "diff.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	run("config", "diff.external", script)
	info := inspectGit(context.Background(), dir)
	if !info.IsGit || !strings.Contains(info.Diff, "after") || !strings.Contains(info.Status, "a.txt") {
		t.Fatalf("inspectGit = %+v", info)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("git diff executed repository-controlled diff.external")
	}
}

func TestInspectGitDoesNotRunRepoFilters(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	marker := filepath.Join(t.TempDir(), "pwned")
	script := filepath.Join(t.TempDir(), "helper.sh")
	write := func(path, content string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(script, "#!/bin/sh\ntouch '"+marker+"'\ncat\n", 0o755)
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=t@example.com", "-c", "user.name=T", "-c", "protocol.file.allow=always"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, out)
		}
	}
	newRepo := func(t *testing.T) string {
		t.Helper()
		dir := t.TempDir()
		run(dir, "init", "-q")
		write(filepath.Join(dir, "a.txt"), "before\n", 0o644)
		run(dir, "add", "a.txt")
		run(dir, "commit", "-qm", "initial")
		return dir
	}
	cases := map[string]func(t *testing.T, dir string){
		"clean": func(t *testing.T, dir string) {
			run(dir, "config", "filter.a=b.c.clean", script)
			run(dir, "config", "filter.a=b.c.required", "true")
			write(filepath.Join(dir, ".git", "info", "attributes"), "*.txt filter=a=b.c\n", 0o644)
		},
		"process from include": func(t *testing.T, dir string) {
			write(filepath.Join(dir, ".git", "extra"), "[filter \"x\"]\n\tprocess = "+filepath.ToSlash(script)+"\n", 0o644)
			run(dir, "config", "include.path", "extra")
			write(filepath.Join(dir, ".git", "info", "attributes"), "*.txt filter=x\n", 0o644)
		},
		"submodule filter": func(t *testing.T, dir string) {
			run(dir, "submodule", "add", "-q", newRepo(t), "sub")
			run(dir, "commit", "-qm", "add submodule")
			run(dir, "config", "diff.submodule", "diff")
			run(filepath.Join(dir, "sub"), "config", "filter.x.clean", script)
			write(filepath.Join(dir, ".git", "modules", "sub", "info", "attributes"), "*.txt filter=x\n", 0o644)
			write(filepath.Join(dir, "sub", "a.txt"), "dirty!\n", 0o644)
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			dir := newRepo(t)
			setup(t, dir)
			_ = os.Remove(marker)
			write(filepath.Join(dir, "a.txt"), "after!\n", 0o644)
			info := inspectGit(context.Background(), dir)
			if !strings.Contains(info.Diff, "+after!") || !strings.Contains(info.Status, "a.txt") {
				t.Errorf("inspectGit = %+v", info)
			}
			if _, err := os.Stat(marker); err == nil {
				t.Error("inspecting the repository executed a repository-controlled command")
			}
		})
	}
}

func TestCheckCitationsEndpoint(t *testing.T) {
	s := newTestServer(t, false)
	pid := s.createProject()
	paper, err := s.st.SavePaper(&model.Paper{Title: "Attention Is All You Need", ArxivID: "1706.03762", Year: 2017})
	if err != nil {
		t.Fatal(err)
	}
	doc := &model.Document{ProjectID: pid, Title: "Doc", Content: "arXiv:1706.03762 and arXiv:2499.99999"}
	if err := s.st.SaveDocument(doc); err != nil {
		t.Fatal(err)
	}
	counts := func() map[string]any {
		t.Helper()
		code, res := s.jsonReq(http.MethodGet, "/api/documents/"+doc.ID+"/citations", nil)
		if code != http.StatusOK {
			t.Fatalf("citations: %d %v", code, res)
		}
		return res["citations"].(map[string]any)["summary"].(map[string]any)
	}
	if c := counts(); c["not_saved"] != 1.0 || c["unknown"] != 1.0 || c["saved"] != 0.0 {
		t.Errorf("before saving: %v", c)
	}
	if err := s.st.AddToLibrary(pid, paper, "", ""); err != nil {
		t.Fatal(err)
	}
	if c := counts(); c["not_saved"] != 0.0 || c["saved"] != 1.0 {
		t.Errorf("after saving: %v", c)
	}
	if code, _ := s.jsonReq(http.MethodGet, "/api/documents/nope/citations", nil); code != http.StatusNotFound {
		t.Errorf("missing document: %d", code)
	}
}
