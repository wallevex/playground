package main

import (
	"time"

	"github.com/cloudwego/eino/schema"

	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
	"github.com/wallevex/playground/go/agent-lab/contextmanager/counters/qwen"
	"github.com/wallevex/playground/go/agent-lab/contextmanager/summarizers/llm"
)

// 示例的非敏感配置。分词文件路径相对于 agent-lab 模块根目录。
const (
	modelName        = qwen.FlashModel
	tokenizerPath    = "models/tokenizer.json"
	dashScopeBaseURL = "https://dashscope.aliyuncs.com/compatible-mode/v1"
	modelTimeout     = 60 * time.Second
	runTimeout       = 3 * time.Minute

	// 启动参数的默认值，可用 -migrate、-session 覆盖。
	defaultMigrate = true
	defaultSession = "" // 留空时每次生成新会话 ID。
	seedTurns      = 12 // 仅在空会话中写入 conversation.go 中的前几轮。
)

// 让较早的咨询进入摘要，同时为最近的报告和亲子对话保留原文。
var managerConfig = cm.Config{
	Budget: cm.BudgetConfig{
		ContextWindow:        2048,
		MaxOutputTokens:      384,
		ReservedTokens:       128,
		CompressionThreshold: 0.85,
		TargetRatio:          0.70,
	},
	AutoSummary:        true,
	SummaryMaxTokens:   256,
	ToolResultMaxRunes: 4000, // 仅 Compact 使用，本示例只调用 Prepare。
}

// 在线摘要器的输入预算包含摘要指令和序列化后的历史消息。
var summaryConfig = llm.Config{
	Model:           modelName,
	MaxInputTokens:  3000,
	MaxOutputTokens: 512,
}

func prepareRequest(sessionID string, report *schema.ToolInfo) cm.PrepareRequest {
	return cm.PrepareRequest{
		SessionID: sessionID,
		Model:     modelName,
		Prompts: []*schema.Message{
			schema.SystemMessage("你是家长的学习陪伴助手。查询成绩时使用学习报告工具，区分报告记录和家长观察。给出具体、温和的建议，避免给孩子贴标签。历史摘要仅供参考。"),
		},
		Current: schema.UserMessage("明天开家长会，我只有两分钟跟数学老师聊。结合这两次小测和我们在家的尝试，我先说什么，再问哪两个问题？"),
		Tools:   []*schema.ToolInfo{report},
	}
}
