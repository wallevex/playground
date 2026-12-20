package contextmanager

import (
	"context"

	"encoding/json"
	"errors"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/cloudwego/eino/schema"
	"github.com/go-sql-driver/mysql"
	"testing"
)

func testDB(t *testing.T) (*MySQLStore, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s, _ := NewMySQLStore(db)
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
				insert.WillReturnError(&mysql.MySQLError{Number: 1062, Message: "duplicate"})
				m.ExpectRollback()
			} else {
				insert.WillReturnResult(sqlmock.NewResult(0, 1))
				for i := 1; i <= 2; i++ {
					m.ExpectExec("INSERT INTO cm_messages(session_id,seq,message_id,turn_id,payload) VALUES (?,?,?,?,?)").WithArgs("s", int64(i), map[int]string{1: "u", 2: "a"}[i], "t", sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 1))
				}
				m.ExpectExec("UPDATE cm_sessions SET last_seq=? WHERE session_id=?").WithArgs(int64(2), "s").WillReturnResult(sqlmock.NewResult(0, 1))
				m.ExpectCommit()
			}
			err := s.AppendTurn(context.Background(), "s", "t", []Record{{ID: "u", Message: schema.UserMessage("hello")}, {ID: "a", Message: schema.AssistantMessage("hi", nil)}})
			if duplicate && !errors.Is(err, ErrConflict) || !duplicate && err != nil {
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
	rs, err := s.LoadMessages(context.Background(), "s", HistoryQuery{AfterSeq: 2, ThroughSeq: 8, Limit: 3})
	if err != nil || len(rs) != 1 || rs[0].Message.Content != "hello" || rs[0].TurnID != "t2" {
		t.Fatal(err)
	}
	checked(t, m)
}
func TestMySQLSummaryCAS(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		t.Run(map[bool]string{false: "commit", true: "stale version"}[conflict], func(t *testing.T) {
			s, m := testDB(t)
			m.ExpectBegin()
			m.ExpectQuery("SELECT last_seq FROM cm_sessions WHERE session_id=? FOR UPDATE").WithArgs("s").WillReturnRows(sqlmock.NewRows([]string{"last_seq"}).AddRow(8))
			rev := int64(1)
			if conflict {
				rev = 2
			}
			m.ExpectQuery("SELECT revision,covered_seq FROM cm_summaries WHERE session_id=? FOR UPDATE").WithArgs("s").WillReturnRows(sqlmock.NewRows([]string{"revision", "covered_seq"}).AddRow(rev, 2))
			if conflict {
				m.ExpectRollback()
			} else {
				m.ExpectQuery("SELECT m.message_id FROM cm_messages m JOIN cm_turns t ON t.session_id=m.session_id AND t.turn_id=m.turn_id AND t.last_seq=m.seq WHERE m.session_id=? AND m.seq=?").WithArgs("s", int64(4)).WillReturnRows(sqlmock.NewRows([]string{"message_id"}).AddRow("a2"))
				m.ExpectExec("INSERT INTO cm_summaries(session_id,revision,covered_seq,covered_id,summary_text) VALUES (?,?,?,?,?) ON DUPLICATE KEY UPDATE revision=VALUES(revision),covered_seq=VALUES(covered_seq),covered_id=VALUES(covered_id),summary_text=VALUES(summary_text)").WithArgs("s", int64(2), int64(4), "a2", "summary").WillReturnResult(sqlmock.NewResult(0, 1))
				m.ExpectCommit()
			}
			err := s.SaveSummary(context.Background(), "s", Summary{Text: "summary", CoveredThroughID: "a2", CoveredThroughSeq: 4, Revision: 2}, 1)
			if conflict && !errors.Is(err, ErrConflict) || !conflict && err != nil {
				t.Fatal(err)
			}
			checked(t, m)
		})
	}
}
