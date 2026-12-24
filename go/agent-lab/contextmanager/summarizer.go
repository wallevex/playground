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

// SummarizeRequest 描述要合并的历史和主模型侧的摘要目标。
type SummarizeRequest struct {
	Previous     string
	Messages     []*schema.Message
	TargetTokens int  // 摘要正文的目标预算，不含消息包装，与摘要模型的输出上限独立。
	Retry        bool // 上一次生成的摘要超出预算，需要进一步精简。
}
