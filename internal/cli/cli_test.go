package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kdsmith18542/rnd/internal/config"
	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/research"
	"github.com/kdsmith18542/rnd/internal/store"
)

func setupCLIEnv(t *testing.T) {
	t.Helper()
	t.Setenv("RND_CONFIG_DIR", t.TempDir())
	t.Setenv("RND_DATA_DIR", t.TempDir())
	for _, k := range []string{"RND_DB", "RND_PROJECT", "RND_ENABLE_MOCK", "RND_DEFAULT_MODEL", "SEMANTIC_SCHOLAR_API_KEY", "OPENCODE_API_KEY", "OPENROUTER_API_KEY", "MIMO_API_KEY"} {
		t.Setenv(k, "")
	}
}

func runCLI(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	root := NewRootCmd()
	var out, errBuf bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errBuf)
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), errBuf.String(), err
}

func TestDocShowExportAndBriefSearch(t *testing.T) {
	setupCLIEnv(t)
	work := t.TempDir()
	t.Chdir(work)
	projectDir := filepath.Join(work, "proj")
	if err := os.MkdirAll(projectDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "README.md"), []byte("# Demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if out, _, err := runCLI(t, "project", "add", projectDir, "--name", "Demo"); err != nil {
		t.Fatalf("project add: %v (%s)", err, out)
	}

	cfg, err := config.LoadManager()
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	projects, err := st.ListProjects()
	if err != nil || len(projects) != 1 {
		t.Fatalf("projects = %v, %v", projects, err)
	}
	pr := projects[0]

	p1, err := st.SavePaper(&model.Paper{
		Title: "Speculative Decoding on Home Routers", ArxivID: "2401.50001", Year: 2025,
		Abstract: "LONG ABSTRACT about draft acceptance on volunteer chains.", TLDR: "Draft acceptance on home chains.",
	})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := st.SavePaper(&model.Paper{Title: "Soil Microbiology Handbook", ArxivID: "2401.50002", Abstract: "Nitrogen fixation."})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddToLibrary(pr.ID, p1, "reading", "speculation,home"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddNote(pr.ID, p1, "Accepted length reached 3.2 tokens with confidence scheduling."); err != nil {
		t.Fatal(err)
	}
	if err := st.AddToLibrary(pr.ID, p2, "inbox", "biology"); err != nil {
		t.Fatal(err)
	}
	doc := &model.Document{ProjectID: pr.ID, Title: "KV Privacy Review", Kind: model.DocKindReview, Content: "# KV Privacy\n\nThe KvTrail classifier infers prompt domains.\n"}
	if err := st.SaveDocument(doc); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	// doc show prints the raw Markdown; --json returns the full document.
	if got, _, err := runCLI(t, "doc", "show", doc.ID); err != nil || got != doc.Content {
		t.Fatalf("doc show = %q, %v", got, err)
	}
	got, _, err := runCLI(t, "doc", "show", doc.ID, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var docJSON map[string]any
	if err := json.Unmarshal([]byte(got), &docJSON); err != nil {
		t.Fatalf("doc show --json: %v (%s)", err, got)
	}
	if docJSON["id"] != doc.ID || docJSON["content"] != doc.Content || docJSON["title"] != "KV Privacy Review" {
		t.Fatalf("doc show --json = %v", docJSON)
	}
	if _, _, err := runCLI(t, "doc", "show", "doc_missing"); err == nil || !strings.Contains(err.Error(), "document not found") {
		t.Fatalf("missing doc err = %v", err)
	}

	// doc export -o - streams to stdout instead of creating a file named "-".
	got, _, err = runCLI(t, "doc", "export", doc.ID, "-o", "-")
	if err != nil || got != doc.Content {
		t.Fatalf("doc export -o - = %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(work, "-")); !os.IsNotExist(err) {
		t.Fatalf("export -o - should not create a file named '-': %v", err)
	}

	// library search --json --brief returns compact flat items with no abstract.
	got, _, err = runCLI(t, "library", "search", "speculative decoding confidence", "-p", pr.ID, "--json", "--brief")
	if err != nil {
		t.Fatalf("library search --brief: %v", err)
	}
	var brief struct {
		Query string           `json:"query"`
		Count int              `json:"count"`
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal([]byte(got), &brief); err != nil {
		t.Fatalf("brief JSON: %v (%s)", err, got)
	}
	if brief.Count != 1 || len(brief.Items) != 1 {
		t.Fatalf("brief result = %s", got)
	}
	it := brief.Items[0]
	if it["paper_id"] != p1 || it["title"] != "Speculative Decoding on Home Routers" || it["status"] != "reading" {
		t.Fatalf("brief item = %v", it)
	}
	if _, ok := it["abstract"]; ok {
		t.Errorf("brief item should omit abstract: %v", it)
	}
	if _, ok := it["paper"]; ok {
		t.Errorf("brief item should be flat, not nested: %v", it)
	}
	if notes, _ := it["notes"].([]any); len(notes) != 1 || !strings.Contains(notes[0].(string), "Accepted length reached") {
		t.Errorf("brief notes = %v", it["notes"])
	}

	// Default --json still returns the full nested library items.
	full, _, err := runCLI(t, "library", "search", "speculative decoding confidence", "-p", pr.ID, "--json")
	if err != nil {
		t.Fatal(err)
	}
	if len(full) <= len(got) || !strings.Contains(full, "LONG ABSTRACT") {
		t.Fatalf("full JSON should be larger and keep abstracts (brief=%d full=%d)", len(got), len(full))
	}

	// library list --brief uses the same flat shape.
	got, _, err = runCLI(t, "library", "list", "-p", pr.ID, "--json", "--brief")
	if err != nil {
		t.Fatal(err)
	}
	var listBrief struct {
		Count int              `json:"count"`
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal([]byte(got), &listBrief); err != nil || listBrief.Count != 2 || len(listBrief.Items) != 2 {
		t.Fatalf("library list --brief = %s (%v)", got, err)
	}
	if _, ok := listBrief.Items[0]["paper"]; ok {
		t.Errorf("library list --brief items should be flat: %v", listBrief.Items[0])
	}

	// RND_PROJECT selects the project when -p is omitted (ID or path).
	t.Setenv("RND_PROJECT", pr.ID)
	got, _, err = runCLI(t, "library", "search", "accepted confidence", "--json", "--brief")
	if err != nil {
		t.Fatalf("RND_PROJECT id search: %v", err)
	}
	if err := json.Unmarshal([]byte(got), &brief); err != nil || brief.Count != 1 || brief.Items[0]["paper_id"] != p1 {
		t.Fatalf("RND_PROJECT id result = %s (%v)", got, err)
	}
	t.Setenv("RND_PROJECT", projectDir)
	got, _, err = runCLI(t, "doc", "search", "KvTrail", "--json")
	if err != nil {
		t.Fatalf("RND_PROJECT path doc search: %v", err)
	}
	var docSearch struct {
		Count     int              `json:"count"`
		Documents []map[string]any `json:"documents"`
	}
	if err := json.Unmarshal([]byte(got), &docSearch); err != nil || docSearch.Count != 1 || docSearch.Documents[0]["id"] != doc.ID {
		t.Fatalf("RND_PROJECT path doc result = %s (%v)", got, err)
	}
}

func TestCLIQueryValidationAndKindFilters(t *testing.T) {
	setupCLIEnv(t)
	work := t.TempDir()
	t.Chdir(work)
	projectDir := filepath.Join(work, "proj")
	if err := os.MkdirAll(projectDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "README.md"), []byte("# Demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, _, err := runCLI(t, "project", "add", projectDir, "--name", "Demo"); err != nil {
		t.Fatalf("project add: %v (%s)", err, out)
	}
	cfg, err := config.LoadManager()
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	projects, err := st.ListProjects()
	if err != nil || len(projects) != 1 {
		t.Fatalf("projects = %v, %v", projects, err)
	}
	pr := projects[0]

	p1, err := st.SavePaper(&model.Paper{Title: "Speculative Decoding on Home Routers", ArxivID: "2401.60001", Year: 2025})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddToLibrary(pr.ID, p1, "reading", "speculation"); err != nil {
		t.Fatal(err)
	}
	reviewDoc := &model.Document{ProjectID: pr.ID, Title: "KV Review", Kind: model.DocKindReview, Content: "# KV Review\n\nKvTrail details.\n"}
	if err := st.SaveDocument(reviewDoc); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	// Invalid --kind is rejected for import instead of silently becoming memo.
	planFile := filepath.Join(work, "plan-utf8.md")
	planContent := "# Émile Plan — KvTrail\n\nThe KvTrail study covers privacy.\n"
	if err := os.WriteFile(planFile, []byte(planContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCLI(t, "doc", "import", planFile, "-p", pr.ID, "--kind", "paln"); err == nil || !strings.Contains(err.Error(), "invalid kind") {
		t.Fatalf("import invalid kind err = %v", err)
	}
	if out, _, err := runCLI(t, "doc", "import", planFile, "-p", pr.ID, "--kind", "plan", "--filename", "plan-utf8.md"); err != nil {
		t.Fatalf("import plan: %v (%s)", err, out)
	}

	// doc list --kind filters and reports byte length (not rune count).
	got, _, err := runCLI(t, "doc", "list", "-p", pr.ID, "--kind", "plan", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var dl struct {
		Documents []map[string]any `json:"documents"`
	}
	if err := json.Unmarshal([]byte(got), &dl); err != nil {
		t.Fatalf("doc list --kind: %v (%s)", err, got)
	}
	if len(dl.Documents) != 1 || dl.Documents[0]["filename"] != "plan-utf8.md" || dl.Documents[0]["kind"] != "plan" {
		t.Fatalf("doc list --kind = %s", got)
	}
	if gotBytes, _ := dl.Documents[0]["bytes"].(float64); int(gotBytes) != len([]byte(planContent)) {
		t.Errorf("document bytes = %v, want byte length %d (rune length %d)", dl.Documents[0]["bytes"], len([]byte(planContent)), len([]rune(planContent)))
	}
	if _, _, err := runCLI(t, "doc", "list", "-p", pr.ID, "--kind", "bogus"); err == nil || !strings.Contains(err.Error(), "invalid kind") {
		t.Fatalf("doc list invalid kind err = %v", err)
	}
	if _, _, err := runCLI(t, "doc", "search", "KvTrail", "-p", pr.ID, "--kind", "bogus"); err == nil || !strings.Contains(err.Error(), "invalid kind") {
		t.Fatalf("doc search invalid kind err = %v", err)
	}

	// doc search --kind narrows results; aliases like "review" are accepted.
	parseSearch := func(out string) []map[string]any {
		t.Helper()
		var res struct {
			Count     int              `json:"count"`
			Documents []map[string]any `json:"documents"`
		}
		if err := json.Unmarshal([]byte(out), &res); err != nil {
			t.Fatalf("doc search json: %v (%s)", err, out)
		}
		if res.Count != len(res.Documents) {
			t.Fatalf("count mismatch: %s", out)
		}
		return res.Documents
	}
	got, _, err = runCLI(t, "doc", "search", "KvTrail", "-p", pr.ID, "--json")
	if err != nil {
		t.Fatal(err)
	}
	if docs := parseSearch(got); len(docs) != 2 {
		t.Fatalf("unfiltered doc search = %s", got)
	}
	got, _, err = runCLI(t, "doc", "search", "KvTrail", "-p", pr.ID, "--kind", "plan", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if docs := parseSearch(got); len(docs) != 1 || docs[0]["kind"] != "plan" {
		t.Fatalf("doc search --kind plan = %s", got)
	}
	got, _, err = runCLI(t, "doc", "search", "KvTrail", "-p", pr.ID, "--kind", "review", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if docs := parseSearch(got); len(docs) != 1 || docs[0]["id"] != reviewDoc.ID {
		t.Fatalf("doc search --kind review = %s", got)
	}

	// Blank, punctuation-only and stopword-only queries are explicit errors.
	for _, args := range [][]string{
		{"doc", "search", "   ", "-p", pr.ID},
		{"library", "search", "   ", "-p", pr.ID},
		{"library", "search", "C++ -- ?", "-p", pr.ID},
		{"doc", "search", "the of and", "-p", pr.ID},
	} {
		if _, _, err := runCLI(t, args...); err == nil {
			t.Errorf("%v should fail", args)
		} else if !strings.Contains(err.Error(), "search") && !strings.Contains(err.Error(), "searchable") {
			t.Errorf("%v err = %v", args, err)
		}
	}

	// library list validates and normalises --status, with correct plural.
	if _, _, err := runCLI(t, "library", "list", "-p", pr.ID, "--status", "bogus"); err == nil || !strings.Contains(err.Error(), "invalid status") {
		t.Fatalf("library list invalid status err = %v", err)
	}
	got, _, err = runCLI(t, "library", "list", "-p", pr.ID, "--status", "READING")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "(1 paper)") || !strings.Contains(got, "Speculative Decoding on Home Routers") {
		t.Fatalf("library list --status READING = %s", got)
	}
	got, _, err = runCLI(t, "library", "list", "-p", pr.ID, "--status", "used")
	if err != nil || !strings.Contains(got, "No library papers with status \"used\"") {
		t.Fatalf("library list filtered empty = %q, %v", got, err)
	}
}

func TestResolveProjectPrecedence(t *testing.T) {
	setupCLIEnv(t)
	rt, err := BuildRuntime()
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	prA, err := rt.Store.CreateProject(t.TempDir(), "A")
	if err != nil {
		t.Fatal(err)
	}
	prB, err := rt.Store.CreateProject(t.TempDir(), "B")
	if err != nil {
		t.Fatal(err)
	}
	prC, err := rt.Store.CreateProject(t.TempDir(), "C")
	if err != nil {
		t.Fatal(err)
	}

	// --project flag beats everything.
	t.Setenv("RND_PROJECT", prB.ID)
	if _, err := rt.Cfg.Update(func(c *config.Config) error { c.DefaultProjectID = prA.ID; return nil }); err != nil {
		t.Fatal(err)
	}
	if got, err := resolveProject(rt, prC.ID); err != nil || got.ID != prC.ID {
		t.Fatalf("flag project = %v, %v; want %s", got, err, prC.ID)
	}
	// RND_PROJECT (path or ID) beats the configured default.
	if got, err := resolveProject(rt, ""); err != nil || got.ID != prB.ID {
		t.Fatalf("RND_PROJECT id = %v, %v; want %s", got, err, prB.ID)
	}
	t.Setenv("RND_PROJECT", prB.Path)
	if got, err := resolveProject(rt, ""); err != nil || got.ID != prB.ID {
		t.Fatalf("RND_PROJECT path = %v, %v; want %s", got, err, prB.ID)
	}
	// Configured default when RND_PROJECT is empty.
	t.Setenv("RND_PROJECT", "")
	if got, err := resolveProject(rt, ""); err != nil || got.ID != prA.ID {
		t.Fatalf("configured default = %v, %v; want %s", got, err, prA.ID)
	}
	// Current directory fallback when neither is set.
	if _, err := rt.Cfg.Update(func(c *config.Config) error { c.DefaultProjectID = ""; return nil }); err != nil {
		t.Fatal(err)
	}
	t.Chdir(prC.Path)
	if got, err := resolveProject(rt, ""); err != nil || got.ID != prC.ID {
		t.Fatalf("cwd fallback = %v, %v; want %s", got, err, prC.ID)
	}
}

func TestBriefHelpers(t *testing.T) {
	p := &model.Paper{
		ID: "arxiv:2401.1", Title: "Brief Paper", Year: 2025, Venue: "Conf", CitationCnt: 7, TLDR: "Short take", Abstract: "SHOULD BE OMITTED",
		Authors: []model.Author{{Name: "A"}, {Name: "B"}, {Name: "C"}, {Name: "D"}, {Name: "E"}},
		ArxivID: "2401.1", DOI: "10.1/x", PDFURL: "https://example.org/p.pdf", Sources: []string{"arxiv", "openalex"},
	}
	b := briefPaper(p)
	if _, ok := b["abstract"]; ok {
		t.Error("briefPaper must not include the abstract")
	}
	if b["paper_id"] != "arxiv:2401.1" || b["authors"] != "A, B, C, D, et al." || b["sources"] != "arxiv,openalex" || b["citations"] != 7 || b["tldr"] != "Short take" {
		t.Fatalf("briefPaper = %v", b)
	}

	it := &model.LibraryItem{Paper: p, Status: "used", Tags: []string{"t"}, Notes: []model.Note{{Body: strings.Repeat("x", 600)}}}
	lb := briefLibraryItem(it)
	notes, _ := lb["notes"].([]string)
	if len(notes) != 1 || !strings.HasSuffix(notes[0], "…") || len([]rune(notes[0])) != 501 {
		t.Fatalf("briefLibraryItem notes not trimmed to 500 runes: len=%d", len([]rune(notes[0])))
	}
	if lb["status"] != "used" || lb["paper_id"] != "arxiv:2401.1" {
		t.Fatalf("briefLibraryItem = %v", lb)
	}

	rr := &research.RelatedResult{
		PaperID: "arxiv:1", Source: "s2",
		Items: []model.Citation{{Paper: p, Contexts: []string{strings.Repeat("c", 400)}, Intents: []string{"method"}, IsInfluential: true}},
	}
	br := briefRelated(rr)
	items, _ := br["items"].([]map[string]any)
	if len(items) != 1 || items[0]["influential"] != true {
		t.Fatalf("briefRelated = %v", br)
	}
	ctxs, _ := items[0]["citation_contexts"].([]string)
	if len(ctxs) != 1 || !strings.HasSuffix(ctxs[0], "…") || len([]rune(ctxs[0])) != 301 {
		t.Fatalf("briefRelated contexts not trimmed: %v", ctxs)
	}
	if _, ok := items[0]["abstract"]; ok {
		t.Error("briefRelated must not include abstracts")
	}
}

func TestDocHistoryAndRestore(t *testing.T) {
	setupCLIEnv(t)
	t.Chdir(t.TempDir())
	var id string
	if err := withRuntime(func(rt *Runtime) error {
		pr, err := resolveProject(rt, ".")
		if err != nil {
			return err
		}
		doc := &model.Document{ProjectID: pr.ID, Title: "Doc", Content: "first"}
		if err := rt.Store.SaveDocument(doc); err != nil {
			return err
		}
		id, doc.Content = doc.ID, "second"
		return rt.Store.SaveDocument(doc)
	}); err != nil {
		t.Fatal(err)
	}
	if out, _, err := runCLI(t, "doc", "history", id); err != nil || !strings.Contains(out, "current") || strings.Count(out, "\n") != 3 {
		t.Fatalf("history: %v\n%s", err, out)
	}
	if out, _, err := runCLI(t, "doc", "show", id, "--version", "1"); err != nil || out != "first" {
		t.Fatalf("show --version: %q, %v", out, err)
	}
	if _, _, err := runCLI(t, "doc", "restore", id, "7"); err == nil || !strings.Contains(err.Error(), "no version 7") {
		t.Fatalf("restore missing: %v", err)
	}
	if _, _, err := runCLI(t, "doc", "restore", id, "1"); err != nil {
		t.Fatal(err)
	}
	if out, _, _ := runCLI(t, "doc", "show", id); out != "first" {
		t.Fatalf("after restore: %q", out)
	}
}

func TestDocBibliography(t *testing.T) {
	setupCLIEnv(t)
	work := t.TempDir()
	t.Chdir(work)
	projectDir := filepath.Join(work, "proj")
	if err := os.MkdirAll(projectDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "README.md"), []byte("# Demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, _, err := runCLI(t, "project", "add", projectDir, "--name", "Demo"); err != nil {
		t.Fatalf("project add: %v (%s)", err, out)
	}
	cfg, err := config.LoadManager()
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	projects, err := st.ListProjects()
	if err != nil || len(projects) != 1 {
		t.Fatalf("projects = %v, %v", projects, err)
	}
	pr := projects[0]
	p, err := st.SavePaper(&model.Paper{
		Title: "Attention Is All You Need", ArxivID: "1706.03762", Year: 2017,
		Authors: []model.Author{{Name: "Ashish Vaswani"}}, Venue: "NeurIPS",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddToLibrary(pr.ID, p, "used", ""); err != nil {
		t.Fatal(err)
	}
	original := "# Review\n\nWe use attention (Vaswani et al., 2017, arXiv:1706.03762) and mystery (arXiv:2499.99999).\n"
	doc := &model.Document{ProjectID: pr.ID, Title: "Review", Kind: model.DocKindReview, Content: original}
	if err := st.SaveDocument(doc); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	out, errOut, err := runCLI(t, "doc", "bibliography", doc.ID)
	if err != nil || !strings.Contains(out, "## References") || !strings.Contains(out, "Ashish Vaswani (2017). Attention Is All You Need. NeurIPS.") {
		t.Fatalf("bibliography = %q, %v", out, err)
	}
	if !strings.Contains(errOut, "arxiv:2499.99999") {
		t.Errorf("unresolved note = %q", errOut)
	}
	out, _, err = runCLI(t, "doc", "bibliography", doc.ID, "--json")
	if err != nil || !strings.Contains(out, `"entries"`) || !strings.Contains(out, `"unresolved"`) {
		t.Fatalf("bibliography --json = %q, %v", out, err)
	}
	if out, _, err = runCLI(t, "doc", "bibliography", doc.ID, "--insert"); err != nil || !strings.Contains(out, "Inserted 1 reference") {
		t.Fatalf("bibliography --insert = %q, %v", out, err)
	}
	if out, _, err := runCLI(t, "doc", "show", doc.ID); err != nil || !strings.Contains(out, "## References") || !strings.Contains(out, "- Ashish Vaswani") {
		t.Fatalf("inserted doc = %q, %v", out, err)
	}
	if out, _, err := runCLI(t, "doc", "show", doc.ID, "--version", "1"); err != nil || out != original {
		t.Fatalf("previous version = %q, %v", out, err)
	}

	// A document with no resolvable citations cannot insert anything.
	empty := &model.Document{ProjectID: pr.ID, Title: "Empty", Content: "No citations here."}
	st2, err := store.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := st2.SaveDocument(empty); err != nil {
		t.Fatal(err)
	}
	st2.Close()
	if _, _, err := runCLI(t, "doc", "bibliography", empty.ID, "--insert"); err == nil || !strings.Contains(err.Error(), "nothing was inserted") {
		t.Fatalf("empty insert err = %v", err)
	}
}

func TestDocUpdateKeepsHistory(t *testing.T) {
	setupCLIEnv(t)
	t.Chdir(t.TempDir())
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile("d.md", []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("# Plan\none")
	out, _, err := runCLI(t, "doc", "import", "d.md")
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Fields(out[strings.Index(out, "id: "):])[1]
	write("# Plan\ntwo")
	if _, _, err := runCLI(t, "doc", "update", id, "d.md"); err != nil {
		t.Fatal(err)
	}
	if out, _, _ := runCLI(t, "doc", "show", id); out != "# Plan\ntwo" {
		t.Fatalf("content %q", out)
	}
	if out, _, _ := runCLI(t, "doc", "show", id, "--version", "1"); out != "# Plan\none" {
		t.Fatalf("version 1 %q", out)
	}
	if out, _, err := runCLI(t, "doc", "update", id, "d.md"); err != nil || !strings.Contains(out, "already up to date") {
		t.Fatalf("unchanged: %q %v", out, err)
	}
	if _, _, err := runCLI(t, "doc", "update", "doc_nope", "d.md"); err == nil {
		t.Fatal("expected not found")
	}
	if _, errOut, _ := runCLI(t, "doc", "import", "d.md"); !strings.Contains(errOut, "rnd doc update "+id) {
		t.Fatalf("no duplicate note: %q", errOut)
	}
}

func TestDocCheck(t *testing.T) {
	setupCLIEnv(t)
	t.Chdir(t.TempDir())
	if err := os.WriteFile("d.md", []byte("# Review\n\nInvented (arXiv:2499.99999).\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, errOut, err := runCLI(t, "doc", "import", "d.md")
	if err != nil {
		t.Fatal(err)
	}
	_, id, _ := strings.Cut(out, "id: ")
	id, _, _ = strings.Cut(id, "\n")
	if !strings.Contains(errOut, "1 unknown to rnd") || !strings.Contains(errOut, "rnd doc check "+id) {
		t.Errorf("import note = %q", errOut)
	}
	if out, _, err := runCLI(t, "doc", "check", id); err != nil || !strings.Contains(out, "arxiv:2499.99999 (line 3)") {
		t.Errorf("check = %q, %v", out, err)
	}
	if out, _, err := runCLI(t, "doc", "check", id, "--json"); err != nil || !strings.Contains(out, `"status":"unknown"`) {
		t.Errorf("check --json = %q, %v", out, err)
	}
	if err := os.WriteFile("d.md", []byte("# Review\n\nNo papers.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errOut, err := runCLI(t, "doc", "update", id, "d.md"); err != nil || errOut != "" {
		t.Errorf("update note = %q, %v", errOut, err)
	}
}
