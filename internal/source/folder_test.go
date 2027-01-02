package source

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/research"
	"github.com/kdsmith18542/rnd/internal/store"
)

type env struct {
	t      *testing.T
	st     *store.Store
	pr     *model.Project
	folder string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "rnd.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	pr, err := st.CreateProject(t.TempDir(), "Demo")
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t, st, pr, filepath.Join(pr.Path, "internal")}
	e.put("plan.md", "# Plan\n\n## Storage\n\nUse a walrus cache.\n")
	return e
}

// put writes a file with a modification time safely in the past, so that only
// size and time tell a change apart.
func (e *env) put(rel, content string) {
	e.t.Helper()
	p := filepath.Join(e.folder, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		e.t.Fatal(err)
	}
	e.age(rel, time.Hour)
}

func (e *env) age(rel string, by time.Duration) {
	e.t.Helper()
	then := time.Now().Add(-by)
	if err := os.Chtimes(filepath.Join(e.folder, filepath.FromSlash(rel)), then, then); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) link(opt LinkOptions) *model.Source {
	e.t.Helper()
	src, _, err := Link(context.Background(), e.st, e.pr, e.folder, opt)
	if err != nil {
		e.t.Fatal(err)
	}
	return src
}

func (e *env) refresh(src *model.Source) *Report {
	e.t.Helper()
	r, err := Refresh(context.Background(), e.st, src, false)
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

// find returns the files whose passages match a query, in order.
func (e *env) find(src *model.Source, query string) string {
	e.t.Helper()
	hits, err := e.st.SearchPassages([]string{src.ID}, query, 10)
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for _, h := range hits {
		out = append(out, h.Path)
	}
	return strings.Join(out, " ")
}

func TestLinkIndexesInPlace(t *testing.T) {
	e := newEnv(t)
	e.put("notes/deep.txt", "walrus in a subfolder")
	e.put("code.go", "package walrus")
	e.put(".env", "walrus=1")
	e.put("prod.env.txt", "fine, an ordinary name")
	e.put(".hidden/x.md", "walrus")
	e.put("node_modules/x/README.md", "walrus")
	e.put("binary.txt", "walrus\x00")
	e.put("big.txt", strings.Repeat("walrus ", maxTextFile/7+1))
	outside := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(outside, []byte("walrus"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, l := range [][2]string{{outside, "link.md"}, {filepath.Dir(outside), "linkdir"}} {
		if err := os.Symlink(l[0], filepath.Join(e.folder, l[1])); err != nil {
			t.Skip(err)
		}
	}
	src := e.link(LinkOptions{})
	if src.AIAccess || src.KeepHistory || src.Title != "internal" || src.Files != 5 || src.Problems != 2 {
		t.Errorf("source = %+v", src)
	}
	if got := e.find(src, "walrus"); got != "notes/deep.txt plan.md" && got != "plan.md notes/deep.txt" {
		t.Errorf("found %q", got)
	}
	files, _ := e.st.SourceFiles(src.ID)
	for _, f := range files {
		want := map[string]string{"binary.txt": "not a text file", "big.txt": "larger than 2 MB"}[f.Path]
		if f.Problem != want {
			t.Errorf("%s problem = %q, want %q", f.Path, f.Problem, want)
		}
	}
}

func TestRefreshFollowsChanges(t *testing.T) {
	e := newEnv(t)
	e.put("old.md", "narwhal")
	e.put("same.md", "otter")
	src := e.link(LinkOptions{})
	if r := e.refresh(src); *r != (Report{}) {
		t.Errorf("nothing changed, got %+v", r)
	}
	e.put("plan.md", "# Plan\n\nUse a badger cache.\n")
	e.put("new.md", "ferret")
	e.age("same.md", 2*time.Hour) // touched only
	if err := os.Remove(filepath.Join(e.folder, "old.md")); err != nil {
		t.Fatal(err)
	}
	if r := e.refresh(src); *r != (Report{Added: 1, Changed: 1, Removed: 1}) {
		t.Errorf("report = %+v", r)
	}
	for query, want := range map[string]string{"walrus": "", "badger": "plan.md", "ferret": "new.md", "narwhal": "", "otter": "same.md"} {
		if got := e.find(src, query); got != want {
			t.Errorf("%s found in %q, want %q", query, got, want)
		}
	}
}

// Two quick edits can leave size and time stamp the same.
func TestRefreshCatchesEditRightAfterCheck(t *testing.T) {
	e := newEnv(t)
	p := filepath.Join(e.folder, "plan.md")
	now := time.Now()
	write := func(s string) {
		if err := errors.Join(os.WriteFile(p, []byte(s), 0o644), os.Chtimes(p, now, now)); err != nil {
			t.Fatal(err)
		}
	}
	write("aardvark")
	src := e.link(LinkOptions{})
	write("anteater")
	e.refresh(src)
	if got := e.find(src, "anteater"); got != "plan.md" {
		t.Errorf("second edit missed: %q", got)
	}
}

func TestMissingFolderKeepsIndex(t *testing.T) {
	e := newEnv(t)
	src := e.link(LinkOptions{})
	away := e.folder + "-away"
	check := func(what string) {
		t.Helper()
		if r := e.refresh(src); r.Unavailable == "" {
			t.Errorf("%s: not reported", what)
		}
		got, err := e.st.GetSource(src.ID)
		if err != nil || got.Status != model.SourceUnavailable || e.find(src, "walrus") != "plan.md" {
			t.Errorf("%s: %+v, %v, found %q", what, got, err, e.find(src, "walrus"))
		}
	}
	if err := os.Rename(e.folder, away); err != nil {
		t.Fatal(err)
	}
	check("folder gone")
	if err := os.Mkdir(e.folder, 0o755); err != nil {
		t.Fatal(err)
	}
	check("empty mount point")
	if err := errors.Join(os.Remove(e.folder), os.Symlink(away, e.folder)); err != nil {
		t.Fatal(err)
	}
	check("folder replaced by a link")
	if err := errors.Join(os.Remove(e.folder), os.Rename(away, e.folder)); err != nil {
		t.Fatal(err)
	}
	e.refresh(src)
	if got, _ := e.st.GetSource(src.ID); got.Status != model.SourceOK {
		t.Errorf("after return: %+v", got)
	}
}

func TestUnreadableSubfolderKeepsItsIndex(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod does not make files unreadable on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root can read everything")
	}
	e := newEnv(t)
	e.put("locked/a.md", "narwhal")
	src := e.link(LinkOptions{})
	dir := filepath.Join(e.folder, "locked")
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o755)
	if r := e.refresh(src); r.Removed != 0 || !strings.Contains(r.Detail, "locked") {
		t.Errorf("report = %+v", r)
	}
	if got := e.find(src, "narwhal"); got != "locked/a.md" {
		t.Errorf("found %q", got)
	}
}

func TestTemporaryProblemIsRetried(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod does not make files unreadable on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root can read everything")
	}
	e := newEnv(t)
	p := filepath.Join(e.folder, "plan.md")
	if err := os.Chmod(p, 0); err != nil {
		t.Fatal(err)
	}
	src := e.link(LinkOptions{})
	if src.Problems != 1 {
		t.Fatalf("source = %+v", src)
	}
	if err := os.Chmod(p, 0o644); err != nil { // size and time stay the same
		t.Fatal(err)
	}
	e.refresh(src)
	if got := e.find(src, "walrus"); got != "plan.md" {
		t.Errorf("found %q", got)
	}
}

