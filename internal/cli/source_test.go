package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func sourceProject(t *testing.T) (dir, folder string) {
	t.Helper()
	setupCLIEnv(t)
	dir = t.TempDir()
	folder = filepath.Join(dir, "internal")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "plan.md"), []byte("# Plan\n\n## Cache\n\nUse a walrus cache.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, folder
}

func TestSourceWorkflow(t *testing.T) {
	dir, folder := sourceProject(t)
	out, _, err := runCLI(t, "source", "add", folder, "-p", dir, "--keep-history")
	if err != nil || !strings.Contains(out, "AI access is off") {
		t.Fatalf("add = %q, %v", out, err)
	}
	id := regexp.MustCompile(`src_[0-9a-f]+`).FindString(out)

	// Off: withheld, with the same note whether or not anything would match.
	var notes []string
	for _, query := range []string{"walrus", "nothinglikeit"} {
		out, stderr, err := runCLI(t, "source", "search", query, "-p", dir)
		if err != nil || !strings.Contains(out, "No matching passages") {
			t.Errorf("search %s with access off = %q, %v", query, out, err)
		}
		notes = append(notes, stderr)
	}
	if notes[0] != notes[1] || !strings.Contains(notes[0], "not searched because AI access is off") {
		t.Errorf("notes = %q", notes)
	}
	if out, _, _ := runCLI(t, "source", "search", "walrus", "--source", id); strings.Contains(out, "walrus") {
		t.Errorf("--source bypassed the switch: %q", out)
	}
	if out, _, err := runCLI(t, "source", "history", id, "plan.md", "1"); err == nil {
		t.Errorf("history printed private text: %q", out)
	}

	out, stderr, err := runCLI(t, "source", "search", "walrus", "-p", dir, "--include-private")
	if err != nil || !strings.Contains(out, "internal/plan.md:5-5") || !strings.Contains(out, "[Plan > Cache]") || !strings.Contains(stderr, "Warning") {
		t.Errorf("private search = %q, %q, %v", out, stderr, err)
	}

	if !strings.Contains(stderr, "inside an AI chat") {
		t.Errorf("warning = %q", stderr)
	}
	if out, _, err := runCLI(t, "source", "search", "walrus", "penguin", "-p", dir, "--include-private"); err != nil || !strings.Contains(out, "(partial match)") {
		t.Errorf("partial match = %q, %v", out, err)
	}
	if err := os.WriteFile(filepath.Join(folder, "main.go.txt"), []byte("walrus"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, _, err := runCLI(t, "source", "exclude", id, "*.go.txt"); err != nil || !strings.Contains(out, "0 added") {
		t.Errorf("exclude = %q, %v", out, err)
	}
	if _, _, err := runCLI(t, "source", "exclude", id); err == nil {
		t.Error("exclude without patterns cleared them")
	}

	if out, _, err := runCLI(t, "source", "access", id, "on"); err != nil || !strings.Contains(out, "will be sent to the model provider") {
		t.Errorf("access on = %q, %v", out, err)
	}
	// An edit shows up in the next search.
	if err := os.WriteFile(filepath.Join(folder, "plan.md"), []byte("Use a badger cache.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, stderr, err = runCLI(t, "source", "search", "badger", "-p", dir, "--json")
	var res struct {
		Count    int
		Passages []struct{ Path, Text string }
	}
	if err != nil || stderr != "" || json.Unmarshal([]byte(out), &res) != nil || res.Count != 1 || res.Passages[0].Text != "Use a badger cache." {
		t.Errorf("search after edit = %q, %q, %v", out, stderr, err)
	}
	if out, _, err := runCLI(t, "source", "history", id, "plan.md", "1"); err != nil || !strings.Contains(out, "walrus") {
		t.Errorf("history = %q, %v", out, err)
	}

	if _, _, err := runCLI(t, "source", "remove", id); err == nil || !strings.Contains(err.Error(), "--delete-history") {
		t.Errorf("remove with history: %v", err)
	}
	if _, _, err := runCLI(t, "source", "remove", id, "--delete-history"); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(folder, "plan.md")); err != nil {
		t.Errorf("unlinking touched the file: %v", err)
	}
}

func TestSourceCommandsDoNotRegisterProjects(t *testing.T) {
	dir, _ := sourceProject(t)
	outside := t.TempDir()
	if _, _, err := runCLI(t, "source", "add", outside, "-p", dir); err == nil || !strings.Contains(err.Error(), "--outside") || !strings.Contains(err.Error(), filepath.Base(outside)) {
		t.Errorf("outside: %v", err)
	}
	for _, args := range [][]string{{"source", "list"}, {"source", "list", "--json"}, {"source", "search", "walrus"}} {
		if _, _, err := runCLI(t, append(args, "-p", dir)...); err != nil {
			t.Error(err)
		}
	}
	if n := projectCount(t); n != 0 {
		t.Errorf("registered %d projects", n)
	}
	if _, _, err := runCLI(t, "source", "add", outside, "-p", dir, "--outside"); err != nil {
		t.Errorf("confirmed outside folder: %v", err)
	}
}
