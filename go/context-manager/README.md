# Context Manager（MySQL 版）

这是一次不兼容的接口升级。生产存储仅使用 MySQL，已移除 MemoryStore。
会话原始消息、工具调用及结果仍通过 Eino schema.Message 完整保存；生成上下文时才构造临时视图。

## 快速开始

需要 Go 1.25+，以及一个已创建的 MySQL 8.x 数据库（建议独立数据库）。

```powershell
cd D:\huhaolong\codes\playground\go\context-manager
$env:MYSQL_DSN = 'user:password@tcp(127.0.0.1:3306)/context_manager?charset=utf8mb4'
$env:DASHSCOPE_API_KEY = '你的百炼 API Key'
$env:QWEN_MODEL = 'qwen3.8-flash'
# 新检出项目时，先下载一次分词文件。已有该文件可跳过。
if (!(Test-Path 'models/tokenizer.json')) {
    New-Item -ItemType Directory -Force models | Out-Null
    curl.exe -fL 'https://modelscope.cn/models/Qwen/Qwen3.8-Flash-Next/resolve/master/tokenizer.json' -o models/tokenizer.json
}
# 首次：在 DSN 指定的数据库中创建缺失的 cm_* 表，并运行示例。
go run ./cmd/example -migrate -session demo
# 重新启动，从 MySQL 恢复同一会话。
go run ./cmd/example -session demo
# 不调用 AI，仍使用真正的 MySQL 存储。
go run ./cmd/example -offline -session offline-demo
```

环境变量从进程读取，不自动加载 .env 文件。`.env.example` 只给出参数模板，不包含密钥。
其他百炼地域/业务空间配置 DASHSCOPE_BASE_URL。密钥必须匹配服务地域。
示例在新会话中写入 12 个完整轮次。输入预算为 640 tokens，超过默认水位 544 tokens 时触发压缩，目标为 448 tokens。
示例只准备上下文，不调用 Agent 回答新问题，也不会把尚未回答的新问题持久化。

## 核心接口

| 接口 | 功能 |
| --- | --- |
| Store | LoadHistory 读取摘要与未覆盖的完整历史，AppendTurn 追加完整轮次，SaveSummary 按版本更新摘要 |
| Summarizer | Summarize 将 Previous 和 Messages 合并为一份摘要 |
| TokenCounter | Count 统计整个 ModelContext 中消息和工具定义的用量 |

[`Prepare`](prepare.go) 为新一轮构造输入，[`Compact`](compact.go) 在运行中按需改写消息。
请求和结果类型见 [context.go](context.go)，配置与预算见 [config.go](config.go)。
[`New`](contextmanager.go) 接收 [Store](store.go)、[Summarizer](summarizer.go) 和 [TokenCounter](tokencounter.go) 三个依赖。
业务层负责创建具体实现和 Eino 模型，根包负责准备上下文、压缩和预算控制。

| 接口 | 实现包（相对于模块根目录） | 用法 |
| --- | --- | --- |
| Store | [stores/mysql](stores/mysql) | `mysql.Open(ctx, dsn)` 或 `mysql.New(db)` |
| Summarizer | [summarizers/llm](summarizers/llm) | `llm.New(chatModel, counter, llm.Config{Model: modelName, MaxInputTokens: 16000})` |
| Summarizer | [summarizers/extractive](summarizers/extractive) | `extractive.Summarizer{Counter: counter, Model: modelName}`，用于离线演示 |
| TokenCounter | [counters/qwen](counters/qwen) | `qwen.New(path)` |
| TokenCounter | [counters/approx](counters/approx) | `approx.Counter{}` |

下面以已创建的 Eino `chatModel` 和千问 Flash 计数器为例。完整代码见 [cmd/example](cmd/example/main.go)，百炼连接参数在 [示例的模型初始化函数](cmd/example/qwen.go) 中设置。

```go
import (
    cm "github.com/wallevex/playground/go/context-manager"
    "github.com/wallevex/playground/go/context-manager/counters/qwen"
    "github.com/wallevex/playground/go/context-manager/stores/mysql"
    "github.com/wallevex/playground/go/context-manager/summarizers/llm"
    "github.com/cloudwego/eino/schema"
)
```

