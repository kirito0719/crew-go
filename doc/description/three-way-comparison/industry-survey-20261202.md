# crew-go 与 AgentDock 的 Agent 开发进展综合调查

截至 2026-12-02。**建议 crew-go 把已有的审批、作业接管和断线恢复用例串成一张工单。** 原执行者在下游受理后、保存回执前退出，接管者又遇到重复通知或事件缺口，最后用工单系统的实际写入次数判分。另设拒绝和撤权的对照组。有了这条基线，再比较单 Agent、固定图和动态委派。可并行取证和必须依次审批写入的任务分别评分，只读 Code Mode 和跨会话记忆各做独立对照。

两份原稿分别是 crew-go 在 `cfc0970` 提交的 12 月 2 日调查，以及 AgentDock 在 `ed787eeb` 提交的《Agent 开发进展与 AgentDock 的实验优先级》。前者追踪 10 月至 12 月初的 SDK 修复、编排论文和本仓能力，后者补充生产调查、工具成本和三项模拟验收。以下也引用较早的论文和产品，作为选型时的对照。 [11 月 23 日的工程背景](industry-survey-20261123.md)

## 哪些进展会改变开发决策

| 开发问题 | 两份调查放在一起看到的变化 | 对工程选择的影响 |
| --- | --- | --- |
| 用户继续对话时，长任务如何运行？ | Managed Deep Agents v0.10 支持异步子 Agent。Claude Managed Agents 的动态工作流可由模型编写程序，后台调度子 Agent 并汇总结果。OpenAI Agents API 9 月进入公测。AWS 11 月起在部分区域让新建 AgentCore 运行时默认从初始化快照启动。 | 分别记录前台响应、工作区恢复和业务操作完成三个时刻。用户取消后，迟到的结果仍应归到原任务。工作区恢复成功，要靠下游回执才能进一步判定原业务是否办完。 [LangChain](https://www.langchain.com/blog/managed-deep-agents-browser-use-and-asynchronous-subagents) · [Claude 动态工作流 Beta](https://platform.claude.com/docs/en/managed-agents/multiagent-orchestration) · [OpenAI 公测](https://openai.com/index/introducing-the-agents-api/) · [AWS Runtime V2](https://aws.amazon.com/about-aws/whats-new/2026/11/new-agentcore-runtime-default/) |
| 流已经发出、进程又重启，哪些状态可信？ | LangGraph 1.2.25 会在保存前给图输入及 `add_messages` 写入的消息分配 ID，单独订阅工具事件也能实时收到输出。ADK Python 2.15.1 修复远程 A2A 流缺少末块时持久化不完整输出的问题。OpenAI Agents SDK Python 0.26.2 在默认策略变化后保留逐调用审批决定，Cloudflare 沙箱恢复重试时会重发同一份工作区归档。1.0 alpha 的可恢复会话另要求存储支持原子条件写入，才能一起保存历史和待审批项。 | 从前端事件、恢复后的历史、外部系统回执核对同一次动作。挂起期间改变默认策略，检查原来的拒绝仍生效。外部已执行、本地确认丢失时，直接查外部写入次数。 [LangGraph](https://github.com/langchain-ai/langgraph/releases/tag/1.2.25) · [ADK](https://github.com/google/adk-python/releases/tag/v2.15.1) · [OpenAI 稳定版](https://github.com/openai/openai-agents-python/releases/tag/v0.26.2) · [OpenAI 预发布](https://github.com/openai/openai-agents-python/releases/tag/v1.0.0-alpha.2) |
| 接入更多工具以后，怎么控制上下文和授权？ | MCP 的 Skills over MCP、Events 分别于 10 月、11 月进入 beta。AWS 11 月的连接器预览让管理员预先限定可执行动作。Cloudflare 2 月公布的 Code Mode 实现只暴露搜索与执行两个工具，约 1,000 token 是这两个入口的初始声明开销。Claude 的程序化调用让代码聚合中间结果后再返回模型。 | 只读取证可以试批量调用。核对每次后端访问的权限和最终保留的证据，把模型生成代码、失败重试和沙箱时间都算进去，才能判断整项任务节省了多少。 [MCP](https://blog.modelcontextprotocol.io/posts/mcp-turns-two/) · [AWS 连接器预览](https://aws.amazon.com/about-aws/whats-new/2026/11/agentcore-connections-preview/) · [Cloudflare 测量](https://blog.cloudflare.com/code-mode-mcp/) · [Claude 程序化调用](https://platform.claude.com/docs/en/agents-and-tools/tool-use/programmatic-tool-calling) |
| 评测和计费的单位是什么？ | ADK Python 2.15.0 同时报告多次运行至少一次通过（pass@k）和全部通过（pass^k），还能按工具参数部分给分。AWS AgentCore 12 月 1 日公布成本预览，可按 session、trace、span 拆分推理、计算、记忆、网关和工具的估算费用。Eino 0.9.23 修复合并工具分片时丢失额外字段，AgentScope 2.0.12 修复模型适配器对空用量字段的处理。 | 用逐轮轨迹诊断错误，用交付物或业务状态判断任务是否成功。保留失败尝试，单列未知用量。供应商返回的 token、平台估算、本地估算和最终账单分别标明来源。 [ADK](https://github.com/google/adk-python/releases/tag/v2.15.0) · [AWS 成本预览](https://aws.amazon.com/about-aws/whats-new/2026/12/agentcore-agent-fleet-cost-visibility/) · [Eino](https://github.com/cloudwego/eino/releases/tag/v0.9.23) · [AgentScope](https://github.com/agentscope-ai/agentscope/releases/tag/v2.0.12) |

## 哪些证据足以支持选型

**动态编排要按任务类型比较。** ADK Go 2.0 在 6 月已允许显式图与动态编排共用运行时。11 月的 WorkflowArena 在 8 个领域设置 145 项任务，用隐藏验证器检查最终交付物。在一个较难子集上固定执行模型，更换生成工作流的模型仍会影响表现。AgentArch 比较 18 种配置，最佳配置随模型和任务变化。另一项受控研究在可分解的金融推理和强顺序规划上观察到方向相反的收益。POrchestra 则允许子 Agent 暂停并申请调整本次子目标、上下文、工具或步数，获准后沿用原上下文。 [ADK Go](https://developers.googleblog.com/announcing-adk-go-20/) · [WorkflowArena](https://arxiv.org/abs/2611.12856) · [AgentArch](https://aclanthology.org/2026.aacl-long.44/) · [顺序与并行对照](https://arxiv.org/abs/2512.08296) · [POrchestra](https://arxiv.org/abs/2610.13485)

**跨会话记忆先测“旧事实被纠正”。** Anthropic 的 dreaming 工程实验用原始轨迹校正笔记，托管 Dreams 仍处于研究预览。Leto 保留原文索引，按后续任务结果改进记忆选择。Supersede 则发现，在 LongMemEval 的知识更新子集、GPT-5.4 设置下，完整上下文正确率为 92%，换成有界自维护记忆后为 77%。两篇研究的任务和干预不同。crew-go 可保留完整上下文参照组，检查新事实有没有改变后续动作，以及能否追到原始证据。 [Anthropic 工程实验](https://www.anthropic.com/research/components-of-agent-memory) · [Dreams 预览](https://platform.claude.com/docs/en/managed-agents/dreams) · [Leto](https://arxiv.org/abs/2611.33005) · [Supersede](https://arxiv.org/abs/2606.27472)

**人工接管可以是预期结果。** ICML 2026 的《Measuring Agents in Production》收集了 306 份有效问卷，其中 86 份来自生产或试点项目。研究者还通过深度访谈整理了 20 份案例。自主步数题有 60 份作答，约 68% 报告子任务在至多 10 步后需要人工输入。评估方式题有 31 份作答，约 74% 选择人工评估，该题可多选。对 crew-go，审批前停下可记为轨迹用例通过。只有预先约定的业务结果已经达成，才计入成功任务数。 [ICML 正式论文](https://proceedings.mlr.press/v306/pan26a.html) · [样本筛选及图 6、图 7](https://arxiv.org/html/2512.04123v2)

**断线后能否补读，取决于事件源。** MCP Events Beta 用来接收上游发生的事，同一订阅内可按稳定的 `eventId` 去重。有历史的事件可以从游标续读，没有可寻址历史的类型返回 `cursor: null`，重连从当下开始。历史已截断时，服务端可报告 `truncated: true`。MCP 另用 Tasks 跟踪客户端自己发起的长操作。对涉及写入的任务，应回查业务系统，并用原操作的幂等键核对回执。较早的 τ-bench 用对话结束时的数据库状态核对目标，τ²-bench 还允许模拟用户和 Agent 共同修改环境。可以据此在审批挂起时让另一个执行者改变工单，再从工单系统检验续跑的实际效果。 [MCP Events Beta](https://modelcontextprotocol.io/extensions/events/overview) · [MCP Tasks](https://modelcontextprotocol.io/extensions/tasks/overview) · [τ-bench](https://arxiv.org/abs/2406.12045) · [τ²-bench](https://arxiv.org/abs/2506.07982)

**训练可以复用实际执行 Agent 的程序。** 微软 10 月发布的 Agent Lightning v1.0 用这套做法训练编码 Agent，在其 Qwen3.5-9B 实验中，SWE-bench Verified Pass@1 从 41.8% 提升到 56.4%。crew-go 可以先保留能复现、能由业务结果判分的失败轨迹，等样本和基线足够再评估专门训练。 [微软实验](https://www.microsoft.com/en-us/research/blog/agent-lightning-v1-0-a-3500-line-lightweight-agentic-rl-framework-for-training-agents-with-real-harnesses/)

## 两个仓库已有的证据

| 场景 | AgentDock 已记录的模拟 | crew-go 本轮复核及可复用入口 |
| --- | --- | --- |
| 故障取证与审批 | T13 的 S4 回环 HTTP 模拟中，批准、拒绝、无效答复对应的修复调用数为 1、0、0。 | 在轨迹 CLI 的 mock 模式中，把批准、拒绝、待答、帮助四个样本各跑三次。12/12 次符合各自预期，当时按轨迹通过计的 pass@3 与 pass^3 均为 4/4，改用业务成功终态后两者均为 3/4。其中待答只验证停在审批点。真实根因分析（RCA）的准确率仍需标注事故。 [轨迹入口](../../../example/decision/trajectory_eval/main.go) · [RCA 试点](../../v2/fault-analysis-system.md) |
| 模型选择与编排 | T228 在 60 条合成会话上按预设频率注入错路由，得到 48/60 与 54/60。暖缓存回放新增请求为零，用来验证计量和缓存。 | 重跑库存任务的固定图与 Plan 对照。两组在三个场景交付相同结果，实际工具调用均为 1、2、2 次。固定图的确定性分支调用模型 0 次，Plan 的模型桩分别被调用 2、3、3 次。测动态规划的价值还要加入事前未知取证步骤的任务。 [编排对照](../../../example/decision/trajectory_eval/plan_comparison_test.go) · [路由回放](../../../example/decision/routing_eval/replay_test.go) |
| 接管与外部写入 | I97a 的 SQLite 双进程模拟覆盖过期接管、旧持有者写删和迟到释放，另有 Agent 的 Resume/Abandon 交错回归。 | 重跑 SQLite 作业示例的四项回归，全部通过。覆盖模拟远端已受理、进程在首次持久化本地句柄前退出，漏通知后扫描，取消后通知迟到，以及已记完成回执后外部作业被回收。本仓部署使用独立存档，共享存档和生产切换另行验收。 [作业回归](../../../sql/example/durable_job/workflow_test.go) · [挂起版本回归](../../../sql/agui_workflow_version_test.go) · [部署边界](../../code/todo.md) |

表中两列是不同用例。AgentDock 数字取自其《crew-go 10 月和 11 月修复对照》中的“三项模拟验收”。T13 真实事故、T228 线上路由与账单、I97a 目标后端仍需各自的部署证据。crew-go 数字来自本次在 `cfc0970` 上的本地执行，模型使用测试桩。

**调研基线 `cfc0970` 的两套评测使用了不同的 P95 口径。** 当时，crew-go 的轨迹评测从每次试验开始计时，把失败试验也纳入 P95。路由报告对有结果的样本统计最后一次 `RoutingAgent.Run` 的耗时，基础设施最终报错的样本单列。用虚拟时钟给路由器注入一次 30 毫秒失败、2 秒退避和一次 10 毫秒成功，整次正好 2,040 毫秒，报告所用记录的 `total_ms` 为 10。两次上报的输入 token 为 7 和 11，记录累计 18。后续已在路由评测中补上整次计时，概况分别报告末次调用和含失败、退避的整次 P95。旧记录继续按原始测量回放。 [轨迹计时](../../../example/decision/trajectory_eval/main.go) · [路由重试](../../../example/decision/routing_eval/main.go) · [路由报告](../../../example/decision/routing_eval/report.go)

## 实验优先级

crew-go 初稿把编排比较放在第一位，AgentDock 把业务基线和只读 Code Mode 排在编排之前。对 crew-go，库存任务已经能比较固定图与 Plan，而 Q14 的沙箱隔离和多工具业务轨迹还有外部条件。因此先共用一套业务终态和恢复用例，再比较编排，随后固定编排测 Code Mode。四项都是实验建议。 [已有编排对照](../../../example/decision/trajectory_eval/plan_comparison_test.go) · [Q12、Q14 现行决定](design-decisions-20261201.md)

| 顺序 | 干预和对照 | 什么时候采用 |
| --- | --- | --- |
| 1. 建立业务终态与恢复基线 | 组合事件重投、无法补读、挂起期间策略变化、执行者接管和旧通知迟到。在模拟工单系统核对原审批决定、提交时的当前权限、回执和实际写入次数。 | 已获授权的操作按约定写一次。拒绝、撤权或取消生效后，新发写入为零。在此之前已提交的仍查原回执，暂时查不到的记录为待对账。 |
| 2. 比较固定图、单 Agent 与受控动态委派 | 在可以并行取证的调查、必须依次审批提交的流程中，各自让三种方案处理同一批任务。固定执行模型、工具、数据和总预算，动态组另记规划调用、子任务、取消和最终提交。 | 分组报告交付物正确率、违规写入、人工介入、时延与每成功任务成本。相应任务组有收益且守住第 1 项的写入约束时，再启用动态委派。 |
| 3. 单独试只读 Code Mode | 沿用第 2 项的 RCA 输入和已选编排，先固定工具检索方式，再比较逐次调用与沙箱批量取证。两组都要给出根因、证据 ID、缺失的证据，工具授权相同。 | 确认关键证据和授权边界保持，再看端到端 P95 或每成功任务成本是否下降。真实后端资源、业务数据源和账单分别验收。 |
| 4. 测记忆纠错，再决定后台整理 | 在隔离的测试会话中依次写入旧事实、更正及后续任务，对照完整上下文、普通摘要、带来源的检索记忆。既有折叠与原文恢复可用于构造参照组。 | 核对实际动作是否使用新值、旧值是否仍触发操作、来源是否可查、成本和跨会话授权。整理后出现错误应能回到上一版。 [现有恢复边界](../../v2/context-recovery.md) |

### 实验如何计分

- **样本与试验。** 先约定每种任务的业务成功终态。每个方案对同一样本独立运行固定 k 次，每次复制同一份初始业务数据，隔离任务、回执和记忆，绕过预测结果缓存。同一次试验中模拟接管时沿用原任务和幂等键。分别报告至少一次业务达标和每次都达标的样本占比，另列轨迹通过率和人工介入率。
- **时延。** 从首发开始计时，计入失败调用、重试和退避。到统一截止点报告已终结的比例、仍待答的数量和人工等待时间。若用截止时间截断未完成试验，要把该分布标为“截至观测结束的耗时 P95”。另列已终结试验的耗时 P95 和样本数。 [轨迹评测计时](../../../example/decision/trajectory_eval/main.go) · [路由报告计时](../../../example/decision/routing_eval/report.go)
- **费用。** 每成功任务成本用**同一任务组全部试验的总成本 ÷ 达到业务成功终态的试验次数**。成功数为零时单列总消耗和各状态数量。供应商的提示缓存按实际计价，离线重放或暖预测缓存命中单列。本地可验证判分、隔离和回执，真实事故准确率、计费及目标后端可用性各自验收。 [现行设计决定](design-decisions-20261201.md)

## 复查两份原稿和模拟记录

两个仓库同级检出时，从 crew-go 根目录可读取本次采用的原始版本。

```sh
git show cfc0970:doc/description/three-way-comparison/industry-survey-20261202.md
git -C ../agentDock show ed787eeb:doc/description/three-way-comparison/industry-survey-2026q4.md
git -C ../agentDock show ed787eeb:doc/review/crew-go-fixes-2026-10-11.md
```
