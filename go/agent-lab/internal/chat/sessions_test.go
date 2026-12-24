package chat

import (
	"context"
	"crypto/rand"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/cloudwego/eino/schema"

	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
	"github.com/wallevex/playground/go/agent-lab/contextmanager/stores/mysql"
)

func TestSessions(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	sessions := Sessions{DB: db}
	fields := []string{"session_id", "last_seq", "title", "updated_at"}
	mock.ExpectQuery(selectSession + " AND c.session_id=?").WithArgs("new").WillReturnRows(sqlmock.NewRows(fields))
	if item, err := sessions.Find(t.Context(), "new"); err != nil || item.ID != "new" || item.LastSeq != 0 {
		t.Fatal(item, err)
	}
	mock.ExpectExec("INSERT INTO chat_sessions(session_id,title) VALUES (?,?) ON DUPLICATE KEY UPDATE updated_at=CURRENT_TIMESTAMP(6)").WithArgs("new", "主题").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(selectSession + " ORDER BY s.updated_at DESC,c.session_id").WillReturnRows(sqlmock.NewRows(fields).AddRow("new", 2, "主题", "2026-01-12 12:00").AddRow("old", 6, "第一行\n第二行", "-"))
	if err := sessions.Touch(t.Context(), "new", "主题"); err != nil {
		t.Fatal(err)
	}
	list, err := sessions.List(t.Context())
	if err != nil || len(list) != 2 || list[0].Title != "主题" || list[1].Title != "第一行 第二行" {
		t.Fatal(list, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestMySQLIntegrationSessions(t *testing.T) {
	dsn := os.Getenv("MYSQL_TEST_DSN")
	if dsn == "" {
		t.Skip("set MYSQL_TEST_DSN to test session metadata")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	db, err := mysql.OpenDB(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store, err := mysql.New(db)
	if err != nil {
		t.Fatal(err)
	}
	sessions := Sessions{DB: db}
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := sessions.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	id := "test-cli-" + rand.Text()
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		for _, table := range []string{"chat_sessions", "cm_messages", "cm_turns", "cm_sessions"} {
			if _, err := db.ExecContext(cleanup, "DELETE FROM "+table+" WHERE session_id=?", id); err != nil {
				t.Error(err)
			}
		}
	}()
	if err := store.AppendTurn(ctx, id, "first", []cm.Record{
		{ID: "q", Message: schema.UserMessage("应用题怎么练？")},
		{ID: "a", Message: schema.AssistantMessage("先圈出问题。", nil)},
	}); err != nil {
		t.Fatal(err)
	}
	legacy, err := sessions.Find(ctx, id)
	if err != nil || legacy.Title != "应用题怎么练？" || legacy.LastSeq != 2 {
		t.Fatal(legacy, err)
	}
	for _, title := range []string{"应用题练习", "不要覆盖原标题"} {
		if err := sessions.Touch(ctx, id, title); err != nil {
			t.Fatal(err)
		}
	}
	other, err := mysql.OpenDB(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	items, err := (Sessions{DB: other}).List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(items, func(item Session) bool {
		return item.ID == id && item.Title == "应用题练习" && item.Updated != "-"
	}) {
		t.Fatal("missing persisted session title")
	}
}
