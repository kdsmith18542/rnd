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
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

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
	uriPath := filepath.ToSlash(abs)
	if runtime.GOOS == "windows" && !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath // file:///C:/... is required for drive-letter paths
	}
	u := &url.URL{Scheme: "file", Path: uriPath, RawQuery: "mode=ro"}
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
