package contextmanager

import "github.com/cloudwego/eino/schema"

// ModelContext 表示一次模型调用的输入。调用方应将消息和工具定义视为只读。
type ModelContext struct {
	Model         string
	Messages      []*schema.Message
	Tools         []*schema.ToolInfo
	DeferredTools []*schema.ToolInfo
}

// ContextStatus 是已提交会话在下一轮压缩前的用量快照。
type ContextStatus struct {
	Usage  TokenUsage
	Budget BudgetConfig
}

// PrepareRequest 是新用户轮次的输入。Current 尚未写入历史。
type PrepareRequest struct {
	SessionID     string
	Model         string
	Prompts       []*schema.Message
	Tools         []*schema.ToolInfo
	DeferredTools []*schema.ToolInfo
	Current       *schema.Message
}

// PrepareResult 包含可交给 Agent 的初始上下文及其历史来源。
type PrepareResult struct {
	Context         ModelContext
	Usage           TokenUsage
	HistoryIDs      []string // 保留的原始历史消息 ID，按时间升序。
	Summary         *Summary // 本次使用的持久摘要，可为空。
	RemovedMessages int
	Compressed      bool
}

// CompactRequest 直接使用运行中的完整模型输入。
type CompactRequest struct {
	Input           ModelContext
	ActiveTurnStart int // 本轮用户问题在 Messages 中的下标，本轮不会被整体摘要。
}

// CompactResult 仅描述本次运行的改写，工具定义保持原样。
type CompactResult struct {
	Messages           []*schema.Message // 可写回 Agent State，未改动的消息与输入共享，按只读使用。
	Usage              TokenUsage        // 改写后的输入用量。
	RemovedMessages    int               // 本次移出的历史原文条数。
	ToolResultsReduced int               // 本次精简或外置的工具结果数。
	ToolOriginals      map[string]string `json:"-"` // 首次改写时按引用保留原文，只供调用方使用。
}

// Changed 判断是否需要替换运行时消息或记录压缩事件。
func (r CompactResult) Changed() bool {
	return r.RemovedMessages > 0 || r.ToolResultsReduced > 0
}
