# Agent Lab

用家庭教育助手演示 Eino Agent 的工具调用和上下文管理。Go 模块为 `github.com/wallevex/playground/go/agent-lab`，以下命令都从 `go/agent-lab` 目录运行，需要 Go 1.25+。

| 入口 | 用途 | 依赖 |
| --- | --- | --- |
| [cmd/demo](cmd/demo/main.go) | 浏览器多轮聊天、切换会话、查看上下文和工具结果 | 与终端共用 MySQL、模型和工具 |
| [离线回放](cmd/demo/web/replay.html) | 回放 12 轮家长咨询，观察工具调用和上下文压缩 | 仅需浏览器，可离线演示 |
| [cmd/cli](cmd/cli/main.go) | 终端多轮聊天、查看会话和续聊 | MySQL、百炼 API Key、本地分词文件，联网搜索另需 IQS API Key |
| [examples/tools](examples/tool/main.go) | 直接调用一个 Eino 工具 | 报告可离线查询，联网搜索需要 IQS API Key |
| [examples/prepare](examples/prepare/main.go) | 加载多轮历史，观察摘要和上下文预算 | MySQL、百炼 API Key、本地分词文件 |

## 浏览器多轮对话

在 `agent-lab` 目录准备 `models/tokenizer.json` 和 MySQL 数据库。设置环境变量 `MYSQL_DSN`、`DASHSCOPE_API_KEY`，联网搜索另需 `IQS_API_KEY`。Web 服务也会从当前目录的 `.env.local` 读取这三项，每行一个 `KEY=VALUE`，已有环境变量优先。密钥只在服务端使用。

```powershell
go run ./cmd/demo
```

