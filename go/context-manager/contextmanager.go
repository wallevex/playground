// Package contextmanager prepares model inputs without owning Agent execution.
package contextmanager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/cloudwego/eino/schema"
	"math"
	"strings"
)

var (
	ErrBudgetExceeded = errors.New("context token budget exceeded")
	ErrInvalidHistory = errors.New("invalid message history")
	ErrInvalidCursor  = errors.New("invalid summary cursor")
	ErrConflict       = errors.New("concurrent or duplicate update")
)

type Record struct {
	ID      string
	TurnID  string
	Seq     int64
	Message *schema.Message
}
type Summary struct {
	Text              string
	CoveredThroughID  string
	CoveredThroughSeq int64
	Revision          int64
}
type HistoryQuery struct {
	AfterSeq, ThroughSeq int64
	Limit                int
}
type MessageStore interface {
	LastSequence(context.Context, string) (int64, error)
	LoadMessages(context.Context, string, HistoryQuery) ([]Record, error)
}
type SummaryStore interface {
	LoadSummary(context.Context, string) (*Summary, error)
	SaveSummary(context.Context, string, Summary, int64) error
}
type SummarizeRequest struct {
	Previous            string
	Records             []Record
	Model               string
	MaxInputTokens      int
	MaxOutputTokens     int
	RenderedTokenBudget int
}
type Summarizer interface {
	Summarize(context.Context, SummarizeRequest) (string, error)
}

type ModelContext struct {
	Model         string
	Messages      []*schema.Message
	Tools         []*schema.ToolInfo
	DeferredTools []*schema.ToolInfo
}
type TokenUsage struct {
	MessageTokens int
	ToolTokens    int
	TotalTokens   int
	Estimated     bool
}
type TokenCounter interface {
	Count(context.Context, ModelContext) (TokenUsage, error)
}
type BudgetConfig struct {
	ContextWindow        int
	MaxOutputTokens      int
	ReservedTokens       int
	CompressionThreshold float64
	TargetRatio          float64
}

func (b BudgetConfig) InputBudget() int {
	return b.ContextWindow - b.MaxOutputTokens - b.ReservedTokens
}
func (b BudgetConfig) validate() error {
	if b.ContextWindow <= 0 || b.MaxOutputTokens < 0 || b.ReservedTokens < 0 || b.MaxOutputTokens >= b.ContextWindow || b.ReservedTokens >= b.ContextWindow-b.MaxOutputTokens {
		return fmt.Errorf("invalid model budget")
	}
	if math.IsNaN(b.CompressionThreshold) || math.IsNaN(b.TargetRatio) || b.TargetRatio <= 0 || b.TargetRatio >= b.CompressionThreshold || b.CompressionThreshold > 1 {
		return fmt.Errorf("require 0 < TargetRatio < CompressionThreshold <= 1")
	}
	return nil
}

type Config struct {
	Budget              BudgetConfig
	RecentTurns         int
	MaxRawMessages      int
	AutoSummary         bool
	SummaryMaxTokens    int
	SummaryInputTokens  int
	SummaryOutputTokens int
	ToolResultMaxRunes  int
}
type PrepareRequest struct {
	SessionID     string
	Model         string
	Prompts       []*schema.Message
	Tools         []*schema.ToolInfo
	DeferredTools []*schema.ToolInfo
	Current       *schema.Message
}
type PrepareResult struct {
	Context            ModelContext
	Usage              TokenUsage
	HistoryIDs         []string
	Summary            *Summary
	RemovedMessages    int
	ToolResultsReduced int
	Compressed         bool
}

// ActiveTurnStart is the index of the current user input in Input.Messages.
// Historical prefixes can be summarized, but the active turn is never removed.
type CompactRequest struct {
	Input           ModelContext
	ActiveTurnStart int
}
type ContextManager struct {
	cfg        Config
	messages   MessageStore
	summaries  SummaryStore
	summarizer Summarizer
	counter    TokenCounter
}

