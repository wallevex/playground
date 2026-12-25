package contextmanager

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"
	"github.com/wallevex/playground/go/agent-lab/models/response"
)

type summarizeFunc func(context.Context, SummarizeRequest) (string, error)

func (f summarizeFunc) Summarize(ctx context.Context, req SummarizeRequest) (string, error) {
	return f(ctx, req)
}

func TestPrepareTrimsOversizedSummaryAtSentenceBoundary(t *testing.T) {
	store := fixture()
	config := cfg()
	config.Budget.ContextWindow = 4100
	config.SummaryMaxTokens = 128
	const first = "朵朵数学成绩为78分。"
	// 模拟重试后整条摘要占 194 tokens，含 21 tokens 包装。
	long := first + strings.Repeat("甲", 172-len([]rune(first))) + "。"
	calls := 0
	s := summarizeFunc(func(_ context.Context, req SummarizeRequest) (string, error) {
		calls++
		return long, nil
	})
	counter := countFunc(func(_ context.Context, in ModelContext) (TokenUsage, error) {
		total := 0
		for _, msg := range in.Messages {
			if isSummary(msg) {
				total += 21 + len([]rune(strings.TrimPrefix(msg.Content, summaryLabel)))
			} else {
				total += 300
			}
		}
		return TokenUsage{TotalTokens: total}, nil
	})
	m, err := New(config, store, s, counter)
	if err != nil {
		t.Fatal(err)
	}
	got, err := m.Prepare(t.Context(), request())
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || store.saves != 1 || store.s.Text != first || got.Summary.Text != first || len(store.rs) != 12 {
		t.Fatalf("calls=%d saved=%+v prepared=%+v", calls, store.s, got)
	}
}

func TestPrepareRecoversFromTruncatedSummary(t *testing.T) {
	store := fixture()
	store.s = &Summary{Text: "旧摘要", Revision: 1, CoveredThroughSeq: 2, CoveredThroughID: "a1"}
	calls := 0
	s := summarizeFunc(func(_ context.Context, req SummarizeRequest) (string, error) {
		calls++
		if req.Previous != "旧摘要" || len(req.Messages) == 0 || req.Retry != (calls == 2) {
			t.Fatalf("bad attempt %d: %+v", calls, req)
		}
		if !req.Retry {
			return "", &response.TextError{FinishReason: "length"}
		}
		return "更新后的摘要。", nil
	})
	m, err := New(cfg(), store, s, unitCounter)
	if err != nil {
		t.Fatal(err)
	}
	got, err := m.Prepare(t.Context(), request())
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || store.saves != 1 || store.s.Revision != 2 || store.s.CoveredThroughSeq <= 2 ||
		store.s.Text != "更新后的摘要。" || !m.fits(got.Usage) || len(store.rs) != 12 {
		t.Fatalf("attempts=%d summary=%+v result=%+v", calls, store.s, got)
	}
}

