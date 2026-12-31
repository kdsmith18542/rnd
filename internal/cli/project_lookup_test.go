package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func projectCount(t *testing.T) int {
	t.Helper()
	n := 0
	if err := withRuntime(func(rt *Runtime) error {
		prs, err := rt.Store.ListProjects()
		n = len(prs)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestReadOnlyCommandsDoNotRegisterProjects(t *testing.T) {
	commands := [][]string{
		{"library", "list"},
		{"library", "list", "--json"},
		{"library", "search", "decoding"},
		{"library", "export"},
		{"doc", "list"},
		{"doc", "list", "--json"},
		{"doc", "search", "decoding"},
	}
	for _, args := range commands {
		for _, how := range []string{"flag", "env", "cwd"} {
			t.Run(strings.Join(args, " ")+"/"+how, func(t *testing.T) {
				setupCLIEnv(t)
				dir := t.TempDir()
				run := append([]string{}, args...)
				switch how {
				case "flag":
					run = append(run, "-p", dir)
				case "env":
					t.Setenv("RND_PROJECT", dir)
				case "cwd":
					t.Chdir(dir)
				}
				out, stderr, err := runCLI(t, run...)
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(stderr, "is not an rnd project yet") {
					t.Errorf("stderr = %q, want a note", stderr)
				}
				if strings.Contains(out, "is not an rnd project yet") {
					t.Errorf("note leaked to stdout: %q", out)
				}
				if n := projectCount(t); n != 0 {
					t.Errorf("registered %d projects", n)
				}
			})
		}
	}
}

func TestProjectRegisteredOnFirstWriteOnly(t *testing.T) {
	setupCLIEnv(t)
	dir := t.TempDir()

	if _, _, err := runCLI(t, "library", "remove", "arxiv:1", "-p", dir); err == nil || !strings.Contains(err.Error(), "not an rnd project") {
		t.Fatalf("remove from unregistered folder: %v", err)
	}
	if _, _, err := runCLI(t, "doc", "list", "-p", filepath.Join(dir, "missing")); err == nil {
		t.Fatal("a missing folder must still be an error")
	}
	if n := projectCount(t); n != 0 {
		t.Fatalf("registered %d projects before any write", n)
	}

	md := filepath.Join(t.TempDir(), "brief.md")
	if err := os.WriteFile(md, []byte("# Brief\n\nText."), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCLI(t, "doc", "import", md, "-p", dir); err != nil {
		t.Fatal(err)
	}
	if n := projectCount(t); n != 1 {
		t.Fatalf("projects after import = %d, want 1", n)
	}
	out, stderr, err := runCLI(t, "doc", "list", "-p", dir)
	if err != nil || !strings.Contains(out, "Brief") || stderr != "" {
		t.Fatalf("doc list = %q, stderr %q, %v", out, stderr, err)
	}
}