```go
store, err := mysql.Open(ctx, dsn)
if err != nil { return err }
defer store.Close()

modelName := qwen.FlashModel
counter, err := qwen.New("models/tokenizer.json")
if err != nil { return err }
summarizer, err := llm.New(chatModel, counter, llm.Config{
    Model: modelName, MaxInputTokens: 16000,
})
if err != nil { return err }

manager, err := cm.New(cm.Config{
    Budget: cm.BudgetConfig{
        ContextWindow: 128000, MaxOutputTokens: 8000, ReservedTokens: 2000,
        CompressionThreshold: 0.85, TargetRatio: 0.70,
    },
    AutoSummary: true,
    SummaryMaxTokens: 1000,
}, store, summarizer, counter)
if err != nil { return err }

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
4. 仅当输入 Token 超过水位时，按目标预算保留尽可能多的连续近期完整轮次。开启 `AutoSummary` 时，选取原文前先为新摘要预留 `SummaryMaxTokens`。
5. 开启 `AutoSummary` 时，将移出的历史合并进累计摘要，节省了空间且通过预算校验后按 Revision 条件保存。关闭时仅裁剪本次输入中的旧原文，保留已有摘要。

原始历史从不因摘要而删除。当前 User 消息不属于已完成历史，Prepare 不会保存它。
生成摘要期间不持有数据库锁。同一会话的两个请求可能基于同一版本生成摘要，先提交的请求成功后，后提交的请求会收到 `ErrConflict`。
遇到摘要版本冲突时，调用方需重新执行 `Prepare` 或 `UpdateSummary`，让管理器读取最新历史并判断是否还要生成摘要。
不采用全局 Mutex 把不同会话的摘要请求串行化。

## Compact：每次 LLM 调用前的临时压缩

`Compact(ctx, CompactRequest{Input: ..., ActiveTurnStart: ...})` 接收 Runtime 现有视图，
不重新加载历史，不保存会话摘要游标，也不执行工具。
ActiveTurnStart 指向本轮 User 在 Messages 中的下标，本轮整体不能被历史摘要移除。

- 首先检查全部消息与工具定义的预算。
- 先缩短已经消费的长工具文本。合法 JSON 由工具自己筛选字段，通用逻辑不切断 JSON。
- 如果仍超触发水位且提供了摘要器，将已有摘要和更早的历史前缀做一次临时摘要。
- 系统/开发者提示词和当前 User 原文始终保留；未完成的工具调用组返回错误。
- 仅在仍超硬上限时截短最新一组工具文本，保留 ToolCallID。输入仍超限则返回 ErrBudgetExceeded。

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

中间件仅在 `CompactResult.Changed()` 为真时将 Messages 交回 Eino。可在注册前设置
`mw.OnCompact = func(ctx context.Context, result cm.CompactResult) error { ... }`，
由业务层关联执行标识并保存压缩事件。回调报错会终止本次调用。结果按只读使用，未改动的消息可能与输入共享。
默认没有回调，当前示例不保存压缩事件，也没有接入执行检查点或断线续传。

## 保存完整轮次

业务层与 ContextManager 共享同一个 `cm.Store`。业务层在本轮成功结束后调用
`store.AppendTurn(ctx, sessionID, turnID, records)`。Prepare 和 Middleware 不会自动追加原始消息。
`records` 只包含本轮的原始 User、全部工具调用和结果、最终 Assistant。每条消息填写 `ID` 和 `Message`，
由存储层统一设置 `TurnID` 并分配连续的 `Seq`。请勿把压缩后的模型输入作为原始记录写回。
失败/取消轮次暂不写入这套“已完成历史”表，应由业务执行日志单独记录。

## MySQL 存储

[stores/mysql/schema.sql](stores/mysql/schema.sql) 可独立执行，`Migrate` 仅创建缺失表，不删除数据，不自动创建数据库。

| 表 | 用途 |
| --- | --- |
| cm_sessions | 会话内最后 Seq，串行化同一会话的历史追加/摘要提交 |
| cm_turns | 已完成轮次边界与 TurnID |
| cm_messages | 原始 schema.Message JSON，包含 ToolCalls/Tool Results |
| cm_summaries | 最新累计摘要及覆盖位置、Revision |

AppendTurn 在同一事务中保存轮次和所有消息，并推进 Seq。重复 TurnID/MessageID 返回 ErrConflict。
`SaveSummary(ctx, sessionID, next)` 在事务中校验当前版本是否等于 `next.Revision - 1`。首次写入的版本为 1。
存储层还会检查覆盖 Seq 是否向前推进、消息 ID 是否匹配，以及该消息是否位于完整轮次的末尾。
不同会话独立加行锁；旧摘要不能覆盖新摘要。没有生产用内存存储实现。

## TokenCounter、摘要模型与限制

示例默认使用 `qwen3.8-flash`。示例只加载一次 [qwen.Counter](counters/qwen/qwen.go)，
由 Manager 和摘要器共享。本地分词无需网络、API Key、Python 或 CGO，离线示例也使用同一分词文件。

```go
counter, err := qwen.New("models/tokenizer.json")
if err != nil {
    return err
}
usage, err := counter.Count(ctx, cm.ModelContext{
    Model: qwen.FlashModel,
    Messages: []*schema.Message{schema.UserMessage("你好，世界！")},
})
if err != nil {
    return err
}
fmt.Println(usage.TotalTokens) // 16，含角色、结束标记和生成提示
```

- `QWEN_TOKENIZER_PATH` 可覆盖示例和测试的分词文件路径。文件已由 Git 忽略，部署时需随服务提供。
  测试所用 [tokenizer.json](https://modelscope.cn/models/Qwen/Qwen3.8-Flash-Next/files) 的 SHA-256 为
  `0997f410c57a1f4e53b09e4be8f4a172d90edd9564368fb0847030937229b9f3`。
- 模型名留空时计数器按 Flash 处理，显式传入其他模型名会报错。示例若指定其他模型，会改用 `approx.Counter` 并输出提示。
- `MessageTokens` 包含纯文本消息、历史推理内容、工具调用及结果和生成提示。
  `ToolTokens` 包含工具说明、工具名称、描述和参数 Schema。传入的 `Tools` 和 `DeferredTools` 均按完整定义预留，
  若运行时只发送部分工具，应传入实际发送的定义。计数器不统计本地 Extra、响应元数据和调用 ID。
- 按 [Flash-Next 对话模板](https://huggingface.co/Qwen/Qwen3.8-Flash-Next/blob/main/chat_template.jinja)
  的非思考模式估算，暂不接受多段或多模态消息。百炼的模板、内置工具和参数序列化可能有差异，
  因此保留 `Estimated=true`。建议通过 `ReservedTokens` 留出余量，用响应中的 `usage.prompt_tokens` 校验。
- 执行 `go test ./counters/qwen -run TestQwenTokenCounter -v` 可核对参考计数。未指定环境变量且本地缺少分词文件时，依赖真实词表的测试会跳过。

### 摘要预算

`SummarizeRequest` 只传旧摘要 `Previous`、本次新增消息 `Messages` 和正文上限 `MaxOutputTokens`。

1. ContextManager 用主模型的计数器估算空摘要消息的开销，从 `SummaryMaxTokens` 中扣除后得到正文上限。总预算不超过主模型可用输入空间，空间不足时直接返回 `ErrBudgetExceeded`。
2. `llm.New` 接收摘要模型的计数器和 `llm.Config`。其中 `Model` 用于计数，`MaxInputTokens` 必须为正数，设置时需为生成留出空间。摘要器对完整指令、旧摘要和序列化消息计数，输入超限时直接返回 `ErrBudgetExceeded`，不调用模型，也不分批。
3. 摘要器只返回正文。ContextManager 按主模型格式包装后再次计数。若超限，保留原始资料并收紧正文上限，最多重试一次。仍然超限、输出为空或模型返回截断结果时都不会保存摘要。

例如，整条摘要消息预算为 1000 tokens，空摘要消息占用 30 tokens，则首次请求的正文上限为 970 tokens。主模型和摘要模型可以分别使用自己的计数器。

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