func TestAutomaticCompressionSkipsUnusableSummary(t *testing.T) {
	for _, cause := range []error{nil, &response.TextError{FinishReason: "length"}, ErrBudgetExceeded} {
		store := fixture()
		old := &Summary{Text: "old", CoveredThroughSeq: 2, CoveredThroughID: "a1", Revision: 1}
		store.s = old
		s := summarizeFunc(func(context.Context, SummarizeRequest) (string, error) {
			return "整句放不下", cause
		})
		counter := countFunc(func(ctx context.Context, in ModelContext) (TokenUsage, error) {
			if len(in.Messages) == 1 && isSummary(in.Messages[0]) && in.Messages[0].Content != summaryLabel {
				return TokenUsage{TotalTokens: 100}, nil
			}
			return unitCounter.Count(ctx, in)
		})
		m, err := New(cfg(), store, s, counter)
		if err != nil {
			t.Fatal(err)
		}
		req := request()
		got, err := m.Prepare(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		if got.Summary != nil || got.Context.Messages[len(got.Context.Messages)-1] != req.Current ||
			!reflect.DeepEqual(got.HistoryIDs, []string{"u4", "a4", "u5", "a5", "u6", "a6"}) {
			t.Fatalf("lost recent turns: %+v", got)
		}
		history := assembleHistory(req.Prompts, old, store.rs[2:])
		active := toolMessages()[:3]
		msgs := append(history, active...)
		result, err := m.Compact(t.Context(), CompactRequest{Input: ModelContext{Messages: msgs}, ActiveTurnStart: len(history)})
		if err != nil {
			t.Fatal(err)
		}
		if !result.Changed() || !reflect.DeepEqual(result.Messages[len(result.Messages)-3:], active) ||
			store.s != old || store.saves != 0 || len(store.rs) != 12 {
			t.Fatalf("active turn or stored history changed: %+v", result)
		}
	}
}

func TestCompactOmitsSummaryWhenActiveTurnNeedsFullWindow(t *testing.T) {
	config := cfg()
	config.Budget.ContextWindow = 8 // 输入空间刚好能容纳系统消息和当前工具调用组。
	m, err := New(config, fixture(), &fakeSummary{}, unitCounter)
	if err != nil {
		t.Fatal(err)
	}
	system := schema.SystemMessage("system")
	active := toolMessages()[:3]
	msgs := append([]*schema.Message{system, SummaryMessage("old")}, active...)
	got, err := m.Compact(t.Context(), CompactRequest{Input: ModelContext{Messages: msgs}, ActiveTurnStart: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Changed() || !reflect.DeepEqual(got.Messages, append([]*schema.Message{system}, active...)) {
		t.Fatalf("unexpected compacted messages: %+v", got)
	}
}

func TestUpdateSummaryReservesWrapperAndChecksRenderedSize(t *testing.T) {
	for _, tc := range []struct {
		name    string
		budget  int
		outputs []string
		limits  []int
		wantErr error
	}{
		{"no room", 2, nil, nil, ErrBudgetExceeded},
		{"exact fit", 8, []string{"123456"}, []int{6}, nil},
		{"retry once", 8, []string{"12345678", "1234"}, []int{6, 4}, nil},
		{"still too large", 8, []string{"12345678", "1234567"}, []int{6, 4}, ErrBudgetExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := fixture()
			store.s = &Summary{Text: "previous", Revision: 1, CoveredThroughID: "a1", CoveredThroughSeq: 2}
			counter := countFunc(func(_ context.Context, in ModelContext) (TokenUsage, error) {
				if in.Model != "main" || len(in.Messages) != 1 || !isSummary(in.Messages[0]) {
					t.Fatalf("expected wrapped summary for main model: %+v", in)
				}
				body := strings.TrimPrefix(in.Messages[0].Content, summaryLabel)
				return TokenUsage{TotalTokens: 2 + len(body)}, nil
			})
			var limits []int
			summarizer := summarizeFunc(func(_ context.Context, req SummarizeRequest) (string, error) {
				if req.Previous != "previous" || len(req.Messages) != 2 || len(limits) >= len(tc.outputs) {
					t.Fatalf("unexpected summary request: %+v", req)
				}
				if req.Retry != (len(limits) > 0) {
					t.Fatalf("incorrect retry flag on attempt %d", len(limits)+1)
				}
				limits = append(limits, req.TargetTokens)
				return tc.outputs[len(limits)-1], nil
			})
			config := cfg()
			config.SummaryMaxTokens = tc.budget
			manager, err := New(config, store, summarizer, counter)
			if err != nil {
				t.Fatal(err)
			}
			next, err := manager.UpdateSummary(t.Context(), "s", "a2", "main")
			if !errors.Is(err, tc.wantErr) || !reflect.DeepEqual(limits, tc.limits) {
				t.Fatalf("limits=%v err=%v, want %v and %v", limits, err, tc.limits, tc.wantErr)
			}
			if tc.wantErr != nil {
				var exceeded *SummaryBudgetError
				if len(tc.outputs) > 0 && (!errors.As(err, &exceeded) || exceeded.Limit != tc.budget || exceeded.Used != 9) {
					t.Fatalf("missing final rendered size: %v", err)
				}
				if store.saves != 0 || store.s.Revision != 1 {
					t.Fatal("advanced summary despite budget failure")
				}
			} else if store.saves != 1 || next.Text != tc.outputs[len(tc.outputs)-1] {
				t.Fatalf("unexpected persisted summary: %+v", next)
			}
		})
	}
}
