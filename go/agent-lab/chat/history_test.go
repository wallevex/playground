package chat

import (
	"context"
	"fmt"
	"testing"

	"github.com/cloudwego/eino/schema"
	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
	"github.com/wallevex/playground/go/agent-lab/contextmanager/counters/approx"
)

type summaryProbe struct {
	*history
	messages []*schema.Message
	saved    cm.Summary
}

func (p *summaryProbe) Summarize(_ context.Context, req cm.SummarizeRequest) (string, error) {
	p.messages = req.Messages
	return "已查询成绩。", nil
}

func (p *summaryProbe) SaveSummary(_ context.Context, _ string, s cm.Summary) error {
	p.saved = s
	return nil
}

func TestOmitBrokenRepliesFromModelAndSummary(t *testing.T) {
	call := schema.ToolCall{ID: "report", Function: schema.FunctionCall{Name: "get_learning_report", Arguments: "{}"}}
	truncated := schema.AssistantMessage("模型截断", nil)
	truncated.ResponseMeta = &schema.ResponseMeta{FinishReason: "length"}
	turns := [][]*schema.Message{
		{schema.UserMessage("查成绩"), schema.AssistantMessage("正在查询。", []schema.ToolCall{call}),
			{Role: schema.Tool, ToolCallID: call.ID, Content: "数学 98 分"}, schema.AssistantMessage("成绩概览\n\n| 科目 |", nil)},
		{schema.UserMessage("再查一下"), schema.AssistantMessage("已查到小", nil)},
		{schema.UserMessage("继续"), truncated},
		{schema.UserMessage("数学呢"), schema.AssistantMessage("数学 98 分", nil)},
	}
	probe := &summaryProbe{history: &history{rows: map[string][]cm.Record{}}}
	for i, turn := range turns {
		var rows []cm.Record
		for j, msg := range turn {
			rows = append(rows, cm.Record{ID: fmt.Sprintf("%d-%d", i, j), TurnID: fmt.Sprint(i), Message: msg})
		}
		if err := probe.AppendTurn(t.Context(), "s", fmt.Sprint(i), rows); err != nil {
			t.Fatal(err)
		}
	}
	raw := probe.rows["s"]
	manager, err := cm.New(cm.Config{Budget: cm.BudgetConfig{ContextWindow: 4096}, AutoSummary: true, SummaryMaxTokens: 128}, ModelHistory(probe), probe, approx.Counter{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := manager.Prepare(t.Context(), cm.PrepareRequest{SessionID: "s", Current: schema.UserMessage("如何沟通？")})
	if err != nil {
		t.Fatal(err)
	}
	last := raw[len(raw)-1]
	if _, err = manager.UpdateSummary(t.Context(), "s", last.ID, ""); err != nil {
		t.Fatal(err)
	}
	if probe.saved.CoveredThroughID != last.ID || probe.saved.CoveredThroughSeq != last.Seq {
		t.Fatalf("cursor changed: %+v", probe.saved)
	}
	if len(got.Context.Messages) != len(raw)+1 || len(probe.messages) != len(raw) {
		t.Fatal("lost messages")
	}
	for i, row := range raw {
		for _, msgs := range [][]*schema.Message{got.Context.Messages, probe.messages} {
			if i == 3 || i == 5 || i == 7 {
				if msgs[i].Content != omittedReply || row.Message.Content == omittedReply {
					t.Fatalf("fragment leaked or raw history overwritten at %d", i)
				}
			} else if msgs[i] != row.Message {
				t.Fatalf("changed valid message %d", i)
			}
		}
	}
	if raw[3].Message.Content != "成绩概览\n\n| 科目 |" || raw[5].Message.Content != "已查到小" || raw[7].Message != truncated {
		t.Fatal("changed stored replies")
	}
}
