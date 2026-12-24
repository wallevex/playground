package qwen

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/cloudwego/eino/schema"
	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
)

func TestQwenTokenCounterErrors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tokenizer.json")
	if _, err := New(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing tokenizer: %v", err)
	}
	if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(path); err == nil {
		t.Fatal("invalid tokenizer accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (&Counter{}).Count(ctx, cm.ModelContext{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
}

func TestQwenToolJSON(t *testing.T) {
	got, err := qwenToolJSON(&schema.ToolInfo{Name: "lookup", Desc: "a,b: <c>"})
	if err != nil || got != `{"type": "function", "function": {"name": "lookup", "description": "a,b: <c>", "parameters": null}}` {
		t.Fatalf("tool JSON %q: %v", got, err)
	}
}

// 参考值由 Flash-Next 的 chat_template.jinja 和 Hugging Face tokenizers
// 0.22.2 生成，enable_thinking=false，add_generation_prompt=true。
func TestQwenTokenCounter(t *testing.T) {
	path := os.Getenv("QWEN_TOKENIZER_PATH")
	useDefault := path == ""
	if useDefault {
		path = "models/tokenizer.json"
	}
	// go test 的工作目录是 contextmanager/counters/qwen，相对路径从模块根目录开始。
	if !filepath.IsAbs(path) {
		path = filepath.Join("..", "..", "..", path)
	}
	if _, err := os.Stat(path); useDefault && errors.Is(err, os.ErrNotExist) {
		t.Skip("download tokenizer.json as described in README.md")
	}
	c, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	for input, want := range map[string]int{"你好": 1, "Hello, world!": 4, "    123": 5, "नमस्ते": 4} {
		if n := c.tokens(input); n != want {
			t.Errorf("%q: tokens=%d want %d", input, n, want)
		}
	}
	user := schema.UserMessage("你好，世界！")
	user.Extra = map[string]any{"local": "不计入提示词"}
	sys := schema.SystemMessage("你是中文助手。")
	call := schema.AssistantMessage("", []schema.ToolCall{
		{ID: "1", Function: schema.FunctionCall{Name: "lookup", Arguments: `{"keyword":"Go 语言","n":2}`}},
		{ID: "2", Function: schema.FunctionCall{Name: "second", Arguments: "{}"}},
	})
	tool := &schema.ToolInfo{Name: "lookup", Desc: "查询学习资料"}
	t.Run("manager budget", func(t *testing.T) {
		// 此请求带工具时共 245 tokens。只差 1 token 也不能放行。
		for _, limit := range []int{244, 245} {
			m, err := cm.New(cm.Config{Budget: cm.BudgetConfig{ContextWindow: limit}}, emptyStore{}, nil, c)
			if err != nil {
				t.Fatal(err)
			}
			req := cm.PrepareRequest{SessionID: "demo", Model: FlashModel, Current: user, Tools: []*schema.ToolInfo{tool}}
			prepared, prepErr := m.Prepare(t.Context(), req)
			input := cm.ModelContext{Model: req.Model, Messages: []*schema.Message{user}, Tools: req.Tools}
			compacted, compactErr := m.Compact(t.Context(), cm.CompactRequest{Input: input})
			if limit == 244 {
				if !errors.Is(prepErr, cm.ErrBudgetExceeded) || !errors.Is(compactErr, cm.ErrBudgetExceeded) {
					t.Fatalf("expected budget errors, got %v and %v", prepErr, compactErr)
				}
			} else if prepErr != nil || compactErr != nil || prepared.Usage.TotalTokens != 245 || compacted.Usage != prepared.Usage {
				t.Fatalf("unexpected result at limit: %+v, %+v, %v, %v", prepared, compacted, prepErr, compactErr)
			}
		}
	})
	t.Run("parameter schema", func(t *testing.T) {
		withParams := *tool
		withParams.ParamsOneOf = schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"keyword": {Type: schema.String, Desc: "搜索关键词", Required: true},
		})
		u, err := c.Count(t.Context(), cm.ModelContext{Messages: []*schema.Message{user}, Tools: []*schema.ToolInfo{&withParams}})
		if err != nil || u.ToolTokens <= 229 || u.MessageTokens != 16 {
			t.Fatalf("expected parameter schema in tool budget: %+v, %v", u, err)
		}
	})
	cases := []struct {
		name                  string
		messages              []*schema.Message
		tools, deferred       []*schema.ToolInfo
		msgTokens, toolTokens int
	}{
		{"empty", nil, nil, nil, 0, 0},
		{"user", []*schema.Message{user}, nil, nil, 16, 0},
		{"system", []*schema.Message{sys, user}, nil, nil, 25, 0},
		{"code", []*schema.Message{user, schema.AssistantMessage("你好！", nil), schema.UserMessage("func main() {\n    println(123)\n}")}, nil, nil, 46, 0},
		{"reasoning", []*schema.Message{user, {Role: schema.Assistant, Content: "ok", ReasoningContent: "推理"}, user}, nil, nil, 37, 0},
		{"tools", []*schema.Message{user}, []*schema.ToolInfo{tool}, nil, 16, 229},
		{"deferred", []*schema.Message{sys, user}, []*schema.ToolInfo{tool}, []*schema.ToolInfo{tool}, 25, 253},
		{"parallel", []*schema.Message{sys, user, call, schema.ToolMessage("第一条结果", "1"), schema.ToolMessage("第二条结果", "2")}, []*schema.ToolInfo{tool}, nil, 104, 225},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			u, err := c.Count(t.Context(), cm.ModelContext{Model: FlashModel, Messages: tt.messages, Tools: tt.tools, DeferredTools: tt.deferred})
			want := cm.TokenUsage{MessageTokens: tt.msgTokens, ToolTokens: tt.toolTokens, TotalTokens: tt.msgTokens + tt.toolTokens, Estimated: true}
			if err != nil || u != want {
				t.Fatalf("got %+v, %v; want %+v", u, err, want)
			}
		})
	}
	for _, in := range []cm.ModelContext{
		{Model: "other"}, {Messages: []*schema.Message{nil}}, {Tools: []*schema.ToolInfo{nil}},
		{Messages: []*schema.Message{{Role: schema.User, UserInputMultiContent: []schema.MessageInputPart{{Type: schema.ChatMessagePartTypeImageURL}}}}},
		{Messages: []*schema.Message{schema.AssistantMessage("", []schema.ToolCall{{Function: schema.FunctionCall{Arguments: "{"}}})}},
	} {
		if _, err := c.Count(t.Context(), in); err == nil {
			t.Errorf("invalid context accepted: %+v", in)
		}
	}
}

type emptyStore struct{}

func (emptyStore) LoadHistory(context.Context, string) (*cm.Summary, []cm.Record, error) {
	return nil, nil, nil
}

func (emptyStore) AppendTurn(context.Context, string, string, []cm.Record) error {
	return errors.New("unexpected turn write")
}

func (emptyStore) SaveSummary(context.Context, string, cm.Summary) error {
	return errors.New("unexpected summary write")
}
