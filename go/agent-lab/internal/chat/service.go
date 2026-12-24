// Package chat 负责完整轮次的执行与持久化，供终端和其他界面复用。
package chat

import (
	"context"
	"crypto/rand"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/wallevex/playground/go/agent-lab/agent"
	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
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

// Ask 只追加本轮原始事件，不回写 Prepare 和 Compact 生成的上下文视图。
func (s *Service) Ask(ctx context.Context, sessionID, question string, onTool func(schema.ToolCall)) (string, error) {
	user := schema.UserMessage(question)
	prepared, err := s.manager.Prepare(ctx, cm.PrepareRequest{
		SessionID: sessionID, Model: s.modelName, Current: user, Prompts: s.prompts, Tools: s.tools,
	})
	if err != nil {
		return "", fmt.Errorf("准备上下文失败: %w", err)
	}
	turnID := rand.Text()
	records := []cm.Record{{ID: turnID + "-0", TurnID: turnID, Message: user}}
	events := s.runner.Run(ctx, prepared.Context.Messages, adk.WithChatModelOptions([]model.Option{model.WithMaxTokens(s.maxOutput)}))
	for {
		event, ok := events.Next()
		if !ok {
			break
		}
		if event.Err != nil {
			return "", event.Err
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
		return "", err
	}
	last := records[len(records)-1].Message
	if strings.TrimSpace(last.Content) == "" {
		return "", fmt.Errorf("模型未返回文本回复")
	}
	if meta := last.ResponseMeta; meta != nil && meta.FinishReason != "" && meta.FinishReason != "stop" {
		return "", fmt.Errorf("回复未完成（%s），本轮未保存", meta.FinishReason)
	}
	if err := s.store.AppendTurn(ctx, sessionID, turnID, records); err != nil {
		return "", fmt.Errorf("保存本轮对话失败: %w", err)
	}
	return last.Content, nil
}
