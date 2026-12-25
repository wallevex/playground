// 终端多轮对话。默认创建新会话，-list 查看历史，-session ID 继续对话。
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/wallevex/playground/go/agent-lab/chat"
	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
	"github.com/wallevex/playground/go/agent-lab/contextmanager/counters/qwen"
	"github.com/wallevex/playground/go/agent-lab/contextmanager/stores/mysql"
	"github.com/wallevex/playground/go/agent-lab/contextmanager/summarizers/llm"
	"github.com/wallevex/playground/go/agent-lab/models"
)

func main() {
	id := flag.String("session", "OQIRRXENIKK4", "指定会话 ID，留空自动生成，已有 ID 将恢复历史")
	list := flag.Bool("list", false, "列出历史会话和标题后退出")
	autoTitle := flag.Bool("auto-title", true, "首轮后用模型生成标题，关闭时使用首问片段")
	migrate := flag.Bool("migrate", true, "创建缺失的 cm_* 和 chat_sessions 表")
	flag.Parse()
	if flag.NArg() != 0 || (*list && *id != "") {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(context.Background(), *id, *list, *autoTitle, *migrate); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, id string, list, autoTitle, migrate bool) error {
	if len(id) > 191 || strings.TrimSpace(id) != id || strings.ContainsAny(id, "\r\n\t") {
		return fmt.Errorf("会话 ID 不能超过 191 字节，不能包含首尾空格、换行或制表符")
	}
	dsn := os.Getenv("MYSQL_DSN")
	if dsn == "" {
		return fmt.Errorf("请设置 MYSQL_DSN，参见 .env.example")
	}
	db, err := mysql.OpenDB(ctx, dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	store, err := mysql.New(db)
	if err != nil {
		return err
	}
	sessions := chat.Sessions{DB: db}
	if migrate {
		if err := store.Migrate(ctx); err != nil {
			return err
		}
		if err := sessions.Migrate(ctx); err != nil {
			return err
		}
	}
	if list {
		items, err := sessions.List(ctx)
		if err != nil {
			return err
		}
		if len(items) == 0 {
			fmt.Println("还没有已保存的会话。")
			return nil
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 3, ' ', 0)
		fmt.Fprintln(w, "ID\t最近对话\t标题")
		for _, item := range items {
			fmt.Fprintf(w, "%s\t%s\t%s\n", item.ID, item.Updated, item.Title)
		}
		return w.Flush()
	}
	if id == "" {
		id = rand.Text()[:12]
	}
	session, err := sessions.Find(ctx, id)
	if err != nil {
		return err
	}
	chatModel, err := models.NewQwen(ctx, modelName, baseURL, modelTimeout)
	if err != nil {
		return err
	}
	counter, err := qwen.New(tokenizerPath)
	if err != nil {
		return fmt.Errorf("加载 %s 失败，请从 agent-lab 根目录运行并检查分词文件: %w", tokenizerPath, err)
	}
	summarizer, err := llm.New(chatModel, counter, summaryConfig)
	if err != nil {
		return err
	}
	manager, err := cm.New(managerConfig, chat.ModelHistory(store), summarizer, counter)
	if err != nil {
		return err
	}
	service, err := chat.New(ctx, chatModel, modelName, managerConfig.Budget.MaxOutputTokens, manager, store)
	if err != nil {
		return err
	}

	if session.LastSeq == 0 {
		fmt.Printf("新会话 %s（首轮成功后保存）\n", id)
	} else {
		fmt.Printf("继续会话 %s · %s\n", id, session.Title)
		history, err := store.LoadMessages(ctx, id, cm.HistoryQuery{AfterSeq: max(0, session.LastSeq-previewMessages), ThroughSeq: session.LastSeq})
		if err != nil {
			return err
		}
		for _, r := range history {
			msg := r.Message
			switch msg.Role {
			case schema.User:
				fmt.Println("你 ›", msg.Content)
			case schema.Assistant:
				if len(msg.ToolCalls) == 0 {
					fmt.Println("助手 ›", msg.Content)
				}
			}
		}
	}
	var titleModel model.BaseChatModel
	if autoTitle {
		titleModel = chatModel
	}
	return interact(ctx, os.Stdin, os.Stdout, session, service, titleModel, sessions.Touch)
}

type conversation interface {
	Ask(context.Context, string, string, func(schema.ToolCall)) (string, error)
	Status(context.Context, string) (cm.ContextStatus, error)
}

func interact(ctx context.Context, in io.Reader, out io.Writer, session chat.Session, service conversation, titleModel model.BaseChatModel, touch func(context.Context, string, string) error) error {
	fmt.Fprintf(out, "每行发送一条消息，/status 查看上下文，/exit 退出。下次使用 -session %s 续聊。\n", session.ID)
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	for {
		fmt.Fprint(out, "\n你 › ")
		if !scanner.Scan() {
			fmt.Fprintln(out)
			return scanner.Err()
		}
		question := strings.TrimSpace(scanner.Text())
		switch question {
		case "":
			continue
		case "/status":
			printStatus(ctx, out, session.ID, service)
			continue
		case "/exit", "/quit":
			return nil
		}
		turn, cancel := context.WithTimeout(ctx, turnTimeout)
		answer, err := service.Ask(turn, session.ID, question, func(call schema.ToolCall) {
			fmt.Fprintf(out, "[工具] %s(%s)\n", call.Function.Name, call.Function.Arguments)
		})
		cancel()
		if err != nil {
			fmt.Fprintln(out, "[错误]", err)
			continue
		}
		fmt.Fprintln(out, "助手 ›", answer)
		if session.Title == "" {
			session.Title, err = chat.Title(ctx, titleModel, question, answer)
			if err != nil {
				fmt.Fprintln(out, "[提示] 自动标题生成失败，已使用首问片段。")
			}
			fmt.Fprintln(out, "[标题]", session.Title)
		}
		if err := touch(ctx, session.ID, session.Title); err != nil {
			fmt.Fprintln(out, "[提示] 对话已保存，标题或最近对话时间更新失败：", err)
		}
	}
}
