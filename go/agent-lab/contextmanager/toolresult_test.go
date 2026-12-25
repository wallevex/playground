package contextmanager

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

// 每个字符计一个 Token，使原文、预览和引用的预算边界可复现。
func toolManager(t *testing.T, budget int) *ContextManager {
	t.Helper()
	counter := countFunc(func(_ context.Context, in ModelContext) (TokenUsage, error) {
		n := len(in.Messages)
		for _, msg := range in.Messages {
			n += utf8.RuneCountInString(msg.Content)
		}
		return TokenUsage{TotalTokens: n}, nil
	})
	m, err := New(Config{Budget: BudgetConfig{ContextWindow: budget}}, nil, nil, counter)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestToolResultLevels(t *testing.T) {
	msgs := toolMessages()[:3]
	raw := `{"id":9007199254740993,"items":["` + strings.Repeat("学", 500) + `","二","三"]}`
	msgs[2].Content = raw
	msgs[2].Extra = map[string]any{"source": "demo"}
	req := CompactRequest{Input: ModelContext{Messages: msgs}}
	ref := ToolResultRef(msgs[2])
	for _, tc := range []struct {
		name   string
		budget int
	}{
		{"original", 1000}, {"preview", 300}, {"external", 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := toolManager(t, tc.budget).Compact(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			msg := got.Messages[2]
			if msg.ToolCallID != "c" || got.Usage.TotalTokens > tc.budget || !json.Valid([]byte(msg.Content)) {
				t.Fatalf("invalid result: %+v", got)
			}
			if tc.name == "original" {
				if got.Changed() || msg != msgs[2] || got.ToolOriginals != nil {
					t.Fatal("rewrote original")
				}
				return
			}
			if got.ToolResultsReduced != 1 || got.ToolOriginals[ref] != raw || ToolResultRef(msg) != ref ||
				msg.Extra["source"] != "demo" || len(msgs[2].Extra) != 1 || msgs[2].Content != raw {
				t.Fatal("lost original or changed input")
			}
			if tc.name == "preview" {
				if !strings.Contains(msg.Content, `"truncated":true`) || !strings.Contains(msg.Content, "9007199254740993") ||
					!strings.Contains(msg.Content, "二") || strings.Contains(msg.Content, "三") {
					t.Fatal(msg.Content)
				}
				// 再次压缩预览时仍然引用最初的原文。
				again, err := toolManager(t, 100).Compact(t.Context(), CompactRequest{Input: ModelContext{Messages: got.Messages}})
				if err != nil || !strings.Contains(again.Messages[2].Content, ref) || again.ToolOriginals[ref] != "" {
					t.Fatalf("nested preview: %v %+v", err, again)
				}
			} else if !strings.Contains(msg.Content, `"result_ref":"`+ref+`"`) || strings.Contains(msg.Content, "学") {
				t.Fatal(msg.Content)
			}
		})
	}
}

func TestPreviewKeepsLinkBoundaries(t *testing.T) {
	for _, link := range []string{"[来源](https://example.org/report)", "https://example.org/report"} {
		raw := "请参考" + link + " 后续文字"
		if got := clipText(raw, 17); got != "请参考…" {
			t.Fatalf("partial link: %q", got)
		}
		if got := clipText(raw, 3+utf8.RuneCountInString(link)); got != "请参考"+link+"…" {
			t.Fatalf("lost complete link: %q", got)
		}
	}
}

func TestReduceOlderToolBeforeFreshGroup(t *testing.T) {
	msgs := toolMessages()[:3]
	msgs[2].Content = `["` + strings.Repeat("x", 800) + `"]`
	next := toolMessages()[1:3]
	next[0].ToolCalls[0].ID, next[1].ToolCallID = "d", "d"
	next[1].Content = `["` + strings.Repeat("y", 300) + `"]`
	msgs = append(msgs, next...)
	got, err := toolManager(t, 650).Compact(t.Context(), CompactRequest{Input: ModelContext{Messages: msgs}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Messages[4] != next[1] || got.ToolResultsReduced != 1 || validateMessages(got.Messages) != nil {
		t.Fatalf("fresh result or tool group changed: %+v", got)
	}
}
