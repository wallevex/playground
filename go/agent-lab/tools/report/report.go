// Package report 提供查询虚构学生学习报告的 Eino 工具。
package report

import (
	"context"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
)

type Request struct {
	Name   string `json:"name" jsonschema:"description=学生姓名"`
	Period string `json:"period,omitempty" jsonschema:"description=可选报告期，如期中或第9周。留空返回全部报告"`
}

type result struct {
	Report  *Report `json:"report,omitempty"`
	Message string  `json:"message,omitempty"`
}

func New() (tool.InvokableTool, error) {
	students, err := loadStudents()
	if err != nil {
		return nil, err
	}
	return utils.InferTool("get_learning_report", "按姓名查询学生成绩和教师评语。姓名缺失时先询问家长。", func(ctx context.Context, req Request) (result, error) {
		if err := ctx.Err(); err != nil {
			return result{}, err
		}
		if strings.TrimSpace(req.Name) == "" {
			return result{Message: "请提供学生姓名。"}, nil
		}
		report, ok := lookup(students, req)
		if !ok {
			return result{Message: "未查到对应报告，请核对姓名和报告期。"}, nil
		}
		return result{Report: &report}, nil
	})
}
