// 本机 Web 入口。与 CLI 共用同一套 MySQL 会话和 Eino 对话流程。
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/wallevex/playground/go/agent-lab/chat"
	"github.com/wallevex/playground/go/agent-lab/cmd/demo/web"
	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
	"github.com/wallevex/playground/go/agent-lab/contextmanager/counters/qwen"
	"github.com/wallevex/playground/go/agent-lab/contextmanager/stores/mysql"
	"github.com/wallevex/playground/go/agent-lab/contextmanager/summarizers/llm"
	"github.com/wallevex/playground/go/agent-lab/models"
)

const (
	tokenizerJSONDownloadURL = "https://modelscope.cn/models/Qwen/Qwen3.8-Flash-Next/resolve/master/tokenizer.json"
)

func main() {
	if err := run(context.Background()); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	port := flag.Int("port", 8088, "本机 HTTP 端口")
	migrate := flag.Bool("migrate", true, "创建缺失的会话表")
	autoTitle := flag.Bool("auto-title", true, "新会话首轮后生成标题")
	input := flag.Int("input", 4096, "主模型可用输入 tokens")
	output := flag.Int("output", 4096, "主模型单次输出上限 tokens")
	flag.Parse()
	if *port < 1 || *port > 65535 || *input < 512 || *input > 128000 {
		return fmt.Errorf("端口或输入预算超出范围")
	}
	if *output <= 0 {
		return fmt.Errorf("输出上限必须大于 0")
	}
	if err := loadLocalEnv(); err != nil {
		return err
	}
	if os.Getenv("MYSQL_DSN") == "" {
		return fmt.Errorf("请设置 MYSQL_DSN，或配置模块根目录的 .env.local")
	}
	db, err := mysql.OpenDB(ctx, os.Getenv("MYSQL_DSN"))
	if err != nil {
		return err
	}
	defer db.Close()
	store, err := mysql.New(db)
	if err != nil {
		return err
	}
	sessions := chat.Sessions{DB: db}
	if *migrate {
		if err := store.Migrate(ctx); err != nil {
			return err
		}
		if err := sessions.Migrate(ctx); err != nil {
			return err
		}
	}
	const modelName = qwen.FlashModel
	llmModel, err := models.NewQwen(ctx, modelName, "https://dashscope.aliyuncs.com/compatible-mode/v1", 60*time.Second)
	if err != nil {
		return err
	}
	counter, err := qwen.New("models/tokenizer.json")
	if err != nil {
		return fmt.Errorf("请在 agent-lab 根目录运行并确认分词文件存在: %w 下载地址: %v", err, tokenizerJSONDownloadURL)
	}
	// 给摘要模型留出写完句子的空间，入库前仍按主模型的 512 tokens 预算验收。
	summarizer, err := llm.New(llmModel, counter, llm.Config{Model: modelName, MaxInputTokens: 24000, MaxOutputTokens: 1024})
	if err != nil {
		return err
	}
	budget := cm.BudgetConfig{MaxOutputTokens: *output, ReservedTokens: 256, CompressionThreshold: .85, TargetRatio: .7}
	budget.ContextWindow = *input + budget.MaxOutputTokens + budget.ReservedTokens
	manager, err := cm.New(cm.Config{Budget: budget, AutoSummary: true, SummaryMaxTokens: 512}, chat.ModelHistory(store), summarizer, counter)
	if err != nil {
		return err
	}
	service, err := chat.New(ctx, llmModel, modelName, budget.MaxOutputTokens, manager, store)
	if err != nil {
		return err
	}
	var titleModel model.BaseChatModel
	if *autoTitle {
		titleModel = llmModel
	}
	server := http.Server{
		Addr:              fmt.Sprintf("127.0.0.1:%d", *port),
		Handler:           web.New(sessions, store, service, titleModel, modelName),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 4 * time.Minute, IdleTimeout: time.Minute,
	}
	log.Printf("Agent Lab · http://%s", server.Addr)
	return server.ListenAndServe()
}

// 只读取应用用到的三个配置项，已设置的进程环境变量优先。不执行文件中的任何命令。
func loadLocalEnv() error {
	f, err := os.Open(".env.local")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		key, value, ok := strings.Cut(strings.TrimPrefix(lines.Text(), "\ufeff"), "=")
		key = strings.TrimSpace(key)
		if !ok || (key != "MYSQL_DSN" && key != "DASHSCOPE_API_KEY" && key != "IQS_API_KEY") {
			continue
		}
		if _, set := os.LookupEnv(key); set {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[0] == value[len(value)-1] {
			value = value[1 : len(value)-1]
		}
		if err := os.Setenv(key, value); err != nil {
			return err
		}
	}
	return lines.Err()
}
