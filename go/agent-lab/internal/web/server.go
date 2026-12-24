// Package web 为本机聊天界面提供同源 API。静态资源仅包含显式嵌入的文件。
package web

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
	"github.com/wallevex/playground/go/agent-lab/internal/chat"
)

//go:embed index.html style.css app.js replay.html
var files embed.FS

type sessions interface {
	List(context.Context) ([]chat.Session, error)
	Find(context.Context, string) (chat.Session, error)
	Touch(context.Context, string, string) error
	Delete(context.Context, string, int64) error
}
type history interface {
	LoadMessages(context.Context, string, cm.HistoryQuery) ([]cm.Record, error)
	LoadSummary(context.Context, string) (*cm.Summary, error)
}
type conversation interface {
	Ask(context.Context, string, string, func(schema.ToolCall)) (string, error)
	Status(context.Context, string) (cm.ContextStatus, error)
}
type server struct {
	sessions   sessions
	history    history
	chat       conversation
	titleModel model.BaseChatModel
	modelName  string
	active     sync.Map
}

func New(s sessions, h history, c conversation, title model.BaseChatModel, modelName string) http.Handler {
	app := &server{sessions: s, history: h, chat: c, titleModel: title, modelName: modelName}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/sessions", app.list)
	mux.HandleFunc("GET /api/session", app.session)
	mux.HandleFunc("DELETE /api/session", app.deleteSession)
	mux.HandleFunc("POST /api/chat", app.send)
	mux.Handle("GET /", http.FileServerFS(files))
	protected := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		if host != "127.0.0.1" && host != "localhost" {
			http.Error(w, "仅允许本机访问", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Path != "/replay.html" {
			w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
		}
		protected.ServeHTTP(w, r)
	})
}

func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, status int, msg string) {
	respond(w, status, map[string]string{"error": msg})
}

func (s *server) list(w http.ResponseWriter, r *http.Request) {
	items, err := s.sessions.List(r.Context())
	if err != nil {
		fail(w, 500, "无法读取会话列表，请检查 MySQL 连接和会话表。")
		return
	}
	if items == nil {
		items = []chat.Session{}
	}
	respond(w, 200, items)
}

func validID(id string) bool {
	return id != "" && len(id) <= 191 && strings.TrimSpace(id) == id && !strings.ContainsAny(id, "\r\n\t\x00")
}

// 仅投影界面需要的字段，不返回模型内部推理、响应头等元数据。
type message struct {
	Seq     int64             `json:"seq"`
	Role    string            `json:"role"`
	Content string            `json:"content"`
	Calls   []schema.ToolCall `json:"calls,omitempty"`
	ToolID  string            `json:"toolID,omitempty"`
}

func (s *server) session(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.URL.Query().Get("id")
	if id == "" {
		id = rand.Text()[:12]
	}
	if !validID(id) {
		fail(w, 400, "无效的会话 ID")
		return
	}
	session, err := s.sessions.Find(ctx, id)
	if err != nil {
		fail(w, 500, "读取会话失败")
		return
	}
	rows := []message{}
	if session.LastSeq > 0 {
		records, err := s.history.LoadMessages(ctx, id, cm.HistoryQuery{ThroughSeq: session.LastSeq})
		if err != nil {
			fail(w, 500, "读取对话历史失败")
			return
		}
		for _, record := range records {
			m := record.Message
			rows = append(rows, message{record.Seq, string(m.Role), m.Content, m.ToolCalls, m.ToolCallID})
		}
	}
	summary, err := s.history.LoadSummary(ctx, id)
	if err != nil {
		fail(w, 500, "读取摘要失败")
		return
	}
	payload := map[string]any{"session": session, "messages": rows, "model": s.modelName, "summary": summary}
	status, err := s.chat.Status(ctx, id)
	if err == nil {
		payload["status"] = status
	}
	respond(w, 200, payload)
}

func (s *server) deleteSession(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ID      string
		LastSeq int64
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<10))
	if err != nil || r.Header.Get("Content-Type") != "application/json" ||
		json.Unmarshal(body, &input) != nil || !validID(input.ID) || input.LastSeq <= 0 {
		fail(w, http.StatusBadRequest, "无效的删除请求。")
		return
	}
	if _, busy := s.active.LoadOrStore(input.ID, true); busy {
		fail(w, http.StatusConflict, "会话正在处理中，请稍后重试。")
		return
	}
	defer s.active.Delete(input.ID)
	err = s.sessions.Delete(r.Context(), input.ID, input.LastSeq)
	switch {
	case errors.Is(err, cm.ErrConflict):
		fail(w, http.StatusConflict, "会话已更新或已删除，请刷新后确认。")
	case err != nil:
		fail(w, http.StatusInternalServerError, "删除失败，请刷新会话列表后重试。")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *server) send(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ID       string
		Question string
		LastSeq  int64
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") ||
		json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10)).Decode(&input) != nil ||
		!validID(input.ID) || strings.TrimSpace(input.Question) == "" {
		fail(w, 400, "请检查会话 ID 和消息内容。")
		return
	}
	if _, busy := s.active.LoadOrStore(input.ID, true); busy {
		fail(w, 409, "会话正在处理中，请稍后刷新。")
		return
	}
	defer s.active.Delete(input.ID)
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	item, err := s.sessions.Find(ctx, input.ID)
	if err != nil {
		fail(w, 500, "读取会话失败")
		return
	}
	if item.LastSeq != input.LastSeq {
		fail(w, 409, "会话已更新，请刷新后再发送。")
		return
	}

	// 每行一个事件，工具调用、完整回复和标题更新分别通知页面。
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	enc := json.NewEncoder(w)
	emit := func(kind, text string) {
		if enc.Encode(map[string]string{"type": kind, "text": text}) != nil {
			cancel()
			return
		}
		_ = http.NewResponseController(w).Flush()
	}
	emit("start", "正在准备上下文")
	question := strings.TrimSpace(input.Question)
	answer, err := s.chat.Ask(ctx, item.ID, question, func(call schema.ToolCall) { emit("tool", call.Function.Name) })
	if err != nil {
		emit("error", publicError(err))
		return
	}
	emit("answer", answer)
	if item.LastSeq == 0 {
		item.Title, _ = chat.Title(ctx, s.titleModel, question, answer)
	}
	if err := s.sessions.Touch(ctx, item.ID, item.Title); err != nil {
		emit("warning", "对话已保存，标题或时间未更新。")
	}
	emit("done", item.Title)
}

func publicError(err error) string {
	switch {
	case errors.Is(err, cm.ErrBudgetExceeded):
		return "输入超过可用空间。请缩短问题、限定报告期，或用 -input 4096 启动服务。"
	case errors.Is(err, cm.ErrConflict):
		return "会话已更新，请刷新后重试。"
	case errors.Is(err, context.DeadlineExceeded):
		return "请求超时，请检查网络后重试。"
	case strings.Contains(err.Error(), "IQS_API_KEY"):
		return "联网搜索需要配置 IQS_API_KEY。"
	case strings.Contains(err.Error(), "IQS 搜索失败"):
		return "联网搜索暂时不可用，请检查 IQS 服务或稍后重试。"
	case strings.Contains(err.Error(), "401") || strings.Contains(err.Error(), "403"):
		return "模型鉴权失败，请检查百炼密钥和模型访问权限。"
	default:
		return "本轮未完成，请检查模型连接或稍后重试。"
	}
}
