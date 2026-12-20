package contextmanager

import (
	"context"
	"errors"
	"fmt"
	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"
	"reflect"
	"strings"
	"testing"
)

// fixtureStore is test-only. Production wiring uses MySQLStore exclusively.
type fixtureStore struct {
	rs       []Record
	s        *Summary
	saves    int
	conflict bool
}

func (s *fixtureStore) LastSequence(context.Context, string) (int64, error) {
	return int64(len(s.rs)), nil
}
func (s *fixtureStore) LoadMessages(_ context.Context, _ string, q HistoryQuery) ([]Record, error) {
	var rs []Record
	for _, r := range s.rs {
		if r.Seq > q.AfterSeq && r.Seq <= q.ThroughSeq {
			rs = append(rs, r)
			if q.Limit > 0 && len(rs) >= q.Limit {
				break
			}
		}
	}
	return cloneJSON(rs)
}
func (s *fixtureStore) LoadSummary(context.Context, string) (*Summary, error) {
	if s.s == nil {
		return nil, nil
	}
	v := *s.s
	return &v, nil
}
func (s *fixtureStore) SaveSummary(_ context.Context, _ string, n Summary, expected int64) error {
	rev := int64(0)
	if s.s != nil {
		rev = s.s.Revision
	}
	if s.conflict || rev != expected {
		return ErrConflict
	}
	s.s = &n
	s.saves++
	return nil
}

type countFunc func(context.Context, ModelContext) (TokenUsage, error)

func (f countFunc) Count(c context.Context, i ModelContext) (TokenUsage, error) { return f(c, i) }

var unitCounter = countFunc(func(_ context.Context, i ModelContext) (TokenUsage, error) {
	return TokenUsage{MessageTokens: len(i.Messages), ToolTokens: 2 * len(i.Tools), TotalTokens: len(i.Messages) + 2*len(i.Tools)}, nil
})

type fakeSummary struct {
	calls    int
	fail     bool
	previous string
	last     []Record
}

