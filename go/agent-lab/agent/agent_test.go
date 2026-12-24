package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"

	"github.com/wallevex/playground/go/agent-lab/models"
)

// 使用本地模型端点验证工具注册、Eino 调度、原始报告回传和最终回复。
func TestReportRoundTrip(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
			Messages []struct {
				Role       string `json:"role"`
				Content    string `json:"content"`
				ToolCallID string `json:"tool_call_id"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Messages) == 0 {
			t.Errorf("bad request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		last := req.Messages[len(req.Messages)-1]
		if last.Role == "user" {
			names := map[string]bool{}
			for _, tool := range req.Tools {
				names[tool.Function.Name] = true
			}
			if !names["get_learning_report"] || !names["web_search"] {
				t.Errorf("missing tools: %v", names)
			}
			_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","tool_calls":[{"id":"call1","type":"function","function":{"name":"get_learning_report","arguments":"{\"name\":\"朵朵\"}"}}]}}]}`))
			return
		}
		if last.Role != "tool" || last.ToolCallID != "call1" || !strings.Contains(last.Content, `"数学":78`) {
			t.Errorf("missing report: %+v", last)
		}
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"数学 78 分"}}]}`))
	}))
	defer server.Close()
	t.Setenv("DASHSCOPE_API_KEY", "fake-key")
	chatModel, err := models.NewQwen(t.Context(), "test", server.URL+"/v1", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	assistant, err := New(t.Context(), chatModel)
	if err != nil {
		t.Fatal(err)
	}
	events := adk.NewRunner(t.Context(), adk.RunnerConfig{Agent: assistant}).Query(t.Context(), "朵朵期中数学考了多少分？")
	var answer string
	for {
		event, ok := events.Next()
		if !ok {
			break
		}
		if event.Err != nil {
			t.Fatal(event.Err)
		}
		if event.Output != nil && event.Output.MessageOutput != nil {
			msg := event.Output.MessageOutput.Message
			if msg != nil && msg.Role == schema.Assistant {
				answer = msg.Content
			}
		}
	}
	if answer != "数学 78 分" {
		t.Fatalf("unexpected answer: %s", answer)
	}
}
