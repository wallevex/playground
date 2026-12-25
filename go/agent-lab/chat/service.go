// Package chat 负责完整轮次的执行与持久化，供终端和其他界面复用。
package chat

import (
	"context"
	"crypto/rand"
	"fmt"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/wallevex/playground/go/agent-lab/agent"
	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
	"github.com/wallevex/playground/go/agent-lab/models/response"
)

type Service struct {
	manager   *cm.ContextManager
	store     cm.Store
	runner    *adk.Runner
	modelName string
	maxOutput int
	prompts   []*schema.Message
	tools     []*schema.ToolInfo
}

func New(ctx context.Context, chatModel model.ToolCallingChatModel, modelName string, maxOutput int, manager *cm.ContextManager, store cm.Store) (*Service, error) {
	cfg, err := agent.NewConfig(ctx, chatModel)
	if err != nil {
		return nil, err
	}
	mw, err := cm.NewMiddleware(manager, modelName)
	if err != nil {
		return nil, err
	}
	cfg.Handlers = append(cfg.Handlers, mw)
	s := &Service{manager: manager, store: store, modelName: modelName, maxOutput: maxOutput}
	// 提示词只由 Prepare 加入一次，预算和模型共用同一组工具。
	s.prompts = []*schema.Message{schema.SystemMessage(cfg.Instruction)}
	cfg.Instruction = ""
	for _, t := range cfg.ToolsConfig.ToolsNodeConfig.Tools {
		info, err := t.Info(ctx)
		if err != nil {
			return nil, err
		}
		s.tools = append(s.tools, info)
	}
	assistant, err := adk.NewChatModelAgent(ctx, cfg)
	if err != nil {
		return nil, err
	}
	s.runner = adk.NewRunner(ctx, adk.RunnerConfig{Agent: assistant})
	return s, nil
}

// Status 与 Ask 使用相同的模型、提示词和工具定义。
func (s *Service) Status(ctx context.Context, sessionID string) (cm.ContextStatus, error) {
	return s.manager.Status(ctx, sessionID, cm.ModelContext{
		Model: s.modelName, Messages: s.prompts, Tools: s.tools,
	})
}

// TurnError 标记失败阶段，保留底层错误供调用方用 errors.Is/As 判断。
type TurnError struct {
	Stage string
	Err   error
}

func (e *TurnError) Error() string { return e.Stage + "失败: " + e.Err.Error() }
func (e *TurnError) Unwrap() error { return e.Err }

// Ask 只追加本轮原始事件，不回写 Prepare 和 Compact 生成的上下文视图。
func (s *Service) Ask(ctx context.Context, sessionID, question string, onTool func(schema.ToolCall)) (string, error) {
	user := schema.UserMessage(question)
	prepared, err := s.manager.Prepare(ctx, cm.PrepareRequest{
		SessionID: sessionID, Model: s.modelName, Current: user, Prompts: s.prompts, Tools: s.tools,
	})
	if err != nil {
		return "", &TurnError{"准备上下文", err}
	}
	turnID := rand.Text()
	records := []cm.Record{{ID: turnID + "-0", TurnID: turnID, Message: user}}
	input := prepared.Context.Messages
	for attempt := 0; ; attempt++ {
		events := s.runner.Run(ctx, input, adk.WithChatModelOptions([]model.Option{model.WithMaxTokens(s.maxOutput)}))
		for {
			event, ok := events.Next()
			if !ok {
				break
			}
			if event.Err != nil {
				return "", &TurnError{"执行 Agent", event.Err}
			}
			if event.Output == nil || event.Output.MessageOutput == nil {
				continue
			}
			msg := event.Output.MessageOutput.Message
			if msg == nil {
				continue
			}
			if onTool != nil {
				for _, call := range msg.ToolCalls {
					onTool(call)
				}
			}
			records = append(records, cm.Record{ID: fmt.Sprintf("%s-%d", turnID, len(records)), TurnID: turnID, Message: msg})
		}
		if err := cm.ValidateTurn(records); err != nil {
			return "", &TurnError{"校验本轮消息", err}
		}
		last := records[len(records)-1].Message
		issue := response.ValidateText(last, "回复", s.maxOutput)
		stage := "生成回复"
		if issue == nil {
			issue = checkReply(prepared.Context.Messages, records)
			stage = "校验回复"
		}
		if issue == nil {
			break
		}
		hint := retryHint(issue)
		if hint == "" {
			return "", &TurnError{stage, issue}
		}
		logRejectedReply(last, issue, attempt)
		if attempt != 0 {
			return "", &TurnError{stage, issue}
		}
		// 丢弃未通过校验的草稿，保留本轮已执行的调用与结果。纠正提示不写入历史。
		records = records[:len(records)-1]
		input = append([]*schema.Message(nil), prepared.Context.Messages...)
		input[0] = schema.SystemMessage(input[0].Content + "\n" + hint)
		for _, r := range records[1:] {
			input = append(input, r.Message)
		}
	}
	if err := s.store.AppendTurn(ctx, sessionID, turnID, records); err != nil {
		return "", &TurnError{"保存本轮对话", err}
	}
	return records[len(records)-1].Message.Content, nil
}
