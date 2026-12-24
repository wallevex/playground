package qwen

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/cloudwego/eino/schema"
	"github.com/hostfog/tokenizer"
	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
)

var _ cm.TokenCounter = (*Counter)(nil)

const FlashModel = "qwen3.8-flash"

// Counter 按 Flash-Next 的文本模板估算百炼输入，默认关闭思考。
// 分词器只加载一次，可在多个请求和摘要器之间共享。
type Counter struct {
	tok *tokenizer.Tokenizer
}

// New 从 Qwen/Qwen3.8-Flash-Next 的 tokenizer.json 加载词表及合并规则。
func New(path string) (*Counter, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	// Go 的 RE2 不支持负向前瞻。先在 tokens 中分离连续空白的最后一位，
	// 再交给原有 Split 规则处理其余空白、Unicode 组合标记和数字。
	lookahead := []byte("|\\\\s+(?!\\\\S)")
	if !bytes.Contains(data, lookahead) {
		return nil, fmt.Errorf("unexpected Qwen3.8 pre-tokenizer in %s", path)
	}
	data = bytes.Replace(data, lookahead, nil, 1)
	tok, err := tokenizer.FromJSON(data)
	if err != nil {
		return nil, fmt.Errorf("load Qwen tokenizer: %w", err)
	}
	if id, ok := tok.TokenToID("<|im_start|>"); !ok || id != 248045 {
		return nil, fmt.Errorf("unexpected Qwen3.8 vocabulary in %s", path)
	}
	return &Counter{tok: tok}, nil
}

// 换行由原有规则优先匹配。捕获其他连续空白的最后一位，留给后面的词。
const qwenSpace = `[\t\v\f\x{85}\p{Z}]`

var qwenIndent = regexp.MustCompile(qwenSpace + `+(` + qwenSpace + `)[^\s\v\x{85}\p{Z}]`)

func (c *Counter) tokens(s string) int {
	n, start := 0, 0
	for _, loc := range qwenIndent.FindAllStringSubmatchIndex(s, -1) {
		cut := loc[2]
		n += len(c.tok.Encode(s[start:cut], false).IDs)
		start = cut
	}
	return n + len(c.tok.Encode(s[start:], false).IDs)
}

