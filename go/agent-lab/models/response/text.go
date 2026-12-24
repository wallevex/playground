// Package response 校验主模型和摘要模型的最终文本输出。
package response

import (
	"fmt"
	"strings"

	"github.com/cloudwego/eino/schema"
)

// TextError 保留模型的结束原因和本次请求的实际输出上限，不包含回复正文。
type TextError struct {
	Purpose      string
	FinishReason string
	MaxTokens    int
}

func (e *TextError) Error() string {
	if e.FinishReason == "" {
		return e.Purpose + "未返回有效文本"
	}
	return fmt.Sprintf("%s未完成（finish_reason=%s，输出上限 %d tokens）", e.Purpose, e.FinishReason, e.MaxTokens)
}

func ValidateText(msg *schema.Message, purpose string, maxTokens int) error {
	// 被截断或过滤时正文也可能为空，优先报告明确的结束原因。
	if msg != nil && msg.ResponseMeta != nil {
		if reason := msg.ResponseMeta.FinishReason; reason != "" && reason != "stop" {
			return &TextError{purpose, reason, maxTokens}
		}
	}
	if msg == nil || msg.Role != schema.Assistant || len(msg.ToolCalls) != 0 || strings.TrimSpace(msg.Content) == "" {
		return &TextError{purpose, "", maxTokens}
	}
	return nil
}