打开 [本机聊天页](http://127.0.0.1:8088/)。左侧可按标题或 ID 搜索并继续终端里的对话。点击「新对话」分配新 ID，首轮成功后才会写入历史并生成标题。刷新页面会恢复地址栏里的会话，草稿仅在当前页面内保留。请避免多个客户端同时向同一会话发送问题。

右侧显示轮末上下文估算、累计摘要和工具调用。轮末估算包含刚写入的回复，可能超过 100%，下一轮发给模型前会先检查预算。模型返回用量时，面板另列最后一次生成最终回复的实际输入和输出。点击工具可查看参数和返回结果。输入 `/status` 可刷新状态。

主模型输入预算和单次输出上限默认各为 4,096 tokens，分别用 `-input` 和 `-output` 调整。增大输出上限不会减少输入预算。主回复因长度截断，或仅写到分隔线、未闭合的中文引语时，程序会丢弃草稿，保留已有工具结果并要求模型精简重写。每轮与其他回复校验共用一次重试机会。

网页版和终端通过 [ModelHistory](chat/history.go) 读取尚未摘要的历史。对于明确截断、只有查询进度或格式明显未完成的旧回复，主模型和摘要模型只会看到省略标记。原始记录、用户问题、工具调用及结果保持不变。该检查不能识别所有语义缺失，也不会重写已有摘要。

可用 `-port 8081` 更换端口，`-auto-title=false` 关闭模型生成标题，`-migrate=false` 跳过建表。服务只监听本机，未做用户隔离，能访问本机端口的人能看到所配置数据库内的全部会话。

会话右侧的垃圾桶按钮可删除单个会话。核对标题和 ID 后点击「永久删除」，会在同一事务内清除该会话的标题、轮次、消息（含工具调用及结果）、摘要和会话记录。网页版和终端共享这些数据，删除无法撤销。尚未发送过的草稿只在本页清除。

## 离线回放

在网页左下角点击「离线回放」，或直接打开 [cmd/demo/web/replay.html](cmd/demo/web/replay.html)。可以单独复制这个 HTML 文件到演示电脑。按左右方向键切换轮次，空格播放或暂停。点击趋势图上的节点也可以定位到对应轮次。

1. **第 1 轮**　展开学习报告工具，查看调用参数和返回结果。点击「查看模型输入」切换工具调用前后的两次请求。
2. **第 4 轮**　点击「对比」查看 `Prepare` 如何将前三轮合并为持久摘要，输入从 898 降至 584 tokens。
3. **第 7 轮**　报告返回后，`Compact` 将本次输入从 925 降至 686 tokens。点「查看明细」解释为什么轮末仍显示 978 tokens。临时摘要只影响本次调用。
4. **第 11、12 轮**　观察轮末占用超过 100% 后，下一次提问如何触发持久压缩。再到「演示设置」把可用输入空间从 1,024 切到 2,048 tokens，比较两条用量曲线和压缩次数。

回放使用固定的离线快照。问题、回答与摘要预先编写，学习报告来自本地 Mock，输入用量由项目的上下文管理器和千问分词器估算。修改 Go 代码或数据后，回放不会自动更新。自由提问请使用本机聊天页或终端。

## 终端多轮对话

在 `agent-lab` 目录下运行。先准备 MySQL 数据库和 `models/tokenizer.json`，分词文件下载方式见下方的 Context Manager 多轮示例。程序从环境变量读取密钥，不会自动加载 `.env.local`。

```powershell
$env:MYSQL_DSN = 'user:password@tcp(127.0.0.1:3306)/context_manager?charset=utf8mb4'
$env:DASHSCOPE_API_KEY = '你的百炼 API Key'
go run ./cmd/cli                       # 自动分配新 ID
go run ./cmd/cli -list                 # 只需 MySQL，按最近对话时间列出 ID 和标题
go run ./cmd/cli -session duoduo       # 已有 ID 续聊，未使用的 ID 新建会话
go run ./cmd/cli -auto-title=false     # 直接用首问片段作标题
```

每行发送一条消息，输入 `/exit` 或 `/quit` 退出。试试用 `-session duoduo` 提问“帮我查朵朵的期中成绩”，退出后用相同 ID 启动，再问“她哪一科最需要帮助？”。恢复时屏幕只回显最近 12 条记录里的用户问题和最终回答。模型可见的历史由 `Prepare` 根据预算和累计摘要决定。一次只在一个终端操作同一会话。

在对话中输入 `/status` 可查看当前会话 ID 和上下文用量。以下为示例输出。

```text
Status
  Session/Chat:  duoduo
  Context:       已用 75.0%（768 / 1,024 tokens，估算）
                 [████████████████████████████│██░░░░│░░░░░░]▌
                                        目标 70%    85% 触发
```

`Context` 以扣除输出预留和安全余量后的可用输入空间为 100%。实心格表示已用空间，两条竖线分别标出压缩目标和触发线，随配置变化。超过上限时进度条显示满格，百分比和超出量按实际估算值显示。

用量由本地分词器按系统提示词、工具定义、已保存的摘要和摘要之后的原文重新估算，包含刚完成的回复。查询不会调用模型、触发压缩或写入历史。下次提问时再按配置处理压缩。

终端演示默认使用 1,024 tokens 的输入预算，输入达到 871 tokens 时会检查是否需要压缩，摘要消息最多占 128 tokens。较长的联网搜索结果可能单独撑满预算，演示压缩时建议先用学习报告和简短追问。

每次提问都会运行 [Prepare、Eino Agent 和 Compact 中间件](chat/service.go)。完整回复生成后，应用将用户消息、工具调用、工具返回及最终回答作为一轮追加到 MySQL。空会话和失败的轮次不会写入历史。预算与超时设置见 [config.go](cmd/cli/config.go)。

新会话第一次成功回复后，程序会先显示回答，再额外调用一次千问，根据首问和最终回答生成最多 16 个字的[标题](chat/title.go)。标题请求不附带工具定义或工具原始结果。生成超时、失败或关闭自动标题时，使用最多 20 个字符的首问片段，可能包含原文中的姓名等信息。后续对话只刷新活跃时间。

默认创建缺失的 `cm_*` 表和应用层的 [chat_sessions](chat/sessions.go) 表。标题和活跃时间单独存放，不参与模型输入和摘要。已有的 `cm_*` 历史无需改表，列表会用首问片段显示旧会话。表都已就绪时可用 `-migrate=false` 禁用建表。

## 直接调用工具

```powershell
go run ./examples/tools report 朵朵
go run ./examples/tools report 朵朵 第9周
$env:IQS_API_KEY = '你的阿里云 IQS API Key'
go run ./examples/tools search "教育部 最新 义务教育 政策"
```

- [get_learning_report](tools/report/report.go) 接收必填的 `name` 和可选的 `period`。省略报告期时返回该学生的全部记录。可在 [students.json](tools/report/students.json) 编辑朵朵、小明、乐乐、琪琪的虚构数据，文件由 Go 嵌入程序。
- [web_search](tools/search/iqs.go) 通过[阿里云 IQS 统一搜索接口](https://help.aliyun.com/zh/document_detail/2883041.html)查询公开信息。使用 `CNLiteBasic` 引擎，返回最多 5 条标题、链接和网页摘要，超时为 10 秒。离线可用 `go test ./tools/search -v` 验证搜索请求与解析。

首次使用搜索时，按[阿里云 IQS 快速入门](https://help.aliyun.com/zh/document_detail/2880197.html)开通服务，在 [IQS 控制台](https://ipaas.console.aliyun.com/api-key)创建独立密钥并设置环境变量 `IQS_API_KEY`。百炼模型使用的 `DASHSCOPE_API_KEY` 不能代替此密钥。命令行程序不会自动读取 `.env.local`。

## 由 Agent 选择工具

启动网页版或终端后，可以试试以下问题。

- 朵朵第 10 周的应用题比第 9 周进步了吗？
- 查一下教育部最近发布的中小学科学教育政策，附上来源。
- 孩子一写作业就让我走开，我该怎么回应？

[agent](agent/agent.go) 注册两个工具，网页版的模型和输入预算配置在 [cmd/demo/main.go](cmd/demo/main.go)。可用 `go test ./agent -v` 在本地模拟模型请求，验证工具注册与报告回传。

请使用虚构数据。提问及工具结果会发送给百炼，搜索关键词会发送给阿里云 IQS。示例会拦截已知学生姓名和部分分数、联系方式写法，无法识别全部个人信息。

## Context Manager 多轮示例

[contextmanager](contextmanager) 管理原始消息、工具调用和累计摘要。参见[上下文管理设计](docs/context-manager-design.md)。运行此示例需已创建的 MySQL 8.x 数据库。

```powershell
cd D:\huhaolong\codes\playground\go\agent-lab
$env:MYSQL_DSN = 'user:password@tcp(127.0.0.1:3306)/context_manager?charset=utf8mb4'
$env:DASHSCOPE_API_KEY = '你的百炼 API Key'
# 新检出项目时，先下载一次分词文件。已有该文件可跳过。
if (!(Test-Path 'models/tokenizer.json')) {
    New-Item -ItemType Directory -Force models | Out-Null
    curl.exe -fL 'https://modelscope.cn/models/Qwen/Qwen3.8-Flash-Next/resolve/master/tokenizer.json' -o models/tokenizer.json
}
# 首次运行时创建缺失的表，在空会话中写入家长咨询示例。
go run ./examples/prepare -migrate -session duoduo
# 重新启动，从 MySQL 恢复同一会话。
go run ./examples/prepare -session duoduo
# 仅验证示例对话、报告工具和预算，不需要数据库或百炼密钥。
go test ./examples/prepare -run TestParentConversation -v
```

运行示例需要设置 `MYSQL_DSN` 和 `DASHSCOPE_API_KEY`。程序不会自动加载 .env 文件。
模型名称、分词文件路径、百炼地址、超时、压缩预算和示例输入集中在 [examples/prepare/config.go](examples/prepare/config.go)。
请从模块根目录运行。切换百炼地域时，修改 `dashScopeBaseURL` 并使用对应地域的密钥。默认会创建缺失的表，可用 `-migrate=false` 关闭。
### 示例场景：朵朵妈妈准备开家长会

[conversation.go](examples/prepare/conversation.go) 中的 12 轮对话从四年级期中成绩聊到应用题、陪写作业时的冲突和两周的练习反馈。
家长和助手的台词预先写好。第 1、7、11 轮按脚本执行本地 Eino 工具 `get_learning_report`，分别查询期中、第 9 周和第 10 周的虚构报告。每次调用与结果都会随本轮消息一起保存。

空会话首次运行会打印原始对话和工具返回，再展示 `Prepare` 为家长会问题组装的模型输入。已有会话直接恢复历史。想查看新示例时，可省略 `-session` 自动创建新会话。
默认输入预算为 1536 tokens，超过 85% 时触发压缩，目标为 70%。程序用千问生成历史摘要，不调用 Agent 回答最后的问题，也不保存未回答的问题。

## 核心接口

| 接口 | 功能 |
| --- | --- |
| Store | LoadHistory 读取摘要与未覆盖的完整历史，AppendTurn 追加完整轮次，SaveSummary 按版本更新摘要 |
| Summarizer | Summarize 将 Previous 和 Messages 合并为一份摘要 |
| TokenCounter | Count 统计整个 ModelContext 中消息和工具定义的用量 |

[`Prepare`](contextmanager/prepare.go) 为新一轮构造输入，[`Compact`](contextmanager/compact.go) 在运行中按需改写消息。
请求和结果类型见 [context.go](contextmanager/context.go)，配置与预算见 [config.go](contextmanager/config.go)。
[`New`](contextmanager/contextmanager.go) 接收 [Store](contextmanager/store.go)、[Summarizer](contextmanager/summarizer.go) 和 [TokenCounter](contextmanager/tokencounter.go) 三个依赖。
业务层负责创建具体实现和 Eino 模型，根包负责准备上下文、压缩和预算控制。

| 接口 | 实现包（相对于模块根目录） | 用法 |
| --- | --- | --- |
| Store | [stores/mysql](contextmanager/stores/mysql) | `mysql.Open(ctx, dsn)` 或 `mysql.New(db)` |
| Summarizer | [summarizers/llm](contextmanager/summarizers/llm) | `llm.New(chatModel, counter, llm.Config{Model: modelName, MaxInputTokens: 16000, MaxOutputTokens: 1024})` |
| Summarizer | [summarizers/extractive](contextmanager/summarizers/extractive) | `extractive.Summarizer{Counter: counter, Model: modelName}`，用于离线演示 |
| TokenCounter | [counters/qwen](contextmanager/counters/qwen) | `qwen.New(path)` |
| TokenCounter | [counters/approx](contextmanager/counters/approx) | `approx.Counter{}` |

下面以已创建的 Eino `chatModel` 和千问 Flash 计数器为例。完整代码见 [examples/prepare](examples/prepare/main.go) 和 [千问模型初始化函数](models/qwen.go)。

```go
import (
    cm "github.com/wallevex/playground/go/agent-lab/contextmanager"
    "github.com/wallevex/playground/go/agent-lab/contextmanager/counters/qwen"
    "github.com/wallevex/playground/go/agent-lab/contextmanager/stores/mysql"
    "github.com/wallevex/playground/go/agent-lab/contextmanager/summarizers/llm"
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
    Model: modelName, MaxInputTokens: 16000, MaxOutputTokens: 1024,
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
- 超过触发线时优先精简已消费的工具结果。JSON 按结构生成预览，普通文本按字符截短。
- 如果仍超触发水位且提供了摘要器，将已有摘要和更早的历史前缀做一次临时摘要。
- 系统/开发者提示词和当前 User 原文始终保留；未完成的工具调用组返回错误。
- 若仍超硬上限，先移除历史摘要，再精简最新工具结果。还放不下时，按从旧到新的顺序将工具内容替换为 `{"result_ref":"...","omitted":true}`，保留 ToolCallID。每次替换都重新计数，仅采用节省 Token 的结果。

首次改写时，`CompactResult.ToolOriginals` 按引用返回原文，调用方可通过 `OnCompact` 取得。Demo 和 CLI 在本轮成功后将原始事件写入 `cm_messages`，无需新增表。Demo 的「查看结果」显示引用及原文。模型暂时不能通过引用回读原文。如果只保留引用依然超限，返回 `ErrBudgetExceeded`。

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

[stores/mysql/schema.sql](contextmanager/stores/mysql/schema.sql) 可独立执行，`Migrate` 仅创建缺失表，不删除数据，不自动创建数据库。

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

示例默认使用 `qwen3.8-flash`。示例只加载一次 [qwen.Counter](contextmanager/counters/qwen/qwen.go)，
由 Manager 和摘要器共享。本地分词无需网络、API Key、Python 或 CGO。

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

- 示例使用 `config.go` 中的 `tokenizerPath`，默认值为 `models/tokenizer.json`。文件已由 Git 忽略，部署时需随服务提供。`QWEN_TOKENIZER_PATH` 仅供 `counters/qwen` 测试覆盖路径。
  测试所用 [tokenizer.json](https://modelscope.cn/models/Qwen/Qwen3.8-Flash-Next/files) 的 SHA-256 为
  `0997f410c57a1f4e53b09e4be8f4a172d90edd9564368fb0847030937229b9f3`。
- 模型名留空时计数器按 Flash 处理，显式传入其他模型名会报错。切换模型时需选用匹配的计数器。
- `MessageTokens` 包含纯文本消息、历史推理内容、工具调用及结果和生成提示。
  `ToolTokens` 包含工具说明、工具名称、描述和参数 Schema。传入的 `Tools` 和 `DeferredTools` 均按完整定义预留，
  若运行时只发送部分工具，应传入实际发送的定义。计数器不统计本地 Extra、响应元数据和调用 ID。
- 按 [Flash-Next 对话模板](https://huggingface.co/Qwen/Qwen3.8-Flash-Next/blob/main/chat_template.jinja)
  的非思考模式估算，暂不接受多段或多模态消息。百炼的模板、内置工具和参数序列化可能有差异，
  因此保留 `Estimated=true`。建议通过 `ReservedTokens` 留出余量，用响应中的 `usage.prompt_tokens` 校验。
- 执行 `go test ./contextmanager/counters/qwen -run TestQwenTokenCounter -v` 可核对参考计数。未指定环境变量且本地缺少分词文件时，依赖真实词表的测试会跳过。

### 摘要预算

Web demo 在 4,096 tokens 的输入窗口中为整条摘要消息预留 512 tokens，CLI 则在 1,024 tokens 中预留 128 tokens。假设摘要标签和消息格式占用 21 tokens，两者的正文目标分别为 491 和 107 tokens。为了给摘要模型留出写完句子的空间，Web demo 的摘要生成上限为 1,024 tokens，CLI 为 512 tokens。首次生成和重试使用相同上限。

1. ContextManager 在主模型可用输入空间内，从 `SummaryMaxTokens` 扣除空摘要消息的开销，得到 `SummarizeRequest.TargetTokens`。离线截取器按这个目标裁剪正文。
2. 在线摘要器通过 `llm.Config.MaxInputTokens` 限制完整指令、旧摘要和新增消息的输入总量，通过 `llm.Config.MaxOutputTokens` 设置 API 输出上限。两项都必须为正数。输入超限时直接返回 `ErrBudgetExceeded`，不调用模型。
3. ContextManager 按主模型格式包装摘要并计数。若超出预算或模型返回 `finish_reason=length`，就调低正文目标并设置 `Retry=true`，用更精简的指令重试一次。仍超预算时，只对完整生成的候选摘要逐句裁剪、重新计数。裁短的摘要可能丢失细节，数据库保留原始消息。
4. 如果一句也放不下、摘要请求输入超限，或两次生成都因长度限制中断，`Prepare` 和 `Compact` 会跳过本次摘要，保留能放下的近期完整轮次和当前问题。此时不更新已保存的摘要。手动调用 `UpdateSummary` 时，无法生成可用摘要仍会返回错误。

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
未配置 `MYSQL_TEST_DSN` 时会跳过真实 MySQL 集成测试。配置后会创建缺失的 `cm_*` 和 `chat_sessions` 表，验证旧会话回显、标题保存和跨连接恢复，只清理测试生成的唯一会话记录。
