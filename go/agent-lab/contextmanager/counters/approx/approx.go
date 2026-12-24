package approx

import (
	"context"
	"encoding/json"
	"unicode/utf8"

	"github.com/cloudwego/eino/schema"
	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
)

var _ cm.TokenCounter = Counter{}

// Counter 根据序列化字符数估算输入用量。
type Counter struct{}

// Count 估算消息和工具定义的 Token，结果标记为 Estimated。
func (Counter) Count(ctx context.Context, in cm.ModelContext) (cm.TokenUsage, error) {
	if err := ctx.Err(); err != nil {
		return cm.TokenUsage{}, err
	}
	count := func(v any) (int, error) { b, e := json.Marshal(v); return (utf8.RuneCount(b) + 2) / 3, e }
	msgs, err := count(in.Messages)
	if err != nil {
		return cm.TokenUsage{}, err
	}
	tools, err := count(struct{ Tools, Deferred []*schema.ToolInfo }{in.Tools, in.DeferredTools})
	if err != nil {
		return cm.TokenUsage{}, err
	}
	msgs += 4 * len(in.Messages)
	return cm.TokenUsage{MessageTokens: msgs, ToolTokens: tools, TotalTokens: msgs + tools, Estimated: true}, nil
}
