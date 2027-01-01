package store

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kdsmith18542/rnd/internal/model"
)

// DeleteProject names its tables one by one. This fails when a table that
// holds project data is added without being cleared there.
func TestDeleteProjectClearsEveryTable(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "rnd.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	pr, err := st.CreateProject(t.TempDir(), "x")
	if err != nil {
		t.Fatal(err)
	}
	src := &model.Source{ProjectID: pr.ID, Kind: model.SourceKindFolder, Title: "f", Location: "/f", Include: []string{"*.md"}}
	if err := st.AddSource(src); err != nil {
		t.Fatal(err)
	}
	text := "walrus"
	if err := st.PutSourceFile(src.ID, &model.SourceFile{Path: "a.md", Hash: "h", IndexedAt: time.Now()}, []model.Passage{{Text: text}}, &text); err != nil {
		t.Fatal(err)
	}
	rows, err := st.db.Query(`SELECT DISTINCT m.name FROM sqlite_master m JOIN pragma_table_info(m.name) c
		WHERE m.type='table' AND c.name IN ('project_id', 'source_id', 'session_id', 'document_id')`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	rows.Close()
	tables = append(tables, "passages_fts_docsize")
	for _, want := range []string{"sources", "source_files", "source_revisions", "passages", "notes", "messages"} {
		if !strings.Contains(" "+strings.Join(tables, " ")+" ", " "+want+" ") {
			t.Fatalf("tables = %v, missing %s", tables, want)
		}
	}
	// Put a row in every table the store methods above did not fill.
	for _, q := range []string{
		`INSERT INTO project_papers(project_id, paper_id, added_at) VALUES(?1,'p',0)`,
		`INSERT INTO library_fts(project_id, paper_id) VALUES(?1,'p')`,
		`INSERT INTO notes(project_id, paper_id, body, created_at) VALUES(?1,'p','n',0)`,
		`INSERT INTO sessions(id, project_id, created_at, updated_at) VALUES('s',?1,0,0)`,
		`INSERT INTO messages(session_id, role, created_at) VALUES('s',?1,0)`,
		`INSERT INTO documents(id, project_id, title, filename, created_at, updated_at) VALUES('d',?1,'t','f',0,0)`,
		`INSERT INTO documents_fts(document_id, project_id) VALUES('d',?1)`,
		`INSERT INTO document_versions(document_id, version, title, kind, content, saved_at) VALUES('d',1,?1,'memo','c',0)`,
	} {
		if _, err := st.db.Exec(q, pr.ID); err != nil {
			t.Fatal(err)
		}
	}
	count := func(table string) (n int) {
		if err := st.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, table := range tables {
		if count(table) == 0 {
			t.Fatalf("%s is empty before the delete; this test needs a row in it", table)
		}
	}
	if err := st.DeleteProject(pr.ID); err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		if n := count(table); n != 0 {
			t.Errorf("%s still has %d rows", table, n)
		}
	}
	if _, err := st.db.Exec(`INSERT INTO passages_fts(passages_fts) VALUES('integrity-check')`); err != nil {
		t.Errorf("search index: %v", err)
	}
}

// The first version of the sources table had no exclude column.
func TestSourcesGainExcludeColumn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rnd.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	src := &model.Source{ProjectID: "p", Kind: model.SourceKindFolder, Title: "f", Location: "/f", Include: []string{"*.md"}, KeepHistory: true}
	if err := st.AddSource(src); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`ALTER TABLE sources DROP COLUMN exclude`); err != nil {
		t.Fatal(err)
	}
	st.Close()
	for range 2 {
		if st, err = Open(path); err != nil {
			t.Fatal(err)
		}
		got, err := st.GetSource(src.ID)
		if err != nil || len(got.Exclude) != 0 || !got.KeepHistory || got.Location != "/f" {
			t.Errorf("source = %+v, %v", got, err)
		}
		st.Close()
	}
}

func TestPutSourceFileAfterRemoval(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "rnd.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.PutSourceFile("src_gone", &model.SourceFile{Path: "a.md"}, []model.Passage{{Text: "x"}}, nil); err != ErrNotFound {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}
