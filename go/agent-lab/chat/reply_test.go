package chat

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/schema"
	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
	"github.com/wallevex/playground/go/agent-lab/contextmanager/counters/approx"
	"github.com/wallevex/playground/go/agent-lab/models"
)

func TestUnfinishedEnding(t *testing.T) {
	for text, want := range map[string]bool{
		"已查到小": true,
		"已查到小明的成绩，数学 98 分。":              false,
		"两人可以轮流使用手机。":                    false,
		"老师可以问他：“你圈出了哪些关键词？”":            false,
		"先听他说完。\n\n---\n":                true,
		"建议先沟通。\r\n\r\n***":              true,
		"> “我理解你的感受。\n> \n> 我们把游戏当成通关奖励": true,
		"> “我理解你的感受。\n> 我们一起商量好吗？”":      false,
		"一句话标题\n---":                     false,
		"第一步\n\n---\n\n第二步":              false,
		"数学 98 分":                        false,
		"符号示例 `“`":                       false,
	} {
		if got := unfinishedEnding(text); got != want {
			t.Errorf("%q: got %v, want %v", text, got, want)
		}
	}
}

func TestMarkdownEnding(t *testing.T) {
	const table = "| 序号 | 标题 | 主题 |\n|---|---|---|\n"
	for text, want := range map[string]bool{
		"| 序号 | 标题 |": true,
		table:         true,
		table + "| 4 | 《番茄钟法在小学生专注力":     true,
		table + "| 4 | **番茄钟法在小学生专注力":    true,
		"[来源](https://example.org/news":  true,
		"[来源](https://example.org/news)": false,
		table + "| 1 | 文章 | 数学 |":        false,
		table + "| 1 | 文章 | 数学":          false,
		"语文 | 数学":                        false,
	} {
		if incompleteMarkdown(text) != want {
			t.Errorf("bad classification: %q", text)
		}
	}
}

func TestSearchEvidence(t *testing.T) {
	user := cm.Record{Message: schema.UserMessage("补搜文章链接")}
	call := schema.AssistantMessage("", []schema.ToolCall{{ID: "one", Function: schema.FunctionCall{Name: "web_search"}}})
	output := &schema.Message{Role: schema.Tool, ToolCallID: "one", Content: `[{"url":"https://example.org/a"}]`}
	for _, tc := range []struct {
		text             string
		searched, reject bool
	}{
		{"已为您检索到10篇论文。", false, true},
		{"我重新进行了定向搜索，补全并核实了这10篇。", false, true},
		{"我无法联网搜索。", false, false},
		{"已查到孩子的数学成绩。", false, false},
		{"[旧来源](https://example.org/a)", false, false},
		{"[虚构来源](https://example.org/b)", false, true},
		{"我搜索到了[文章](https://example.org/a)", true, false},
		{"我搜索到了[文章](https://example.org/b)", true, true},
	} {
		rows := []cm.Record{user}
		if tc.searched {
			rows = append(rows, cm.Record{Message: call}, cm.Record{Message: output})
		}
		rows = append(rows, cm.Record{Message: schema.AssistantMessage(tc.text, nil)})
		err := checkReply([]*schema.Message{call, output, user.Message}, rows)
		if errors.Is(err, ErrUnverifiedSearch) != tc.reject {
			t.Errorf("%s: %v", tc.text, err)
		}
	}
}

func TestQueryProgress(t *testing.T) {
	for text, want := range map[string]bool{
		"🔍 正在帮你查成绩…":             true,
		"我查不到相应的学习报告。":           false,
		"我帮您查询不到该学生的记录。":         false,
		"我帮您查询的数学成绩是 98 分。":      false,
		"我查一下琪琪的报告。":             true,
		"正在为您查询，请问孩子叫什么名字？":      false,
		"好的，正在为您查询琪琪的学习报告。":      true,
		"我这就帮你查一下，请稍等。":          true,
		"请稍候，我来联网搜索相关资料……":       true,
		"**正在查询中**...":           true,
		"好的，请您稍等片刻！":             true,
		"请告诉我孩子的姓名。":             false,
		"好的，我可以帮您查询。请问是哪位学生？":    false,
		"未查到对应报告，请核对姓名和报告期。":     false,
		"我帮您查询了琪琪的报告，数学 90 分。":   false,
		"我为您查询到以下成绩：数学 90 分。":    false,
		"正在查询。\n查询结果如下：数学 90 分。": false,
		"可以教孩子说“请稍等”。":           false,
	} {
		if got := onlyQueryProgress(text); got != want {
			t.Errorf("%q: got %v, want %v", text, got, want)
		}
	}
}