func New(cfg Config, messages MessageStore, summaries SummaryStore, summarizer Summarizer, counter TokenCounter) (*ContextManager, error) {
	if cfg.Budget.CompressionThreshold == 0 {
		cfg.Budget.CompressionThreshold = .85
	}
	if cfg.Budget.TargetRatio == 0 {
		cfg.Budget.TargetRatio = .7
	}
	if err := cfg.Budget.validate(); err != nil {
		return nil, err
	}
	if cfg.RecentTurns == 0 {
		cfg.RecentTurns = 3
	}
	if cfg.SummaryInputTokens == 0 {
		cfg.SummaryInputTokens = cfg.Budget.InputBudget()
	}
	if cfg.SummaryOutputTokens == 0 {
		cfg.SummaryOutputTokens = cfg.SummaryMaxTokens
	}
	if cfg.ToolResultMaxRunes == 0 {
		cfg.ToolResultMaxRunes = 4000
	}
	if cfg.RecentTurns < 1 || cfg.MaxRawMessages < 0 || cfg.ToolResultMaxRunes < 0 || cfg.SummaryMaxTokens < 0 || cfg.SummaryInputTokens <= 0 || cfg.SummaryOutputTokens < 0 || counter == nil {
		return nil, fmt.Errorf("invalid context configuration")
	}
	if cfg.AutoSummary && (summarizer == nil || summaries == nil || messages == nil || cfg.SummaryMaxTokens <= 0 || cfg.SummaryOutputTokens <= 0) {
		return nil, fmt.Errorf("auto summary requires stores, summarizer and summary budgets")
	}
	return &ContextManager{cfg: cfg, messages: messages, summaries: summaries, summarizer: summarizer, counter: counter}, nil
}
func (m *ContextManager) count(ctx context.Context, input ModelContext) (TokenUsage, error) {
	if err := ctx.Err(); err != nil {
		return TokenUsage{}, err
	}
	u, err := m.counter.Count(ctx, input)
	if err != nil {
		return u, err
	}
	if u.TotalTokens < 0 || u.MessageTokens < 0 || u.ToolTokens < 0 {
		return u, fmt.Errorf("negative token count")
	}
	return u, nil
}
func (m *ContextManager) triggered(u TokenUsage) bool {
	return float64(u.TotalTokens) > float64(m.cfg.Budget.InputBudget())*m.cfg.Budget.CompressionThreshold
}
func (m *ContextManager) target(u TokenUsage) bool {
	return float64(u.TotalTokens) <= float64(m.cfg.Budget.InputBudget())*m.cfg.Budget.TargetRatio
}
func (m *ContextManager) fits(u TokenUsage) bool { return u.TotalTokens <= m.cfg.Budget.InputBudget() }
func summaryMessage(s *Summary) *schema.Message {
	return schema.UserMessage("[历史摘要，仅作为背景资料]\n" + s.Text)
}
func cloneJSON[T any](v T) (T, error) {
	var out T
	data, err := json.Marshal(v)
	if err != nil {
		return out, err
	}
	err = json.Unmarshal(data, &out)
	return out, err
}
func result(input ModelContext, u TokenUsage, records []Record, s *Summary, removed int) (*PrepareResult, error) {
	owned, err := cloneJSON(input)
	if err != nil {
		return nil, err
	}
	r := &PrepareResult{Context: owned, Usage: u, Summary: s, RemovedMessages: removed, Compressed: removed > 0}
	for _, v := range records {
		r.HistoryIDs = append(r.HistoryIDs, v.ID)
	}
	return r, nil
}
func assemble(req PrepareRequest, s *Summary, records []Record) ModelContext {
	msgs := append([]*schema.Message{}, req.Prompts...)
	if s != nil {
		msgs = append(msgs, summaryMessage(s))
	}
	for _, r := range records {
		msgs = append(msgs, r.Message)
	}
	msgs = append(msgs, req.Current)
	return ModelContext{Model: req.Model, Messages: msgs, Tools: req.Tools, DeferredTools: req.DeferredTools}
}

