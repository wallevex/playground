package models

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
	"github.com/wallevex/playground/go/agent-lab/contextmanager/summarizers/llm"
	"github.com/wallevex/playground/go/agent-lab/models/response"
)

func TestQwenInputBudgetAndResponseValidation(t *testing.T) {
	for _, mode := range []string{"ok", "too much input", "incomplete"} {
		t.Run(mode, func(t *testing.T) {
			var prompts []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer fake-key" {
					t.Error("bad endpoint or auth")
				}
				var req map[string]any
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
				}
				if req["model"] != "qwen-summary" || req["enable_thinking"] != false || req["max_tokens"] != float64(512) {
					t.Error("bad model configuration")
				}
				messages, _ := json.Marshal(req["messages"])
				prompt := string(messages)
				prompts = append(prompts, prompt)
				if strings.Contains(strings.ToLower(prompt), "token") || strings.Contains(prompt, "107") || strings.Contains(prompt, "79") || strings.Contains(prompt, "512") {
					t.Errorf("output budget leaked into prompt: %s", prompt)
				}
				if !strings.Contains(prompt, "previous facts") {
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
			chatModel, err := NewQwen(t.Context(), "qwen-summary", server.URL+"/v1", 5*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			cfg := llm.Config{Model: "qwen-summary", MaxInputTokens: 2000, MaxOutputTokens: 512}
			if mode == "too much input" {
				cfg.MaxInputTokens = 1
			}
			q, err := llm.New(chatModel, approx.Counter{}, cfg)
			if err != nil {
				t.Fatal(err)
			}
			req := cm.SummarizeRequest{
				Previous:     "previous facts",
				Messages:     []*schema.Message{schema.UserMessage("hi"), schema.AssistantMessage("hello", nil)},
				TargetTokens: 107,
			}
			_, err = q.Summarize(t.Context(), req)
			if mode == "ok" && err != nil || mode != "ok" && err == nil {
				t.Fatal(err)
			}
			if mode == "too much input" && len(prompts) != 0 {
				t.Fatal("oversized request sent to model")
			}
			if mode == "incomplete" {
				var output *response.TextError
				if !errors.As(err, &output) || output.MaxTokens != 512 || output.FinishReason != "length" {
					t.Fatalf("truncation must report the API limit: %v", err)
				}
			}
			if mode == "ok" {
				req.Retry, req.TargetTokens = true, 79
				if _, err := q.Summarize(t.Context(), req); err != nil {
					t.Fatal(err)
				}
				if len(prompts) != 2 || prompts[0] == prompts[1] {
					t.Fatal("retry must use a stronger compression instruction")
				}
			}
		})
	}
}
