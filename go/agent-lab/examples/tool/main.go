// 直接执行单个 Eino 工具，无需模型密钥和数据库。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/cloudwego/eino/components/tool"

	"github.com/wallevex/playground/go/agent-lab/tools/report"
	"github.com/wallevex/playground/go/agent-lab/tools/search"
)

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("用法: tools report 姓名 [报告期] 或 tools search 关键词")
	}
	var t tool.InvokableTool
	var input any
	var err error
	switch args[0] {
	case "report":
		t, err = report.New()
		input = report.Request{Name: args[1], Period: strings.Join(args[2:], " ")}
	case "search":
		names, e := report.StudentNames()
		if e != nil {
			return e
		}
		t, err = search.New(ctx, names...)
		input = search.Request{Query: strings.Join(args[1:], " ")}
	default:
		return fmt.Errorf("未知工具 %q，可选 report 或 search", args[0])
	}
	if err != nil {
		return err
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return err
	}
	result, err := t.InvokableRun(ctx, string(payload))
	if err != nil {
		return err
	}
	fmt.Println(result)
	return nil
}