func (f *fakeSummary) Summarize(_ context.Context, r SummarizeRequest) (string, error) {
	f.calls++
	f.previous = r.Previous
	f.last = r.Records
	if f.fail {
		return "", errors.New("model failure")
	}
	return "facts", nil
}
func fixture() *fixtureStore {
	s := &fixtureStore{}
	for i := 1; i <= 6; i++ {
		s.rs = append(s.rs, Record{ID: fmt.Sprintf("u%d", i), TurnID: fmt.Sprint(i), Seq: int64(2*i - 1), Message: schema.UserMessage("question")}, Record{ID: fmt.Sprintf("a%d", i), TurnID: fmt.Sprint(i), Seq: int64(2 * i), Message: schema.AssistantMessage("answer", nil)})
	}
	return s
}
func cfg() Config {
	return Config{Budget: BudgetConfig{ContextWindow: 14, MaxOutputTokens: 2, ReservedTokens: 2, CompressionThreshold: .9, TargetRatio: .8}, AutoSummary: true, RecentTurns: 3, SummaryMaxTokens: 2}
}
func request() PrepareRequest {
	return PrepareRequest{SessionID: "s", Model: "qwen-test", Prompts: []*schema.Message{schema.SystemMessage("system")}, Current: schema.UserMessage("now")}
}
func TestPrepareBudgetSnapshotAndCAS(t *testing.T) {
	s := fixture()
	f := &fakeSummary{}
	m, err := New(cfg(), s, s, f, unitCounter)
	if err != nil {
		t.Fatal(err)
	}
	r, err := m.Prepare(context.Background(), request())
	if err != nil {
		t.Fatal(err)
	}
	if r.Summary.CoveredThroughSeq != 8 || len(r.HistoryIDs) != 4 || r.Usage.TotalTokens > 10 || s.saves != 1 {
		t.Fatalf("%+v", r)
	}
	before := f.calls
	m, _ = New(cfg(), s, s, f, unitCounter)
	again, err := m.Prepare(context.Background(), request())
	if err != nil || f.calls != before || !reflect.DeepEqual(r.HistoryIDs, again.HistoryIDs) {
		t.Fatal("summary replayed twice", err)
	}
	if len(s.rs) != 12 {
		t.Fatal("history modified")
	}
	s2 := fixture()
	s2.conflict = true
	m, _ = New(cfg(), s2, s2, &fakeSummary{}, unitCounter)
	if _, err := m.Prepare(context.Background(), request()); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
}
func TestPrepareCountsToolDefinitionsAndRejectsImpossibleBudget(t *testing.T) {
	s := &fixtureStore{}
	c := cfg()
	m, _ := New(c, s, s, &fakeSummary{}, unitCounter)
	req := request()
	req.Tools = make([]*schema.ToolInfo, 5)
	if _, err := m.Prepare(context.Background(), req); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatal(err)
	}
	req.Tools = nil
	r, err := m.Prepare(context.Background(), req)
	if err != nil || r.Compressed {
		t.Fatal(err)
	}
}
func TestModelFailurePreservesSummary(t *testing.T) {
	s := fixture()
	s.s = &Summary{Text: "old", CoveredThroughID: "a1", CoveredThroughSeq: 2, Revision: 1}
	f := &fakeSummary{fail: true}
	m, _ := New(cfg(), s, s, f, unitCounter)
	if _, err := m.Prepare(context.Background(), request()); err == nil {
		t.Fatal("failure hidden")
	}
	if s.s.Revision != 1 || s.saves != 0 {
		t.Fatal("cursor advanced")
	}
}
func toolMessages() []*schema.Message {
	return []*schema.Message{schema.UserMessage("question"), schema.AssistantMessage("", []schema.ToolCall{{ID: "c", Type: "function", Function: schema.FunctionCall{Name: "lookup", Arguments: `{}`}}}), {Role: schema.Tool, ToolCallID: "c", Content: strings.Repeat("data", 200)}, schema.AssistantMessage("done", nil)}
}
func TestTurnAndParallelToolValidation(t *testing.T) {
	msgs := toolMessages()
	rs := []Record{}
	for i, msg := range msgs {
		rs = append(rs, Record{ID: fmt.Sprint(i), TurnID: "t", Seq: int64(i + 1), Message: msg})
	}
	sizes, err := turnSizes(rs)
	if err != nil || !reflect.DeepEqual(sizes, []int{4}) {
		t.Fatal(err)
	}
	if _, err := turnSizes(rs[:3]); !errors.Is(err, ErrInvalidHistory) {
		t.Fatal(err)
	}
	msgs[2].ToolCallID = "wrong"
	if err := validateMessages(msgs); !errors.Is(err, ErrInvalidHistory) {
		t.Fatal(err)
	}
}
func TestCompactActiveTurnAndNoStorageMutation(t *testing.T) {
	s := fixture()
	c := cfg()
	c.ToolResultMaxRunes = 8
	c.Budget.ContextWindow = 200
	c.Budget.MaxOutputTokens = 0
	c.Budget.ReservedTokens = 0
	c.SummaryMaxTokens = 20
	counter := countFunc(func(_ context.Context, i ModelContext) (TokenUsage, error) {
		n := len(i.Messages)
		for _, v := range i.Messages {
			n += len([]rune(v.Content)) / 3
		}
		return TokenUsage{TotalTokens: n}, nil
	})
	f := &fakeSummary{}
	m, _ := New(c, s, s, f, counter)
	msgs := append([]*schema.Message{schema.SystemMessage("system")}, toolMessages()...)
	r, err := m.Compact(context.Background(), CompactRequest{Input: ModelContext{Messages: msgs}, ActiveTurnStart: 1})
	if err != nil {
		t.Fatal(err)
	}
	if r.ToolResultsReduced != 1 || s.saves != 0 || f.calls != 0 || len(msgs[3].Content) != 800 {
		t.Fatalf("%+v", r)
	}
	if r.Context.Messages[3].ToolCallID != "c" || r.Context.Messages[1].Content != "question" {
		t.Fatal("active structure changed")
	}
}
func TestMiddlewareInvokesCompaction(t *testing.T) {
	c := cfg()
	c.Budget.ContextWindow = 1000
	s := fixture()
	m, _ := New(c, s, s, &fakeSummary{}, unitCounter)
	h, err := NewMiddleware(m, "qwen-test")
	if err != nil {
		t.Fatal(err)
	}
	state := &adk.ChatModelAgentState{Messages: []*schema.Message{schema.SystemMessage("sys"), schema.UserMessage("now")}, ToolInfos: []*schema.ToolInfo{{Name: "lookup"}}}
	_, next, err := h.BeforeModelRewriteState(context.Background(), state, &adk.ModelContext{})
	if err != nil || len(next.ToolInfos) != 1 || s.saves != 0 {
		t.Fatal(err)
	}
}
func TestApproxCounterIncludesTools(t *testing.T) {
	counter := ApproxTokenCounter{}
	in := ModelContext{Messages: []*schema.Message{schema.UserMessage("hello")}}
	a, _ := counter.Count(context.Background(), in)
	in.Tools = []*schema.ToolInfo{{Name: "lookup", Desc: strings.Repeat("long description", 100)}}
	b, _ := counter.Count(context.Background(), in)
	if b.TotalTokens <= a.TotalTokens || !b.Estimated {
		t.Fatal("tool schema ignored")
	}
}

