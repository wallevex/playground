package main

import (
	"context"
	"encoding/json"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
	"github.com/wallevex/playground/go/agent-lab/tools/report"
)

// 示例会话仅关联一名虚构学生。指定 period 的轮次会执行本地报告查询。
type turn struct {
	parent string
	period string
	reply  string
}

var conversation = []turn{
	{
		parent: "我是朵朵妈妈，她上四年级。家长群里说期中成绩出来了，我在手机上没找到，能帮我看一下吗？",
		period: "期中",
		reply:  "查到了。朵朵语文 89，数学 78，英语 94，三科满分都是 100。数学卷上老师特别标了两道应用题。您想先看哪一科？",
	},
	{
		parent: "数学吧。上次单元测验还有 90 呢，怎么一下掉了 12 分？",
		reply:  "单元测验和期中卷考的范围不同，光看分差还说不清原因。您手边有卷子吗？挑一道她当时做错、回家又能做出来的题看看。",
	},
	{
		parent: "有一道是“买了 5 盒铅笔，每盒 12 支，分给同学 18 支，还剩多少支”。她写了 5×12=60 就停了。",
		reply:  "她算出了买来的总数。您可以先把算式遮住，问她“60 支是刚买来时的，还是分完以后的？”再让她用笔画出题目最后问的那句话。",
	},
	{
		parent: "哎，我昨晚脱口而出“你怎么又这么粗心”，她把卷子一推就哭了。今天放学我怎么开口？",
		reply:  "可以先说：“昨晚妈妈看到分数有点着急，说重了，对不起。你当时是不是挺难受的？”说完等一等。她要是还不想看卷子，今天就先聊到这儿。",
	},
	{
		parent: "她后来跟我说，最烦我站在旁边盯着。可我要是不管，她一道题能磨蹭半天。",
		reply:  "试一次让她选：“我去收拾厨房，你想自己做完来找我，还是十分钟后我过来？”约好以后就按她选的来。回来只看她希望您帮忙的那一步。",
	},
	{
		parent: "那这周怎么练？周二、周四她要去游泳，回来都快九点了。",
		reply:  "游泳那两晚就休息。周一、三、五各花十分钟，从当天作业里挑一道题。让她先说题目问什么，做完再说答案表示什么。您只记一件事：她有没有自己发现漏掉的步骤。",
	},
	{
		parent: "周五了，帮我调一下第 9 周的数学小测。她说这次口算全对了。",
		period: "第9周",
		reply:  "她记得没错，口算 6 道全对。应用题答对 1 道，一共答对 7 道。老师提到有两题只写了第一步，和铅笔那道题很像。",
	},
	{
		parent: "刚拿出错题本她就问我：“为什么做对的六道你一句也不提？”我一下就愣住了。",
		reply:  "她在提醒您，她也想让您看见做对的部分。可以接一句：“你说得对，六道口算你都算对了。哪一道你觉得自己算得特别巧？教教我吧。”今晚就让她当一回老师。",
	},
	{
		parent: "她挺爱当小老师的，还给我出了道超市买东西的题。能不能换我故意算错，让她来找？",
		reply:  "可以。比如“买 3 盒酸奶，每盒 8 元，付了 30 元，找回多少？”您写“3×8=24，找回 24 元”，请她给您批改。她要是指出 24 元是花掉的钱，就请她讲讲怎么求找零。",
	},
	{
		parent: "昨天她真拿红笔给我画了个圈，说“妈妈，你没看清问的是找回多少”。这周三临时加了排练，只剩周一和周五能练了。",
		reply:  "那就保留周一和周五，每次十分钟，周三不用补。周一她给您批一道，周五换她自己做一道，看看她会不会主动回头读最后一句。",
	},
	{
		parent: "第 10 周的报告也出了吧？帮我和上周比比，主要看应用题。",
		period: "第10周",
		reply:  "这次应用题 4 道做对了 3 道，比上周多对 2 道。口算仍是 6 道全对。老师还写了句评语：“能主动圈出问题，最后一题漏写单位。”这次她已经把两步都列出来了。",
	},
	{
		parent: "她刚才把卷子拿给我看，第一句话是“这次你先看我做对的地方”。我差点又去指那个漏写的单位。",
		reply:  "可以指着她画的圈说：“这儿是你自己圈出来的吗？我想听你讲讲，这次怎么想到要多算一步的。”等她讲完，再问她愿不愿意一起看看老师的批注。",
	},
}

// 预设家长和助手的台词，工具结果由实际调用生成，调用和返回共用同一个 ID。
func (t turn) records(ctx context.Context, id string, reportTool tool.InvokableTool) ([]cm.Record, error) {
	records := []cm.Record{{ID: id + "-user", Message: schema.UserMessage(t.parent)}}
	if t.period != "" {
		info, err := reportTool.Info(ctx)
		if err != nil {
			return nil, err
		}
		args, err := json.Marshal(report.Request{Name: "朵朵", Period: t.period})
		if err != nil {
			return nil, err
		}
		call := schema.ToolCall{
			ID: id + "-call", Type: "function",
			Function: schema.FunctionCall{Name: info.Name, Arguments: string(args)},
		}
		result, err := reportTool.InvokableRun(ctx, call.Function.Arguments)
		if err != nil {
			return nil, err
		}
		records = append(records,
			cm.Record{ID: call.ID, Message: schema.AssistantMessage("", []schema.ToolCall{call})},
			cm.Record{ID: id + "-result", Message: schema.ToolMessage(result, call.ID)},
		)
	}
	return append(records, cm.Record{ID: id + "-reply", Message: schema.AssistantMessage(t.reply, nil)}), nil
}
