package contextmanager

import (
	"context"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/schema"
)

// 使用元数据区分摘要和真实用户问题，避免将旧摘要当成独立对话轮次。
const summaryKey = "contextmanager.summary"
const summaryLabel = "[历史摘要，仅作为背景资料]\n"

func isSummary(msg *schema.Message) bool { return msg.Extra[summaryKey] == true }

// SummaryMessage 将摘要正文包装为主模型输入。
func SummaryMessage(text string) *schema.Message {
	msg := schema.UserMessage(summaryLabel + text)
	msg.Extra = map[string]any{summaryKey: true}
	return msg
}

// generate 仅为持久历史生成覆盖位置和版本。
func (m *ContextManager) generate(ctx context.Context, previous *Summary, records []Record, model string) (*Summary, error) {
	next := &Summary{Revision: 1}
	if previous != nil {
		next.Text = previous.Text
		next.Revision = previous.Revision + 1
	}
	messages := make([]*schema.Message, len(records))
	for i, r := range records {
		messages[i] = r.Message
	}
	text, err := m.summarize(ctx, next.Text, messages, model)
	if err != nil {
		return nil, err
	}
	last := records[len(records)-1]
	next.Text, next.CoveredThroughID, next.CoveredThroughSeq = text, last.ID, last.Seq
	return next, nil
}

// summarize 扣除主模型的消息包装开销，再按实际渲染结果校验预算。
func (m *ContextManager) summarize(ctx context.Context, previous string, msgs []*schema.Message, model string) (string, error) {
	measure := func(text string) (TokenUsage, error) {
		return m.count(ctx, ModelContext{Model: model, Messages: []*schema.Message{SummaryMessage(text)}})
	}
	overhead, err := measure("")
	if err != nil {
		return "", err
	}
	// InputBudget 已扣除主模型的输出空间和安全余量。
	budget := min(m.cfg.SummaryMaxTokens, m.cfg.Budget.InputBudget())
	limit := budget - overhead.TotalTokens
	if limit <= 0 {
		return "", fmt.Errorf("%w: no room for summary text", ErrBudgetExceeded)
	}

	// 两个模型的分词方式可能不同。超限时保留原始资料，收紧正文上限重试一次。
	for attempt := 0; attempt < 2; attempt++ {
		text, err := m.summarizer.Summarize(ctx, SummarizeRequest{
			Previous: previous, Messages: msgs, MaxOutputTokens: limit,
		})
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(text) == "" {
			return "", fmt.Errorf("empty summary")
		}
		usage, err := measure(text)
		if err != nil {
			return "", err
		}
		if usage.TotalTokens <= budget {
			return text, nil
		}
		if limit == 1 {
			break
		}
		limit = max(1, limit-(usage.TotalTokens-budget))
	}
	return "", fmt.Errorf("%w: summary too large", ErrBudgetExceeded)
}
