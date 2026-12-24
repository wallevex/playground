package main

import (
	"context"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
)

func printStatus(ctx context.Context, out io.Writer, id string, service conversation) {
	fmt.Fprintf(out, "Status\n  Session/Chat:  %s\n", id)
	status, err := service.Status(ctx, id)
	if err != nil {
		fmt.Fprintf(out, "  Context:       暂时无法统计（%v）\n", err)
		return
	}
	used, limit := status.Usage.TotalTokens, status.Budget.InputBudget()
	ratio := float64(used) / float64(limit)
	note := ""
	if status.Usage.Estimated {
		note = "，估算"
	}
	switch {
	case used > limit:
		note += "，超出 " + tokens(used-limit) + " tokens"
	case float64(used) > float64(limit)*status.Budget.CompressionThreshold:
		note += "，已超过压缩触发线"
	}
	fmt.Fprintf(out, "  Context:       已用 %.1f%%（%s / %s tokens%s）\n", 100*ratio, tokens(used), tokens(limit), note)
	bar, labels := contextBar(ratio, status.Budget)
	fmt.Fprintf(out, "                 %s\n                 %s\n", bar, labels)
}

// 竖线插在格子之间，压缩后或超过上限时仍能看见两个水位。
func contextBar(ratio float64, budget cm.BudgetConfig) (string, string) {
	const width = 40
	target := int(math.Round(budget.TargetRatio * width))
	trigger := int(math.Round(budget.CompressionThreshold * width))
	filled := int(math.Round(min(1, ratio) * width))
	cells := func(start, end int) string {
		n := min(end, max(start, filled)) - start
		return strings.Repeat("█", n) + strings.Repeat("░", end-start-n)
	}
	bar := "[" + cells(0, target) + "│" + cells(target, trigger) + "│" + cells(trigger, width) + "]▌"
	goal := fmt.Sprintf("%.0f%%", 100*budget.TargetRatio)
	threshold := fmt.Sprintf("%.0f%%", 100*budget.CompressionThreshold)
	// 默认两位百分数居中对齐竖线。水位靠得太近时使用紧凑图例。
	if target < 5 || trigger-target < 3 {
		return bar, "目标 " + goal + "  ·  触发 " + threshold
	}
	labels := strings.Repeat(" ", target-5) + "目标 " + goal + strings.Repeat(" ", trigger-target-2) + threshold + " 触发"
	return bar, labels
}

func tokens(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
