# Context管理器设计

## 本文要点

### Token 压缩时序图

**每轮开始时，Prepare 组装初始上下文**

每次收到新问题，业务层都会调用 `Prepare`。本例开启了 `AutoSummary`，当输入用量超过预算的 85% 时，管理器以预算的 70% 为目标保留近期完整轮次，将更早的对话合并到累计摘要中。

```mermaid
sequenceDiagram
    participant A as 业务层
    participant M as ContextManager
    participant C as TokenCounter
    participant S as Summarizer
    participant D as Store

    A->>M: Prepare
    M->>C: 统计提示词、工具定义和当前问题
    break 固定输入已超出预算
        M-->>A: ErrBudgetExceeded
    end
    M->>D: LoadHistory
    D-->>M: 累计摘要和未覆盖的历史原文
    M->>C: 统计完整输入
    opt 用量超过 85% 且有历史原文
        M->>M: 按完整轮次保留近期原文
        M->>S: Summarize 合并旧摘要与移出的轮次
        S-->>M: 新摘要正文
        M->>C: 重新统计组装后的输入
        opt 用量下降且未超出输入预算
            M->>D: SaveSummary 保存累计摘要
        end
    end
    break 组装后仍超出输入预算
        M-->>A: ErrBudgetExceeded
    end
    M-->>A: 返回初始上下文
```

**每次调用模型前，Compact 检查输入预算**

一轮提问可能需要多次调用模型。工具返回后，消息列表里多了工具调用和执行结果，原本能放进预算的输入就可能超限。因此，Eino 中间件会在每次调用模型前执行 `Compact`，只调整本轮运行时的消息。

```mermaid
sequenceDiagram
    participant A as Eino 中间件
    participant M as ContextManager
    participant C as TokenCounter
    participant S as Summarizer

    loop 每次调用模型前，包括工具返回后
        A->>M: Compact
        M->>C: 统计当前输入
        opt 用量超过 85%
            M->>M: 优先精简已消费的工具结果
            M->>C: 重新计数
            opt 仍超过 85% 且有可压缩的历史
                M->>S: Summarize 生成临时摘要
                S-->>M: 返回摘要，不写入 Store
                M->>C: 复核用量
            end
            opt 仍超出输入预算
                M->>M: 移除历史摘要，必要时精简最新工具结果
                M->>C: 每次改写后复核用量
            end
            opt 预览仍放不下
                M->>M: 从旧到新将工具结果替换为原文引用
                M->>C: 每次替换后重新计数
            end
        end
        break 仍超出输入预算
            M-->>A: ErrBudgetExceeded，中止本轮
        end
        M-->>A: 返回本次调用的消息
    end

```

本轮成功结束后，业务层调用 `Store.AppendTurn` 保存本轮原始消息。临时摘要、工具预览和引用都不会覆盖原文。

### 代码架构

![ContextManager 代码架构图，展示业务层、Eino 中间件与存储、计数、摘要接口的调用关系](images/context-manager-architecture.svg)

## 什么是Context？

> Context（上下文）是 Agent 为一次 LLM 调用组装并传给模型的输入，包括消息和可用工具的定义。模型据此理解当前任务，生成回复或发起工具调用。

Agent 能访问的信息只有在传给模型时才会进入 Context。例如，工具返回了一份完整日志，Agent 只将报错片段传给模型，那么日志的其余部分就不占用本次调用的输入 Token。

Context 主要包括：

- **System Prompt / Developer Prompt**：Agent 的角色、行为规则和任务约束
- **User Message**：当前用户请求和保留的历史用户消息
- **Assistant Message**：模型在此前调用中生成的回复
- **Summary**：对较早的对话或工具结果压缩后形成的摘要
- **Tool Definitions**：本次调用可用的工具及其参数 Schema
- **Tool Call**：模型在此前调用中发起的工具调用及其参数
- **Tool Result**：工具执行后返回给模型的结果

Tool Call 和 Tool Result是怎么产生的：

<img src="images/tool-call-flowchart.png" alt="image-20261218110239653" style="zoom: 80%;" />

