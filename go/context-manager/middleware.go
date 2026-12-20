package contextmanager

import (
	"context"
	"fmt"
	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"
)

// NewMiddleware installs per-model-call compaction, without reloading session
// history. Do not combine with another history compactor or runner session replay.
func NewMiddleware(manager *ContextManager, modelName string) (adk.ChatModelAgentMiddleware, error) {
	if manager == nil {
		return nil, fmt.Errorf("ContextManager required")
	}
	return &modelMiddleware{BaseChatModelAgentMiddleware: &adk.BaseChatModelAgentMiddleware{}, manager: manager, modelName: modelName}, nil
}

type modelMiddleware struct {
	*adk.BaseChatModelAgentMiddleware
	manager   *ContextManager
	modelName string
}

func (h *modelMiddleware) BeforeModelRewriteState(ctx context.Context, state *adk.ChatModelAgentState, _ *adk.ModelContext) (context.Context, *adk.ChatModelAgentState, error) {
	if state == nil {
		return ctx, nil, fmt.Errorf("missing Agent state")
	}
	active := -1
	for i, msg := range state.Messages {
		if msg != nil && msg.Role == schema.User {
			active = i
		}
	}
	r, err := h.manager.Compact(ctx, CompactRequest{Input: ModelContext{Model: h.modelName, Messages: state.Messages, Tools: state.ToolInfos, DeferredTools: state.DeferredToolInfos}, ActiveTurnStart: active})
	if err != nil {
		return ctx, nil, err
	}
	next := *state
	next.Messages = r.Context.Messages
	next.ToolInfos = r.Context.Tools
	next.DeferredToolInfos = r.Context.DeferredTools
	return ctx, &next, nil
}
