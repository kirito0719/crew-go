# Agent 开发进展（2026-10-02 至 2026-12-02）

本次以 12 月 2 日北京时间为观察点，接续 [11 月 23 日调查](industry-survey-20261123.md)。重点增量包括 LangGraph 的消息与工具事件、OpenAI 的恢复修复、AWS 的成本预览，以及一篇按任务收益评价记忆的新论文。其余材料交代这两个月的技术脉络。文中发布日期沿用维护方标注。发布状态取自维护方，论文结果取自作者；本次未运行第三方性能基准。

## 运行与恢复

| 项目 | 近期进展 | 开发时值得检查什么 |
| --- | --- | --- |
| LangGraph 核心 1.2.25，12 月 1 日 | 为 `add_messages` 写入及图输入中的消息在保存前分配 ID；仅订阅 `stream_mode="tools"` 时也会实时输出工具事件。 | 从实时流和恢复后的历史读取同一次动作，核对身份、顺序及到达时间。 [核心发布记录](https://github.com/langchain-ai/langgraph/releases/tag/1.2.25) |
| Google ADK Python 2.15.x，11 月 | 2.15.0 增加多次运行的可靠性评估和工具参数部分得分，实验性会话缓冲支持批量写事件。ADK Web 移除交互式可视化搭建器，保留运行、调试与评测。2.15.1 修复远程 A2A 流缺少末块时持久化不完整输出的问题。 | 事件可见、写入完成、任务成功是三个不同观察点。评测可同时记录每个参数以及最终业务结果。 [2.15.0](https://github.com/google/adk-python/releases/tag/v2.15.0) · [2.15.1](https://github.com/google/adk-python/releases/tag/v2.15.1) |
| OpenAI Agents SDK Python，11 月 23 日至 12 月 1 日 | 1.0.0-alpha.2 用可恢复会话一起保存历史与待审批项，要求存储支持原子条件写入。接管 worker 需要重建相符的模型、工具及授权配置；原生 Codex 审批恢复只覆盖规定的本地场景。稳定版 0.26.1 修复占位响应 ID 参与续跑或压缩，以及 SQLite 会话分支复制时在事务内匹配分支内容。0.26.2 又修复工具默认审批策略改变时丢失逐调用决定，以及 Cloudflare 沙箱恢复重试时没有重发同一份工作区归档。 | 恢复要核对获批的动作、工作区和当前工具策略。进程退出前已发生的外部写入仍需对账。 [预发布说明](https://github.com/openai/openai-agents-python/releases/tag/v1.0.0-alpha.2) · [0.26.1](https://github.com/openai/openai-agents-python/releases/tag/v0.26.1) · [0.26.2](https://github.com/openai/openai-agents-python/releases/tag/v0.26.2) |
| CloudWeGo Eino 0.9.23、AgentScope 2.0.12，11 月 | Eino 修复流式工具分片合并时丢失 `ToolCall.Extra`，也修正含 nil 的 map 合并顺序影响结果的问题。AgentScope 修正多种模型适配器的空用量计数。 | 升级 SDK 后，用真实形状的流式片段回放，核对工具元数据和供应商可空字段。 [Eino 稳定版](https://github.com/cloudwego/eino/releases/tag/v0.9.23) · [AgentScope 发布记录](https://github.com/agentscope-ai/agentscope/releases/tag/v2.0.12) |

## 四种开发方式的变化

1. **前台会话可以持续接收输入，耗时工作交给后台。** LangChain 在 10 月 29 日发布的 Managed Deep Agents v0.10 支持异步子 Agent，主 Agent 发出委派后可以继续与用户交互。对应用来说，最关键的问题是用户改变目标后，在途任务由谁取消，以及迟到的结果归属哪次任务。 [产品发布](https://www.langchain.com/blog/managed-deep-agents-browser-use-and-asynchronous-subagents)
2. **工具生态开始提供触发条件和工作方法。** MCP 的 Skills over MCP 在 10 月进入 beta，Events 在 11 月进入 beta。维护方给出的例子是代码仓推送触发审查，技能则能提供执行审查的步骤。10 月 22 日 Anthropic 另将 Agent Skills 标准捐给 AAIF。技能格式的治理、通过 MCP 分发技能、外部事件触发任务，是三件可以独立采用的事。 [MCP 维护方回顾](https://blog.modelcontextprotocol.io/posts/mcp-turns-two/) · [Agent Skills 治理公告](https://www.anthropic.com/news/donating-agent-skills-to-the-agentic-ai-foundation)
3. **跨会话记忆有了专门的整理过程。** Anthropic 11 月 6 日展示的 dreaming 在会话间查阅原始轨迹、纠正旧笔记、整理索引，再选出下一轮值得主动加载的内容。实现时应分别衡量原文是否可追溯、旧知识能否纠错，以及下一项任务是否受益。 [Anthropic 工程实验](https://www.anthropic.com/research/components-of-agent-memory)
4. **团队开始按一次任务核算成本。** AWS 12 月 1 日公布 AgentCore 成本可见性预览。可按 session、trace 和 span 查看估算，拆分模型推理、计算、记忆、网关和工具，Agent Registry 可聚合跨账户用量。公告列出三个美国区域。比较两个方案时，应把失败重试、后台任务和外部工具也计入每个成功任务的成本。 [AWS 公告](https://aws.amazon.com/about-aws/whats-new/2026/12/agentcore-agent-fleet-cost-visibility/)

## 三篇值得看的预印本

| 论文 | 方法或证据 | 对框架实验的启发 |
| --- | --- | --- |
| WorkflowArena，11 月 9 日 | 145 个任务覆盖 8 个专业领域。Agent 自行决定是否委派及如何组织工作，隐藏验证器检查最终交付物。作者在一个较难子集上固定执行模型，更换生成工作流的模型仍能改变结果。 | 固定 executor 和预算，对比不同 planner 生成的流程，把编排的贡献单独测出来。 [论文](https://arxiv.org/abs/2611.12856) |
| Leto，11 月 24 日 | 保留指向原经历的索引；收到新请求后选择上下文，再用回答结果反馈后续记忆选择。作者在五个基准上与六种记忆系统比较。 | 给相同的新任务分别提供无记忆、摘要、带出处的检索记忆，比较最终成功率和额外成本。 [论文](https://arxiv.org/abs/2611.33005) |
| POrchestra，10 月 9 日 | 子 Agent 执行中可主动向父 Agent 请求调整本次委派的子目标、工作上下文、工具集或执行步数，并从原上下文继续。作者还把这些请求用作训练编排策略的过程反馈。 | 可以先模拟一类请求，例如预算不足时申请扩额，由父级批准或拒绝，观测完成率和浪费的工作量。 [论文](https://arxiv.org/abs/2610.13485) |

## 对 crew-go 的优先级判断

- **第一优先做编排质量的对照实验。** 仓内轨迹评测已经按样本统计 k 次尝试中至少一次通过（pass@k）及全部通过（pass^k）的样本占比，也已有固定图与 Plan 的对照。可固定模型、工具和预算，给同一批任务分别运行固定图、Plan 和并行委派；报告最终交付物是否正确、有没有重复副作用，以及总 token（含失败尝试）除以成功任务数的结果，同时保留包含失败尝试的端到端 P95。业务上线门槛另需代表性样本。 [评测入口](../../../example/decision/trajectory_eval/main.go) · [已有对照](../../../example/decision/trajectory_eval/plan_comparison_test.go)
- **第二优先做后台事件的故障回归。** SQLite 作业与回执示例已有重复回调、漏通知扫描和取消后迟到回调的对照。可把事件订阅断线重投与审批期间 worker 接管放进同一个用例，核对任务身份、幂等键、原审批决定与外部回执能否贯通。可先用事件桩验证，再决定接哪一版 MCP 扩展。 [持久作业回归](../../../sql/example/durable_job/workflow_test.go) · [恢复契约](../../v2/hitl-resume.md)
- **记忆整理先用离线任务测收益。** 启用上下文折叠后可以按引用取回原文；跨 Run 取回需沿用相同存储。可构造“偏好被更新”“旧结论被后续事实推翻”两类跨会话任务，比较检索来源、纠错率和送模成本，再决定是否增加后台整理。 [现有上下文恢复机制](../../v2/context-recovery.md)