func TestCompactSummarizesHistoricalViewOnly(t *testing.T) {
	s := fixture()
	c := cfg()
	c.Budget.ContextWindow = 10
	c.RecentTurns = 1
	f := &fakeSummary{}
	m, _ := New(c, s, s, f, unitCounter)
	msgs := []*schema.Message{schema.SystemMessage("sys")}
	for _, r := range s.rs[:6] {
		msgs = append(msgs, r.Message)
	}
	msgs = append(msgs, schema.UserMessage("active"))
	r, err := m.Compact(context.Background(), CompactRequest{Input: ModelContext{Model: "test", Messages: msgs}, ActiveTurnStart: 7})
	if err != nil {
		t.Fatal(err)
	}
	if r.Usage.TotalTokens > 6 || !r.Compressed || f.calls == 0 || s.saves != 0 || r.Context.Messages[len(r.Context.Messages)-1].Content != "active" {
		t.Fatalf("%+v", r)
	}
	if msgs[1].Content != "question" || len(msgs) != 8 {
		t.Fatal("runtime input mutated")
	}
}
func TestParallelToolResultsAndProtectedInput(t *testing.T) {
	msgs := toolMessages()
	msgs[1].ToolCalls = append(msgs[1].ToolCalls, schema.ToolCall{ID: "d", Type: "function", Function: schema.FunctionCall{Name: "other", Arguments: `{}`}})
	msgs = append(msgs[:3], append([]*schema.Message{{Role: schema.Tool, ToolCallID: "d", Content: "other"}}, msgs[3:]...)...)
	msgs[2], msgs[3] = msgs[3], msgs[2]
	if err := validateMessages(msgs); err != nil {
		t.Fatal(err)
	}
	msgs[3].ToolCallID = "d"
	if err := validateMessages(msgs); !errors.Is(err, ErrInvalidHistory) {
		t.Fatal(err)
	}
	c := cfg()
	c.AutoSummary = false
	m, _ := New(c, nil, nil, nil, unitCounter)
	long := ModelContext{Messages: []*schema.Message{schema.UserMessage("active")}, Tools: make([]*schema.ToolInfo, 10)}
	if _, err := m.Compact(context.Background(), CompactRequest{Input: long, ActiveTurnStart: 0}); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatal(err)
	}
}
