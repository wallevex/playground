// Package search 通过阿里云 IQS 查询公开信息。
package search

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
)

const (
	endpoint   = "https://cloud-iqs.aliyuncs.com/search/unified"
	maxResults = 5
	timeout    = 10 * time.Second
)

type Request struct {
	Query string `json:"query" jsonschema:"description=公开信息关键词，不含学生姓名、成绩或联系方式"`
}

type Result struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Summary string `json:"summary"`
}

// New 注册工具时无需密钥，只有实际搜索才读取 IQS_API_KEY。
func New(ctx context.Context, blockedNames ...string) (tool.InvokableTool, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return newTool(http.DefaultClient, blockedNames)
}

var privateData = regexp.MustCompile(`[0-9]{7,}|[0-9]{1,3}(\.[0-9]+)?分($|[^钟])|(语文|数学|英语)[：:]?[0-9]{1,3}($|[^0-9])|@`)

func newTool(client *http.Client, blockedNames []string) (tool.InvokableTool, error) {
	return utils.InferTool("web_search", "联网搜索时事、政策等公开信息。结果仅作参考，回答时给出来源链接。", func(ctx context.Context, req Request) ([]Result, error) {
		query := strings.TrimSpace(req.Query)
		if query == "" {
			return nil, fmt.Errorf("搜索关键词不能为空")
		}
		if utf8.RuneCountInString(query) > 500 {
			return nil, fmt.Errorf("搜索关键词不能超过 500 个字符")
		}
		// 演示用的基本过滤，仅检查已知姓名和常见的分数、联系方式写法。
		compact := strings.Join(strings.Fields(query), "")
		for _, name := range blockedNames {
			if name != "" && strings.Contains(compact, name) {
				return nil, fmt.Errorf("搜索关键词中不能包含学生姓名")
			}
		}
		if privateData.MatchString(compact) {
			return nil, fmt.Errorf("请移除搜索关键词中的分数或联系方式")
		}
		return searchIQS(ctx, client, query)
	})
}

func searchIQS(ctx context.Context, client *http.Client, query string) ([]Result, error) {
	key := strings.TrimSpace(os.Getenv("IQS_API_KEY"))
	if key == "" {
		return nil, fmt.Errorf("请设置 IQS_API_KEY（阿里云 IQS 搜索服务的 API Key）")
	}
	body, err := json.Marshal(map[string]any{
		"query":          query,
		"engineType":     "CNLiteBasic",
		"advancedParams": map[string]int{"numResults": maxResults},
	})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("阿里云 IQS 搜索失败: %w", err)
	}
	defer resp.Body.Close()

	var data struct {
		RequestID string `json:"requestId"`
		ErrorCode string `json:"errorCode"`
		PageItems []struct {
			Title   string `json:"title"`
			Link    string `json:"link"`
			Snippet string `json:"snippet"`
		} `json:"pageItems"`
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&data)
	if resp.StatusCode != http.StatusOK || data.ErrorCode != "" {
		return nil, fmt.Errorf("阿里云 IQS 搜索失败 (HTTP %d, code=%s, requestId=%s)", resp.StatusCode, data.ErrorCode, data.RequestID)
	}
	if err != nil {
		return nil, fmt.Errorf("解析阿里云 IQS 搜索结果失败: %w", err)
	}
	results := make([]Result, 0, maxResults)
	for _, item := range data.PageItems {
		u, err := url.Parse(item.Link)
		if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
			continue
		}
		results = append(results, Result{
			Title:   shorten(item.Title, 100),
			URL:     u.String(),
			Summary: shorten(item.Snippet, 240),
		})
		if len(results) == maxResults {
			break
		}
	}
	return results, nil
}

func shorten(s string, limit int) string {
	r := []rune(s)
	if len(r) > limit {
		return string(r[:limit-1]) + "…"
	}
	return s
}
