package contextmanager

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestQwenInputBudgetAndResponseValidation(t *testing.T) {
	for _, mode := range []string{"ok", "too much input", "incomplete"} {
		t.Run(mode, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer fake-key" {
					t.Error("bad endpoint or auth")
				}
				var req map[string]any
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
				}
				if req["model"] != "qwen-summary" || req["enable_thinking"] != false || req["max_tokens"] != float64(40) {
					t.Error("bad model configuration")
				}
				messages, _ := json.Marshal(req["messages"])
				if !strings.Contains(string(messages), "previous facts") {
					t.Error("lost previous summary")
				}
				finish := "stop"
				if mode == "incomplete" {
					finish = "length"
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"id": "test", "choices": []any{map[string]any{"finish_reason": finish, "message": map[string]any{"role": "assistant", "content": "summary facts"}}}})
			}))
			defer server.Close()
			counter := ApproxTokenCounter{}
			q, err := NewQwenSummarizer(context.Background(), QwenConfig{APIKey: "fake-key", Model: "qwen-summary", BaseURL: server.URL + "/v1"}, counter)
			if err != nil {
				t.Fatal(err)
			}
			req := SummarizeRequest{Previous: "previous facts", Records: fixture().rs[:2], MaxInputTokens: 2000, MaxOutputTokens: 40, RenderedTokenBudget: 100}
			if mode == "too much input" {
				req.MaxInputTokens = 1
			}
			_, err = q.Summarize(context.Background(), req)
			if mode == "ok" && err != nil || mode != "ok" && err == nil {
				t.Fatal(err)
			}
			if mode == "too much input" && calls != 0 {
				t.Fatal("oversized request sent to model")
			}
		})
	}
}
