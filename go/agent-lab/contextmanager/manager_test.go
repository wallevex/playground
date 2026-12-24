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

// fixtureStore is test-only. Production wiring uses stores/mysql.
type fixtureStore struct {
	rs       []Record
	s        *Summary
	saves    int
	conflict bool
}

func (s *fixtureStore) LoadHistory(_ context.Context, _ string) (*Summary, []Record, error) {
	if s.s == nil {
		return nil, s.rs, nil
	}
	previous := *s.s
	return &previous, s.rs[previous.CoveredThroughSeq:], nil
}

func (s *fixtureStore) AppendTurn(_ context.Context, _ string, turnID string, records []Record) error {
	for _, r := range records {
		r.TurnID = turnID
		r.Seq = int64(len(s.rs)) + 1
		s.rs = append(s.rs, r)
	}
	return nil
}

func (s *fixtureStore) SaveSummary(_ context.Context, _ string, n Summary) error {
	rev := int64(0)
	if s.s != nil {
		rev = s.s.Revision
	}
	if s.conflict || n.Revision < 1 || rev != n.Revision-1 {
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
	last     []*schema.Message
}

func (f *fakeSummary) Summarize(_ context.Context, r SummarizeRequest) (string, error) {
	f.calls++
	f.previous = r.Previous
	f.last = r.Messages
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
	return Config{Budget: BudgetConfig{ContextWindow: 14, MaxOutputTokens: 2, ReservedTokens: 2, CompressionThreshold: .9, TargetRatio: .8}, AutoSummary: true, SummaryMaxTokens: 2}
}
func request() PrepareRequest {
	return PrepareRequest{SessionID: "s", Model: "qwen-test", Prompts: []*schema.Message{schema.SystemMessage("system")}, Current: schema.UserMessage("now")}
}

func TestStatusCountsCommittedHistoryWithoutCompression(t *testing.T) {
	store, summarizer := &fixtureStore{}, &fakeSummary{}
	manager, err := New(cfg(), store, summarizer, unitCounter)
	if err != nil {
		t.Fatal(err)
	}
	base := ModelContext{Messages: request().Prompts, Tools: []*schema.ToolInfo{{Name: "lookup"}}}
	check := func(want int) {
		t.Helper()
		status, err := manager.Status(t.Context(), "s", base)
		if err != nil || status.Usage.TotalTokens != want || status.Budget != cfg().Budget {
			t.Fatalf("status=%+v err=%v, want %d tokens", status, err, want)
		}
	}
	check(3) // 空会话只有提示词和工具定义
	store.rs = fixture().rs
	check(15) // 已超过预算，查询不触发压缩
	store.s = &Summary{Text: "facts", CoveredThroughSeq: 8, CoveredThroughID: "a4", Revision: 1}
	check(8) // 1 条提示词 + 1 条摘要 + 4 条原文 + 2 个工具定义 tokens
	if summarizer.calls != 0 || store.saves != 0 || len(store.rs) != 12 {
		t.Fatal("status changed history")
	}
}

func TestPrepareReadsTurnAppendedThroughStore(t *testing.T) {
	ctx := context.Background()
	var store Store = &fixtureStore{}
	m, err := New(cfg(), store, &fakeSummary{}, unitCounter)
	if err != nil {
		t.Fatal(err)
	}
	req := request()
	if _, err := m.Prepare(ctx, req); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendTurn(ctx, req.SessionID, "t1", []Record{
		{ID: "u1", Message: req.Current},
		{ID: "a1", Message: schema.AssistantMessage("answer", nil)},
	}); err != nil {
		t.Fatal(err)
	}
	req.Current = schema.UserMessage("next")
	next, err := m.Prepare(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(next.HistoryIDs, []string{"u1", "a1"}) {
		t.Fatalf("unexpected history after one explicit append: %v", next.HistoryIDs)
	}
}

func TestPrepareBudgetSnapshotAndCAS(t *testing.T) {
	s := fixture()
	f := &fakeSummary{}
	m, err := New(cfg(), s, f, unitCounter)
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
	m, _ = New(cfg(), s, f, unitCounter)
	again, err := m.Prepare(context.Background(), request())
	if err != nil || f.calls != before || !reflect.DeepEqual(r.HistoryIDs, again.HistoryIDs) {
		t.Fatal("summary replayed twice", err)
	}
	if len(s.rs) != 12 {
		t.Fatal("history modified")
	}
	s2 := fixture()
	s2.conflict = true
	m, _ = New(cfg(), s2, &fakeSummary{}, unitCounter)
	if _, err := m.Prepare(context.Background(), request()); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
}

func TestPrepareOnlyCompressesAboveTokenThreshold(t *testing.T) {
	s, f := fixture(), &fakeSummary{}
	c := cfg()
	// 12 条历史消息、系统提示和当前问题共 14 tokens，恰好等于触发线。
	c.Budget = BudgetConfig{ContextWindow: 20, CompressionThreshold: .7, TargetRatio: .6}
	m, err := New(c, s, f, unitCounter)
	if err != nil {
		t.Fatal(err)
	}
	req := request()
	atThreshold, err := m.Prepare(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if atThreshold.Compressed || len(atThreshold.HistoryIDs) != len(s.rs) || f.calls != 0 || s.saves != 0 {
		t.Fatalf("unexpected compression at threshold: %+v", atThreshold)
	}

	// 保持历史不变，增加 1 token。目标 12，扣除 3 个固定输入和 2 个摘要预留，
	// 剩余 7 tokens 只能容纳最近三轮，不能拆开第四轮。
	req.Prompts = append(req.Prompts, schema.SystemMessage("extra"))
	above, err := m.Prepare(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if !above.Compressed || f.calls != 1 || s.saves != 1 || len(above.HistoryIDs) != 6 || above.HistoryIDs[0] != "u4" {
		t.Fatalf("unexpected history above threshold: %+v", above)
	}
}

func TestBudgetKeepsMoreThanThreeTurnsAndSummarizesOnce(t *testing.T) {
	s, f := fixture(), &fakeSummary{}
	c := cfg()
	c.Budget = BudgetConfig{ContextWindow: 15, CompressionThreshold: .9, TargetRatio: .8}
	m, err := New(c, s, f, unitCounter)
	if err != nil {
		t.Fatal(err)
	}
	r, err := m.Prepare(context.Background(), request())
	if err != nil {
		t.Fatal(err)
	}
	// 目标 12，提示和当前问题占 2，摘要预留 2，剩余 8 条消息恰好四轮。
	if f.calls != 1 || len(f.last) != 4 || len(r.HistoryIDs) != 8 || r.HistoryIDs[0] != "u3" || r.Summary.CoveredThroughID != "a2" {
		t.Fatalf("calls=%d, result=%+v", f.calls, r)
	}
}

func TestMiddlewareMergesSummaryAndReportsOnlyChanges(t *testing.T) {
	s, f := fixture(), &fakeSummary{}
	c := cfg()
	m, err := New(c, s, f, unitCounter)
	if err != nil {
		t.Fatal(err)
	}
	mw, err := NewMiddleware(m, "qwen-test")
	if err != nil {
		t.Fatal(err)
	}
	msgs := []*schema.Message{schema.SystemMessage("sys"), SummaryMessage("earlier")}
	for _, r := range s.rs {
		msgs = append(msgs, r.Message)
	}
	state := &adk.ChatModelAgentState{Messages: append(msgs, schema.UserMessage("now"))}
	changes := 0
	mw.OnCompact = func(_ context.Context, r CompactResult) error {
		changes++
		if r.RemovedMessages != 8 || !isSummary(r.Messages[1]) {
			t.Fatalf("unexpected change: %+v", r)
		}
		return nil
	}
	ctx, next, err := mw.BeforeModelRewriteState(context.Background(), state, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = mw.BeforeModelRewriteState(ctx, next, nil)
	if err != nil || f.calls != 1 || f.previous != "earlier" || len(f.last) != 8 || changes != 1 || s.saves != 0 {
		t.Fatalf("err=%v changes=%d summary=%+v", err, changes, f)
	}
	mw.OnCompact = func(context.Context, CompactResult) error { return ErrConflict }
	if _, _, err = mw.BeforeModelRewriteState(ctx, state, nil); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
}
func TestPrepareCountsToolDefinitionsAndRejectsImpossibleBudget(t *testing.T) {
	s := &fixtureStore{}
	c := cfg()
	m, _ := New(c, s, &fakeSummary{}, unitCounter)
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
	m, _ := New(cfg(), s, f, unitCounter)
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
	m, _ := New(c, s, f, counter)
	msgs := append([]*schema.Message{schema.SystemMessage("system")}, toolMessages()...)
	r, err := m.Compact(context.Background(), CompactRequest{Input: ModelContext{Messages: msgs}, ActiveTurnStart: 1})
	if err != nil {
		t.Fatal(err)
	}
	if r.ToolResultsReduced != 1 || s.saves != 0 || f.calls != 0 || len(msgs[3].Content) != 800 {
		t.Fatalf("%+v", r)
	}
	if r.Messages[3].ToolCallID != "c" || r.Messages[1].Content != "question" {
		t.Fatal("active structure changed")
	}
}
func TestMiddlewareInvokesCompaction(t *testing.T) {
	c := cfg()
	c.Budget.ContextWindow = 1000
	s := fixture()
	m, _ := New(c, s, &fakeSummary{}, unitCounter)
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

func TestCompactSummarizesHistoricalViewOnly(t *testing.T) {
	s := fixture()
	c := cfg()
	// 输入预算 8，目标 6，扣除提示、当前问题和摘要预留后只够保留一轮。
	c.Budget.ContextWindow = 12
	f := &fakeSummary{}
	m, _ := New(c, s, f, unitCounter)
	msgs := []*schema.Message{schema.SystemMessage("sys")}
	for _, r := range s.rs[:6] {
		msgs = append(msgs, r.Message)
	}
	msgs = append(msgs, schema.UserMessage("active"))
	r, err := m.Compact(context.Background(), CompactRequest{Input: ModelContext{Model: "test", Messages: msgs}, ActiveTurnStart: 7})
	if err != nil {
		t.Fatal(err)
	}
	if r.Usage.TotalTokens > 6 || r.RemovedMessages != 4 || f.calls != 1 || s.saves != 0 || r.Messages[len(r.Messages)-1].Content != "active" {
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
	m, _ := New(c, nil, nil, unitCounter)
	long := ModelContext{Messages: []*schema.Message{schema.UserMessage("active")}, Tools: make([]*schema.ToolInfo, 10)}
	if _, err := m.Compact(context.Background(), CompactRequest{Input: long, ActiveTurnStart: 0}); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatal(err)
	}
}