func TestHistory(t *testing.T) {
	e := newEnv(t)
	src := e.link(LinkOptions{KeepHistory: true})
	first := "# Plan\n\n## Storage\n\nUse a walrus cache.\n"
	for _, text := range []string{"two\r\nlines\r\n", "two\r\nlines\r\n", first} {
		e.put("plan.md", text)
		e.refresh(src)
	}
	if err := os.Remove(filepath.Join(e.folder, "plan.md")); err != nil {
		t.Fatal(err)
	}
	e.put("other.md", "x")
	e.refresh(src)
	revs, err := e.st.SourceRevisions(src.ID, "plan.md")
	if err != nil || len(revs) != 3 {
		t.Fatalf("revisions = %v, %v", revs, err)
	}
	for n, want := range map[int]string{1: first, 2: "two\r\nlines\r\n", 3: first} {
		if r, err := e.st.GetSourceRevision(src.ID, "plan.md", n); err != nil || r.Content != want {
			t.Errorf("revision %d = %+v, %v", n, r, err)
		}
	}
}

func TestPDFPages(t *testing.T) {
	old := extractPDF
	defer func() { extractPDF = old }()
	calls := 0
	fail := error(research.ErrNoPDFTool)
	extractPDF = func(context.Context, []byte) (string, error) {
		calls++
		return "first page about walrus\n\fsecond page about narwhal\n", fail
	}
	e := newEnv(t)
	e.put("paper.pdf", "%PDF fake")
	src := e.link(LinkOptions{})
	if src.Problems != 1 {
		t.Fatalf("source = %+v", src)
	}
	fail = nil // pdftotext was installed
	e.refresh(src)
	e.refresh(src)
	if calls != 2 {
		t.Errorf("extracted %d times, want 2", calls)
	}
	hits, err := e.st.SearchPassages([]string{src.ID}, "narwhal", 5)
	if err != nil || len(hits) != 1 || hits[0].Page != 2 || hits[0].Path != "paper.pdf" {
		t.Errorf("hits = %+v, %v", hits, err)
	}
}

