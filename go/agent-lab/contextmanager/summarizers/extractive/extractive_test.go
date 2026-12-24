package extractive

import (
	"errors"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"

	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
	"github.com/wallevex/playground/go/agent-lab/contextmanager/counters/approx"
)

func TestSummarizeRespectsBodyBudget(t *testing.T) {
	s := Summarizer{Counter: approx.Counter{}}
	req := cm.SummarizeRequest{
		Previous:        "已知事实",
		Messages:        []*schema.Message{schema.UserMessage(strings.Repeat("很长的输入", 100))},
		MaxOutputTokens: 80,
	}
	text, err := s.Summarize(t.Context(), req)
	if err != nil || !strings.HasPrefix(text, req.Previous) || !strings.HasSuffix(text, "[已截短]") {
		t.Fatalf("summary=%q err=%v", text, err)
	}
	count := func(content string) int {
		t.Helper()
		u, err := s.Counter.Count(t.Context(), cm.ModelContext{Messages: []*schema.Message{schema.UserMessage(content)}})
		if err != nil {
			t.Fatal(err)
		}
		return u.TotalTokens
	}
	if n := count(text) - count(""); n > req.MaxOutputTokens || n < req.MaxOutputTokens-1 {
		t.Fatalf("unexpected body size: %d", n)
	}
	req.MaxOutputTokens = 1
	if _, err := s.Summarize(t.Context(), req); !errors.Is(err, cm.ErrBudgetExceeded) {
		t.Fatalf("expected budget error, got %v", err)
	}
}
