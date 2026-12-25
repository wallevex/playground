package contextmanager

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/schema"
	"github.com/wallevex/playground/go/agent-lab/models/response"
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
	target := budget - overhead.TotalTokens
	if target <= 0 {
		return "", fmt.Errorf("%w: no room for summary text", ErrBudgetExceeded)
	}

	// 用主模型的计数器验收。超限时保留原始资料，收紧正文目标重试一次。
	var used int
	var candidate string
	for attempt := 0; attempt < 2; attempt++ {
		text, err := m.summarizer.Summarize(ctx, SummarizeRequest{
			Previous: previous, Messages: msgs, TargetTokens: target, Retry: attempt > 0,
		})
		// 模型触顶时没有完整正文可验收。首次触顶仍走精简重试；
		// 若第二次触顶，只从第一次完整生成的候选中按句裁剪。
		if summaryTruncated(err) {
			if attempt == 0 {
				target = max(1, target/2)
				continue
			}
			if candidate != "" {
				break
			}
		}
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
		used = usage.TotalTokens
		if used <= budget {
			return text, nil
		}
		candidate = strings.TrimSpace(text)
		target = max(1, target-(used-budget))
	}
	// 重试仍超限时，从末尾逐句删除。只采用重新计数后能放下的完整句子。
	runes := []rune(candidate)
	for i := len(runes) - 2; i >= 0; i-- {
		if !strings.ContainsRune("。！？!?\n", runes[i]) && !(runes[i] == '.' && runes[i+1] == ' ') {
			continue
		}
		prefix := strings.TrimSpace(string(runes[:i+1]))
		usage, err := measure(prefix)
		if err != nil {
			return "", err
		}
		if usage.TotalTokens <= budget {
			return prefix, nil
		}
	}
	return "", &SummaryBudgetError{Used: used, Limit: budget}
}

// 仅在自动压缩时允许跳过放不下的摘要。其他模型、存储和取消错误仍向上传递。
func summaryTooLong(err error) bool {
	return errors.Is(err, ErrBudgetExceeded) || summaryTruncated(err)
}

func summaryTruncated(err error) bool {
	var output *response.TextError
	return errors.As(err, &output) && output.FinishReason == "length"
}

// SummaryBudgetError 表示重试后整条摘要消息仍超过主模型的预算。
type SummaryBudgetError struct {
	Used, Limit int
}

func (e *SummaryBudgetError) Error() string {
	return fmt.Sprintf("重试后历史摘要仍占用 %d tokens，摘要预算为 %d tokens", e.Used, e.Limit)
}

func (e *SummaryBudgetError) Unwrap() error { return ErrBudgetExceeded }
