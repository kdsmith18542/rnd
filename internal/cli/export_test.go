package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kdsmith18542/rnd/internal/config"
	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/store"
)

func TestLibraryExportCLI(t *testing.T) {
	setupCLIEnv(t)
	work := t.TempDir()
	t.Chdir(work)
	projDir := filepath.Join(work, "proj")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadManager()
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	pr, err := st.CreateProject(projDir, "Export Demo")
	if err != nil {
		t.Fatal(err)
	}
	p1, err := st.SavePaper(&model.Paper{
		Title: "Fast Inference from Transformers via Speculative Decoding", Year: 2023, Venue: "ICML",
		Authors: []model.Author{{Name: "Yaniv Leviathan"}, {Name: "Matan Kalman"}}, DOI: "10.5555/example.1",
	})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := st.SavePaper(&model.Paper{
		Title: "Soil Microbiology Handbook", Year: 2020, ArxivID: "2001.00002",
		Authors: []model.Author{{Name: "Ada Lovelace"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddToLibrary(pr.ID, p1, "reading", "decoding,speculation"); err != nil {
		t.Fatal(err)
	}
	if err := st.AddToLibrary(pr.ID, p2, "discarded", "biology"); err != nil {
		t.Fatal(err)
	}
	st.Close()

	out, _, err := runCLI(t, "library", "export", "-p", projDir)
	if err != nil {
		t.Fatalf("export bibtex: %v", err)
	}
	if !strings.Contains(out, "@article{leviathan2023fast,") || !strings.Contains(out, "@misc{lovelace2020soil,") {
		t.Errorf("bibtex output:\n%s", out)
	}
	out, _, err = runCLI(t, "library", "export", "-p", projDir, "--format", "ris", "--status", "reading")
	if err != nil {
		t.Fatalf("export ris: %v", err)
	}
	if !strings.Contains(out, "TY  - JOUR") || strings.Contains(out, "Soil Microbiology") || !strings.Contains(out, "TI  - Fast Inference") {
		t.Errorf("RIS output:\n%s", out)
	}
	out, _, err = runCLI(t, "library", "export", "-p", projDir, "--format", "bibtex", "--tag", "biology")
	if err != nil {
		t.Fatalf("export by tag: %v", err)
	}
	if !strings.Contains(out, "lovelace2020soil") || strings.Contains(out, "leviathan2023fast") {
		t.Errorf("tag filter output:\n%s", out)
	}
	dest := filepath.Join(work, "refs.bib")
	out, _, err = runCLI(t, "library", "export", "-p", projDir, "-o", dest)
	if err != nil {
		t.Fatalf("export to file: %v", err)
	}
	if !strings.Contains(out, "Exported 2 references") {
		t.Errorf("file export output = %q", out)
	}
	raw, err := os.ReadFile(dest)
	if err != nil || !strings.Contains(string(raw), "@article{leviathan2023fast,") {
		t.Errorf("written file = %q, %v", raw, err)
	}
	destDir := filepath.Join(work, "outdir")
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCLI(t, "library", "export", "-p", projDir, "--format", "ris", "-o", destDir); err != nil {
		t.Fatalf("export into dir: %v", err)
	}
	if raw, err := os.ReadFile(filepath.Join(destDir, "rnd-library.ris")); err != nil || !strings.Contains(string(raw), "TY  - ") {
		t.Errorf("dir export = %q, %v", raw, err)
	}
	if _, _, err := runCLI(t, "library", "export", "-p", projDir, "--format", "nope"); err == nil {
		t.Error("invalid format should fail")
	}
	if _, _, err := runCLI(t, "library", "export", "-p", projDir, "--status", "bogus"); err == nil {
		t.Error("invalid status should fail")
	}
}

func TestDocExportKeepsEditedFile(t *testing.T) {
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
	pr, err := st.CreateProject(work, "P")
	if err != nil {
		t.Fatal(err)
	}
	doc := &model.Document{ProjectID: pr.ID, Title: "Plan", Content: "from rnd"}
	if err := st.SaveDocument(doc); err != nil {
		t.Fatal(err)
	}
	st.Close()

	out, _, err := runCLI(t, "doc", "export", doc.ID)
	dest := strings.TrimSpace(out)
	if err != nil || filepath.Base(dest) != "plan.md" {
		t.Fatalf("export = %q, %v", out, err)
	}
	if err := os.WriteFile(dest, []byte("edited by hand"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCLI(t, "doc", "export", doc.ID); err == nil || !strings.Contains(err.Error(), "--force") || !strings.Contains(err.Error(), "rnd doc update "+doc.ID) {
		t.Fatalf("export over an edited file: %v", err)
	}
	if raw, _ := os.ReadFile(dest); string(raw) != "edited by hand" {
		t.Fatalf("edited file = %q", raw)
	}
	if _, _, err := runCLI(t, "doc", "export", doc.ID, "--force"); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(dest); string(raw) != "from rnd" {
		t.Fatalf("replaced file = %q", raw)
	}
}
