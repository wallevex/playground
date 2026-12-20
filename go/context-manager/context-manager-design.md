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

Tool call 和 Tool Result是怎么产生的：

<img src="context-manager-design.assets/image-20261218110239653.png" alt="image-20261218110239653" style="zoom: 80%;" />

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
- **优先保留的内容**：最近 N 个完整历史轮次、最新工具结果、当前任务仍依赖的信息。
- **优先处理的内容**：较早的历史、冗长且已消费的工具结果、被新结果替代或明确重复的信息。

当然，优先保留的内容的策略可以有多种，例如：

- **Sliding Window**：保留最近 N 轮原始对话。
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

// TODO

