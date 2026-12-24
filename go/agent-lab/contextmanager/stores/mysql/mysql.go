package mysql

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cloudwego/eino/schema"
	mysqldriver "github.com/go-sql-driver/mysql"
	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
)

//go:embed schema.sql
var SchemaSQL string

var _ cm.Store = (*Store)(nil)

// Store 分表保存已完成的原始轮次和累计摘要。
type Store struct{ db *sql.DB }

// New 复用调用方提供的数据库连接池。
func New(db *sql.DB) (*Store, error) {
	if db == nil {
		return nil, fmt.Errorf("database is required")
	}
	return &Store{db: db}, nil
}

// Open 根据 DSN 打开并验证 MySQL 连接。
func Open(ctx context.Context, dsn string) (*Store, error) {
	db, err := OpenDB(ctx, dsn)
	if err != nil {
		return nil, err
	}
	return New(db)
}

// OpenDB 允许应用层与 Store 复用同一个连接池，由调用方负责关闭。
func OpenDB(ctx context.Context, dsn string) (*sql.DB, error) {
	cfg, err := mysqldriver.ParseDSN(dsn)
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
	connector, err := mysqldriver.NewConnector(cfg)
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
	return db, nil
}

// Close 关闭底层连接池。共享连接池由其所有者统一关闭。
func (s *Store) Close() error { return s.db.Close() }

// Migrate 在已存在的数据库中创建缺失的表。
func (s *Store) Migrate(ctx context.Context) error {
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
	var e *mysqldriver.MySQLError
	if errors.As(err, &e) && e.Number == 1062 {
		return fmt.Errorf("%w: duplicate turn or message ID", cm.ErrConflict)
	}
	return err
}

func cloneJSON[T any](v T) (T, error) {
	var out T
	data, err := json.Marshal(v)
	if err != nil {
		return out, err
	}
	err = json.Unmarshal(data, &out)
	return out, err
}

func validKey(v string) bool { return strings.TrimSpace(v) != "" && len([]byte(v)) <= 191 }

// AppendTurn 在短事务内追加一个已完成的原始轮次，分配连续 Seq，重复 ID 返回 cm.ErrConflict。
func (s *Store) AppendTurn(ctx context.Context, sessionID, turnID string, rs []cm.Record) error {
	if !validKey(sessionID) || !validKey(turnID) || len(rs) == 0 {
		return fmt.Errorf("invalid session/turn ID or empty turn")
	}
	records, err := cloneJSON(rs)
	if err != nil {
		return err
	}
	for i := range records {
		if !validKey(records[i].ID) || records[i].Seq != 0 || (records[i].TurnID != "" && records[i].TurnID != turnID) {
			return cm.ErrInvalidHistory
		}
		records[i].TurnID = turnID
	}
	if err := cm.ValidateTurn(records); err != nil {
		return err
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

// LoadHistory 固定本次读取的上界，仅返回未被摘要覆盖的已完成消息。
func (s *Store) LoadHistory(ctx context.Context, sessionID string) (*cm.Summary, []cm.Record, error) {
	previous, err := s.LoadSummary(ctx, sessionID)
	if err != nil {
		return nil, nil, err
	}
	var after int64
	if previous != nil {
		after = previous.CoveredThroughSeq
		if after <= 0 || previous.CoveredThroughID == "" {
			return nil, nil, cm.ErrInvalidCursor
		}
	}
	end, err := s.LastSequence(ctx, sessionID)
	if err != nil {
		return nil, nil, err
	}
	if end < after {
		return nil, nil, cm.ErrInvalidCursor
	}
	if end == after {
		return previous, nil, nil
	}
	records, err := s.LoadMessages(ctx, sessionID, cm.HistoryQuery{AfterSeq: after, ThroughSeq: end})
	if err != nil {
		return nil, nil, err
	}
	if int64(len(records)) != end-after {
		return nil, nil, cm.ErrInvalidHistory
	}
	for i, r := range records {
		if r.Seq != after+int64(i)+1 {
			return nil, nil, cm.ErrInvalidHistory
		}
	}
	return previous, records, nil
}

// LastSequence 返回会话最后提交的消息序号，空会话返回 0。
func (s *Store) LastSequence(ctx context.Context, id string) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, "SELECT last_seq FROM cm_sessions WHERE session_id=?", id).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

// LoadMessages 查询指定范围的原始消息，可用于回看已摘要的历史。
func (s *Store) LoadMessages(ctx context.Context, id string, q cm.HistoryQuery) ([]cm.Record, error) {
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
	var result []cm.Record
	for rows.Next() {
		var r cm.Record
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

// LoadSummary 返回当前累计摘要，没有时返回 nil。
func (s *Store) LoadSummary(ctx context.Context, id string) (*cm.Summary, error) {
	v := &cm.Summary{}
	err := s.db.QueryRowContext(ctx, "SELECT summary_text,covered_id,covered_seq,revision FROM cm_summaries WHERE session_id=?", id).Scan(&v.Text, &v.CoveredThroughID, &v.CoveredThroughSeq, &v.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return v, err
}

// SaveSummary 在事务中校验版本与轮次末尾，只允许向前推进摘要覆盖范围。
func (s *Store) SaveSummary(ctx context.Context, id string, next cm.Summary) error {
	if !validKey(id) || strings.TrimSpace(next.Text) == "" || next.Revision < 1 {
		return fmt.Errorf("invalid summary revision or text")
	}
	expectedRevision := next.Revision - 1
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
		return cm.ErrInvalidCursor
	}
	var revision, covered int64
	err = tx.QueryRowContext(ctx, "SELECT revision,covered_seq FROM cm_summaries WHERE session_id=? FOR UPDATE", id).Scan(&revision, &covered)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if revision != expectedRevision || next.CoveredThroughSeq <= covered {
		return cm.ErrConflict
	}
	var messageID string
	err = tx.QueryRowContext(ctx, "SELECT m.message_id FROM cm_messages m JOIN cm_turns t ON t.session_id=m.session_id AND t.turn_id=m.turn_id AND t.last_seq=m.seq WHERE m.session_id=? AND m.seq=?", id, next.CoveredThroughSeq).Scan(&messageID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && messageID != next.CoveredThroughID {
		return cm.ErrInvalidCursor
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
