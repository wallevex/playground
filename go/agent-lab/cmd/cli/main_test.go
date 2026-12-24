package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
	"github.com/wallevex/playground/go/agent-lab/internal/chat"
)

type chatStub struct {
	ask    func(context.Context, string, string, func(schema.ToolCall)) (string, error)
	status func(context.Context, string) (cm.ContextStatus, error)
}

func (s chatStub) Ask(ctx context.Context, id, q string, tool func(schema.ToolCall)) (string, error) {
	return s.ask(ctx, id, q, tool)
}

func (s chatStub) Status(ctx context.Context, id string) (cm.ContextStatus, error) {
	return s.status(ctx, id)
}

type titleStub struct {
	model.BaseChatModel
	calls int
	fail  bool
}

func (m *titleStub) Generate(ctx context.Context, msgs []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	m.calls++
	if m.fail {
		return nil, errors.New("offline")
	}
	return schema.AssistantMessage("“数学复习安排”", nil), nil
}

func TestTerminal(t *testing.T) {
	for _, tc := range []struct {
		name, existing, want string
		fail                 bool
		calls                int
	}{
		{"new", "", "数学复习安排", false, 1},
		{"existing", "旧标题", "旧标题", false, 0},
		{"fallback", "", "怎么复习数学", true, 1},
		{"disabled", "", "怎么复习数学", false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &titleStub{fail: tc.fail}
			var out strings.Builder
			count := 0
			ask := func(ctx context.Context, id, q string, _ func(schema.ToolCall)) (string, error) {
				if _, ok := ctx.Deadline(); !ok || id != "s" {
					t.Fatal("missing turn deadline or session")
				}
				if q == "失败" {
					return "", errors.New("失败")
				}
				return "收到" + q, nil
			}
			touch := func(_ context.Context, id, title string) error {
				count++
				if id != "s" || title != tc.want {
					t.Fatalf("%q %q", id, title)
				}
				return nil
			}
			input := strings.NewReader("\n失败\n怎么复习数学\n还有呢\n/exit\n不要执行\n")
			var titleModel model.BaseChatModel = m
			if tc.name == "disabled" {
				titleModel = nil
			}
			if err := interact(t.Context(), input, &out, chat.Session{ID: "s", Title: tc.existing}, chatStub{ask: ask}, titleModel, touch); err != nil {
				t.Fatal(err)
			}
			if count != 2 || m.calls != tc.calls || !strings.Contains(out.String(), "收到还有呢") {
				t.Fatalf("saved=%d title calls=%d output=%s", count, m.calls, out.String())
			}
		})
	}
}

func TestStatusCommand(t *testing.T) {
	var out strings.Builder
	var queries, turns, saves int
	service := chatStub{
		ask: func(_ context.Context, _, q string, _ func(schema.ToolCall)) (string, error) {
			turns++
			if q != "继续聊天" {
				t.Fatalf("command sent to agent: %s", q)
			}
			return "收到", nil
		},
		status: func(_ context.Context, id string) (cm.ContextStatus, error) {
			queries++
			if id != "demo-42" {
				t.Fatalf("wrong session: %s", id)
			}
			if queries == 1 {
				return cm.ContextStatus{}, errors.New("offline")
			}
			return cm.ContextStatus{
				Budget: cm.BudgetConfig{ContextWindow: 2304, MaxOutputTokens: 1024, ReservedTokens: 256, TargetRatio: .70, CompressionThreshold: .85},
				Usage:  cm.TokenUsage{TotalTokens: 768 + turns*269, Estimated: true},
			}, nil
		},
	}
	touch := func(context.Context, string, string) error { saves++; return nil }
	input := strings.NewReader("/status\n /status \n继续聊天\n/status\n/exit\n")
	title := &titleStub{}
	if err := interact(t.Context(), input, &out, chat.Session{ID: "demo-42"}, service, title, touch); err != nil {
		t.Fatal(err)
	}
	if queries != 3 || turns != 1 || saves != 1 || title.calls != 1 {
		t.Fatalf("queries=%d turns=%d saves=%d titles=%d", queries, turns, saves, title.calls)
	}
	if strings.Contains(out.String(), "Input budget") {
		t.Fatalf("unexpected second budget line: %s", out.String())
	}
	for _, want := range []string{"Session/Chat:  demo-42", "offline", "已用 75.0%（768 / 1,024 tokens，估算）", "目标 70%    85% 触发", "已用 101.3%", "超出 13 tokens"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %s", want, out.String())
		}
	}
}

func TestContextBar(t *testing.T) {
	budget := cm.BudgetConfig{TargetRatio: .70, CompressionThreshold: .85}
	for _, tc := range []struct {
		ratio  float64
		filled int
	}{{0, 0}, {.70, 28}, {.75, 30}, {.85, 34}, {1, 40}, {1.2, 40}} {
		bar, _ := contextBar(tc.ratio, budget)
		if strings.Count(bar, "█") != tc.filled || strings.Count(bar, "░") != 40-tc.filled {
			t.Errorf("ratio %.2f: %s", tc.ratio, bar)
		}
	}
	bar, labels := contextBar(.75, budget)
	if bar != "[████████████████████████████│██░░░░│░░░░░░]▌" {
		t.Errorf("unexpected bar: %s", bar)
	}
	t.Logf("\n%s\n%s", bar, labels)
	budget.TargetRatio, budget.CompressionThreshold = .60, .90
	bar, labels = contextBar(.6, budget)
	if !strings.HasPrefix(bar, "["+strings.Repeat("█", 24)+"│") || !strings.Contains(labels, "60%") || !strings.Contains(labels, "90%") {
		t.Errorf("custom thresholds: %s %s", bar, labels)
	}
}
