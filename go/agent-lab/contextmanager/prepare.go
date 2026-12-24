package contextmanager

import (
	"context"
	"fmt"

	"github.com/cloudwego/eino/schema"
)

// Prepare 在新用户轮次开始前加载历史，选取连续原文，预算校验通过后才保存累计摘要。
func (m *ContextManager) Prepare(ctx context.Context, req PrepareRequest) (*PrepareResult, error) {
	if req.SessionID == "" || req.Current == nil || req.Current.Role != schema.User || len(req.Current.ToolCalls) > 0 || !validPrompts(req.Prompts) || m.store == nil {
		return nil, fmt.Errorf("invalid Prepare request or missing Store")
	}
	input := ModelContext{Model: req.Model, Tools: req.Tools, DeferredTools: req.DeferredTools}
	input.Messages = assemble(req, nil, nil)
	fixed, err := m.count(ctx, input)
	if err != nil {
		return nil, err
	}
	if !m.fits(fixed) {
		return nil, fmt.Errorf("%w: prompts, tools and current input alone exceed budget", ErrBudgetExceeded)
	}

	previous, records, err := m.loadHistory(ctx, req.SessionID)
	if err != nil {
		return nil, err
	}
	input.Messages = assemble(req, previous, records)
	usage, err := m.count(ctx, input)
	if err != nil {
		return nil, err
	}

	cut := 0
	next := previous
	if len(records) > 0 && m.triggered(usage) {
		// 更新摘要时先移出旧摘要，再为新摘要预留预算。仅裁剪时保留原摘要。
		plan, reserve := input, 0
		if m.cfg.AutoSummary {
			plan.Messages = assemble(req, nil, records)
			reserve = m.cfg.SummaryMaxTokens
		}
		end := len(plan.Messages) - 1
		cut, err = m.historyCut(ctx, plan, end-len(records), end, reserve)
		if err != nil {
			return nil, err
		}
		if cut > 0 && m.cfg.AutoSummary {
			next, err = m.generate(ctx, previous, records[:cut], req.Model)
			if summaryTooLong(err) {
				// 本轮只用近期完整轮次，不覆盖旧摘要，也不推进历史游标。
				next = nil
				cut, err = m.historyCut(ctx, plan, end-len(records), end, 0)
			}
			if err != nil {
				return nil, err
			}
		}
		original, before := input, usage
		input.Messages = assemble(req, next, records[cut:])
		usage, err = m.count(ctx, input)
		if err != nil {
			return nil, err
		}
		// 舍弃未节省空间的结果，避免无效推进摘要游标。
		if usage.TotalTokens >= before.TotalTokens {
			input, usage, next, cut = original, before, previous, 0
		}
	}
	// 当前问题很长时，即使摘要本身合规，整体输入也可能容不下它。
	if !m.fits(usage) && next != nil {
		next = nil
		input.Messages = assemble(req, nil, records[cut:])
		usage, err = m.count(ctx, input)
		if err != nil {
			return nil, err
		}
	}
	if !m.fits(usage) {
		return nil, ErrBudgetExceeded
	}
	if cut > 0 && m.cfg.AutoSummary && next != nil {
		if err = m.store.SaveSummary(ctx, req.SessionID, *next); err != nil {
			return nil, err
		}
	}
	result := &PrepareResult{Context: input, Usage: usage, Summary: next, RemovedMessages: cut, Compressed: cut > 0}
	for _, r := range records[cut:] {
		result.HistoryIDs = append(result.HistoryIDs, r.ID)
	}
	return result, nil
}

// UpdateSummary 手动将指定完整轮次及之前的未覆盖消息纳入摘要。重复指定当前末尾时直接返回。
func (m *ContextManager) UpdateSummary(ctx context.Context, sessionID, throughID, modelName string) (*Summary, error) {
	if m.store == nil || m.summarizer == nil {
		return nil, fmt.Errorf("summary dependencies missing")
	}
	previous, records, err := m.store.LoadHistory(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if previous != nil && previous.CoveredThroughID == throughID {
		return previous, nil
	}
	for i, r := range records {
		if r.ID != throughID {
			continue
		}
		if i+1 < len(records) && records[i+1].TurnID == r.TurnID {
			return nil, ErrInvalidCursor
		}
		prefix := records[:i+1]
		if _, err = turnSizes(prefix); err != nil {
			return nil, err
		}
		next, err := m.generate(ctx, previous, prefix, modelName)
		if err != nil {
			return nil, err
		}
		if err = m.store.SaveSummary(ctx, sessionID, *next); err != nil {
			return nil, err
		}
		return next, nil
	}
	return nil, ErrInvalidCursor
}

// Status 只读取已提交的历史。base 提供提示词和工具，不附加新问题，也不触发压缩。
func (m *ContextManager) Status(ctx context.Context, sessionID string, base ModelContext) (ContextStatus, error) {
	if sessionID == "" || m.store == nil || !validPrompts(base.Messages) {
		return ContextStatus{}, fmt.Errorf("invalid session, prompts or missing Store")
	}
	summary, records, err := m.loadHistory(ctx, sessionID)
	if err != nil {
		return ContextStatus{}, err
	}
	base.Messages = assembleHistory(base.Messages, summary, records)
	usage, err := m.count(ctx, base)
	if err != nil {
		return ContextStatus{}, err
	}
	return ContextStatus{Usage: usage, Budget: m.cfg.Budget}, nil
}

func (m *ContextManager) loadHistory(ctx context.Context, sessionID string) (*Summary, []Record, error) {
	summary, records, err := m.store.LoadHistory(ctx, sessionID)
	if err != nil {
		return nil, nil, err
	}
	if _, err := turnSizes(records); err != nil {
		return nil, nil, err
	}
	return summary, records, nil
}

// assemble 按提示词、摘要、近期原文、当前问题的顺序组装输入。
func assemble(req PrepareRequest, summary *Summary, records []Record) []*schema.Message {
	return append(assembleHistory(req.Prompts, summary, records), req.Current)
}

func assembleHistory(prompts []*schema.Message, summary *Summary, records []Record) []*schema.Message {
	msgs := make([]*schema.Message, 0, len(prompts)+len(records)+2)
	msgs = append(msgs, prompts...)
	if summary != nil {
		msgs = append(msgs, SummaryMessage(summary.Text))
	}
	for _, r := range records {
		msgs = append(msgs, r.Message)
	}
	return msgs
}
