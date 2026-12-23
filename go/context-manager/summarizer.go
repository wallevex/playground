package contextmanager

import (
	"context"

	"github.com/cloudwego/eino/schema"
)

// Summarizer 负责提取要点，消息范围由调用方确定。
type Summarizer interface {
	// Summarize 合并旧摘要和新增消息，只返回摘要正文，不更新存储。
	Summarize(ctx context.Context, req SummarizeRequest) (string, error)
}

// SummarizeRequest 描述要合并的历史和摘要正文的输出上限。
type SummarizeRequest struct {
	Previous        string
	Messages        []*schema.Message
	MaxOutputTokens int // 只计算正文，主模型的消息包装由 ContextManager 处理。
}
