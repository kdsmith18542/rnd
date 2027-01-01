package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	_ "modernc.org/sqlite"

	"github.com/kdsmith18542/rnd/internal/model"
)

var ErrNotFound = errors.New("not found")

type Store struct {
	db *sql.DB
	mu sync.Mutex // serializes multi-statement paper upserts
}

const schema = `
CREATE TABLE IF NOT EXISTS api_cache (
	key TEXT PRIMARY KEY,
	body TEXT NOT NULL,
	expires_at INTEGER NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_api_cache_expires ON api_cache(expires_at);
CREATE TABLE IF NOT EXISTS rate_limits (
	source TEXT PRIMARY KEY,
	next_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS papers (
	id TEXT PRIMARY KEY,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS paper_aliases (
	alias TEXT PRIMARY KEY,
	paper_id TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_paper_aliases_paper ON paper_aliases(paper_id);
CREATE TABLE IF NOT EXISTS projects (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	path TEXT NOT NULL UNIQUE,
	repo_url TEXT NOT NULL DEFAULT '',
	default_model TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS project_papers (
	project_id TEXT NOT NULL,
	paper_id TEXT NOT NULL,
	status TEXT NOT NULL DEFAULT 'inbox',
	tags TEXT NOT NULL DEFAULT '',
	added_at INTEGER NOT NULL,
	PRIMARY KEY (project_id, paper_id)
);
CREATE TABLE IF NOT EXISTS notes (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	project_id TEXT NOT NULL,
	paper_id TEXT NOT NULL,
	body TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_notes_paper ON notes(project_id, paper_id, id);
CREATE TABLE IF NOT EXISTS sessions (
	id TEXT PRIMARY KEY,
	project_id TEXT NOT NULL,
	title TEXT NOT NULL DEFAULT '',
	model TEXT NOT NULL DEFAULT '',
	summary TEXT NOT NULL DEFAULT '',
	summary_upto INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_sessions_project ON sessions(project_id, updated_at);
CREATE TABLE IF NOT EXISTS messages (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	session_id TEXT NOT NULL,
	role TEXT NOT NULL,
	content TEXT NOT NULL DEFAULT '',
	reasoning TEXT NOT NULL DEFAULT '',
	tool_calls TEXT NOT NULL DEFAULT '',
	tool_call_id TEXT NOT NULL DEFAULT '',
	name TEXT NOT NULL DEFAULT '',
	usage TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_messages_session ON messages(session_id, id);
CREATE TABLE IF NOT EXISTS documents (
	id TEXT PRIMARY KEY,
	project_id TEXT NOT NULL,
	session_id TEXT NOT NULL DEFAULT '',
	title TEXT NOT NULL,
	kind TEXT NOT NULL DEFAULT 'memo',
	filename TEXT NOT NULL,
	content TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_documents_project ON documents(project_id, updated_at);
CREATE TABLE IF NOT EXISTS document_versions (
	document_id TEXT NOT NULL,
	version INTEGER NOT NULL,
	session_id TEXT NOT NULL DEFAULT '',
	title TEXT NOT NULL,
	kind TEXT NOT NULL,
	content TEXT NOT NULL,
	saved_at INTEGER NOT NULL,
	PRIMARY KEY (document_id, version)
);
CREATE TABLE IF NOT EXISTS paper_fulltext (
	paper_id TEXT PRIMARY KEY,
	text TEXT NOT NULL,
	page_count INTEGER NOT NULL DEFAULT 0,
	updated_at INTEGER NOT NULL
);
CREATE VIRTUAL TABLE IF NOT EXISTS documents_fts USING fts5(
	document_id UNINDEXED,
	project_id UNINDEXED,
	title,
	kind,
	filename,
	content,
	tokenize='unicode61 remove_diacritics 2'
);
`

const libraryFTSSchema = `CREATE VIRTUAL TABLE IF NOT EXISTS library_fts USING fts5(
	paper_id UNINDEXED,
	project_id UNINDEXED,
	title,
	abstract,
	tldr,
	notes,
	tags,
	fulltext,
	tokenize='unicode61 remove_diacritics 2'
);`

func Open(path string) (*Store, error) {
	if path != ":memory:" && !strings.HasPrefix(path, "file:") {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
	}
	dsn := path
	if path != ":memory:" && !strings.HasPrefix(path, "file:") {
		dsn = "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	st := &Store{db: db}
	if _, err := db.Exec(schema + sourcesSchema); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if _, err := db.Exec(`PRAGMA busy_timeout=5000`); err != nil {
		db.Close()
		return nil, err
	}
	if err := st.migrateSources(); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate sources: %w", err)
	}
	if err := st.migrateLibraryFTS(); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate library search index: %w", err)
	}
	// Expired responses are otherwise only removed when the same key is read again.
	_, _ = db.Exec(`DELETE FROM api_cache WHERE expires_at < ?`, time.Now().UnixMilli())
	st.syncFTSIndexes()
	return st, nil
}

// migrateLibraryFTS upgrades databases whose library_fts index predates the
// fulltext column. FTS tables are derived data, so recreating and rebuilding
// the index is safe.
func (s *Store) migrateLibraryFTS() error {
	var existing string
	err := s.db.QueryRow(`SELECT sql FROM sqlite_master WHERE type='table' AND name='library_fts'`).Scan(&existing)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if strings.Contains(existing, "fulltext") {
		return nil
	}
	if _, err := s.db.Exec(`DROP TABLE IF EXISTS library_fts`); err != nil {
		return err
	}
	if _, err := s.db.Exec(libraryFTSSchema); err != nil {
		return err
	}
	s.rebuildLibraryFTS()
	return nil
}

