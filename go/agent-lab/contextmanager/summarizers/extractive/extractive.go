package extractive

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/schema"
	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
)

var _ cm.Summarizer = Summarizer{}

// Summarizer 是仅供离线示例使用的文本截取器。
type Summarizer struct {
	Counter cm.TokenCounter
	Model   string // 用于正文计数，可留空使用计数器默认值。
}

// Summarize 拼接历史并按预算截短，可能丢失尾部事实。
func (s Summarizer) Summarize(ctx context.Context, req cm.SummarizeRequest) (string, error) {
	if s.Counter == nil || req.MaxOutputTokens <= 0 {
		return "", fmt.Errorf("invalid summary configuration")
	}
	b, err := json.Marshal(req.Messages)
	if err != nil {
		return "", err
	}
	text := strings.TrimSpace(req.Previous + "\n" + string(b))
	r := []rune(text)
	// TokenCounter 统计整个请求，用同角色空消息扣除固定开销，估算正文长度。
	count := func(content string) (int, error) {
		u, err := s.Counter.Count(ctx, cm.ModelContext{Model: s.Model, Messages: []*schema.Message{schema.UserMessage(content)}})
		if err != nil {
			return 0, err
		}
		if u.TotalTokens < 0 {
			return 0, fmt.Errorf("negative token count")
		}
		return u.TotalTokens, nil
	}
	base, err := count("")
	if err != nil {
		return "", err
	}
	measure := func(candidate string) (bool, error) {
		n, err := count(candidate)
		return n-base <= req.MaxOutputTokens, err
	}
	if ok, err := measure(text); err != nil {
		return "", err
	} else if ok {
		return text, nil
	}
	best := ""
	lo, hi := 1, len(r)-1
	for lo <= hi {
		mid := lo + (hi-lo)/2
		candidate := string(r[:mid]) + "\n[已截短]"
		ok, err := measure(candidate)
		if err != nil {
			return "", err
		}
		if ok {
			best = candidate
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	if best != "" {
		return best, nil
	}
	return "", cm.ErrBudgetExceeded
}
