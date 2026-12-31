package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kdsmith18542/rnd/internal/model"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestCache(t *testing.T) {
	st := newTestStore(t)
	if _, ok := st.CacheGet("missing"); ok {
		t.Fatal("expected cache miss")
	}
	if err := st.CacheSet("k", "v", time.Minute); err != nil {
		t.Fatal(err)
	}
	if v, ok := st.CacheGet("k"); !ok || v != "v" {
		t.Fatalf("cache get = %q, %v", v, ok)
	}
	if err := st.CacheSet("expired", "v", -time.Second); err != nil {
		t.Fatal(err)
	}
	if _, ok := st.CacheGet("expired"); ok {
		t.Fatal("expected expired entry to be a miss")
	}
	if entries, _ := st.CacheStats(); entries != 1 {
		t.Fatalf("entries = %d", entries)
	}
	if err := st.CacheClear(); err != nil {
		t.Fatal(err)
	}
	if entries, _ := st.CacheStats(); entries != 0 {
		t.Fatalf("entries after clear = %d", entries)
	}
}

func TestReserveRateSlot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rates.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if w := st.ReserveRateSlot("arxiv", 3*time.Second); w > 50*time.Millisecond {
		t.Fatalf("first slot should be immediate, waited %v", w)
	}
	w := st.ReserveRateSlot("arxiv", 3*time.Second)
	if w < 2500*time.Millisecond || w > 3*time.Second+50*time.Millisecond {
		t.Fatalf("second slot wait = %v, want ~3s", w)
	}
	// Independent sources do not block each other.
	if w := st.ReserveRateSlot("openalex", 100*time.Millisecond); w > 50*time.Millisecond {
		t.Fatalf("other source waited %v", w)
	}
	// A second store on the same database (another CLI process) sees the reservation.
	st2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	if w := st2.ReserveRateSlot("arxiv", 3*time.Second); w < 2*time.Second {
		t.Fatalf("cross-process reservation not shared: wait = %v", w)
	}
}