func TestLinkRefusals(t *testing.T) {
	e := newEnv(t)
	e.put("sub/a.md", "x")
	ctx := context.Background()
	outside := t.TempDir()
	var oe *OutsideError
	if _, _, err := Link(ctx, e.st, e.pr, outside, LinkOptions{}); !errors.As(err, &oe) {
		t.Errorf("outside: %v", err)
	}
	link := filepath.Join(e.pr.Path, "looks-inside")
	if err := os.Symlink(outside, link); err != nil {
		t.Skip(err)
	}
	if _, _, err := Link(ctx, e.st, e.pr, link, LinkOptions{}); !errors.As(err, &oe) {
		t.Errorf("link to outside: %v", err)
	}
	ssh := filepath.Join(e.pr.Path, ".ssh", "notes")
	if err := os.MkdirAll(ssh, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Link(ctx, e.st, e.pr, ssh, LinkOptions{}); err == nil || !strings.Contains(err.Error(), "credentials") {
		t.Errorf("secret folder: %v", err)
	}
	if _, _, err := Link(ctx, e.st, e.pr, e.folder, LinkOptions{Include: []string{"docs/*.md"}}); err == nil {
		t.Error("path pattern accepted")
	}
	if list, _ := e.st.ListSources(e.pr.ID); len(list) != 0 {
		t.Errorf("refused links left %d sources", len(list))
	}
	e.link(LinkOptions{})
	for _, dir := range []string{e.folder, filepath.Join(e.folder, "sub"), e.pr.Path} {
		if _, _, err := Link(ctx, e.st, e.pr, dir, LinkOptions{}); err == nil || !strings.Contains(err.Error(), "already linked") {
			t.Errorf("overlap %s: %v", dir, err)
		}
	}
}

func TestExclude(t *testing.T) {
	e := newEnv(t)
	e.put("main.go.txt", "walrus")
	e.put("B.GO.TXT", "walrus")
	src := e.link(LinkOptions{Exclude: []string{"*.go.txt"}})
	if got := e.find(src, "walrus"); got != "plan.md" {
		t.Errorf("found %q", got)
	}
	set := func(patterns ...string) (*Report, error) {
		return SetExclude(context.Background(), e.st, src, patterns)
	}
	if r, err := set(); err != nil || r.Added != 2 {
		t.Errorf("clear = %+v, %v", r, err)
	}
	if r, err := set("main*", "b.*"); err != nil || r.Removed != 2 {
		t.Errorf("exclude = %+v, %v", r, err)
	}
	// Leaving out everything looks like an empty disk, so it is refused.
	for _, bad := range []string{"*", "a/b"} {
		if _, err := set(bad); err == nil {
			t.Errorf("exclude %s accepted", bad)
		}
	}
	got, err := e.st.GetSource(src.ID)
	if err != nil || strings.Join(got.Exclude, ",") != "main*,b.*" || got.Status != model.SourceOK || e.find(src, "walrus") != "plan.md" {
		t.Errorf("after refusals: %+v, %v", got, err)
	}
}

func TestPreviewAndPartialMatches(t *testing.T) {
	e := newEnv(t)
	filler := strings.Repeat("filler words go here ", 60)
	e.put("full.md", "# Note\n\n"+filler+"the Lemur met a gecko "+filler)
	e.put("half.md", filler+"only a lemur")
	e.put("title.md", "# Lemur gecko\n\nStarts here.\n")
	src := e.link(LinkOptions{})
	hits, err := e.st.SearchPassages([]string{src.ID}, "lemur gecko", 10)
	if err != nil || len(hits) != 3 {
		t.Fatalf("hits = %+v, %v", hits, err)
	}
	want := map[string]struct {
		preview string
		partial bool
	}{"full.md": {"the Lemur met a gecko", false}, "half.md": {"only a lemur", true}, "title.md": {"Starts here.", false}}
	for _, h := range hits {
		if w := want[h.Path]; !strings.Contains(h.Preview, w.preview) || h.Partial != w.partial || len(h.Preview) > 500 {
			t.Errorf("%s: partial %v, preview %q", h.Path, h.Partial, h.Preview)
		}
	}
	if hits, _ := e.st.SearchPassages([]string{src.ID}, "lemur", 10); len(hits) != 3 || hits[0].Partial || hits[1].Partial || hits[2].Partial {
		t.Errorf("one word cannot match in part: %+v", hits)
	}
}

func TestSearchRanking(t *testing.T) {
	e := newEnv(t)
	var long strings.Builder
	for i := range 8 {
		fmt.Fprintf(&long, "## Part %d\n\nlemur lemur lemur\n\n", i)
	}
	e.put("long.md", long.String())
	e.put("short.md", "one lemur, in a much longer sentence about other things entirely")
	e.put("heading.md", "# Gecko\n\nAbout something.\n")
	e.put("body.md", "# Other\n\nA gecko is mentioned here.\n")
	src := e.link(LinkOptions{})
	hits, err := e.st.SearchPassages([]string{src.ID}, "lemur", 4)
	if err != nil || len(hits) != 4 || hits[3].Path != "short.md" {
		t.Errorf("one file crowded out the other: %+v, %v", hits, err)
	}
	if hits, _ := e.st.SearchPassages([]string{src.ID}, "lemur", 20); len(hits) != 9 {
		t.Errorf("left-over places not filled: %d", len(hits))
	}
	if got := e.find(src, "gecko"); got != "heading.md body.md" {
		t.Errorf("gecko = %q, want the heading first", got)
	}
	if hits, err := e.st.SearchPassages(nil, "lemur", 5); err != nil || len(hits) != 0 {
		t.Errorf("no sources: %v, %v", hits, err)
	}
}
