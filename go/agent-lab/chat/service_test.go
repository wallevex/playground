package chat

import (
	"context"
	"encoding/json"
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

type history struct {
	cm.Store
	rows map[string][]cm.Record
}

func (h *history) LoadHistory(_ context.Context, id string) (*cm.Summary, []cm.Record, error) {
	return nil, h.rows[id], nil
}
func (h *history) AppendTurn(_ context.Context, id, turn string, rows []cm.Record) error {
	if err := cm.ValidateTurn(rows); err != nil {
		return err
	}
	for i := range rows {
		if rows[i].TurnID != turn {
			return cm.ErrInvalidHistory
		}
		rows[i].Seq = int64(len(h.rows[id]) + i + 1)
	}
	h.rows[id] = append(h.rows[id], rows...)
	return nil
}

func TestResumeAfterReport(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
				CallID  string `json:"tool_call_id"`
			} `json:"messages"`
			MaxTokens int               `json:"max_tokens"`
			Tools     []json.RawMessage `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Messages) < 2 {
			t.Errorf("bad request: %v", err)
			w.WriteHeader(400)
			return
		}
		msgs := req.Messages
		if len(req.Tools) != 2 || req.MaxTokens != 512 || msgs[0].Role != "system" || msgs[1].Role != "user" {
			t.Errorf("unexpected request: %+v", req)
		}
		last := msgs[len(msgs)-1]
		w.Header().Set("Content-Type", "application/json")
		switch {
		case last.Content == "朵朵的期中成绩":
			_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","tool_calls":[{"id":"call1","type":"function","function":{"name":"get_learning_report","arguments":"{\"name\":\"朵朵\"}"}}]}}]}`))
		case last.Role == "tool":
			if last.CallID != "call1" || !strings.Contains(last.Content, `"数学":78`) {
				t.Errorf("missing report: %+v", last)
			}
			_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"数学 78 分"}}]}`))
		case last.Content == "语文呢":
			if len(msgs) != 6 || msgs[3].Role != "tool" || msgs[3].CallID != "call1" || !strings.Contains(msgs[3].Content, `"语文":89`) || msgs[4].Content != "数学 78 分" {
				t.Errorf("missing history: %+v", msgs)
			}
			_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"语文 89 分"}}]}`))
		case last.Content == "另一个会话":
			if len(msgs) != 2 {
				t.Errorf("cross-session leak: %+v", msgs)
			}
			_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"你好"}}]}`))
		default:
			_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"length","message":{"role":"assistant","content":"截断"}}]}`))
		}
	}))
	defer server.Close()
	t.Setenv("DASHSCOPE_API_KEY", "fake")
	h := &history{rows: map[string][]cm.Record{}}
	newService := func() *Service {
		m, err := models.NewQwen(t.Context(), "test", server.URL+"/v1", 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		manager, err := cm.New(cm.Config{Budget: cm.BudgetConfig{ContextWindow: 8192, MaxOutputTokens: 512}}, h, nil, approx.Counter{})
		if err != nil {
			t.Fatal(err)
		}
		svc, err := New(t.Context(), m, "test", 512, manager, h)
		if err != nil {
			t.Fatal(err)
		}
		return svc
	}
	var called string
	answer, err := newService().Ask(t.Context(), "a", "朵朵的期中成绩", func(c schema.ToolCall) { called = c.Function.Name })
	if err != nil || answer != "数学 78 分" || called != "get_learning_report" || len(h.rows["a"]) != 4 {
		t.Fatalf("first: %q %v %v", answer, err, h.rows)
	}
	svc := newService()
	status, err := svc.Status(t.Context(), "a")
	if err != nil {
		t.Fatal(err)
	}
	other, err := svc.Status(t.Context(), "b")
	if err != nil || status.Usage.MessageTokens <= other.Usage.MessageTokens || status.Usage.ToolTokens == 0 || status.Usage.ToolTokens != other.Usage.ToolTokens {
		t.Fatalf("unexpected status after restart: a=%+v b=%+v err=%v", status, other, err)
	}
	answer, err = svc.Ask(t.Context(), "a", "语文呢", nil)
	if err != nil || answer != "语文 89 分" || len(h.rows["a"]) != 6 {
		t.Fatalf("resume: %q %v", answer, err)
	}
	if _, err := svc.Ask(t.Context(), "b", "另一个会话", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Ask(t.Context(), "a", "失败", nil); err == nil || len(h.rows["a"]) != 6 {
		t.Fatalf("incomplete turn saved: %v", err)
	}
}
