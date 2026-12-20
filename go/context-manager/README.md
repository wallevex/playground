# Context Manager（MySQL 版）

这是一次不兼容的接口升级。生产存储仅使用 MySQL，已移除 MemoryStore。
会话原始消息、工具调用及结果仍通过 Eino schema.Message 完整保存；生成上下文时才构造临时视图。

## 快速开始

需要 Go 1.25+，以及一个已创建的 MySQL 8.x 数据库（建议独立数据库）。

```powershell
cd D:\huhaolong\codes\playground\go\context-manager
$env:MYSQL_DSN = 'user:password@tcp(127.0.0.1:3306)/context_manager?charset=utf8mb4'
$env:DASHSCOPE_API_KEY = '你的百炼 API Key'
$env:QWEN_MODEL = 'qwen-plus'
# 首次：在 DSN 指定的数据库中创建缺失的 cm_* 表，并运行示例。
go run ./cmd/example -migrate -session demo
# 重新启动，从 MySQL 恢复同一会话。
go run ./cmd/example -session demo
# 不调用 AI，仍使用真正的 MySQL 存储。
go run ./cmd/example -offline -session offline-demo
```

环境变量从进程读取，不自动加载 .env 文件。`.env.example` 只给出参数模板，不包含密钥。
其他百炼地域/业务空间配置 DASHSCOPE_BASE_URL。密钥必须匹配服务地域。
示例在新会话中写入 4 个完整轮次，以原文条数上限 6 触发旧历史摘要，展示最终 Context。
示例只准备上下文，不调用 Agent 回答新问题，也不会把尚未回答的新问题持久化。

## 新接口

- `ModelContext`：Model、Messages、Tools、DeferredTools，表示某一次模型调用的输入视图。
- `PrepareRequest`：会话 ID、本次 Prompts、当前 User 消息、工具定义、模型标识。
- `PrepareResult`：最终 Context、TokenUsage、历史 ID、摘要、压缩统计。
- `TokenCounter.Count(ctx, ModelContext)`：计数范围包括消息、工具参数/结果和工具定义。
- `BudgetConfig`：ContextWindow、MaxOutputTokens、ReservedTokens、CompressionThreshold、TargetRatio。
- `Record`：ID、TurnID、Seq、Message。Seq 由 MySQL 在写入时分配。
- `HistoryQuery`：AfterSeq 不包含、ThroughSeq 包含；按 Seq 升序，Limit 从范围起点取。
- `Summary`：Text、CoveredThroughID、CoveredThroughSeq、Revision。
- `SummaryStore.SaveSummary(..., expectedRevision)`：条件保存；版本或覆盖范围冲突返回 ErrConflict。
- `SummarizeRequest`：旧摘要、新记录、摘要模型输入预算、输出上限、最终摘要包装消息预算分别指定。

```go
manager, err := cm.New(cm.Config{
    Budget: cm.BudgetConfig{
        ContextWindow: 128000, MaxOutputTokens: 8000, ReservedTokens: 2000,
        CompressionThreshold: 0.85, TargetRatio: 0.70,
    },
    AutoSummary: true, RecentTurns: 3,
    SummaryMaxTokens: 1000, SummaryInputTokens: 16000, SummaryOutputTokens: 1000,
}, mysqlStore, mysqlStore, qwenSummarizer, counter)

prepared, err := manager.Prepare(ctx, cm.PrepareRequest{
    SessionID: sessionID, Model: modelName,
    Prompts: []*schema.Message{schema.SystemMessage(systemPrompt)},
    Tools: toolInfos,
    Current: schema.UserMessage(userInput),
})
// 检查 err 后，使用 prepared.Context.Messages 和对应的工具定义。
```

预算规则：InputBudget = ContextWindow - MaxOutputTokens - ReservedTokens。
超过 InputBudget × CompressionThreshold 时触发压缩，争取压到 InputBudget × TargetRatio。
目标比例是软目标：若保留必要内容能满足硬预算，但无法达到目标，仍返回可用输入。
Runtime 的输出上限需要配置成相同的 MaxOutputTokens，Manager 不代替模型客户端配置输出长度。

## Prepare：跨轮次准备

1. 读取已有摘要和最后消息 Seq，固定本次历史范围。
2. 读取该范围内全部未覆盖消息，校验顺序和完整轮次。
3. 构造包含 Prompts、摘要、原文、当前输入、Tools 的 Context 并统计 Token。
4. 超过水位或 MaxRawMessages 时，优先保留最近 3 轮原文；必要时减少到 2 轮、1 轮。
5. 旧历史合并进累计摘要，最终预算校验通过后按 Revision 条件保存。

原始历史从不因摘要而删除。当前 User 消息不属于已完成历史，Prepare 不会保存它。
模型调用期间不持有数据库锁；并发实例更新冲突时返回 ErrConflict，由调用方重新读取并重试。
不采用全局 Mutex 把不同会话的摘要请求串行化。

## Compact：每次 LLM 调用前的临时压缩

