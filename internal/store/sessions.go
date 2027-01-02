package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/kdsmith18542/rnd/internal/model"
)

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
