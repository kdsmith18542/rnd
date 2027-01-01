package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kdsmith18542/rnd/internal/model"
)

// passages_fts indexes the passages table through triggers, so the text is
// stored once. Everything except sources and source_revisions can be rebuilt
// from the files.
const sourcesSchema = `
CREATE TABLE IF NOT EXISTS sources (
	id TEXT PRIMARY KEY,
	project_id TEXT NOT NULL,
	kind TEXT NOT NULL,
	title TEXT NOT NULL,
	location TEXT NOT NULL,
	include TEXT NOT NULL DEFAULT '',
	exclude TEXT NOT NULL DEFAULT '',
	ai_access INTEGER NOT NULL DEFAULT 0,
	keep_history INTEGER NOT NULL DEFAULT 0,
	status TEXT NOT NULL DEFAULT 'ok',
	status_detail TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	checked_at INTEGER NOT NULL DEFAULT 0,
	UNIQUE (project_id, location)
);
CREATE TABLE IF NOT EXISTS source_files (
	source_id TEXT NOT NULL,
	path TEXT NOT NULL,
	size INTEGER NOT NULL,
	mtime_ns INTEGER NOT NULL,
	hash TEXT NOT NULL DEFAULT '',
	pages INTEGER NOT NULL DEFAULT 0,
	problem TEXT NOT NULL DEFAULT '',
	splitter INTEGER NOT NULL DEFAULT 0,
	indexed_at INTEGER NOT NULL,
	PRIMARY KEY (source_id, path)
);
CREATE TABLE IF NOT EXISTS source_revisions (
	source_id TEXT NOT NULL,
	path TEXT NOT NULL,
	revision INTEGER NOT NULL,
	hash TEXT NOT NULL,
	content TEXT NOT NULL,
	seen_at INTEGER NOT NULL,
	PRIMARY KEY (source_id, path, revision)
);
CREATE TABLE IF NOT EXISTS passages (
	id INTEGER PRIMARY KEY,
	source_id TEXT NOT NULL,
	path TEXT NOT NULL,
	position INTEGER NOT NULL,
	heading TEXT NOT NULL DEFAULT '',
	text TEXT NOT NULL,
	line_start INTEGER NOT NULL DEFAULT 0,
	line_end INTEGER NOT NULL DEFAULT 0,
	page INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_passages_file ON passages(source_id, path, position);
CREATE VIRTUAL TABLE IF NOT EXISTS passages_fts USING fts5(
	path,
	heading,
	text,
	content='passages',
	content_rowid='id',
	tokenize='unicode61 remove_diacritics 2'
);
CREATE TRIGGER IF NOT EXISTS passages_ai AFTER INSERT ON passages BEGIN
	INSERT INTO passages_fts(rowid, path, heading, text) VALUES (new.id, new.path, new.heading, new.text);
END;
CREATE TRIGGER IF NOT EXISTS passages_ad AFTER DELETE ON passages BEGIN
	INSERT INTO passages_fts(passages_fts, rowid, path, heading, text) VALUES ('delete', old.id, old.path, old.heading, old.text);
END;
`

