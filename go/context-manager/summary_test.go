package contextmanager

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

type summarizeFunc func(context.Context, SummarizeRequest) (string, error)

func (f summarizeFunc) Summarize(ctx context.Context, req SummarizeRequest) (string, error) {
	return f(ctx, req)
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
				limits = append(limits, req.MaxOutputTokens)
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
				if store.saves != 0 || store.s.Revision != 1 {
					t.Fatal("advanced summary despite budget failure")
				}
			} else if store.saves != 1 || next.Text != tc.outputs[len(tc.outputs)-1] {
				t.Fatalf("unexpected persisted summary: %+v", next)
			}
		})
	}
}
