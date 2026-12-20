package contextmanager

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/cloudwego/eino/schema"
	"github.com/go-sql-driver/mysql"
	"strings"
	"time"
)

//go:embed schema.sql
var SchemaSQL string

type MySQLStore struct{ db *sql.DB }

func NewMySQLStore(db *sql.DB) (*MySQLStore, error) {
	if db == nil {
		return nil, fmt.Errorf("database is required")
	}
	return &MySQLStore{db: db}, nil
}
func OpenMySQLStore(ctx context.Context, dsn string) (*MySQLStore, error) {
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil || cfg == nil || cfg.DBName == "" {
		return nil, fmt.Errorf("invalid MYSQL_DSN: specify a database")
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 5 * time.Second
	}
	if cfg.ReadTimeout == 0 {
		cfg.ReadTimeout = 30 * time.Second
	}
	if cfg.WriteTimeout == 0 {
		cfg.WriteTimeout = 30 * time.Second
	}
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return nil, fmt.Errorf("invalid MySQL connection configuration")
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(3 * time.Minute)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("connect MySQL: %w", err)
	}
	return NewMySQLStore(db)
}
func (s *MySQLStore) Close() error { return s.db.Close() }

// Migrate creates missing tables only. It never drops or rewrites existing data.
func (s *MySQLStore) Migrate(ctx context.Context) error {
	for _, stmt := range strings.Split(strings.TrimPrefix(SchemaSQL, "\ufeff"), ";") {
		if strings.TrimSpace(stmt) == "" {
			continue
		}
		if _, err := s.db.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}
func dbError(err error) error {
	var e *mysql.MySQLError
	if errors.As(err, &e) && e.Number == 1062 {
		return fmt.Errorf("%w: duplicate turn or message ID", ErrConflict)
	}
	return err
}
func validKey(v string) bool { return strings.TrimSpace(v) != "" && len([]byte(v)) <= 191 }

// AppendTurn commits a completed turn atomically and assigns session-local Seq.
func (s *MySQLStore) AppendTurn(ctx context.Context, sessionID, turnID string, rs []Record) error {
	if !validKey(sessionID) || !validKey(turnID) || len(rs) == 0 {
		return fmt.Errorf("invalid session/turn ID or empty turn")
	}
	records, err := cloneJSON(rs)
	if err != nil {
		return err
	}
	for i := range records {
		if !validKey(records[i].ID) || records[i].Seq != 0 || (records[i].TurnID != "" && records[i].TurnID != turnID) {
			return ErrInvalidHistory
		}
		records[i].TurnID = turnID
	}
	sizes, err := turnSizes(records)
	if err != nil {
		return err
	}
	if len(sizes) != 1 {
		return fmt.Errorf("AppendTurn requires exactly one completed turn")
	}
	payloads := make([][]byte, len(records))
	for i, r := range records {
		payloads[i], err = json.Marshal(r.Message)
		if err != nil {
			return err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "INSERT INTO cm_sessions(session_id,last_seq) VALUES (?,0) ON DUPLICATE KEY UPDATE session_id=VALUES(session_id)", sessionID); err != nil {
		return err
	}
	var last int64
	if err = tx.QueryRowContext(ctx, "SELECT last_seq FROM cm_sessions WHERE session_id=? FOR UPDATE", sessionID).Scan(&last); err != nil {
		return err
	}
	if last > int64(^uint64(0)>>1)-int64(len(records)) {
		return fmt.Errorf("sequence overflow")
	}
	end := last + int64(len(records))
	if _, err = tx.ExecContext(ctx, "INSERT INTO cm_turns(session_id,turn_id,first_seq,last_seq) VALUES (?,?,?,?)", sessionID, turnID, last+1, end); err != nil {
		return dbError(err)
	}
	for i, r := range records {
		if _, err = tx.ExecContext(ctx, "INSERT INTO cm_messages(session_id,seq,message_id,turn_id,payload) VALUES (?,?,?,?,?)", sessionID, last+int64(i)+1, r.ID, turnID, payloads[i]); err != nil {
			return dbError(err)
		}
	}
	if _, err = tx.ExecContext(ctx, "UPDATE cm_sessions SET last_seq=? WHERE session_id=?", end, sessionID); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *MySQLStore) LastSequence(ctx context.Context, id string) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, "SELECT last_seq FROM cm_sessions WHERE session_id=?", id).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return n, err
}
func (s *MySQLStore) LoadMessages(ctx context.Context, id string, q HistoryQuery) ([]Record, error) {
	if q.AfterSeq < 0 || q.ThroughSeq < q.AfterSeq || q.Limit < 0 {
		return nil, fmt.Errorf("invalid history range")
	}
	query := "SELECT seq,message_id,turn_id,payload FROM cm_messages WHERE session_id=? AND seq>? AND seq<=? ORDER BY seq ASC"
	args := []any{id, q.AfterSeq, q.ThroughSeq}
	if q.Limit > 0 {
		query += " LIMIT ?"
		args = append(args, q.Limit)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Record
	for rows.Next() {
		var r Record
		var payload []byte
		if err := rows.Scan(&r.Seq, &r.ID, &r.TurnID, &payload); err != nil {
			return nil, err
		}
		r.Message = &schema.Message{}
		if err := json.Unmarshal(payload, r.Message); err != nil {
			return nil, err
		}
		result = append(result, r)
	}
	return result, rows.Err()
}
func (s *MySQLStore) LoadSummary(ctx context.Context, id string) (*Summary, error) {
	v := &Summary{}
	err := s.db.QueryRowContext(ctx, "SELECT summary_text,covered_id,covered_seq,revision FROM cm_summaries WHERE session_id=?", id).Scan(&v.Text, &v.CoveredThroughID, &v.CoveredThroughSeq, &v.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return v, err
}

// SaveSummary serializes on the session row, checks revision AND coverage, and
// commits only at an existing completed-turn boundary. No model call holds a DB lock.
func (s *MySQLStore) SaveSummary(ctx context.Context, id string, next Summary, expected int64) error {
	if !validKey(id) || strings.TrimSpace(next.Text) == "" || expected < 0 || next.Revision != expected+1 {
		return fmt.Errorf("invalid summary revision or text")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var last int64
	if err = tx.QueryRowContext(ctx, "SELECT last_seq FROM cm_sessions WHERE session_id=? FOR UPDATE", id).Scan(&last); err != nil {
		return err
	}
	if next.CoveredThroughSeq <= 0 || next.CoveredThroughSeq > last {
		return ErrInvalidCursor
	}
	var revision, covered int64
	err = tx.QueryRowContext(ctx, "SELECT revision,covered_seq FROM cm_summaries WHERE session_id=? FOR UPDATE", id).Scan(&revision, &covered)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if revision != expected || next.CoveredThroughSeq <= covered {
		return ErrConflict
	}
	var messageID string
	err = tx.QueryRowContext(ctx, "SELECT m.message_id FROM cm_messages m JOIN cm_turns t ON t.session_id=m.session_id AND t.turn_id=m.turn_id AND t.last_seq=m.seq WHERE m.session_id=? AND m.seq=?", id, next.CoveredThroughSeq).Scan(&messageID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && messageID != next.CoveredThroughID {
		return ErrInvalidCursor
	}
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO cm_summaries(session_id,revision,covered_seq,covered_id,summary_text) VALUES (?,?,?,?,?) ON DUPLICATE KEY UPDATE revision=VALUES(revision),covered_seq=VALUES(covered_seq),covered_id=VALUES(covered_id),summary_text=VALUES(summary_text)", id, next.Revision, next.CoveredThroughSeq, next.CoveredThroughID, next.Text)
	if err != nil {
		return err
	}
	return tx.Commit()
}
