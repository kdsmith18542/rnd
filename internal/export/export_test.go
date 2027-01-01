package export

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/store"
)

func setup(t *testing.T) (*store.Store, *model.Project, *model.Document, string) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "rnd.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	pr, err := st.CreateProject(t.TempDir(), "P")
	if err != nil {
		t.Fatal(err)
	}
	doc := &model.Document{ProjectID: pr.ID, Title: "Plan", Content: "first\ntext\n"}
	if err := st.SaveDocument(doc); err != nil {
		t.Fatal(err)
	}
	return st, pr, doc, filepath.Join(pr.Path, Dir, "plan.md")
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestExportReplacesOnlyItsOwnVersions(t *testing.T) {
	st, pr, doc, dest := setup(t)
	// A folder and file left by an earlier rnd, with the line endings changed by git.
	write(t, dest, "first\r\ntext\r\n")
	write(t, filepath.Join(pr.Path, Dir, "notes.md"), "mine")
	doc.Content = "second\n"
	if err := st.SaveDocument(doc); err != nil {
		t.Fatal(err)
	}
	if got, err := ToProject(st, pr, doc, false); err != nil || got != dest || read(t, dest) != "second\n" {
		t.Fatalf("export over an earlier version = %q, %v, %q", got, err, read(t, dest))
	}

	write(t, dest, "second\nedited by hand\n")
	doc.Content = "third\n"
	if err := st.SaveDocument(doc); err != nil {
		t.Fatal(err)
	}
	var changed *ChangedError
	if _, err := ToProject(st, pr, doc, false); !errors.As(err, &changed) || changed.Path != dest {
		t.Fatalf("export over an edited file: %v", err)
	}
	if got := read(t, dest); got != "second\nedited by hand\n" {
		t.Fatalf("edited file = %q", got)
	}
	if _, err := ToProject(st, pr, doc, true); err != nil || read(t, dest) != "third\n" {
		t.Fatalf("overwrite: %v, %q", err, read(t, dest))
	}
	entries, err := os.ReadDir(filepath.Dir(dest))
	if err != nil || len(entries) != 2 || read(t, filepath.Join(pr.Path, Dir, "notes.md")) != "mine" {
		t.Fatalf("folder = %v, %v", entries, err)
	}
}

func TestExportDoesNotFollowLinks(t *testing.T) {
	for name, link := range map[string]func(dest, outside string) error{
		"folder": func(dest, outside string) error { return os.Symlink(outside, filepath.Dir(dest)) },
		"file": func(dest, outside string) error {
			if err := os.Mkdir(filepath.Dir(dest), 0o755); err != nil {
				return err
			}
			return os.Symlink(filepath.Join(outside, "plan.md"), dest)
		},
		"dangling file": func(dest, outside string) error {
			if err := os.Mkdir(filepath.Dir(dest), 0o755); err != nil {
				return err
			}
			return os.Symlink(filepath.Join(outside, "new.md"), dest)
		},
	} {
		t.Run(name, func(t *testing.T) {
			st, pr, doc, dest := setup(t)
			outside := t.TempDir()
			write(t, filepath.Join(outside, "plan.md"), "outside")
			if err := link(dest, outside); err != nil {
				t.Skip(err)
			}
			for _, overwrite := range []bool{false, true} {
				var bad *PathError
				if _, err := ToProject(st, pr, doc, overwrite); !errors.As(err, &bad) || !strings.Contains(err.Error(), "is a link") {
					t.Errorf("overwrite %v: %v", overwrite, err)
				}
			}
			entries, _ := os.ReadDir(outside)
			if len(entries) != 1 || read(t, filepath.Join(outside, "plan.md")) != "outside" {
				t.Errorf("outside folder changed: %v", entries)
			}
		})
	}
}

func TestExportThroughLinkedProject(t *testing.T) {
	st, pr, doc, _ := setup(t)
	link := filepath.Join(t.TempDir(), "project")
	if err := os.Symlink(pr.Path, link); err != nil {
		t.Skip(err)
	}
	pr.Path = link // the user chose this folder, so a link here is fine
	if dest, err := ToProject(st, pr, doc, false); err != nil || read(t, dest) != doc.Content {
		t.Fatalf("export = %q, %v", dest, err)
	}
}
