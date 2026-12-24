package main

import (
	"time"

	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
	"github.com/wallevex/playground/go/agent-lab/contextmanager/counters/qwen"
	"github.com/wallevex/playground/go/agent-lab/contextmanager/summarizers/llm"
)

const (
	modelName       = qwen.FlashModel
	baseURL         = "https://dashscope.aliyuncs.com/compatible-mode/v1"
	tokenizerPath   = "models/tokenizer.json"
	modelTimeout    = 60 * time.Second
	turnTimeout     = 3 * time.Minute
	previewMessages = 12
)

var managerConfig = cm.Config{
	Budget: cm.BudgetConfig{
		ContextWindow:        2304, // 演示用：输入 1024 + 输出 1024 + 安全余量 256。
		MaxOutputTokens:      1024,
		ReservedTokens:       256,
		CompressionThreshold: 0.85,
		TargetRatio:          0.70,
	},
	AutoSummary:        true,
	SummaryMaxTokens:   128,
	ToolResultMaxRunes: 4000,
}

var summaryConfig = llm.Config{Model: modelName, MaxInputTokens: 24000, MaxOutputTokens: 512}
