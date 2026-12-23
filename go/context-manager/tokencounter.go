package contextmanager

import "context"

// TokenCounter 可以替换为模型对应的分词器。
type TokenCounter interface {
	// Count 统计本次请求中消息和工具定义占用的输入 Token。
	Count(ctx context.Context, input ModelContext) (TokenUsage, error)
}

// TokenUsage 给出预算判断使用的总数及其组成。
type TokenUsage struct {
	MessageTokens int
	ToolTokens    int
	TotalTokens   int
	Estimated     bool // 使用近似计数时为 true。
}
