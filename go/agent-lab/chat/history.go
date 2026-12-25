package chat

import (
	"context"
	"slices"

	"github.com/cloudwego/eino/schema"
	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
	"github.com/wallevex/playground/go/agent-lab/models/response"
)

const omittedReply = "[该轮回复未完成，已省略。]"

// ModelHistory 只改变 ContextManager 读到的历史。页面回显和写入仍使用原始 Store。
func ModelHistory(store cm.Store) cm.Store {
	return modelHistory{store}
}

type modelHistory struct{ cm.Store }

func (h modelHistory) LoadHistory(ctx context.Context, id string) (*cm.Summary, []cm.Record, error) {
	summary, rows, err := h.Store.LoadHistory(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	// 仅替换轮末回答，保留原始 ID、摘要游标、用户问题及工具调用和结果的配对。
	var filtered []cm.Record
	for i, row := range rows {
		if i+1 < len(rows) && rows[i+1].TurnID == row.TurnID {
			continue
		}
		msg := row.Message
		if msg == nil || msg.Role != schema.Assistant || len(msg.ToolCalls) != 0 {
			continue
		}
		if response.ValidateText(msg, "历史回复", 0) == nil && checkCompleteness(msg.Content) == nil {
			continue
		}
		if filtered == nil {
			filtered = slices.Clone(rows)
		}
		filtered[i].Message = schema.AssistantMessage(omittedReply, nil)
	}
	if filtered != nil {
		rows = filtered
	}
	return summary, rows, nil
}