## Context Token计算方式

每个大模型通常会提供Tokenizer文件。以 [Qwen 计数器](../contextmanager/counters/qwen/qwen.go) 为例，`Count` 按模型的聊天模板组装文本，再调用 `c.tokens` 估算输入 Token 数。分词时，每段文本的 Token 数就是 `len(c.tok.Encode(text, false).IDs)`。

**工具调用和工具结果计入消息，工具定义单独计数。** 以下代码省略了消息拼接、参数校验和错误处理。

```go
u := cm.TokenUsage{Estimated: true}
for i, msg := range in.Messages {
    // ... 按消息角色将第 i 条消息及其模板标记写入 b
    u.MessageTokens += c.tokens(b.String())
}
if len(in.Messages) > 0 {
    u.MessageTokens += c.tokens("<|im_start|>assistant\n<think>\n\n</think>\n\n")
}
if len(in.Tools)+len(in.DeferredTools) > 0 {
    u.ToolTokens = 201 // Qwen 工具说明模板的固定开销
    if system {
        u.ToolTokens -= 4 // 复用首条系统消息的起止标记
    }
    for _, group := range [][]*schema.ToolInfo{in.Tools, in.DeferredTools} {
        for _, t := range group {
            line, _ := qwenToolJSON(t)
            u.ToolTokens += c.tokens(line + "\n")
        }
    }
}
u.TotalTokens = u.MessageTokens + u.ToolTokens
```

## Context的保留与压缩策略

### 管理对象和处理粒度

| 对象                     | 处理粒度                           |
| ------------------------ | ---------------------------------- |
| 系统提示词、当前用户问题 | 默认保护原文                       |
| 历史对话                 | 完整对话轮次                       |
| 工具调用历史             | 完整工具调用组                     |
| 工具结果内容             | 字段、文本片段、结果摘要或外部引用 |

### 内容保留与范围选择

在进行压缩之前，需要先明确：**哪些内容优先保留，哪些内容允许处理？**

- **必须保护的内容**：系统规则、当前用户问题。
- **优先保留的内容**：预算允许的近期完整历史轮次、最新工具结果、当前任务仍依赖的信息。
- **优先处理的内容**：较早的历史、冗长且已消费的工具结果、被新结果替代或明确重复的信息。

当然，优先保留的内容的策略可以有多种，例如：

- **Sliding Window**：在 Token 预算内保留尽可能多的连续近期完整轮次。
- ~~**Selective Retention**：根据重要性选择性保留历史消息。（比较复杂不适合实现）~~

### 压缩策略

| 手段                | 含义                           | 适用对象                 |
| ------------------- | ------------------------------ | ------------------------ |
| Summarization       | 用精简摘要替代原文             | 旧对话、冗长工具结果     |
| Clearing / Trimming | 从本次输入中移出内容           | 完整旧轮次、已完成调用组 |
| Truncation          | 按规则缩短内容                 | 过长的工具结果           |
| Externalization     | 保留必要片段和可读取引用       | 大文件、大列表、长日志   |
| Deduplication       | 减少没有额外信息价值的重复内容 | 工具结果、重复证据       |

### 工具结果的三级处理

[Compact](../contextmanager/compact.go) 在模型调用前检查输入预算。[工具结果处理逻辑](../contextmanager/toolresult.go) 只改写消息副本的内容，保留工具调用与结果的对应关系。

| 级别 | 模型看到的内容 |
| --- | --- |
| 原文保留 | 预算充足时保留完整结果。优先保留刚返回的工具结果。 |
| 结构化精简 | JSON 预览标记 `truncated: true`，每个数组最多保留前 2 项，普通字符串最多保留前 160 个字符，HTTP(S) 链接保留完整。纯文本按字符截短。 |
| 外置存储 | 仍超预算时只传 `result_ref` 和 `omitted: true`。原文随成功轮次保存在 `cm_messages`，可在 Demo 的「查看结果」中按引用核对。 |

### 策略执行时机

每轮开始时执行 `Prepare`，每次调用模型前执行 `Compact`。两者按相同的输入预算和阈值判断是否需要压缩。