func newReplyService(t *testing.T, url string) (*Service, *history) {
	t.Helper()
	t.Setenv("DASHSCOPE_API_KEY", "fake")
	m, err := models.NewQwen(t.Context(), "test", url+"/v1", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	h := &history{rows: map[string][]cm.Record{}}
	manager, err := cm.New(cm.Config{Budget: cm.BudgetConfig{ContextWindow: 8192}}, h, nil, approx.Counter{})
	if err != nil {
		t.Fatal(err)
	}
	svc, err := New(t.Context(), m, "test", 512, manager, h)
	if err != nil {
		t.Fatal(err)
	}
	return svc, h
}

func TestRetryPendingReport(t *testing.T) {
	const question = "查一下我的另一个小孩琪琪的成绩"
	const pending = `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"好的，正在为您查询琪琪的学习报告。"}}]}`
	for _, recoverable := range []bool{true, false} {
		requests, tools := 0, 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Messages []struct{ Role, Content string }
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
				return
			}
			requests++
			w.Header().Set("Content-Type", "application/json")
			switch requests {
			case 1:
				w.Write([]byte(pending))
			case 2:
				if len(req.Messages) != 2 || !strings.Contains(req.Messages[0].Content, retryHint(ErrPendingQuery)) || req.Messages[1].Content != question {
					t.Error("expected a correction prompt and the original question only")
				}
				if !recoverable {
					w.Write([]byte(pending))
					return
				}
				w.Write([]byte(`{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","tool_calls":[{"id":"id1","type":"function","function":{"name":"get_learning_report","arguments":"{\"name\":\"琪琪\"}"}}]}}]}`))
			case 3:
				if len(req.Messages) != 4 || req.Messages[3].Role != "tool" || !strings.Contains(req.Messages[3].Content, "琪琪") || !strings.Contains(req.Messages[3].Content, `"数学":98`) {
					t.Error("missing report")
				}
				w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"琪琪的数学成绩是 98 分。"}}]}`))
			default:
				t.Error("unexpected retry")
				w.Write([]byte(pending))
			}
		}))
		svc, h := newReplyService(t, server.URL)
		answer, err := svc.Ask(t.Context(), "s", question, func(schema.ToolCall) { tools++ })
		server.Close()
		rows := h.rows["s"]
		if recoverable {
			if err != nil || answer != "琪琪的数学成绩是 98 分。" || requests != 3 || tools != 1 || len(rows) != 4 ||
				rows[0].Message.Content != question || rows[3].Message.Content != answer {
				t.Fatalf("requests=%d tools=%d rows=%d answer=%q err=%v", requests, tools, len(rows), answer, err)
			}
		} else if !errors.Is(err, ErrPendingQuery) || requests != 2 || tools != 0 || len(rows) != 0 || answer != "" {
			t.Fatalf("invalid retry: requests=%d tools=%d rows=%d answer=%q err=%v", requests, tools, len(rows), answer, err)
		}
	}
}

func TestRetryBrokenReplyWithoutReplayingTool(t *testing.T) {
	for _, tc := range []struct {
		finish  string
		draft   string
		wantErr error
	}{
		{"length", "朵朵的数学成绩为", nil},
		{"length", "", nil},
		{"stop", "已查到小", nil},
		{"stop", "成绩概览\\n\\n| 科目 |", nil},
		{"stop", "建议先沟通。\\n\\n---", nil},
		{"stop", "> “我们把游戏当成通关奖励", nil},
		{"stop", "> “我们把游戏当成通关奖励", ErrIncompleteReply},
		{"stop", "正在查询，请稍等。", nil},
		{"stop", "| 科目 | 成绩 |", nil},
		{"stop", "| 科目 | 成绩 |", ErrIncompleteMarkdown},
	} {
		calls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Messages []struct{ Role, Content string }
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
				return
			}
			calls++
			w.Header().Set("Content-Type", "application/json")
			if calls == 1 {
				w.Write([]byte(`{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","tool_calls":[{"id":"id1","type":"function","function":{"name":"get_learning_report","arguments":"{\"name\":\"朵朵\"}"}}]}}]}`))
				return
			}
			if len(req.Messages) != 4 || req.Messages[3].Role != "tool" || !strings.Contains(req.Messages[3].Content, "数学") {
				t.Error("lost tool result or included rejected draft")
			}
			if calls == 3 && tc.wantErr == nil {
				if tc.finish == "length" && !strings.Contains(req.Messages[0].Content, "256 tokens") {
					t.Error("expected a shorter target on retry")
				}
				w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"数学 78 分"}}]}`))
				return
			}
			w.Write([]byte(`{"id":"demo-id","choices":[{"finish_reason":"` + tc.finish + `","message":{"role":"assistant","content":"` + tc.draft + `"}}]}`))
		}))
		t.Cleanup(server.Close)
		svc, h := newReplyService(t, server.URL)
		answer, err := svc.Ask(t.Context(), "s", "朵朵成绩", nil)
		server.Close()
		if calls != 3 {
			t.Fatalf("calls=%d error=%v", calls, err)
		}
		if tc.wantErr == nil {
			if err != nil || answer != "数学 78 分" || len(h.rows["s"]) != 4 || h.rows["s"][0].Message.Content != "朵朵成绩" {
				t.Fatalf("answer=%q err=%v", answer, err)
			}
		} else if !errors.Is(err, tc.wantErr) || len(h.rows["s"]) != 0 {
			t.Fatalf("bad draft accepted: %v", err)
		}
	}
}