// migrateSources adds columns to databases made before they existed.
func (s *Store) migrateSources() error {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('sources') WHERE name='exclude'`).Scan(&n); err != nil || n > 0 {
		return err
	}
	_, err := s.db.Exec(`ALTER TABLE sources ADD COLUMN exclude TEXT NOT NULL DEFAULT ''`)
	if err != nil && strings.Contains(err.Error(), "duplicate column") {
		return nil // another rnd process added it just now
	}
	return err
}

const sourceColumns = `s.id, s.project_id, s.kind, s.title, s.location, s.include, s.exclude, s.ai_access, s.keep_history,
	s.status, s.status_detail, s.created_at, s.checked_at,
	(SELECT COUNT(*) FROM source_files f WHERE f.source_id=s.id),
	(SELECT COUNT(*) FROM passages p WHERE p.source_id=s.id),
	(SELECT COUNT(*) FROM source_files f WHERE f.source_id=s.id AND f.problem<>'')`

func scanSource(row interface{ Scan(...any) error }) (*model.Source, error) {
	var src model.Source
	var include, exclude string
	var created, checked int64
	err := row.Scan(&src.ID, &src.ProjectID, &src.Kind, &src.Title, &src.Location, &include, &exclude, &src.AIAccess, &src.KeepHistory,
		&src.Status, &src.StatusDetail, &created, &checked, &src.Files, &src.Passages, &src.Problems)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	src.Include, src.Exclude = strings.Split(include, ","), []string{}
	if exclude != "" {
		src.Exclude = strings.Split(exclude, ",")
	}
	src.CreatedAt, src.CheckedAt = fromMS(created), fromMS(checked)
	return &src, nil
}

// AddSource saves a new source and sets its ID.
func (s *Store) AddSource(src *model.Source) error {
	src.ID = newID("src_")
	src.CreatedAt = time.Now()
	src.Status = model.SourceOK
	_, err := s.db.Exec(`INSERT INTO sources(id, project_id, kind, title, location, include, exclude, ai_access, keep_history, status, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`, src.ID, src.ProjectID, src.Kind, src.Title, src.Location,
		strings.Join(src.Include, ","), strings.Join(src.Exclude, ","), src.AIAccess, src.KeepHistory, src.Status, ms(src.CreatedAt))
	return err
}

func (s *Store) GetSource(id string) (*model.Source, error) {
	return scanSource(s.db.QueryRow(`SELECT `+sourceColumns+` FROM sources s WHERE s.id=?`, strings.TrimSpace(id)))
}

// ListSources returns a project's sources, oldest first.
func (s *Store) ListSources(projectID string) ([]*model.Source, error) {
	rows, err := s.db.Query(`SELECT `+sourceColumns+` FROM sources s WHERE s.project_id=? ORDER BY s.created_at, s.id`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*model.Source{}
	for rows.Next() {
		src, err := scanSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, src)
	}
	return out, rows.Err()
}

func (s *Store) updateSource(query string, args ...any) error {
	res, err := s.db.Exec(query, args...)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SetSourceAccess(id string, allowed bool) error {
	return s.updateSource(`UPDATE sources SET ai_access=? WHERE id=?`, allowed, id)
}

// SetSourceExclude replaces the patterns left out. It takes effect at the next refresh.
func (s *Store) SetSourceExclude(id string, patterns []string) error {
	return s.updateSource(`UPDATE sources SET exclude=? WHERE id=?`, strings.Join(patterns, ","), id)
}

func (s *Store) SetSourceHistory(id string, keep bool) error {
	return s.updateSource(`UPDATE sources SET keep_history=? WHERE id=?`, keep, id)
}

// SetSourceStatus records the outcome of a check for changes.
func (s *Store) SetSourceStatus(id, status, detail string) error {
	return s.updateSource(`UPDATE sources SET status=?, status_detail=?, checked_at=? WHERE id=?`, status, detail, time.Now().UnixMilli(), id)
}

var deleteSourceData = []string{
	`DELETE FROM passages WHERE source_id=?`,
	`DELETE FROM source_files WHERE source_id=?`,
	`DELETE FROM source_revisions WHERE source_id=?`,
	`DELETE FROM sources WHERE id=?`,
}

// DeleteSource removes a source with its index and kept history.
func (s *Store) DeleteSource(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range deleteSourceData {
		if _, err := tx.Exec(q, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SourceFiles returns the indexed files of a source, by path.
func (s *Store) SourceFiles(sourceID string) ([]*model.SourceFile, error) {
	rows, err := s.db.Query(`SELECT path, size, mtime_ns, hash, pages, problem, splitter, indexed_at
		FROM source_files WHERE source_id=? ORDER BY path`, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*model.SourceFile{}
	for rows.Next() {
		var f model.SourceFile
		var indexed int64
		if err := rows.Scan(&f.Path, &f.Size, &f.MtimeNS, &f.Hash, &f.Pages, &f.Problem, &f.Splitter, &indexed); err != nil {
			return nil, err
		}
		f.IndexedAt = fromMS(indexed)
		out = append(out, &f)
	}
	return out, rows.Err()
}

// PutSourceFile replaces a file's index entry and passages. A non-nil history
// is kept as a new revision unless it matches the newest one.
func (s *Store) PutSourceFile(sourceID string, f *model.SourceFile, passages []model.Passage, history *string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// The source may have been removed by another process meanwhile.
	var one int
	if err := tx.QueryRow(`SELECT 1 FROM sources WHERE id=?`, sourceID).Scan(&one); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if err := putSourceFileRow(tx, sourceID, f); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM passages WHERE source_id=? AND path=?`, sourceID, f.Path); err != nil {
		return err
	}
	for i, p := range passages {
		if _, err := tx.Exec(`INSERT INTO passages(source_id, path, position, heading, text, line_start, line_end, page) VALUES(?,?,?,?,?,?,?,?)`,
			sourceID, f.Path, i, p.Heading, p.Text, p.LineStart, p.LineEnd, p.Page); err != nil {
			return err
		}
	}
	if history != nil {
		var revision int
		var hash string
		err := tx.QueryRow(`SELECT revision, hash FROM source_revisions WHERE source_id=? AND path=? ORDER BY revision DESC LIMIT 1`, sourceID, f.Path).Scan(&revision, &hash)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if hash != f.Hash {
			if _, err := tx.Exec(`INSERT INTO source_revisions(source_id, path, revision, hash, content, seen_at) VALUES(?,?,?,?,?,?)`,
				sourceID, f.Path, revision+1, f.Hash, *history, ms(f.IndexedAt)); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func putSourceFileRow(tx interface {
	Exec(string, ...any) (sql.Result, error)
}, sourceID string, f *model.SourceFile) error {
	_, err := tx.Exec(`INSERT INTO source_files(source_id, path, size, mtime_ns, hash, pages, problem, splitter, indexed_at) VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(source_id, path) DO UPDATE SET size=excluded.size, mtime_ns=excluded.mtime_ns, hash=excluded.hash,
			pages=excluded.pages, problem=excluded.problem, splitter=excluded.splitter, indexed_at=excluded.indexed_at`,
		sourceID, f.Path, f.Size, f.MtimeNS, f.Hash, f.Pages, f.Problem, f.Splitter, ms(f.IndexedAt))
	return err
}

// TouchSourceFile updates a file whose content turned out to be unchanged.
func (s *Store) TouchSourceFile(sourceID string, f *model.SourceFile) error {
	return s.updateSource(`UPDATE source_files SET size=?, mtime_ns=?, indexed_at=? WHERE source_id=? AND path=?`,
		f.Size, f.MtimeNS, ms(f.IndexedAt), sourceID, f.Path)
}

// RemoveSourceFile drops a deleted file from the index. Its history stays.
func (s *Store) RemoveSourceFile(sourceID, path string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{`DELETE FROM passages WHERE source_id=? AND path=?`, `DELETE FROM source_files WHERE source_id=? AND path=?`} {
		if _, err := tx.Exec(q, sourceID, path); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SourceRevisions lists the kept revisions of a file, newest first, or of
// every file when path is empty.
func (s *Store) SourceRevisions(sourceID, path string) ([]*model.SourceRevision, error) {
	rows, err := s.db.Query(`SELECT path, revision, LENGTH(CAST(content AS BLOB)), seen_at FROM source_revisions
		WHERE source_id=?1 AND (?2='' OR path=?2) ORDER BY path, revision DESC`, sourceID, path)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*model.SourceRevision{}
	for rows.Next() {
		var r model.SourceRevision
		var seen int64
		if err := rows.Scan(&r.Path, &r.Revision, &r.Bytes, &seen); err != nil {
			return nil, err
		}
		r.SeenAt = fromMS(seen)
		out = append(out, &r)
	}
	return out, rows.Err()
}

func (s *Store) GetSourceRevision(sourceID, path string, revision int) (*model.SourceRevision, error) {
	r := model.SourceRevision{Path: path, Revision: revision}
	var seen int64
	err := s.db.QueryRow(`SELECT content, seen_at FROM source_revisions WHERE source_id=? AND path=? AND revision=?`, sourceID, path, revision).Scan(&r.Content, &seen)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	r.Bytes, r.SeenAt = len(r.Content), fromMS(seen)
	return &r, err
}

// maxPassagesPerFile keeps one long file from crowding out the others.
const maxPassagesPerFile = 3

// SearchPassages searches the given sources. Passages with every search word
// come first, then the rest by bm25; headings and file names count for more
// than body text. Results past maxPassagesPerFile only fill leftover places.
func (s *Store) SearchPassages(sourceIDs []string, query string, limit int) ([]*model.PassageHit, error) {
	out := []*model.PassageHit{}
	tokens := ftsTokens(query)
	if len(tokens) == 0 || len(sourceIDs) == 0 {
		return out, nil
	}
	if limit <= 0 {
		limit = 10
	}
	limit = min(limit, 100)
	var overflow []*model.PassageHit
	ids := map[*model.PassageHit]int64{}
	seen := map[int64]bool{}
	perFile := map[string]int{}
	run := func(op string) error {
		args := []any{ftsExpr(tokens, op)}
		for _, id := range sourceIDs {
			args = append(args, id)
		}
		rows, err := s.db.Query(fmt.Sprintf(`SELECT p.id, p.source_id, p.path, p.heading, p.text, p.line_start, p.line_end, p.page
			FROM passages_fts JOIN passages p ON p.id = passages_fts.rowid
			WHERE passages_fts MATCH ? AND p.source_id IN (?%s)
			ORDER BY bm25(passages_fts, 2.0, 4.0, 1.0), p.id`, strings.Repeat(",?", len(sourceIDs)-1)), args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for len(out) < limit && rows.Next() {
			var id int64
			var h model.PassageHit
			if err := rows.Scan(&id, &h.SourceID, &h.Path, &h.Heading, &h.Text, &h.LineStart, &h.LineEnd, &h.Page); err != nil {
				return err
			}
			if seen[id] {
				continue
			}
			seen[id] = true
			ids[&h] = id
			h.Partial = op == "OR" // the "AND" pass has already returned the full matches
			file := h.SourceID + "\x00" + h.Path
			if perFile[file] >= maxPassagesPerFile {
				if len(overflow) < limit {
					overflow = append(overflow, &h)
				}
				continue
			}
			perFile[file]++
			out = append(out, &h)
		}
		return rows.Err()
	}
	if err := run("AND"); err != nil {
		return nil, err
	}
	if len(tokens) > 1 && len(out) < limit {
		if err := run("OR"); err != nil {
			return nil, err
		}
	}
	out = append(out, overflow[:min(len(overflow), limit-len(out))]...)
	for _, h := range out {
		// Asked per result, because within the ranking query it would run for every match.
		if err := s.db.QueryRow(`SELECT snippet(passages_fts, 2, '', '', '…', 56) FROM passages_fts WHERE passages_fts MATCH ? AND rowid=?`,
			ftsExpr(tokens, "OR"), ids[h]).Scan(&h.Preview); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		h.Preview = strings.Join(strings.Fields(h.Preview), " ")
	}
	return out, nil
}
