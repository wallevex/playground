package web

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"regexp"
	"strings"

	einoopenai "github.com/cloudwego/eino-ext/components/model/openai"
	"github.com/cloudwego/eino/adk"
	"github.com/go-sql-driver/mysql"
	openai "github.com/meguminnnnnnnnn/go-openai"
	"github.com/wallevex/playground/go/agent-lab/chat"
	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
	"github.com/wallevex/playground/go/agent-lab/models/response"
)

func turnFailure(err error, question string) string {
	id := rand.Text()[:10]
	stage := "处理对话"
	var turn *chat.TurnError
	if errors.As(err, &turn) {
		stage = turn.Stage
	}
	reason := publicError(err)
	log.Printf("对话错误 [%s] %s | %s %s", id, stage, reason, diagnostic(err, question))
	return fmt.Sprintf("【%s】%s（日志编号 %s）", stage, reason, id)
}

var (
	serviceCode = regexp.MustCompile("^[A-Za-z0-9_.-]{1,64}$")
	secret      = regexp.MustCompile("(?i)bearer\\s+\\S+|sk-[a-z0-9_-]+|[a-z0-9_.-]+:[^\\s]+@(?:tcp|unix)\\(")
)

// 只记录根因，跳过可能包含工具参数的外层包装和非标准 HTTP 响应正文。
func diagnostic(err error, question string) string {
	var req *openai.RequestError
	if errors.As(err, &req) {
		return fmt.Sprintf("模型 HTTP %d，无法解析错误响应（%T）", req.HTTPStatusCode, req.Err)
	}
	for cause := errors.Unwrap(err); cause != nil; cause = errors.Unwrap(err) {
		// 上一层包含具体的预算或消息校验失败原因。
		if cause == cm.ErrBudgetExceeded || cause == cm.ErrInvalidHistory || cause == cm.ErrConflict {
			break
		}
		err = cause
	}
	msg := err.Error()
	for _, value := range []string{os.Getenv("DASHSCOPE_API_KEY"), os.Getenv("IQS_API_KEY"), os.Getenv("MYSQL_DSN"), strings.TrimSpace(question)} {
		if value != "" {
			msg = strings.ReplaceAll(msg, value, "[已隐藏]")
		}
	}
	return fmt.Sprintf("%T %.1024q", err, secret.ReplaceAllString(msg, "[已隐藏]"))
}

// 页面只显示已知的错误类别、状态码和预算，不回传上游消息或数据库原文。
func publicError(err error) string {
	var api *einoopenai.APIError
	var req *openai.RequestError
	var db *mysql.MySQLError
	var dns *net.DNSError
	var network net.Error
	var syntax *json.SyntaxError
	var output *response.TextError
	var summaryBudget *cm.SummaryBudgetError
	switch {
	case errors.Is(err, chat.ErrIncompleteMarkdown):
		return "模型重试后仍未写完表格或链接。请减少单次请求的条目数。"
	case errors.Is(err, chat.ErrIncompleteReply):
		return "模型重试后仍未写完回复，本轮未保存。请缩小问题范围后重试。"
	case errors.Is(err, chat.ErrUnverifiedSearch):
		return "模型重试后仍无法提供与搜索记录一致的来源，本轮未保存。"
	case errors.Is(err, chat.ErrPendingQuery):
		return "模型重试后仍只回复了查询进度，查询已停止，本轮未保存。请重新提问。"
	case errors.As(err, &output):
		switch output.FinishReason {
		case "":
			return output.Purpose + "未返回有效文本，请检查模型响应格式。"
		case "length":
			if output.Purpose == "回复" {
				return fmt.Sprintf("重试后回复仍被截断（finish_reason=length，输出上限 %d tokens）。本轮未保存，请减少单次提问的条目数或调大 -output。", output.MaxTokens)
			}
			return fmt.Sprintf("%s被截断（finish_reason=length，输出上限 %d tokens）。", output.Purpose, output.MaxTokens)
		case "content_filter":
			return output.Purpose + "被内容过滤（finish_reason=content_filter）。"
		default:
			return output.Purpose + "提前结束，请在终端查看 finish_reason。"
		}
	case errors.As(err, &api):
		return modelError(api.HTTPStatusCode, api.Code)
	case errors.As(err, &req):
		return modelError(req.HTTPStatusCode, nil)
	case errors.As(err, &db):
		return fmt.Sprintf("MySQL 错误 %d，请检查数据库及会话表。", db.Number)
	case errors.As(err, &summaryBudget):
		return summaryBudget.Error() + "。请调大 SummaryMaxTokens 或新建会话。"
	case errors.Is(err, cm.ErrBudgetExceeded):
		return "输入超过可用空间。请缩短问题、限定报告期，或调大 -input 后重启服务。"
	case errors.Is(err, cm.ErrConflict):
		return "会话已更新，请刷新后重试。"
	case errors.Is(err, cm.ErrInvalidCursor):
		return "摘要位置与会话历史不一致，请检查摘要和消息记录。"
	case errors.Is(err, cm.ErrInvalidHistory):
		return "消息序列不完整，请检查工具调用、工具结果和最终回复是否齐全。"
	case errors.Is(err, adk.ErrExceedMaxIterations):
		return "Agent 达到迭代次数上限，请拆分问题或减少工具调用。"
	case errors.Is(err, context.Canceled):
		return "请求已取消。"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		return "请求超时，请检查网络和服务响应时间。"
	case errors.As(err, &dns):
		return "域名解析失败，请检查 DNS 和服务地址。"
	case errors.As(err, &network):
		return "网络连接失败，请检查目标服务、端口和代理设置。"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "连接提前关闭，未收到完整响应。"
	case errors.As(err, &syntax):
		return "JSON 格式错误，请检查模型响应或工具参数。"
	}

	msg := err.Error()
	switch {
	case strings.Contains(msg, "IQS_API_KEY"):
		return "联网搜索需要配置 IQS_API_KEY。"
	case strings.Contains(msg, "IQS 搜索失败"):
		return "联网搜索失败，请检查 IQS 服务和密钥权限。"
	case strings.Contains(msg, "搜索关键词"):
		return "搜索关键词不符合要求，请使用简短的公开关键词，去掉学生姓名、分数和联系方式。"
	case strings.Contains(msg, "received empty choices"):
		return "模型未返回文本回复，请检查模型和响应格式。"
	}
	return "请在启动 demo 的终端按编号查看底层错误。"
}

func modelError(status int, code any) string {
	detail := "模型服务"
	if status > 0 {
		detail += fmt.Sprintf(" HTTP %d", status)
	}
	if value := fmt.Sprint(code); serviceCode.MatchString(value) && !secret.MatchString(value) && value != os.Getenv("DASHSCOPE_API_KEY") && value != os.Getenv("IQS_API_KEY") {
		detail += "（" + value + "）"
	}
	switch status {
	case 400, 422:
		return detail + "。请检查模型参数、消息格式和工具定义。"
	case 401, 403:
		return detail + "。请检查 DASHSCOPE_API_KEY 和模型访问权限。"
	case 404:
		return detail + "。请检查模型名称和接口地址。"
	case 429:
		return detail + "。请求受限，请检查调用频率和可用额度。"
	case 500, 502, 503, 504:
		return detail + "。模型服务或网关异常，请稍后重试。"
	default:
		return detail + "。请按日志编号查看模型服务返回的错误。"
	}
}
