package store

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/keith/rnd/internal/model"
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
