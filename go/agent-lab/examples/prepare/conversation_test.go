package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
	"github.com/wallevex/playground/go/agent-lab/contextmanager/counters/qwen"
	"github.com/wallevex/playground/go/agent-lab/contextmanager/summarizers/llm"
	"github.com/wallevex/playground/go/agent-lab/tools/report"
)

func TestParentConversation(t *testing.T) {
	reportTool, err := report.New()
	if err != nil {
		t.Fatal(err)
	}
	info, err := reportTool.Info(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	history := &sampleHistory{}
	for i, turn := range conversation {
		id := fmt.Sprintf("turn-%02d", i+1)
		records, err := turn.records(t.Context(), id, reportTool)
		if err != nil {
			t.Fatal(err)
		}
		for j := range records {
			records[j].TurnID = id
			records[j].Seq = int64(len(history.rows) + j + 1)
		}
		if err := cm.ValidateTurn(records); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if turn.period == "" {
			if len(records) != 2 {
				t.Fatalf("unexpected report for %s", id)
			}
		} else if len(records) != 4 || records[1].Message.ToolCalls[0].Function.Name != info.Name ||
			!strings.Contains(records[2].Message.Content, turn.period) {
			t.Fatalf("missing report for %s", turn.period)
		}
		history.rows = append(history.rows, records...)
	}

	t.Run("prepare", func(t *testing.T) {
		path := filepath.Join("..", "..", "models", "tokenizer.json")
		if _, err := os.Stat(path); os.IsNotExist(err) {
			t.Skip("local Qwen tokenizer unavailable")
		}
		counter, err := qwen.New(path)
		if err != nil {
			t.Fatal(err)
		}
		summarizer, err := llm.New(&sampleModel{}, counter, summaryConfig)
		if err != nil {
			t.Fatal(err)
		}
		manager, err := cm.New(managerConfig, history, summarizer, counter)
		if err != nil {
			t.Fatal(err)
		}
		req := prepareRequest("test", info)
		got, err := manager.Prepare(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("messages=%d removed=%d retained=%v tokens=%d", len(history.rows), got.RemovedMessages, got.HistoryIDs, got.Usage.TotalTokens)
		if !got.Compressed || got.Summary == nil || got.Context.Messages[len(got.Context.Messages)-1] != req.Current {
			t.Fatal("expected a summary followed by the current question")
		}
		for _, msg := range got.Context.Messages {
			if msg.Role == schema.Tool && strings.Contains(msg.Content, "第10周") {
				return
			}
		}
		t.Fatal("latest report missing from recent history")
	})
}

// 使用本地报告工具和真实分词器，隔离数据库和远程摘要服务。
type sampleHistory struct {
	cm.Store
	rows []cm.Record
}

func (s *sampleHistory) LoadHistory(context.Context, string) (*cm.Summary, []cm.Record, error) {
	return nil, s.rows, nil
}

func (*sampleHistory) SaveSummary(context.Context, string, cm.Summary) error { return nil }

type sampleModel struct{ model.BaseChatModel }

func (*sampleModel) Generate(context.Context, []*schema.Message, ...model.Option) (*schema.Message, error) {
	return schema.AssistantMessage("四年级朵朵在第9周答对了1道应用题。妈妈尝试让她当小老师，讲清题目最后问的是什么。", nil), nil
}
