# Context管理器设计

## 什么是Context？

> Context 是 Agent 在执行任务过程中所能利用的全部信息，是 Agent 理解当前状态、做出决策并持续推进任务的依据。

上下文Context主要包括：

- **System Prompt / Developer Prompt**：Agent的角色规则描述
- **User Message**：用户问题消息
- **Assistant Message**：LLM的回复结果信息
- **Tool Definitions**：工具定义及参数 Schema
- **Tool Call**：LLM发出的工具调用及参数
- **Tool Result**：工具返回的结果数据

Tool Call 和 Tool Result是怎么产生的：

<img src="images/tool-call-flowchart.png" alt="image-20261218110239653" style="zoom: 80%;" />

## Context Token计算方式

调用LLM提供的分词器Tokenizer，go代码示例：//TODO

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
- **Selective Retention**：根据重要性选择性保留历史消息。

### 压缩策略

| 手段                | 含义                           | 适用对象                 |
| ------------------- | ------------------------------ | ------------------------ |
| Summarization       | 用精简摘要替代原文             | 旧对话、冗长工具结果     |
| Clearing / Trimming | 从本次输入中移出内容           | 完整旧轮次、已完成调用组 |
| Truncation          | 按规则缩短内容                 | 过长的工具结果           |
| Externalization     | 保留必要片段和可读取引用       | 大文件、大列表、长日志   |
| Deduplication       | 减少没有额外信息价值的重复内容 | 工具结果、重复证据       |

### 策略执行时机

压缩策略的执行时机可以在**工具返回时**和**每次调用LLM前**。

**工具返回结果时**，可以根据结果类型和大小，在必要时外置、限量或者截断。

**每次调用LLM前**，判断一下Context大小是否超出输入预算InputBudget，超过则执行压缩。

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

Context的Prompt、Tool Definitions从系统配置取得，历史对话信息和工具调用信息从持久化存储取得，历史对话信息一般要组合摘要信息和未被压缩的近几轮对话信息。

## 代码设计

### 三个接口

| 接口 | 方法 | 用途 |
| --- | --- | --- |
| Store | LoadHistory(ctx, sessionID) | 读取累计摘要和摘要之后的完整原始轮次，按 Seq 正序返回 |
| Store | AppendTurn(ctx, sessionID, turnID, records) | 由业务层提交一个完整轮次，原子写入全部原始消息并分配连续的 Seq |
| Store | SaveSummary(ctx, sessionID, next) | 存储层按 next.Revision - 1 校验旧版本，并检查完整轮次边界。版本冲突返回 ErrConflict |
| TokenCounter | Count(ctx, input) | 计算消息、工具调用与工具定义的总输入 Token |
| Summarizer | Summarize(ctx, req) | 在 MaxOutputTokens 限制内将 Previous 和 Messages 合并成摘要正文，覆盖位置由 ContextManager 计算 |

### 两个常用入口

| 方法 | 输入 | 输出 | 读写范围 |
| --- | --- | --- | --- |
| ContextManager.Prepare | PrepareRequest，含 SessionID、提示词、工具和当前问题 | PrepareResult，含 ModelContext、用量、原文 ID 和累计摘要 | 每轮开始时读取历史，需要时更新累计摘要 |
| ContextManager.Compact | CompactRequest，含 ModelContext 和本轮起始下标 | CompactResult，含消息、用量和改写统计 | 每次模型调用前处理当前消息，不访问 Store |

两个入口都按 Token 预算保留连续的近期原文。预留摘要空间后确定完整轮次边界，再调用摘要器。
ContextManager 按主模型计数，扣除消息包装开销后下发正文上限，并校验包装后的实际长度。超限时收紧上限重试一次。
LLM 摘要器在初始化时接收自己的模型名、计数器和输入限制，在调用模型之前检查完整请求的大小。
自动压缩仅由输入 Token 超过水位触发。轮次用于确定切割边界，保留多少轮由预算决定。手动推进累计摘要可用 UpdateSummary。

### 存储与运行时边界

- Record 保存消息 ID、TurnID、Seq 和原始 schema.Message。业务层与 ContextManager 共享同一个 Store，由业务层在本轮成功结束后直接调用 Store.AppendTurn。
- Summary 保存摘要正文、覆盖末尾消息的 ID 和 Seq、版本号。原始消息和摘要由同一个 `mysql.Store` 分表保存。
- Middleware.BeforeModelRewriteState 在 CompactResult.Changed() 为真时调用可选的 OnCompact，再把消息交回 Eino。
- 运行方可在回调里关联 RunID 记录消息替换。输出重连和执行恢复由服务层和 Eino Checkpoint 负责，当前示例未接入。

### 代码位置

| 职责 | 文件 |
| --- | --- |
| 管理器、输入输出、配置与预算 | [contextmanager.go](../contextmanager/contextmanager.go)、[context.go](../contextmanager/context.go)、[config.go](../contextmanager/config.go) |
| 历史与摘要存储 | [store.go](../contextmanager/store.go)、[stores/mysql](../contextmanager/stores/mysql/mysql.go) |
| Token 统计 | [tokencounter.go](../contextmanager/tokencounter.go)、[token.go](../contextmanager/token.go)、[counters/qwen](../contextmanager/counters/qwen)、[counters/approx](../contextmanager/counters/approx) |
| 摘要生成 | [summarizer.go](../contextmanager/summarizer.go)、[summary.go](../contextmanager/summary.go)、[summarizers/llm](../contextmanager/summarizers/llm)、[summarizers/extractive](../contextmanager/summarizers/extractive) |
| 业务层装配、示例配置和千问模型初始化 | [main.go](../examples/prepare/main.go)、[config.go](../examples/prepare/config.go)、[qwen.go](../models/qwen.go) |
| 跨轮次准备、运行时压缩与消息校验 | [prepare.go](../contextmanager/prepare.go)、[compact.go](../contextmanager/compact.go)、[messages.go](../contextmanager/messages.go) |
| Eino 中间件 | [middleware.go](../contextmanager/middleware.go) |





# 糖心Vlog
