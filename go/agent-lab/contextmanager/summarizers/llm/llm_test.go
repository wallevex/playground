package llm

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
)

type testModel struct {
	model.BaseChatModel
	calls int
}

func (m *testModel) Generate(_ context.Context, _ []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	m.calls++
	return schema.AssistantMessage("精简摘要", nil), nil
}

type inputCounter struct {
	t     *testing.T
	calls int
}

func (c *inputCounter) Count(_ context.Context, in cm.ModelContext) (cm.TokenUsage, error) {
	c.calls++
	if in.Model != "summary-model" || len(in.Messages) != 2 || in.Messages[0].Role != schema.System ||
		!strings.Contains(in.Messages[1].Content, "旧摘要") || !strings.Contains(in.Messages[1].Content, "新消息") {
		c.t.Fatalf("expected complete summary input, got %+v", in)
	}
	return cm.TokenUsage{TotalTokens: 100}, nil
}

func TestSummarizeChecksOnlyActualModelInput(t *testing.T) {
	for _, limit := range []int{99, 100} {
		chat, counter := &testModel{}, &inputCounter{t: t}
		s, err := New(chat, counter, Config{Model: "summary-model", MaxInputTokens: limit, MaxOutputTokens: 512})
		if err != nil {
			t.Fatal(err)
		}
		got, err := s.Summarize(t.Context(), cm.SummarizeRequest{
			Previous:     "旧摘要",
			Messages:     []*schema.Message{schema.UserMessage("新消息")},
			TargetTokens: 20,
		})
		if counter.calls != 1 {
			t.Fatalf("counted %d times, want one input check", counter.calls)
		}
		if limit < 100 {
			if !errors.Is(err, cm.ErrBudgetExceeded) || chat.calls != 0 {
				t.Fatalf("oversized input: calls=%d err=%v", chat.calls, err)
			}
		} else if err != nil || chat.calls != 1 || got != "精简摘要" {
			t.Fatalf("summary=%q calls=%d err=%v", got, chat.calls, err)
		}
	}
}

func TestNewRequiresPositiveLimits(t *testing.T) {
	for _, cfg := range []Config{{MaxOutputTokens: 512}, {MaxInputTokens: 2000}} {
		if _, err := New(&testModel{}, &inputCounter{t: t}, cfg); err == nil {
			t.Fatalf("missing limit accepted: %+v", cfg)
		}
	}
}
