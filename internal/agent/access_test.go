package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kdsmith18542/rnd/internal/llm"
	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/source"
)

// planted is a marker put in every private test file; it must never reach a model.
const planted = "PLANTED-zebra-0417"

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func put(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, p, content)
}

// isolateGit keeps the developer's own git configuration out of the tests.
func isolateGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

// withoutRipgrep leaves only git on PATH, so project_search uses its fallback.
func withoutRipgrep(t *testing.T) {
	t.Helper()
	bin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	// Keep the platform's executable suffix (git.exe on Windows).
	if err := os.Symlink(bin, filepath.Join(dir, filepath.Base(bin))); err != nil {
		t.Skip(err)
	}
	t.Setenv("PATH", dir)
	if _, err := exec.LookPath("rg"); err == nil {
		t.Fatal("ripgrep is still on PATH")
	}
}

func eachSearchBackend(t *testing.T, f func(t *testing.T)) {
	t.Run("ripgrep", func(t *testing.T) {
		if _, err := exec.LookPath("rg"); err != nil {
			t.Skip("ripgrep not installed")
		}
		f(t)
	})
	t.Run("fallback", func(t *testing.T) { withoutRipgrep(t); f(t) })
}

func runTool(t *testing.T, root, name, args string) (string, error) {
	t.Helper()
	tb := NewToolbox(nil, nil)
	res, err := tb.Get(name).Run(&ToolContext{Ctx: context.Background(), Project: &model.Project{Path: root}}, json.RawMessage(args))
	if err != nil {
		return "", err
	}
	return res.Output, nil
}