`Compact(ctx, CompactRequest{Input: ..., ActiveTurnStart: ...})` 接收 Runtime 现有视图，
不重新加载历史，不保存会话摘要游标，也不执行工具。
ActiveTurnStart 指向本轮 User 在 Messages 中的下标，本轮整体不能被历史摘要移除。

- 首先检查全部消息与工具定义的预算。
- 触发后，缩短过长的 Tool Result.Content，保留 Role 和 ToolCallID；原始传入对象不被修改。
- 如果仍需缩减，将更早的历史前缀做临时摘要，逐步减少保留的近期原文。
- 系统/开发者提示词和当前 User 原文始终保留；未完成的工具调用组返回错误。
- 当前工具结果是允许缩短的，但工具调用/结果的配对结构不会拆散。

目前只缩短纯文本 Content，不自动压缩多模态内容，也不外置原始工具结果。
调用方应先保存完整工具执行记录。截短提示不会自动授予模型读取原始数据的能力。
工具清理/外置/去重没有在这一版扩展；不按“同工具名同参数”擅自删除调用记录。

## 接入 Eino

```go
mw, err := cm.NewMiddleware(manager, modelName)
// 检查 err 后，将 mw 加入 ChatModelAgentConfig.Handlers。
// Agent 仍需配置真实的工具实现，且工具定义与 Prepare 时使用的定义一致。
agent, err := adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{
    Name: "assistant", Description: "业务助手", Model: chatModel,
    Handlers: []adk.ChatModelAgentMiddleware{mw},
    // ToolsConfig: 配置你的实际工具。
})
runner := adk.NewRunner(ctx, adk.RunnerConfig{Agent: agent})
events := runner.Run(ctx, prepared.Context.Messages)
```

中间件通过 BeforeModelRewriteState 处理当前消息、ToolInfos、DeferredToolInfos，
使用最后一个 User 作为活跃轮次起点；这里不应在当前问题之后插入其他业务 User 提示。
如果 Runtime 有额外 User 消息或其他特殊结构，可直接调用 Compact 并显式指定 ActiveTurnStart。
它统计的是此钩子可见的最终视图，后续 Middleware 若继续增加消息/工具，应调整顺序或重新计数。
不要再配置另一套重复加载同一历史的 Runner SessionStore，也不要叠加另一套历史摘要器。

`Compact` 的结果在 Runtime 中临时使用；持久化应使用业务代码收集的原始完整轮次记录，
不要把已经压缩的 prepared.Context.Messages 或 state 消息列表当作“原始完整历史”写回数据库。
本轮完成后调用 `store.AppendTurn(ctx, sessionID, turnID, records)`，包含原始 User、全部调用/结果、最终 Assistant。
失败/取消轮次暂不写入这套“已完成历史”表，应由业务执行日志单独记录。

## MySQL 存储

`schema.sql` 可独立执行，`Migrate` 仅创建缺失表，不删除数据，不自动创建数据库。

| 表 | 用途 |
| --- | --- |
| cm_sessions | 会话内最后 Seq，串行化同一会话的历史追加/摘要提交 |
| cm_turns | 已完成轮次边界与 TurnID |
| cm_messages | 原始 schema.Message JSON，包含 ToolCalls/Tool Results |
| cm_summaries | 最新累计摘要及覆盖位置、Revision |

AppendTurn 在同一事务中保存轮次和所有消息，并推进 Seq。重复 TurnID/MessageID 返回 ErrConflict。
SaveSummary 校验 expectedRevision、单调推进的覆盖 Seq、真实消息 ID 和已完成轮次末尾。
不同会话独立加行锁；旧摘要不能覆盖新摘要。没有生产用内存存储实现。

## TokenCounter、摘要模型与限制

默认 ApproxTokenCounter 对序列化的消息和工具定义估算，Estimated=true，不是千问精确 Tokenizer。
真实计数可通过接口替换；最终预算保证相对于所注入的计数器。开发者提示角色需要匹配具体服务的兼容能力。

千问摘要在请求前检查摘要输入预算。输入过大直接返回 ErrBudgetExceeded，**没有分批摘要**。
生成输出上限与最终放入 Context 的摘要预算分开；空输出、被截断输出、工具调用式输出不会被保存。
摘要超预算最多重写一次。一次准备可能尝试不同的原文保留范围，会产生多次模型调用。

## 验证

```powershell
go test ./... -v
go vet ./...
go build ./...
# 可选：在专用测试库验证真正的 MySQL 事务和跨连接恢复。
$env:MYSQL_TEST_DSN = 'user:password@tcp(127.0.0.1:3306)/context_manager_test?charset=utf8mb4'
go test ./... -run TestMySQLIntegration -v
```

单元测试使用测试专用 fixture 和 SQL mock 验证预算、工具完整性、事务、回滚和版本冲突；
千问测试使用本地 HTTP 服务，不消耗真实 API 额度。
真实 MySQL 集成测试未配置 MYSQL_TEST_DSN 时跳过；配置后会创建 cm_* 表，只清理本测试的唯一会话记录。
这一轮按要求仅交付代码和建表脚本，尚未实连你的 MySQL 或真实千问服务。