压缩判断公式如下：
$$
Tokenizer(Context) > InputBudget \times CompressionThreshold
$$
输入预算计算公式如下：
$$
InputBudget = ContextWindow - MaxOutputTokens - ReservedTokens
$$
其中$ContextWindow$是模型上下文限制，$MaxOutputTokens$是预设的最大输出，$ReservedTokens$是安全预留。

举个例子，压缩阈值85%，大模型上下文窗口限制128K，最大输出Token预留8K，安全预留2K。

那么输入预算为：$128-8-2=118K$，压缩阈值为$118K \times 0.85=100.3K$。只要上下文统计的大小超过100.3K，就需要进行压缩了。

### 策略优先级

> Context 压缩优先处理较早、冗余、已消费且可恢复的信息，优先保留当前任务仍依赖的信息。近期原文窗口是软目标；每次处理后重新检查预算，必要时逐步缩小保留范围，始终保证消息结构合法。

## Context持久化结构

Context是传入给LLM的一个临时视图，并不和底层的存储结构一一对应。

一个可行的存储方案如下：

- **Conversation Messages**：保存完整对话历史
- **Tool Calls / Tool Results**：保存工具调用记录及执行结果
- **Context Summary**：保存历史压缩后的摘要
- **Tool Result Summary**：工具结果压缩摘要

## Context组装

每轮开始时，[Prepare](../contextmanager/prepare.go) 按以下顺序组装消息。

**提示词 → 累计摘要（如有）→ 近期完整轮次 → 当前用户问题**

```go
msgs := append([]*schema.Message(nil), req.Prompts...)
if summary != nil {
    msgs = append(msgs, SummaryMessage(summary.Text))
}
for _, r := range records {
    msgs = append(msgs, r.Message)
}
msgs = append(msgs, req.Current)
```

工具定义单独传入，和消息一起计入预算。调用工具后，Agent 将工具调用和结果依次追加到消息列表，供模型下一次调用使用。

## 代码设计

### ContextManager 与模型输入

[ContextManager](../contextmanager/contextmanager.go) 可在多个会话间复用。[ModelContext](../contextmanager/context.go) 表示一次模型调用的输入。

```go
type ContextManager struct {
    cfg        Config       // 上下文预算和压缩配置
    store      Store        // 读写会话历史和累计摘要
    summarizer Summarizer   // 合并旧摘要与新增历史
    counter    TokenCounter // 统计模型输入 Token
}

type ModelContext struct {
    Model         string             // 模型名称
    Messages      []*schema.Message  // 按调用顺序排列的消息，含工具调用和结果
    Tools         []*schema.ToolInfo // 当前可用的工具定义
    DeferredTools []*schema.ToolInfo // 延迟加载的工具定义
}
```

| 方法 | 职责 |
| --- | --- |
| [Prepare(ctx, req)](../contextmanager/prepare.go) | 每轮开始时组装输入，按需更新累计摘要。 |
| [Compact(ctx, req)](../contextmanager/compact.go) | 每次调用模型前检查预算，只压缩运行时消息。 |
| `Status(ctx, sessionID, base)` | 查看已提交会话的用量和预算，不触发压缩。 |
| `UpdateSummary(ctx, sessionID, throughID, modelName)` | 将累计摘要更新至指定轮次的最后一条消息。 |

<details>
<summary>查看 Prepare、Compact 和 Status 的输入输出结构</summary>