func TestSavePaperAliasesAndMerge(t *testing.T) {
	st := newTestStore(t)
	p1 := &model.Paper{Title: "Paper One", DOI: "10.1000/one", S2ID: "s2one", Abstract: "from s2", CitationCnt: 3, Sources: []string{"s2"}}
	id1, err := st.SavePaper(p1)
	if err != nil {
		t.Fatal(err)
	}
	if id1 != "doi:10.1000/one" || p1.ID != id1 {
		t.Fatalf("id1 = %q, p1.ID = %q", id1, p1.ID)
	}
	// Same paper via arXiv + OpenAlex should resolve to the existing ID and merge fields.
	p2 := &model.Paper{Title: "Paper One", DOI: "10.1000/one", ArxivID: "2401.00001", OpenAlexID: "W42", TLDR: "tl;dr", CitationCnt: 10, Sources: []string{"openalex"}}
	id2, err := st.SavePaper(p2)
	if err != nil {
		t.Fatal(err)
	}
	if id2 != id1 {
		t.Fatalf("id2 = %q, want existing %q", id2, id1)
	}
	for _, alias := range []string{"doi:10.1000/one", "arxiv:2401.00001", "s2:s2one", "openalex:W42"} {
		got, err := st.GetPaperByAlias(alias)
		if err != nil {
			t.Fatalf("alias %q: %v", alias, err)
		}
		if got.ID != id1 || got.TLDR != "tl;dr" || got.Abstract != "from s2" || got.CitationCnt != 10 {
			t.Fatalf("alias %q merged paper = %+v", alias, got)
		}
	}
	if _, err := st.GetPaperByAlias("doi:10.9999/none"); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestProjectsLibraryAndNotes(t *testing.T) {
	st := newTestStore(t)
	dir := t.TempDir()
	pr, err := st.CreateProject(dir, "My Project")
	if err != nil {
		t.Fatal(err)
	}
	if pr.Name != "My Project" || pr.Path == "" {
		t.Fatalf("project = %+v", pr)
	}
	if _, err := st.CreateProject(dir, ""); err == nil {
		t.Fatal("expected duplicate path error")
	}
	again, err := st.EnsureProject(dir)
	if err != nil || again.ID != pr.ID {
		t.Fatalf("EnsureProject = %+v, %v", again, err)
	}

	p := &model.Paper{Title: "Library Paper", ArxivID: "2401.00002", CitationCnt: 1}
	pid, _ := st.SavePaper(p)
	if err := st.AddToLibrary(pr.ID, pid, "", ""); err != nil {
		t.Fatal(err)
	}
	it, err := st.GetLibraryItem(pr.ID, pid)
	if err != nil {
		t.Fatal(err)
	}
	if it.Status != "inbox" {
		t.Fatalf("default status = %q", it.Status)
	}
	if err := st.AddToLibrary(pr.ID, pid, "reading", "rag, retrieval, rag"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddNote(pr.ID, pid, "first note"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddNote(pr.ID, pid, "second note"); err != nil {
		t.Fatal(err)
	}
	items, err := st.ListLibrary(pr.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Status != "reading" || len(items[0].Tags) != 2 || len(items[0].Notes) != 2 {
		t.Fatalf("library = %+v", items)
	}
	if err := st.SetLibraryItem(pr.ID, pid, "used", ""); err != nil {
		t.Fatal(err)
	}
	it, _ = st.GetLibraryItem(pr.ID, pid)
	if it.Status != "used" || len(it.Tags) != 0 {
		t.Fatalf("after SetLibraryItem = %+v", it)
	}
	if _, err := st.AddNote(pr.ID, pid, "   "); err == nil {
		t.Fatal("expected empty note error")
	}
	if err := st.RemoveFromLibrary(pr.ID, pid); err != nil {
		t.Fatal(err)
	}
	if items, _ := st.ListLibrary(pr.ID); len(items) != 0 {
		t.Fatalf("library after remove = %d", len(items))
	}
	// notes should be removed with the library item
	if notes, _ := st.ListNotes(pr.ID, pid); len(notes) != 0 {
		t.Fatalf("notes after remove = %d", len(notes))
	}
}

func TestLibraryAndDocumentFTSSearch(t *testing.T) {
	st := newTestStore(t)
	pr, _ := st.CreateProject(t.TempDir(), "")
	other, _ := st.CreateProject(t.TempDir(), "")

	p1, _ := st.SavePaper(&model.Paper{Title: "Retrieval Augmented Generation for Code", ArxivID: "2401.00010", Abstract: "Evidence retrieval improves code generation.", TLDR: "RAG for code", Year: 2024})
	p2, _ := st.SavePaper(&model.Paper{Title: "Tomato Gardening Handbook", ArxivID: "2401.00011", Abstract: "Soil, water and sunlight for tomatoes."})
	if err := st.AddToLibrary(pr.ID, p1, "reading", "ragtag,code"); err != nil {
		t.Fatal(err)
	}
	if err := st.AddToLibrary(pr.ID, p2, "inbox", "gardening"); err != nil {
		t.Fatal(err)
	}
	// Same paper saved in another project must not leak into this project's search.
	if err := st.AddToLibrary(other.ID, p2, "used", "tomatoes"); err != nil {
		t.Fatal(err)
	}
	// Notes are indexed and adding one updates the index.
	if _, err := st.AddNote(pr.ID, p1, "FLARE does iterative retrieval with low-confidence token triggers."); err != nil {
		t.Fatal(err)
	}

	// Search by note-only term and by title term; results are LibraryItems.
	items, err := st.SearchLibrary(pr.ID, "FLARE iterative", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Paper.ID != p1 || len(items[0].Notes) != 1 || items[0].Status != "reading" || len(items[0].Tags) != 2 {
		t.Fatalf("note search = %+v", items)
	}
	items, _ = st.SearchLibrary(pr.ID, "code generation", 10)
	if len(items) != 1 || items[0].Paper.ID != p1 {
		t.Fatalf("title/abstract search = %+v", items)
	}
	// OR fallback: one matching term plus one absent term.
	items, _ = st.SearchLibrary(pr.ID, "tomatoes nonexistentword", 10)
	if len(items) != 1 || items[0].Paper.ID != p2 {
		t.Fatalf("OR fallback = %+v", items)
	}
	// Project isolation.
	items, _ = st.SearchLibrary(pr.ID, "tomatoes", 10)
	if len(items) != 1 {
		t.Fatalf("project isolation broken: %d", len(items))
	}
	// Limit is respected.
	if items, _ := st.SearchLibrary(pr.ID, "retrieval tomatoes", 1); len(items) != 1 {
		t.Fatalf("limit not respected: %d", len(items))
	}
	// Stopword / punctuation-only queries are empty, not errors.
	if items, err := st.SearchLibrary(pr.ID, "the of and !!!", 10); err != nil || len(items) != 0 {
		t.Fatalf("empty query = %v, %v", items, err)
	}

	// Tag update is reflected (old tag no longer indexed, new one is).
	if items, _ := st.SearchLibrary(pr.ID, "ragtag", 10); len(items) != 1 {
		t.Fatalf("tag not indexed: %+v", items)
	}
	if err := st.SetLibraryItem(pr.ID, p1, "used", "serving"); err != nil {
		t.Fatal(err)
	}
	if items, _ := st.SearchLibrary(pr.ID, "ragtag", 10); len(items) != 0 {
		t.Fatalf("old tag still indexed: %+v", items)
	}
	if items, _ := st.SearchLibrary(pr.ID, "serving", 10); len(items) != 1 {
		t.Fatalf("new tag not indexed: %+v", items)
	}
	// Removing from the library removes it from search.
	if err := st.RemoveFromLibrary(pr.ID, p2); err != nil {
		t.Fatal(err)
	}
	if items, _ := st.SearchLibrary(pr.ID, "tomatoes", 10); len(items) != 0 {
		t.Fatalf("removed item still searchable: %+v", items)
	}

	// Documents: content search with highlighted snippet.
	d := &model.Document{ProjectID: pr.ID, Title: "KV Privacy Review", Kind: model.DocKindReview, Content: "# KV Privacy\n\nThe KvTrail attack infers prompt domains from cache management footprints. KV-Cloak obfuscates tensors."}
	if err := st.SaveDocument(d); err != nil {
		t.Fatal(err)
	}
	docs, err := st.SearchDocuments(pr.ID, "KvTrail footprints", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 1 || docs[0].ID != d.ID || docs[0].Snippet == "" || docs[0].Kind != model.DocKindReview {
		t.Fatalf("document search = %+v", docs)
	}
	if docs2, _ := st.SearchDocuments(pr.ID, "obfuscates tensors", 5); len(docs2) != 1 {
		t.Fatalf("content search 2 = %+v", docs2)
	}
	// Update content, old text stops matching, new text matches.
	d.Content = "Updated text about DSpark drafters only."
	if err := st.SaveDocument(d); err != nil {
		t.Fatal(err)
	}
	if docs, _ := st.SearchDocuments(pr.ID, "KvTrail", 5); len(docs) != 0 {
		t.Fatalf("stale document content indexed: %+v", docs)
	}
	if docs, _ := st.SearchDocuments(pr.ID, "DSpark", 5); len(docs) != 1 {
		t.Fatalf("updated document content not indexed: %+v", docs)
	}
	// Delete removes from the index.
	if err := st.DeleteDocument(d.ID); err != nil {
		t.Fatal(err)
	}
	if docs, _ := st.SearchDocuments(pr.ID, "DSpark", 5); len(docs) != 0 {
		t.Fatalf("deleted document still indexed: %+v", docs)
	}

	// Backfill: a database opened without FTS rows (pre-index data or an
	// interrupted write) rebuilds both indexes on Open.
	path := filepath.Join(t.TempDir(), "backfill.db")
	s1, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	pr2, _ := s1.CreateProject(t.TempDir(), "")
	pp, _ := s1.SavePaper(&model.Paper{Title: "Backfill Paper on Speculative Decoding", ArxivID: "2401.00012"})
	_ = s1.AddToLibrary(pr2.ID, pp, "inbox", "")
	dd := &model.Document{ProjectID: pr2.ID, Title: "Backfill Doc", Kind: model.DocKindMemo, Content: "needle in the haystack"}
	_ = s1.SaveDocument(dd)
	if _, err := s1.db.Exec(`DELETE FROM library_fts`); err != nil {
		t.Fatal(err)
	}
	if _, err := s1.db.Exec(`DELETE FROM documents_fts`); err != nil {
		t.Fatal(err)
	}
	s1.Close()
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if items, _ := s2.SearchLibrary(pr2.ID, "speculative decoding", 5); len(items) != 1 {
		t.Fatalf("library FTS not rebuilt on open: %+v", items)
	}
	if docs, _ := s2.SearchDocuments(pr2.ID, "needle", 5); len(docs) != 1 {
		t.Fatalf("document FTS not rebuilt on open: %+v", docs)
	}
}

func TestFTSSearchRanksAllTermThenAnyTerm(t *testing.T) {
	st := newTestStore(t)
	pr, _ := st.CreateProject(t.TempDir(), "")
	pA, _ := st.SavePaper(&model.Paper{Title: "Memory Planner with Cache Reuse", ArxivID: "2401.40001"})
	pB, _ := st.SavePaper(&model.Paper{Title: "Planner Memory Notes", ArxivID: "2401.40002"})
	pC, _ := st.SavePaper(&model.Paper{Title: "Cache Line Primer", ArxivID: "2401.40003"})
	for _, pid := range []string{pA, pB, pC} {
		if err := st.AddToLibrary(pr.ID, pid, "inbox", ""); err != nil {
			t.Fatal(err)
		}
	}
	// pA matches all three terms; pB two; pC one. An AND-only search would
	// return just pA and hide the other relevant papers.
	items, err := st.SearchLibrary(pr.ID, "planner memory cache", 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 {
		t.Fatalf("got %d items, want 3: %+v", len(items), items)
	}
	if items[0].Paper.ID != pA {
		t.Fatalf("first = %s, want all-term match %s", items[0].Paper.ID, pA)
	}
	rest := map[string]bool{items[1].Paper.ID: true, items[2].Paper.ID: true}
	if !rest[pB] || !rest[pC] {
		t.Fatalf("any-term matches = %v, want %s and %s", rest, pB, pC)
	}
	one, err := st.SearchLibrary(pr.ID, "planner memory cache", 1)
	if err != nil || len(one) != 1 || one[0].Paper.ID != pA {
		t.Fatalf("limit 1 = %+v, %v", one, err)
	}

	// Documents follow the same all-term-first + any-term-fill rule.
	dA := &model.Document{ProjectID: pr.ID, Title: "Memory Planner Cache Reuse", Kind: model.DocKindPlan, Content: "planner memory cache"}
	dB := &model.Document{ProjectID: pr.ID, Title: "Cache Primer", Kind: model.DocKindMemo, Content: "cache only"}
	for _, d := range []*model.Document{dA, dB} {
		if err := st.SaveDocument(d); err != nil {
			t.Fatal(err)
		}
	}
	docs, err := st.SearchDocuments(pr.ID, "planner memory cache", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 2 || docs[0].ID != dA.ID || docs[1].ID != dB.ID {
		t.Fatalf("document search = %+v", docs)
	}
	if docs[0].Snippet == "" || docs[1].Snippet == "" {
		t.Fatalf("missing snippets: %+v", docs)
	}
}

func TestParseDocKindHasSearchTermsAndDocBytes(t *testing.T) {
	for in, want := range map[string]string{
		"plan": "plan", "IMPLEMENTATION_PLAN": "plan", "review": "literature_review",
		"paper": "research_paper", "design": "design_doc", "memo": "memo", "note": "memo",
	} {
		got, ok := ParseDocKind(in)
		if !ok || got != want {
			t.Errorf("ParseDocKind(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	if _, ok := ParseDocKind("paln"); ok {
		t.Error("ParseDocKind should reject unknown kinds")
	}
	if got := NormalizeDocKind("paln"); got != model.DocKindMemo {
		t.Errorf("NormalizeDocKind unknown = %q, want memo", got)
	}

	for q, want := range map[string]bool{
		"speculative decoding": true, "ai": true, "n-gram": true,
		"C++ -- ?": false, "the of and": false, "   ": false,
	} {
		if got := HasSearchTerms(q); got != want {
			t.Errorf("HasSearchTerms(%q) = %v, want %v", q, got, want)
		}
	}

	st := newTestStore(t)
	pr, _ := st.CreateProject(t.TempDir(), "")
	content := "# Émile — KV cache\n\nNaïve résumé about KV.\n"
	doc := &model.Document{ProjectID: pr.ID, Title: "Unicode", Kind: model.DocKindReview, Content: content}
	if err := st.SaveDocument(doc); err != nil {
		t.Fatal(err)
	}
	wantBytes := len([]byte(content))
	if wantBytes <= len([]rune(content)) {
		t.Fatalf("test content must contain multibyte runes (bytes=%d runes=%d)", wantBytes, len([]rune(content)))
	}
	docs, err := st.ListDocuments(pr.ID)
	if err != nil || len(docs) != 1 || docs[0].Bytes != wantBytes {
		t.Fatalf("ListDocuments bytes = %+v, %v; want %d", docs, err, wantBytes)
	}
	hits, err := st.SearchDocuments(pr.ID, "KV", 5)
	if err != nil || len(hits) != 1 || hits[0].Bytes != wantBytes {
		t.Fatalf("SearchDocuments bytes = %+v, %v; want %d", hits, err, wantBytes)
	}
}

func TestSessionsMessages(t *testing.T) {
	st := newTestStore(t)
	pr, _ := st.CreateProject(t.TempDir(), "")
	sess := &model.Session{ProjectID: pr.ID, Title: "New research session", Model: "mock/analyst"}
	if err := st.CreateSession(sess); err != nil {
		t.Fatal(err)
	}
	if sess.ID == "" {
		t.Fatal("session ID not assigned")
	}
	u := &model.Message{SessionID: sess.ID, Role: "user", Content: "hello"}
	a := &model.Message{SessionID: sess.ID, Role: "assistant", Content: "calling tool", ToolCalls: []model.ToolCall{{ID: "c1", Name: "list_documents", Arguments: "{}"}}, Usage: &model.Usage{PromptTokens: 5, CompletionTokens: 2, TotalTokens: 7}}
	tm := &model.Message{SessionID: sess.ID, Role: "tool", ToolCallID: "c1", Name: "list_documents", Content: "{}"}
	for _, m := range []*model.Message{u, a, tm} {
		if err := st.AddMessage(m); err != nil {
			t.Fatal(err)
		}
	}
	msgs, err := st.ListMessages(sess.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 3 || msgs[1].Usage == nil || msgs[1].Usage.TotalTokens != 7 || len(msgs[1].ToolCalls) != 1 || msgs[2].ToolCallID != "c1" {
		t.Fatalf("messages = %+v", msgs)
	}
	after, _ := st.ListMessages(sess.ID, msgs[0].ID)
	if len(after) != 2 {
		t.Fatalf("after = %d", len(after))
	}
	sess.Title = "Renamed"
	sess.Summary = "sum"
	sess.SummaryUpto = msgs[1].ID
	if err := st.UpdateSession(sess); err != nil {
		t.Fatal(err)
	}
	got, _ := st.GetSession(sess.ID)
	if got.Title != "Renamed" || got.Summary != "sum" || got.SummaryUpto != msgs[1].ID {
		t.Fatalf("session = %+v", got)
	}
	if err := st.DeleteSession(sess.ID); err != nil {
		t.Fatal(err)
	}
	if msgs, _ := st.ListMessages(sess.ID, 0); len(msgs) != 0 {
		t.Fatalf("messages after delete = %d", len(msgs))
	}
	if _, err := st.GetSession(sess.ID); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestDocuments(t *testing.T) {
	st := newTestStore(t)
	pr, _ := st.CreateProject(t.TempDir(), "")
	d1 := &model.Document{ProjectID: pr.ID, Title: "RAG Design Doc", Kind: "design", Content: "# Design"}
	if err := st.SaveDocument(d1); err != nil {
		t.Fatal(err)
	}
	if d1.ID == "" || d1.Kind != model.DocKindDesign || d1.Filename != "rag-design-doc.md" {
		t.Fatalf("doc = %+v", d1)
	}
	d2 := &model.Document{ProjectID: pr.ID, Title: "RAG Design Doc", Content: "second"}
	if err := st.SaveDocument(d2); err != nil {
		t.Fatal(err)
	}
	if d2.Filename != "rag-design-doc-2.md" {
		t.Fatalf("duplicate filename = %q", d2.Filename)
	}
	d1.Content = "# Design v2"
	if err := st.SaveDocument(d1); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetDocument(d1.ID)
	if err != nil || got.Content != "# Design v2" || got.Filename != "rag-design-doc.md" {
		t.Fatalf("updated doc = %+v, %v", got, err)
	}
	docs, _ := st.ListDocuments(pr.ID)
	if len(docs) != 2 {
		t.Fatalf("docs = %d", len(docs))
	}
	if err := st.DeleteDocument(d2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetDocument(d2.ID); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if NormalizeDocKind("paper") != model.DocKindPaper || NormalizeDocKind("weird") != model.DocKindMemo {
		t.Fatal("kind normalization wrong")
	}
	_ = fmt.Sprint(docs)
}

func TestOpenPrunesExpiredCache(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	_ = st.CacheSet("old", "v", -time.Minute)
	_ = st.CacheSet("live", "v", time.Hour)
	st.Close()
	if st, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if n, _ := st.CacheStats(); n != 1 {
		t.Fatalf("entries after reopen = %d, want 1", n)
	}
	if _, ok := st.CacheGet("live"); !ok {
		t.Fatal("live entry was pruned")
	}
}

func TestReserveRateSlotConcurrentStores(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rates.db")
	const stores, each = 4, 5
	waits := make(chan time.Duration, stores*each)
	var wg sync.WaitGroup
	start := time.Now()
	for range stores {
		st, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range each {
				w := st.ReserveRateSlot("s", time.Minute)
				waits <- time.Since(start) + w
			}
		}()
	}
	wg.Wait()
	close(waits)
	// Every caller must land in its own one-minute slot.
	seen := map[int]bool{}
	for at := range waits {
		slot := int((at + 30*time.Second) / time.Minute)
		if seen[slot] {
			t.Fatalf("slot %d handed out twice", slot)
		}
		seen[slot] = true
	}
}

func TestSavePaperJoinsDuplicateRecords(t *testing.T) {
	st := newTestStore(t)
	pr, err := st.CreateProject(t.TempDir(), "P")
	if err != nil {
		t.Fatal(err)
	}
	other, err := st.CreateProject(t.TempDir(), "Q")
	if err != nil {
		t.Fatal(err)
	}
	// The same paper, first seen under two unrelated identifiers.
	byDOI := &model.Paper{Title: "Dup", DOI: "10.1/dup"}
	byArxiv := &model.Paper{Title: "Dup", ArxivID: "2401.00077", Abstract: "zebrafish"}
	for _, p := range []*model.Paper{byDOI, byArxiv} {
		if _, err := st.SavePaper(p); err != nil {
			t.Fatal(err)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.AddToLibrary(pr.ID, byDOI.ID, "", "alpha"))
	must(st.AddToLibrary(pr.ID, byArxiv.ID, "cited", "beta,alpha"))
	must(st.AddToLibrary(other.ID, byArxiv.ID, "reading", "gamma"))
	_, err = st.AddNote(pr.ID, byDOI.ID, "note one")
	must(err)
	_, err = st.AddNote(pr.ID, byArxiv.ID, "note two")
	must(err)

	// A record carrying both identifiers proves they are one paper.
	id, err := st.SavePaper(&model.Paper{Title: "Dup", DOI: "10.1/dup", ArxivID: "2401.00077"})
	must(err)
	for _, alias := range []string{byDOI.ID, byArxiv.ID} {
		if p, err := st.GetPaperByAlias(alias); err != nil || p.ID != id || p.Abstract != "zebrafish" {
			t.Fatalf("alias %s = %+v, %v", alias, p, err)
		}
	}
	items, err := st.ListLibrary(pr.ID)
	must(err)
	if len(items) != 1 || len(items[0].Notes) != 2 || len(items[0].Tags) != 2 || items[0].Status != "cited" {
		t.Fatalf("library = %+v", items)
	}
	items, err = st.ListLibrary(other.ID)
	must(err)
	if len(items) != 1 || items[0].Paper.ID != id || items[0].Status != "reading" {
		t.Fatalf("other library = %+v", items)
	}
	hits, err := st.SearchLibrary(pr.ID, "zebrafish", 10)
	must(err)
	if len(hits) != 1 || hits[0].Paper.ID != id {
		t.Fatalf("search = %+v", hits)
	}
}

func TestDocumentHistory(t *testing.T) {
	st := newTestStore(t)
	pr, _ := st.CreateProject(t.TempDir(), "")
	doc := &model.Document{ProjectID: pr.ID, Title: "Plan", Kind: "plan", Content: "walrus one"}
	save := func() {
		t.Helper()
		if err := st.SaveDocument(doc); err != nil {
			t.Fatal(err)
		}
	}
	count := func() int {
		t.Helper()
		vs, err := st.ListDocumentVersions(doc.ID)
		if err != nil {
			t.Fatal(err)
		}
		return len(vs)
	}
	save()
	firstSaved := doc.UpdatedAt.UnixMilli()
	save() // nothing changed
	if n := count(); n != 0 {
		t.Fatalf("versions without a change = %d", n)
	}
	doc.Title, doc.Kind, doc.Content = "Plan B", "memo", "pelican two"
	save()
	doc.Content = "three"
	save()
	vs, _ := st.ListDocumentVersions(doc.ID)
	if len(vs) != 2 || vs[0].Version != 2 || vs[1].Version != 1 || vs[1].Content != "" || vs[1].Bytes != len("walrus one") || vs[1].SavedAt.UnixMilli() < firstSaved {
		t.Fatalf("versions = %+v", vs)
	}
	got, err := st.RestoreDocumentVersion(doc.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Plan" || got.Kind != model.DocKindPlan || got.Content != "walrus one" || got.Filename != "plan.md" {
		t.Fatalf("restored = %+v", got)
	}
	// The replaced state is kept, and search follows the restored text.
	if v, err := st.GetDocumentVersion(doc.ID, 3); err != nil || v.Content != "three" {
		t.Fatalf("version 3 = %+v, %v", v, err)
	}
	if hits, _ := st.SearchDocuments(pr.ID, "walrus", 5); len(hits) != 1 {
		t.Fatalf("search after restore = %d hits", len(hits))
	}
	if _, err := st.RestoreDocumentVersion(doc.ID, 99); err != ErrNotFound {
		t.Fatalf("missing version: %v", err)
	}
	if err := st.DeleteDocument(doc.ID); err != nil {
		t.Fatal(err)
	}
	if n := count(); n != 0 {
		t.Fatalf("versions after delete = %d", n)
	}
	doc = &model.Document{ProjectID: pr.ID, Title: "Other", Content: "a"}
	save()
	doc.Content = "b"
	save()
	if err := st.DeleteProject(pr.ID); err != nil {
		t.Fatal(err)
	}
	if n := count(); n != 0 {
		t.Fatalf("versions after project delete = %d", n)
	}
}

func TestFullTextSearchIndex(t *testing.T) {
	st := newTestStore(t)
	pr, err := st.CreateProject(t.TempDir(), "Full Text")
	if err != nil {
		t.Fatal(err)
	}
	p := &model.Paper{Title: "Draft Models", Abstract: "An abstract about trees.", ArxivID: "2401.00001"}
	id, err := st.SavePaper(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddToLibrary(pr.ID, id, "reading", "decoding"); err != nil {
		t.Fatal(err)
	}
	text := "Introduction about compilers.\n\f\nPage two discusses speculative acceptance rates and draft model throughput in detail."
	if err := st.SaveFullText(id, text); err != nil {
		t.Fatalf("SaveFullText: %v", err)
	}
	items, err := st.SearchLibrary(pr.ID, "acceptance throughput", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Paper.ID != id {
		t.Fatalf("full-text search items = %+v", items)
	}
	if !strings.Contains(items[0].Snippet, "acceptance") {
		t.Errorf("expected full-text snippet, got %q", items[0].Snippet)
	}
	// Metadata search still works (and doesn't invent a full-text snippet for a title-only hit).
	items, err = st.SearchLibrary(pr.ID, "trees", 5)
	if err != nil || len(items) != 1 {
		t.Fatalf("abstract search = %v, %v", items, err)
	}
	// Updating the extracted text replaces the old index entry.
	if err := st.SaveFullText(id, "Completely new fulltext about quantization and kernels."); err != nil {
		t.Fatal(err)
	}
	if items, _ := st.SearchLibrary(pr.ID, "throughput", 5); len(items) != 0 {
		t.Errorf("old fulltext term still matches: %+v", items)
	}
	items, err = st.SearchLibrary(pr.ID, "quantization", 5)
	if err != nil || len(items) != 1 {
		t.Fatalf("new fulltext search = %v, %v", items, err)
	}
	// Removing the paper from the library removes it from full-text search too.
	if err := st.RemoveFromLibrary(pr.ID, id); err != nil {
		t.Fatal(err)
	}
	if items, _ := st.SearchLibrary(pr.ID, "quantization", 5); len(items) != 0 {
		t.Errorf("removed paper still matches: %+v", items)
	}
}

func TestMigrateOldLibraryFTS(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE VIRTUAL TABLE library_fts USING fts5(paper_id UNINDEXED, project_id UNINDEXED, title, abstract, tldr, notes, tags, tokenize='unicode61 remove_diacritics 2')`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatalf("open old db: %v", err)
	}
	defer st.Close()
	rows, err := st.db.Query(`PRAGMA table_info(library_fts)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		cols = append(cols, name)
	}
	if !strings.Contains(strings.Join(cols, ","), "fulltext") {
		t.Fatalf("library_fts not migrated: columns = %v", cols)
	}
}
