package contextmanager

import (
	"fmt"
	"math"
)

// Config 控制主模型的上下文预算和历史选择。
type Config struct {
	Budget             BudgetConfig
	AutoSummary        bool // Prepare 是否自动更新持久摘要。
	SummaryMaxTokens   int  // 主模型中整条摘要消息的预算，包含标签和消息格式。
	ToolResultMaxRunes int  // 超过压缩水位时，单条工具文本截短至此长度，默认 4000。
}

// BudgetConfig 定义模型窗口和压缩水位。两个比例都以可用输入预算为基数。
type BudgetConfig struct {
	ContextWindow        int
	MaxOutputTokens      int
	ReservedTokens       int
	CompressionThreshold float64 // 默认 0.85，超过后触发压缩。
	TargetRatio          float64 // 默认 0.70，压缩后的软目标。
}

// InputBudget 从窗口中扣除输出空间和安全余量，返回输入硬上限。
func (b BudgetConfig) InputBudget() int {
	return b.ContextWindow - b.MaxOutputTokens - b.ReservedTokens
}

func (b BudgetConfig) validate() error {
	if b.ContextWindow <= 0 || b.MaxOutputTokens < 0 || b.ReservedTokens < 0 || b.MaxOutputTokens >= b.ContextWindow || b.ReservedTokens >= b.ContextWindow-b.MaxOutputTokens {
		return fmt.Errorf("invalid model budget")
	}
	if math.IsNaN(b.CompressionThreshold) || math.IsNaN(b.TargetRatio) || b.TargetRatio <= 0 || b.TargetRatio >= b.CompressionThreshold || b.CompressionThreshold > 1 {
		return fmt.Errorf("require 0 < TargetRatio < CompressionThreshold <= 1")
	}
	return nil
}

func (m *ContextManager) triggered(u TokenUsage) bool {
	return float64(u.TotalTokens) > float64(m.cfg.Budget.InputBudget())*m.cfg.Budget.CompressionThreshold
}

func (m *ContextManager) fits(u TokenUsage) bool { return u.TotalTokens <= m.cfg.Budget.InputBudget() }
