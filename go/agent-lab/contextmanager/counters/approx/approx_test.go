package approx

import (
	"context"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"
	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
)

func TestApproxCounterIncludesTools(t *testing.T) {
	counter := Counter{}
	in := cm.ModelContext{Messages: []*schema.Message{schema.UserMessage("hello")}}
	a, _ := counter.Count(context.Background(), in)
	in.Tools = []*schema.ToolInfo{{Name: "lookup", Desc: strings.Repeat("long description", 100)}}
	b, _ := counter.Count(context.Background(), in)
	if b.TotalTokens <= a.TotalTokens || !b.Estimated {
		t.Fatal("tool schema ignored")
	}
}
