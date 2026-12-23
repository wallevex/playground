package contextmanager

import (
	"context"
	"fmt"

	"github.com/cloudwego/eino/schema"
)

// validateMessages 校验每组工具调用及结果，允许并行结果乱序返回。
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

// ValidateTurn 校验已设置 TurnID 的记录是否恰好组成一个完整轮次。
func ValidateTurn(records []Record) error {
	sizes, err := turnSizes(records)
	if err != nil {
		return err
	}
	if len(sizes) != 1 {
		return fmt.Errorf("%w: expected one complete turn", ErrInvalidHistory)
	}
	return nil
}

// turnSizes 按显式 TurnID 校验历史，确保每轮从用户问题开始，到最终回复结束。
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

// replaceRange 返回仅替换 [start,end) 的新消息列表，不修改输入切片。
func replaceRange(msgs []*schema.Message, start, end int, replacement *schema.Message) []*schema.Message {
	out := make([]*schema.Message, 0, len(msgs)-(end-start)+1)
	out = append(out, msgs[:start]...)
	if replacement != nil {
		out = append(out, replacement)
	}
	return append(out, msgs[end:]...)
}

// historyCut 预留新摘要空间，选择预算内最长的近期完整轮次。返回需移出的原文条数。
// [start,end) 只含历史原文，前后固定内容和工具定义均参与计数。
func (m *ContextManager) historyCut(ctx context.Context, input ModelContext, start, end, reserve int) (int, error) {
	var starts []int
	for i := start; i < end; i++ {
		if input.Messages[i].Role == schema.User {
			starts = append(starts, i)
		}
	}
	target := int(float64(m.cfg.Budget.InputBudget())*m.cfg.Budget.TargetRatio) - reserve
	// 按轮次边界二分，避免对长会话每加一轮就重新计算全部消息。
	lo, hi := 0, len(starts)
	for lo < hi {
		mid := lo + (hi-lo)/2
		first := starts[mid]
		candidate := input
		candidate.Messages = replaceRange(input.Messages, start, first, nil)
		usage, err := m.count(ctx, candidate)
		if err != nil {
			return 0, err
		}
		if usage.TotalTokens > target {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo == len(starts) {
		return end - start, nil
	}
	return starts[lo] - start, nil
}
