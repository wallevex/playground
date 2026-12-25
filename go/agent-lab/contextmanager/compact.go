package contextmanager

import (
	"context"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/schema"
)

// Compact 在每次模型调用前检查完整输入。只改写运行时消息，不访问 Store，不推进会话摘要。
func (m *ContextManager) Compact(ctx context.Context, req CompactRequest) (*CompactResult, error) {
	input, active := req.Input, req.ActiveTurnStart
	msgs := input.Messages
	if active < 0 || active >= len(msgs) || msgs[active] == nil || msgs[active].Role != schema.User {
		return nil, fmt.Errorf("ActiveTurnStart must point to the active user message")
	}
	if err := validateMessages(msgs); err != nil {
		return nil, err
	}
	usage, err := m.count(ctx, input)
	if err != nil {
		return nil, err
	}
	result := &CompactResult{Messages: msgs, Usage: usage}
	if !m.triggered(usage) {
		return result, nil
	}

	// 尾部连续 Tool 消息是刚返回的整组结果，优先留给模型阅读。
	fresh := len(msgs)
	for fresh > active && msgs[fresh-1].Role == schema.Tool {
		fresh--
	}
	input.Messages = append([]*schema.Message(nil), msgs...)
	// 优先精简已消费的结果，尽可能保留刚返回的整组原文。
	if err := m.reduceTools(ctx, input, result, input.Messages[:fresh], previewOld); err != nil {
		return nil, err
	}
	usage = result.Usage
	if m.triggered(usage) && m.summarizer != nil {
		candidate, cut, err := m.compactHistory(ctx, input, active)
		if err != nil {
			return nil, err
		}
		if cut > 0 {
			after, err := m.count(ctx, candidate)
			if err != nil {
				return nil, err
			}
			if after.TotalTokens < usage.TotalTokens {
				input, usage = candidate, after
				result.RemovedMessages = cut
			}
		}
	}
	// 新工具结果可能挤掉摘要的空间。只移除历史摘要，保留活跃轮次。
	if !m.fits(usage) {
		activeLen := len(msgs) - active
		for i, msg := range input.Messages[:len(input.Messages)-activeLen] {
			if !isSummary(msg) {
				continue
			}
			input.Messages = replaceRange(input.Messages, i, i+1, nil)
			result.RemovedMessages++
			usage, err = m.count(ctx, input)
			if err != nil {
				return nil, err
			}
			break
		}
	}
	result.Messages, result.Usage = input.Messages, usage
	if !m.fits(result.Usage) {
		// 历史压缩可能改变消息下标，最新工具组仍位于末尾。
		start := len(input.Messages) - (len(msgs) - fresh)
		if err := m.reduceTools(ctx, input, result, input.Messages[start:], previewFresh); err != nil {
			return nil, err
		}
	}
	if !m.fits(result.Usage) {
		// 预览仍然放不下时，从最早的工具结果开始改为原文引用。
		if err := m.reduceTools(ctx, input, result, input.Messages, referenceOnly); err != nil {
			return nil, err
		}
	}
	if !m.fits(result.Usage) {
		return nil, ErrBudgetExceeded
	}
	return result, nil
}

// compactHistory 临时合并旧摘要和历史前缀，保留提示词与活跃轮次。
func (m *ContextManager) compactHistory(ctx context.Context, input ModelContext, active int) (ModelContext, int, error) {
	msgs := input.Messages
	start := 0
	for start < active && (msgs[start].Role == schema.System || string(msgs[start].Role) == "developer") {
		start++
	}
	var previous string
	if start < active && isSummary(msgs[start]) {
		previous = strings.TrimPrefix(msgs[start].Content, summaryLabel)
		input.Messages = replaceRange(msgs, start, start+1, nil)
		active--
	}
	cut, err := m.historyCut(ctx, input, start, active, m.cfg.SummaryMaxTokens)
	if err != nil || cut == 0 {
		return input, 0, err
	}
	text, err := m.summarize(ctx, previous, input.Messages[start:start+cut], input.Model)
	if summaryTooLong(err) {
		// 摘要无法容纳时只裁剪历史，本轮用户消息和工具调用组保持完整。
		input.Messages = replaceRange(input.Messages, start, start+cut, nil)
		return input, cut, nil
	}
	if err != nil {
		return input, 0, err
	}
	input.Messages = replaceRange(input.Messages, start, start+cut, SummaryMessage(text))
	return input, cut, nil
}
