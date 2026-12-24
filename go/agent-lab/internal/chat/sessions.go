package chat

import (
	"context"
	"database/sql"
	"errors"

	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
)

// Sessions 管理会话列表、标题以及整段会话的删除。
type Sessions struct{ DB *sql.DB }

type Session struct {
	ID      string
	Title   string
	LastSeq int64
	Updated string
}

func (s Sessions) Migrate(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS chat_sessions (
        session_id VARBINARY(191) NOT NULL PRIMARY KEY,
        title VARCHAR(80) NOT NULL,
        updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
        KEY by_updated_at(updated_at)
    ) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`)
	return err
}

// Touch 在轮次提交后执行。已存在的标题保持不变。
func (s Sessions) Touch(ctx context.Context, id, title string) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO chat_sessions(session_id,title) VALUES (?,?)
        ON DUPLICATE KEY UPDATE updated_at=CURRENT_TIMESTAMP(6)`, id, title)
	return err
}

// Delete 与追加消息和保存摘要锁定同一行，避免删除确认后新增的消息。
func (s Sessions) Delete(ctx context.Context, id string, expectedSeq int64) error {
	if id == "" || expectedSeq <= 0 {
		return cm.ErrConflict
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var last int64
	err = tx.QueryRowContext(ctx, "SELECT last_seq FROM cm_sessions WHERE session_id=? FOR UPDATE", id).Scan(&last)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && last != expectedSeq) {
		return cm.ErrConflict
	}
	if err != nil {
		return err
	}
	for _, table := range []string{"cm_summaries", "cm_messages", "cm_turns", "chat_sessions", "cm_sessions"} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE session_id=?", id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// 早期的会话可能只有 cm_* 数据，此时用第一条用户消息作为标题。
const selectSession = `SELECT c.session_id,c.last_seq,
    COALESCE(s.title,LEFT(JSON_UNQUOTE(JSON_EXTRACT(m.payload,'$.content')),80),'未命名会话'),
    COALESCE(DATE_FORMAT(s.updated_at,'%Y-%m-%d %H:%i'),'-')
    FROM cm_sessions c
    LEFT JOIN chat_sessions s ON s.session_id=c.session_id
    LEFT JOIN cm_messages m ON s.session_id IS NULL AND m.session_id=c.session_id AND m.seq=1
    WHERE c.last_seq>0`

func scanSession(row interface{ Scan(...any) error }) (Session, error) {
	var session Session
	err := row.Scan(&session.ID, &session.LastSeq, &session.Title, &session.Updated)
	session.Title = singleLine(session.Title, 20)
	return session, err
}

func (s Sessions) Find(ctx context.Context, id string) (Session, error) {
	item, err := scanSession(s.DB.QueryRowContext(ctx, selectSession+" AND c.session_id=?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return Session{ID: id}, nil
	}
	return item, err
}

func (s Sessions) List(ctx context.Context) ([]Session, error) {
	rows, err := s.DB.QueryContext(ctx, selectSession+" ORDER BY s.updated_at DESC,c.session_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sessions []Session
	for rows.Next() {
		item, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, item)
	}
	return sessions, rows.Err()
}
