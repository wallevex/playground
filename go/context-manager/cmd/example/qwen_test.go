package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"

	cm "github.com/wallevex/playground/go/context-manager"
	"github.com/wallevex/playground/go/context-manager/counters/approx"
	"github.com/wallevex/playground/go/context-manager/summarizers/llm"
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
			t.Setenv("DASHSCOPE_API_KEY", "fake-key")
			t.Setenv("DASHSCOPE_BASE_URL", server.URL+"/v1")
			chatModel, err := newQwenModel(t.Context(), "qwen-summary")
			if err != nil {
				t.Fatal(err)
			}
			cfg := llm.Config{Model: "qwen-summary", MaxInputTokens: 2000}
			if mode == "too much input" {
				cfg.MaxInputTokens = 1
			}
			q, err := llm.New(chatModel, approx.Counter{}, cfg)
			if err != nil {
				t.Fatal(err)
			}
			req := cm.SummarizeRequest{
				Previous:        "previous facts",
				Messages:        []*schema.Message{schema.UserMessage("hi"), schema.AssistantMessage("hello", nil)},
				MaxOutputTokens: 40,
			}
			_, err = q.Summarize(t.Context(), req)
			if mode == "ok" && err != nil || mode != "ok" && err == nil {
				t.Fatal(err)
			}
			if mode == "too much input" && calls != 0 {
				t.Fatal("oversized request sent to model")
			}
		})
	}
}
