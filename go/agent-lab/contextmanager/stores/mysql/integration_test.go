package mysql

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/cloudwego/eino/schema"
	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
)

// Run only against a dedicated test schema. It creates cm_* tables and removes
// only the uniquely named sessions created by this test. No external model calls.
func TestMySQLIntegration(t *testing.T) {
	dsn := os.Getenv("MYSQL_TEST_DSN")
	if dsn == "" {
		t.Skip("set MYSQL_TEST_DSN to run real MySQL integration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	id := fmt.Sprintf("test-context-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, table := range []string{"cm_summaries", "cm_messages", "cm_turns", "cm_sessions"} {
			if _, err := store.db.ExecContext(cleanup, "DELETE FROM "+table+" WHERE session_id=?", id); err != nil {
				t.Error(err)
			}
		}
	})
	for i := 1; i <= 3; i++ {
		if err := store.AppendTurn(ctx, id, fmt.Sprint(i), []cm.Record{{ID: fmt.Sprintf("u%d", i), Message: schema.UserMessage("我叫张三")}, {ID: fmt.Sprintf("a%d", i), Message: schema.AssistantMessage("记住了", nil)}}); err != nil {
			t.Fatal(err)
		}
	}
	seq, err := store.LastSequence(ctx, id)
	if err != nil || seq != 6 {
		t.Fatal(seq, err)
	}
	rs, err := store.LoadMessages(ctx, id, cm.HistoryQuery{AfterSeq: 0, ThroughSeq: seq})
	if err != nil || len(rs) != 6 || rs[0].Message.Content != "我叫张三" {
		t.Fatal(err)
	}
	if err := store.SaveSummary(ctx, id, cm.Summary{Text: "张三", CoveredThroughID: "a1", CoveredThroughSeq: 2, Revision: 1}); err != nil {
		t.Fatal(err)
	}
	// Reload through a separate DB pool to verify persistence beyond one instance.
	second, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	summary, err := second.LoadSummary(ctx, id)
	if err != nil || summary.Revision != 1 || summary.Text != "张三" {
		t.Fatal(err)
	}
	if err := second.SaveSummary(ctx, id, cm.Summary{Text: "stale", CoveredThroughID: "a2", CoveredThroughSeq: 4, Revision: 1}); !errors.Is(err, cm.ErrConflict) {
		t.Fatal(err)
	}
	if err := second.SaveSummary(ctx, id, cm.Summary{Text: "invalid", CoveredThroughID: "u2", CoveredThroughSeq: 3, Revision: 2}); !errors.Is(err, cm.ErrInvalidCursor) {
		t.Fatal(err)
	}
}
