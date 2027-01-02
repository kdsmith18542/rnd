package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/kdsmith18542/rnd/internal/model"
)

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
