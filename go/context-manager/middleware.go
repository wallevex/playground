package contextmanager

import (
	"context"
	"fmt"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"
)

// Middleware 将 Eino 当前消息交给 Compact。由 NewMiddleware 创建，并在注册前设置可选回调。
type Middleware struct {
	*adk.BaseChatModelAgentMiddleware
	manager   *ContextManager
	modelName string
	// OnCompact 仅在消息改变后调用。运行方可按 ctx 中的执行标识记录消息替换事件。
	// 结果只读，返回错误时中止本次模型调用。该事件不包含执行检查点。
	OnCompact func(ctx context.Context, result CompactResult) error
}

// NewMiddleware 为指定模型创建中间件，注册到 ChatModelAgentConfig.Handlers。
func NewMiddleware(manager *ContextManager, modelName string) (*Middleware, error) {
	if manager == nil {
		return nil, fmt.Errorf("ContextManager required")
	}
	return &Middleware{BaseChatModelAgentMiddleware: &adk.BaseChatModelAgentMiddleware{}, manager: manager, modelName: modelName}, nil
}

// BeforeModelRewriteState 在每次调用模型前检查预算，回调成功后把新消息返回给 Eino。
func (h *Middleware) BeforeModelRewriteState(ctx context.Context, state *adk.ChatModelAgentState, _ *adk.ModelContext) (context.Context, *adk.ChatModelAgentState, error) {
	if state == nil {
		return ctx, nil, fmt.Errorf("missing Agent state")
	}
	active := -1
	for i := len(state.Messages) - 1; i >= 0; i-- {
		msg := state.Messages[i]
		if msg != nil && msg.Role == schema.User && !isSummary(msg) {
			active = i
			break
		}
	}
	result, err := h.manager.Compact(ctx, CompactRequest{
		Input:           ModelContext{Model: h.modelName, Messages: state.Messages, Tools: state.ToolInfos, DeferredTools: state.DeferredToolInfos},
		ActiveTurnStart: active,
	})
	if err != nil {
		return ctx, nil, err
	}
	if !result.Changed() {
		return ctx, state, nil
	}
	if h.OnCompact != nil {
		if err = h.OnCompact(ctx, *result); err != nil {
			return ctx, nil, err
		}
	}
	next := *state
	next.Messages = result.Messages
	return ctx, &next, nil
}
