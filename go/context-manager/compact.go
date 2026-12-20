package contextmanager

import (
	"context"
	"fmt"
	"github.com/cloudwego/eino/schema"
)

// Compact operates only on a clone of the current runtime view; it never reads
// stores or commits a durable summary cursor. Active tool results may be shortened.
func (m *ContextManager) Compact(ctx context.Context, req CompactRequest) (*PrepareResult, error) {
	input, err := cloneJSON(req.Input)
	if err != nil {
		return nil, err
	}
	if req.ActiveTurnStart < 0 || req.ActiveTurnStart >= len(input.Messages) || input.Messages[req.ActiveTurnStart] == nil || input.Messages[req.ActiveTurnStart].Role != schema.User {
		return nil, fmt.Errorf("ActiveTurnStart must point to the active user message")
	}
	if err := validateMessages(input.Messages); err != nil {
		return nil, err
	}
	usage, err := m.count(ctx, input)
	if err != nil {
		return nil, err
	}
	if !m.triggered(usage) {
		return result(input, usage, nil, nil, 0)
	}
	reduced := 0
	for _, msg := range input.Messages {
		if msg.Role == schema.Tool && m.cfg.ToolResultMaxRunes > 0 {
			r := []rune(msg.Content)
			if len(r) > m.cfg.ToolResultMaxRunes+len([]rune("\n[工具结果已截短]")) {
				msg.Content = string(r[:m.cfg.ToolResultMaxRunes]) + "\n[工具结果已截短]"
				reduced++
			}
		}
	}
	usage, err = m.count(ctx, input)
	if err != nil {
		return nil, err
	}
	var fallback *PrepareResult
	if m.fits(usage) {
		fallback, err = result(input, usage, nil, nil, 0)
		if err != nil {
			return nil, err
		}
		if m.target(usage) {
			fallback.ToolResultsReduced = reduced
			fallback.Compressed = reduced > 0
			return fallback, nil
		}
	}
	// Fixed prompt prefix is never summarized. The runtime must not inject leading
	// non-prompt messages outside the historical/active ranges.
	prefix := 0
	for prefix < req.ActiveTurnStart {
		v := input.Messages[prefix]
		if v.Role != schema.System && string(v.Role) != "developer" {
			break
		}
		prefix++
	}
	history := input.Messages[prefix:req.ActiveTurnStart]
	starts := []int{}
	for i, msg := range history {
		if msg.Role == schema.User {
			starts = append(starts, i)
		}
	}
	for keep := min(m.cfg.RecentTurns, len(starts)); keep >= 0; keep-- {
		cut := len(history)
		if keep > 0 {
			cut = starts[len(starts)-keep]
		}
		if cut == 0 {
			continue
		}
		if m.summarizer == nil {
			break
		}
		rs := make([]Record, cut)
		for i := range rs {
			rs[i] = Record{ID: fmt.Sprintf("runtime-%d", i), Message: history[i]}
		}
		summary, err := m.generate(ctx, nil, rs, input.Model)
		if err != nil {
			return nil, err
		}
		candidate := input
		candidate.Messages = append([]*schema.Message{}, input.Messages[:prefix]...)
		candidate.Messages = append(candidate.Messages, summaryMessage(summary))
		candidate.Messages = append(candidate.Messages, history[cut:]...)
		candidate.Messages = append(candidate.Messages, input.Messages[req.ActiveTurnStart:]...)
		u, err := m.count(ctx, candidate)
		if err != nil {
			return nil, err
		}
		if !m.fits(u) {
			continue
		}
		r, err := result(candidate, u, nil, nil, cut)
		if err != nil {
			return nil, err
		}
		if fallback == nil {
			fallback = r
		}
		if m.target(u) {
			fallback = r
			break
		}
	}
	if fallback == nil {
		return nil, fmt.Errorf("%w: active turn and fixed instructions cannot fit", ErrBudgetExceeded)
	}
	fallback.ToolResultsReduced = reduced
	fallback.Compressed = fallback.RemovedMessages > 0 || reduced > 0
	return fallback, nil
}
