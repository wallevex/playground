package contextmanager

import (
	"context"
	"fmt"
	"github.com/cloudwego/eino/schema"
)

func (m *ContextManager) Prepare(ctx context.Context, req PrepareRequest) (*PrepareResult, error) {
	if req.SessionID == "" || req.Current == nil || req.Current.Role != schema.User || len(req.Current.ToolCalls) > 0 || !validPrompts(req.Prompts) || m.messages == nil {
		return nil, fmt.Errorf("invalid Prepare request or missing MessageStore")
	}
	var previous *Summary
	var err error
	if m.summaries != nil {
		previous, err = m.summaries.LoadSummary(ctx, req.SessionID)
		if err != nil {
			return nil, err
		}
	}
	after, revision := int64(0), int64(0)
	if previous != nil {
		if previous.CoveredThroughSeq <= 0 || previous.CoveredThroughID == "" {
			return nil, ErrInvalidCursor
		}
		after, revision = previous.CoveredThroughSeq, previous.Revision
	}
	end, err := m.messages.LastSequence(ctx, req.SessionID)
	if err != nil {
		return nil, err
	}
	if end < after {
		return nil, ErrInvalidCursor
	}
	records, err := m.messages.LoadMessages(ctx, req.SessionID, HistoryQuery{AfterSeq: after, ThroughSeq: end})
	if err != nil {
		return nil, err
	}
	if int64(len(records)) != end-after {
		return nil, fmt.Errorf("%w: incomplete snapshot range", ErrInvalidHistory)
	}
	for i, r := range records {
		if r.Seq != after+int64(i)+1 {
			return nil, ErrInvalidHistory
		}
	}
	sizes, err := turnSizes(records)
	if err != nil {
		return nil, err
	}
	fixed, err := m.count(ctx, assemble(req, nil, nil))
	if err != nil {
		return nil, err
	}
	if !m.fits(fixed) {
		return nil, fmt.Errorf("%w: prompts, tools and current input alone exceed budget", ErrBudgetExceeded)
	}
	input := assemble(req, previous, records)
	usage, err := m.count(ctx, input)
	if err != nil {
		return nil, err
	}
	originalUsage := usage
	withinCap := func(n int) bool { return m.cfg.MaxRawMessages == 0 || n <= m.cfg.MaxRawMessages }
	if !m.triggered(usage) && withinCap(len(records)) {
		return result(input, usage, records, previous, 0)
	}
	var fallback *PrepareResult
	// RecentTurns is a target when compression triggers. Always retain newest stored turn.
	for keep := min(m.cfg.RecentTurns, len(sizes)); keep >= 1; keep-- {
		cut := 0
		for _, n := range sizes[:len(sizes)-keep] {
			cut += n
		}
		if cut == 0 {
			continue
		}
		tail := records[cut:]
		if !withinCap(len(tail)) {
			continue
		}
		base, err := m.count(ctx, assemble(req, nil, tail))
		if err != nil {
			return nil, err
		}
		if !m.fits(base) {
			continue
		}
		next := previous
		if m.cfg.AutoSummary {
			next, err = m.generate(ctx, previous, records[:cut], req.Model)
			if err != nil {
				return nil, err
			}
		}
		input = assemble(req, next, tail)
		usage, err = m.count(ctx, input)
		if err != nil {
			return nil, err
		}
		if !m.fits(usage) {
			continue
		}
		candidate, err := result(input, usage, tail, next, cut)
		if err != nil {
			return nil, err
		}
		if fallback == nil {
			fallback = candidate
		}
		if m.target(usage) {
			fallback = candidate
			break
		}
	}
	// Trigger is a soft watermark. A protected suffix may fit the hard budget but not target.
	if fallback == nil {
		if m.fits(originalUsage) && withinCap(len(records)) {
			return result(assemble(req, previous, records), originalUsage, records, previous, 0)
		}
		return nil, fmt.Errorf("%w: cannot preserve newest complete turn", ErrBudgetExceeded)
	}
	if m.cfg.AutoSummary {
		if err := m.summaries.SaveSummary(ctx, req.SessionID, *fallback.Summary, revision); err != nil {
			return nil, err
		}
	}
	return fallback, nil
}

func (m *ContextManager) UpdateSummary(ctx context.Context, sessionID, throughID, modelName string) (*Summary, error) {
	if m.messages == nil || m.summaries == nil || m.summarizer == nil {
		return nil, fmt.Errorf("summary dependencies missing")
	}
	previous, err := m.summaries.LoadSummary(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	after, revision := int64(0), int64(0)
	if previous != nil {
		if previous.CoveredThroughID == throughID {
			return previous, nil
		}
		after, revision = previous.CoveredThroughSeq, previous.Revision
	}
	end, err := m.messages.LastSequence(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	rs, err := m.messages.LoadMessages(ctx, sessionID, HistoryQuery{AfterSeq: after, ThroughSeq: end})
	if err != nil {
		return nil, err
	}
	n := -1
	for i, r := range rs {
		if r.ID == throughID {
			n = i + 1
			break
		}
	}
	if n < 0 {
		return nil, ErrInvalidCursor
	}
	rs = rs[:n]
	if _, err := turnSizes(rs); err != nil {
		return nil, err
	}
	next, err := m.generate(ctx, previous, rs, modelName)
	if err != nil {
		return nil, err
	}
	if err := m.summaries.SaveSummary(ctx, sessionID, *next, revision); err != nil {
		return nil, err
	}
	return next, nil
}
