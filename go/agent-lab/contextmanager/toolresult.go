package contextmanager

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"strings"

	"github.com/cloudwego/eino/schema"
)

const originalRef = "contextmanager.tool_ref"

// ToolResultRef 让运行时预览和会话中保存的原始 Tool 消息使用同一引用。
func ToolResultRef(msg *schema.Message) string {
	if ref, ok := msg.Extra[originalRef].(string); ok {
		return ref
	}
	sum := sha256.Sum256([]byte(msg.ToolCallID + "\x00" + msg.Content))
	return fmt.Sprintf("%x", sum[:10])
}

type toolStage int

const (
	previewOld toolStage = iota
	previewFresh
	referenceOnly
)

// messages 是 input.Messages 的子切片。每次改写后试算完整输入，仅采用节省 Token 的替换。
func (m *ContextManager) reduceTools(ctx context.Context, input ModelContext, result *CompactResult, messages []*schema.Message, stage toolStage) error {
	for i, msg := range messages {
		if !m.triggered(result.Usage) || (stage != previewOld && m.fits(result.Usage)) {
			break
		}
		if msg.Role != schema.Tool {
			continue
		}
		_, previewed := msg.Extra[originalRef].(string)
		reduced := *msg
		ref := ToolResultRef(msg)
		if stage == referenceOnly {
			reduced.Content = fmt.Sprintf(`{"result_ref":%q,"omitted":true}`, ref)
		} else {
			if previewed {
				continue
			}
			// 输入窗口较小时也先尝试保留一段文本，避免直接退化成引用。
			reduced.Content = toolPreview(msg.Content, min(m.cfg.ToolResultMaxRunes, m.cfg.Budget.InputBudget()/2))
		}
		if reduced.Content == msg.Content {
			continue
		}
		reduced.Extra = maps.Clone(msg.Extra)
		if reduced.Extra == nil {
			reduced.Extra = make(map[string]any)
		}
		reduced.Extra[originalRef] = ref
		messages[i] = &reduced
		after, err := m.count(ctx, input)
		if err != nil {
			return err
		}
		if after.TotalTokens >= result.Usage.TotalTokens {
			messages[i] = msg
			continue
		}
		if _, changed := result.ToolOriginals[ref]; !changed {
			result.ToolResultsReduced++
		}
		if !previewed {
			if result.ToolOriginals == nil {
				result.ToolOriginals = make(map[string]string)
			}
			result.ToolOriginals[ref] = msg.Content
		}
		result.Usage = after
	}
	return nil
}

// JSON 按结构生成预览，不切断字段或把大整数转换成浮点数。
func toolPreview(raw string, limit int) string {
	if !json.Valid([]byte(raw)) {
		if text := clipText(raw, limit); text != raw {
			return text + "[工具结果已截短]"
		}
		return raw
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var value any
	if dec.Decode(&value) != nil {
		return raw
	}
	changed := false
	var trim func(any) any
	trim = func(v any) any {
		switch x := v.(type) {
		case []any:
			if len(x) > 2 {
				x, changed = x[:2], true
			}
			for i := range x {
				x[i] = trim(x[i])
			}
			return x
		case map[string]any:
			for k, item := range x {
				x[k] = trim(item)
			}
		case string:
			if strings.HasPrefix(x, "https://") || strings.HasPrefix(x, "http://") {
				return x
			}
			if text := clipText(x, min(limit, 160)); text != x {
				changed = true
				return text
			}
		}
		return v
	}
	preview := trim(value)
	if !changed {
		return raw
	}
	data, err := json.Marshal(map[string]any{"truncated": true, "preview": preview})
	if err != nil {
		return raw
	}
	return string(data)
}

var previewLink = regexp.MustCompile(`\[[^\]\n]*\]\(https?://[^)\n]*\)|https?://[^\s<>，。！？；]+`)

func clipText(s string, limit int) string {
	for i := range s {
		if limit == 0 {
			// 预览不要留下半个 Markdown 链接或一段不可访问的网址。
			for _, span := range previewLink.FindAllStringIndex(s, -1) {
				if span[0] >= i {
					break
				}
				if i < span[1] {
					i = span[0]
					break
				}
			}
			return strings.TrimSpace(s[:i]) + "…"
		}
		limit--
	}
	return s
}
