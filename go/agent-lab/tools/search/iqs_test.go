package search

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSearchTool(t *testing.T) {
	t.Setenv("IQS_API_KEY", "")
	calls := 0
	offline := errors.New("offline")
	title := strings.Repeat("标题", 60) + "（完整）"
	snippet := strings.Repeat("摘要", 118) + "[公告原文](https://example.org/full)\n第二段。"
	httpClient := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		calls++
		if _, ok := r.Context().Deadline(); !ok {
			t.Fatal("missing timeout")
		}
		if r.Method != http.MethodPost || r.URL.String() != "https://cloud-iqs.aliyuncs.com/search/unified" ||
			r.Header.Get("Authorization") != "Bearer test-key" || r.Header.Get("Content-Type") != "application/json" {
			t.Fatal("incorrect IQS endpoint or headers")
		}
		var body struct {
			Query  string         `json:"query"`
			Engine string         `json:"engineType"`
			Params map[string]int `json:"advancedParams"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Engine != "CNLiteBasic" || body.Params["numResults"] != 5 {
			t.Fatalf("unexpected IQS request: %+v, %v", body, err)
		}
		switch body.Query {
		case "offline":
			return nil, offline
		case "教育部 最新政策":
			data, _ := json.Marshal(map[string]any{"pageItems": []map[string]string{
				{"link": "javascript:alert(1)"},
				{"title": title, "link": "https://example.org/notice", "snippet": snippet},
			}})
			return response(200, string(data)), nil
		case "empty":
			return response(200, `{"pageItems":[]}`), nil
		case "denied":
			return response(403, `{"requestId":"req1","errorCode":"Retrieval.InvalidAPIKey","errorMessage":"test-key"}`), nil
		case "bad":
			return response(200, "invalid JSON"), nil
		default:
			t.Fatalf("unexpected query: %s", body.Query)
			return nil, nil
		}
	})}
	tool, err := newTool(httpClient, []string{"朵朵"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tool.InvokableRun(t.Context(), `{"query":"公开政策"}`); err == nil || !strings.Contains(err.Error(), "IQS_API_KEY") {
		t.Fatalf("expected missing key error, got %v", err)
	}
	t.Setenv("IQS_API_KEY", "test-key")
	for _, q := range []string{"", "朵 朵的成绩", "数学 78", "89分", "a@example.org", strings.Repeat("搜", 501)} {
		input, _ := json.Marshal(Request{Query: q})
		if _, err := tool.InvokableRun(t.Context(), string(input)); err == nil {
			t.Fatalf("accepted %q", q)
		}
	}
	if calls != 0 {
		t.Fatal("invalid query sent to network")
	}
	raw, err := tool.InvokableRun(t.Context(), `{"query":" 教育部 最新政策 "}`)
	if err != nil {
		t.Fatal(err)
	}
	var results []Result
	if err := json.Unmarshal([]byte(raw), &results); err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].URL != "https://example.org/notice" || results[0].Title != title || results[0].Summary != snippet {
		t.Fatalf("unexpected results: %s", raw)
	}
	if _, err := tool.InvokableRun(t.Context(), `{"query":"offline"}`); !errors.Is(err, offline) {
		t.Fatalf("expected network error, got %v", err)
	}
	if _, err := tool.InvokableRun(t.Context(), `{"query":"denied"}`); err == nil || !strings.Contains(err.Error(), "Retrieval.InvalidAPIKey") || strings.Contains(err.Error(), "test-key") {
		t.Fatalf("expected safe IQS error, got %v", err)
	}
	if raw, err := tool.InvokableRun(t.Context(), `{"query":"empty"}`); err != nil || raw != "[]" {
		t.Fatalf("empty response: %s, %v", raw, err)
	}
	if _, err := tool.InvokableRun(t.Context(), `{"query":"bad"}`); err == nil {
		t.Fatal("malformed response accepted")
	}
}

func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}
}
