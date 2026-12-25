package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	openai "github.com/meguminnnnnnnnn/go-openai"
	"github.com/wallevex/playground/go/agent-lab/chat"
	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
	"github.com/wallevex/playground/go/agent-lab/contextmanager/counters/approx"
	"github.com/wallevex/playground/go/agent-lab/models"
	"github.com/wallevex/playground/go/agent-lab/models/response"
)

type emptyHistory struct{ cm.Store }

func (emptyHistory) LoadHistory(context.Context, string) (*cm.Summary, []cm.Record, error) {
	return nil, nil, nil
}

// 通过真实模型客户端和 Agent 检查错误链，避免只在手工构造的错误上通过。
func TestModelFailureStream(t *testing.T) {
	t.Setenv("DASHSCOPE_API_KEY", "test-secret")
	for _, tc := range []struct {
		name      string
		status    int
		body      string
		wantCalls int32
		want      []string
	}{
		{"rate limit", 429, `{"error":{"code":"Throttling.RateQuota","message":"rate limited test-secret 我的提问"}}`, 1, []string{"HTTP 429", "Throttling.RateQuota", "执行 Agent"}},
		{"invalid upstream body", 502, "private upstream body", 1, []string{"HTTP 502"}},
		{"empty truncated answer", 200, `{"choices":[{"finish_reason":"length","message":{"role":"assistant","content":""}}]}`, 2, []string{"生成回复", "finish_reason=length", "512 tokens", "本轮未保存"}},
		{"filtered", 200, `{"choices":[{"finish_reason":"content_filter","message":{"role":"assistant","content":"partial"}}]}`, 1, []string{"生成回复", "content_filter"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer upstream.Close()
			m, err := models.NewQwen(t.Context(), "test", upstream.URL, 5*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			store := emptyHistory{}
			manager, err := cm.New(cm.Config{Budget: cm.BudgetConfig{ContextWindow: 8192, MaxOutputTokens: 512}}, store, nil, approx.Counter{})
			if err != nil {
				t.Fatal(err)
			}
			svc, err := chat.New(t.Context(), m, "test", 512, manager, store)
			if err != nil {
				t.Fatal(err)
			}
			f := &fakeChat{}
			handler := New(f, f, svc, nil, "test")
			var logs bytes.Buffer
			defer log.SetOutput(log.Writer())
			log.SetOutput(&logs)
			req := httptest.NewRequest("POST", "http://localhost/api/chat", strings.NewReader(`{"ID":"a","Question":"我的提问"}`))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			if got := calls.Load(); got != tc.wantCalls {
				t.Fatalf("model calls=%d, want %d", got, tc.wantCalls)
			}
			dec := json.NewDecoder(w.Body)
			var event struct{ Type, Text string }
			for _, kind := range []string{"start", "error"} {
				if err := dec.Decode(&event); err != nil || event.Type != kind {
					t.Fatalf("want %s, got %+v (%v)", kind, event, err)
				}
			}
			for _, want := range tc.want {
				if !strings.Contains(event.Text, want) {
					t.Errorf("missing %s in %s, log %s", want, event.Text, logs.String())
				}
			}
			_, id, ok := strings.Cut(event.Text, "日志编号 ")
			if !ok || !strings.Contains(logs.String(), "["+strings.TrimSuffix(id, "）")+"]") {
				t.Fatalf("unmatched error: %s / %s", event.Text, logs.String())
			}
			for _, private := range []string{"test-secret", "我的提问", "private upstream body"} {
				if strings.Contains(event.Text+logs.String(), private) {
					t.Error("sensitive data leaked")
				}
			}
		})
	}
}

func TestTurnErrorDetails(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{&response.TextError{Purpose: "历史摘要", FinishReason: "length", MaxTokens: 103}, "历史摘要被截断"},
		{chat.ErrIncompleteMarkdown, "表格或链接"},
		{chat.ErrIncompleteReply, "仍未写完回复"},
		{chat.ErrUnverifiedSearch, "搜索记录"},
		{chat.ErrPendingQuery, "查询已停止"},
		{&cm.SummaryBudgetError{Used: 173, Limit: 128}, "173 tokens，摘要预算为 128 tokens"},
		{&mysql.MySQLError{Number: 1146, Message: "private"}, "MySQL 错误 1146"},
		{fmt.Errorf("wrapped: %w", context.DeadlineExceeded), "超时"},
		{&openai.RequestError{HTTPStatusCode: 502, Body: []byte("private")}, "HTTP 502"},
		{errors.New("private 4012"), "终端"},
	} {
		msg := publicError(&chat.TurnError{Stage: "准备上下文", Err: tc.err})
		if !strings.Contains(msg, tc.want) || strings.Contains(msg, "private") {
			t.Errorf("unexpected message: %s", msg)
		}
	}
}
