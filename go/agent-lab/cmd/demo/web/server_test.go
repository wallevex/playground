package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"
	"github.com/wallevex/playground/go/agent-lab/chat"
	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
)

type fakeChat struct {
	rows   map[string][]cm.Record
	titles map[string]string
	onAsk  func()
}

func (f *fakeChat) Find(_ context.Context, id string) (chat.Session, error) {
	return chat.Session{ID: id, Title: f.titles[id], LastSeq: int64(len(f.rows[id]))}, nil
}
func (f *fakeChat) Touch(_ context.Context, id, title string) error { f.titles[id] = title; return nil }
func (f *fakeChat) Delete(_ context.Context, id string, seq int64) error {
	if int64(len(f.rows[id])) != seq {
		return cm.ErrConflict
	}
	delete(f.rows, id)
	delete(f.titles, id)
	return nil
}
func (f *fakeChat) List(ctx context.Context) ([]chat.Session, error) {
	var result []chat.Session
	for id := range f.rows {
		item, _ := f.Find(ctx, id)
		result = append(result, item)
	}
	return result, nil
}
func (f *fakeChat) LoadMessages(_ context.Context, id string, q cm.HistoryQuery) ([]cm.Record, error) {
	return f.rows[id][q.AfterSeq:q.ThroughSeq], nil
}
func (f *fakeChat) LoadSummary(context.Context, string) (*cm.Summary, error) { return nil, nil }
func (f *fakeChat) Status(_ context.Context, id string) (cm.ContextStatus, error) {
	return cm.ContextStatus{Usage: cm.TokenUsage{TotalTokens: 100 + len(f.rows[id])}}, nil
}
func (f *fakeChat) Ask(_ context.Context, id, question string, onTool func(schema.ToolCall)) (string, error) {
	if f.onAsk != nil {
		f.onAsk()
	}
	if question == "过长" {
		return "", cm.ErrBudgetExceeded
	}
	call := schema.ToolCall{ID: "call", Function: schema.FunctionCall{Name: "get_learning_report", Arguments: "{}"}}
	onTool(call)
	for _, m := range []*schema.Message{schema.UserMessage(question), schema.AssistantMessage("", []schema.ToolCall{call}), {Role: schema.Tool, ToolCallID: call.ID, Content: "{}"}, schema.AssistantMessage("回复", nil)} {
		f.rows[id] = append(f.rows[id], cm.Record{Seq: int64(len(f.rows[id]) + 1), Message: m})
	}
	return "回复", nil
}

func TestSessionRoundTrip(t *testing.T) {
	f := &fakeChat{rows: map[string][]cm.Record{}, titles: map[string]string{}}
	h := New(f, f, f, nil, "test")
	get := func(path string, dest any) {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost"+path, nil))
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), dest) != nil {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	post := func(id, question string, seq int) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{"ID": id, "Question": question, "LastSeq": seq})
		req := httptest.NewRequest("POST", "http://localhost/api/chat", strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	type snapshot struct {
		Session   chat.Session
		Messages  []message
		Status    cm.ContextStatus
		LastUsage map[string]int
	}
	var a, b snapshot
	get("/api/session", &a)
	get("/api/session", &b)
	id := a.Session.ID
	if id == "" || id == b.Session.ID || len(f.rows) != 0 || a.LastUsage != nil {
		t.Fatal("opening a new session must not write history")
	}
	f.onAsk = func() {
		f.onAsk = nil
		if w := post(id, "重复", 0); w.Code != 409 {
			t.Fatal("concurrent submission accepted")
		}
	}
	w := post(id, "成绩", 0)
	if w.Code != 200 || !w.Flushed {
		t.Fatalf("no events: %v", w)
	}
	decoder := json.NewDecoder(w.Body)
	for _, want := range []string{"start", "tool", "answer", "done"} {
		var event struct{ Type string }
		if err := decoder.Decode(&event); err != nil || event.Type != want {
			t.Fatalf("want %s, got %v %v", want, event, err)
		}
	}
	if w := post(id, "旧页面", 0); w.Code != 409 {
		t.Fatal("stale submission accepted")
	}
	if w := post(id, "再问", 4); w.Code != 200 {
		t.Fatalf("resume failed: %s", w.Body)
	}
	var items []chat.Session
	get("/api/sessions", &items)
	if len(items) != 1 || items[0].Title != "成绩" || items[0].LastSeq != 8 {
		t.Fatalf("list: %+v", items)
	}
	f.rows[id][7].Message.ResponseMeta = &schema.ResponseMeta{Usage: &schema.TokenUsage{PromptTokens: 2687, CompletionTokens: 174}}
	get("/api/session?id="+id, &a)
	if a.LastUsage["input"] != 2687 || a.LastUsage["output"] != 174 {
		t.Fatalf("missing last model usage: %v", a.LastUsage)
	}
	if len(a.Messages) != 8 || a.Messages[2].ToolID != "call" || a.Messages[4].Content != "再问" || a.Status.Usage.TotalTokens != 108 {
		t.Fatalf("history: %+v", a)
	}
	if a.Messages[2].ResultRef != cm.ToolResultRef(f.rows[id][2].Message) || a.Messages[2].Content != "{}" {
		t.Fatal("missing tool reference or original result")
	}
	if w := post(b.Session.ID, "过长", 0); !strings.Contains(w.Body.String(), `"type":"error"`) {
		t.Fatal("missing error event")
	}
	get("/api/session?id="+b.Session.ID, &b)
	if len(b.Messages) != 0 || len(f.titles) != 1 {
		t.Fatal("unexpected messages or title after failure")
	}
}

func TestDeleteSession(t *testing.T) {
	f := &fakeChat{rows: map[string][]cm.Record{"a": make([]cm.Record, 2), "b": make([]cm.Record, 2)}, titles: map[string]string{"a": "甲", "b": "乙"}}
	h := New(f, f, f, nil, "test")
	remove := func(body string, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodDelete, "http://localhost/api/session", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%d, want %d: %s", w.Code, want, w.Body)
		}
	}
	remove(`{"ID":"","LastSeq":2}`, 400)
	remove(`{"ID":"a"}`, 400)
	remove(`{"ID":"a","LastSeq":1}`, 409)
	f.onAsk = func() { remove(`{"ID":"a","LastSeq":2}`, 409) }
	req := httptest.NewRequest(http.MethodPost, "http://localhost/api/chat", strings.NewReader(`{"ID":"a","LastSeq":2,"Question":"继续"}`))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(httptest.NewRecorder(), req)
	remove(`{"ID":"a","LastSeq":6}`, 204)
	remove(`{"ID":"a","LastSeq":6}`, 409)
	if len(f.rows) != 1 || len(f.rows["b"]) != 2 || len(f.titles) != 1 || f.titles["b"] != "乙" {
		t.Fatal("wrong session removed")
	}
}

func TestLocalOnly(t *testing.T) {
	h := New(nil, nil, nil, nil, "")
	for _, url := range []string{"http://untrusted.invalid/api/chat", "http://127.0.0.1:8080/api/chat"} {
		r := httptest.NewRequest(http.MethodPost, url, nil)
		if r.Host == "127.0.0.1:8080" {
			r.Header.Set("Origin", "https://untrusted.invalid")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("unsafe request returned %d", w.Code)
		}
	}
}
