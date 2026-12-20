package contextmanager

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/cloudwego/eino/schema"
	"strings"
	"unicode/utf8"
)

// ApproxTokenCounter includes tools and envelopes. Replace for provider-accurate counts.
type ApproxTokenCounter struct{}

func (ApproxTokenCounter) Count(ctx context.Context, in ModelContext) (TokenUsage, error) {
	if err := ctx.Err(); err != nil {
		return TokenUsage{}, err
	}
	count := func(v any) (int, error) { b, e := json.Marshal(v); return (utf8.RuneCount(b) + 2) / 3, e }
	msgs, err := count(in.Messages)
	if err != nil {
		return TokenUsage{}, err
	}
	tools, err := count(struct{ Tools, Deferred []*schema.ToolInfo }{in.Tools, in.DeferredTools})
	if err != nil {
		return TokenUsage{}, err
	}
	msgs += 4 * len(in.Messages)
	return TokenUsage{MessageTokens: msgs, ToolTokens: tools, TotalTokens: msgs + tools, Estimated: true}, nil
}

// ExtractiveSummarizer is an offline baseline, not semantic summarization.
type ExtractiveSummarizer struct{ Counter TokenCounter }

func (s ExtractiveSummarizer) Summarize(ctx context.Context, req SummarizeRequest) (string, error) {
	if s.Counter == nil || req.RenderedTokenBudget <= 0 {
		return "", fmt.Errorf("invalid summary configuration")
	}
	b, err := json.Marshal(req.Records)
	if err != nil {
		return "", err
	}
	text := strings.TrimSpace(req.Previous + "\n" + string(b))
	r := []rune(text)
	measure := func(candidate string) (bool, error) {
		u, err := s.Counter.Count(ctx, ModelContext{Model: req.Model, Messages: []*schema.Message{summaryMessage(&Summary{Text: candidate})}})
		if err != nil {
			return false, err
		}
		if u.TotalTokens < 0 {
			return false, fmt.Errorf("negative token count")
		}
		return u.TotalTokens <= req.RenderedTokenBudget, nil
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
	return "", ErrBudgetExceeded
}
