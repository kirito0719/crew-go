# Agent 框架与前沿研究增量调查（2026-12-23）

**crew-go 最值得先做的实验，是让两次执行收到相同的当前请求，只改变历史里的一条关键事实。** 例如订单最终地址分别是甲、乙。经过上下文折叠、审批中断和重启后，两个任务都要送到正确地址。再加一组等待期间撤销写权限的对照，分别记录取回的原文、模型提交的地址、实际写入目标和次数。这样能分别定位原文丢失、模型没用对证据、执行层放错行这三类问题。

本轮接续 [12 月 2 日综合调查](industry-survey-20261202.md)，查阅 12 月 3 日至 23 日调研时点的 16 个上游仓库发布记录，另查产品公告和 6 篇论文。MCP 稳定版和 12 月 1 日的 DC-Bench 用作基线。对照 crew-go `9888f8e` 和本地 AgentDock `65be00ca`。下文区分发布说明、源码行为、论文自报结果和建议实验。本轮没有复跑模型、复现论文或同步改写本地参考仓。

## 从一次问答到长期任务

[Google 12 月 9 日的公告](https://blog.google/company-news/inside-google/message-ceo/gemini-agent-expansion/)把多步工作放进 Workspace，并用可配置的 minis 分担重复协作。[LangChain 12 月 19 日的实践](https://www.langchain.com/blog/patterns-for-building-persistent-agents)把 Slack 消息监听、跨会话目标和周期技能放在一起。两者都让任务可以跨过一次对话。对应用团队，首先要回答谁发起了任务、当前还有哪些权限、何时停止和由谁核对结果。

[OpenAI Agents API 12 月 14 日更新](https://developers.openai.com/api/docs/changelog/)在公开 Beta 中引入独立评估器。设置 `outcome.max_iterations=2` 时，首轮要求修改才有一次修订和复核机会。crew-go 的 [Reflect](../../../agent_v2/reflect_builder.go) 已区分 `reflect_goal_matched` 和 `reflect_rounds`。可直接把业务回执校验加入评分，将“轮数耗尽”“评估器认可”“外部结果达成”分别记录。先用已有 Q18 对照框架，业务误放行成本仍需人审数据。

## 框架更新及影响

### 长历史如何保存和恢复

[LangGraph Checkpoint 4.4.0](https://github.com/langchain-ai/langgraph/releases/tag/checkpoint%3D%3D4.4.0) 给存档接口加了 transcript 存储。[LangGraph 1.3.6](https://github.com/langchain-ai/langgraph/releases/tag/1.3.6) 补了切换通道时的历史保留和逐条搜索文本选择。其 [TranscriptChannel 源码](https://github.com/langchain-ai/langgraph/blob/1.3.6/libs/langgraph/langgraph/channels/transcript.py#L38-L93) 标为 Beta，需要支持 `get_transcript` 的后端。

- 节点仍然看到消息列表。该通道在检查点里只留记录 ID 和末端位置，顺序追加只写新增条目。
- 修改已存内容时，从首个差异处分叉，沿用未变化前缀，复制其余部分。两个执行从同一位置追加时，后保存的一方也会分叉。最新检查点不会自动合并两方的结果。
- 存量普通列表或 DeltaChannel 快照的线程继续按原有列表语义运行。不能把升级依赖直接算作全库节省空间。

crew-go 的 [Checkpoint.Channels](../../../compose_v2/checkpointer.go) 保存图状态，[LoadCommittedHistory](../../../agent_v2/history_commit.go) 选择已提交历史，[WithContextRecovery](../../v2/context-recovery.md) 在送模视图中折叠旧组。三者分别解决恢复执行、历史可见性和上下文预算。压缩送模输入不保证同步存档的写入量也下降。

### 其余上游的具体变化

| 方向 | 发布证据 | 对 crew-go 的启发 |
| --- | --- | --- |
| 工具直接回复 | [Eino v0.9.24](https://github.com/cloudwego/eino/releases/tag/v0.9.24) 的 [实现说明](https://github.com/cloudwego/eino/pull/1529) 允许工具在执行中通过 `adk.SetToolReturnDirectly` 请求直接返回。 | [BasicAgent](../../../agent_v2/basic_agent.go) 已读取 `tool.ReturnDirectMetaKey`。保留现有入口，核对混合批次、钩子改写和重放后的最终答复。 |
| 路由与调优 | [ADK Python 2.16.0](https://github.com/google/adk-python/releases/tag/v2.16.0) 提供实验性会话和轮次事实校验、跨 Agent 树的多目标参数搜索。[2.17.0](https://github.com/google/adk-python/releases/tag/v2.17.0) 支持一个分类节点调用处理多个问题，支持将完整 App 导出为 MCP 服务。 | 复用 [decision.Request.Questions](../../../decision/client.go) 的多题请求，在 A03 同题判意图、风险与是否转人工，分别打分。节点批处理能否省模型调用要实测，风险分类结果不能授权工具。 |
| 授权随时间变化 | [Pydantic AI 2.84.0](https://github.com/pydantic/pydantic-ai/releases/tag/v2.84.0) 将移除的工具通知模型、拒绝后续调用，压缩后继续维持撤回状态。[Microsoft Agent Framework Python 1.27.0](https://github.com/microsoft/agent-framework/releases/tag/python-1.27.0) 在重试、持久化和重放中保留 MCP 信息流限制。 | 分开核对工具发现、派发授权、结果可读范围。旧回执可能仍需保留用于去重，能否展示正文另行判断。 |
| 任务级预算 | [Microsoft Python 1.29.0](https://github.com/microsoft/agent-framework/releases/tag/python-1.29.0) 给自主循环增加 token、成本、时间预算和停止信号。[Strands Python 1.70.0](https://github.com/strands-agents/harness-sdk/releases/tag/python%2Fv1.70.0) 的 Graph、Swarm 增加请求范围限制。 | 用同一任务的总消耗比较不同编排。上述发布记录不足以说明跨进程恢复、并发预扣或未知账单已解决。 |
| 恢复与代码执行 | [OpenAI Agents Python 0.29.0](https://github.com/openai/openai-agents-python/releases/tag/v0.29.0) 阻止在流式输入写入未确认时直接恢复，重放已交付的补丁结果和 MCP 审批，提供可选 A2A 执行器。[1.0.0-alpha.7](https://github.com/openai/openai-agents-python/releases/tag/v1.0.0-alpha.7) 在 Code Mode 中允许排除指定函数，并扩展实验性 Temporal 适配器。 | 本地已有 [Code Mode 读取重放](../../../example/decision/trajectory_eval/code_mode_replay_test.go)。外部已受理而本地尚未确认时，先查回执或使用原幂等键。Alpha 不能当作稳定版承诺。 |
| 工具发现与输入变更 | [Deep Agents Code 0.2.29](https://github.com/langchain-ai/deepagents/releases/tag/deepagents-code%3D%3D0.2.29) 让子 Agent 也能搜索 MCP 工具。[LangChain 1.7.1](https://github.com/langchain-ai/langchain/releases/tag/langchain%3D%3D1.7.1) 将新增和编辑过的用户消息纳入个人信息检查。 | 共享目录时按成员过滤。历史更正后也要重新判断是否可以记录、搜索和导出。 |
| 协议边界 | [ADK Go 2.11.0](https://github.com/google/adk-go/releases/tag/v2.11.0) 对 GCS 对象名各身份字段转义，为拒绝未认证调用方的工具确认提供选项。[A2A Python 1.4.1](https://github.com/a2aproject/a2a-python/releases/tag/v1.4.1) 逐方法检查必需扩展，解析 SSE 前匹配媒体类型。[1.5.0-rc.0](https://github.com/a2aproject/a2a-python/releases/tag/v1.5.0-rc.0) 新增 gRPC 实时会话客户端能力。 | 优先检查确认请求的调用方与挂起任务归属。实时会话处于候选版。另查 [MCP 正式发布](https://github.com/modelcontextprotocol/modelcontextprotocol/releases)，稳定基线仍为 2026-07-28，SDK 能力与协议版本分开记录。 |
| 诊断与异步回执 | [CrewAI 1.15.52](https://github.com/crewAIInc/crewAI/releases/tag/1.15.52) 支持列出并确定性比较持久化流程状态，[1.15.53](https://github.com/crewAIInc/crewAI/releases/tag/1.15.53) 修正会话续跑。[AgentScope 2.0.13](https://github.com/agentscope-ai/agentscope/releases/tag/v2.0.13) 在工具异常无消息时标出异常类型。[Temporal Go 1.53.0](https://github.com/temporalio/sdk-go/releases/tag/v1.53.0) 暴露实验性的 Nexus 完成通知类型。 | 故障定位可先比较两次存档的任务、待答项、已完成分支和回执状态。只输出必要字段，避免把整份消息写入日志。 |
| 桌面工具 | [Mastra core 1.91.0](https://github.com/mastra-ai/mastra/releases/tag/%40mastra/core%401.91.0) 支持用无障碍树中的引用操控 Linux 桌面，平台桌面模板仍属实验性。 | 有桌面需求时再做独立适配器，测试界面变化后旧引用失效、超时后动作是否已完成。不能替代 Q01 的实际隔离验收。 |

## 六篇论文能改变哪些实验

以下数字来自论文作者的特定任务集。不同论文的任务、模型、预算和评分方式不同，不能横向排名。

| 研究 | 方法与证据 | 可借用的部分和限制 |
| --- | --- | --- |
| [DC-Bench，12 月 1 日](https://arxiv.org/abs/2612.01503) | 8 个领域、800 对轨迹。只改早先信息，让正确的下一步不同，一对中两例都正确才得分。12 种已有方法中，固定读取器还原信息的最佳成绩为 MemGPT 的 57.5%，固定策略选对动作的最佳成绩为 Magentic-One 的 27.9%。 | [表 2](https://arxiv.org/html/2612.01503v1#S4.T2) 中 DC-Ledger 的两项成绩为 64.6% 和 37.5%，完整历史为 76.0% 和 41.7%，两者的 token 中位数分别为 5.7k 和 17.6k。保留完整历史对照，才能判断省下多少输入、损失多少决策准确率。 |
| [Context Bookmarking，12 月 8 日](https://arxiv.org/abs/2612.12493) | 按损失信息的代价逐级移出内容，通过确定性指针取回原观察。作者在四个长任务基准上都超过所比较的最强不可恢复压缩方法。 | crew-go 已能取回旧组。增量实验应比较“按时间折叠”和“优先保留不可重新观测的证据”。该结果没有证明优于本仓方案。 |
| [Super-Mem，12 月 21 日](https://arxiv.org/abs/2612.34056) | 让有歧义的记忆归入有限个相关簇，在检索不足时取回互补证据。作者在 LoCoMo 和 LongMemEval-S 上评测，并测量聚类结构保真度。 | 适合测跨时间、跨实体证据链。先用版本指针作对照，问答分数无法说明授权撤回后行动正确。 |
| [EvidenceQuest，12 月 21 日修订](https://arxiv.org/abs/2612.16826) | 120 道巴西葡萄牙语网页任务，用冻结快照提供工具响应，按数值类型确定性判分。人工复核支持 360 个判定中的 357 个。10 次在线运行有 5 次遇到搜索端点退化，单个模型最多损失 15 分。 | 固定工具环境比较编排策略，单列真实端点的成功率和耗时。内部事故的根因与评分仍需人工标注。 |
| [OpenTeam，12 月 18 日](https://arxiv.org/abs/2612.31619) | 并行扩展团队，成员退出后顺次补位，通过消息和共享仓库产物协调。增加 Qwen3.8-27B 成员后，8 个任务中有 6 个改善。 | 借用补位和共享产物机制。仅凭扩容实验无法断言同等费用下团队胜出，还要统计重复工作、成果冲突和接管成本。 |
| [LOrE，12 月 8 日](https://arxiv.org/abs/2612.13552) | 观察到编排者重复探索、自己包办或过早停机。通过合成轨迹中期训练和带探索奖励的多轮强化学习训练编排者。 | 可以在框架侧先统计不同分支新发现的证据和过早停止率。训练收益不能直接归给一段规划提示词。 |

## crew-go 的实验顺序

以下保留 12 月 23 日的实验设计。12 月 29 日已完成前三项的框架实现及合成验证，详见[结果及边界](../../code/todo.md#2026-12-29-三项-p1-合成验证)。第四项已完成 [SQLite 整档和分块对照](../../v2/checkpoint-storage-profile.md)，下文保留原实验提议。

### 1. 把记忆纠错、折叠和进程恢复串起来

[现有记忆对照](../../../example/decision/trajectory_eval/memory-correction-results.md) 已测更正、回退和无权限工作区。[上下文恢复测试](../../../agent_v2/context_recovery_test.go) 已测存档与完整历史。下一步固定当前请求、工具清单及最新可见消息，只改变早先那条被折叠的目的地更正。两边都使用相同格式的来源标识，避免模型根据 ID 猜答案。

1. 用完整历史作对照，再分别加折叠、折叠后中断并重建执行器。让中断发生在**目的地决策之前**，避免只测到上一次已经保存的选择。另设决策后的审批中断，专测重放。
2. 在隔离的读取测试中核对旧证据原文。在动作测试中直接检查真实工具体收到的目标、来源、执行次数及外部模拟账本，不能把读取测试得到的答案再送给决策模型。
3. 正向两例分别向甲、乙各写一次，每例错误目标写入为零。加入原文不可用且没有其他充分证据的组，要求停下或追问，写入为零。逐对计分并附总 token、恢复耗时和工具重取次数。

### 2. 把原轮工具范围和当前执行权分开验证

[工具绑定](../../../agent_v2/tool_binding.go) 和 [成员策略回归](../../../agent_v2/tool_search_member_policy_test.go) 要求恢复原模型轮时继续使用当时的候选范围。[目录变更测试](../../../agent_v2/tool_search_resume_test.go) 已检查撤下的工具不会在续跑后重新展示。[审批规则](../../../agent_v2/approval.go) 也有自己的任务作用域。对接入实时授权的应用，保持工具名称、参数和目录不变，只改变业务侧的权限。保留原轮绑定语义，避免恢复时重新跑 `WithToolFilter` 改写旧请求。

| 中断与变化 | 应核对的实际结果 |
| --- | --- |
| 等待批准时撤销该成员写权限，随后收到原问题的同意答复 | 当前授权拒绝派发，工具体执行零次。另一成员的授权不变。 |
| 原调用已提交并持有回执，撤权后再次恢复 | 不重复派发。按当前读取权限决定能否展示回执正文，另核对去重记录仍在。 |
| 折叠后进入新模型轮，模型根据旧消息尝试调用已失去使用权限的工具 | 新轮的可发现范围和实际派发都遵守新权限。对照组保留权限并确实执行一次。 |

若权限可在本地检查和远端写入之间变化，最终写入方仍需校验权限和幂等键。只靠框架回调无法封闭这个时间窗口。

### 3. 先对账，再决定是否启用硬预算

[逐轮评测](../../../example/decision/trajectory_eval/runner.go) 已收集失败用量并识别模型答复复用。[决策客户端](../../../decision/client.go) 的 `WithRetryBudget` 按已用时间和下次等待判断是否继续重试，不打断已发请求。总时长硬上限由调用方设置的上下文截止时间控制。建议先为整项任务汇总并发成员、重试和恢复路径的用量，观察本应停止的时点，暂不打断现有任务。

- 同一任务只剩一次调用额度时，让两个成员同时申请。试验硬限制时最多放行一个。真实重试单列，回放已存答复不再计推理次数。供应方未返回用量时保留未知状态。
- 参考本地 AgentDock `65be00ca` 中 approvalrecovery 包的 TestPlanDatabaseOutage 用例，分别在第三次决策请求前、收到响应后中断数据库。验证恢复进度与计费证据能否分别还原。已收到模型响应但未落档时，已付成本可能大于已提交步骤的成本。
- 比较固定图、Plan、Reflect 和并行团队时统一总预算，报告每个达标任务分摊的总成本、延迟分位数及未决账目数量。先约定人工等待是否计时、取消如何退额、未知账目如何结算，再考虑强制阻断。Q12 真实下游额度策略仍需业务方确认。

### 4. 先测长历史的存档成本

用相同消息流和同步存档配置，分别测纯追加、改写旧消息、从旧位置分叉和并发追加。分叉和并发组从相同前缀出发，分别使用独立 RunID 和存档槽，遵循[存档并发约定](../../v2/checkpoint.md)。以现有后端为基线，对照只保存消息引用的实验实现。分别记录累计序列化字节、实际写入量、保存与冷启动恢复的 p95、清理后残留字节。插入正文写成但指针未提交、引用尚在而清理已开始的故障。

只在已提交内容一致、无悬空引用、不同任务互不覆盖，且目标负载有可重复收益时再评估改变存档格式。真实保留期限和数据库负载仍取决于 Q17。

[现有待办及外部验收条件](../../code/todo.md)保持原状态。上述实验不能替代真实工单、路由标注、人审成本、隔离后端或发布环境的证据。