// SaveFullText stores extracted paper text for full-text library search. The
// text is re-indexed into every project library that contains the paper.
func (s *Store) SaveFullText(paperID, text string) error {
	if strings.TrimSpace(paperID) == "" {
		return errors.New("paper_id is required")
	}
	var existing string
	err := s.db.QueryRow(`SELECT text FROM paper_fulltext WHERE paper_id=?`, paperID).Scan(&existing)
	if err == nil && existing == text {
		return nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	pages := 0
	if text != "" {
		pages = strings.Count(text, "\f") + 1
	}
	if _, err := s.db.Exec(`INSERT INTO paper_fulltext(paper_id, text, page_count, updated_at) VALUES(?,?,?,?)
		ON CONFLICT(paper_id) DO UPDATE SET text=excluded.text, page_count=excluded.page_count, updated_at=excluded.updated_at`,
		paperID, text, pages, time.Now().UnixMilli()); err != nil {
		return err
	}
	return s.reindexPaperFullText(paperID)
}

func (s *Store) reindexPaperFullText(paperID string) error {
	rows, err := s.db.Query(`SELECT project_id FROM project_papers WHERE paper_id=?`, paperID)
	if err != nil {
		return err
	}
	var projectIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		projectIDs = append(projectIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, projectID := range projectIDs {
		if err := s.reindexLibraryItem(projectID, paperID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) Close() error { return s.db.Close() }

// BackupTo writes a consistent snapshot of the database to dst using SQLite's
// VACUUM INTO. dst must not exist; it is created with mode 0600.
func (s *Store) BackupTo(dst string) error {
	abs, err := filepath.Abs(dst)
	if err != nil {
		return err
	}
	if st, err := os.Stat(abs); err == nil {
		if st.IsDir() {
			return fmt.Errorf("backup destination %s is a directory", abs)
		}
		return fmt.Errorf("backup destination %s already exists", abs)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		return err
	}
	quoted := strings.ReplaceAll(abs, "'", "''")
	if _, err := s.db.Exec(`VACUUM INTO '` + quoted + `'`); err != nil {
		return fmt.Errorf("backup database: %w", err)
	}
	if err := os.Chmod(abs, 0o600); err != nil {
		return err
	}
	return nil
}

// ValidateDatabase checks that path is a readable, intact rnd SQLite database.
func ValidateDatabase(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	f, err := os.Open(abs)
	if err != nil {
		return fmt.Errorf("open backup: %w", err)
	}
	header := make([]byte, 16)
	_, readErr := io.ReadFull(f, header)
	f.Close()
	if readErr != nil || string(header) != "SQLite format 3\x00" {
		return fmt.Errorf("%s is not a SQLite database", path)
	}
	u := &url.URL{Scheme: "file", Path: filepath.ToSlash(abs), RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return err
	}
	defer db.Close()
	var integrity string
	if err := db.QueryRow(`PRAGMA integrity_check`).Scan(&integrity); err != nil {
		return fmt.Errorf("integrity check: %w", err)
	}
	if !strings.EqualFold(integrity, "ok") {
		return fmt.Errorf("integrity check failed: %s", integrity)
	}
	for _, table := range []string{"projects", "papers", "documents", "library_fts"} {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name=?`, table).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("not an rnd database (missing %q)", table)
		}
	}
	return nil
}

func newID(prefix string) string {
	b := make([]byte, 10)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%s%d", prefix, time.Now().UnixNano())
	}
	return prefix + hex.EncodeToString(b)
}

func ms(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

func fromMS(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.UnixMilli(v)
}

// ---- Cache ----

func (s *Store) CacheGet(key string) (string, bool) {
	var body string
	var exp int64
	err := s.db.QueryRow(`SELECT body, expires_at FROM api_cache WHERE key=?`, key).Scan(&body, &exp)
	if err != nil {
		return "", false
	}
	if time.Now().UnixMilli() > exp {
		_, _ = s.db.Exec(`DELETE FROM api_cache WHERE key=?`, key)
		return "", false
	}
	return body, true
}

func (s *Store) CacheSet(key, body string, ttl time.Duration) error {
	now := time.Now()
	_, err := s.db.Exec(`INSERT INTO api_cache(key, body, expires_at, created_at) VALUES(?,?,?,?)
		ON CONFLICT(key) DO UPDATE SET body=excluded.body, expires_at=excluded.expires_at, created_at=excluded.created_at`,
		key, body, now.Add(ttl).UnixMilli(), now.UnixMilli())
	return err
}

func (s *Store) CacheClear() error {
	_, err := s.db.Exec(`DELETE FROM api_cache`)
	return err
}

func (s *Store) CacheStats() (entries int, bytes int64) {
	var n, b sql.NullInt64
	_ = s.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(LENGTH(body)),0) FROM api_cache`).Scan(&n, &b)
	return int(n.Int64), b.Int64
}

// ReserveRateSlot atomically reserves the next request slot for an upstream
// source and returns how long the caller must wait before issuing it. Slots
// live in SQLite so repeated CLI invocations (separate processes) share the
// same per-source spacing instead of each starting with a fresh burst.
func (s *Store) ReserveRateSlot(source string, interval time.Duration) time.Duration {
	now := time.Now().UnixMilli()
	step := interval.Milliseconds()
	// One statement, so two processes can never read the same slot.
	var nextAt int64
	err := s.db.QueryRow(`INSERT INTO rate_limits(source, next_at) VALUES(?1, ?2 + ?3)
		ON CONFLICT(source) DO UPDATE SET next_at = MAX(next_at, ?2) + ?3
		RETURNING next_at`, source, now, step).Scan(&nextAt)
	if err != nil {
		return interval // cannot coordinate: pace conservatively
	}
	return time.Duration(nextAt-step-now) * time.Millisecond
}

// ---- Papers ----

// SavePaper upserts a paper, resolving identity through aliases so the
// canonical ID stays stable once created. It updates p in place with the
// merged record and returns the stored ID.
func (s *Store) SavePaper(p *model.Paper) (string, error) {
	if p == nil {
		return "", errors.New("nil paper")
	}
	aliases := model.Aliases(p)
	canonical := model.CanonicalID(p)
	if canonical == "" {
		canonical = "title:" + newID("")
		aliases = append(aliases, canonical)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	// A record can carry identifiers of papers that were stored separately so
	// far (say one by DOI, one by arXiv ID). They are the same paper: keep one,
	// preferring a record that a library already references.
	var known []string
	for _, a := range aliases {
		var pid string
		if err := s.db.QueryRow(`SELECT paper_id FROM paper_aliases WHERE alias=?`, a).Scan(&pid); err == nil && pid != "" && !slices.Contains(known, pid) {
			known = append(known, pid)
		}
	}
	target := ""
	if len(known) > 0 {
		target = known[0]
	}
	if len(known) > 1 {
		for _, id := range known {
			var n int
			if s.db.QueryRow(`SELECT COUNT(*) FROM project_papers WHERE paper_id=?`, id).Scan(&n) == nil && n > 0 {
				target = id
				break
			}
		}
	}
	if target == "" {
		var existing string
		if err := s.db.QueryRow(`SELECT id FROM papers WHERE id=?`, canonical).Scan(&existing); err == nil {
			target = existing
		}
	}
	if target == "" {
		target = canonical
	}

	var merged *model.Paper
	if raw, err := s.getPaperRaw(target); err == nil {
		var ex model.Paper
		if json.Unmarshal([]byte(raw), &ex) == nil {
			merged = &ex
		}
	}
	if merged == nil {
		cp := *p
		merged = &cp
	} else {
		model.MergeInto(merged, p)
	}
	var absorbed []string
	for _, id := range known {
		if id == target {
			continue
		}
		absorbed = append(absorbed, id)
		if raw, err := s.getPaperRaw(id); err == nil {
			var other model.Paper
			if json.Unmarshal([]byte(raw), &other) == nil {
				model.MergeInto(merged, &other)
			}
		}
	}
	merged.ID = target

	data, err := json.Marshal(merged)
	if err != nil {
		return "", err
	}
	if _, err := s.db.Exec(`INSERT INTO papers(id, data, updated_at) VALUES(?,?,?)
		ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at`,
		target, string(data), time.Now().UnixMilli()); err != nil {
		return "", err
	}
	for _, id := range absorbed {
		if err := s.absorbPaper(id, target); err != nil {
			return "", fmt.Errorf("merge duplicate paper %s into %s: %w", id, target, err)
		}
	}
	allAliases := model.Aliases(merged)
	for _, a := range aliases {
		allAliases = append(allAliases, a)
	}
	for _, a := range allAliases {
		if a == "" {
			continue
		}
		if _, err := s.db.Exec(`INSERT INTO paper_aliases(alias, paper_id) VALUES(?,?)
			ON CONFLICT(alias) DO UPDATE SET paper_id=excluded.paper_id`, a, target); err != nil {
			return "", err
		}
	}
	// Refresh search index rows for any library entries holding this paper:
	// merged records may add an abstract, TLDR or title used by FTS.
	var libProjects []string
	if rows, qerr := s.db.Query(`SELECT project_id FROM project_papers WHERE paper_id=?`, target); qerr == nil {
		for rows.Next() {
			var pid string
			if rows.Scan(&pid) == nil {
				libProjects = append(libProjects, pid)
			}
		}
		rows.Close()
	}
	for _, pid := range libProjects {
		_ = s.reindexLibraryItem(pid, target)
	}
	*p = *merged
	p.ID = target
	return target, nil
}

// absorbPaper moves everything attached to a duplicate paper record (library
// entries, notes, aliases) onto another record and removes the duplicate. The
// old ID keeps resolving as an alias.
func (s *Store) absorbPaper(from, into string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		// Both records in the same project: combine tags, keep the triaged status.
		`UPDATE project_papers AS d SET
			status = CASE WHEN d.status='inbox' THEN f.status ELSE d.status END,
			tags = TRIM(d.tags || ',' || f.tags, ','),
			added_at = MIN(d.added_at, f.added_at)
			FROM project_papers AS f
			WHERE f.paper_id=?1 AND d.paper_id=?2 AND d.project_id=f.project_id`,
		`INSERT OR IGNORE INTO project_papers(project_id, paper_id, status, tags, added_at)
			SELECT project_id, ?2, status, tags, added_at FROM project_papers WHERE paper_id=?1`,
		`DELETE FROM project_papers WHERE paper_id=?1 AND ?2<>''`,
		`UPDATE notes SET paper_id=?2 WHERE paper_id=?1`,
		`DELETE FROM library_fts WHERE paper_id=?1 AND ?2<>''`,
		`UPDATE paper_aliases SET paper_id=?2 WHERE paper_id=?1`,
		`INSERT INTO paper_aliases(alias, paper_id) VALUES(?1, ?2)
			ON CONFLICT(alias) DO UPDATE SET paper_id=excluded.paper_id`,
		`DELETE FROM papers WHERE id=?1 AND ?2<>''`,
	} {
		if _, err := tx.Exec(q, from, into); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) getPaperRaw(id string) (string, error) {
	var raw string
	err := s.db.QueryRow(`SELECT data FROM papers WHERE id=?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return raw, err
}

func (s *Store) GetPaperByAlias(alias string) (*model.Paper, error) {
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return nil, ErrNotFound
	}
	var raw string
	err := s.db.QueryRow(`SELECT p.data FROM paper_aliases a JOIN papers p ON p.id = a.paper_id WHERE a.alias=?`, alias).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		err = s.db.QueryRow(`SELECT data FROM papers WHERE id=?`, alias).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var p model.Paper
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// ---- Projects ----

func canonicalPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if strings.HasPrefix(p, "~") {
		if h, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(h, strings.TrimPrefix(p, "~"))
		}
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	abs = filepath.Clean(abs)
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	return abs
}

// projectDir canonicalises a project path and checks that it is a directory.
func projectDir(path string) (string, error) {
	abs := canonicalPath(path)
	if abs == "" {
		return "", errors.New("project path is required")
	}
	st, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("project path: %w", err)
	}
	if !st.IsDir() {
		return "", fmt.Errorf("project path is not a directory: %s", abs)
	}
	return abs, nil
}

func (s *Store) CreateProject(path, name string) (*model.Project, error) {
	abs, err := projectDir(path)
	if err != nil {
		return nil, err
	}
	if name = strings.TrimSpace(name); name == "" {
		name = filepath.Base(abs)
	}
	now := time.Now()
	pr := &model.Project{ID: newID("prj_"), Name: name, Path: abs, CreatedAt: now, UpdatedAt: now}
	_, err = s.db.Exec(`INSERT INTO projects(id, name, path, repo_url, default_model, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?)`, pr.ID, pr.Name, pr.Path, pr.RepoURL, pr.DefaultModel, ms(pr.CreatedAt), ms(pr.UpdatedAt))
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return nil, fmt.Errorf("a project with path %s already exists", abs)
		}
		return nil, err
	}
	return pr, nil
}

// EnsureProject returns an existing project for the path or creates it.
func (s *Store) EnsureProject(path string) (*model.Project, error) {
	abs := canonicalPath(path)
	if abs == "" {
		return nil, errors.New("project path is required")
	}
	if pr, err := s.GetProjectByPath(abs); err == nil {
		return pr, nil
	}
	return s.CreateProject(abs, "")
}

// LookupProject finds a project by ID or path without registering anything.
// For a folder that is not a project yet it returns an unsaved project with an
// empty ID, which matches no library papers or documents.
func (s *Store) LookupProject(ref string) (*model.Project, error) {
	ref = strings.TrimSpace(ref)
	pr, err := s.GetProject(ref)
	if errors.Is(err, ErrNotFound) {
		pr, err = s.GetProjectByPath(ref)
	}
	if !errors.Is(err, ErrNotFound) {
		return pr, err
	}
	abs, err := projectDir(ref)
	if err != nil {
		return nil, err
	}
	return &model.Project{Name: filepath.Base(abs), Path: abs}, nil
}

// RegisterProject saves a project returned unsaved by LookupProject. Call it
// just before writing; projects that are already saved are returned unchanged.
func (s *Store) RegisterProject(pr *model.Project) (*model.Project, error) {
	if pr.ID != "" {
		return pr, nil
	}
	return s.EnsureProject(pr.Path)
}

// CanonicalProjectPath exposes path normalisation for callers.
func CanonicalProjectPath(path string) string { return canonicalPath(path) }

func scanProject(sc interface{ Scan(...any) error }) (*model.Project, error) {
	var pr model.Project
	var created, updated int64
	if err := sc.Scan(&pr.ID, &pr.Name, &pr.Path, &pr.RepoURL, &pr.DefaultModel, &created, &updated); err != nil {
		return nil, err
	}
	pr.CreatedAt = fromMS(created)
	pr.UpdatedAt = fromMS(updated)
	return &pr, nil
}

const projectCols = `id, name, path, repo_url, default_model, created_at, updated_at`

func (s *Store) GetProject(id string) (*model.Project, error) {
	row := s.db.QueryRow(`SELECT `+projectCols+` FROM projects WHERE id=?`, id)
	pr, err := scanProject(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return pr, err
}

func (s *Store) GetProjectByPath(path string) (*model.Project, error) {
	row := s.db.QueryRow(`SELECT `+projectCols+` FROM projects WHERE path=?`, canonicalPath(path))
	pr, err := scanProject(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return pr, err
}

func (s *Store) ListProjects() ([]*model.Project, error) {
	rows, err := s.db.Query(`SELECT ` + projectCols + ` FROM projects ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*model.Project{}
	for rows.Next() {
		pr, err := scanProject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, pr)
	}
	return out, rows.Err()
}

func (s *Store) UpdateProject(pr *model.Project) error {
	if pr == nil || pr.ID == "" {
		return errors.New("invalid project")
	}
	pr.UpdatedAt = time.Now()
	res, err := s.db.Exec(`UPDATE projects SET name=?, path=?, repo_url=?, default_model=?, updated_at=? WHERE id=?`,
		pr.Name, pr.Path, pr.RepoURL, pr.DefaultModel, ms(pr.UpdatedAt), pr.ID)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return fmt.Errorf("a project with path %s already exists", pr.Path)
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteProject(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM messages WHERE session_id IN (SELECT id FROM sessions WHERE project_id=?)`,
		`DELETE FROM sessions WHERE project_id=?`,
		`DELETE FROM documents_fts WHERE project_id=?`,
		`DELETE FROM document_versions WHERE document_id IN (SELECT id FROM documents WHERE project_id=?)`,
		`DELETE FROM documents WHERE project_id=?`,
		`DELETE FROM library_fts WHERE project_id=?`,
		`DELETE FROM notes WHERE project_id=?`,
		`DELETE FROM project_papers WHERE project_id=?`,
		`DELETE FROM passages WHERE source_id IN (SELECT id FROM sources WHERE project_id=?)`,
		`DELETE FROM source_files WHERE source_id IN (SELECT id FROM sources WHERE project_id=?)`,
		`DELETE FROM source_revisions WHERE source_id IN (SELECT id FROM sources WHERE project_id=?)`,
		`DELETE FROM sources WHERE project_id=?`,
		`DELETE FROM projects WHERE id=?`,
	} {
		if _, err := tx.Exec(q, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ---- Library ----

func splitTags(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, t := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '\n' }) {
		t = strings.TrimSpace(t)
		if t != "" && !seen[strings.ToLower(t)] {
			seen[strings.ToLower(t)] = true
			out = append(out, t)
		}
	}
	return out
}

func joinTags(tags []string) string {
	return strings.Join(splitTags(strings.Join(tags, ",")), ",")
}

// AddToLibrary saves a paper to a project's library. Empty status/tags on an
// existing item keep the previous values.
func (s *Store) AddToLibrary(projectID, paperID, status, tags string) error {
	if projectID == "" || paperID == "" {
		return errors.New("project_id and paper_id are required")
	}
	status = strings.TrimSpace(status)
	tags = joinTags(splitTags(tags))
	now := time.Now().UnixMilli()
	var existingStatus, existingTags string
	err := s.db.QueryRow(`SELECT status, tags FROM project_papers WHERE project_id=? AND paper_id=?`, projectID, paperID).Scan(&existingStatus, &existingTags)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if status == "" {
			status = "inbox"
		}
		_, err = s.db.Exec(`INSERT INTO project_papers(project_id, paper_id, status, tags, added_at) VALUES(?,?,?,?,?)`,
			projectID, paperID, status, tags, now)
	case err != nil:
		return err
	default:
		if status == "" {
			status = existingStatus
		}
		if tags == "" {
			tags = existingTags
		}
		_, err = s.db.Exec(`UPDATE project_papers SET status=?, tags=? WHERE project_id=? AND paper_id=?`, status, tags, projectID, paperID)
	}
	if err != nil {
		return err
	}
	_ = s.reindexLibraryItem(projectID, paperID)
	return nil
}

func (s *Store) UpdateLibraryItem(projectID, paperID, status, tags string) error {
	if status == "" && tags == "" {
		return nil
	}
	var existingStatus, existingTags string
	err := s.db.QueryRow(`SELECT status, tags FROM project_papers WHERE project_id=? AND paper_id=?`, projectID, paperID).Scan(&existingStatus, &existingTags)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if status == "" {
		status = existingStatus
	}
	if tags == "" {
		tags = existingTags
	} else {
		tags = joinTags(splitTags(tags))
	}
	_, err = s.db.Exec(`UPDATE project_papers SET status=?, tags=? WHERE project_id=? AND paper_id=?`, status, tags, projectID, paperID)
	if err == nil {
		_ = s.reindexLibraryItem(projectID, paperID)
	}
	return err
}

// SetLibraryItem overwrites status and tags exactly (used by the UI editor).
func (s *Store) SetLibraryItem(projectID, paperID, status, tags string) error {
	if strings.TrimSpace(status) == "" {
		status = "inbox"
	}
	res, err := s.db.Exec(`UPDATE project_papers SET status=?, tags=? WHERE project_id=? AND paper_id=?`,
		status, joinTags(splitTags(tags)), projectID, paperID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	_ = s.reindexLibraryItem(projectID, paperID)
	return nil
}

func (s *Store) RemoveFromLibrary(projectID, paperID string) error {
	if _, err := s.db.Exec(`DELETE FROM project_papers WHERE project_id=? AND paper_id=?`, projectID, paperID); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM notes WHERE project_id=? AND paper_id=?`, projectID, paperID); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM library_fts WHERE project_id=? AND paper_id=?`, projectID, paperID)
	return err
}

func (s *Store) ListLibrary(projectID string) ([]*model.LibraryItem, error) {
	rows, err := s.db.Query(`SELECT p.data, pp.status, pp.tags, pp.added_at
		FROM project_papers pp JOIN papers p ON p.id = pp.paper_id
		WHERE pp.project_id=? ORDER BY pp.added_at DESC`, projectID)
	if err != nil {
		return nil, err
	}
	items := []*model.LibraryItem{}
	for rows.Next() {
		var raw, status, tags string
		var added int64
		if err := rows.Scan(&raw, &status, &tags, &added); err != nil {
			rows.Close()
			return nil, err
		}
		var p model.Paper
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			continue
		}
		items = append(items, &model.LibraryItem{Paper: &p, Status: status, Tags: splitTags(tags), AddedAt: fromMS(added)})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	// Close the result set before issuing follow-up queries: the store uses a
	// single SQLite connection, so nested queries while rows are open would block.
	rows.Close()
	notes, err := s.projectNotes(projectID)
	if err != nil {
		return nil, err
	}
	for _, it := range items {
		it.Notes = notes[it.Paper.ID]
	}
	return items, nil
}

func (s *Store) GetLibraryItem(projectID, paperID string) (*model.LibraryItem, error) {
	var raw, status, tags string
	var added int64
	err := s.db.QueryRow(`SELECT p.data, pp.status, pp.tags, pp.added_at
		FROM project_papers pp JOIN papers p ON p.id = pp.paper_id
		WHERE pp.project_id=? AND pp.paper_id=?`, projectID, paperID).Scan(&raw, &status, &tags, &added)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var p model.Paper
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return nil, err
	}
	it := &model.LibraryItem{Paper: &p, Status: status, Tags: splitTags(tags), AddedAt: fromMS(added)}
	it.Notes, _ = s.ListNotes(projectID, p.ID)
	return it, nil
}

func (s *Store) AddNote(projectID, paperID, body string) (*model.Note, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		return nil, errors.New("note body is required")
	}
	now := time.Now()
	res, err := s.db.Exec(`INSERT INTO notes(project_id, paper_id, body, created_at) VALUES(?,?,?,?)`,
		projectID, paperID, body, ms(now))
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	_ = s.reindexLibraryItem(projectID, paperID)
	return &model.Note{ID: id, ProjectID: projectID, PaperID: paperID, Body: body, CreatedAt: now}, nil
}

func (s *Store) ListNotes(projectID, paperID string) ([]model.Note, error) {
	rows, err := s.db.Query(`SELECT id, body, created_at FROM notes WHERE project_id=? AND paper_id=? ORDER BY id ASC`, projectID, paperID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Note
	for rows.Next() {
		var n model.Note
		var created int64
		if err := rows.Scan(&n.ID, &n.Body, &created); err != nil {
			return nil, err
		}
		n.ProjectID = projectID
		n.PaperID = paperID
		n.CreatedAt = fromMS(created)
		out = append(out, n)
	}
	return out, rows.Err()
}

// projectNotes loads every note of a project in one query, grouped by paper.
func (s *Store) projectNotes(projectID string) (map[string][]model.Note, error) {
	rows, err := s.db.Query(`SELECT id, paper_id, body, created_at FROM notes WHERE project_id=? ORDER BY id ASC`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]model.Note{}
	for rows.Next() {
		n := model.Note{ProjectID: projectID}
		var created int64
		if err := rows.Scan(&n.ID, &n.PaperID, &n.Body, &created); err != nil {
			return nil, err
		}
		n.CreatedAt = fromMS(created)
		out[n.PaperID] = append(out[n.PaperID], n)
	}
	return out, rows.Err()
}

// ---- Sessions ----

func (s *Store) CreateSession(sess *model.Session) error {
	if sess.ID == "" {
		sess.ID = newID("ses_")
	}
	now := time.Now()
	if sess.CreatedAt.IsZero() {
		sess.CreatedAt = now
	}
	sess.UpdatedAt = now
	_, err := s.db.Exec(`INSERT INTO sessions(id, project_id, title, model, summary, summary_upto, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?)`,
		sess.ID, sess.ProjectID, sess.Title, sess.Model, sess.Summary, sess.SummaryUpto, ms(sess.CreatedAt), ms(sess.UpdatedAt))
	return err
}

func scanSession(sc interface{ Scan(...any) error }) (*model.Session, error) {
	var se model.Session
	var created, updated int64
	if err := sc.Scan(&se.ID, &se.ProjectID, &se.Title, &se.Model, &se.Summary, &se.SummaryUpto, &created, &updated); err != nil {
		return nil, err
	}
	se.CreatedAt = fromMS(created)
	se.UpdatedAt = fromMS(updated)
	return &se, nil
}

const sessionCols = `id, project_id, title, model, summary, summary_upto, created_at, updated_at`

func (s *Store) GetSession(id string) (*model.Session, error) {
	row := s.db.QueryRow(`SELECT `+sessionCols+` FROM sessions WHERE id=?`, id)
	se, err := scanSession(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return se, err
}

func (s *Store) ListSessions(projectID string) ([]*model.Session, error) {
	rows, err := s.db.Query(`SELECT `+sessionCols+` FROM sessions WHERE project_id=? ORDER BY updated_at DESC`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*model.Session{}
	for rows.Next() {
		se, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, se)
	}
	return out, rows.Err()
}

func (s *Store) UpdateSession(se *model.Session) error {
	if se == nil || se.ID == "" {
		return errors.New("invalid session")
	}
	se.UpdatedAt = time.Now()
	res, err := s.db.Exec(`UPDATE sessions SET title=?, model=?, summary=?, summary_upto=?, updated_at=? WHERE id=?`,
		se.Title, se.Model, se.Summary, se.SummaryUpto, ms(se.UpdatedAt), se.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) TouchSession(id string) error {
	_, err := s.db.Exec(`UPDATE sessions SET updated_at=? WHERE id=?`, time.Now().UnixMilli(), id)
	return err
}

func (s *Store) DeleteSession(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{`DELETE FROM messages WHERE session_id=?`, `DELETE FROM sessions WHERE id=?`} {
		if _, err := tx.Exec(q, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ---- Messages ----

func (s *Store) AddMessage(m *model.Message) error {
	if m == nil || m.SessionID == "" {
		return errors.New("message requires session_id")
	}
	if m.CreatedAt.IsZero() {
		m.CreatedAt = time.Now()
	}
	var tc, usage string
	if len(m.ToolCalls) > 0 {
		b, _ := json.Marshal(m.ToolCalls)
		tc = string(b)
	}
	if m.Usage != nil {
		b, _ := json.Marshal(m.Usage)
		usage = string(b)
	}
	res, err := s.db.Exec(`INSERT INTO messages(session_id, role, content, reasoning, tool_calls, tool_call_id, name, usage, created_at)
		VALUES(?,?,?,?,?,?,?,?,?)`,
		m.SessionID, m.Role, m.Content, m.Reasoning, tc, m.ToolCallID, m.Name, usage, ms(m.CreatedAt))
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	m.ID = id
	return nil
}

func (s *Store) ListMessages(sessionID string, afterID int64) ([]*model.Message, error) {
	rows, err := s.db.Query(`SELECT id, session_id, role, content, reasoning, tool_calls, tool_call_id, name, usage, created_at
		FROM messages WHERE session_id=? AND id>? ORDER BY id ASC`, sessionID, afterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*model.Message{}
	for rows.Next() {
		var m model.Message
		var tc, usage string
		var created int64
		if err := rows.Scan(&m.ID, &m.SessionID, &m.Role, &m.Content, &m.Reasoning, &tc, &m.ToolCallID, &m.Name, &usage, &created); err != nil {
			return nil, err
		}
		m.CreatedAt = fromMS(created)
		if tc != "" {
			_ = json.Unmarshal([]byte(tc), &m.ToolCalls)
		}
		if usage != "" {
			var u model.Usage
			if json.Unmarshal([]byte(usage), &u) == nil {
				m.Usage = &u
			}
		}
		out = append(out, &m)
	}
	return out, rows.Err()
}

// ---- Documents ----

func slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		case r == ' ' || r == '-' || r == '_' || r == '.' || r == '/' || r == ':':
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 70 {
		out = strings.Trim(out[:70], "-")
	}
	if out == "" {
		out = "document"
	}
	return out
}

// ParseDocKind maps a free-form kind name or alias to one of the supported
// document kinds. ok is false for unrecognised names.
func ParseDocKind(kind string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "research_paper", "paper", "research":
		return model.DocKindPaper, true
	case "design_doc", "design", "engineering_doc", "engineering_design", "architecture", "spec":
		return model.DocKindDesign, true
	case "plan", "implementation_plan", "roadmap", "project_plan":
		return model.DocKindPlan, true
	case "literature_review", "review", "survey":
		return model.DocKindReview, true
	case "memo", "note", "notes":
		return model.DocKindMemo, true
	default:
		return "", false
	}
}

// NormalizeDocKind maps free-form kinds onto the supported document kinds,
// defaulting empty or unrecognised values to memo.
func NormalizeDocKind(kind string) string {
	if k, ok := ParseDocKind(kind); ok {
		return k
	}
	return model.DocKindMemo
}

func normalizeFilename(name, title, fallbackID string) string {
	name = strings.TrimSpace(name)
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.TrimSuffix(name, ".md")
	if name == "" || name == "." || name == "/" {
		name = slugify(title)
	} else {
		name = slugify(name)
	}
	return name + ".md"
}

func (s *Store) uniqueFilename(projectID, base, excludeID string) string {
	stem := strings.TrimSuffix(base, ".md")
	candidate := base
	for i := 2; i < 1000; i++ {
		var other string
		err := s.db.QueryRow(`SELECT id FROM documents WHERE project_id=? AND filename=? AND id<>?`, projectID, candidate, excludeID).Scan(&other)
		if errors.Is(err, sql.ErrNoRows) {
			return candidate
		}
		candidate = fmt.Sprintf("%s-%d.md", stem, i)
	}
	return fmt.Sprintf("%s-%s.md", stem, newID(""))
}

// SaveDocument creates or updates a document. On create doc.ID is assigned. An
// update that changes the title, kind or content keeps the previous state as a
// version (see ListDocumentVersions).
func (s *Store) SaveDocument(doc *model.Document) error {
	if doc == nil {
		return errors.New("nil document")
	}
	now := time.Now()
	doc.Kind = NormalizeDocKind(doc.Kind)
	doc.Title = strings.TrimSpace(doc.Title)
	if doc.Title == "" {
		doc.Title = "Untitled document"
	}
	if doc.ID == "" {
		doc.ID = newID("doc_")
		doc.CreatedAt = now
		doc.UpdatedAt = now
		doc.Filename = s.uniqueFilename(doc.ProjectID, normalizeFilename(doc.Filename, doc.Title, doc.ID), doc.ID)
		_, err := s.db.Exec(`INSERT INTO documents(id, project_id, session_id, title, kind, filename, content, created_at, updated_at)
			VALUES(?,?,?,?,?,?,?,?,?)`,
			doc.ID, doc.ProjectID, doc.SessionID, doc.Title, doc.Kind, doc.Filename, doc.Content, ms(doc.CreatedAt), ms(doc.UpdatedAt))
		if err == nil {
			_ = s.reindexDocument(doc.ID)
		}
		return err
	}
	existing, err := s.GetDocument(doc.ID)
	if err != nil {
		return err
	}
	doc.CreatedAt = existing.CreatedAt
	doc.UpdatedAt = now
	if doc.ProjectID == "" {
		doc.ProjectID = existing.ProjectID
	}
	if doc.SessionID == "" {
		doc.SessionID = existing.SessionID
	}
	if strings.TrimSpace(doc.Filename) == "" {
		doc.Filename = existing.Filename
	} else {
		doc.Filename = s.uniqueFilename(doc.ProjectID, normalizeFilename(doc.Filename, doc.Title, doc.ID), doc.ID)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Archive the row as it is now rather than the copy read above, so that a
	// concurrent save from another process still ends up in the history.
	if _, err := tx.Exec(`INSERT INTO document_versions(document_id, version, session_id, title, kind, content, saved_at)
		SELECT id, (SELECT COALESCE(MAX(version), 0) + 1 FROM document_versions WHERE document_id=d.id),
			session_id, title, kind, content, updated_at
		FROM documents d WHERE id=? AND (title<>? OR kind<>? OR content<>?)`,
		doc.ID, doc.Title, doc.Kind, doc.Content); err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE documents SET title=?, kind=?, filename=?, content=?, session_id=?, updated_at=? WHERE id=?`,
		doc.Title, doc.Kind, doc.Filename, doc.Content, doc.SessionID, ms(doc.UpdatedAt), doc.ID)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	_ = s.reindexDocument(doc.ID)
	return nil
}

// ListDocumentVersions returns a document's earlier versions, newest first,
// without their content.
func (s *Store) ListDocumentVersions(docID string) ([]*model.DocumentVersion, error) {
	rows, err := s.db.Query(`SELECT version, session_id, title, kind, LENGTH(CAST(content AS BLOB)), saved_at
		FROM document_versions WHERE document_id=? ORDER BY version DESC`, docID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*model.DocumentVersion{}
	for rows.Next() {
		v := &model.DocumentVersion{DocumentID: docID}
		var saved int64
		if err := rows.Scan(&v.Version, &v.SessionID, &v.Title, &v.Kind, &v.Bytes, &saved); err != nil {
			return nil, err
		}
		v.SavedAt = fromMS(saved)
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) GetDocumentVersion(docID string, version int) (*model.DocumentVersion, error) {
	v := &model.DocumentVersion{DocumentID: docID, Version: version}
	var saved int64
	err := s.db.QueryRow(`SELECT session_id, title, kind, content, saved_at FROM document_versions WHERE document_id=? AND version=?`,
		docID, version).Scan(&v.SessionID, &v.Title, &v.Kind, &v.Content, &saved)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	v.Bytes = len(v.Content)
	v.SavedAt = fromMS(saved)
	return v, nil
}

// RestoreDocumentVersion makes an earlier version current again. The state it
// replaces becomes a version itself, so a restore can be undone. The export
// file name is left alone.
func (s *Store) RestoreDocumentVersion(docID string, version int) (*model.Document, error) {
	v, err := s.GetDocumentVersion(docID, version)
	if err != nil {
		return nil, err
	}
	doc, err := s.GetDocument(docID)
	if err != nil {
		return nil, err
	}
	doc.Title, doc.Kind, doc.Content = v.Title, v.Kind, v.Content
	if err := s.SaveDocument(doc); err != nil {
		return nil, err
	}
	return doc, nil
}

func scanDocument(sc interface{ Scan(...any) error }, withContent bool) (*model.Document, error) {
	var d model.Document
	var created, updated int64
	if err := sc.Scan(&d.ID, &d.ProjectID, &d.SessionID, &d.Title, &d.Kind, &d.Filename, &d.Content, &created, &updated); err != nil {
		return nil, err
	}
	d.CreatedAt = fromMS(created)
	d.UpdatedAt = fromMS(updated)
	return &d, nil
}

func (s *Store) GetDocument(id string) (*model.Document, error) {
	row := s.db.QueryRow(`SELECT id, project_id, session_id, title, kind, filename, content, created_at, updated_at FROM documents WHERE id=?`, id)
	d, err := scanDocument(row, true)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return d, err
}

func (s *Store) ListDocuments(projectID string) ([]*model.DocumentSummary, error) {
	rows, err := s.db.Query(`SELECT id, project_id, session_id, title, kind, filename, LENGTH(CAST(content AS BLOB)), created_at, updated_at
		FROM documents WHERE project_id=? ORDER BY updated_at DESC`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*model.DocumentSummary{}
	for rows.Next() {
		var d model.DocumentSummary
		var created, updated int64
		if err := rows.Scan(&d.ID, &d.ProjectID, &d.SessionID, &d.Title, &d.Kind, &d.Filename, &d.Bytes, &created, &updated); err != nil {
			return nil, err
		}
		d.CreatedAt = fromMS(created)
		d.UpdatedAt = fromMS(updated)
		out = append(out, &d)
	}
	return out, rows.Err()
}

func (s *Store) DeleteDocument(id string) error {
	if _, err := s.db.Exec(`DELETE FROM documents WHERE id=?`, id); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM document_versions WHERE document_id=?`, id); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM documents_fts WHERE document_id=?`, id)
	return err
}

// ---- Full-text search (SQLite FTS5) ----

var ftsStopwords = map[string]bool{
	"a": true, "an": true, "the": true, "of": true, "for": true, "and": true, "or": true,
	"to": true, "in": true, "on": true, "with": true, "via": true, "using": true, "based": true,
	"toward": true, "towards": true, "from": true, "by": true, "is": true, "are": true, "be": true,
	"as": true, "at": true, "into": true, "over": true, "under": true, "about": true, "how": true,
	"what": true, "why": true, "when": true, "where": true, "which": true, "who": true, "whom": true,
	"whose": true, "that": true, "this": true, "these": true, "those": true, "it": true, "its": true,
	"we": true, "you": true, "your": true, "our": true, "they": true, "their": true, "them": true,
	"there": true, "here": true, "than": true, "then": true, "so": true, "if": true, "but": true,
	"not": true, "no": true, "do": true, "does": true, "did": true, "done": true, "have": true,
	"has": true, "had": true, "been": true, "being": true, "was": true, "were": true, "will": true,
	"would": true, "could": true, "should": true, "can": true, "may": true, "might": true, "must": true,
	"also": true, "more": true, "most": true, "some": true, "any": true, "all": true, "each": true,
	"please": true, "need": true, "needs": true, "want": true, "make": true, "made": true, "use": true,
	"used": true, "help": true, "find": true, "show": true, "give": true, "tell": true, "write": true,
	"draft": true, "create": true, "look": true, "know": true, "think": true, "explain": true,
	"summarize": true, "summary": true, "compare": true, "list": true, "within": true,
	"without": true, "between": true, "among": true, "across": true, "during": true, "before": true,
	"after": true, "above": true, "below": true, "again": true, "further": true, "once": true,
}

// HasSearchTerms reports whether a query contains at least one token the
// full-text indexes can match (two or more letters/digits, not a stopword).
func HasSearchTerms(query string) bool { return len(ftsTokens(query)) > 0 }

// ftsTokens lowercases a query into indexable tokens, dropping stopwords.
func ftsTokens(q string) []string {
	var out []string
	seen := map[string]bool{}
	for _, f := range strings.FieldsFunc(strings.ToLower(q), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r >= 0x80 && unicode.IsLetter(r))
	}) {
		if len(f) < 2 || ftsStopwords[f] || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return out
}

// ftsExpr builds a safe FTS5 MATCH expression from tokens (tokens contain only
// letters and digits, so quoting prevents syntax errors). Terms of three or
// more characters use prefix matching; shorter ones are matched exactly.
func ftsExpr(tokens []string, op string) string {
	parts := make([]string, len(tokens))
	for i, t := range tokens {
		if len([]rune(t)) >= 3 {
			parts[i] = `"` + t + `"*`
		} else {
			parts[i] = `"` + t + `"`
		}
	}
	return strings.Join(parts, " "+op+" ")
}

// reindexLibraryItem refreshes one row of the library FTS index. It is a no-op
// (deleting the row) when the paper is not in the project's library.
func (s *Store) reindexLibraryItem(projectID, paperID string) error {
	var raw, tags, fulltext string
	err := s.db.QueryRow(`SELECT p.data, pp.tags,
		COALESCE((SELECT f.text FROM paper_fulltext f WHERE f.paper_id = pp.paper_id), '')
		FROM project_papers pp JOIN papers p ON p.id = pp.paper_id
		WHERE pp.project_id=? AND pp.paper_id=?`, projectID, paperID).Scan(&raw, &tags, &fulltext)
	if errors.Is(err, sql.ErrNoRows) {
		_, derr := s.db.Exec(`DELETE FROM library_fts WHERE project_id=? AND paper_id=?`, projectID, paperID)
		return derr
	}
	if err != nil {
		return err
	}
	var p model.Paper
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return nil
	}
	notes, _ := s.ListNotes(projectID, paperID)
	var nb strings.Builder
	for _, n := range notes {
		nb.WriteString(n.Body)
		nb.WriteString("\n")
	}
	if _, err := s.db.Exec(`DELETE FROM library_fts WHERE project_id=? AND paper_id=?`, projectID, paperID); err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO library_fts(paper_id, project_id, title, abstract, tldr, notes, tags, fulltext) VALUES(?,?,?,?,?,?,?,?)`,
		paperID, projectID, p.Title, p.Abstract, p.TLDR, nb.String(), strings.ReplaceAll(tags, ",", " "), fulltext)
	return err
}

func (s *Store) reindexDocument(docID string) error {
	var projectID, title, kind, filename, content string
	err := s.db.QueryRow(`SELECT project_id, title, kind, filename, content FROM documents WHERE id=?`, docID).Scan(&projectID, &title, &kind, &filename, &content)
	if errors.Is(err, sql.ErrNoRows) {
		_, derr := s.db.Exec(`DELETE FROM documents_fts WHERE document_id=?`, docID)
		return derr
	}
	if err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM documents_fts WHERE document_id=?`, docID); err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO documents_fts(document_id, project_id, title, kind, filename, content) VALUES(?,?,?,?,?,?)`,
		docID, projectID, title, kind, filename, content)
	return err
}

// syncFTSIndexes backfills the FTS tables for databases created before the
// index existed (or after an interrupted write).
func (s *Store) syncFTSIndexes() {
	count := func(q string) int {
		var n int
		_ = s.db.QueryRow(q).Scan(&n)
		return n
	}
	if count(`SELECT COUNT(*) FROM project_papers`) != count(`SELECT COUNT(*) FROM library_fts`) {
		s.rebuildLibraryFTS()
	}
	if count(`SELECT COUNT(*) FROM documents`) != count(`SELECT COUNT(*) FROM documents_fts`) {
		s.rebuildDocumentsFTS()
	}
}

func (s *Store) rebuildLibraryFTS() {
	_, _ = s.db.Exec(`DELETE FROM library_fts`)
	type pair struct{ projectID, paperID string }
	var pairs []pair
	rows, err := s.db.Query(`SELECT project_id, paper_id FROM project_papers`)
	if err == nil {
		for rows.Next() {
			var x pair
			if rows.Scan(&x.projectID, &x.paperID) == nil {
				pairs = append(pairs, x)
			}
		}
		rows.Close()
	}
	for _, x := range pairs {
		_ = s.reindexLibraryItem(x.projectID, x.paperID)
	}
}

func (s *Store) rebuildDocumentsFTS() {
	_, _ = s.db.Exec(`DELETE FROM documents_fts`)
	var ids []string
	rows, err := s.db.Query(`SELECT id FROM documents`)
	if err == nil {
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
	}
	for _, id := range ids {
		_ = s.reindexDocument(id)
	}
}

// SearchLibrary runs a full-text search over a project's saved papers,
// abstracts, TLDRs, tags and notes. Documents matching all significant terms
// come first; remaining any-term matches (ranked by SQLite bm25) fill the rest
// of the limit. Results come back with notes attached.
func (s *Store) SearchLibrary(projectID, query string, limit int) ([]*model.LibraryItem, error) {
	tokens := ftsTokens(query)
	if len(tokens) == 0 {
		return []*model.LibraryItem{}, nil
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > 100 {
		limit = 100
	}
	ids, err := s.ftsIDs(`SELECT paper_id FROM library_fts WHERE library_fts MATCH ? AND project_id=? ORDER BY bm25(library_fts) LIMIT ?`, projectID, tokens, limit)
	if err != nil {
		return nil, err
	}
	items := make([]*model.LibraryItem, 0, len(ids))
	for _, id := range ids {
		it, ierr := s.GetLibraryItem(projectID, id)
		if ierr == nil {
			it.Snippet = s.fulltextSnippet(projectID, id, tokens)
			items = append(items, it)
		}
	}
	return items, nil
}

// fulltextSnippet returns a highlighted excerpt from a paper's indexed full
// text when the search matched that column, or "" otherwise.
func (s *Store) fulltextSnippet(projectID, paperID string, tokens []string) string {
	var snip string
	err := s.db.QueryRow(`SELECT snippet(library_fts, 7, '', '', '…', 24) FROM library_fts
		WHERE library_fts MATCH ? AND project_id=? AND paper_id=? LIMIT 1`,
		ftsExpr(tokens, "OR"), projectID, paperID).Scan(&snip)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(snip)
}

func (s *Store) ftsIDs(q, projectID string, tokens []string, limit int) ([]string, error) {
	run := func(op string) ([]string, error) {
		rows, err := s.db.Query(q, ftsExpr(tokens, op), projectID, limit)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return nil, err
			}
			ids = append(ids, id)
		}
		return ids, rows.Err()
	}
	ids, err := run("AND")
	if err != nil {
		return nil, err
	}
	if len(tokens) < 2 || len(ids) >= limit {
		return ids, nil
	}
	// Add any-term matches after the all-term matches. AND alone can return a
	// single document that happens to mention every term while other strongly
	// matching documents exist; OR alone can rank narrow single-term hits ahead
	// of richer matches.
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		seen[id] = true
	}
	any, err := run("OR")
	if err != nil {
		return nil, err
	}
	for _, id := range any {
		if seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
		if len(ids) >= limit {
			break
		}
	}
	return ids, nil
}

// SearchDocuments runs a full-text search over a project's documents (title,
// kind, filename and content). All-term matches come first, then any-term
// matches ranked by bm25. Each result includes a short highlighted snippet
// around the best match.
func (s *Store) SearchDocuments(projectID, query string, limit int) ([]*model.DocumentSummary, error) {
	tokens := ftsTokens(query)
	if len(tokens) == 0 {
		return []*model.DocumentSummary{}, nil
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	type hit struct{ id, snippet string }
	run := func(op string) ([]hit, error) {
		rows, err := s.db.Query(`SELECT document_id, snippet(documents_fts, -1, '[', ']', '…', 24)
			FROM documents_fts WHERE documents_fts MATCH ? AND project_id=? ORDER BY bm25(documents_fts) LIMIT ?`,
			ftsExpr(tokens, op), projectID, limit)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []hit
		for rows.Next() {
			var h hit
			if err := rows.Scan(&h.id, &h.snippet); err != nil {
				return nil, err
			}
			out = append(out, h)
		}
		return out, rows.Err()
	}
	hits, err := run("AND")
	if err != nil {
		return nil, err
	}
	if len(tokens) > 1 && len(hits) < limit {
		seen := make(map[string]bool, len(hits))
		for _, h := range hits {
			seen[h.id] = true
		}
		any, aerr := run("OR")
		if aerr != nil {
			return nil, aerr
		}
		for _, h := range any {
			if seen[h.id] {
				continue
			}
			seen[h.id] = true
			hits = append(hits, h)
			if len(hits) >= limit {
				break
			}
		}
	}
	out := make([]*model.DocumentSummary, 0, len(hits))
	for _, h := range hits {
		var d model.DocumentSummary
		var created, updated int64
		err := s.db.QueryRow(`SELECT id, project_id, session_id, title, kind, filename, LENGTH(CAST(content AS BLOB)), created_at, updated_at
			FROM documents WHERE id=?`, h.id).Scan(&d.ID, &d.ProjectID, &d.SessionID, &d.Title, &d.Kind, &d.Filename, &d.Bytes, &created, &updated)
		if err != nil {
			continue
		}
		d.CreatedAt = fromMS(created)
		d.UpdatedAt = fromMS(updated)
		d.Snippet = h.snippet
		out = append(out, &d)
	}
	return out, nil
}
