# 接口迁移

- 删除 NewMemoryStore，改用 OpenMySQLStore(ctx, MYSQL_DSN)，首次显式执行 Migrate。
- 不再调用 store.Append；使用 AppendTurn 一次提交一个已完成轮次，传入 TurnID，Seq 由 MySQL 分配。
- Config.SystemPrompt 移入 PrepareRequest.Prompts，支持每次请求不同的系统/开发者提示。
- Config.MaxTokens 改成 BudgetConfig 的模型窗口、输出预留、安全预留和触发/目标比例。
- MaxHistoryMessages 改为 MaxRawMessages，仅限制最终原文数量，不再改变存储读取方向。
- Prepare(ctx, sessionID, current) 改为 Prepare(ctx, PrepareRequest)。
- prepared.Messages 改为 prepared.Context.Messages；工具定义放在 Context.Tools。
- TokenCounter.Count 的输入从 Messages 改为完整 ModelContext，输出 TokenUsage。
- Summarizer.Summarize 改为 Summarize(ctx, SummarizeRequest)，区分输入预算、输出限制与最终摘要预算。
- Summary 新增 CoveredThroughSeq、Revision；SaveSummary 必须带 expectedRevision。
- LoadMessages 改为有界 HistoryQuery，严格升序；AfterSeq 不含，ThroughSeq 包含。
- UpdateSummary 增加 modelName 参数；自动更新时调用方仍只需 Prepare。
- 新增 Compact 和 NewMiddleware，每次模型调用前处理 Runtime 当前视图，不读写历史摘要。

旧接口和旧内存数据不自动迁移；旧进程中的内存历史本身没有持久化内容。
用户的 context-manager-design.md 及图片保持原样。原始源码备份位于本次 Codex 工作目录的 work/context-manager-before-mysql。