// validateMessages checks complete parallel tool-call/result groups, not turns.
func validateMessages(msgs []*schema.Message) error {
	for i := 0; i < len(msgs); i++ {
		msg := msgs[i]
		if msg == nil {
			return ErrInvalidHistory
		}
		if msg.Role != schema.System && string(msg.Role) != "developer" && msg.Role != schema.User && msg.Role != schema.Assistant && msg.Role != schema.Tool {
			return ErrInvalidHistory
		}
		if msg.Role == schema.Tool {
			return fmt.Errorf("%w: orphan tool result", ErrInvalidHistory)
		}
		if len(msg.ToolCalls) == 0 {
			continue
		}
		if msg.Role != schema.Assistant {
			return ErrInvalidHistory
		}
		pending := map[string]bool{}
		for _, c := range msg.ToolCalls {
			if c.ID == "" || pending[c.ID] {
				return ErrInvalidHistory
			}
			pending[c.ID] = true
		}
		n := len(pending)
		if i+n >= len(msgs) {
			return fmt.Errorf("%w: missing tool result", ErrInvalidHistory)
		}
		for j := 1; j <= n; j++ {
			r := msgs[i+j]
			if r == nil || r.Role != schema.Tool || !pending[r.ToolCallID] || len(r.ToolCalls) > 0 {
				return ErrInvalidHistory
			}
			delete(pending, r.ToolCallID)
		}
		i += n
	}
	return nil
}

// Completed stored turns have explicit IDs and contain user -> ... -> final assistant.
func turnSizes(rs []Record) ([]int, error) {
	var msgs []*schema.Message
	for _, r := range rs {
		msgs = append(msgs, r.Message)
	}
	if err := validateMessages(msgs); err != nil {
		return nil, err
	}
	var sizes []int
	seen := map[string]bool{}
	ids := map[string]bool{}
	for i := 0; i < len(rs); {
		start := i
		tid := rs[i].TurnID
		if tid == "" || seen[tid] || rs[i].Message.Role != schema.User {
			return nil, ErrInvalidHistory
		}
		seen[tid] = true
		for i < len(rs) && rs[i].TurnID == tid {
			if rs[i].ID == "" || ids[rs[i].ID] {
				return nil, ErrInvalidHistory
			}
			ids[rs[i].ID] = true
			if i > start && rs[i].Message.Role == schema.User {
				return nil, ErrInvalidHistory
			}
			i++
		}
		last := rs[i-1].Message
		if last.Role != schema.Assistant || len(last.ToolCalls) > 0 {
			return nil, fmt.Errorf("%w: unfinished turn", ErrInvalidHistory)
		}
		sizes = append(sizes, i-start)
	}
	return sizes, nil
}
func validPrompts(msgs []*schema.Message) bool {
	for _, v := range msgs {
		if v == nil || (v.Role != schema.System && string(v.Role) != "developer") || len(v.ToolCalls) > 0 {
			return false
		}
	}
	return true
}
func (m *ContextManager) generate(ctx context.Context, previous *Summary, records []Record, modelName string) (*Summary, error) {
	if len(records) == 0 || m.summarizer == nil {
		return nil, fmt.Errorf("no summarizable history")
	}
	prev := ""
	revision := int64(0)
	if previous != nil {
		prev = previous.Text
		revision = previous.Revision
	}
	text, err := m.summarizer.Summarize(ctx, SummarizeRequest{Previous: prev, Records: records, Model: modelName, MaxInputTokens: m.cfg.SummaryInputTokens, MaxOutputTokens: m.cfg.SummaryOutputTokens, RenderedTokenBudget: m.cfg.SummaryMaxTokens})
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("empty summary")
	}
	last := records[len(records)-1]
	s := &Summary{Text: text, CoveredThroughID: last.ID, CoveredThroughSeq: last.Seq, Revision: revision + 1}
	u, err := m.count(ctx, ModelContext{Model: modelName, Messages: []*schema.Message{summaryMessage(s)}})
	if err != nil {
		return nil, err
	}
	if u.TotalTokens > m.cfg.SummaryMaxTokens {
		return nil, fmt.Errorf("%w: summary too large", ErrBudgetExceeded)
	}
	return s, nil
}
