// Package contextmanager 为 Eino 准备模型输入，管理已完成对话的累计摘要。
package contextmanager

import (
	"errors"
	"fmt"
)

var (
	ErrBudgetExceeded = errors.New("context token budget exceeded")
	ErrInvalidHistory = errors.New("invalid message history")
	ErrInvalidCursor  = errors.New("invalid summary cursor")
	ErrConflict       = errors.New("concurrent or duplicate update")
)

// ContextManager 保存配置和依赖，同一实例可用于多个会话。
type ContextManager struct {
	cfg        Config
	store      Store
	summarizer Summarizer
	counter    TokenCounter
}

// New 校验配置并设置默认值。仅使用 Compact 时可省略 Store 并关闭 AutoSummary。
func New(cfg Config, store Store, summarizer Summarizer, counter TokenCounter) (*ContextManager, error) {
	if cfg.Budget.CompressionThreshold == 0 {
		cfg.Budget.CompressionThreshold = .85
	}
	if cfg.Budget.TargetRatio == 0 {
		cfg.Budget.TargetRatio = .7
	}
	if err := cfg.Budget.validate(); err != nil {
		return nil, err
	}
	if cfg.ToolResultMaxRunes == 0 {
		cfg.ToolResultMaxRunes = 4000
	}
	if cfg.ToolResultMaxRunes < 0 || cfg.SummaryMaxTokens < 0 || counter == nil {
		return nil, fmt.Errorf("invalid context configuration")
	}
	if cfg.AutoSummary && (summarizer == nil || store == nil || cfg.SummaryMaxTokens <= 0) {
		return nil, fmt.Errorf("auto summary requires store, summarizer and a summary budget")
	}
	return &ContextManager{cfg: cfg, store: store, summarizer: summarizer, counter: counter}, nil
}
