package chat

import (
	"encoding/json"
	"errors"
	"log"
	"regexp"
	"strings"

	"github.com/cloudwego/eino-ext/libs/acl/openai"
	"github.com/cloudwego/eino/schema"
	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
	"github.com/wallevex/playground/go/agent-lab/tools/search"
)

var (
	ErrIncompleteMarkdown = errors.New("回复中的表格或链接未写完")
	ErrUnverifiedSearch   = errors.New("检索声明或来源链接与工具记录不符")
	ErrPendingQuery       = errors.New("最终回复只有查询进度，缺少结果")

	searchClaim   = regexp.MustCompile(`(已经?|刚刚?|我|本次|重新)([为帮给][您你]|又|专门|重新|进行了|定向|联网|上网)*(检索到|搜索到|搜到|检索了|搜索了|搜了|定向搜索|联网搜索|上网查)`)
	searchRequest = regexp.MustCompile(`搜索|联网|上网|检索|补搜|论文|文章|链接|参考文献`)
	webLink       = regexp.MustCompile(`https?://[^\s<>\[\]()|，。！？；、"“”《》]+`)
	openLink      = regexp.MustCompile(`\[[^\]\n]+\]\([^\)\n]*$`)

	queryProgress = regexp.MustCompile(`^(查询|搜索|检索)中|^(我|让我|正在?|这就|马上|现在|[为帮给][您你])` +
		`(会|正在?|这就|马上|现在|将要?|来|先|再|去|[为帮给][您你]|联网|上网)*` +
		`(查询|查一下|查一查|查查|查找|查|调取|搜索|检索|搜一下|获取)`)
	queryOutcome = regexp.MustCompile(`^(了|到|不|过|的|结果|失败|成功|完成|需要)|[：:？?]|[0-9] *分`)
	waitPhrase   = regexp.MustCompile(`^(请[您你]?)?(稍等|稍候|耐心等待)(一下|片刻|一会儿?)?[哦哈呀吧]?$`)
)

// 只检查最终文本。即使已调用工具，也需要用结果完成回答。
func onlyQueryProgress(text string) bool {
	pending := false
	for _, part := range strings.FieldsFunc(text, func(r rune) bool {
		return strings.ContainsRune("，,。.!！…；;\n", r)
	}) {
		part = strings.Trim(part, " \t\r*~～🔍🔎")
		switch part {
		case "", "好", "好的", "好嘞", "收到", "没问题", "可以", "您好", "家长您好":
			continue
		}
		if waitPhrase.MatchString(part) {
			pending = true
			continue
		}
		action := queryProgress.FindString(part)
		if action == "" || queryOutcome.MatchString(part[len(action):]) {
			return false
		}
		pending = true
	}
	return pending
}

// 只检查回复末尾。finish_reason=stop 也可能只返回表头或半行数据。
func incompleteMarkdown(text string) bool {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	if openLink.MatchString(last) {
		return true
	}
	if !strings.HasPrefix(last, "|") {
		return false
	}
	columns := func(line string) int {
		line = strings.ReplaceAll(line, `\|`, "")
		return 1 + strings.Count(strings.Trim(strings.TrimSpace(line), "|"), "|")
	}
	start := len(lines) - 1
	for start > 0 && strings.HasPrefix(strings.TrimSpace(lines[start-1]), "|") {
		start--
	}
	if start == len(lines)-1 {
		return columns(last) >= 2 && strings.HasSuffix(last, "|")
	}
	separator := strings.Trim(lines[start+1], " |:-\t\r") == "" && strings.Contains(lines[start+1], "-")
	return separator && (start+2 == len(lines) || columns(last) < columns(lines[start]))
}

// 只信任与 web_search 调用 ID 配对的结果，不把模型以前写过的链接当作检索证据。
func addSources(links map[string]bool, calls map[string]bool, msg *schema.Message) bool {
	for _, call := range msg.ToolCalls {
		calls[call.ID] = call.Function.Name == "web_search"
	}
	if msg.Role != schema.Tool || !calls[msg.ToolCallID] {
		return false
	}
	var items []search.Result
	if json.Unmarshal([]byte(msg.Content), &items) != nil {
		return false
	}
	for _, item := range items {
		links[item.URL] = true
	}
	return true
}

func checkReply(prepared []*schema.Message, records []cm.Record) error {
	text := records[len(records)-1].Message.Content
	if onlyQueryProgress(text) {
		return ErrPendingQuery
	}
	links := make(map[string]bool)
	calls := make(map[string]bool)
	searched := false
	for _, r := range records {
		if addSources(links, calls, r.Message) {
			searched = true
		}
	}
	if !searched && searchClaim.MatchString(text) {
		return ErrUnverifiedSearch
	}
	if incompleteMarkdown(text) {
		return ErrIncompleteMarkdown
	}
	question := records[0].Message.Content
	if searched || searchRequest.MatchString(question) {
		// 追问可引用仍在上下文中的旧搜索结果和本次用户提供的链接。
		calls = make(map[string]bool)
		for _, msg := range prepared {
			addSources(links, calls, msg)
		}
		for _, url := range webLink.FindAllString(question, -1) {
			links[url] = true
		}
		for _, url := range webLink.FindAllString(text, -1) {
			if !links[strings.TrimRight(url, ".,;")] && !links[url] {
				return ErrUnverifiedSearch
			}
		}
	}
	return nil
}

func retryHint(issue error) string {
	if issue == ErrPendingQuery {
		return "上次只回复了查询进度。有对应结果就直接回答，否则查成绩请调用 get_learning_report，查公开资料请调用 web_search。缺姓名先追问，无法查询就说明原因。"
	}
	if issue == ErrUnverifiedSearch {
		return "上次回复缺乏检索依据。需要新来源请调用 web_search，只引用已有结果或用户给出的链接。用简短列表完整回答，不要用表格。"
	}
	return "上次表格或链接没有写完。请复用已有结果，改用简短编号列表重新完整回答，写完每条链接。"
}

func logRejectedReply(msg *schema.Message, issue error, attempt int) {
	var meta schema.ResponseMeta
	if msg.ResponseMeta != nil {
		meta = *msg.ResponseMeta
	}
	var usage schema.TokenUsage
	if meta.Usage != nil {
		usage = *meta.Usage
	}
	log.Printf("校验回复失败 attempt=%d reason=%v request_id=%.120q finish_reason=%.48q input=%d output=%d",
		attempt+1, issue, openai.GetRequestID(msg), meta.FinishReason, usage.PromptTokens, usage.CompletionTokens)
}