// Count 统计完整文本请求。工具调用和结果属于消息，工具说明和参数定义单独计入 ToolTokens。
func (c *Counter) Count(ctx context.Context, in cm.ModelContext) (cm.TokenUsage, error) {
	if err := ctx.Err(); err != nil {
		return cm.TokenUsage{}, err
	}
	if c == nil || c.tok == nil {
		return cm.TokenUsage{}, fmt.Errorf("uninitialized qwen.Counter")
	}
	if in.Model != "" && in.Model != FlashModel {
		return cm.TokenUsage{}, fmt.Errorf("qwen.Counter does not support model %q", in.Model)
	}
	u := cm.TokenUsage{Estimated: true}
	system, toolGroup := false, false
	for i, msg := range in.Messages {
		if err := ctx.Err(); err != nil {
			return cm.TokenUsage{}, err
		}
		if msg == nil {
			return cm.TokenUsage{}, fmt.Errorf("nil message at index %d", i)
		}
		if len(msg.MultiContent)+len(msg.UserInputMultiContent)+len(msg.AssistantGenMultiContent) > 0 {
			return cm.TokenUsage{}, fmt.Errorf("qwen.Counter only supports plain text, message %d has multipart content", i)
		}
		content := strings.TrimSpace(msg.Content)
		var b strings.Builder
		switch msg.Role {
		case schema.System, schema.User, "developer":
			if msg.Role == schema.System && content == "" {
				continue
			}
			system = system || (i == 0 && msg.Role == schema.System)
			fmt.Fprintf(&b, "<|im_start|>%s\n%s<|im_end|>\n", msg.Role, content)
		case schema.Assistant:
			fmt.Fprintf(&b, "<|im_start|>assistant\n<think>\n%s\n</think>\n\n%s", strings.TrimSpace(msg.ReasoningContent), content)
			for j, call := range msg.ToolCalls {
				if j > 0 {
					b.WriteByte('\n')
				} else if content != "" {
					b.WriteString("\n\n")
				}
				if err := writeQwenCall(&b, call); err != nil {
					return cm.TokenUsage{}, fmt.Errorf("message %d tool call %d: %w", i, j, err)
				}
			}
			b.WriteString("<|im_end|>\n")
		case schema.Tool:
			if !toolGroup {
				b.WriteString("<|im_start|>user")
			}
			fmt.Fprintf(&b, "\n<tool_response>\n%s\n</tool_response>", content)
			toolGroup = i+1 < len(in.Messages) && in.Messages[i+1] != nil && in.Messages[i+1].Role == schema.Tool
			if !toolGroup {
				b.WriteString("<|im_end|>\n")
			}
		default:
			return cm.TokenUsage{}, fmt.Errorf("unsupported message role %q", msg.Role)
		}
		u.MessageTokens += c.tokens(b.String())
	}
	if len(in.Messages) > 0 {
		u.MessageTokens += c.tokens("<|im_start|>assistant\n<think>\n\n</think>\n\n")
	}
	if len(in.Tools)+len(in.DeferredTools) > 0 {
		// Flash-Next chat_template.jinja 的固定工具说明，去掉每行工具 JSON 后
		// 为 201 tokens。存在 system 时复用其起止标记，增加一个空行。
		u.ToolTokens = 201
		if system {
			u.ToolTokens -= 4
		}
		for _, group := range [][]*schema.ToolInfo{in.Tools, in.DeferredTools} {
			for _, t := range group {
				if err := ctx.Err(); err != nil {
					return cm.TokenUsage{}, err
				}
				line, err := qwenToolJSON(t)
				if err != nil {
					return cm.TokenUsage{}, err
				}
				u.ToolTokens += c.tokens(line + "\n")
			}
		}
	}
	u.TotalTokens = u.MessageTokens + u.ToolTokens
	return u, ctx.Err()
}

// writeQwenCall 按模板展开函数和参数，调用 ID 只用于关联结果。
func writeQwenCall(b *strings.Builder, call schema.ToolCall) error {
	fn := call.Function
	fmt.Fprintf(b, "<tool_call>\n<function=%s>\n", fn.Name)
	if strings.TrimSpace(fn.Arguments) != "" {
		dec := json.NewDecoder(strings.NewReader(fn.Arguments))
		dec.UseNumber()
		if start, err := dec.Token(); err != nil || start != json.Delim('{') {
			return fmt.Errorf("expected JSON object for %s", fn.Name)
		}
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return err
			}
			var value any
			if err := dec.Decode(&value); err != nil {
				return err
			}
			text, ok := value.(string)
			if !ok {
				text, err = qwenJSON(value)
				if err != nil {
					return err
				}
			}
			fmt.Fprintf(b, "<parameter=%s>\n%s\n</parameter>\n", key, text)
		}
		if _, err := dec.Token(); err != nil || !json.Valid([]byte(fn.Arguments)) {
			return fmt.Errorf("invalid arguments for %s", fn.Name)
		}
	}
	b.WriteString("</function>\n</tool_call>")
	return nil
}

func qwenToolJSON(t *schema.ToolInfo) (string, error) {
	if t == nil {
		return "", fmt.Errorf("nil tool definition")
	}
	params, err := t.ParamsOneOf.ToJSONSchema()
	if err != nil {
		return "", err
	}
	type function struct {
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
		Parameters  any    `json:"parameters"`
	}
	return qwenJSON(struct {
		Type     string   `json:"type"`
		Function function `json:"function"`
	}{"function", function{t.Name, t.Desc, params}})
}

// 与聊天模板的 tojson 保持相同的分隔空格，保留字符串内部的逗号和冒号。
func qwenJSON(v any) (string, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	lines := strings.Split(b.String(), "\n")
	b.Reset()
	for _, line := range lines {
		line = strings.TrimLeft(line, " ")
		b.WriteString(line)
		if strings.HasSuffix(line, ",") {
			b.WriteByte(' ')
		}
	}
	return b.String(), nil
}
