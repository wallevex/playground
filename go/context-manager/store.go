package contextmanager

import (
	"context"

	"github.com/cloudwego/eino/schema"
)

// Store 保存会话的原始消息和累计摘要。业务层和 ContextManager 共享同一个实例。
type Store interface {
	// LoadHistory 读取最新摘要和其后所有完整轮次，消息按 Seq 连续升序。无摘要时返回 nil。
	LoadHistory(ctx context.Context, sessionID string) (summary *Summary, records []Record, err error)
	// AppendTurn 由业务层在一轮对话完成后调用，原子写入该轮全部原始消息。
	// 调用方提供消息 ID，Seq 留零。存储按消息顺序分配会话内连续的 Seq。
	AppendTurn(ctx context.Context, sessionID, turnID string, records []Record) error
	// SaveSummary 首次写入时 next.Revision 为 1，之后须比已保存版本大 1。
	// 版本冲突或覆盖位置未推进时返回 ErrConflict。
	SaveSummary(ctx context.Context, sessionID string, next Summary) error
}

// Record 是一条原始消息。ID 在会话内唯一，Seq 由存储按写入顺序分配。
type Record struct {
	ID      string
	TurnID  string
	Seq     int64
	Message *schema.Message // 含 Assistant 的工具调用或 Tool 的执行结果。
}

// Summary 是单个会话的累计摘要，覆盖位置必须是完整轮次的末尾。
type Summary struct {
	Text              string
	CoveredThroughID  string
	CoveredThroughSeq int64
	Revision          int64 // 首次写入为 1，后续每次加 1。
}

// HistoryQuery 指定按 Seq 升序读取的区间 (AfterSeq, ThroughSeq]，Limit 为 0 时不限条数。
type HistoryQuery struct {
	AfterSeq, ThroughSeq int64
	Limit                int
}
