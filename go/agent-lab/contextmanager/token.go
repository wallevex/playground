package contextmanager

import (
	"context"
	"fmt"
)

func (m *ContextManager) count(ctx context.Context, input ModelContext) (TokenUsage, error) {
	if err := ctx.Err(); err != nil {
		return TokenUsage{}, err
	}
	u, err := m.counter.Count(ctx, input)
	if err != nil {
		return u, err
	}
	if u.TotalTokens < 0 || u.MessageTokens < 0 || u.ToolTokens < 0 {
		return u, fmt.Errorf("negative token count")
	}
	return u, nil
}
