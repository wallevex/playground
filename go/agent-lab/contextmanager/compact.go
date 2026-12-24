package contextmanager

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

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
	result.ToolResultsReduced = shortenTools(input.Messages[:fresh], m.cfg.ToolResultMaxRunes)
	if result.ToolResultsReduced > 0 {
		usage, err = m.count(ctx, input)
		if err != nil {
			return nil, err
		}
	}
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
	if !m.fits(usage) && fresh < len(msgs) {
		// 若仍超硬上限，最后才缩减尚未阅读的新工具结果。
		freshCount := len(msgs) - fresh
		result.ToolResultsReduced += shortenTools(input.Messages[len(input.Messages)-freshCount:], m.cfg.ToolResultMaxRunes)
		usage, err = m.count(ctx, input)
		if err != nil {
			return nil, err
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
	if !m.fits(usage) {
		return nil, ErrBudgetExceeded
	}
	result.Messages, result.Usage = input.Messages, usage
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

// shortenTools 仅复制被改写的消息，保留调用 ID。结构化结果交给工具自身筛选字段。
func shortenTools(messages []*schema.Message, limit int) int {
	const marker = "\n[工具结果已截短]"
	n := 0
	for i, msg := range messages {
		if msg.Role != schema.Tool || utf8.RuneCountInString(msg.Content)-utf8.RuneCountInString(marker) <= limit {
			continue
		}
		if strings.HasSuffix(msg.Content, marker) || json.Valid([]byte(msg.Content)) {
			continue
		}
		reduced := *msg
		reduced.Content = string([]rune(msg.Content)[:limit]) + marker
		messages[i] = &reduced
		n++
	}
	return n
}