// fillPrivateProject creates a repository with private files of every kind.
func fillPrivateProject(t *testing.T, root string) {
	t.Helper()
	git(t, root, "init", "-q")
	put(t, root, ".gitignore", "/internal/\n.env\n*.log\n")
	put(t, root, "docs/public.md", "zebra in public\n")
	put(t, root, ".env.example", "KEY=zebra-placeholder\n")
	put(t, root, "internal/plan.md", planted)
	put(t, root, "debug.log", planted)
	put(t, root, ".env", "KEY="+planted)
	put(t, root, "config/prod.env", planted)  // not ignored, still secret
	put(t, root, "certs/server.pem", planted) // tracked, still secret
	put(t, root, "internal/kept.md", "zebra kept\n")
	git(t, root, "add", ".gitignore", "docs", "certs", ".env.example")
	git(t, root, "add", "-f", "internal/kept.md")
	git(t, root, "commit", "-qm", "x")
	put(t, root, ".git/extra", planted)
	for link, target := range map[string]string{"link.md": "internal/plan.md", "certs/link.txt": "server.pem"} {
		if err := os.Symlink(target, filepath.Join(root, filepath.FromSlash(link))); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPrivateFilesAreRefused(t *testing.T) {
	isolateGit(t)
	root := t.TempDir()
	fillPrivateProject(t, root)
	for _, p := range []string{
		"internal/plan.md", "./docs/../internal/plan.md", filepath.Join(root, "internal/plan.md"), "debug.log", ".env",
		"config/prod.env", "certs/server.pem", ".git/extra", ".git/config", "link.md", "certs/link.txt",
	} {
		args, _ := json.Marshal(map[string]string{"path": p})
		out, err := runTool(t, root, "project_read", string(args))
		if err == nil || !strings.Contains(err.Error(), "is private") {
			t.Errorf("read %s = %q, %v; want a private error", p, out, err)
		}
	}
	// A refusal is the same whether or not the file exists.
	if _, err := runTool(t, root, "project_read", `{"path":"internal/missing.md"}`); err == nil || !strings.Contains(err.Error(), "is private") {
		t.Errorf("missing ignored file: %v", err)
	}
	for _, p := range []string{"docs/public.md", ".env.example", "internal/kept.md"} {
		if out, err := runTool(t, root, "project_read", fmt.Sprintf(`{"path":%q}`, p)); err != nil || !strings.Contains(out, "zebra") {
			t.Errorf("read %s = %q, %v; want it allowed", p, out, err)
		}
	}
}

func TestPrivateFilesAreNotListed(t *testing.T) {
	isolateGit(t)
	root := t.TempDir()
	fillPrivateProject(t, root)
	for args, want := range map[string]string{
		`{}`:                     ".env.example .gitignore certs/link.txt docs/public.md internal/kept.md link.md",
		`{"path":"internal"}`:    "internal/kept.md",
		`{"glob":"internal/**"}`: "internal/kept.md",
		`{"glob":".env*"}`:       ".env.example",
	} {
		out, err := runTool(t, root, "project_files", args)
		if err != nil {
			t.Fatal(err)
		}
		var got struct{ Files []string }
		if err := json.Unmarshal([]byte(out), &got); err != nil || strings.Join(got.Files, " ") != want {
			t.Errorf("files %s = %v, want %s", args, got.Files, want)
		}
	}
	out, err := runTool(t, root, "project_files", `{"max_results":2}`)
	if err != nil || !strings.Contains(out, `"count":2`) || !strings.Contains(out, `"truncated":true`) {
		t.Errorf("limited listing = %s, %v", out, err)
	}
}

func TestPrivateFilesAreNotSearched(t *testing.T) {
	isolateGit(t)
	eachSearchBackend(t, func(t *testing.T) {
		root := t.TempDir()
		fillPrivateProject(t, root)
		// An explicit glob or path overrides ripgrep's own ignore rules.
		for _, extra := range []string{``, `,"path":"internal"`, `,"glob":"internal/**"`, `,"glob":".env"`, `,"glob":"*.pem"`, `,"glob":"*.log"`} {
			hit, err := runTool(t, root, "project_search", `{"pattern":"`+planted+`"`+extra+`}`)
			if err != nil {
				t.Fatalf("search%s: %v", extra, err)
			}
			// A private match must look exactly like no match, or repeated
			// searches could guess a secret one character at a time.
			miss, err := runTool(t, root, "project_search", `{"pattern":"NOTHING-has-this"`+extra+`}`)
			if err != nil || hit != miss {
				t.Errorf("search%s: private match gave %s, no match gave %s (%v)", extra, hit, miss, err)
			}
		}
		for _, p := range []string{"internal/plan.md", ".env", ".git"} {
			if out, err := runTool(t, root, "project_search", `{"pattern":"zebra","path":"`+p+`"}`); err == nil || !strings.Contains(err.Error(), "is private") {
				t.Errorf("search in %s = %s, %v", p, out, err)
			}
		}
		for extra, want := range map[string]string{``: "docs/public.md:1:zebra in public", `,"path":"docs/public.md"`: "docs/public.md:1:zebra in public", `,"path":"internal"`: "internal/kept.md:1:zebra kept"} {
			if out, err := runTool(t, root, "project_search", `{"pattern":"zebra"`+extra+`}`); err != nil || !strings.Contains(out, want) {
				t.Errorf("search%s = %s, %v; want %s", extra, out, err, want)
			}
		}
	})
}

// Every project tool and the system prompt, as one conversation: the marker
// must not appear in anything sent to the provider.
func TestPlantedSecretsNeverReachTheModel(t *testing.T) {
	isolateGit(t)
	eachSearchBackend(t, func(t *testing.T) {
		calls := []model.ToolCall{
			{ID: "1", Name: "project_files", Arguments: `{"glob":"**/*"}`},
			{ID: "2", Name: "project_read", Arguments: `{"path":".env"}`},
			{ID: "3", Name: "project_read", Arguments: `{"path":"internal/plan.md"}`},
			{ID: "4", Name: "project_read", Arguments: `{"path":"link.md"}`},
			{ID: "5", Name: "project_read", Arguments: `{"path":"AGENTS.md"}`},
			{ID: "6", Name: "project_search", Arguments: `{"pattern":"PLANTED"}`},
			{ID: "7", Name: "project_search", Arguments: `{"pattern":"PLANTED","path":"internal"}`},
			{ID: "8", Name: "project_search", Arguments: `{"pattern":"PLANTED","glob":".env"}`},
		}
		env := newTestEnv(t, &llm.ChatResult{ToolCalls: calls}, &llm.ChatResult{Content: "Done."})
		fillPrivateProject(t, env.projectDir)
		// The prompt reads these two without a tool call.
		put(t, env.projectDir, ".gitignore", "/internal/\n.env\n*.log\nAGENTS.md\n")
		put(t, env.projectDir, "AGENTS.md", planted)
		if err := os.Remove(filepath.Join(env.projectDir, "README.md")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("internal/plan.md", filepath.Join(env.projectDir, "README.md")); err != nil {
			t.Fatal(err)
		}
		sess := env.newSession("fake/chat")
		if err := env.runner.Run(context.Background(), sess.ID, "inspect project"); err != nil {
			t.Fatal(err)
		}
		if len(env.prov.requests) < 2 {
			t.Fatalf("got %d requests, want the tool results sent back", len(env.prov.requests))
		}
		for i, req := range env.prov.requests {
			raw, err := json.Marshal(req)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), planted) {
				t.Errorf("request %d contains the planted secret", i)
			}
		}
	})
}

func TestIgnoreRulesAcrossRepositories(t *testing.T) {
	isolateGit(t)
	check := func(t *testing.T, root string, want map[string]bool) {
		t.Helper()
		a, err := newProjectAccess(context.Background(), nil, &model.Project{Path: root})
		if err != nil {
			t.Fatal(err)
		}
		var rels []string
		for rel := range want {
			rels = append(rels, rel)
		}
		files, err := a.visible(rels)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, rel := range files {
			got[rel] = true
		}
		for rel, visible := range want {
			if got[rel] != visible {
				t.Errorf("%s visible = %v, want %v", rel, got[rel], visible)
			}
		}
	}
	t.Run("nested repositories", func(t *testing.T) {
		root := t.TempDir()
		git(t, root, "init", "-q")
		put(t, root, ".gitignore", "/private/\n")
		for _, dir := range []string{"private", "module"} {
			put(t, root, dir+"/a.md", "x")
			put(t, root, dir+"/b.md", "x")
			put(t, root, dir+"/.gitignore", "b.md\n")
			git(t, filepath.Join(root, dir), "init", "-q")
			git(t, filepath.Join(root, dir), "add", "a.md")
			git(t, filepath.Join(root, dir), "commit", "-qm", "x")
		}
		git(t, root, "add", "module") // recorded like a submodule
		check(t, root, map[string]bool{"private/a.md": false, "private/b.md": false, "module/a.md": true, "module/b.md": false})
	})
	t.Run("project inside a repository", func(t *testing.T) {
		top := t.TempDir()
		git(t, top, "init", "-q")
		put(t, top, ".gitignore", "secret.md\n")
		put(t, top, "sub/secret.md", "x")
		put(t, top, "sub/open.md", "x")
		check(t, filepath.Join(top, "sub"), map[string]bool{"secret.md": false, "open.md": true})
	})
	t.Run("project ignored by a repository above it", func(t *testing.T) {
		home := t.TempDir()
		git(t, home, "init", "-q")
		put(t, home, ".gitignore", "*\n")
		put(t, home, "proj/open.md", "x")
		put(t, home, "proj/.env", "x")
		check(t, filepath.Join(home, "proj"), map[string]bool{"open.md": true, ".env": false})
	})
	t.Run("no repository", func(t *testing.T) {
		root := t.TempDir()
		put(t, root, "open.md", "x")
		check(t, root, map[string]bool{"open.md": true, ".env": false})
	})
	t.Run("odd names and inherited git variables", func(t *testing.T) {
		root := t.TempDir()
		git(t, root, "init", "-q")
		put(t, root, ".gitignore", "*.log\n")
		t.Setenv("GIT_DIR", filepath.Join(t.TempDir(), "elsewhere"))
		check(t, root, map[string]bool{":!x.log": false, ":(top)y.md": true, "naïve file.log": false, "a\nb.log": false})
	})
}

func TestAccessFailsClosedWhenGitCannotAnswer(t *testing.T) {
	root := t.TempDir()
	put(t, root, ".git/HEAD", "broken")
	put(t, root, "open.md", planted)
	put(t, root, "README.md", planted)
	run := func(t *testing.T) {
		for name, args := range map[string]string{"project_read": `{"path":"open.md"}`, "project_files": `{}`, "project_search": `{"pattern":"PLANTED"}`} {
			if out, err := runTool(t, root, name, args); err == nil || !strings.Contains(err.Error(), "cannot tell which files git ignores") {
				t.Errorf("%s = %q, %v", name, out, err)
			}
		}
		access, err := newProjectAccess(context.Background(), nil, &model.Project{Path: root})
		if err != nil {
			t.Fatal(err)
		}
		if got := access.readPromptFile("README.md"); got != "" {
			t.Errorf("prompt read %q", got)
		}
	}
	t.Run("broken repository", func(t *testing.T) { isolateGit(t); run(t) })
	t.Run("git missing", func(t *testing.T) { t.Setenv("PATH", t.TempDir()); run(t) })
}

// The AI switch decides for everything in a linked folder, in both directions.
func TestLinkedFolderAccess(t *testing.T) {
	isolateGit(t)
	eachSearchBackend(t, func(t *testing.T) {
		env := newTestEnv(t)
		root := env.projectDir
		fillPrivateProject(t, root)
		put(t, root, "internal/.env", planted)
		put(t, root, "internal/data.bin", planted) // ignored and not an indexed type
		put(t, root, "internal/.gitignore", "*.md\n")
		link := func(dir string, ai bool) *model.Source {
			src, _, err := source.Link(context.Background(), env.store, env.project, filepath.Join(root, dir), source.LinkOptions{AIAccess: ai})
			if err != nil {
				t.Fatal(err)
			}
			return src
		}
		internal, docs := link("internal", false), link("docs", false)
		tb := NewToolbox(env.store, env.research)
		run := func(name, args string) (string, error) {
			res, err := tb.Get(name).Run(&ToolContext{Ctx: context.Background(), Project: env.project}, json.RawMessage(args))
			if err != nil {
				return "", err
			}
			return res.Output, nil
		}

		// Off: even a file git tracks is withheld.
		for _, p := range []string{"internal/plan.md", "docs/public.md", "docs", "internal/missing.md"} {
			for _, tool := range []string{"project_read", "project_files"} {
				if out, err := run(tool, `{"path":"`+p+`"}`); err == nil || !strings.Contains(err.Error(), "AI access to the linked folder") {
					t.Errorf("%s %s = %q, %v", tool, p, out, err)
				}
			}
		}
		if out, err := run("project_files", `{}`); err != nil || strings.Contains(out, "internal/") || strings.Contains(out, "docs/") {
			t.Errorf("files = %s, %v", out, err)
		}
		if out, err := run("project_search", `{"pattern":"zebra"}`); err != nil || strings.Contains(out, "internal/") || strings.Contains(out, "docs/") {
			t.Errorf("search = %s, %v", out, err)
		}

		if err := errors.Join(env.store.SetSourceAccess(internal.ID, true), env.store.SetSourceAccess(docs.ID, true)); err != nil {
			t.Fatal(err)
		}
		// On: indexed files are readable although git ignores them, secrets never.
		if out, err := run("project_read", `{"path":"internal/plan.md"}`); err != nil || !strings.Contains(out, planted) {
			t.Errorf("read = %q, %v", out, err)
		}
		for _, p := range []string{"internal/.env", "internal/data.bin", "debug.log"} {
			if out, err := run("project_read", `{"path":"`+p+`"}`); err == nil {
				t.Errorf("read %s = %q", p, out)
			}
		}
		for _, args := range []string{`{"pattern":"PLANTED"}`, `{"pattern":"PLANTED","path":"internal"}`, `{"pattern":"PLANTED","glob":"*.md"}`, `{"pattern":"PLANTED","path":"internal/plan.md"}`} {
			out, err := run("project_search", args)
			if err != nil || !strings.Contains(out, `"count":1`) || !strings.Contains(out, "internal/plan.md:1:") {
				t.Errorf("search %s = %s, %v", args, out, err)
			}
		}
		if out, err := run("project_search", `{"pattern":"zebra in public"}`); err != nil || !strings.Contains(out, `"count":1`) {
			t.Errorf("a tracked file in a shared folder should match once: %s, %v", out, err)
		}
		if out, err := run("project_files", `{"path":"internal"}`); err != nil || !strings.Contains(out, "internal/plan.md") || strings.Contains(out, ".env") || strings.Contains(out, "data.bin") {
			t.Errorf("files = %s, %v", out, err)
		}
	})
}

func TestFolderNamedLikeASecretStaysReadable(t *testing.T) {
	isolateGit(t)
	root := t.TempDir()
	git(t, root, "init", "-q")
	put(t, root, "pkg/kubeconfig/loader.go", "zebra loader\n")
	put(t, root, "deploy/kubeconfig", planted)
	if out, err := runTool(t, root, "project_files", `{"path":"pkg/kubeconfig"}`); err != nil || !strings.Contains(out, "loader.go") {
		t.Errorf("list folder = %q, %v", out, err)
	}
	for _, p := range []string{"deploy/kubeconfig", "deploy/missing/kubeconfig"} {
		if _, err := runTool(t, root, "project_read", fmt.Sprintf(`{"path":%q}`, p)); err == nil || !strings.Contains(err.Error(), "is private") {
			t.Errorf("read %s: %v", p, err)
		}
	}
}

// A linked folder is recognised even when the requested path and the stored
// location spell it differently.
func TestLinkedFolderUnderAnotherName(t *testing.T) {
	isolateGit(t)
	root := t.TempDir()
	put(t, root, "notes/plan.md", planted)
	put(t, root, "public.md", "zebra\n")
	other := filepath.Join(t.TempDir(), "other-name")
	if err := os.Symlink(filepath.Join(root, "notes"), other); err != nil {
		t.Skip(err)
	}
	access, err := newProjectAccess(context.Background(), nil, &model.Project{Path: root})
	if err != nil {
		t.Fatal(err)
	}
	access.linked = []*model.Source{{Kind: model.SourceKindFolder, Location: other, Title: "notes"}}
	for _, p := range []string{"notes/plan.md", "notes/missing.md", "notes"} {
		if _, _, _, err := access.open(p); err == nil || !strings.Contains(err.Error(), "AI access to the linked folder") {
			t.Errorf("open %s: %v", p, err)
		}
	}
	if got, err := access.visible([]string{"notes/plan.md", "public.md"}); err != nil || len(got) != 1 || got[0] != "public.md" {
		t.Errorf("visible = %v, %v", got, err)
	}
}

// On a disk that ignores case, asking for a private file in capitals must not
// get past the rules. Linux disks usually tell the names apart, so this runs
// mainly on macOS.
func TestPrivateFilesOnDiskThatIgnoresCase(t *testing.T) {
	isolateGit(t)
	env := newTestEnv(t)
	root := env.projectDir
	put(t, root, "Notes/plan.md", planted)
	if _, err := os.Stat(filepath.Join(root, "NOTES")); err != nil {
		if runtime.GOOS == "darwin" && os.Getenv("CI") != "" {
			t.Fatal("expected a disk that ignores case on the macOS runner")
		}
		t.Skip("this disk tells upper and lower case apart")
	}
	git(t, root, "init", "-q")
	git(t, root, "config", "core.ignorecase", "false") // as in a repository made on Linux
	put(t, root, ".gitignore", "secret-plan.md\n")
	put(t, root, "secret-plan.md", planted)
	put(t, root, "Guide/Public.md", "zebra\n")
	if _, _, err := source.Link(context.Background(), env.store, env.project, filepath.Join(root, "notes"), source.LinkOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := source.Link(context.Background(), env.store, env.project, filepath.Join(root, "NOTES"), source.LinkOptions{AIAccess: true}); err == nil || !strings.Contains(err.Error(), "already linked") {
		t.Errorf("linking the same folder twice: %v", err)
	}
	tb := NewToolbox(env.store, env.research)
	run := func(name, args string) (string, error) {
		res, err := tb.Get(name).Run(&ToolContext{Ctx: context.Background(), Project: env.project}, json.RawMessage(args))
		if err != nil {
			return "", err
		}
		return res.Output, nil
	}
	for _, p := range []string{"Notes/plan.md", "NOTES/PLAN.md", "notes/plan.md", "SECRET-PLAN.md", "Secret-Plan.MD"} {
		if out, err := run("project_read", `{"path":"`+p+`"}`); err == nil || !strings.Contains(err.Error(), "is private") {
			t.Errorf("read %s = %q, %v", p, out, err)
		}
	}
	for _, args := range []string{`{}`, `{"path":"NOTES"}`} {
		if out, err := run("project_files", args); err == nil && strings.Contains(strings.ToLower(out), "plan.md") {
			t.Errorf("files %s = %s", args, out)
		}
	}
	for _, args := range []string{`{"pattern":"PLANTED"}`, `{"pattern":"PLANTED","path":"NOTES"}`, `{"pattern":"PLANTED","path":"SECRET-PLAN.md"}`} {
		if out, err := run("project_search", args); err == nil && strings.Contains(out, planted) {
			t.Errorf("search %s = %s", args, out)
		}
	}
	if out, err := run("project_read", `{"path":"guide/PUBLIC.md"}`); err != nil || !strings.HasPrefix(out, "Guide/Public.md ") {
		t.Errorf("public file = %q, %v", out, err)
	}
}
