package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/cloudwego/eino/schema"

	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
	"github.com/wallevex/playground/go/agent-lab/contextmanager/counters/qwen"
	"github.com/wallevex/playground/go/agent-lab/contextmanager/stores/mysql"
	"github.com/wallevex/playground/go/agent-lab/contextmanager/summarizers/llm"
	"github.com/wallevex/playground/go/agent-lab/models"
	"github.com/wallevex/playground/go/agent-lab/tools/report"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	migrate := flag.Bool("migrate", defaultMigrate, "创建缺失的 cm_* 表")
	id := flag.String("session", defaultSession, "会话 ID；相同 ID 会恢复 MySQL 中的历史")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), runTimeout)
	defer cancel()
	dsn := os.Getenv("MYSQL_DSN")
	if dsn == "" {
		return fmt.Errorf("请设置 MYSQL_DSN，如 user:password@tcp(127.0.0.1:3306)/context_manager?charset=utf8mb4")
	}
	mysqlStore, err := mysql.Open(ctx, dsn)
	if err != nil {
		return err
	}
	defer mysqlStore.Close()
	if *migrate {
		if err := mysqlStore.Migrate(ctx); err != nil {
			return err
		}
	}
	if *id == "" {
		*id = fmt.Sprintf("demo-%d", time.Now().UnixNano())
	}
	counter, err := qwen.New(tokenizerPath)
	if err != nil {
		return fmt.Errorf("加载千问分词器 %q 失败，请检查 examples/prepare/config.go 中的 tokenizerPath: %w", tokenizerPath, err)
	}
	chatModel, err := models.NewQwen(ctx, summaryConfig.Model, dashScopeBaseURL, modelTimeout)
	if err != nil {
		return err
	}
	summarizer, err := llm.New(chatModel, counter, summaryConfig)
	if err != nil {
		return err
	}
	var store cm.Store = mysqlStore
	manager, err := cm.New(managerConfig, store, summarizer, counter)
	if err != nil {
		return err
	}

	reportTool, err := report.New()
	if err != nil {
		return err
	}
	info, err := reportTool.Info(ctx)
	if err != nil {
		return err
	}
	last, err := mysqlStore.LastSequence(ctx, *id)
	if err != nil {
		return err
	}
	if last == 0 {
		for i := range min(seedTurns, len(conversation)) {
			turnID := fmt.Sprintf("turn-%02d", i+1)
			records, err := conversation[i].records(ctx, turnID, reportTool)
			if err != nil {
				return err
			}
			if err := store.AppendTurn(ctx, *id, turnID, records); err != nil {
				return err
			}
			fmt.Printf("\n第 %d 轮\n", i+1)
			for _, r := range records {
				printMessage(r.Message)
			}
		}
	}
	prepared, err := manager.Prepare(ctx, prepareRequest(*id, info))
	if err != nil {
		return err
	}
	fmt.Println("\n--- Prepare 后的模型输入 ---")
	fmt.Printf("session=%s tokens=%d estimated=%t history=%v\n", *id, prepared.Usage.TotalTokens, prepared.Usage.Estimated, prepared.HistoryIDs)
	if prepared.Summary != nil {
		fmt.Printf("summary revision=%d covers=%s seq=%d\n", prepared.Summary.Revision, prepared.Summary.CoveredThroughID, prepared.Summary.CoveredThroughSeq)
	}
	fmt.Println()
	for _, msg := range prepared.Context.Messages {
		printMessage(msg)
	}
	return nil
}

func printMessage(msg *schema.Message) {
	if msg.Content != "" {
		fmt.Printf("[%s] %s\n", msg.Role, msg.Content)
	}
	for _, call := range msg.ToolCalls {
		fmt.Printf("[assistant → tool] %s(%s)\n", call.Function.Name, call.Function.Arguments)
	}
}
