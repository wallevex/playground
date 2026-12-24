package mysql

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/cloudwego/eino/schema"
	mysqldriver "github.com/go-sql-driver/mysql"
	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
)

func testDB(t *testing.T) (*Store, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s, _ := New(db)
	return s, mock
}
func checked(t *testing.T, m sqlmock.Sqlmock) {
	t.Helper()
	if err := m.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
func TestMySQLAppendAtomicAndDuplicateRollback(t *testing.T) {
	for _, duplicate := range []bool{false, true} {
		t.Run(map[bool]string{false: "commit", true: "rollback"}[duplicate], func(t *testing.T) {
			s, m := testDB(t)
			m.ExpectBegin()
			m.ExpectExec("INSERT INTO cm_sessions(session_id,last_seq) VALUES (?,0) ON DUPLICATE KEY UPDATE session_id=VALUES(session_id)").WithArgs("s").WillReturnResult(sqlmock.NewResult(0, 1))
			m.ExpectQuery("SELECT last_seq FROM cm_sessions WHERE session_id=? FOR UPDATE").WithArgs("s").WillReturnRows(sqlmock.NewRows([]string{"last_seq"}).AddRow(0))
			insert := m.ExpectExec("INSERT INTO cm_turns(session_id,turn_id,first_seq,last_seq) VALUES (?,?,?,?)").WithArgs("s", "t", int64(1), int64(2))
			if duplicate {
				insert.WillReturnError(&mysqldriver.MySQLError{Number: 1062, Message: "duplicate"})
				m.ExpectRollback()
			} else {
				insert.WillReturnResult(sqlmock.NewResult(0, 1))
				for i := 1; i <= 2; i++ {
					m.ExpectExec("INSERT INTO cm_messages(session_id,seq,message_id,turn_id,payload) VALUES (?,?,?,?,?)").WithArgs("s", int64(i), map[int]string{1: "u", 2: "a"}[i], "t", sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 1))
				}
				m.ExpectExec("UPDATE cm_sessions SET last_seq=? WHERE session_id=?").WithArgs(int64(2), "s").WillReturnResult(sqlmock.NewResult(0, 1))
				m.ExpectCommit()
			}
			err := s.AppendTurn(context.Background(), "s", "t", []cm.Record{{ID: "u", Message: schema.UserMessage("hello")}, {ID: "a", Message: schema.AssistantMessage("hi", nil)}})
			if duplicate && !errors.Is(err, cm.ErrConflict) || !duplicate && err != nil {
				t.Fatal(err)
			}
			checked(t, m)
		})
	}
}
func TestMySQLRangeSnapshot(t *testing.T) {
	s, m := testDB(t)
	p, _ := json.Marshal(schema.UserMessage("hello"))
	m.ExpectQuery("SELECT seq,message_id,turn_id,payload FROM cm_messages WHERE session_id=? AND seq>? AND seq<=? ORDER BY seq ASC LIMIT ?").WithArgs("s", int64(2), int64(8), 3).WillReturnRows(sqlmock.NewRows([]string{"seq", "message_id", "turn_id", "payload"}).AddRow(3, "u2", "t2", p))
	rs, err := s.LoadMessages(context.Background(), "s", cm.HistoryQuery{AfterSeq: 2, ThroughSeq: 8, Limit: 3})
	if err != nil || len(rs) != 1 || rs[0].Message.Content != "hello" || rs[0].TurnID != "t2" {
		t.Fatal(err)
	}
	checked(t, m)
}
func TestMySQLLoadHistoryAfterSummary(t *testing.T) {
	for _, gap := range []bool{false, true} {
		s, mock := testDB(t)
		mock.ExpectQuery("SELECT summary_text,covered_id,covered_seq,revision FROM cm_summaries WHERE session_id=?").
			WithArgs("s").WillReturnRows(sqlmock.NewRows([]string{"summary_text", "covered_id", "covered_seq", "revision"}).AddRow("old", "a1", 2, 1))
		mock.ExpectQuery("SELECT last_seq FROM cm_sessions WHERE session_id=?").
			WithArgs("s").WillReturnRows(sqlmock.NewRows([]string{"last_seq"}).AddRow(4))
		u, _ := json.Marshal(schema.UserMessage("question"))
		a, _ := json.Marshal(schema.AssistantMessage("answer", nil))
		rows := sqlmock.NewRows([]string{"seq", "message_id", "turn_id", "payload"})
		if !gap {
			rows.AddRow(3, "u2", "t2", u)
		}
		rows.AddRow(4, "a2", "t2", a)
		mock.ExpectQuery("SELECT seq,message_id,turn_id,payload FROM cm_messages WHERE session_id=? AND seq>? AND seq<=? ORDER BY seq ASC").
			WithArgs("s", int64(2), int64(4)).WillReturnRows(rows)
		summary, records, err := s.LoadHistory(context.Background(), "s")
		checked(t, mock)
		if gap {
			if !errors.Is(err, cm.ErrInvalidHistory) {
				t.Fatal("missing history not detected", err)
			}
		} else if err != nil || summary == nil || summary.Text != "old" || len(records) != 2 || records[0].ID != "u2" {
			t.Fatal(summary, records, err)
		}
	}
}

func TestMySQLSummaryCAS(t *testing.T) {
	for _, tc := range []struct {
		name          string
		current, next int64
		wantErr       error
	}{
		{"first summary", 0, 1, nil},
		{"next version", 1, 2, nil},
		{"stale version", 2, 2, cm.ErrConflict},
		{"skipped version", 1, 3, cm.ErrConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, m := testDB(t)
			m.ExpectBegin()
			m.ExpectQuery("SELECT last_seq FROM cm_sessions WHERE session_id=? FOR UPDATE").WithArgs("s").WillReturnRows(sqlmock.NewRows([]string{"last_seq"}).AddRow(8))
			rows := sqlmock.NewRows([]string{"revision", "covered_seq"})
			if tc.current > 0 {
				rows.AddRow(tc.current, 2)
			}
			m.ExpectQuery("SELECT revision,covered_seq FROM cm_summaries WHERE session_id=? FOR UPDATE").WithArgs("s").WillReturnRows(rows)
			if tc.wantErr != nil {
				m.ExpectRollback()
			} else {
				m.ExpectQuery("SELECT m.message_id FROM cm_messages m JOIN cm_turns t ON t.session_id=m.session_id AND t.turn_id=m.turn_id AND t.last_seq=m.seq WHERE m.session_id=? AND m.seq=?").WithArgs("s", int64(4)).WillReturnRows(sqlmock.NewRows([]string{"message_id"}).AddRow("a2"))
				m.ExpectExec("INSERT INTO cm_summaries(session_id,revision,covered_seq,covered_id,summary_text) VALUES (?,?,?,?,?) ON DUPLICATE KEY UPDATE revision=VALUES(revision),covered_seq=VALUES(covered_seq),covered_id=VALUES(covered_id),summary_text=VALUES(summary_text)").WithArgs("s", tc.next, int64(4), "a2", "summary").WillReturnResult(sqlmock.NewResult(0, 1))
				m.ExpectCommit()
			}
			err := s.SaveSummary(t.Context(), "s", cm.Summary{Text: "summary", CoveredThroughID: "a2", CoveredThroughSeq: 4, Revision: tc.next})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("SaveSummary() = %v, want %v", err, tc.wantErr)
			}
			checked(t, m)
		})
	}
}
