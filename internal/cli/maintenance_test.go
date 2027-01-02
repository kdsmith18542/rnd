package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kdsmith18542/rnd/internal/config"
	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/store"
)

func TestDoctorReportsStatus(t *testing.T) {
	setupCLIEnv(t)
	t.Chdir(t.TempDir())
	out, _, err := runCLI(t, "doctor", "--json")
	if err != nil {
		t.Fatalf("doctor: %v\n%s", err, out)
	}
	var report struct {
		Version string        `json:"version"`
		Checks  []doctorCheck `json:"checks"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("parse doctor JSON: %v\n%s", err, out)
	}
	if report.Version == "" {
		t.Error("doctor JSON missing version")
	}
	names := map[string]bool{}
	for _, c := range report.Checks {
		names[c.Name] = true
		if c.Status == "" || c.Detail == "" {
			t.Errorf("incomplete check: %+v", c)
		}
	}
	for _, want := range []string{"config", "data directory", "database", "providers", "tool: git"} {
		if !names[want] {
			t.Errorf("doctor missing check %q; got %v", want, names)
		}
	}
	plain, _, err := runCLI(t, "doctor")
	if err != nil {
		t.Fatalf("doctor plain: %v", err)
	}
	if !strings.Contains(plain, "STATUS") || !strings.Contains(plain, "database") {
		t.Errorf("doctor plain output missing table: %s", plain)
	}
}

func TestBackupAndRestore(t *testing.T) {
	setupCLIEnv(t)
	work := t.TempDir()
	t.Chdir(work)

	cfg, err := config.LoadManager()
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	projDir := filepath.Join(work, "proj")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pr, err := st.CreateProject(projDir, "Backup Demo")
	if err != nil {
		t.Fatal(err)
	}
	doc := &model.Document{ProjectID: pr.ID, Title: "Keep Me", Kind: model.DocKindMemo, Content: "# Keep Me\n"}
	if err := st.SaveDocument(doc); err != nil {
		t.Fatal(err)
	}
	st.Close()

	backup := filepath.Join(t.TempDir(), "snap.db")
	out, _, err := runCLI(t, "backup", backup)
	if err != nil {
		t.Fatalf("backup: %v (%s)", err, out)
	}
	if !strings.Contains(out, backup) {
		t.Errorf("backup output = %q", out)
	}
	if err := store.ValidateDatabase(backup); err != nil {
		t.Fatalf("backup invalid: %v", err)
	}
	if st, err := os.Stat(backup); err != nil || (runtime.GOOS != "windows" && st.Mode().Perm() != 0o600) {
		t.Errorf("backup stat = %v, %v", st, err)
	}
	if _, _, err := runCLI(t, "backup", backup); err == nil {
		t.Error("backup over existing file should fail")
	}

	// Remove the project, then restore the snapshot.
	st, err = store.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteProject(pr.ID); err != nil {
		t.Fatal(err)
	}
	st.Close()

	bad := filepath.Join(t.TempDir(), "bad.db")
	if err := os.WriteFile(bad, []byte("not a sqlite database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCLI(t, "restore", bad); err == nil {
		t.Error("restore of invalid file should fail")
	}

	out, _, err = runCLI(t, "restore", backup)
	if err != nil {
		t.Fatalf("restore: %v (%s)", err, out)
	}
	if !strings.Contains(out, "Previous database saved") {
		t.Errorf("restore output missing safety copy note: %q", out)
	}
	safety, _ := filepath.Glob(cfg.DBPath() + ".before-restore-*")
	if len(safety) != 1 {
		t.Errorf("safety copies = %v, want 1", safety)
	}
	if err := store.ValidateDatabase(cfg.DBPath()); err != nil {
		t.Fatalf("restored database invalid: %v", err)
	}
	st, err = store.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	projects, err := st.ListProjects()
	if err != nil || len(projects) != 1 || projects[0].ID != pr.ID {
		t.Fatalf("restored projects = %v, %v", projects, err)
	}
	gotDoc, err := st.GetDocument(doc.ID)
	if err != nil || gotDoc.Title != "Keep Me" {
		t.Fatalf("restored document = %v, %v", gotDoc, err)
	}
}