```go
type PrepareRequest struct {
    SessionID     string             // 用于加载历史的会话 ID
    Model         string             // 本轮使用的模型
    Prompts       []*schema.Message  // 系统或开发者提示词
    Tools         []*schema.ToolInfo // 可用工具定义
    DeferredTools []*schema.ToolInfo // 延迟加载的工具定义
    Current       *schema.Message    // 尚未写入历史的本轮用户问题
}

type PrepareResult struct {
    Context         ModelContext // 本轮初始输入
    Usage           TokenUsage   // 组装后的 Token 用量
    HistoryIDs      []string     // 保留的历史原文 ID，按时间升序
    Summary         *Summary     // 本次使用的累计摘要，可为 nil
    RemovedMessages int          // 从输入中移出的历史消息条数
    Compressed      bool         // 是否移出了历史消息
}

type CompactRequest struct {
    Input           ModelContext // 当前完整模型输入
    ActiveTurnStart int          // 本轮用户问题的下标，本轮不参与历史摘要
}

type CompactResult struct {
    Messages           []*schema.Message // 处理后的消息列表
    Usage              TokenUsage        // 处理后的输入 Token 用量
    RemovedMessages    int               // 合并到临时摘要的历史消息条数
    ToolResultsReduced int               // 本次精简或外置的工具结果数
    ToolOriginals      map[string]string `json:"-"` // 首次改写时按引用保留的原文
}

type ContextStatus struct {
    Usage  TokenUsage   // 已提交历史加上提示词和工具定义的用量
    Budget BudgetConfig // 当前预算配置
}
```

</details>

### 历史存储

```go
type Store interface {
    // 读取累计摘要和其后按 Seq 升序排列的完整轮次。
    LoadHistory(ctx context.Context, sessionID string) (summary *Summary, records []Record, err error)
    // 由业务层在本轮成功结束后一次性写入本轮原始消息。
    AppendTurn(ctx context.Context, sessionID, turnID string, records []Record) error
    // 保存累计摘要，覆盖位置必须是完整轮次的末尾。
    SaveSummary(ctx context.Context, sessionID string, next Summary) error
}

type Record struct {
    ID      string          // 会话内唯一的消息 ID
    TurnID  string          // 消息所属的轮次 ID
    Seq     int64           // 会话内连续序号，由存储层分配
    Message *schema.Message // 原始消息，包含工具调用或结果时一并保存
}

type Summary struct {
    Text              string // 累计摘要正文
    CoveredThroughID  string // 已覆盖的最后一条消息 ID
    CoveredThroughSeq int64  // 该消息的序号，后续从此位置之后读取原文
    Revision          int64  // 摘要版本，首次为 1，每次更新加 1
}
```

### Token 统计与摘要生成

```go
type TokenCounter interface {
    // 统计一次模型调用的输入用量。
    Count(ctx context.Context, input ModelContext) (TokenUsage, error)
}

type TokenUsage struct {
    MessageTokens int  // 消息用量，含工具调用和结果
    ToolTokens    int  // 工具定义及其模板开销
    TotalTokens   int  // MessageTokens + ToolTokens
    Estimated     bool // 是否为估算值
}

type Summarizer interface {
    // 合并历史并返回摘要正文，由管理器决定是否保存。
    Summarize(ctx context.Context, req SummarizeRequest) (string, error)
}

type SummarizeRequest struct {
    Previous     string            // 已有的累计摘要正文
    Messages     []*schema.Message // 本次新增的待总结消息
    TargetTokens int               // 摘要正文的目标预算，不含消息包装
    Retry        bool              // 上一次生成的完整摘要超出预算，需要进一步精简
}
```

在线摘要器用 `llm.Config.MaxOutputTokens` 设置 API 的生成上限。提示词不指定 Token 数，重试时加强精简要求。ContextManager 用主模型的计数器校验整条摘要消息，最多重试一次。

### 预算与压缩配置

```go
type Config struct {
    Budget             BudgetConfig // 主模型的输入预算和压缩阈值
    AutoSummary        bool         // Prepare 是否自动更新持久化摘要
    SummaryMaxTokens   int          // 整条摘要消息的 Token 上限，含标签和消息格式
    ToolResultMaxRunes int          // 截短工具文本时保留的字符数，默认 4000
}

type BudgetConfig struct {
    ContextWindow        int     // 模型上下文窗口大小，单位为 Token
    MaxOutputTokens      int     // 为模型输出预留的 Token 数
    ReservedTokens       int     // 额外的安全余量，单位为 Token
    CompressionThreshold float64 // 触发压缩的输入预算占比，默认 0.85
    TargetRatio          float64 // 选择近期历史时的目标占比，默认 0.70
}
```
