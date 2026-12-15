# 历史待办与 Issue 核验台账

逐条核验基线为 2026-11-16 的本地和远端 `test`（`e185749`）。独立 worktree 的 `fb1f22e` 含当时的三项 P1 修复，两者从 `552685b` 分开。A01 合并后已完成验证。[2026-11-17 合入 test 后的核验](#2026-11-17-合入-test-后的核验) 记录了之后的变更。GitHub 当前无开放 Issue，仓内编号见 [Issue 索引](../issue/issues.md)。

[现行优先级清单](todo.md)是选择下一批的入口。这里保留 ISSUE-01 至 ISSUE-99、同编号专题、最近复审及历史 TODO 的逐项证据。历史 TODO 的 490 条含主表 327 行、优先级快照 48 项，以及发布、测试、文档和其他章节 115 项。同一事项在不同快照里的记录仍可回查。行号对应 [TODO 快照](todo-history.md)或 `e185749` 的文件。

**证据口径**。以可达提交、当前生产路径和现存回归确认现行契约。只有历史结论或旧符号的记录保留为档案。导入文档中的部分短 SHA 在本地现有历史中无法解析，不能单独证明关闭。源码推导与本次实跑分别注明。本轮在基线复跑 `make test`，根模块、Redis、SQL 和 ZooKeeper 四组全部通过，另实测 ISSUE-24 的双槽存档问题。已有发布和凭据依赖用例的通过记录另列，现行发布、业务路由和 Claude 验收分别见 A02、A03 和 A06、A07、A15、Q08。

## 2026-12-11 十项模拟验收

从 `4b5d47f` 复测全部 10 项非 Claude 待办。以下样本、组织账号、额度、币种和业务成本均为演练设定。真实发布作业、业务样本和目标环境的验收条件保留在[待办](todo.md#外部验收条件)。

| 编号 | 演练和观测结果 |
| --- | --- |
| A02 发布候选 | 使用独立 SQLite 库模拟上线候选和回退。两次部署各自用同一旧问题 ID 完成一笔 1,250 分审批，清理各自的档，原库的挂起问题仍可读。Redis 旧键迁移通过 race。PostgreSQL 16.9 和 MySQL 8.0.35 各自在本机私有 Unix 套接字实例跑完 CI 同款集成 race，覆盖三种 pgx 模式和两种 MySQL 参数模式。[SQL 发布测试](../../sql/conformance_integration_test.go) |
| A03 路由门槛 | 三条独立标注的合成请求。演练门槛取首档承接至少 1/3、自动错路由为零、整次 P95 ≤ 100 ms 且计时覆盖 3/3。基础回放中阈值 0.9 承接 1/3、错路由为零、整次 P95 为 87 ms，通过。阈值 0.8 的自动错路由为 50%，拒绝。注入首档退避 2 秒并混入一条无整次计时的备选记录后，0.9 的末次调用 P95 仍为 87 ms，整次为 1,912 ms，覆盖 2/3，拒绝。本轮补齐了阈值表的整次计时和分母。[回放断言](../../example/decision/routing_eval/replay_test.go) |
| A09 组织入口 | TLS 反代按合成账号映射应用 owner 并覆盖传入 Cookie。向同一会话请求详情，匿名携带有效 Cookie 返回 401 且未触达应用，另一账号携带相同 Cookie 得到 404，所属账号得到 200 和正确会话。另跑了代理断流恢复、SSE 超时与 HTTP 冒烟。[入口用例](../../example/orchestration/plan_chat_web/server_test.go) |
| Q01 沙箱 | 用 macOS 受限子进程经 `NewBashTool` 实际执行探针。输入可读、写入被拒，连接正在监听的回环端口被拒；输出成功写满 1,024 字节，下一字节收到限额错误。子进程创建就绪标记后取消，进程退出并收回，工具返回取消错误。[Darwin 集成探针](../../sandbox/policy_darwin_test.go) |
| Q06 只读 RCA | 三种编排各查三组不同的已标注事故，根因、两条证据及读取来源均匹配，九次均无审批和写入。修正固定图把后续审批错误地当成证据顺序的判据。假设模型每次 500 ms、业务工具每次 120 ms，按调用数串行折算，固定图最大 860 ms，单 Agent 和委派各 2,360 ms。该口径用于比较调用量，实际并行耗时另行测量。[事故与判分](../../example/decision/trajectory_eval/orchestration_comparison_test.go) |
| Q12 外部写入与额度 | 由模拟下游在成功入队的同一 SQLite 事务内扣 1 单位，初始额度 1。首张工单已入队但本地未记句柄，原执行者断开后，重放返回原句柄并完成交付。第二张工单连试两次均被拒、无句柄、未交付，下游仍只有一次构建。补 1 单位后第二张才入队。已有回执保留、撤权与取消回归随全量执行。[额度与回执](../../sql/example/durable_job/workflow_test.go) |
| Q14 Code Mode | 对来源齐全、缺失、撤权等四组输入比较两种策略。在禁网、禁文件写入的 macOS 子进程内复跑只读模板用例，单条与批量都逐源鉴权。按实际调用次数折算，每次模型 500 ms 时，派发 100 ms 的场景单条/批量为 700/1,100 ms；派发 800 ms 时为 2,100/1,800 ms。短链保留单条读取，跨网关派发更贵时批量才在此模型中获益。[取证对照](../../example/decision/trajectory_eval/code_mode_test.go) |
| Q17 保留与导出 | 只导出指定 owner 和会话的消息 ID、角色，独立 SQLite 库按原顺序读回 23 条、共 4 页，正文、推理和邮件均被移除。源库删除 31 天会话，30 天边界保留，另一租户的同名会话 1,000 条保留。分页命中 owner/conv/id 索引。另用临时 SQLite 模拟 5 万行、冷热 49∶1，200 次冷租户分页逐行对照一致。有/无索引的查询 P95 为 29.5/70.6 μs，单事务写入 92.0/55.7 ms，库文件 12,260/11,148 KiB（本机单次观测）。[脱敏恢复与保留边界](../../sql/history_export_simulation_test.go) |
| Q18 Plan 与 Reflect | 三个库存任务，固定图与 Plan 均命中正确结果并读取相同步骤，固定图调用模型 0 次，Plan 分别为 2、3、3 次。Reflect 使用两轮预算，按订单及原始回执校验最终结果。一次通过、修正后通过、两轮仍无证据三种情况，最后一种转人工。假设模型 1 单位/次、复核 5 单位/次，三例成本为 1、2、7。若直接放行首稿且每次误放行赔付 20 单位，三例成本为 1、21、21。这是合成策略比较。[Plan 同题对照](../../example/decision/trajectory_eval/plan_comparison_test.go) · [Reflect 成本用例](../../example/tutorial/adv_08_reflect_agent_mock_test.go) |
| Q27 业务字段转换 | 模拟审批的 v1 整数分转换为 v2 币种和最小单位对象，再反向转换。从独立库用原问题 ID 续跑真实图，两版交付相同金额，原始快照保留。美元或缺失金额的 v2 拒绝回退，目标库保持空档。[可逆迁移与拒绝用例](../../sql/workflow_migration_simulation_test.go) |

复跑全部模块和示例使用 `GOFLAGS=-count=1 make test-all`。macOS 子进程探针另跑 `go test -race -tags=integration -count=1 -run '^TestSimulationLocalSandboxPolicy$' ./sandbox`，需要系统的 `sandbox-exec` 和 Python 3。无缓存全量通过，默认跳过 15 个可选真模型用例。两个路由和编排评测包、Plan Web、教学包、SQL 定向回归及沙箱探针均通过 race。Plan Web mock 冒烟通过，嵌套存档恢复 12/12 通过。业务模拟使用本地模型替身。供应商实测沿用[上轮记录](#2026-12-10-十项待办复测)。

## 2026-12-10 十项待办复测

从 `ec07a2c` 复测。以下保留每项已经观察到的结果，以及完成业务或部署验收还需的输入。

| 编号 | 本轮实测 | 关闭条件 |
| --- | --- | --- |
| A02 发布升级 | 以非 UTF-8 临时库模拟 pgx 拒写时，发现存档一致性套件会忽略后端错误并触发空指针。修复后同一配置定位到原始写入错误及存档槽；缺档、读失败和删除后的查询错误也能正确报错。PostgreSQL 16.9 的 UTF-8 实例通过 CI 同款 race 套件，覆盖三种 pgx 模式。Redis 旧键迁移重复两轮通过。MySQL 8.0.35 同款集成 race 通过，覆盖驱动预处理和参数插值两种配置。 | 取得发布候选 SHA 对应的 GitLab 作业结果，使用目标后端现存挂起档演练升级和回退。[发布清单](../release/next.md) · [存档错误回归](../../compose_v2/checkpointer_conformance/failure_test.go) |
| A03 路由接管 | 新增四条合成话题切换输入。百炼决策、Qwen 分类、实际级联经 OnePaaS 均为 4/4，12 条预测均通过离线回放。发现纯中文样本只选英文条件时会用空报告覆盖上一轮，已修复并验证混合语言条件仍能产出中文结果。 | 业务方提供脱敏请求、人工主意图标签（含多意图分歧）及可接受的错路由率、承接率和端到端 P95。[回放回归](../../example/decision/routing_eval/replay_test.go) |
| A09 Plan Web | 客户端仍在线时，首次查询挂起索引和阻塞的 SSE 刷新原先能超过服务端请求时限。修复后首次查询受工作期限约束，健康连接能收到错误及 `done`。回环 HTTP/1.1 和 HTTP/2 停止读取 14 MiB 响应时，两种连接均按上游期限结束该请求，HTTP/2 后续请求能复用原连接。 | 在目标 ingress 验证组织账号与会话归属、代理缓冲、超时配置及断流恢复。自定义 HTTP 中间件须支持写时限或暴露底层 writer。[恢复边界](../issue/issue-90-plan-chat-web-lifecycle-prod.md#恢复边界) |
| Q01 沙箱 | 真实本地子进程的 stdout、stderr 和退出码 7 经框架工具返回。另在进程已启动后取消，实际回收子进程，调用方收到取消错误。此前已验证本机只读文件、网络和文件大小限制。 | 指定部署使用的沙箱后端及网络、挂载和配额策略，在该后端核对进程终止和资源回收。[沙箱契约](../v2/sandbox.md) |
| Q06 只读 RCA | 本地复跑故障及相似健康数据源，OnePaaS 上五个合成事故与三种编排的 15 组对照均通过。 | 提供脱敏事故、标注根因和获准只读的数据源，以错误归因率和调查时长验收。[编排对照](../../example/decision/trajectory_eval/orchestration-results.md) |
| Q12 业务写入 | 在同一 SQLite 扫描批次中放入一张错配回执和一张已完成回执。连续两次扫描均报告错配，正常工单交付原结果，错误工单保持未交付。重复三轮 race 均通过。 | 提供真实下游的幂等键、完成与取消回执、回执保留窗口，以及计量单位和额度耗尽策略。[外部作业回归](../../sql/example/durable_job/workflow_test.go) |
| Q14 Code Mode | OnePaaS 在数据齐全、缺失、撤权场景下对照逐次读取和批量读取，8/8 通过。撤权时两种模式各检查两次来源、拒绝一次。 | 提供有代表性的多工具业务轨迹和实际隔离后端，按相同授权、时延与调用成本判定收益。[试点结果](../../example/decision/trajectory_eval/code-mode-results.md) |
| Q17 数据保留与导出 | SQLite 写入两个 owner 的同名会话，各 1,000 条。快照后分页导出，每页 37 条，第一页后又向源库追加一条。28 页完整读回原会话的 1,000 条，顺序无误；源库最终 1,001 条，独立快照仍为 1,000 条。 | 确定保留期限、导出目的地及脱敏规则，提供实际读写分布来测索引和清理成本。[历史查询](../../sql/history.go) |
| Q18 Plan 与 Reflect | 本地对相同库存任务比较固定图与 Plan 的结果和工具步骤。OnePaaS 编排对照覆盖单 Agent、固定图和受控委派。OnePaaS 上 Plan 与 Reflect 两项教学用例也均通过，覆盖规划和评审流程。 | 提供代表性任务、人工评分细则、人工复核与误放行成本，用来决定哪些任务启用 Plan 或 Reflect。[同题对照](../../example/decision/trajectory_eval/plan_comparison_test.go) |
| Q27 业务状态迁移 | SQLite 模拟 v2 审批挂起后回退到 v1。缺少 v2 工厂时返回 409，原问题仍待答，业务执行零次。补回 v2 工厂后原审批只走一次 v2，回退后新建任务只走一次 v1。三轮 race 均通过。 | 提供首对真实的新旧状态结构、字段转换与回退要求，随后验证转换后的业务结果。[版本绑定回归](../../sql/agui_workflow_version_test.go) |

无缓存 `make test-all` 通过。默认配置跳过的 15 项可选真模型用例另在 OnePaaS 原网关实跑，12 项教学和 3 项合成对照全部通过。路由和 Plan Web 两个变更包通过三轮 race 及 vet，Plan Web mock HTTP 冒烟通过，嵌套恢复冒烟通过 12/12。

## 2026-12-09 非 Claude 待办复核

从 `12be31f` 复核 12 项含非 Claude 工作的编号。下表记录本轮实跑。A06、A15、Q08 和 A07 的 Claude 部分暂缓。

| 编号 | 本轮结果 | 仍需外部提供 |
| --- | --- | --- |
| A02、Q27 | PostgreSQL 16.9 的三种 pgx 模式和 MySQL 8.0.35 的两种参数模式，均在私有 Unix 套接字上的临时实例通过 CI 同款 race 套件。两库都覆盖有版本和无版本的旧审批，缺旧工厂时原档保留，补回后只执行旧分支，新任务走新版本。Redis 旧键迁移另通过定向 race。 | 发布 SHA 的 GitLab 作业结果、部署使用的存量挂起档，以及 Q27 首组业务状态结构和回退要求。[集成入口](../../sql/conformance_integration_test.go) · [版本回归](../../sql/agui_workflow_version_test.go) |
| A03 | 百炼决策模型、Qwen 分类器、两者的级联通过同一 OnePaaS 网关评测。三个单意图合成样本共九条预测全部命中标签，清空网关密钥后九条均可离线回放。另给出同时寄件和退款的请求，在阈值 1 时首档置信度 0.04，实际升级至 Qwen，输出 `shipping`，预设标签为 `refund`。这条记录用于核对升级和错路由计分。 | 业务脱敏样本、人工标签及部署门槛，尤其是多意图分歧如何计分。[网关评测命令](../v2/route-decider.md#用外部业务样本复测) |
| A05、A07 | A05 用 OnePaaS 的 `qwen3.8-max` 重跑，工具互通、流式 artifact 和远端挂起补答三段通过。A07 的 OnePaaS Qwen 与官方 DeepSeek 已于同日通过四轮回放和中途关流。 | 12 月 10 日按项目验收口径确认 A05 关闭，A07 仅余暂缓的 Claude。六个候选的 HTTP 403 属于 DashScope 直连实测。[A07 官方与网关记录](#2026-12-09-a07-官方端点验收) |
| A09 | 请求仍在线时模拟代理写入失败和刷新失败，两种情况在修复前都无法及时停止续跑。修复后均等待执行结算、释放任务租约，随后按剩余存档恢复成功。另通过 HTTPS 反代、背压终态回归及 Plan Web 的 HTTP mock 冒烟。 | 目标入口的鉴权、代理缓冲、写超时与故障恢复。代理持续阻塞且未报告错误时的时限由部署验证。[断流回归](../../example/orchestration/plan_chat_web/resume_disconnect_test.go) |
| Q01、Q14 | macOS 临时受限子进程经实际沙箱工具执行，只读源文件可读且拒绝写入，可写文件限长 1024 字节，本机回环连接被拒绝，在途进程取消后被回收。OnePaaS 的只读 Code Mode 两种读法通过 8/8 个合成用例。 | 选定的隔离后端、真实挂载和资源配额，以及代表性业务工具轨迹。[沙箱契约](../v2/sandbox.md) · [Code Mode 对照](../../example/decision/trajectory_eval/code_mode_test.go) |
| Q06、Q18 | 修复 RCA 示例把健康路由或备份文件匹配成故障来源。三个真实 BasicAgent 通过工具分别查询日志、表和代码，核对正确来源与相似名称的反例。OnePaaS 上单 Agent、固定图和受控委派的合成编排对照通过 15/15，本地另验固定图与 Plan 同题对照。 | 人工标注的事故和只读数据源、代表性任务、人审和误放行成本。[数据源回归](../../example/scenarios/scenario_fault_test.go) · [同题对照](../../example/decision/trajectory_eval/plan_comparison_test.go) |
| Q12 | SQLite 上工单接管和外部作业回归通过 race，包括提交后丢失回执、审批后撤权、迟到提交、重复通知、漏通知扫描和按原键取消。 | 下游真实幂等键与取消回执、保留窗口、实际计量单位与额度策略。[作业回归](../../sql/example/durable_job/workflow_test.go) |
| Q17 | MySQL 上将一条挂起审批及其会话历史用 `mysqldump --single-transaction` 导出并恢复到空库。恢复库用原问题 ID 补答，只执行一次，历史由一条变为两条，存档清空。回查源库仍保留原问题和一条历史。SQLite 的转存保留期和分页也已复测。 | 真实保留期限、导出目标、脱敏规则及索引负载。[存储验收](../../sql/microcompact_retention_test.go) |

无缓存 `make test-all` 通过，默认配置跳过的 15 个可选真模型用例已单独通过 OnePaaS 实跑，包含 12 项教学和 3 项合成业务对照，其中记忆更正对照通过 6/6。四个变更包全部通过 race 与 vet，嵌套恢复冒烟通过 12/12。本轮对 OpenAI 官方端点做了不携带密钥的连通性探测，TLS 握手未完成，未收到 HTTP 响应。该端点的模型用例待出口可用后复测。专用模型训练仍待积累带业务判分的失败轨迹。

## 2026-12-09 A07 官方端点验收

在 `334ac49` 上复跑合成算术用例。DeepSeek 与百炼各使用对应服务的密钥，分别直连官方 Chat Completions 端点。[四轮回放断言](../../example/model/thinking_smoke/replay_test.go) · [关流断言](../../example/model/thinking_smoke/close_test.go)

| 服务 | 请求与结果 | 剩余条件 |
| --- | --- | --- |
| DeepSeek | 请求模型为 `deepseek-v4-flash`，四轮响应均报告 `deepseek-flash`，均为 HTTP 200。前三轮开启 thinking，依次答出 9、18、13。第四轮发送 `thinking.type=disabled` 并携带前三轮的原始推理历史，终答为 39，本轮无推理内容。用例耗时 4.54 秒。另一次请求在首个推理片段后主动关流，HTTP 200，耗时 47.458 微秒确认请求取消、响应体释放，调用方上下文仍有效。 | 两项均通过。 |
| 百炼 | 第一轮依次尝试仓内 6 个 Qwen 候选，均返回 HTTP 403。最终服务错误码为 `AllocationQuota.FreeTierOnly`，未取得模型答复。 | OnePaaS 已完成两项 Qwen 验收。另有直连验收要求时，复测此端点需可用额度。 |
| Claude | 在进程环境、项目配置及本机 Claude 配置中未找到可用于官方端点的凭据，本轮发送 0 条请求。 | 凭据可用后验四轮签名回放、第四轮 thinking 配置和中途关流。已有两组本地对照。 |

另以默认本地配置运行 `GOFLAGS=-count=1 make test-all`，根模块、三个子模块和示例集成测试全部通过，15 个可选真模型用例按配置跳过。

同日又在 `08f578c` 上通过 OnePaaS 原网关复测百炼 Qwen。`qwen3.8-max` 的四轮回放耗时 9.21 秒，前三轮逐轮核对推理历史，依次答出 9、18、13。第四轮的请求保留前三轮历史并显式发送 `enable_thinking=false`，答出 39，本轮无推理内容。关流用例单独发出一条合成请求。客户端收到首个非空推理片段时主动关流，此时尚未收到正文或读到 EOF，297.125 微秒内确认请求已取消且响应体已释放，调用方上下文仍有效。[复跑命令](../description/testing-conventions.md#a07-四轮-thinking-回放)

Claude 官方回放与关流已有可直接运行的入口。本机未配置 `ANTHROPIC_API_KEY`，两项官方用例均跳过。用本地 Messages SSE 服务执行相同断言，Haiku 和 Opus 的第四轮分别验证了关闭 thinking 和隐藏文本保留签名，独立关流也通过。临时改错历史签名、改错第四轮 display、撤掉主动关流，三项对照分别在第二轮、第四轮和等待响应体释放时失败。冒烟包连续三次通过 race。无缓存 `make test-all` 通过，默认配置跳过 15 个可选真模型用例。[Claude 复跑命令](../description/testing-conventions.md#a07-claude-官方端点)

## 2026-12-09 A07 Claude 本地验收

同一 BasicAgent 在同一会话运行四轮，终答依次为 9、18、13、39。本地 Messages 服务发送带不同签名的 SSE 块。测试在实际请求体中逐轮核对历史消息、块顺序、签名原值以及绑定的 system 与 tools 前缀。第四轮结束后，测试从历史库取回整段对话，经本地计数端点核对最终块。[回归用例](../../model/anthropic/thinking_rounds_test.go)

| 模拟模型 | 第四轮发出的 thinking 配置 | 第四轮存入历史后回放的内容 |
| --- | --- | --- |
| Opus 5.5 | 保持 `adaptive`，将 `display` 改为 `omitted`，保留前缀校验 | thinking 文本为空，原签名和答复文本保留 |
| Haiku 5.5 | 显式 `disabled`，移除 `display` 和 `block_binding`，四轮 effort 均为 `high` | 只有答复文本 |

单独的关流用例让服务端发出第一个推理增量后等待。消费端关闭 reader，服务端观察到断连，流的终态为 `schema.ErrStreamCanceled`，调用方上下文仍有效。三次临时反例分别改错签名、撤掉第四轮配置、撤掉主动关闭，相应用例分别在第二轮、第四轮和等候断连时失败。正常版本在 race 检测下连续通过 20 次。[本地复跑命令](../description/testing-conventions.md#a07-claude-本地签名回放与关流)

`GOFLAGS=-count=1 make test-all` 通过，默认配置跳过 15 个可选真模型用例。`go vet ./model/anthropic` 通过。

## 2026-12-04 A07 OnePaaS 四轮验收

在 `9e304d0` 上用 `TestSmoke_ThinkingReplay` 向 OnePaaS 发送同一段对话的四条合成算术请求。四轮响应均报告模型为 `qwen3.8-max`，用例耗时 10.10 秒。每次发送前，测试核对 HTTP 请求中的 `enable_thinking`，并逐条比对历史正文与先前响应的 `reasoning_content`。[验收入口](../../example/model/thinking_smoke/replay_test.go) · [复跑方式](../description/testing-conventions.md#a07-四轮-thinking-回放)

| 轮次 | 请求 | thinking | 终答 | 本轮返回推理内容 |
| --- | --- | --- | --- | --- |
| 1 | 从 7 开始加 2 | 开 | 9 | 有 |
| 2 | 上一轮结果乘以 2 | 开 | 18 | 有 |
| 3 | 上一轮结果减去 5 | 开 | 13 | 有 |
| 4 | 上一轮结果乘以 3 | 关 | 39 | 无 |

另行运行 `GOFLAGS=-count=1 make test-all` 通过，默认配置下跳过 15 个可选真模型用例。[A07 剩余范围](todo.md#p3--发布验收与待输入项)

### 推理中途关闭流的本地复核

本地 TLS 服务发出推理增量后保持连接，客户端主动关闭 reader。HTTP 请求随即取消，响应体释放，服务端观察到断连。直接返回正文，以及响应体已读到 EOF 后才取消请求，均未通过验收。临时移除主动关闭操作后，同一正例在 3 秒后因响应体仍打开而失败。恢复后，关闭流与四轮回放的本地回归在 race 检测下连续通过 20 次。[验收入口与反例](../../example/model/thinking_smoke/close_test.go) · [真模型复跑命令](../description/testing-conventions.md#a07-推理中途关闭流)

最终版 `GOFLAGS=-count=1 make test-all` 通过，包含关闭流的正反例，默认配置跳过 15 个可选真模型用例。冒烟包的 `go vet -tags=integration` 通过。

### OnePaaS 真模型推理中途关闭流

在 `575f59d` 上运行 `TestSmoke_ThinkingClose`。测试向 OnePaaS 原网关发出 1 条合成算术请求，请求模型为 `qwen3.8-max`，开启流式与 thinking，输出上限 512 token。收到首个非空推理片段时尚未收到正文或结束原因，消费端随即调用 `reader.Close()`。从调用到确认 HTTP 请求取消并释放响应体耗时 218.959 微秒，当时响应体尚未读到 EOF，调用方上下文仍有效。整个用例用时 1.79 秒。供应商后台停止生成的时刻和账单需要服务端记录核实。[验收断言](../../example/model/thinking_smoke/close_test.go) · [复跑方式](../description/testing-conventions.md#a07-推理中途关闭流)

同一轮另以默认本地配置运行 `GOFLAGS=-count=1 make test-all`，根模块、Redis、SQL、ZooKeeper 子模块和示例集成测试全部通过。15 个可选真模型用例按配置跳过。

## 2026-12-03 供应商用量与流结束标记

基于 `b68416b`，在本地 HTTP 服务回放合成 JSON 和 SSE，使用真实客户端解码。

| 范围 | 旧版复现 | 修复后的结果 |
| --- | --- | --- |
| A06、A15 的用量回执 | Claude 生成和流式响应即使省略 `usage` 也会交出一份零用量，拒答亦如此。后续流帧只补缓存写入时，原本的 9 个输出 token 被清零。 | 未报告时回执为 nil，明确报告零时保留回执。分帧报告的 10 个输入、4 个缓存读取、3 个缓存写入和 9 个输出最终合计 26 token，其中 2 个 thinking 已计入输出。拒答保留同一回执及原始错误。缓存冒烟在缺少回执时能指出缺测。[Claude 回执回归](../../model/anthropic/usage_receipt_test.go) |
| A07 的兼容流结束标记 | 允许省略结束原因的客户端收到 `[DONE]tail` 会提前交付部分正文。 | 仅整帧匹配的结束标记生效。结束原因之后的损坏帧不会截掉后续的 5 token 回执和服务错误。[Chat Completions 回归](../../model/openai/stream_completion_test.go) |

旧版和修复版使用同一组报文对照。修复版的 `make test-all` 在默认配置下通过，15 个可选真模型用例跳过。Anthropic、OpenAI 兼容层、Qwen、DeepSeek 和可观测性包通过 race。另行使用本仓凭据调用 OpenAI 官方 Chat Completions 流式冒烟，服务端返回 HTTP 403 `unsupported_country_region_territory`。Claude 的缓存和 thinking 计数实机入口都因缺少 `ANTHROPIC_API_KEY` 跳过。供应商实际 SSE 间隔、计费行为和隐藏 token 仍见[当前待办](todo.md)。

## 2026-12-03 A05 OnePaaS 补验

在 OnePaaS 的 `qwen3.8-max` 上运行五个独立入口。各入口使用合成请求、本机 A2A 服务及确定性工具。表中用量取自本轮服务返回的回执。

| 冒烟 | 核对结果 | 模型调用 / 用量回执 | 输入 / 输出 token |
| --- | --- | --- | --- |
| 四层 Plan | chat → planner → worker → A2A 远端，工具实际执行一次，worker 成功收到代号，终答给出 `SECRET-7741` | 8 / 8 | 3991 / 182 |
| 六种编排 | Parallel 两支各取回自己的 `SECRET-7741`、`SECRET-9152`。Loop 两轮各执行远程查询。Routing、Reflect、Handoff、Graph 各完成一次查询，Routing 的天气工具零执行 | 26 / 26 | 9316 / 374 |
| Skill Action | `inventory.get_stock` 实际查询 `SKU-7788` 一次，模型收到配对的回执并答复 237 件 | 2 / 2 | 1382 / 78 |
| 工具审批 | 批准后模拟删除 `logs` 执行一次并返回 88 行。拒绝后 `events` 工具零执行，后续模型调用收到拒绝回执 | 4 / 4 | 1793 / 182 |
| 存档恢复 | exit、sync、async 各写入 0、4、4 次，成功后均无残留。注入中途存档再显式 Resume，模型调用从 2 次降至 1 次，答案仍为 `ZephyrNine` | 9 / 9 | 2745 / 96 |

原冒烟会把一条并行分支执行两次、另一条零次判为通过；库存工具接受错误 SKU，且并发写标志能触发 race。原 A2A 矩阵完成 26 次调用仍显示零用量。现有回归分别核对每个分支或轮次的工具执行、调用 ID 与回执配对、完整代号或独立数值。上一轮的 Basic、Sequential/HITL 加上本轮的 Plan 和六种编排，覆盖九种编排与 A2A 的组合。百炼官方直连上次返回 HTTP 403 `AllocationQuota.FreeTierOnly`，待恢复额度。[复跑步骤](../description/smoke-test-recipes.md) · [现行待办](todo.md)

无缓存 `make test-all` 通过。OnePaaS 上 12 项教学和 3 项业务对照全部执行，集成测试报告 0 项跳过。业务对照的编排、Code Mode、记忆纠错分别有 15、8、6 条通过记录。补入存档拒写与 Plan 错误代号的负对照后，四个模块的默认测试又完整通过一次。变更包通过 race 和 vet 检查。

## 2026-12-03 两日优化复审

审计范围为 12 月 2–3 日从 `3e49c0c` 之后到 `e42a338` 的 13 个提交，共 54 个文件。可执行改动涉及 SQLite 工单示例、路由评测、统一报告、三项业务对照、教学和 A2A 冒烟。以下均已用反例复现并修复。

| 范围 | 复现与回归 |
| --- | --- |
| 工单接管与取消 | 原提交已发出但下游尚未入队时，接管者查不到句柄，可以完成本地取消，迟到请求却仍然创建构建。现在下游按原幂等键原子登记取消，已有工单同时核对输入和句柄。用两个 SQLite 宿主分别验证主动取消与超时，迟到请求均创建零份构建，另一键上的同输入仍可提交。生产接入需确认下游支持这一操作，并将取消记录保留到在途请求及重试过期。[双宿主回归](../../sql/example/durable_job/workflow_test.go) |
| 路由评测 | 外部分类器的候选声明顺序会改变提示词，旧缓存却仍命中。现在外部 Qwen 与级联指纹带顺序。模型退到保留兜底分支时，轨迹成功数由 1 降为 0。重复的系统或条件在首次派发前返回错误，原反例会发出 4 次模型请求。[顺序和兜底回归](../../example/decision/routing_eval/routing_trace_internal_test.go) · [重复配置回归](../../example/decision/routing_eval/dataset_test.go) |
| 教学图与计划 | Graph 曾把 `ANSWER: 15` 判作 2 + 3 的正确结果。Plan 曾将不带角色的单行文本交给默认执行者并通过。现在核对完整整数、计划中的 4–6 步、声明的角色以及各步实际执行者和交付内容。错误计划在调用任何执行者前被拒绝。[Graph 回归](../../example/tutorial/adv_09_graph_agent_test.go) · [Plan 回归](../../example/tutorial/adv_07_plan_agent_mock_test.go) |
| 实验截止 | 三项对照曾将超过 120 秒才返回的成功写为原始通过，而统一报告已将其记为超时。现在共用截止判定，保留实际耗时、用量与错误。提前取消时仅计到实际观察点，仍可识别迟到的供应商拒绝并停止后续请求。[截止回归](../../example/decision/trajectory_eval/comparison_score_test.go) |
| 离线账单 | 旧格式导入会静默丢弃后来补录的实付金额和已报告的缓存分档。实付 0.25 曾汇总成零条已知账单。现在保留实际金额、可核实的缓存读写量及取消状态，区别零金额和缺测，负账单会报错。原始归档的 24 条 Code Mode 和 18 条记忆纠错数据已核对。[归档回放](../../example/decision/eval_summary/main_test.go) |

**模型服务复核。** A05 使用 AgentDock 中已配置的对应凭据，各自连接原服务。OnePaaS 上的 `qwen3.8-max` 完成 A2A 注册发现与工具交付、流式正文和按原问题补答三段。百炼直连返回 HTTP 403 `AllocationQuota.FreeTierOnly`。OpenAI 官方端点上轮实测的 TLS 握手 EOF 和地区限制仍保留为独立记录。[模型配置](../description/testing-conventions.md#使用-openai-和-onepaas-跑真模型用例) · [OpenAI 记录](../../example/decision/trajectory_eval/orchestration-results.md#2026-12-03-复核)

**验证结果。** OnePaaS 配置下关闭 Go 测试缓存运行 `make test-all`，59 条包测试结果通过，15 项真模型用例（12 项教学、3 项业务对照）全部执行，0 项跳过。收紧验收后的 Plan 真模型用例另行通过。最终代码在默认配置下也通过无缓存全量测试，15 项可选真模型用例按配置跳过。工单示例跑了 3 次整包 race，路由、统一报告、教学和轨迹验证也通过相应的 race 与 vet。针对模型流中断的对照中，三次失败仍累计报告了 21 个输入和 6 个输出 token。

## 2026-12-01 设计定案

原 Q05、Q11、Q13 已结案。Q01、Q06、Q12、Q14、Q17、Q18、Q27 保留需要业务或环境输入的后续项。下方旧快照保留当时状态。[逐项决定、对照依据和复跑入口](../description/three-way-comparison/design-decisions-20261201.md)

## 2026-11-27 压缩备忘与模型回放

Q08 本地子项以 `be1ea7a` 为基线。用 Claude HTTP 桩生成带签名的历史工具调用和配对结果。BasicAgent 保留该工具组并折叠独立旧轮时，钩子第二轮删去回放标注，旧备忘仍把签名带进实际请求。修复后备忘按当前 Claude 内容快照和 OpenAI Responses 回放项校验。删除或替换回放数据时重新计算。只变化测试标注的对照组继续复用备忘，归档只写一次。历史工具配对及当前工具结果都留在请求里，实际工具执行一次。新版回放指纹在原 `Anchor` 字段编码，存档沿用原 channel 类型。回归覆盖序列化后旧快照、旧摘要的复用判定，以及 AG-UI 从实际旧存档续跑的工具配对。 [Claude 请求回归](../../model/anthropic/compaction_memo_test.go) · [备忘回归](../../agent_v2/compaction_memo_replay_internal_test.go) · [AG-UI 旧档回归](../../agui/soft_landing_recovery_internal_test.go)

## 2026-11-26 Plan Web 成功终态的故障恢复

以 `9f5bae9` 为基线。使用实际 Plan Web 入口、Redis 桩及带工具调用的模型替身，在清档完成后拒绝写入会话状态。旧版的另一个实例只看到 `running`，根档已经删除。修复后宿主在租约内先持久化成功凭据与会话终态，再清理存档并确认。回归覆盖 Run 与 HITL Resume 的终态拒写、已提交后的确认丢失及清档完成后的确认拒绝。另一个实例可确认成功状态和历史计数，完成补清后开始终态保留期。各场景实际工具调用一次。 [故障恢复回归](../../example/orchestration/plan_chat_web/completion_recovery_test.go)

## 2026-11-26 Plan Web 与 thinking 本地验收

**A09。** 以 `c417934` 为基线。在 Plan Web 的生产 Agent 入口用流式模型桩发送 512 个增量，writer 开始消费前队列已满。旧版在成功及挂起时都丢了结果和 `done`。修复后先发送已排队的进度，再发送完整答复或带待答 ID 的挂起事件及 `done`。HTTPS 反代试验也复现了错误 Cookie 查询的 404 缺少缓存控制。会话错误响应补上 `no-store`。两个 CookieJar 验证隔离，推进 Redis 桩时钟验证挂起后跨 TTL 续跑及终态过期。 [SSE 回归](../../example/orchestration/plan_chat_web/sse_internal_test.go) · [反代回归](../../example/orchestration/plan_chat_web/server_test.go)

**A07。** Qwen 和 DeepSeek 客户端通过 HTTP 桩发送真实 JSON 请求。BasicAgent 的三轮推理和第四轮关闭 thinking 复用同一历史，桩逐轮核验已聚合的推理内容和开关字段。另在只返回推理增量时关闭 reader，桩收到请求取消。 [推理回放回归](../../agent_v2/thinking_replay_http_test.go)

## 2026-11-26 待答输入与压缩备忘

以 `0534d11` 为基线。BasicAgent 实测，在运行中补充的输入之间插入框架提醒和 system 消息时，AutoCompact 和可取回折叠都会丢失较早补充及其引用的工具配对。仅剩受保护前文时，AutoCompact 也曾把保留起点挪到末尾框架提示，摘要了未回答的输入。三层压缩共享最近业务组的判据，自动压缩在容量兜底后应用待答边界。独立复审复现了插话与工具调用、结果同组时整组被误摘要。按消息顺序判断有没有模型回应，并以已回应输入做对照。迟到工具回执隔开多条待答消息时，三层压缩继续保留待答前缀与跨组工具配对。 [保留边界回归](../../agent_v2/autocompact_pending_tail_test.go)

另一个 BasicAgent 回归在两轮之间移除框架提醒标记，保持原消息 ID 与正文。旧备忘仍遮住变为用户输入的消息。新指纹记录实际分类，后续送模根据本轮输入重新决定折叠。 [备忘失效回归](../../agent_v2/context_recovery_test.go)

## 2026-11-26 上下文恢复的工具配对

以 `f3dd8d2` 为基线。生产 BasicAgent 在模型钩子把两个历史工具结果合并为一条消息后，旧判据只读取第一个结果块，完整旧组无法折叠。另一组回归复现一次结果覆盖两个同 ID 声明、跨任务或成员配对、误归档孤儿结果。

独立复审还复现了复用 ID 时逐组匹配把前组回执归给后组。修复在完整送模视图中确定配对，再核对候选组内每个声明和结果。配对跨组时，两边保留在当前视图。归档清单按块列出结果。生产回归从历史查到两条独立结果，通过实际 `read_context` 读到了合并消息中的第二个结果。独立探针通过存档序列化和重建 agent 验证冷续跑，同一定位符只归档一次，两项原文均可取回。 [生产链路](../../agent_v2/context_recovery_test.go) · [配对反例](../../agent_v2/context_recovery_internal_test.go)

## 2026-11-24 嵌套挂起输入恢复

Q13 子项以 `7fc5abf` 为基线。用实际父子 GraphAgent 模拟历史写入失败，首次挂起时历史缺少原输入。父图两次补答后，子图产出仍使用存档中的首次输入，历史却只有答复。历史中每次重造的消息 ID 与子调用的稳定身份彼此独立。

边界保存首次实际入队并盖章的输入。BasicAgent 在前言记录过输入时，使用钩子改写后落历史的版本。续跑时按原历史分区、任务、成员和调用轨迹回查。查明记录缺失后使用原始快照补写。已提交但确认丢失的记录保持一份，回查失败时等后续恢复再次核对。冷恢复覆盖 BasicAgent 脱敏、工具实执行一次和原文不进入历史。分区切换的独立对照确认旧输入不跨分区补记。存储仍按实际追加顺序保留审计记录，后续模型请求在已确认压缩边界后的历史中，将补写输入放回同一次调用的工具声明之前。真实模型替身回归覆盖成员和共享改写视图。定向核对更早页是否含同调用记录，分页截窗与全读后截窗对照一致。L579 的多轮补答重复写入在旧版已修，本次补上写入失败路径。[故障与冷恢复回归](../../agent_v2/nested_input_recovery_test.go) · [边界契约](../description/three-way-comparison/conversation-history.md)

工作树通过禁用测试缓存的四模块全量测试、五包竞态、覆盖率门禁及 `make vet`。嵌套冒烟通过 12/12，Plan Web 验证 SSE 挂起和补答及 HTTP 终态，A2A HITL mock 通过。教学集成 9 项 mock 通过，12 项真模型按范围跳过。编排断路器的半开时序断言在并行竞态套件中失败，单独复跑整个编排竞态套件通过。

## 2026-11-25 Claude 压缩回放与输入计数

**Q08 的服务端压缩子项。** HTTP 桩提供两个有效摘要和一个后续空摘要。旧请求发送七条消息。修复后从最近的有效摘要发出四条，保持顶层 system、摘要后签名及同批工具结果。本地 HTTP 回归还核对了流式返回、存档 JSON 往返、编辑选项和缓存 TTL。[压缩回归](../../model/anthropic/compaction_test.go) · [官方回放约定](https://platform.claude.com/docs/en/build-with-claude/compaction-threshold#passing-compaction-blocks-back)

以 `6d34025` 为基线，HTTP 400 与 SSE 超窗回归都复现了一次无效重试，裁掉的历史位于摘要之前。修复后两条路径各发送两次请求并获得最终答复，摘要、签名、工具结果和 system 均可从请求体核对。摘要后已无可裁轮次时只发送一次。转存索引和原始 API 错误有定向回归。另复现 `ExtraBody` 或 SDK 选项改写消息时的摘要校验，使用 SDK 透传选项的调用沿用通用裁剪。 [超窗端到端回归](../../model/anthropic/reactive_window_test.go)

**A15 的本地计数对照。** 计数请求验证恢复后的隐藏 thinking 签名、工具大整数、按次选项及限流错误，与生成请求的输入投影一致。带凭据的对照用例已可编译，服务端计数和实际计费用量仍待验收。 [HTTP 回归](../../model/anthropic/token_count_test.go) · [真模型对照](../../example/model/anthropic_smoke/anthropic_smoke_test.go)

## 2026-11-25 超窗重试的当前轮边界

以 `2e10b1e` 为基线，生产 BasicAgent 执行两次工具后报超窗。旧策略在重试中丢失了本次提问及第一批工具往返。旧策略也会留下当前受保护轮之前的唯一可裁旧轮，并在尾部有多条补充时丢失最近工具往返。

先按当前用户请求和最近业务轮确定应保留的组，再从剩余候选中按超量或比例裁剪。修复后，两步工具均执行一次，重试保留本次提问和两组配对结果。插话、闸门反馈和 system 继续按序传给模型；超窗提示在多次重试间保持框架消息身份。独立复审复现了旧索引删后原样补回导致第二次重试停止的问题。先提取已有索引再裁剪，重建时合并新旧引用。 [回归](../../agent_v2/reactive_boundary_test.go)

## 2026-11-24 钩子链上下文隔离

Q22 以 `5fe969b` 为基线。BasicAgent 处理第二个请求时，前置钩子返回第一个请求的 ctx，后续嵌套钩子实际读到第一个 Owner。低阶图也复现后续钩子读到外来 Owner 和任务 ID，同时丢失 deadline。两个回归在基线上失败。

复用同一采纳机制，按回调恢复当前执行范围。合法派生的应用值及环境仍能传给下一跳。修复后，BasicAgent 的两个请求各自获得正确的派生 Owner，低阶图节点在当前任务中收到后续钩子设置的环境。[BasicAgent](../../agent_v2/hook_chain_context_test.go) · [低阶图](../../compose_v2/hook_chain_context_test.go) · [公开契约](../v2/hooks.md)

工作树四模块全量测试、七包竞态、覆盖率门禁、嵌套 12/12、Plan Web SSE 与 A2A HITL mock 冒烟均通过。教学集成 9 项 mock 通过，12 项真模型按范围跳过。

## 2026-11-24 本地待办续做

以 `05f5bb9` 为基线。真模型、业务标注数据及发布环境验收继续由各自待办追踪。

| 事项 | 结果 |
| --- | --- |
| A18 | 两个历史键各 255 个 ASCII 字符或各 255 个四字节字符，单字段和同时达上限均可区分、读取和续翻页。通过 PostgreSQL 16.9 的三种 pgx 模式及 MySQL 8.0.35 的预处理和插值模式。自定义续跑及工作流版本回归通过，真模型候选并入 A05、A07。[长键回归](../../agent_v2/history_conformance/cases.go) · [自定义续跑](../../agent_v2/enter_resume_internal_test.go) |
| Q02 | 非终局的子档身份冲突优先报告存档失败，父档里已提交的健康兄弟问题仍可按原会话和父 namespace 补答。释放冲突槽后原分支可继续，工具效果各一次。普通写盘失败终局清档。清理事件报告已删存档数。[回归](../../compose_v2/fanout_checkpoint_recovery_test.go) · [退出契约](../v2/channel-engine.md#74-fan-out-失败语义表) |
| Q03 | MicroCompact 支持可选 TTL 和结构化读回。SQLite 闭库重开后，永久记录和临时记录均可读，过期记录按数据库时钟隐藏。不支持 TTL 的后端退回纯占位符。永久键保持原形式，由应用管理回收。到期后的 12 路并发仅补写一次。[转存回归](../../sql/microcompact_retention_test.go) |
| Q07 | 真实 Reflect 和 Plan 的回归确认只补回保留产出对应的输入。SelfOnly、Raw、Rewrite 的跨页视图保留顺序，停止于已验证的摘要边界。SelfOnly 继续按成员归属过滤。[编排回归](../../agent_v2/history_invocation_window_test.go) · [分页回归](../../agent_v2/history_invocation_paged_test.go) · [压缩边界回归](../../agent_v2/history_invocation_boundary_internal_test.go) |
| Q09 | `AgentAsTool` 默认将服务端普通失败映射为固定说明。路由未决保留稳定提示，原有中断、取消及存档控制流保持可判定。业务通过 `WithAgentToolErrorMapper` 提供公开文案。[工具回归](../../agent_v2/agent_tool_test.go) |
| Q10 | ReactiveCompact 直接处理本轮已应用 MicroCompact 和 AutoCompact 的模型视图，保留已有摘要及受保护组。在失败重试里继续收缩可裁剪组。摘要生成仍由 AutoCompact 负责，重试视图仅在本轮使用。[重试回归](../../agent_v2/compaction_pattern_test.go) · [压缩实现](../../agent_v2/reactive_compact.go) |
| Q15 | 保留实际 diff 的注释校验和复现导向的回归。公开契约用 godoc 核对，行为断言跟随受影响生产路径。全称 AST 及 golden 门禁按新的可复现需求立项。[协作规约](../../AGENTS.md) · [注释校验](../../.claude/skills/comment-audit/SKILL.md) |
| Q16 | 检查普通运行、载入失败、版本冲突、钩子相位和嵌套重放后，保留各编排入口。业务重复发起相同子调用时保持顺序，条件性改序时显式提供调用键。共同任务校验及相位 helper 继续复用。[任务范围](../../agent_v2/task_scope_test.go) · [嵌套调用](../../agent_v2/run_subagent.go) |
| Q19 | 固定图和每轮重规划都达到 45/45，实际工具调用顺序均正确。已知分支用固定图，保留 Plan 在每次新产出后重规划的契约。通用同批依赖和动态并行需有独立工作负载。[同任务对照](../../example/decision/trajectory_eval/plan_comparison_test.go) |
| Q20 | 审批绑定到已选且可派发的步骤，复用 `ExecInputBuilder` 调用 `Ask`。重规划继续按各次决定校验，沿用步骤寻址答案。[步骤审批](../v2/hitl-resume.md) · [生产回归](../../agent_v2/callback_error_test.go) |
| Q23 | AG-UI 的 context 和 state 位于本轮用户数据视图。指令权威由服务端配置，客户端不能提升这两类数据的角色。[用户数据回归](../../agui/history_owner_test.go) · [指令回归](../../agui/caller_history_test.go) |
| Q24 | 框架自动记忆沿现有固定键维护写入身份，新增业务覆盖规则按应用契约选择。读取时过滤非合规 Store 的越界结果，配额由 Store 的查询契约负责。[过滤回归](../../agent_v2/store_memory_error_propagation_test.go) |
| Q25 | 软降落轮中确认被预算拒绝的调用跳过工具开始和结束钩子，历史仍持久化与声明配对的失败结果。框架配置的结构化收尾照常执行。轮次耗尽沿用现有错误和单次收尾预算。原版已展示的 AG-UI 调用续跑时按原 ID 交付一次拒绝结果。[预算回归](../../agent_v2/soft_landing_test.go) · [升级回归](../../agui/soft_landing_recovery_internal_test.go) |
| Q01、Q11、Q14 | 两个同名 Handoff 成员共用 MCP 目录，只获得各自允许的检索候选。A 的长期批准不会令 B 跳过审批，B 拒绝时工具只实际执行一次。只有显式信任只读提示时才免于相应审批。新版和 `05f5bb9` 的旧版挂起档均通过三类冷恢复对照。[委派与续跑回归](../../agent_v2/tool_search_member_policy_test.go) |
| Q12 | SQLite、PostgreSQL 及 MySQL 验证阶段进度在重报、补答、跨连接接手和终态时保持。跨主体、退出后的上下文和失租的 worker 不能继续写入。[进度回归](../../sql/background_progress_test.go) · [使用说明](../v2/durable-background-agent.md#阶段进度与证据) |

**Q19 样本。** 每种策略对三种分支各运行 15 次。工具、输入和产物检查共用。固定图不调用模型，Plan 使用生产 `NewLLMPlanner` 及本地模型替身，首仓命中需 2 次调用、回退或无库存需 3 次。估算输入和输出分别是 836/28 与 1283/48 token。耗时包含本地执行，不包含网络或模型服务时间。

| 库存路径 | 固定图 P50/P95（µs） | Plan P50/P95（µs） |
| --- | ---: | ---: |
| 首仓命中 | 27 / 219 | 109 / 489 |
| 第二仓命中 | 32 / 71 | 179 / 316 |
| 无库存 | 32 / 38 | 177 / 212 |

**Q17 查询计划。** PostgreSQL 16.9 本地合成 6 万行，1/5 的过滤字段是带引号的字符串，三个计划均返回相同的 27 行。无表达式索引的自定义计划扫描 6 万行，执行约 12.42 ms。添加 `(ns, CASE …)` 后，同一自定义计划约 0.28 ms。强制通用计划只使用 namespace 部分，检查 4 万候选，约 13.84 ms。结果用于识别参数化查询吞掉表达式索引收益的条件，部署索引选型与实际保留期仍需负载数据。[SQL 类型守卫](../../sql/dialect.go) · [剩余待办](todo.md)

工作树四个 Go 模块通过禁用测试缓存的 `make test-all` 和 `make vet`。教学集成 9 个 mock 通过，12 个真模型用例按本次范围跳过。10 个核心包均达到 75% 门槛，总覆盖率 87.9%。竞态检查覆盖 `agent_v2`、`compose_v2`、`agui`、`hook`、`mcp`、`sandbox`、`a2a/server`、`sql` 和工具结果适配层。嵌套冒烟 12/12，Plan Web mock 验证 SSE 补答及 HTTP 终态，A2A HITL mock 通过。[冒烟命令](../description/smoke-test-recipes.md)

## 2026-11-24 本地验收

| 事项 | 核验结果 |
| --- | --- |
| A08 | 慢存储下三个隔离的历史流各保留一份原问题，共享视图只写一份。Plan 拒绝不可派发的决定后，新决定需要重新确认。Reflect 保留已提交轮次。Toolkit 覆盖原生流、同步回退和空结果，实际 fallback 切换及扇出实例已核对到 span 和指标。[历史](../../agent_v2/history_slow_fanout_test.go) · [决策](../../agent_v2/decision_retry_identity_test.go) · [工具流](../../tool/stream_call_test.go) · [观测](../../observability/fallback_fanout_e2e_test.go) |
| A10 | MySQL 8.0.35 在预处理与客户端插值两种模式下准确区分最大 uint64 和相邻值。长小数和下溢按实际存储值筛选，写入 `1e400` 返回 3140 / 22032 并保留旧行及时间戳。PostgreSQL 16.9 的三个 pgx 协议均按 numeric 精度比较相邻整数和长小数。[MySQL 回归](../../sql/store_mysql_numeric_integration_test.go) · [PostgreSQL 回归](../../sql/store_postgres_numeric_integration_test.go) · [存储契约](../v2/store.md) |
| A11 | 从子 namespace 补答后冷恢复父图，可领取完整业务事件、原属历史和提交信号。父图重新递交答案只执行一次工具写入。按子图 namespace 订阅时，先看到子槽保存，再看到父图接管时的清理。两个事件钩子均抛出 panic 时，父图仍能交出结果并清空存档。覆盖兄弟、不同物理分区、条件否决、写回失败及旧档。区分独立非空根与真实嵌套调用。[父子续跑](../../agent_v2/direct_child_parent_resume_test.go) · [升级](../release/next.md) |
| A13 | 不可重做的生产步骤经子图或 Sequential 成员入口被否决、重试和续跑后仍只执行一次。调用方取消和软取消保留现场，后端自身超时按原策略处理。[引擎](../../compose_v2/entry_nonrerunnable_retry_test.go) · [编排成员](../../agent_v2/member_nonrerunnable_retry_test.go) |
| A14 | 父 BasicAgent 和低阶子图派发同名工具时，每张图记录自身工具的分类。未配置分类查询的子图使用默认类别。[工具分类](../../agent_v2/framework_tool_identity_gates_test.go) |
| A17 | 非法 UTF-8 工具调用 ID 在整批派发前失败，已有流只撤回出错轮次。SQLite 关闭重开后，合法替换字符、中文及空 ID 仍可补答。[工具 ID](../../agent_v2/tool_call_id_encoding_test.go) |

四个 Go 模块通过禁用缓存的 `make test-all` 及 `make vet`。教学集成通过 9 个 mock 用例，12 个真模型用例因缺少 Qwen 或 DeepSeek 凭据跳过。10 个核心包均通过覆盖率门禁。

竞态检查覆盖 `agent_v2`、`compose_v2`、`tool`、`observability` 和 `sql`。PostgreSQL 与 MySQL 的实库一致性套件、Redis 7.2.6 的 Checkpointer 一致性套件均通过。两个独立 SQLite 文件关闭重开后，父图能取回子图结果，工具写入一次，两库最终清空。嵌套冒烟通过 12/12，Plan Web mock 验证了 SSE 挂起、续跑及 HTTP 终态。[冒烟命令](../description/smoke-test-recipes.md)

## 2026-11-23 历史归属、转交策略与晚到前文

**A16。** 两个成员收到独立请求时，各自保留答复，覆盖共用对象、同 ID 副本及沿用用户消息 ID 的回复。传递同一答复只保留原归属，改写正文或业务标注后产生新的归属。回归在父子存档序列化后重新构造执行环境，核对实际成员调用次数、父图输出和历史所有者。[历史归属回归](../../agent_v2/history_output_ownership_test.go)

**C18。** 来源的注册名决定可选目标。工具 schema、工具实际派发、程序化转交以及确定性回送共用本跳的限制。暂停只约束本次新决定。冷续跑会投递上次已提交的决定。变更静态注册集合或配置的名单会触发版本冲突，原配置仍能恢复旧任务。[转交策略回归](../../agent_v2/handoff_policy_test.go)

**Q17 查询子项。** 用生产 BasicAgent 读取已确认的摘要边界，SQLite 单连接内存库按基线与修复版交替执行，每档每版 240 次，各采样块先预热 10 次。表中查询数与数据库耗时仅统计回查摘要之前的调用方消息。整次 Run 包含其余读写和模型替身。延迟反映本地共享开发机的采样。[读取实现](../../agent_v2/history_read.go) · [跨页与旧后端回归](../../agent_v2/history_late_caller_batch_test.go)

| 边界后全新 ID 数 | 查重 SELECT 基线 → 修复 | 查重 P95 基线 → 修复（ms） | 整次 Run P95 基线 → 修复（ms） |
| ---: | ---: | ---: | ---: |
| 0 | 0 → 0 | 0 → 0 | 6.925 → 3.891 |
| 1 | 1 → 1 | 0.352 → 0.322 | 4.644 → 5.306 |
| 16 | 16 → 1 | 2.020 → 0.537 | 8.533 → 4.772 |
| 64 | 64 → 1 | 10.376 → 1.050 | 16.672 → 10.323 |

边界前另放 4096 份同 ID 旧前文，边界后给 1 个已覆盖 ID 和 63 个新 ID，物理查重查询从 64 次降至 2 次，每版各测 36 次。SQLite、PostgreSQL 16.9 和 MySQL 8.0.35 上，SelfOnly、Raw、Rewrite 三种视图均按原顺序保留新前文，摘要内已有的副本仍被排除。Q17 的数据保留、导出和部署负载成本继续列在待办。[SQL 批量过滤](../../sql/history.go) · [剩余待办](todo.md)

## 2026-11-23 会话历史与评测复核

基线为本地及远端 `test` 的 `7ebad49`。两个历史探针均走生产 GraphAgent 或 BasicAgent，分别使用内存和 SQLite HistoryStore。探针通过 Go overlay 运行。

**A16 · 独立产出的归属。** 父图依次通过 `RunSubAgent` 调用 `s1` 和 `s2`，记录两个节点的实际入参、执行次数和历史里的回复归属。每个后端上四组场景各跑 12 次，两节点每次各执行一次，两种后端读出的归属一致。[边界补记](../../agent_v2/history_slot.go) · [图与真实透传的既有用例](../../agent_v2/history_graphagent_shapes_test.go)

| 第二个成员接收的输入 | 第二个成员返回的消息 | 历史里的回复归属 |
| --- | --- | --- |
| 独立请求 | 相同正文，新对象、新 ID | `s1`、`s2` |
| 独立请求 | 两个成员共用的回复对象 | 仅 `s1` |
| 独立请求 | 新对象，沿用第一份回复的 ID | 仅 `s1` |
| 第一份回复 | 原样返回输入 | 仅 `s1` |

中间两组缺少 `s2` 的独立回复，A16 由验收改列 P3 缺陷。修复时保留第一组的双归属和最后一组的单归属，并复跑跨 Resume 的透传回归。[父图续跑时的产出归属](../../agent_v2/history_graphagent_scope_test.go)

**Q17 · 晚到前文的查询次数。** BasicAgent 先生成一个已确认的摘要边界，再写入 0、1、16、64 条不同 ID 的调用方前文。下一次 Run 用 Rewrite 视图读取，内存和 SQLite 上都对应 0、1、16、64 次按消息 ID 回查边界之前的 `Load`。这个计数只含去重查询。模型请求里保留了原摘要，每条新前文恰好出现一次。SQL 后端每次这样的读取执行一条查询。部署数据库的延迟和批量读取收益留给 Q17 实测。[前文去重](../../agent_v2/history_read.go) · [SQL 读取](../../sql/history.go) · [三种视图回归](../../agent_v2/compaction_boundary_test.go)

**调研建议的交付状态。** 行业调研文档提交 `40957c3` 以 `85a140b` 为基线，核对时仍在独立分支。`bb3749c` 已覆盖失败用量、逐轮轨迹及可取回的上下文折叠。本次用内置 mock 的 4 个场景各跑 3 次，12/12 通过，JSONL 写出 12 条试验记录、共 18 轮。复杂业务任务的产物验收和 A03 的真实路由门槛仍需各自的样本。[评测入口](../../example/decision/trajectory_eval/main.go) · [失败尝试的观测](../../observability/failed_usage_test.go) · [折叠与恢复](../v2/context-recovery.md)

## 2026-11-17 合入 test 后的核验

核对 `test` 从 `4d7aeec` 到 `0588906` 的改动及已有回归。`0f72f6b` 和 `0588906` 已推至 `origin/test`。合并态四个模块的 `make test` 以及 `make cover` 均通过，总覆盖率 88.2%。 A12 在 `b3f6b93` 已从待办表移除。逐行重算后，开放项为 66 项。

| 事项 | 状态与证据 |
| --- | --- |
| 扇出身份冲突与终局失败并存 | 已关闭。父档封存，冲突子档保留，原错误链可查。跨层回归覆盖切回原图后外部写入仍为一次。 [扇出回归](../../agent_v2/terminal_checkpoint_conflict_test.go) |
| 根档封存和 AG-UI 解绑同时失败 | 已关闭。确认两个收尾失败后，SQLite 另一实例换请求 ID 或直接 Resume 都被拒绝。子图 Sync 和 Async 过程档沿用已准入状态。 [AG-UI 回归](../../sql/agui_terminal_conflict_test.go) · [过程档回归](../../compose_v2/checkpoint_resume_test.go) |
| 跨分区误删与清档竞态 | 已关闭。钩子把 Resume 路由到另一分区时，即使两份档完全相同也会拒绝。SQLite 独立连接在清档取样后插入新后代，条件删除保留两份档。 [分区回归](../../agent_v2/graph_checkpoint_late_backend_test.go) · [条件清档回归](../../sql/checkpointer_atomic_graph_test.go) |
| D06、D10 的存档 API 问题 | 在该合并基线仍开放，后续修复见[四项缺陷修复](#2026-11-17-四项缺陷修复)。 |
| A02、A09 的部署验收 | 共用存档部分暂缓。目标发布 CI、实际使用的后端升级和 Plan Web 单实例生产入口仍待验收。 [升级说明](../release/next.md) · [ISSUE-90](../issue/issue-90-plan-chat-web-lifecycle-prod.md) |

## 2026-11-17 四项缺陷修复

| ID | 关闭依据 |
| --- | --- |
| D06 | 三种后端在副本上填写寻址字段。双槽测试复用同一输入，验证第一槽的身份及世代保持，输入的字段不被后端修改。 [共用回归](../../compose_v2/checkpointer_conformance/save_load.go) |
| D11 | 根任务结算或确认放弃后按 RunID 回收规则。跨层回归覆盖非空根 namespace、挂起续答、子图单独结束、清档失败、错误分区及不同本机分区的在途子图。 [生命周期回归](../../agent_v2/approval_retirement_internal_test.go) · [真实审批回归](../../agent_v2/approval_test.go) |
| D08 | Raw 和 Rewrite 绑定到直接候选。内层成员用各自历史，三跳送模视图按原始消息 ID 合并同一用户输入，各归属的审计记录保留。回归也覆盖使用新 session 续跑时恢复本轮输入。 [跨层回归](../../agent_v2/handoff_modelb_test.go) |
| D10 | 批量按 namespace 字节序调用 `SaveNS`。中项冲突时保留成功前缀，冲突槽和尾部槽保持旧值。 [共用回归](../../compose_v2/checkpointer_conformance/save_batch.go) |

## 2026-11-18 剩余缺陷修复

| ID | 关闭依据 |
| --- | --- |
| D05 | AG-UI 每页读取有独立时限。回归让两个页面各用六秒，验证其他副本在五秒租约到期后能取锁，后台完整清档并沿原游标推进。 [跨层回归](../../agui/cancellation_recovery_internal_test.go) |
| D07 | Redis 按旧写入器的 JSON 编码确认 GraphID，在移动前按原字节复核。回归核对非法 UTF-8、字面 U+FFFD 和普通 Unicode 的迁移、原字节、读档和挂起项枚举，也验证不同 JSON 编码的冲突保留源键。 [迁移回归](../../redis/checkpointer_migration_test.go) |

## 2026-11-20 AgentDock 对照修复

| 优先级 | 事项 | 验证 |
| --- | --- | --- |
| P1 | 低阶图执行本地互斥 | 同存档实例的独立执行在副作用前拒绝。并行子图共享同一备选分区，最后一支退出后归还该分区。 [执行回归](../../compose_v2/local_task_lease_test.go) |
| P1 | Plan Web 续跑断线 | 从实际存档核对挂起，保留未确认的准入。回归覆盖 Redis、内存、准入前后断开和结算暂时失败。 [HTTP/SSE 回归](../../example/orchestration/plan_chat_web/resume_disconnect_test.go) |
| P2 | Q26 同批检索 | 记录实际检索候选，同批续跑时恢复并按钩子裁决和额度发布。换目录时复核可用性。 [检索次数](../../agent_v2/tool_memo_framework_test.go) · [候选变更](../../agent_v2/tool_search_resume_test.go) |
| P2 | A2A 补答对账 | GetTask 的历史确认已送达答复且状态时间推进时可识别复用消息的下一问。 [远端执行次数](../../a2a/reconcile_followup_test.go) |
| P2 | 后台结果 | 完成回调与查询领取各自的结果数据副本。回归修改嵌套结果与媒体，核对再次读取的内容。 [快照回归](../../agent_v2/background_task_test.go) |
| P2 | 同名 Agent 观测 | 在途 span 按调用区分，同一调用的重复安装只记一次。 [真实 Agent 回归](../../observability/agent_invocation_test.go) |
| P2 | Redis Store 枚举及 TTL | 在分页前回收空 namespace，回填旧索引。正 TTL 的毫秒下限为一。 [分页、回填与并发写入](../../redis/store_namespace_lifecycle_test.go) |

## 最近复审、发布与设计入口

在 2026-11-16 的核验基线，`552685b` 到 `e185749` 的改动集中在后台子 Agent、路由评测及配套文档和测试。这里保留该轮的真实 Redis、SQLite、BasicAgent 和旧存档验证。

| 来源 | 状态与归并 | 核对依据 |
| --- | --- | --- |
| 合并后复审 P1 · AG-UI 展示副本 | A01 已关闭 | 合并态 [AG-UI 展示隔离和 Resume](../../agui/tool_result_once_test.go) 与[旧工具账定稿](../../agui/tool_result_legacy_memo_test.go)通过。实时、续跑与旧档均按原调用实例对账。 |
| 合并后复审 P1 · AutoCompact 误领业务答复 | A01 已关闭 | 合并态验证公开和内置摘要旧档、业务与摘要答复隔离，以及旧存档首次可重试失败后保留执行记录。 [旧档回归](../../agent_v2/autocompact_legacy_resume_test.go) · [归属与重试](../../agent_v2/autocompact_approval_resume_test.go) |
| 合并后复审 P1 · 增量摘要旧审批兑付全量视图 | A01 已关闭 | 旧备忘重算、新请求数值、同视图续跑与嵌套审批回归通过。变更后的视图重新提问。 [视图绑定](../../agent_v2/autocompact_approval_resume_test.go) · [嵌套审批](../../agent_v2/autocompact_nested_approval_test.go) |
| 合并后复审 P2 · AG-UI 迟到 Run | D01 已修 | 双 SQLite 实例和慢工厂对照覆盖替换仍挂起与已完成两种结果。晚到的 POST 返回冲突，GET 仍可读当前状态，业务节点只执行一次。 [回归](../../sql/agui_cancel_session_test.go) |
| 合并后复审 P2 · AG-UI 撤回后仍发工具结果 | D02 已修 | HTTP/SSE 实测撤回后的增量不会产生孤儿结果，新的模型调用复用 provider ID 时仍正常配对，模型历史仍收到两次真实工具结果。 [回归](../../agui/tool_result_withdrawal_test.go) |
| 合并后复审 P2 · 旧摘要在提前失败后丢失相位 | 随 A01 完成升级验收 | 原版 `b7c2241` fixture 依赖旧相位。合并态覆盖首次可重试失败、原档仍可执行、新摘要问题独立审批、原业务答复仍有效和最终完成。 [归属与重试](../../agent_v2/autocompact_approval_resume_test.go) |
| 合并后复审 P2 · Redis 清档权限 | D04 已修 | Redis 7.4.2 验证无 EXISTS 的运行角色可清档，仅索引允许 TYPE 的角色也可走原有权限。权限不足时存档和会话保留。 [回归](../../redis/checkpointer_delete_acl_test.go) |
| 合并后复审 P3 · 慢后端取消补偿 | D05 已修 | 旧扫描在五秒时限取消六秒返回的页面。修复和回归见[剩余缺陷修复](#2026-11-18-剩余缺陷修复)。 |
| 合并后复审 P3 · Redis 旧 GraphID | D07 已修 | 旧迁移比较原字节和 JSON 替换后的值，误拒绝含非 UTF-8 字节的 GraphID。修复和回归见[剩余缺陷修复](#2026-11-18-剩余缺陷修复)。 |
| ISSUE-24 · 内存存档引用 | D06 已修 | 基线把同一输入写入 `alpha/left`、`beta/right` 后，第一槽读出第二槽身份。现在各槽保存自己的顶层值，按 [D06 回归](#2026-11-17-四项缺陷修复)复核。 |
| 后台子 Agent · 原 defer | 关闭 | `e185749` 实现显式派单、独立任务及跨进程恢复。提交与 [SQL 后台恢复回归](https://github.com/kirito0719/crew-go/blob/e18574950566e8b5a52f1f9ebff0f3da50028bca/sql/background_recovery_test.go) 有写入重试、崩溃恢复、父任务唤醒证据。不同于普通嵌套工具自动转后台。 |
| 离线路由评测 · 原线上回放缺口 | 回放框架已关闭，验收 A03 | `e185749` 的 `TestReplayScansThresholdsWithoutCredentials` 验缓存回放。真实标签流量与上线门槛仍待。 |
| OTel `Status.Message` 原查漏 | 关闭 | `observability/handle.go:255` 先脱敏再按 1024 字符截断，同一正文进入 status/exception。当前 `TestErrorMessage_RedactedBeforeTruncated` 同时检验两个出口。 |
| fallback 首个可见片段前切换 / 原待办 | 关闭 | `fallback/stream.go` 已调用 `StreamReader.ReadAhead`。`schema/stream_read_ahead_test.go` 验证预读与流终态，fallback 相关测试覆盖 429 和切换。 |
| Postgres、MySQL 真实数据库 | CI 已接入、本机有证据，目标验收 A02 | `.gitlab-ci.yml` 的两个 job、`sql/conformance_integration_test.go` 和 `e185749` 提交中记载的真库结果。目标 pipeline 结果待收集。 |
| OpenAI、Qwen、Anthropic 真模型 | A04、A05 已完成，A06 暂缓 | 2026-11-18 OpenAI 流式与工具调用四项通过。12 月 9 日 Qwen A2A 经 OnePaaS 复测通过。 [OpenAI 实测结果](../description/smoke-test-recipes.md#2026-11-18-实测结果) · [冒烟命令](../description/smoke-test-recipes.md) |
| ISSUE-97 / 发布迁移 / ISSUE-70 | 已关闭的内置行为与验收分开 | 内置 SQL/Redis 任务租约与拒绝陈旧写入已实现。旧部署执行迁移和真实并发验收合并到 A02。外部副作用需要应用幂等。 |
| MCP Streamable HTTP | POST、会话生命周期、C01 和 C02 已关闭 | 回归覆盖独立推送、SSE 续订及图片和音频在 BasicAgent 到模型请求间的配对。 [C01 回归](../../mcp/http_sse_test.go) · [C02 回归](../../mcp/tool_media_test.go) |
| Sandbox 后端可替换性 | 边界待决 Q01 | `sandbox/sandbox.go` 和 `sandbox/tool_test.go` 有接口与工具适配单测，仓内未提供跨后端可复用 conformance。 |
| Skill 系统设计页 §待办 | C11 已落地所选能力 | 资源分层、调用预算、Go Action、可选递归发现、显式重载和累计解锁额度已实现。其他按场景触发的研究保留在[对照记录](../description/three-way-comparison/skill-system.md)。 |
| Structured Output 历史草案 §7–9 | 工具路径关闭。strict 自动切换等已决非目标 | `agent_v2/structured_output.go` 与相关测试支撑当前 forced tool 路径。独立响应模式没有以实现事项进入活跃表。 |
| 三类根因和悬空工具实施笔记 | 归档，剩余映射到活跃清单 | `WithToolTimeout`、软降落、错误分类与上游审批保留已有测试。悬空工具写时全库扫描、头部事件架构草案已明确不做。具体取消/历史余项按当前入口核验。 |
| AG-UI 与 A2A 的运行终态 | D09 已修 | 存档哨兵、调用方取消和终局失败使用同一分类。回归覆盖安全错误正文、有效挂起和请求断开竞争、订阅及任务查询。 [AG-UI 回归](../../agui/run_outcome_test.go) · [SQLite 回归](../../sql/agui_run_outcome_test.go) · [A2A 回归](../../a2a/server/run_outcome_test.go) |
| AG-UI 替换跨历史分区 | D21 已修 | 同线程替换使用旧任务实际绑定的历史目标。原库不可解析或删档失败时保留原续跑入口，已清档后的历史写入可补偿。 [本地回归](../../agui/replacement_history_test.go) · [SQLite 回归](../../sql/agui_replacement_history_test.go) |

A01 的合并态四模块默认测试和核心包覆盖率门禁均通过，合并覆盖率 88.5%。SQLite 后台恢复、离线路由回放、嵌套冒烟 12/12、Plan Web mock 和 A2A HITL 也已通过。

## ISSUE-01–64 核验台账

基线 test e185749。fb1f22e 为 552685b 另一侧的本地提交，仅核对相交行为。覆盖 64/64，主清单 63 个单独编号，ISSUE-41 见独立专题。路径与行号以基线为准。证据为源码、仓内断言和提交记录，24-L4 已由主审实测。本表的“决策”包含有明确 v2 替代关系的历史功能。

| 编号及来源 | 核验状态 | 当前源码、测试或提交证据 |
| --- | --- | --- |
| ISSUE-01 · doc/issue/issues.md:2249 | 关闭 | agent_v2/agent.go:15 的 Agent.Run 接受 RunSession、返回 AgentEvent 增量。agent_v2/basic_agent_test.go 的 TestBasicAgent_HITLResume 贯穿 Run/Resume。 |
| ISSUE-02 · doc/issue/issues.md:2238 | 关闭，接口演进 | compose_v2/checkpointer.go:67 提供 ExistsNS、LoadNS、LoadAllInSession 和 Cleanup，旧 GetMetadata/GetLatest 由快照及会话内查询覆盖。compose_v2/checkpointer_conformance/inmemory_test.go 和 cleanup.go 固化契约。 |
| ISSUE-03 · doc/issue/issues.md:2228 | 关闭，接口演进 | agent_v2/reflect_builder.go:70 的 EvalFunc 用 ctx。evaluateFn 在当前决策 ctx 调用，agent_v2/session.go:400 可获取 RunSession。TestReflectAgent_EvalFuncFallback 与 TestReflectAgent_EvalFuncInterrupt 覆盖。 |
| ISSUE-04 · doc/issue/issues.md:2217 | 关闭 | agent_v2/plan_agent.go:42 的 PlanStep 和 776 起的已注册、临时、默认执行者分派。TestPlan_TmpSubAgent_Basic 及 TestPlanGap_IllegalSubAgentName 覆盖。 |
| ISSUE-05 · doc/issue/issues.md:2193 | 决策，v1 能力退出 | v2 Router 在 agent_v2/routing_agent.go 返回单目的地，routing_builder.go:235 只有单目标边。doc/v2/migration-history.md:252 记录 fan-out 用 ParallelAgent。TestRoutingClassifier_BasicDispatch、TestParallelAgent_BasicFanout。 |
| ISSUE-06 · doc/issue/issues.md:2184 | 决策，原始需求有替代 | agent_v2/plan_agent.go:102、214 暴露 ExecInputBuilder，构造步骤所见输入和中间产出格式。旧 WithStepResultMapper 有意移除，见 doc/v2/migration-history.md:250。TestPlanAgent_ExecInputBuilderInterrupt 覆盖公开入口。 |
| ISSUE-07 · doc/issue/issues.md:2170 | 关闭 | agent_v2/loop_builder.go:41 的退出条件接 ctx、轮数和输出。单独的 exitCheck 节点处理 BreakLoop、回调和轮数。loop_agent_test.go 覆盖三档，loop_nested_break_test.go 覆盖内外层隔离。 |
| ISSUE-08 · doc/issue/issues.md:2159 | 关闭 | agent_v2/routing_builder.go:202、235 建 classify 和独立候选节点。TestRoutingClassifier_BasicDispatch、TestRoutingAgent_RouterInterrupt_WorksInNode。 |
| ISSUE-09 · doc/issue/issues.md:2147 | 决策，条件错误已闭合 | compose_v2/graph.go:399–433 的条件边接受错误，固定边编译检查，动态结果由 out_edges.go 核对。旧 possibleTargets 声明已退出。TestMultiInstance_CondUnregisteredTarget_Terminal 与 cond_fail_policy_test.go。 |
| ISSUE-10 · doc/issue/issues.md:2042 | 决策，v2 取代 | doc/v2/migration-history.md:247 记录 ProcessState/StateFactory 退出。compose_v2/channel.go 类型化 Channel/reducer，TestGraph_CrossSuperstepAccumulation 验证状态跨超步。 |
| ISSUE-11 · doc/issue/issues.md:2036 | 决策，关闭提案 | 无独立 PlanResult 的需求。agent_v2/plan_agent.go 的 ExecutedStep、Planner 返回值和最终 AgentEvent 仍承担结果。TestLLMPlanner_ReplanWithRespond 覆盖。 |
| ISSUE-12 · doc/issue/issues.md:2025 | 关闭，机制替代 | agent_v2/config.go:564、697 的 WithStore/WithStoreMemory 驱动 Store。TestBasicAgent_WithStoreMemory_PreambleInjectsHistory、TestBasicAgent_WithStoreMemory_PostambleSavesAssistant。 |
| ISSUE-13 · doc/issue/issues.md:2015 | 决策，旧 spec 工作结束 | RoutingChoice 在 agent_v2/routing_agent.go:48，编排各有 Options，schema.CommError 沿用。仓库提交 19b2abc 退出公司 spec 对齐。 |
| ISSUE-14 · doc/issue/issues.md:1996 | 关闭 | agent_v2/parallel_agent.go:107 的 Aggregator 接受 map[string]string，完整 BranchResult 仍可用于 ParallelMerger。TestAggregator_Basic、TestAggregator_MergerWins。 |
| ISSUE-15 · doc/issue/issues.md:1974 | 关闭，接口已替代 | store/store.go 的 Store.Search 返回 SearchItem，agent_v2/config.go:697 的 StoreMemory 接入。TestBasicAgent_WithStoreMemory_PreambleInjectsHistory、TestStoreMemory_RelevanceBeatsLexicalOrder。 |
| ISSUE-16 · doc/issue/issues.md:1910 | 接口关闭，测试缺口见 16-A | tool/tool.go:48、362 提供 StreamableTool 与显式 Toolkit.StreamCall，同步工具回退单 chunk。整个仓内生产调用仅工具包，未查到直接覆盖分派和回退的测试。 |
| ISSUE-17 · doc/issue/issues.md:1883 | 关闭 | 各编排 With*MaxRetries / With*RetryConfig 与 compose_v2.WithNodeRetry（graph.go:320，node_policy.go）。agent_v2/retry_integration_test.go、compose_v2/node_policy_test.go。 |
| ISSUE-18 · doc/issue/issues.md:1854 | 关闭 | agent_v2/options.go:180 公开 WithRunModel，TestPerCallOverride_Model / NoLeakToNestedAgent 覆盖生效和隔离。 |
| ISSUE-19 · doc/issue/issues.md:1836 | 关闭，预选策略已定 | agent_v2/config.go:837 的 WithSkillSelector、adaptive_skill.go 与 skill/skillbox.go:276。TestSkill_BlackboxAdaptiveAndHook、TestRunSkillAction_EndToEnd。doc/v2/skill.md:322 记录 UseEmbedding / TopK 占位删除与 adaptive 单选决策。 |
| ISSUE-20 · doc/issue/issues.md:1829 | 决策，关闭提案 | compose_v2/graph.go:347、subgraph.go:138 继续用 AddNode / AddSubgraphNode 注册，NodeFunc 为公开执行入口。TestGraph_SimpleLinear、TestSubgraph_ImportFromParent。 |
| ISSUE-21 · doc/issue/issues.md:1812 | 关闭 | compose_v2/checkpointer.go:664–670 的 SaveNS 仅要求非空 sid 和 cp，Checkpointer conformance 用无 owner 的上下文，TestCheckpointer_SaveLoad_BasicRoundTrip。 |
| ISSUE-22 · doc/issue/issues.md:1798 | 关闭 | agent_v2/session.go:159–168 的 NewRunSession 生成 RunID，NextTask 换任务 ID。agent_v2/cross_task_isolation_test.go 核对新任务输入。 |
| ISSUE-23 · doc/issue/issues.md:1747 | 关闭 | 现行 [WithCheckpointerCtx](../../compose_v2/checkpointer.go#L777)，与 compose_v2/checkpointer_integration_test.go 的 TestCheckpointer_InjectionViaCtx / BusinessUseFromNode / BoundCheckpointerControlsGraphAndDetaches。 |
| ISSUE-24 · doc/issue/issues.md:1722 | H 项关闭或转入后续，L4 已关闭，见 24-L4 | agent_v2/session.go:534 的 lane 提交、run_subagent.go 的嵌套身份、history_slot.go 的历史归属、compose_v2/graph_loop.go 的分支恢复分别有 member_history_scope、nested_call_identity、history_e2e 和 partial_failure_successor 回归。旧 H3 的事件托管见 ISSUE-40，M3 压缩见 ISSUE-45。 |
| ISSUE-25 · doc/issue/issues.md:1701 | 关闭 | compose_v2/retry.go:145 的 ExponentialBackoff，TestRetry_BackoffDelayBasics 与 agent_v2/retry_integration_test.go 的 TestRetry_UsesExponentialBackoff。 |
| ISSUE-26 · doc/issue/issues.md:1685 | 关闭 | compose_v2/exit_checkpoint.go 的退出存档与有界 grace。TestNodeTimeout_SiblingKeptAndCheckpointFailed、TestExitGrace_InnerTimeoutDoesNotConsumeCallerGrace / SlowBackendStillCompletes。 |
| ISSUE-27 · doc/issue/issues.md:1663 | 决策，v2 拓扑校验范围已收敛 | compose_v2/graph.go:249、509 核对节点名、断点、入口和静态边。out_edges.go:39 允许无出边自然结束，动态 Send 和条件可决定连接，循环由 maxVisit 有界。TestCompile_RejectsStaticEdgeBackToStart、TestGraph_MaxVisit_Defense。 |
| ISSUE-28 · doc/issue/issues.md:1636 | 关闭 | compose_v2/send.go:120 的 SendFrom 提交独立派发实例，TestSendInputIsPrivateAndSurvivesWireResume、TestMultiInstance_PartialFailure_SiblingSendPreserved。 |
| ISSUE-29 · doc/issue/issues.md:1602 | 关闭 | compose_v2/graph_loop.go 的 frontier 调度与合并，TestGraph_CrossSuperstepAccumulation、TestFanout_AllInterruptsReturnedToCaller。 |
| ISSUE-30 · doc/issue/issues.md:1565 | 决策，保持单 Run 接口 | agent_v2/event.go、compose_v2/hooks.go 提供 chunk 实时事件，TestChunkStreaming_EmitsRealtimeChunks，见 ISSUE-63。 |
| ISSUE-31 · doc/issue/issues.md:1541 | 关闭 | hook/hooks.go:169–185 的 Model/Tool hook，agent_v2/basic_agent.go 的流入口和 basic_builder.go 的工具钩子。hook_ctx_scope_test.go 与 streaming_test.go 覆盖真实链路。 |
| ISSUE-32 · doc/issue/issues.md:1500 | 关闭 | example/orchestration/basic_chat/main.go 和 plan_chat/main.go、plan_chat/main_test.go。其余三种已归 ISSUE-33。 |
| ISSUE-33 · doc/issue/issues.md:1474 | 关闭，真模型只见历史验收 | example/orchestration 下 handoff_chat、reflect_chat、routing_chat 的 main.go 均存在。issues.md:1477 记录历史 Qwen 验收，当前快照未再执行。 |
| ISSUE-34 · doc/issue/issues.md:1415 | 关闭 | agent_v2/plan_agent.go:42、272、785 有 TmpSubAgent 与专用 BasicAgent 参数，TestPlan_TmpSubAgent_Basic、TestPlan_TmpConfigResumesOnFreshInstance。 |
| ISSUE-35 · doc/issue/issues.md:1373 | 关闭 | agent_v2/reflect_builder.go:16、46 的 ReflectOpinion/Reflector，reflect_agent.go:104、115 可配置。reflect_agent_test.go 及 r34_reflect_resume_matrix_test.go。 |
| ISSUE-36 · doc/issue/issues.md:1273 | 关闭，v2 按成员语义命名 | AddStep、AddBranch、AddSubAgent、AddAgent 与 WithActor/SetExecutor 分别保留装配能力。agent_v2/sequential_agent.go:136、parallel_agent.go:181、plan_agent.go:302、325 及各编排回归。 |
| ISSUE-37 · doc/issue/issues.md:1232 | 决策，v2 按模式公开 Options | agent_v2/loop_agent.go:97、125，parallel_agent.go:164，plan_agent.go:236 分别接模式参数和重试。TestLoopAgent_MaxIterations、TestPlanGap_MaxStepsDefense。 |
| ISSUE-38 · doc/issue/issues.md:1206 | 关闭 | agent_v2/handoff_agent.go:218 的 State 返回 HandoffStateSnapshot，handoff_state_test.go 验转交前后及 session 隔离。 |
| ISSUE-39 · doc/issue/issues.md:1180 | 决策，v2 入口替代 | GraphBuilder.Compile 自动调 validate（compose_v2/graph.go:249、509），有名字的决策作为节点注册（agent_v2/routing_builder.go:202）。旧公开 Validate/AddChoicer 已退出，TestCompile_RejectsStartAndEndAsNodeIDs 与 TestRoutingAgent_RouterInterrupt_WorksInNode。 |
| ISSUE-40 · doc/issue/issues.md:1151 | 决策，事件和持久历史分层 | agent_v2/session.go:25–45、576 明定内存事件由调用方持有或 RestoreEvents。HistoryStore 承担跨 Run 对话，AG-UI RunStore 承担 SSE 回执。TestRunSession_RestoreEvents、agent_v2/history_conformance 与 agui/run_journal.go。 |
| ISSUE-41 · doc/issue/issue-41-orchestration-session-merge.md:1 | PR1 关闭，PR2 重复归 ISSUE-46/62 | agent_v2/session.go:534 的 CommitLaneEvents 与 parallel_lane_isolation_test.go 验父事件聚合和兄弟隔离。中断恢复见 compose_v2/partial_failure_successor_test.go。 |
| ISSUE-42 · doc/issue/issues.md:1133 | 关闭 | agent_v2/session.go:668、727 的 HistoryFor 与 HistoryForRaw 提供不同消息视图，TestRunSession_HistoryFor_CrossAgentRewrite / TestHistoryFor_RewritesCrossAgentMessages。 |
| ISSUE-43 · doc/issue/issues.md:1111 | 关闭 | agent_v2/history.go:114 的 Owner+ConvID，history_slot.go 的成员归属，session.go:668 的跨 agent 视图。TestReflect_SameNameEvaluatorDoesNotWriteActorHistory、caller_history_owner_test.go。 |
| ISSUE-44 · doc/issue/issues.md:1090 | 关闭 | agent_v2/basic_builder.go 的 preamble/model 读取消息，session.go 的原始事件与 HistoryFor，history.go 的 append-only 流。TestCallerHistory_OnlyUserAssistantText / HistoryLayer_SeededOnceThenServerAuthoritative。 |
| ISSUE-45 · doc/issue/issues.md:1061 | A 关闭，B 并入 ISSUE-67 | agent_v2/plan_agent.go:744–804 每轮只执行 remaining[0]，TestLLMPlanner_ReplanWithRespond。agent_v2/autocompact.go:313 与 compaction_incremental_test.go 为压缩入口。fb1f22e 的摘要审批视图修补独立跟进，见该提交的 doc/code/todo.md:3。 |
| ISSUE-46 · doc/issue/issues.md:1013 | 核心关闭，完整重跑变体为 v2 决策 | compose_v2/graph_loop.go 的 SuccessWrites/FailedBranches 与 Checkpoint 的 CompletedFrontier/DeferredSends 保住成功分支，partial_failure_successor_test.go 覆盖。v1 ResumeFullSuperstep 已退出，见 doc/description/three-way-comparison/error-handling.md:6。 |
| ISSUE-47 · doc/issue/issues.md:995 | 关闭，扩展有独立决策见 47-A | agent_v2/plan_agent.go:776、796、1020、1068 解析已有 ExecutedStep 的 RefSpec 并把原文交给下游。issue85_planagent_improvements_test.go 覆盖显式索引和临时工作体。 |
| ISSUE-48 · doc/issue/issues.md:975 | 重复归 ISSUE-64 | 专题 issue-48 标头的暂缓属于旧型 state binding。如今 compose_v2/subgraph.go:138 的 AddSubgraphNode 及 WithImport/WithExport 存在，TestSubgraph_3LayerNested_ExplicitImport 和 TestSubgraph_ExportUnregistered_ErrorNamesParentGraph。 |
| ISSUE-49 · doc/issue/issues.md:939 | 关闭，独立修补另记 | agui/handler.go、adapter.go、run_journal.go 实现 HTTP/SSE、HITL 和持久 Run 回执。agui/tool_result_once_test.go、sql/agui_cancel_session_test.go。展示副本范围修补位于本地 fb1f22e，e185749 仍待引入该修复。 |
| ISSUE-50 · doc/issue/issues.md:728 | P0 关闭，P1 改归 ISSUE-98 | compose_v2/graph.go 的 Graph.ID 和 SaveNS 冲突守卫，TestPhase51b_GraphID_GuardOnAutoLoad / GuardOnSubgraph。线程历史由 agent_v2/history.go:85、114 提供，旧 ListByThread/LatestByThread 已删除。 |
| ISSUE-51 · doc/issue/issues.md:710 | 关闭，#2 归 ISSUE-53，#6 随 ISSUE-40 取代 | agent_v2/basic_builder.go 的工具与模型 hook，llm_planner.go:19 的规划哨兵，graph_agent.go:227 的入口检查，StoreMemory 的错误协议。llm_planner_test.go:241、graph_agent_test.go:110、store_memory_error_propagation_test.go。 |
| ISSUE-52 · doc/issue/issues.md:691 | 仓内关闭，外部验收见 52-A | Makefile:13–28、45，.gitlab-ci.yml:37–109，.gitlab/merge_request_templates/Default.md。OpenAI 冒烟有 integration tag，A04 已通过。GitLab 执行结果归 A02。 |
| ISSUE-53 · doc/issue/issues.md:661 | 关闭，后被 ISSUE-59 替代 | agent_v2/basic_builder.go 的 preamble/model/tools/postamble 各为独立节点。BasicAgentBuilder HITL 与 hook 次数回归。旧 executeRound 已随 v1 移除。 |
| ISSUE-54 · doc/issue/issues.md:625 | 关闭 | agent_v2/plan_agent.go:744–804、1020 在 plan 节点按真实 executed 解析本步 refs，build 节点提交输入。TestISSUE85_AuditFollowup2_HIGH1_IndexRefPreservesExplicit_TmpSubAgent / Executor。 |
| ISSUE-55 · doc/issue/issues.md:594 | 关闭 | agent_v2/plan_agent.go:709–718 保存实际 worker Result，只有 defaultExecInputBuilder:1079 添加步骤标题。现有 ref 输入回归见 issue85_planagent_improvements_test.go，旧命名 NoPrefix 测试随 v1 删除。 |
| ISSUE-56 · doc/issue/issues.md:544 | 关闭，遗留归 ISSUE-57/90 | agent_v2/plan_agent.go:504 的 Resume、plan_chat_web/main.go 的 Redis 和本机会话后端，TestWebPlanner_ResumeWithSynchronousCheckpoint / ReplanAfterPauseAndResumeNewQuestion 与 TestPlanWebSharedSessionLifecycle。 |
| ISSUE-57 · doc/issue/issues.md:504 | 重试关闭，任意 Data 已有替代决策 | TestRetry_InterruptErrorNeverRetried、TestNodeRetry_InterruptNotRetried。compose_v2/interrupt.go:58、123 定义公开 pending query 和同程 Data，node_state.go:332 提供跨 Resume 的类型化私有状态。完整 Data 任意类型往返为 v1 能力。 |
| ISSUE-58 · doc/issue/issues.md:473 | 核心关闭，产品决策见 58-A | compose_v2.Ask 与显式 Abort、agent_v2/plan_agent.go:504、597–609，TestBasicAgent_HITLResume / TestPlanAgent_ExecInputBuilderInterrupt。六编排 Replan 拒绝策略已由 replan_support_matrix_test.go 锁定。 |
| ISSUE-59 · doc/issue/issues.md:442 | 关闭，后续特定回归独立跟进 | agent_v2/basic_builder.go 拓扑和 basic_agent.go 的 Resume，TestBasicAgent_HITLResume / TestBasicAgentBuilder_HITL_InToolFn。preamble/postamble 的后续轨迹见 ISSUE-74/75，fb1f22e 的摘要审批身份为独立变更。 |
| ISSUE-60 · doc/issue/issues.md:397 | 关闭 | agent_v2/parallel_agent.go 的编译和 Resume，example/orchestration/parallel_hitl_smoke/main.go，TestParallel_ResumeIsolatesCompletedSiblingEvents 与 TestFanout_AllInterruptsReturnedToCaller。 |
| ISSUE-61 · doc/issue/issues.md:343 | 关闭，重跑限制归 ISSUE-62，Routing fan-out 上层接口归 ISSUE-05 | compose_v2/send.go:120、graph_loop.go 的成员身份与独立提交。TestSendInputIsPrivateAndSurvivesWireResume / TestSubgraphFanoutSameTarget_BothInstancesResumable。 |
| ISSUE-62 · doc/issue/issues.md:210 | 关闭，v2 策略明确 | compose_v2/graph_loop.go 与 send.go 统一超步及动态派发。TestMultiInstance_PartialFailure_SiblingSendPreserved / TestCommitPoint_CondFailure_IsMemberFailure。兄弟等待、全超步强制重跑分别为现行编排策略与 ISSUE-46 删除的旧变体。 |
| ISSUE-63 · doc/issue/issues.md:194 | 关闭，历史重放转移层次 | compose_v2/hooks.go:276–329 和 agent_v2/streaming_test.go 的 TestChunkStreaming_EmitsRealtimeChunks、TestHooks_NodeEventSink_RealtimeDelivery。v2 的 cp 不保事件，AG-UI 的持久 RunStore 按游标重放见 agui/run_journal.go 与 doc/v2/agui.md:230。 |
| ISSUE-64 · doc/issue/issues.md:179 | 关闭，现行 API AddSubgraphNode | compose_v2/subgraph.go:73、110、138 的 import/export/子图节点。TestSubgraph_3LayerNested_ExplicitImport、TestSubgraph_NestedInterrupt_ResumeFromSubFrontier。 |

### 16-A

测试缺口，低。tool/tool.go:362 的直接调用可识别 StreamableTool 并回退同步单 chunk，未查到接口分派、回退及错误契约回归。BasicAgent 工具节点消费同步结果，接入实时工具流属于单独能力选择。

### 24-L4

D06 已关闭。基线 `e185749` 连续以同一指针写入 `alpha/left` 和 `beta/right` 后，第一槽读出 `beta/right`。独立输入的对照保留了第一槽。三个内置后端现已采用独立顶层副本，共用回归核对两个槽和原输入。 [共用测试](../../compose_v2/checkpointer_conformance/save_load.go)

### 47-A

决策。专题 doc/issue/issue-47-planstep-explicit-input-refs.md:274–299 的同批步骤依赖和动态并行是单独扩展。agent_v2/plan_agent.go:776 一轮只取首步，现有 Plan 当前执行契约成立。生产 LLMPlanner 的整数 refs 与自定义 Planner 的 RefSpec 分层仍存在。静态 DAG 或并发 planner 需产品场景。

### 52-A

OpenAI 真实服务端冒烟四项通过，A04 已完成。GitLab PostgreSQL/MySQL job 仍归 A02 发版验收。 [OpenAI 实测结果](../description/smoke-test-recipes.md#2026-11-18-实测结果) · [发版检查](../release/next.md)

### 58-A

待产品决策。doc/issue/issue-58-interrupt-timing-semantics.md:125–170 中的内置 plan 审批开关没有落地。agent_v2/plan_agent.go:93–102 的独立 ExecInputBuilder 支持 Ask 续答并保留 planner 已提交结果（TestPlanAgent_ExecInputBuilderInterrupt）。计划级自动审批需先定每轮计划变化、重规划与审批复用的语义。顶层 ParallelAgent 等六编排明确拒绝 Replan，当前测试与 v2 文档一致。

## ISSUE-65–99 逐号核验

基准为已提交的 `test` / `origin/test` `e185749`。测试条目表示基线包含相应回归。另有实际执行时在对应条目说明。相同编号的主题材料在主行之外单独核验。下表首列的 `issues.md` 与 `issue-*.md` 均相对于 `doc/issue/`。

| ISSUE | 清单及专题入口 | 核验状态 | 基于 e185749 的证据 |
|---|---|---|---|
| ISSUE-65 | issues.md:152、:160 · issue-65-compaction-infrastructure.md:9 | 已闭合 | Token 估计、API 轮次分组、安全切点与计数断路器均有实现。见 `compose_v2/token_estimate.go:160`、`message_group.go:75`、`safe_truncate.go:45`、`circuit_breaker.go:65` 及各自测试。 |
| ISSUE-66 | issues.md:152、:164 · issue-66-microcompact.md:10 | 已闭合，有生命周期决策 | 旧工具消息仍配对，卸载失败有回退，同 provider ID 的内容分离。见 `agent_v2/microcompact.go:237`、`microcompact_identity_test.go:42`、`microcompact_offload_test.go:153,236,521` 与 `e088cab`。跨 Run 卸载见下。 |
| ISSUE-67 | issues.md:152、:167 · issue-67-autocompact.md:10 | 已闭合，有待集成的后续修复 | `agent_v2/autocompact.go:313`、`issue76_autocompact_memory_internal_test.go:55`、`compaction_boundary_test.go:39,83`。摘要触发、受保护输入 fallback、下一 Run 按归属读摘要边界均实现。本地 `fb1f22e` 有摘要审批视图修复，仍在 `e185749` 之外。 |
| ISSUE-68 | issues.md:152、:170 · issue-68-reactive-compact.md:10 | 已闭合 | `agent_v2/reactive_compact.go:351`、`reactive_progress_token_test.go:75`、`reset_stream_test.go:53` 验证 token 进展和重试流复位。 |
| ISSUE-69 | issues.md:138 · issue-69-compaction-audit-retrospective.md:10 | 已闭合，长期项转 71 | Retrospective 保留历史缺陷集合。专题 :123–127 的 Seq/Loop/Reflect/Handoff HITL 缺口已由统一嵌套入口与各编排 Resume 解决，见 ISSUE-71、`doc/v2/hitl-resume.md` 与 `example/orchestration/nested_smoke`。 |
| ISSUE-70 | issues.md:116、:131–134 · issue-70-checkpoint-evolution.md:11 | 主体已闭合，Phase 4 分项见下 | `compose_v2/checkpointer.go` 的 `LoadNS/SaveNS/DeleteSubtree` 和 `checkpointer_conformance`，Redis 与 SQL 同跑 conformance。SaveBatch 契约由 D10 固定，见下。 |
| ISSUE-71 | issues.md:80 · issue-71-pa-ra-plan-nestable-agent.md:1 | 已闭合 | `agent_v2/run_subagent.go:125`、`member_dispatch.go`、`example/orchestration/nested_smoke` 和 `doc/v2/hitl-resume.md` 覆盖统一 Agent.Run/Resume 及子图寻址。专题标题的 NestableAgent 是旧提案，专题 :3 和索引已说明最终删除。 |
| ISSUE-72 | issues.md:54–76 | 已闭合，无独立专题 | 原提交链保存在索引 :64–73。当前 `compose_v2/checkpointer.go` 的精确 namespace 与子树，`agent_v2/compaction_boundary.go`、`compose_v2/instance_identity_test.go:69,149`、`agent_v2/microcompact_offload_test.go:521` 和 nested smoke 可核对继承后的主行为。编排追踪与 71 同一事项。 |
| ISSUE-73 | issues.md:17 · issue-73-v2-doc-audit-tracking.md:9 | 核心已闭合，保留文档清理和可选续审 | 专题 :72–118、:216–279 与已存在的 `doc/v2/{context-compaction,architecture-overview,hooks-and-streaming,migration-history,usage-guide}.md` 对照。旧 :271–272 未完成示例现有 `example/store/v2_store_demo`、`example/graph/v2_graphagent_demo` 和 `v2_typedgraph_demo`。详见下。 |
| ISSUE-74 | issues.md:18 · issue-74-preamble-hitl-cp-gap.md:1 | 已闭合 | `agent_v2/basic_agent.go:625,2342`、`basic_builder.go:809` 把 preamble 放进图内。`basic_agent_preamble_test.go:95` 验证中断与 Resume。 |
| ISSUE-75 | issues.md:19 · issue-75-postamble-hitl-cp-gap.md:1 | 已闭合 | `agent_v2/basic_agent.go:2411–2420`、`basic_builder.go:1873–1887` 的图内 postamble 成功才向终态推进。专题 :4 保留实施记录，当前 `basic_builder.go:122` 说明 Resume 重做整个 postamble。独立相关覆盖见 `structured_output_failure_test.go:152` 与 `store_ctx_test.go:538`。 |
| ISSUE-76 | issues.md:20 · issue-76-autocompact-memory-fallback-gap.md:1 | 已闭合 | `agent_v2/autocompact.go:589,993`、`issue76_autocompact_memory_internal_test.go:55,110`。保护消息占满候选头部时能选中后续 ReAct，另有普通输入对照。 |
| ISSUE-77 | issues.md:21 · issue-77-loop-exitcond-body-double-run.md:1 | 已闭合 | `agent_v2/loop_agent.go` 的独立 exitCheck，`issue77_loop_exitcheck_test.go:51,143,163` 验证中断 Resume 不重复 body 与正常对照。 |
| ISSUE-78 | issues.md:22 · issue-78-agent-as-tool-tc-id-ns.md:1 | 已闭合，调用实例身份已继续演进 | `agent_v2/agent_tool.go` 经 `RunSubAgent` 派生子图，`issue78_agentastool_tcid_test.go:60`、`issue78_resume_tcid_stable_test.go:130`、`issue78_skill_fork_tcid_test.go:57` 以及 `e088cab` 的同 provider ID 多调用身份回归。 |
| ISSUE-79 | issues.md:23 · issue-79-agent-as-tool-child-sess.md:1 | 已闭合 | `agent_v2/session.go:212` 的共享子 session，`r31_issue79_test.go:61,112` 验证共享值、根 session 及事件边界。旧 listing 用例仅为历史实现。 |
| ISSUE-80 | issues.md:24 · issue-80-parallel-lane-events.md:1 | 已闭合 | `agent_v2/session.go:490–495`、`parallel_agent.go` 的 lane 隔离，`parallel_lane_isolation_test.go:196` 与 `r32_issue79_audit_test.go:370` 验证快照与同一实例并发。 |
| ISSUE-81 | issues.md:25 · issue-81-basicagent-toolsfn-fanout.md:1 | 已闭合 | `agent_v2/basic_agent.go` 中工具并行、开始/结束钩子与结果合并，`issue81_toolsfn_fanout_test.go:63,159,279,576,705` 断言并发、排序、多个批次问题及部分回答收敛。 |
| ISSUE-82 | issues.md:26 · issue-82-onagentend-double-trigger.md:1 | 已闭合 | `agent_v2/basic_agent.go` Run/Resume 入口单次收尾，`issue82_onagentend_single_trigger_test.go:40,94,137,185` 覆盖成功、中断、轮次上限及业务错误。 |
| ISSUE-83 | issues.md:27 · issue-83-planagent-no-agent-hooks.md:1 | 已闭合 | `agent_v2/plan_agent.go:289`，`issue83_planagent_hooks_test.go:37,69,98,130` 检查可选钩子及 Run 和 Resume 分别一次收尾。 |
| ISSUE-84 | issues.md:28 · issue-84-memory-cross-ns.md:1 | 已闭合，存储模型已演进 | `agent_v2/member_dispatch.go:92–94` 仍传播业务可读 scope，框架 StoreMemory 写入由明确的归属隔离管理。见 `store_memory_error_propagation_test.go:361`、`store_ctx_test.go:538`、`agent_helpers.go` 的统一 typed-nil 校验。StoreMemory 行为和授权不再沿用旧 Memory 的隐式布尔守卫。 |
| ISSUE-85 | issues.md:29 · issue-85-planagent-improvements.md:1 | 已闭合 | `agent_v2/plan_agent.go` 的输入构造与注册入口，`issue85_planagent_improvements_test.go:73,129,260,325,395,458,491` 覆盖完整 executed、动态步骤、IndexRef、配置合并与 typed nil。 |
| ISSUE-86 | issues.md:30 · issue-86-graphloop-cond-improvements.md:1 | 已闭合，条件边 HITL 为显式不支持 | `compose_v2/graph_loop.go`、`issue86_cond_path_internal_test.go:28,115`、`abort_purge_test.go:278`。当前把业务提问放进上游节点，条件边释放纯判断。专题的自填 ID 方案是已废弃设计。 |
| ISSUE-87 | issues.md:31 · issue-87-type-registry-improvements.md:1 | 已闭合 | `compose_v2/serialization.go:55`、`issue87_type_registry_internal_test.go:15,52,92,144` 验证 untyped nil、并发注册/跨 Map、interface typeOf。按 Go 描述传闭包并在存档中恢复闭包仍属明确边界。 |
| ISSUE-88 | issues.md:32 · issue-88-skill-schema-dead-code.md:1 | 已闭合，旧 Script 入口不支持 | `skill/skillbox.go` 和 `agent_v2/skill_action_tool.go` 提供实际 Go action。`schema/message.go:86` 的 ToolResultMessage 接受 call ID 与内容。Go action 冒烟为 `example/harness/skill_action_smoke`。保留 Skill 可读资源入口，脚本元数据不等价于框架允许运行任意脚本。 |
| ISSUE-89 | issues.md:33 · issue-89-reasoning-content-thinking-model.md:1 | 已闭合，真模型测试为验收 | `model/openai/reasoning_test.go:17,40`、`usage_test.go:30,47` 与 `model/deepseek/reasoning_integration_test.go:25`。Schema/适配器双向传 reasoning，真 DeepSeek 冒烟需要凭据，本轮未执行。 |
| ISSUE-90 | issues.md:34 · issue-90-plan-chat-web-lifecycle-prod.md:1 | 已实现，有部署接受边界 | 专题 :5–34、`example/orchestration/plan_chat_web` 与 `615c4d1`、`d609bd5`。规划器同步 checkpoint 与再规划回归见 `planner_internal_test.go:28,109`。完成清档与会话索引终态之间仍有已文档化窗口，生产 Redis 持久化、跨副本故障恢复和入口身份是独立验收。 |
| ISSUE-91 | issues.md:35 · issue-91-external-agent-adapter.md:1 | 已闭合，适配器限定文本函数 | `agent_v2/agent_func.go:13` 和 `agent_func_test.go:14` 验证文本函数作为成员运行及失败后的存档续跑。外部框架的全部状态和流协议不属于该适配器现有契约。 |
| ISSUE-92 | issues.md:36 · issue-92-skill-source-layering.md:1、:4、:67–144 | 已闭合 | `skill/references.go:25,63`、`references_test.go:33–46`、`agent_v2/skill_references.go:20,71,331`、`skill_references_test.go:36,101,150` 与 `615c4d1` 覆盖 frontmatter、路由、预算、激活权限、去重。正文的提议表系实施前分析，固定的默认 token 预算见 `agent_v2/config.go:1042`。 |
| ISSUE-93 | issues.md:39 · issue-93-handoff-modelb-audit-low.md:1 | ① D08 已修，②③已闭合或被替代 | 历史模式属于直接候选的一次执行，跨层回归核对送模、事件和持久历史。②已有压缩边界，③信号由提交与裁决确定。 |
| ISSUE-94 | issues.md:38 · issue-94-dangling-cp-nonterminal-error.md:1 | 已闭合 | `compose_v2/checkpointer.go:406,481,752` 和 `graph_loop.go:986–1010` 区分真正挂起与失败现场。见 `failed_cp_test.go`、`resumable_by_content_test.go:79`、`agent_v2/resume_from_failure_test.go:84`。失败档若仍有 frontier，显式重试保持支持。 |
| ISSUE-95 | issues.md:43 · issue-95-graphloop-sendfrom-double-send.md:1、:4 | 已闭合，finding 2 并入 96 | 专题记录历史 F1 `90a94d2` / `7d6b913` 与 F3 `bca57e8`。基准证据为 `compose_v2/multi_instance_test.go` 按执行实例清理 deferred send，以及 `agent_v2/basic_builder.go:425`、`tool_failure_visibility_test.go:75,304` 的 `OnToolEnd.Success` 和钩子改写。专题旧「待修」应指向 96。 |
| ISSUE-96 | issues.md:42 · issue-96-branch-instance-identity.md:1 | 已闭合 | `compose_v2/instance_identity_test.go:69,149,191` 验跨 Resume、静态边空 token 及 wire，`send_target_validation_test.go:53` 验未注册目标，`multi_instance_test.go` 验同目标成功兄弟保留。 |
| ISSUE-97 | issues.md:41（无独立专题） | 内置后端核心已闭合，外部后端契约与跨系统幂等见下 | `e5f4c9a`、`fe0fc64`、`a489d8f`。见 `sql/checkpointer_lease.go:46`、`redis/checkpointer_lease.go:74`、`agent_v2/abandon_concurrency_test.go:61,156`、`redis/checkpointer_conformance_test.go:29`、`sql/conformance_sqlite_test.go:50`。 |
| ISSUE-98 | issues.md:39 · issue-98-conversation-history.md:1 | 主体已上线，残余拆分见下 | `agent_v2/history.go`、`history_slot.go:649`、`history_conformance`，`history_external_test.go:39,90`、`history_slot_test.go:45`、`history_concurrent_input_test.go:37`、`history_graphagent_order_test.go:371` 验外部成员、同名实例、原始输入认领、纯 GraphAgent 读写入口。历史专题后半按现况清账。 |
| ISSUE-99 | issues.md:40 · issue-99-listing-invariant-broken-by-kv.md:1 | 主编号已闭合，关联审计拆分见下 | 旧增量 listing 入口已删除，技能候选通过模型工具定义持续提供，见 `agent_v2/skill_references.go:71` 和 Skill tests。其余四份同编号文档记录状态架构、根因、修法评审与转交能力，不能沿用主编号的单一关闭状态。 |

## 混合条目与同编号主题的拆分

| 来源 | 核验状态 | 现状、证据与可行动项 |
|---|---|---|
| 66、98 · issue-98-conversation-history.md:416、:507–511 | 决策，重复 `doc/code/todo.md:343` | 持久摘要已落地，保留原始历史并通过 `agent_v2/compaction_boundary.go` 投影，`compaction_boundary_test.go:39,83,117,143`。MicroCompact 的缺省 namespace 随 sid，`microcompact.go:132–149`，同 Run 去重见 `microcompact_offload_dedup_test.go:45,100`。独立定义跨 Run 内容寻址、TTL/配额及向部署方交付会话级回收责任，独立于摘要。 |
| 67、99 信号相关 · 本地 `fb1f22e` | 实现待集成 | `git log e185749..fb1f22e` 只有隔离 AG-UI 展示结果并绑定摘要审批视图的提交。它解决摘要启用前后审批的授权范围、AG-UI 展示副本与旧 memos 的重放边界。`e185749` 不包含该修复。分支回归见 `autocompact_approval_resume_test.go:16,113,171,244`、`autocompact_nested_approval_test.go:18`、`agui/tool_result_once_test.go:324` 及 `agui/tool_result_legacy_memo_test.go`。作为集成项跟踪，避免把旧摘要主体或 ISSUE-99 控制信号重新打开。 |
| 70 · issues.md:132–134，issue-70-checkpoint-evolution.md 的 Phase 4 | 设计或未实现 | 通用业务 typed state 迁移和 `SelfHistoryByNS` 的历史 API 方案没有当前提供者。保留真实业务触发条件。历史归属槽和执行 namespace 有不同寿命，按现有 API 不能假定可互换。SaveBatch 的现行契约由 D10 固定。 |
| 70 · SaveBatch | D10 已关闭 | 内存、Redis、SQL 按 namespace 字节序落档，遇错停止且保留此前写入。旧文的批量原子承诺由现行接口和中项失败回归替代。 [接口](../../compose_v2/checkpointer.go) |
| 73 · issue-73-v2-doc-audit-tracking.md:111–118、:216–279 | 文档欠账与可选续审 | 核心 P0/P1 文档、速查项与旧缺失的 Store/Graph/TypedGraph 示例已有入口。专题仍列“未写”“剩余 P1”、以及 R7/R4 审计版次与前面状态矛盾。清正文漂移。可选的决策合集、审计方法独立文档和新一轮边际审计仍是编辑决策。现有规则入口为 `AGENTS.md`、`CLAUDE.md` 及 `doc/description/three-way-comparison`，quickstart 和 SDK guide 已有文件。 |
| 88、92 · issue-88-skill-schema-dead-code.md:4、issue-92-skill-source-layering.md:73–133 | 已实现与明确边界 | 参考层正式功能、Go action 和 Skill 覆盖门禁已经上线。旧 `RunSkillScript/ErrActionNotImplemented` 被删除，仓库没有通用脚本执行承诺。92 中动态按模型空窗算预算、Vercel 数字作为触发点、每 ref 样式与可观测建议均属于原提案。当前 `config.go:1042–1043` 固定可配置两级预算和强制读取规则。真实触发率的定量验收可作为能力评估，未见当前覆盖声称达成旧论文数字。 |
| 90 · issue-90-plan-chat-web-lifecycle-prod.md | 本地恢复已修，目标部署验收 | 共享 Redis、同步存档已实现。成功终态在根档删除前持久化，重建实例可补清未确认的记录。旧版无终态证据且存档已丢失的记录按缺档处理。实际部署仍需核对入口与故障切换。 [本地恢复](#2026-11-26-plan-web-成功终态的故障恢复) |
| 93① · issue-93-handoff-modelb-audit-low.md 的 ① | D08 已关闭 | Handoff 共享视图绑定到对应的候选调用。两跳和三跳的真实编排回归区分直接接手与内层成员，并核对事件回退及 HistoryStore 的投影。 [回归](../../agent_v2/handoff_modelb_test.go) |
| 93② · issue-93-handoff-modelb-audit-low.md 的 ② | 已由持久压缩边界替代 | `agent_v2/session.go:744,779–826` 的 `SelfHistoryCompacted` 只读业务显式写入的 summary marker，默认框架 AutoCompact 走 `compaction_boundary.go`、`basic_builder.go:1253–1260` 和按视图查找。旧的“系统根本不产持久摘要”现已过时。 |
| 93③、Raw 候选 · issue-93-handoff-modelb-audit-low.md 的 ③、:69–74 | 已闭合 | `agent_v2/handoff_agent.go:650–660` 只消费已提交 typed signal，`handoff_grant.go:314` 验证程序化来源，`tool_memo_framework_test.go:34`、`conflict_abort_test.go:154` 覆盖 Commit/Resume。Raw 中悬空 tool call 经 `basic_agent.go:1118–1127` 与会话投影的标准配对修复。原先结论的“稳定 400”不代表当前路径。 |
| 97 · issues.md:41，doc/v2/checkpoint.md:636–642 | 明确边界与验收 | 内置 SQL/Redis 的任务租约覆盖同一会话的 Run/Resume/Abort，Save/Delete 有 fencing。自研 backend 需实现 `TaskLeaseProvider` / `TaskLeaseStore`（或调用方串行化）。隐式的运行检测不能把已启动外部副作用或异步 HistoryStore 变成跨系统 exactly-once。旧 “核心危害防不住” 应收敛为这些条件。 |
| 98 · issue-98-conversation-history.md:403–419、:496–503 | 多数已闭合。跨 writer 全序为边界。否决重算的历史语义待定 | 当前多个编排入口自带 writer，显式 `WithHistoryCtx` 可提供一个共享写入器，`history_cfgwalk_test.go:130` 有断言。并发分支天然没有固定全局顺序，且外部历史存储的 append 归属独立于图回滚。`basic_builder.go:1260,1600` 与 `history.go:1141–1186` 在成功的节点体提交给异步历史。没有定位到撤回已经 append 的通用生产入口。对显式 `CondFailRerunFrom` 重算已成功之任务的重复历史，专题有旧实测，当前源码仍允许这一序列。本轮未重新复现，宜先用真实 GraphAgent、HistoryStore 复核，决定审计日志保留还是模型投影排除。 |
| 98 · issue-98-conversation-history.md:473–495 | 明确契约 | 已选同一会话沿用父 writer。Sequential 源端标记可重算的重复输入，Reflect/Plan 留下只有派生消息保存的 critique 或任务指示。业务外壳和 hook 脱敏后只留改写视图，避免在补记时重引入原话。见 `member_dispatch.go`、`history.go:1183–1186` 及 99-state :1994–1996。 |
| 98 · issue-98-conversation-history.md:504–506、:512–515 | 普通配对已闭合。新任务继续语义与更广持久化边界 | `history_abort_close_test.go:51,165`、`history_dedup_query_test.go:81`、`abandoned_tasks_test.go:93,468` 验放弃后配对、同一任务边界和清档失败。append-only 会保留原用户问题。是否向模型标记已放弃的整段意图仍是独立策略，与 `doc/code/todo.md:481` 的具体动作保全残余分开核对。`agent_v2/config.go:302–320` 已补 HistoryCompactor 的工具消息与配对契约。 |
| 98 · issue-98-conversation-history.md:535–564 #1–4、#6–7 | 主要已闭合 | 位置归属 + 共享 writer 锁内认领 + 稳定原始输入 ID + 边界记录外部执行体。源 `agent_v2/history.go:1080–1138,1620`。测 `history_slot_test.go:45`、`history_external_test.go:39,90`、`history_concurrent_input_test.go:37`、`history_identity_test.go:323,373,427,526`。同名不同注册槽、多跳、重启与普通共享扇出已有正向断言。旧“表中 1–5 全开”的状态不再成立。 |
| 98 · issue-98-conversation-history.md:535–564 #5、#8、#9 | 显式约束与故障验收 | 自定义 GraphAgent 业务 NodeFunc 没有静态成员表，`graph_agent.go:263,455` 可用显式历史上下文。现有调用方显式配置与 `history_slot.go:533,573,649` 有界去环的配置借用为两条入口。外框看不到业务 NodeFunc 中动态成员，原先无界的静态递归不适用。共享输入的 claim 与异步后端 Append 分离，`history.go:1080–1138`。后端最终失败仍为尽力保存，另需明确业务是否接受丢失一段历史。同 Run 延迟、真正 Append 失败与读失败的测试要分别判定，`history_identity_test.go:580` 是已存在的读失败对照。 |
| 99 · issue-99-fix-review.md:12–21、:23–243 | 六项实施复审，详见根因行 | 文档反复出现的成员记忆、key、持久 active、wire 归属、annotation、重放均为同一组六项，不重复计数。:235 跨批裁决已经由 typed signal 冲突收敛，`conflict_abort_test.go:154` 验终局冲突与副作用不重放。按不同来源再合并与本批工具顺序是不同语义，保留文档历史对照。 |
| 99 · issue-99-root-causes.md:161–170 位 1/2 | 已闭合 | StoreMemory 成员写入和 key 不共享单个扁平地址。业务 scope 仍可观察但不当授权来源，`agent_v2/member_dispatch.go:92–94`、`basic_agent.go:2040,2062,2120`、`store_memory_writer_test.go:22`、`store_ctx_test.go:624`、`store_memory_error_propagation_test.go:361`。 |
| 99 · issue-99-root-causes.md:161–170 位 3/4 | 已闭合。复用同 owner/thread 仍依部署鉴权 | `agent_v2/handoff_agent.go:808–813,844–853` 写读清理统一 Owner，`handoff_owner_isolation_test.go:24,91`。`agui/handler.go:258,310,502` 和 `a2a/server/executor.go:126,219,261,342` 要求解析并明确传递 Owner。授权和历史身份分层，单拿 thread ID 已不足。 |
| 99 · issue-99-root-causes.md:161–170 位 5/6 · issue-99-handoff-control-signal.md:61–71 | 已闭合，控制信号施工为重复记录 | `compose_v2/signal.go`、`agent_v2/handoff_grant.go:252,314`、`handoff_agent.go:650–660`、`tool_memo.go`。`handoff_to_api_test.go:16,44,112`、`tool_memo_framework_test.go:34`、`conflict_abort_test.go:154`。只有获得转授的执行提交后信号可消费，持久化成功的调用重放信号与发生失败的分支隔离。外部副作用与 checkpoint 写之间的崩溃窗口仍需业务幂等。 |
| 99 · issue-99-root-causes.md:276–288 · issue-99-handoff-control-signal.md:24–59、:99–127 | 大多已决，物理隔离 proposal 未实现 | 保持树形候选并显式 `RegrantHandoffTo`。StoreMemory 缺项另见根因位 1/2。业务供给的通用 Store 仍由应用控制，agent 层按 Owner、实例和线程命名，不能据此承诺业务的 Store 客户端无法改共享数据。缺工具的软失败和授权错误由实际工具派发处理，测试见 `TestToolsFn_HallucinatedToolDoesNotAbortRun`。 |
| 99 · issue-99-handoff-control-signal.md:287–294 #5 | 已明确撤回 | `issue-99-fix-review.md:276–279` 明确撤回改为 opt-in，应保留 Handoff 的跨轮延续。当前 `agent_v2/handoff_agent.go:43–49,796–829` 以稳定 ThreadID 跨 Run 延续，无 ThreadID 时回落 RunID。 `handoff_modelb_test.go:162` 断言延续，持久化隔离由 Owner 解决。 |
| 99 · issue-99-handoff-control-signal.md:287–294 #6 | 已闭合 | Owner 隔离见根因位 3，`handoff_owner_isolation_test.go:24`。 |
| 99 · issue-99-handoff-control-signal.md:287–294 #7 | 已随 C18 实现 | `WithHandoffTargets` 按来源注册名限定出站目标，空目标列表会让成员接手后自行作答。[目标策略](../v2/handoff.md#82-按来源限定目标与按次暂停) · [回归](../../agent_v2/handoff_policy_test.go) |
| 99 · issue-99-handoff-control-signal.md:287–294 #8 | 已随 C18 实现 | `WithHandoffPaused` 和 `WithResumeHandoffPaused` 在本次 Run 或 Resume 隐藏转交工具并拒绝新的程序化转交。[暂停语义](../v2/handoff.md#82-按来源限定目标与按次暂停) · [回归](../../agent_v2/handoff_policy_test.go) |
| 99 · issue-99-state-architecture.md:1003–1066、:1888–1896 | 明确撤回与架构决策 | 第一版的纯根写入器、静态递归、通用 Message.ID 直接去重、scope alias 及其他兼容性改变被文档主动挡回。跨 checkpoint append-log/历史留存只能作为独立设计议题，当前 `compose_v2/checkpointer.go` 与 `agent_v2/history.go` 的状态职责不会自动提供它。不把历史方案步骤计为未完成代码。 |
| 99 · issue-99-state-architecture.md:1898–1911 | 四个主洞已闭合 | `agent_v2/member_dispatch.go`、`history_slot.go:649–667`、`history_external_test.go:39,90`、`history_tenant_conflict_test.go:21`、`history_resume_symmetry_test.go:120` 与 `plan_graphid_stability_test.go:25`。恢复写入、明确 scope、外部补记与 Plan GraphID 稳定均有入点或测试。非内置编排接入需要显式 ctx 和既有 writer 契约。 |
| 99 · issue-99-state-architecture.md:1915–1923 | 归属设计边界与评测，不复开实例隔离 | checkpoint 执行身份见 96。历史 slot 是业务归属，会跨多跳或同目标输入稳定。 `agent_v2/run_subagent.go` 按位置与 agent scope 写历史。若确有逐次 SendFrom 及 GraphAgent 改写叶子归属的审计需求，应独立定义是否添加实例维度。还没有此决策对应的强契约。可以独立测量深嵌套的回执传播开销。 |
| 99 · issue-99-state-architecture.md:1985–1999 #1–4 | #1 #2 主路径已闭合，#3 明确取舍，#4 只留多重混合精确拓扑验证 | `graph_agent.go:263,455` 与 `history_graphagent_order_test.go:371` 已直接覆盖顶层 GraphAgent。工具完成账复用，`tool_memo_test.go:76,145` 验 Resume 保留成功调用且不再执行。外壳改写后不补记原文是文档主动选择。共享输入 claim `history.go:1080–1138` 与 `history_concurrent_input_test.go:37`、`history_identity_test.go:373` 已覆盖核心。没有把任一测试等同于旧 `Handoff(Parallel(Seq(Basic)×3))` 含慢后端的精确拓扑。 |
| 89 · issue-89-reasoning-content-thinking-model.md，历史 TODO 570 | 已修复，官方变体验收归 A07 | DeepSeek 官方和 OnePaaS 上的 Qwen 均已通过四轮回放、第四轮关闭 thinking 和独立的中途关流验收。A07 仅余暂缓的 Claude 官方用例。[官方端点记录](#2026-12-09-a07-官方端点验收) · [OnePaaS 四轮实测](#2026-12-04-a07-onepaas-四轮验收) |
| 94 · issue-94-dangling-cp-nonterminal-error.md，doc/code/todo.md:469–470 | 主体关闭，文档兼容说明 | `CPStatusFailed` 与 `ListPending` 的展示分类仍保留。引擎与 agent 显式恢复以 `HasResumableWork` 判断。直接 compose 图保留失败后自动加载可续档的用法，旧状态门禁的承诺需删改。 |
| 99 · issue-99-state-architecture.md:1429 #5 | Agent 层已闭合，引擎层显式契约 | `agent_v2/basic_agent.go:701–708`、`fresh_run_signal_test.go:51,238`、`cross_task_isolation_test.go:39`。直接 `compose_v2.Run` 有存档时默认恢复，需明确以 `WithFreshRun` 开新任务。 `compose_v2/recover_or_start_test.go:220` 有对照。与 `doc/code/todo.md:566` 同一事项。 |
| 99 · issue-99-state-architecture.md:1430–1431 #6–7 | 默认有历史后端的跨 Run 无极限累积已缓解，绝对 token 上限是独立边界 | `agent_v2/history_read.go:297–307` 只读普通消息窗口所需的后段，更早的 Skill body 可重新激活。 `history_read_internal_test.go:99,178` 和 `history_tail_read_test.go:95`。当前 `basic_agent.go:1134–1189` 仍保留读入窗口中的保护内容及工具配对，所以长度或 token 不等于普通消息上限。明确读全量、自设 HistoryCompactor 和无历史后端路径按各自契约评价。默认 Skill 参考按需读见 ISSUE-92。 |
| 99 · issue-99-state-architecture.md:1432 #8 | 分页及过滤已闭合，保留策略另议 | `agent_v2/history.go:85–93` 已实现 Limit/Before/条件过滤，`history_read.go:297–307` prompt 自动读尾，`doc/code/todo.md:412` 也明确落地。HistoryStore 的公开契约为 append-only，通用 retention/delete/审计导出会改变业务存储边界，独立决定。 |

## 悬空工具调用历史收尾 · test e185749

- **已关闭的阶段与验收**。doc/code/dangling-toolcall-fix-notes.md:14–34 中的审批 query 身份、共享配对判据和零结果工具轮保留文本均已有实现。compose_v2/interrupt.go 的 AskQuery 持久身份和 agent_v2/basic_agent.go:1483、1532 使用同一配对判据。TestDanglingToolCalls_AgreesWithRebuild 与 TestDropDangling_PureToolCallRoundKeepsTheRecord 锁定。approve_always 的旧跨任务缺陷见 TestApproval_ApproveAlwaysDoesNotLeakAcrossTasks。
- **显式 Abort 和已落盘的共享取消**。agent_v2/resume_helpers.go:119–150、156–227 占用任务放弃许可，根档删成功才按原历史归属补写。agent_v2/history_slot.go:749–781 按 HistoryKey 和 TaskID 加载并保留原声明的 agent 归属，已有结果则跳过。TestHistory_AbortClosesUnansweredToolCalls、TestHistory_ReusedToolCallIDAcrossRoundsAndTasks、TestHistoryTaskSpan_AbortCloser_OtherTasksInBetween。共享 AG-UI 在 agui/shared_session.go:224–283 持久保存取消意图，清档与进度原子提交，补历史失败保留记录。Redis/SQLite 跨进程用例及 sql/agui_cancel_session_test.go 中的后台 resolver 退出用例验证。后台只扫描已持久接受的取消，普通挂起可继续。
- **已接受取消后的进程内容量或 TTL 回收已关闭**。agui/handler.go:1312–1333、1380–1386 只要旧条目留有 abortCtx，就在原取消 owner、thread 和历史环境重试。TestHandler_EvictionCompletesTaskHistory 的 cancelled 子用例先触发 abort_failed 后再容量或 TTL 回收，包含跨 owner 触发及动态 HistoryOwner，断言删除旧档、确实写入 C1 配对结果、工具执行 0 次。因此旧笔记:35 对“淘汰/TTL 一律只删档”的表述过宽。
- **普通进程内 TTL/LRU 回收（2026-11-25）**。回收从进程内挂起入口取得放弃许可，清理已配置的存档后向原历史后端及分区补写缺失结果。清档失败保留挂起入口并跳过补写。补写失败保留进程内收尾入口，后续回收或同线程新 Run 可继续收尾。已配置存档的任务返回 `cleanup_pending` 拒绝答复，仍可重试取消。TestHandler_EvictionCompletesTaskHistory 通过 HTTP 验证跨 owner 触发的 TTL、容量回收、无存档后端的回收，以及删档和补写分别失败的恢复。旧实现已移除挂起入口，工具调用仍缺少结果。
- **已确认终态的补偿（2026-11-25）**。初次 Run 在审批挂起后异常退出，旧实现删档并移除入口，持久历史留下无结果的工具调用。进程内修复保留原任务及实际历史后端，删档和补写可分别重试。共享修复将终态身份持久化，删档与更新进度原子提交，补写后移除会话记录。SQLite 双连接及后台接手验证原分区只有一条补写，工具执行零次。续跑先绑定原历史后端，避免将真实工具结果写进本次 HTTP 中间件切到的另一库。
- **终态证据边界**。已标记 Closing 的共享旧档由同身份的请求认领。没有终态标记的共享挂起任务仍可续。进程直接退出且未保存会话映射时，应用凭可核实的原任务身份处理存量。异常 Resume 保留原续跑现场，终态补写不会推断工具是否实际执行。
- **同线程替换在原历史分区收尾**。AG-UI 为旧任务补齐工具结果，补写失败时保留重试入口。新 Agent 入口通过 `WithSettledAbandonedTask` 核对任务冲突。独立调用 Agent 时，`WithAbandonedTasks` 仍按当前历史写入器尽力收尾。 [进程内跨历史分区回归](../../agui/replacement_history_test.go) · [共享 SQLite 回归](../../sql/agui_replacement_history_test.go)
- **进程内 AG-UI 的存档分区（2026-11-27）**。首次运行选择的易失分区与任务同寿命。两分区故障注入在原版复现续跑读取错误分区、替换跳过实际删档故障、取消和容量回收清错分区。修复版从原分区续跑并执行工具一次。替换失败保留原档，重试成功后清理原档，另一分区的同名槽始终保留。 [回归](../../agui/checkpoint_partition_test.go) · [分区契约](../v2/agui.md#共享会话)
- **直接放弃旧任务的分区（2026-11-27）**。原版在两个内存分区上跳过旧档实际删除并提前补写历史，在两个 SQLite 分区上也未检查旧档所在的租约。修复后，旧任务许可与删除使用按其 RunID 解析的固定句柄。原分区删除失败会保留待答记录，重试成功只补一次。会话记录的实际分区不符时保留旧档和历史。 [删档顺序](../../agent_v2/abandoned_partition_test.go) · [SQLite 租约](../../sql/checkpointer_process_test.go)
- **明确设计**。NextTask 只换 RunID，旧任务可续（agent_v2/session.go:167、195。TestWithAbandonedTasks_NotGivenLeavesPendingTaskResumable）。阶段 3 的整会话写边界扫描已否决，不能在并发可续期间全局合成。当前合成文案不声称工具未执行，精细分档是独立可选方案（doc/code/dangling-toolcall-fix-notes.md:35–37，agent_v2/history_slot.go:769–773）。

## 历史 TODO 逐条核验

来源行对应 [历史 TODO 快照](todo-history.md)。归并列的 ID 指向[现行清单](todo.md)，L 加数字表示合并到本表的另一条历史记录。维护记录、已决选项和旧优先级快照仍在原位可查。

### 多子项的实质拆分

| 位置 | 子项 |
| --- | --- |
| L24 | (a) SQL CI Job 验收，(b) 路由业务样本，均独立外部阻塞。 |
| L289 | ① 调用方 ctx 已结束而业务错掩盖原因，需要对尚存入口确认，② GraphID 冲突已修 / NoPending 本地消费保留，③ 公开错误分类仍开。 |
| L356/L363 | L356 ① visit 两维拆分延期 ② replay-safety 变调用单元属性延期。L363 ① 序列化 godoc 警示 ② 公开符号示例，按当前覆盖细查。 |
| L373 | ① 第三层确定性内容压缩已兜底 ②a–d 单条可控裁剪已交付 ③ 压缩下界/换模型观察还有残余。 |
| L393 | ① 显式重载与 ④ 递归发现归 C11 完成。② paths 条件激活、③ safe properties、⑤ 严格命名、⑥ Markdown shell、⑦ MCP 来源、⑧ 自迭代保留原场景和立项条件。 |
| L395/L403 | L395 ① 过滤前配额实际折损 ② 空 namespace 边界在非合规输入下才命中 ③ nil 元素修复。L403 ① 归属过滤修复 ② 预分配小瑕 ③ 恒真判断已移除。 |
| L401 | ① 确认守护测试覆盖责任，② 全称断言 AST 普查，③ golden 可观察行为。 |
| L404 | ① Reason 入参共享 ② errors.Join 多中断取首个 ③ 空 query 有兄弟的处理 ④ ListNamespaces 字节序已有契约和断言。 |
| L406/L407 | L406 的便签列读写及可追溯历史检索归 C12 完成。留存由 Store 应用配置管理。L407 独立的完成判定、上下文状态和进展配置。 |
| L408–410 | L408 的宿主分层/执行能力按产品选择。L409 (a) 摘要 prompt (b) 边界提示 (c) 强制压缩的持久存储。L410 (a) 风险默认与规则覆盖 (b) 定好后的配置示例。 |
| L422/L423 | 旧工具 goroutine 跨层与跨重启局限依原定义。e185749 的显式耐久后台子 agent 另有提升，不重复新建同类通用能力票。 |
| L425/L481 | L425 (a) 体量 (b) 备忘标注覆盖 / 视图审批。L481 前置阶段 0/1/4 已做，补结果分显式 Abort、可持有的 AG-UI 同 thread 替换、其它淘汰/上游 A2A 归属路径。 |
| L490/L547 | L490 ① 数值真相等 ② 复合结构读回形状 ③ struct 完整往返均有当前证据。L547 ① 图外生命周期 ② 外来 ctx 无可信出处，旧建议暂不改公开 API。 |
| L566/L574/L575 | L566 ① 新/恢复入口契约 ② 主动重用 ID 的孤档边界 ③ 分身份设计。L574 frontier 元组已有、其它结构待证。L575 BasicAgent 显式前缀改善、Plan 随机名已修、低阶 builder 与显式同名拓扑仍取决于用户命名。 |
| L585 | build/worker 删除目标后失败分类为待证设计。每步新增 build 节点观测和拓扑变更在历史说明中，不当任务重复排。 |

## 本次定向验证

在 e185749 执行 Go 1.26.4 的只读、离线根模块测试，结果四个包通过，9 个用例。

- agent_v2。ApprovalPrompt_InSystemPreamble，HandoffBatchVisibility_HistoryCarriesSiblingToolResults，RepeatTool_DeniedCallsStillCount，SoftLanding_HardToolCallNotExecutedAfterResume，ToolSearch_RevealedSurvivesResume。
- observability。HalfInstall_WarnsOnce，ErrorMessage_RedactedBeforeTruncated。
- compose_v2。历史 C2_SaveBatch 只覆盖成功路径。D10 的中项冲突回归已固定部分失败契约。
- mcp。Hub_ReconnectFinishingAfterClose_DiscardsNewClient。

未访问 GitLab，未调用真模型，未重新执行发版门禁。fb1f22e 使用提交和配套回归作为历史证据。

### 近期修复、审计和旧优先级快照 · 73 条

| 原行 | 条目 | 原标签 | 核验状态 | 去向 | 核对依据 |
| --- | --- | --- | --- | --- | --- |
| L9 | AG-UI 取消扫描用固定期限的独立租约。后台补偿、新 Run 和挂起查询在工厂返回后按会话租约重读任务。 轮询 · 会话 | P2 修复 | 完成 | — | 552685b。agui/cancellation_recovery.go。独立租约和工厂之后的同锁重读。 · 基线关联提交 552685b（fix: 修复合并复审中的取消补偿与续跑回归） · 现存入口 [agui/cancellation_recovery.go](../../agui/cancellation_recovery.go)、[agui/shared_session.go](../../agui/shared_session.go) · 原文溯源 552685b0（仅文档溯源） |
| L10 | AutoCompact 从实际恢复的存档识别旧摘要寻址。 摘要相位 | P2 修复 | 部分关闭 | A01 | 552685b 在 e185749 中恢复旧公开和内置摘要。fb1f22e 复审发现旧相位归属歧义、视图变化可复用旧批准，修复分支改为重提问。 · 基线关联提交 552685b（fix: 修复合并复审中的取消补偿与续跑回归）、e185749（feat: 支持持久后台子 Agent 与离线路由评测） · 原文提交 b7c2241（Merge branch 'codex/agui-idle-cancel-recovery' into test）、3de5276（fix(agent): 清理 BasicAgent 的 AutoCompact 断路器） · 现存入口 [agent_v2/autocompact.go](../../agent_v2/autocompact.go) |
| L11 | BasicAgent 工具结果在节点提交后发给 AG-UI，沿用前端调用实例，支持展示副本和隐藏结果。 适配器 | P2 修复 | 部分关闭 | A01 | 552685b 落地提交后发事件及隐藏结果。显示副本跨后置改写和恢复的剩余问题在 fb1f22e 修复。 · 基线关联提交 552685b（fix: 修复合并复审中的取消补偿与续跑回归） · 现存入口 [agui/adapter.go](../../agui/adapter.go) · 原文溯源 552685b0（仅文档溯源） |
| L12 | AutoCompact 备忘指纹包含影响压缩保护和转存的标注。 前缀指纹 | P2 修复 | 完成 | A01 | 552685b 落地已知标注下的备忘失效。摘要视图的授权独立性另见 P1-C。 · 基线关联提交 552685b（fix: 修复合并复审中的取消补偿与续跑回归） · 现存入口 [agent_v2/compaction_memo.go](../../agent_v2/compaction_memo.go) · 原文溯源 552685b0（仅文档溯源） |
| L13 | Redis Checkpointer 独立编码任务 ID，提供已有存档的离线迁移。 迁移说明 | P2 修复 | 完成 | A02、D04、D07 | Redis 迁移已随 552685b 集成。实际存档的 dry-run/执行随发版，见 doc/release/next.md。 · 基线关联提交 552685b（fix: 修复合并复审中的取消补偿与续跑回归） · 现存入口 [doc/release/next.md](../../doc/release/next.md) · 原文溯源 552685b0（仅文档溯源） |
| L14 | AG-UI 轮询租约与业务任务分开存储。 共享会话 | P3 修复 | 完成 | — | 552685b。agui/shared_session.go 下补偿租约与 RunID 分域。 · 基线关联提交 552685b（fix: 修复合并复审中的取消补偿与续跑回归） · 现存入口 [doc/v2/agui.md](../../doc/v2/agui.md) · 原文溯源 552685b0（仅文档溯源） |
| L18 | make test 四模块通过，make cover 的核心包门禁全部达标，合并覆盖率 88.5%。SQLite 回归覆盖进程退出、无 HTTP 请求时的补偿、慢工厂接管与迟到… | 验收／文档记录 | 验收记录 | — | 552685b 原有 88.5% 覆盖率报告与 SQLite 证据。本次另在 e185749 复跑四模块默认测试。 |
| L19 | Redis 真库验证存档迁移、一致性及 AG-UI 取消补偿。PostgreSQL 和 MySQL 真库集成通过。嵌套、Plan Web mock 和 A2A HITL 冒烟通… | 验收／文档记录 | 验收记录 | — | 552685b 档案区分本地 Redis、PG/MySQL、嵌套与 SSE 冒烟。GitLab 实际 Job 见 L24/L488。 · 基线关联提交 552685b（fix: 修复合并复审中的取消补偿与续跑回归） · 原文溯源 552685b0（仅文档溯源） |
| L23 | OpenAI 的 Chat Completions 和 Responses 已有流式与工具调用真模型用例。有 OPENAI_API_KEY 时运行并记录结果。运行入口为 go … | 验收／文档记录 | 验收通过 | A04 | 2026-11-18 在 OpenAI 真实服务端以 `gpt-5.4-mini` 跑通四项。 [实测结果](../description/smoke-test-recipes.md#2026-11-18-实测结果) · [冒烟用例](../../example/model/openai_smoke/openai_smoke_test.go) · 原文溯源 552685b0（仅文档溯源） |
| L24 | PostgreSQL / MySQL 的 GitLab Job 结果在发版验收时核对。业务路由门槛等脱敏样本与人工标注到位后复测。 发版检查 · 路由评测 | 验收／文档记录 | 外部验收 | A02、A03 | ① P1 用脱敏业务样本和人工标注复测阈值，见 L284。② P1 核对指定发布 SHA 的 PostgreSQL/MySQL GitLab Job，见 L488。 · 现存入口 [doc/release/next.md](../../doc/release/next.md)、[doc/v2/route-decider.md](../../doc/v2/route-decider.md) · 原文溯源 552685b0（仅文档溯源） |
| L32 | OnModelEnd 原地改写未发 replacement，A2A 最终输出仍为原文 | F1 / P1 已修 | 完成 | — | e30501b/02501b4 历史审计修复。TestOnModelEnd_InPlaceRewriteKeepsStreamIdentity。 · 基线关联提交 e30501b（fix: 修复 Agent 与编排的消息归属和恢复契约）、02501b4（Merge branch 'codex/agent-orchestration-audit-fixes' into test） · 原文溯源 e30501bd（仅文档溯源） |
| L33 | AutoCompact 摘要模型 Ask 后，答案被隔离逻辑清掉，Resume 重复提问。跨版本恢复见合并复审修复 | F2 / P2 已修 | 完成 | A01 | e30501b/02501b4 修首轮答案隔离。跨版本归属/视图绑定另见 L10/L12。 · 基线关联提交 e30501b（fix: 修复 Agent 与编排的消息归属和恢复契约）、02501b4（Merge branch 'codex/agent-orchestration-audit-fixes' into test） · 原文溯源 552685b0（仅文档溯源） |
| L34 | OnModelStart 替换 slice 元素被误判未改写，瞬态内容写入跨 Run 压缩边界 | F3 / P2 已修 | 完成 | — | e30501b/02501b4。TestOnModelStart_EditedViewStaysOutOfCompactionHistory。 · 基线关联提交 e30501b（fix: 修复 Agent 与编排的消息归属和恢复契约）、02501b4（Merge branch 'codex/agent-orchestration-audit-fixes' into test） · 原文溯源 e30501bd（仅文档溯源） |
| L35 | Parallel.Resume 带原 Session 时丢失已成功兄弟的事件隔离 | F4 / P2 已修 | 完成 | — | e30501b/02501b4 独立复审归档。保留已成功分支事件的隔离。 · 基线关联提交 e30501b（fix: 修复 Agent 与编排的消息归属和恢复契约）、02501b4（Merge branch 'codex/agent-orchestration-audit-fixes' into test） · 原文溯源 e30501bd（仅文档溯源） |
| L36 | Reflect 同名 actor/evaluator 在 Session 历史降级路径混淆角色 | F5 / P2 已修 | 完成 | — | e30501b/02501b4 独立复审归档。Reflect actor/evaluator 历史槽区分角色。 · 基线关联提交 e30501b（fix: 修复 Agent 与编排的消息归属和恢复契约）、02501b4（Merge branch 'codex/agent-orchestration-audit-fixes' into test） · 原文溯源 e30501bd（仅文档溯源） |
| L37 | Plan 临时成员 historySlot 与合法注册名 tmp_step_0 碰撞 | F6 / P2 已修 | 完成 | — | e30501b/02501b4。Plan 临时成员派生槽与业务注册名分域。 · 基线关联提交 e30501b（fix: 修复 Agent 与编排的消息归属和恢复契约）、02501b4（Merge branch 'codex/agent-orchestration-audit-fixes' into test） · 原文溯源 e30501bd（仅文档溯源） |
| L38 | interface channel 正常写入后，Restore 按精确类型拒绝恢复 | F7 / P2 已修 | 完成 | — | e30501b/02501b4。compose_v2/interface_channel_resume_test.go。 · 基线关联提交 e30501b（fix: 修复 Agent 与编排的消息归属和恢复契约）、02501b4（Merge branch 'codex/agent-orchestration-audit-fixes' into test） · 原文溯源 e30501bd（仅文档溯源） |
| L39 | LastValue 同一逻辑超步的写入者冲突跨部分 Resume 漏判 | F8 / P2 已修 | 完成 | — | e30501b/02501b4。写入者恢复回归由审计报告索引。 · 基线关联提交 e30501b（fix: 修复 Agent 与编排的消息归属和恢复契约）、02501b4（Merge branch 'codex/agent-orchestration-audit-fixes' into test） · 原文溯源 e30501bd（仅文档溯源） |
| L41 | 摘要的控制错误传播已随 F2 修复。取消清理补偿、并发预算与工具账编码已完成，见优化复审。 | 验收／文档记录 | 完成 | — | L33 和 25d648e。性能/取消优化与放弃任务语义的历史验收。 · 基线关联提交 25d648e（fix: 补偿取消清理并优化编排执行与工具账） · 现存入口 [doc/review/agent-orchestration-audit-2026-11-12.md](../../doc/review/agent-orchestration-audit-2026-11-12.md) · 原文溯源 25d648ed（仅文档溯源） |
| L43 | 持久化 AG-UI 的取消意图与清档进度已写入共享会话，见重启复审。 | 验收／文档记录 | 完成 | — | 8ff2d00/a96009d/552685b，AG-UI 共享会话取消意图和清档进度。 · 基线关联提交 8ff2d00（fix: 让 AG-UI 取消清理跨进程恢复）、a96009d（fix: 索引化 AG-UI 取消补偿并协调多实例轮询） · 现存入口 [doc/review/agent-orchestration-audit-2026-11-12.md](../../doc/review/agent-orchestration-audit-2026-11-12.md) · 原文溯源 8ff2d009（仅文档溯源） |
| L44 | 取消补偿索引与轮询租约已在 a96009d 落地，见索引复审。 | 验收／文档记录 | 完成 | — | L43/L9。a96009d 的索引/L9 解决慢工厂扫描回归。 · 原文提交 a96009d（fix: 索引化 AG-UI 取消补偿并协调多实例轮询） · 现存入口 [doc/review/agent-orchestration-audit-2026-11-12.md](../../doc/review/agent-orchestration-audit-2026-11-12.md) |
| L53 | Stage 1-7 全部完成，v1 (agent/ + compose/) 已删，v2 = main 唯一实现。 | 验收／文档记录 | 完成 | — | compose_v2 和 agent_v2 是仓内实现，见 doc/v2/migration-history.md。 · 原文溯源 877aea13（仅文档溯源） |
| L57 | go run ./example/orchestration/channel_smoke (5/5) | 验收／文档记录 | 例行验证 | — | 频道冒烟 example/orchestration/channel_smoke，按改动验证。 · 现存入口 [example/orchestration/channel_smoke](../../example/orchestration/channel_smoke) · 原文溯源 877aea13（仅文档溯源） |
| L58 | go run ./example/orchestration/nested_smoke (12/12) | 验收／文档记录 | 例行验证 | — | 嵌套冒烟 example/orchestration/nested_smoke，按存档改动验证。 · 现存入口 [example/orchestration/nested_smoke](../../example/orchestration/nested_smoke) · 原文溯源 877aea13（仅文档溯源） |
| L59 | go build -o /tmp/web ./example/orchestration/plan_chat_web && /tmp/web -mock -addr :1999… | 验收／文档记录 | 例行验证 | — | 见 doc/description/smoke-test-recipes.md 的 Plan Web mock，按 SSE/HITL 改动验证。 · 现存入口 [example/orchestration/plan_chat_web](../../example/orchestration/plan_chat_web) · 原文溯源 877aea13（仅文档溯源） |
| L79 | 流式截断 / 出错被当成正常完成——连同「streamOrGenerate 把 Stream 的任何错都当成流不支持」一起修（实测 429 后 84ns 就改打 Generat… | 历史快照 | 重复 | L294、L355 | OpenAI finish_reason 契约见 model/openai 的流完整性回归。流降级限制为 ErrStreamUnsupported。 |
| L80 | AG-UI 标准审批答案被当成拒绝（{"approved":true}、Yes. 都落进拒绝分支，实测） 已修（2026-10-19，fix/approval-answers） | 历史快照 | 重复 | L307 | agui 审批载荷按照 query 的 responseSchema 校验，非法答复保留挂起。 |
| L81 | 中断时根 cp 写失败，agui / a2a 仍当成正常挂起（实测：用户答完续跑找不到存档，工具 0 次执行） 已修（2026-10-19，fix/interrupt-not-… | 历史快照 | 重复 | L315 | 根档写入出错走 ErrCheckpointNotPersisted，AG-UI/A2A 的存档错误独立终止。 |
| L91 | 🟢 abort 清掉兄弟分支的挂起档时，返回值里一个字都没提（已复现）：父图 X(问 Q1) → {A(子图,问 Q2), | 历史快照 | 已决 | Q02 | 终局清理按拥有范围删除持久存档。DeletedCount 计已删存档，调用方处理终局错误。见本批 Q02。 · 原文溯源 0365cc62（仅文档溯源） |
| L100 | 🟢 abort 退出时会话历史少记用户那句原话（已复现，对所有 abort 来源一致）：LeavesResumableCheckpoint | 历史快照 | 契约 | Q13 | LeavesResumableCheckpoint 让 abort 输入不入终局历史、已写的派生输入可能尚在。需定义不可逆退出的完整历史边界。 · 原文溯源 0365cc62（仅文档溯源） |
| L107 | 🔵 a2a/server 没有 ErrRunAborted 专属分支（pre-existing 不对称）：agui 有 run_aborted code， | 历史快照 | 重复 | D09 | A2A ErrRunAborted 的公开错误投影缺口归 L477。当前 AG-UI 部分 code 见 L289。 · 现存入口 [a2a/server](../../a2a/server) · 原文溯源 0365cc62（仅文档溯源） |
| L111 | 未查（留给下一轮）：持久后端（sql / redis）各自 DeleteSubtree 的前缀删除实现——范围判据共享 | 历史快照 | 完成 | — | compose_v2/checkpointer_conformance/cleanup.go。e5f4c9a 相关持久所有权回归。 · 基线关联提交 e5f4c9a（fix: 修复审查问题并协调共享存档的续跑与放弃） · 原文溯源 0365cc62（仅文档溯源） |
| L118 | 「错误链语义」视角 0 finding：出口新引入的 errors.Join 在 16 个下游判据 × 6 种内层错误上与 | 历史快照 | 归档 | — | 宽度错误拆分的错误链对照验收，不派生任务。 · 原文溯源 7e3d0151（仅文档溯源） |
| L124 | 「新类型能到哪些消费方」视角：宽度失控的产生点全仓只有 1 处（子图 / SendFrom / | 历史快照 | 归档 | — | 宽度失控产生点与消费者审计归档。 · 原文溯源 7e3d0151（仅文档溯源） |
| L128 | 🟡 宽度失控留毒档 已修（2026-10-23）（agent B 的 Finding 4，预存——劈分前共用 | 历史快照 | 已关闭 | L292 | 宽度失控走不可续跑的终局分支。保留的可见性余项归 Q02。 |
| L140 | 🟢 BasicAgent 出口那个 switch 没有 default（预存，agent A 登记）：末轮错误不是 | 历史快照 | 非目标 | — | 宽度达到预算仍按现有 MaxWidthError 失败，不从检查点擅自调整。 · 原文溯源 7e3d0151（仅文档溯源） |
| L144 | 🟢 agui / a2a/server 把两个 NonRetryable 类型都归进「可能瞬时、重来合理」的桶（预存， | 历史快照 | 重复 | D09 | 公开错误逐通道投影集中在 L289/L477。 · 现存入口 [a2a/server](../../a2a/server) · 原文溯源 7e3d0151（仅文档溯源） |
| L155 | 业务 Client 返回的 error 的方法 panic 照旧冲出 RemoteTool.Call，还会把 Hub.Close 永久挂住 | 历史快照 | 已关闭 | — | mcp.TestHub_BusinessErrorMethodPanic_ContainedAndCloseNotStuck 与 TestMCP_NoDirectErrorMethodCallInLogs 钉日志与关闭行为。 |
| L172 | compose_v2.MaxIterationsError.Iterations 在三条路上不是同一个量 已修（2026-10-23）： | 历史快照 | 历史快照 | — | 当时的优先级/证据。是否仍开以主表和本台账交叉定位为准。 · 原文溯源 b125b78e（仅文档溯源） |
| L182 | fallback.startIndex 在 len(members)==0 时返回越界下标 0 已修（2026-10-23）：候选为空返 -1， | 历史快照 | 已关闭 | — | fallback.startIndex 对空候选返回 -1，FallbackChatModel 对公开空集合单独校验。 |
| L188 | mcp 的 WithSerialCalls godoc 只举了「超时、调用方取消」两个例子，而统辖句是「请求发出之后没等到 | 历史快照 | 文档 | Q15 | mcp/server.go:61–69 WithSerialCalls 仅列 timeout、caller cancel 示例，panic 按 :252–255 的不可信连接处理。若补，限 godoc。 · 原文溯源 579df6aa（仅文档溯源） |
| L194 | 软降落轮遇上不守 tool_choice=none 的 provider 时，一个收尾答复都不交付（review-v7 H-02）。 | 历史快照 | 已决 | Q25 | 软降落沿用单次收尾预算，provider 硬调后按预算耗尽报告。见本批 Q25。 · 原文溯源 c1a1e4fe（仅文档溯源） |
| L202 | 同一条路上，业务 OnToolStart 里的 HITL 确认会问一个注定答不成的问题（用户答完只换来 | 历史快照 | 已关闭 | Q25 | 提前跳过无法执行的工具钩子，历史保留配对失败。挂起恢复的正对照见本批 Q25。 · 原文溯源 c1a1e4fe（仅文档溯源） |
| L207 | crew.node.instance（扇出实例维）零断言 / StartA2AServerSpan 没有一条验行为 / | 历史快照 | 已验 | A08 | 两个观测提供方在图扇出时均记录各实例的实际身份。[扇出回归](../../observability/fallback_fanout_e2e_test.go) · 原文溯源 9b2b2604（仅文档溯源） |
| L217 | mcp 两条已实现但无哨兵的不变量 2026-10-23 处理完，但结局是一条修、一条如实降级： | 历史快照 | 历史快照 | — | 当时的优先级/证据。是否仍开以主表和本台账交叉定位为准。 · 原文溯源 261caca4（仅文档溯源） |
| L218 | goOnline 的 s.closed 早退 ✅ 已配哨兵 | 历史快照 | 完成 | — | mcp/degrade_test.go TestHub_ReconnectFinishingAfterClose_DiscardsNewClient。 · 原文溯源 261caca4（仅文档溯源） |
| L224 | markOffline 的 bg.Add(1) 必须在 s.mu 内 ⚠️ 测不住，降级为注释保护（原记「挪出去 | 历史快照 | 非目标 | — | markOffline bg.Add(1) 与 Close 的旧变异无法用候选 fixture 抓住，保留注释保护。已证明 goOnline 的独立回归。 · 原文溯源 261caca4（仅文档溯源） |
| L231 | agent_v2/history_conformance 没有长 key 用例，HistoryKey godoc 也没声明可移植上限 | 历史快照 | 验收 | A18 | 查历史键长度判据和 MySQL/PG 持久替代值当前行为。已经验收的字节隔离和主键结构见 SQL conformance。 |
| L238 | approve_always 规则不分 agent（沙箱子 agent 里答的「一直允许」放行父 agent 的同名生产工具）——先定「一直允许」管 agent 还是任务 已修… | 历史快照 | 重复 | L555 | L555。 · 原文溯源 877aea13（仅文档溯源） |
| L239 | a2a 默认配置下，host 端 LLM 能替人批准远端工具 已修（2026-10-20，fix/a2a-remote-approval） | 历史快照 | 重复 | L337 | L337。 · 原文溯源 0facd299（仅文档溯源） |
| L240 | AG-UI 多轮对话在没配 WithHistory 时完全失忆（违反 1.0 MUST。三种修法选一） 已修（2026-10-21，fix/agui-caller-histor… | 历史快照 | 重复 | L301 | L301。 · 原文溯源 0facd299（仅文档溯源） |
| L241 | cp 的 GraphID 冲突判定有两把尺 已修（2026-10-20，fix/sql-graphid-one-ruler） | 历史快照 | 快照 | L290、L465 | 版本与公开契约按主表，历史优先级无单独任务。 · 原文溯源 877aea13（仅文档溯源） |
| L242 | Item.Value 的往返契约 已修（2026-10-22，fix/store-value-normalize） | 历史快照 | 重复 | L497 | L497，Store 往返已修。 · 原文溯源 0facd299（仅文档溯源） |
| L243 | errored tool span 缺 error.type 已解决（OTel 重写后失败的工具 span 标 Error、带 error.type，见 observabili… | 历史快照 | 重复 | L383 | L383。 · 现存入口 [observability/agent_hooks.go](../../observability/agent_hooks.go) · 原文溯源 0facd299（仅文档溯源） |
| L246 | 编排成员经 runMember 拿到的输入不拷贝（实测 DATA RACE，调用方的输入被改） 已修（2026-10-23，fix/p1-batch） | 历史快照 | 重复 | L558 | L558。 · 原文溯源 c194ade2（仅文档溯源） |
| L247 | WithToolFilter 执行侧不拦（实测模型硬调被过滤的工具照样执行。顺带定它算不算权限边界） 已修（2026-10-23，fix/p1-batch：执行侧按那一轮的绑定… | 历史快照 | 重复 | L330 | L330。 · 原文溯源 c194ade2（仅文档溯源） |
| L248 | 节点里直接跑的嵌套图跑完之后节点又失败：旧答案兑付给新内容 已修（2026-10-23，fix/p1-batch） | 历史快照 | 重复 | L494 | L545。 · 原文溯源 c194ade2（仅文档溯源） |
| L249 | 记忆注入：后端 Search 返回 nil 元素时默认路径 preamble panic 已修（2026-10-23，fix/p1-batch：四处 Search 经 sear… | 历史快照 | 重复 | L395、Q24 | L395③。nil item 已修。 · 现存回归 [TestStoreMemory_NilSearchItemsSkipped](../../agent_v2/store_memory_nil_item_test.go#L28) · 定义 c194ade2 · 原文溯源 c194ade2（仅文档溯源） |
| L250 | SendFrom 目标写成起点或未注册节点：失败可重试且留下原地再炸的存档（实测） 已修（2026-10-23，fix/p1-batch） | 历史快照 | 重复 | L292 | L292。 · 原文溯源 c194ade2（仅文档溯源） |
| L251 | IsRetryable 默认谓词没跟上：后端内部超时一律不重试（实测） 已修（2026-10-23，fix/p1-batch） | 历史快照 | 重复 | L511 | L588。 · 原文溯源 c194ade2（仅文档溯源） |
| L252 | MCP tools/list 不处理分页。AG-UI 1.0 其余合规缺口（含 RUN_STARTED.protocolVersion 这条 MUST） 已修（2026-10-… | 历史快照 | 重复 | L309、L310 | L309/L310。 · 原文溯源 c194ade2（仅文档溯源） |
| L253 | CI 不跑子模块测试 已修（2026-10-23：test / race / vet 三个 job 与 make test / make vet 都进三个子模块跑）。真 Pos… | 历史快照 | 重复 | A02 | L488。流水线接入完毕，余发布 SHA 的 GitLab Job 验收。 · 现存入口 [.gitlab-ci.yml](../../.gitlab-ci.yml)、[doc/release/next.md](../../doc/release/next.md) · 原文溯源 615c4d1b（仅文档溯源） |
| L254 | ThinkTokens 死字段。AutoCompact 跳过仍发压缩事件（metric 失真）。负 offset（建议入口返错） 已修（2026-10-23） | 历史快照 | 重复 | L354、L278 | L319/L354/L280。 · 原文溯源 c194ade2（仅文档溯源） |
| L255 | 文档类直接改：陈旧写回守卫对新开 Run 不设基线（godoc）、「扇出跑几次」进 godoc、conformance 补 ListNamespaces_Default_Lim… | 历史快照 | 重复 | L336、L396、L397 | L336/L396/L397/L582/L368。 · 原文溯源 c194ade2（仅文档溯源） |
| L258 | a2a：响应丢失后一直去续已结束的任务（已对账）、终局后带旧任务引用、默认模式句柄跨步串任务（2026-11-11 已修）、发送数据块认不出 typed nil（2026-11… | 历史快照 | 重复 | C14 | L551–554/L559–560/L531。已修旧串台，协议增强见 L554。 · 原文溯源 552685b0（仅文档溯源） |
| L259 | 存档与生命周期：agui / a2a 失败后留孤儿存档、agui 新开 run 先删旧挂起、顶层钩子抛中断被拒后的孤立挂起档（2026-11-11 已修）、同一 RunID 开… | 历史快照 | 重复 | D01、D21、Q21 | L330/L481/L566/L548。主要路径已完成，剩余见各行。 · 原文溯源 c35ef98b（仅文档溯源） |
| L260 | 执行语义：中间件在 next 之后挂起时普通工具续跑重放（2026-10-26 已修）、钩子把 tool_search 判成失败解锁照样生效（2026-11-11 已修）、拿父… | 历史快照 | 重复 | Q22、Q26 | L538/L542/L353/L289/L561–564。取当前条目状态。 · 原文溯源 552685b0（仅文档溯源） |
| L261 | 压缩与历史：AutoCompact 留孤儿 tool_result、offload「读回全文」措辞与观测低估（2026-11-11 已修） | 历史快照 | 重复 | Q03 | L370/L368。常规 tool call/result 已配对，保护夹缝等复杂残余独立取证。 · 原文溯源 c35ef98b（仅文档溯源） |
| L262 | 观测：工具审批拒绝等同于成功（已记为 blocked）、Status.Message 未脱敏未截断 | 历史快照 | 已修（旧标签） | — | observability/handle.go:255–270 统一清洗 Status 和 exception。TestErrorMessage_RedactedBeforeTruncated。与协议错误分开。 · 原文溯源 552685b0（仅文档溯源） |
| L263 | 路由决策方的后续：升级率与置信度指标、升级链按位置对齐（2026-11-11 已修）、classifier 置信度、用标注业务样本验证上线门槛、其他决策点接决策模型 | 历史快照 | 重复 | A03、C08 | L281–294。其中 L284 为业务验收，L282/L293 为选做设计。 · 原文溯源 e1857495（仅文档溯源） |
| L266 | harness 调研项（notes + 历史检索、goal、执行能力、Code Mode、授权化检索、信任边界声明等）、节点空闲超时、断点细节转给 AG-UI / A2A、Gr… | 历史快照 | 归档 | C03–C05、C12、Q05、Q12、Q14 | 历史研发队列说明，以当前主表证据为准。 · 原文溯源 615c4d1b（仅文档溯源） |
| L267 | 已完成 Plan Web 生命周期、外部 Agent 接入、Skill 参考文档分层 和同目标私有扇出。 | 历史快照 | 已修（旧快照） | — | 对应 ISSUE-90/91/92，按当前 doc/issue/issues.md 和提交分流。 · 现存入口 [doc/issue/issue-90-plan-chat-web-lifecycle-prod.md](../../doc/issue/issue-90-plan-chat-web-lifecycle-prod.md)、[doc/issue/issue-91-external-agent-adapter.md](../../doc/issue/issue-91-external-agent-adapter.md)、[doc/issue/issue-92-skill-source-layering.md](../../doc/issue/issue-92-skill-source-layering.md) · 原文溯源 615c4d1b（仅文档溯源） |
| L269 | 已定不动 / 观察：流式 finish_reason（用户定先不动）、单 agent 自管 todo、同超步兑付可见性、撞槽后的死档、Reflect / Plan 失败重试代数… | 历史快照 | 延期/非目标 | — | 保留用户决定与对照用例。不得自动重提。 · 原文溯源 e1857495（仅文档溯源） |

### 历史主表 · 327 条

| 原行 | 条目 | 原标签 | 核验状态 | 去向 | 核对依据 |
| --- | --- | --- | --- | --- | --- |
| L274 | SQL 身份列、排序规则和任务租约表的存量迁移 | 已写入迁移 DDL | 说明已关闭，目标验收 | A02 | [下一版升级说明](../release/next.md)包含存量 DDL。新版 Setup 不会改写既存表。e185749 有本机真库结果。 |
| L275 | 升级前完成或放弃显式命名 BasicAgent 的旧挂起任务，以及使用旧路由档位下标的任务 | ✅ 已写入升级步骤 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [doc/release/next.md](../../doc/release/next.md) · 原文溯源 615c4d1b（仅文档溯源） |
| L276 | Go 1.26、a2a-go v2.7.0 及 AgentCard 模式字段改为媒体类型 | ✅ 已写入升级说明 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [doc/release/next.md](../../doc/release/next.md) · 原文溯源 615c4d1b（仅文档溯源） |
| L277 | AutoCompact 断路器清理已修（2026-11-13）。BasicAgent.CleanupSession 清理本实例的指定任务。探测与排队调用共用原条目，最后一个调用… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [doc/v2/context-compaction.md](../../doc/v2/context-compaction.md) · 原文溯源 3de5276e（仅文档溯源） |
| L278 | 🔴 MySQL 上只差尾随空格的 namespace / key 落进同一行 ✅ 已修（2026-10-15，d562c1f5 + 63eecb28，用户拍板 VARBINAR… | ✅ 已修（d562c1f5 + 63eecb28） | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestSetup_IdentityColumnsCompareBytes](../../sql/schema_test.go#L125) · 定义 877aea13 · 现存入口 [sql/store_schema.go](../../sql/store_schema.go)、[sql/checkpointer_schema.go](../../sql/checkpointer_schema.go) · 基线缺旧引用 d562c1f5、63eecb28 · 原文溯源 877aea13（仅文档溯源） |
| L279 | 🟡 sql ListNamespaces 不带 maxDepth 时，PG 上的次序跟库的排序规则走 ✅ 已修（2026-10-15，d562c1f5，用户拍板建表时列级 CO… | ✅ 已修（d562c1f5） | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestSetup_IdentityColumnsCompareBytes](../../sql/schema_test.go#L125) · 定义 877aea13 · 现存入口 [sql/store_list.go](../../sql/store_list.go)、[sql/store_schema.go](../../sql/store_schema.go)、[doc/v2/store.md](../../doc/v2/store.md) · 基线缺旧引用 d562c1f5、e271ae33 · 原文溯源 877aea13（仅文档溯源） |
| L280 | 🟢 负 offset 各后端表现不一，in-memory 直接 panic 已修（2026-10-23）：定「入口返错」——store.ErrNegativeOffset + … | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [store/memory.go](../../store/memory.go)、[redis/store_list.go](../../redis/store_list.go) · 基线缺旧引用 e271ae33 · 原文溯源 c194ade2（仅文档溯源） |
| L281 | 🔨 路由升级率与置信度分布没有框架指标（2026-09-22 新增）：route_decision 事件已带 Stage / Confidence / Escalations，… | ✅ 已做 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [doc/v2/route-decider.md](../../doc/v2/route-decider.md)、[observability/orch_hooks.go](../../observability/orch_hooks.go) · 原文溯源 c35ef98b（仅文档溯源） |
| L282 | 🟡 LLM classifier 不报置信度（2026-09-22 新增）：classifier 在升级链里只能排在决策方之后、给出合法分支就采纳。想让 LLM 也成为有门槛的… | 已实现 | 历史已归档 | C08 关闭 | 按有效的词元对数概率和业务校准提供单独的 LLM 决策档。A03 负责业务验收，Q18 保留推广讨论。 [用法](../v2/route-decider.md#48-校准-llm-路由的置信度) · [跨层回归](../../decision/llm_route_decider_test.go) · 原文溯源 877aea13（仅文档溯源） |
| L283 | 🟡 升级链按位置对齐，在途任务期间增删真实档会错位（2026-10-14 审计实测，改动前就有）：续跑时每一档的重放记录与调用身份（提问 ID、RunSubAgent 子命名空… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/route_decider.go](../../agent_v2/route_decider.go) · 原文溯源 c35ef98b（仅文档溯源） |
| L284 | 🟡 用业务样本复测决策模型门槛 | 🟡 OPEN | 外部验收 | A03 | e185749 example/decision/routing_eval/main.go / replay_test.go 已有离线 replay、阈值和校准。余业务脱敏样本、人工标注、阈值复测。 · 基线关联提交 e185749（feat: 支持持久后台子 Agent 与离线路由评测） · 现存入口 [example/decision/routing_eval](../../example/decision/routing_eval)、[doc/v2/route-decider.md](../../doc/v2/route-decider.md) · 原文溯源 e1857495（仅文档溯源） |
| L285 | 🟡 百炼的决策模型没跑路由准确率评测 ✅ 已跑（2026-10-14）：评测程序加了 bailian 与 cascade-bailian 两个系统，458 条中文样本上百炼 7… | ✅ 已完成 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [example/decision/routing_eval](../../example/decision/routing_eval)、[doc/v2/route-decider.md](../../doc/v2/route-decider.md) · 原文溯源 877aea13（仅文档溯源） |
| L286 | 🟡 子 agent 失败后续跑不看新输入 已修（2026-10-16 核实）：嵌套调用的身份改成「位置 + 输入内容」（dec35f8d、0c88ad9a），被调方存档记输入摘… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestNestedCall_RecallWithNewInputAfterFailure](../../agent_v2/nested_call_identity_test.go#L115) · 定义 877aea13、[TestNestedCall_SameCallChangedInputIsANewCall](../../agent_v2/nested_call_identity_test.go#L971) · 定义 877aea13 · 现存入口 [doc/v2/route-decider.md](../../doc/v2/route-decider.md)、[compose_v2/graph_loop.go](../../compose_v2/graph_loop.go) · 基线缺旧引用 dec35f8d、0c88ad9a · 原文溯源 877aea13（仅文档溯源） |
| L287 | 🟡 RunSubAgent / AgentAsTool 的子命名空间只按 tool_call ID 派生 已修（2026-10-16 核实）：tool_call 维叠上批内下标… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestNestedCall_ToolCallIDReusedAcrossRounds](../../agent_v2/nested_call_identity_test.go#L743) · 定义 877aea13、[TestNestedCall_DuplicateToolCallIDInOneBatch](../../agent_v2/nested_call_identity_test.go#L858) · 定义 877aea13 · 现存入口 [agent_v2/run_subagent.go](../../agent_v2/run_subagent.go) · 基线缺旧引用 dec35f8d、0c88ad9a · 原文溯源 877aea13（仅文档溯源） |
| L288 | 🔨 RetryConfig 文档说 NonRetryable 在业务谓词之前拦下，代码没这么做 已决（2026-10-16 核实）：走了「改文档」那一支（3a54d3ba）：R… | ✅ 已决 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/retry.go](../../compose_v2/retry.go) · 基线缺旧引用 3a54d3ba · 原文溯源 877aea13（仅文档溯源） |
| L289 | 🟡 框架层错误语义的三处缺口（2026-09-22 路由决策审计顺带发现）：① MustPropagate 因调用方 ctx 已结束而为真、但错误本身是普通错误时，调用点原样上… | 🟡 OPEN | 公开投影已关闭 | D09 | D09 以执行上下文区分取消和业务错，两个协议统一识别具体存档及终局哨兵、租约丢失、不可重试错误。GraphIDConflict 仍以专属码报告，NoPendingCheckpoint 的局部消费按设计。 [共同分类](../../internal/runoutcome/outcome.go) |
| L290 | 🔨 classifier 失败且没有兜底分支时，RoutingAgent 静默路由到 End ✅ 已改为报错（2026-09-23 用户拍板）：没有兜底时返回 RouteUnd… | ✅ 已改 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestRouteDecider_ClassifierUnknownTargetWithoutFallbackIsAnError](../../agent_v2/route_decider_test.go#L1624) · 定义 877aea13 · 现存入口 [doc/v2/route-decider.md](../../doc/v2/route-decider.md)、[agent_v2/routing_agent.go](../../agent_v2/routing_agent.go) · 原文溯源 877aea13（仅文档溯源） |
| L291 | 🟡 Reflect 的评估者与 Plan 的规划器没有「失败重试代数」这一维（2026-09-23 复审提出，未复现）：内部决策 LLM 的子命名空间只带 round_N，没有… | 🔍 观察（未复现） | 已验 | A08 | Plan 作废请求的答案受决定代次约束，临时故障保留原审批。Reflect 重试保留已提交轮次。[决策重试](../../agent_v2/decision_retry_identity_test.go) · 现存入口 [agent_v2/member_dispatch.go](../../agent_v2/member_dispatch.go) · 基线缺旧引用 9b95aa35 · 原文溯源 877aea13（仅文档溯源） |
| L292 | 🟡 SendFrom 的目标写成起点或未注册节点时，失败可重试且留下原地再炸的存档 已修（2026-10-23）：成员成功返回、算出边的同一刻校验它发出的投递目标（valida… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestSendFrom_UnregisteredTargetIsTerminal](../../compose_v2/send_target_validation_test.go#L53) · 定义 c194ade2 · 现存入口 [compose_v2/graph_loop.go](../../compose_v2/graph_loop.go) · 基线缺旧引用 33b1739e · 原文溯源 c194ade2（仅文档溯源） |
| L293 | 🔨 只有 RoutingAgent 接了带置信度的决策方（2026-09-22 新增）：skill 自适应选择（SkillSelectorConfig.Model 只收 Cha… | 🔨 待拍板 | 设计 | Q18 | RoutingAgent 已接置信度入口。其他决策点是否采用校准、升级以及如何统一接口仍待决定。 · 现存入口 [doc/v2/route-decider.md](../../doc/v2/route-decider.md)、[doc/description/three-way-comparison/routing-decision.md](../../doc/description/three-way-comparison/routing-decision.md) · 原文溯源 877aea13（仅文档溯源） |
| L294 | 🔴 流式截断 / 出错被当成正常完成 已修（2026-10-19，分支 fix/stream-completion）：openai 客户端的流只有收到 finish_reaso… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [model/openai/client.go](../../model/openai/client.go)、[model/openai/sse.go](../../model/openai/sse.go)、[schema/stream.go](../../schema/stream.go) · 原文溯源 877aea13（仅文档溯源） |
| L295 | 🟡 fallback 在建流成功时就记成功（2026-10-19 登记，原「流式截断」一条的第 ④ 处）：FallbackChatModel.Stream 建流成功即记成功，流… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [fallback/fallback.go](../../fallback/fallback.go) · 原文溯源 a489d8f5（仅文档溯源） |
| L296 | 🟡 流没有空闲超时（2026-10-19 登记）：provider 发了部分内容后停住、既不发也不关连接时，consumeStream 一直阻塞在读上，只有调用方的 ctx 兜… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [model/openai/stream_idle.go](../../model/openai/stream_idle.go)、[model/openai/stream_idle_test.go](../../model/openai/stream_idle_test.go) · 原文溯源 02ad1f7d（仅文档溯源） |
| L297 | 🟡 model/anthropic 的流式调用没有空闲超时 ✅ 已修（2026-10-28）：anthropic.WithStreamIdleTimeout(d)，默认 Def… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [model/anthropic/stream_idle.go](../../model/anthropic/stream_idle.go)、[model/anthropic](../../model/anthropic)、[model/anthropic/stream_idle_test.go](../../model/anthropic/stream_idle_test.go) · 原文溯源 d0bbda8b（仅文档溯源） |
| L298 | Qwen A2A 真模型冒烟覆盖流式 artifact、服务端 HITL 与续跑 | 🟡 等待 QWEN_API_KEY | 外部验收 | A05 | example/a2a/llm_smoke 有流式 artifact、服务端 HITL 和 Resume。待 Qwen 真机。 · 现存入口 [doc/description/smoke-test-recipes.md](../../doc/description/smoke-test-recipes.md) · 原文溯源 615c4d1b（仅文档溯源） |
| L299 | Claude 流式空闲超时与计费错误已加入真实服务端冒烟。记录 SSE 间隔，真实计费拒绝时验证 model.ErrBillingExhausted | 🟡 等待 ANTHROPIC_API_KEY 与真实计费响应 | 外部验收 | A06 | example/model/anthropic_smoke 可验空闲间隔。计费拒绝映射 ErrBillingExhausted 依赖实际响应。 · 现存入口 [doc/description/smoke-test-recipes.md](../../doc/description/smoke-test-recipes.md) · 原文溯源 615c4d1b（仅文档溯源） |
| L300 | 消费方关流不会中止 HTTP 请求 已修（2026-11-11）。OpenAI 与 Anthropic 响应消费方关闭流时取消底层 HTTP 请求，由各自的 TestStrea… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestStream_ConsumerCloseCancelsRequest](../../model/anthropic/stream_test.go#L353) · 定义 3ddcbd16 · 现存入口 [model/openai/client.go](../../model/openai/client.go)、[model/anthropic/client.go](../../model/anthropic/client.go) · 原文溯源 552685b0（仅文档溯源） |
| L301 | 🔴 AG-UI 多轮对话在没配 WithHistory 时完全失忆 已修（2026-10-21，fix/agui-caller-history）：客户端 messages 里最… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agui/handler.go](../../agui/handler.go)、[agent_v2/caller_history.go](../../agent_v2/caller_history.go) · 原文溯源 0facd299（仅文档溯源） |
| L302 | 🟡 AG-UI 的 context / state 没消费，客户端也没有显式拥有指令的入口（2026-10-21 修失忆时一并记）：1.0 规范要求 producer 应当（S… | ✅ 数据已接入 | 已决 | Q23 | context/state 进入本轮用户数据，指令由服务端配置。见本批 Q23。 |
| L303 | AG-UI 用户消息及历史透传图片、音频、视频和文档，按模型适配器支持的格式编码 | ✅ 已实现 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [doc/v2/agui.md](../../doc/v2/agui.md)、[agui/multimodal_test.go](../../agui/multimodal_test.go) · 原文溯源 615c4d1b（仅文档溯源） |
| L304 | 🟢 调用方前文只裁掉一轮时对不齐 不再适用（2026-10-22）：第五版撤掉了逐轮对齐，前文与历史层一次运行只认一个来源，没有「对齐」这一步 | ✅ 不再适用 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/caller_history.go](../../agent_v2/caller_history.go) · 原文溯源 0facd299（仅文档溯源） |
| L305 | 🟡 以服务端为准时，SelfOnly 成员看不到别的成员接的轮（2026-10-22 第五版时记）：Routing 的分支、Sequential 后面的步默认 SelfOnly… | 🟡 OPEN | 已决 | Q07 | SelfOnly 保留成员归属。接力需显式选择 Raw 或 Rewrite。见本批 Q07。 · 原文溯源 0facd299（仅文档溯源） |
| L306 | 🟢 以服务端为准时，前端的编辑与重新生成不生效（2026-10-22 第五版时记）：配了历史层的 agent 拥有对话时，客户端改过的早先轮次不改写服务端记录（有意的：两份来源… | 已实现 | 历史已归档 | C07 关闭 | 按 HistoryStore 与 AG-UI 消息身份关联定位，前缀转入新会话。覆盖旧数据、媒体、工具配对和分叉失败。 [用法](../v2/agui.md#历史分叉与消息寻址) · [AG-UI 回归](../../agui/history_fork_test.go) · [SQLite 跨层](../../sql/agui_history_fork_test.go) · 原文溯源 0facd299（仅文档溯源） |
| L307 | 🔴 AG-UI 标准审批答案被当成拒绝 已修（2026-10-19，分支 fix/approval-answers，叠在 fix/interrupt-not-persisted… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/approval.go](../../agent_v2/approval.go)、[a2a/server/executor.go](../../a2a/server/executor.go)、[a2a/remote_agent.go](../../a2a/remote_agent.go) · 原文溯源 877aea13（仅文档溯源） |
| L308 | 🟢 其他中断的 reason 没对齐 AG-UI 的核心值（2026-10-19 拍板时记下）：审批已改用 tool_call / confirmation。ask_user、… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agui/handler.go](../../agui/handler.go) · 原文溯源 c35ef98b（仅文档溯源） |
| L309 | 🟡 AG-UI 1.0 其余合规缺口 已修（2026-10-23，fix/p1-batch）：① 已在 P0-3 修（content 数组）。② 框架给续跑时同一批的再次派发标… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestToolCallStart_OncePerCallAcrossResume](../../agui/wire_compliance_test.go#L85) · 定义 c194ade2、[TestToolCallStart_ReusedIDAcrossRoundsBothSent](../../agui/wire_compliance_test.go#L175) · 定义 c194ade2 · 基线缺旧引用 2f52722b、3f6867ab · 原文溯源 c194ade2（仅文档溯源） |
| L310 | 🟡 MCP tools/list 不处理分页 已修（2026-10-23）：两个客户端共用 listAllTools，按 nextCursor 翻到底。服务端给回用过的 cur… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [mcp/http.go](../../mcp/http.go)、[mcp/stdio.go](../../mcp/stdio.go)、[mcp/jsonrpc.go](../../mcp/jsonrpc.go) · 原文溯源 c194ade2（仅文档溯源） |
| L311 | 🟡 StreamableHTTPClient 只实现了 streamable HTTP 的子集（2026-10-22 读码确认，deskbot T3 时发现）：mcp/http… | 已实现 | 历史已归档 | C01 关闭 | `Subscribe` 接收独立 GET 通知。握手、普通 RPC 和独立订阅分别沿自己的 `Last-Event-ID` 续接，回归验证并行游标、旧会话隔离和写操作只发一次。 [用法](../v2/mcp.md#9-sse-推送与续订) · [传输回归](../../mcp/http_sse_test.go) · 原文溯源 c35ef98b（仅文档溯源） |
| L312 | 🟡 MCP 工具的 structuredContent 与非文本块没有交给模型的好形状 ✅ 大部分已修（2026-10-23）：tool.OutputText 把 map / … | 已实现 | 历史已归档 | C02 关闭 | `46f19e5` 已交付结构化数据与文本，后续 `tool.Result.Parts` 保留内嵌媒体。现有回归对照原生工具图片、Chat 附件和带精确 JSON 正文的序列化 Resume。 [媒体矩阵](../v2/mcp.md#10-工具结果的图片和音频) · [跨层回归](../../mcp/tool_media_test.go) · 原文溯源 168d027d（仅文档溯源） |
| L313 | 🔵 stdio MCP 子进程继承主进程的全部环境变量（2026-10-22，deskbot T3 安全审计）：mcp/stdio.go 的 start 在给了 WithStd… | ✅ 已做 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [mcp/stdio.go](../../mcp/stdio.go) · 原文溯源 a489d8f5（仅文档溯源） |
| L314 | 🟡 发给模型的工具顺序每次随机，击穿 prompt 缓存 已修（2026-10-16 核实）：Toolkit.List / ToolInfos 改按注册顺序列出、同名重新注册保… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestToolkit_ListKeepsRegistrationOrder](../../tool/toolkit_order_test.go#L13) · 定义 877aea13 · 现存入口 [tool/tool.go](../../tool/tool.go)、[model/openai](../../model/openai) · 基线缺旧引用 e093bbbe · 原文溯源 877aea13（仅文档溯源） |
| L315 | 🟡 中断时根 cp 写失败，agui / a2a 仍当成正常挂起 已修（2026-10-19，分支 fix/interrupt-not-persisted）：出口要写的档没写成… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agui/handler.go](../../agui/handler.go)、[a2a/server/executor.go](../../a2a/server/executor.go)、[compose_v2/graph_loop.go](../../compose_v2/graph_loop.go) · 基线缺旧引用 72bdf653 · 原文溯源 877aea13（仅文档溯源） |
| L316 | 🟢 兄弟分支提问 + 另一分支档没写成：调用方看不到中断，父档却标 Pending、挂着兄弟的提问（2026-10-19 审计，fix/interrupt-not-persis… | 🟢 待定 | 已决 | Q02 | 非终局冲突时，以确切父档中的 PendingInterrupts 按原入口补答。见本批 Q02。 · 原文溯源 877aea13（仅文档溯源） |
| L317 | 🟢 续跑时 cp.load 事件发两条（2026-10-20 审计发现，早就存在）：auto-load 读到档之后 graph_loop.go 把它赋给 cfg.resumeF… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/graph_loop.go](../../compose_v2/graph_loop.go) · 原文溯源 c35ef98b（仅文档溯源） |
| L318 | 档没写成时 agent span 的 error.type 是兜底值（2026-10-19 审计）：OTel 重写后 agent span 的 error.type 是 che… | ✅ 已解决（OTel 重写） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [observability/handle.go](../../observability/handle.go) · 原文溯源 0ccf7c8e（仅文档溯源） |
| L319 | 🟢 ThinkTokens 是死字段 已修（2026-10-23）：openai 兼容 client 解 completion_tokens_details.reasoning… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [modules/common/message_usage.go](../../modules/common/message_usage.go)、[model/openai/client.go](../../model/openai/client.go)、[model/openai/usage_test.go](../../model/openai/usage_test.go) · 原文溯源 c194ade2（仅文档溯源） |
| L320 | 🟡 软降落轮摘工具，让 Claude 之前的 thinking 全部作废 ✅ 已改（2026-10-21，用户拍板，未提交）（2026-10-21 接 model/anthro… | ✅ 已改（结构化输出档仍摘工具） | 完成（当前回归） | Q08 | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestModelRoundMarks_FinalRoundNotInheritedByChild](../../agent_v2/model_round_marks_test.go#L113) · 定义 877aea13 · 现存入口 [agent_v2/basic_agent.go](../../agent_v2/basic_agent.go)、[agent_v2/basic_builder.go](../../agent_v2/basic_builder.go)、[model/anthropic](../../model/anthropic) · 原文溯源 78576919（仅文档溯源） |
| L321 | 🟡 还有几项功能改写历史、system 或工具集，让 Claude 之前的 thinking 作废（2026-10-21 登记，从上一行拆出）：WithToolSearch /… | 🟡 待定 | 设计 | Q08 | doc/v2/model-adaptation.md §5.4。工具、system 和 history 改动可使 Claude thinking 失效。已有 mismatch 策略，关联 L525。 · 现存入口 [doc/v2/model-adaptation.md](../../doc/v2/model-adaptation.md) · 原文溯源 78576919（仅文档溯源） |
| L322 | 🟡 Go 1.27 下嵌套调用的输入摘要会撞 已修（2026-10-22）：逐叶子归一之后的树改用 encodeTree 编码（规则与 json.Marshal 相同、一万层以… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestInputDigest_BadLeafAnywhere_OtherLeavesStillCount](../../agent_v2/nested_call_ns_internal_test.go#L453) · 定义 877aea13 · 现存入口 [agent_v2/input_digest.go](../../agent_v2/input_digest.go) · 原文溯源 2df199fe（仅文档溯源） |
| L323 | 🟢 402 / 413 被当成可重试（2026-10-21 审计 model/anthropic 时发现，早就存在）：compose_v2.IsRetryable 的确定性失败… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/retry.go](../../compose_v2/retry.go)、[fallback/policy.go](../../fallback/policy.go)、[model/anthropic](../../model/anthropic) · 原文溯源 c35ef98b（仅文档溯源） |
| L324 | 🟢 Anthropic 的 prompt-too-long 原文待真机确认（2026-10-21 登记）：公开样本里是 prompt is too long: N tokens… | 🟢 待核实 | 外部验收 | A06 | agent_v2/reactive_compact.go:104–130 仅提取部分 N input tokens 形式，model/anthropic/generate_test.go:282 另有一种 mock 字符串。真机后补精确差值解析。 · 现存入口 [agent_v2/reactive_compact.go](../../agent_v2/reactive_compact.go) · 原文溯源 3ddcbd16（仅文档溯源） |
| L325 | 🟢 LLM planner 固定要 tool_choice=required（2026-10-21 审计发现）：NewLLMPlanner 不看 StructuredCapab… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/llm_planner.go](../../agent_v2/llm_planner.go)、[model/anthropic](../../model/anthropic) · 原文溯源 c35ef98b（仅文档溯源） |
| L326 | 🟢 钩子换掉的流收不到消费方的 Close（2026-10-21 审计发现，早就存在）：OnModelEndStream 返回新 reader 时，streamReaderTo… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/basic_agent.go](../../agent_v2/basic_agent.go) · 原文溯源 a489d8f5（仅文档溯源） |
| L327 | 🟢 Retry-After 解析有三份（2026-10-21 登记）：model.ParseRetryAfter（新，model/anthropic 用：先 retry-aft… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [model/retry_after.go](../../model/retry_after.go)、[model/openai/client.go](../../model/openai/client.go)、[decision/client.go](../../decision/client.go) · 原文溯源 c35ef98b（仅文档溯源） |
| L328 | 🟢 model/anthropic 支持服务端 context editing（2026-10-23 用户要求：业务可以不用，但框架得支持）：加一个选项（如 WithConte… | 已实现 | 功能 | C06 关闭，真 API 验收归 A06 | `WithContextEditing` 可配置旧工具结果与 thinking 清理。请求回归核对两种清理和 compaction 的组合、beta 标志及原签名回放。JSON 和 SSE 均记录应用的清理统计。 [实现](../../model/anthropic/context_editing.go) · [本地回归](../../model/anthropic/context_editing_test.go) · 原文溯源 24f31807（仅文档溯源） |
| L329 | 🟢 token 估算看不到 Claude 回放的 thinking（2026-10-21 登记）：model/anthropic 把 thinking 块存在标注 anthro… | 🟢 待修 | 缺口 | A15 | compose_v2/token_estimate.go:58 仅估可见 ReasoningContent。model/anthropic/replay.go 原始 thinking 块没有进入预算。 · 现存入口 [compose_v2/token_estimate.go](../../compose_v2/token_estimate.go)、[model/anthropic](../../model/anthropic) · 原文溯源 3ddcbd16（仅文档溯源） |
| L330 | ⬜ 待核实的候选（2026-10-09 读码基本吻合，未实测）：① run 失败后 agui / a2a 只删会话句柄、不清 cp ⟹ 孤儿存档。② WithToolFilte… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestApproval_UserApprovesExactlyWhatIsExecuted](../../agent_v2/approval_heuristic_replay_test.go#L487) · 定义 877aea13 · 现存入口 [a2a/server](../../a2a/server) · 基线缺旧引用 85080116、d0c5abf4 · 原文溯源 a489d8f5（仅文档溯源） |
| L331 | 🟡 best-effort 收尾逻辑吞 error 时没过控制流谓词——已复发两次（2026-09-22 新增）：「失败不打断主链路」的收尾代码把 error 一律降级成 wa… | 🔨 待拍板（部分缓解） | 部分开放 | D09 | compose_v2/errors.go MustPropagate 已收敛常见入口，TestSwallowDecision_NoDirectControlFlowSignal 有合法例外。按实际剩余吞错点处理。 · 现存回归 [TestSwallowDecision_NoDirectControlFlowSignal](../../agent_v2/swallow_decision_test.go#L34) · 定义 877aea13 · 现存入口 [compose_v2/errors.go](../../compose_v2/errors.go) · 原文溯源 877aea13（仅文档溯源） |
| L332 | 🔴 panic 恢复全部丢堆栈 已修（2026-10-15，d4a704a6，已合入 dev）：把 panic 转成错误的兜底点都在 recover 所在的 defer 里取栈… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestPanicStack_HandlerGoexitKeepsOutcome](../../compose_v2/panic_stack_test.go#L407) · 定义 877aea13 · 现存入口 [compose_v2/graph_loop.go](../../compose_v2/graph_loop.go)、[doc/description/three-way-comparison/error-handling.md](../../doc/description/three-way-comparison/error-handling.md)、[internal/panicerr](../../internal/panicerr) · 基线缺旧引用 d4a704a6 · 原文溯源 877aea13（仅文档溯源） |
| L333 | 🔨 AgentAsTool 把子 agent 的错误文本原样交给模型（2026-10-15 新增，panic 栈那次调研顺带发现）：agent_v2/agent_tool.go… | 🔨 待拍板 | 已关闭 | Q09 | AgentAsTool 通用失败文案与应用级映射已接入，控制流保持原错误链。见本批 Q09。 · 原文溯源 877aea13（仅文档溯源） |
| L334 | 🔴 sql ListNamespaces 带 maxDepth 时少返、翻页重复 ✅ 已修（2026-10-15，e271ae33）：带 maxDepth 时 SQL 只做前缀… | ✅ 已修（e271ae33） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [sql/store_list.go](../../sql/store_list.go)、[store/conformance](../../store/conformance)、[agent_v2/basic_agent.go](../../agent_v2/basic_agent.go) · 基线缺旧引用 e271ae33 · 原文溯源 877aea13（仅文档溯源） |
| L335 | 🔴 example/harness/durability_smoke 的崩溃恢复场景在 dev 上跑不通 已修（2026-09-18 核验新增，同日合入）：它靠「同 sid 顶… | ✅ 已合入 dev（f2a63149） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [example/harness/durability_smoke/main.go](../../example/harness/durability_smoke/main.go)、[example/harness/durability_smoke](../../example/harness/durability_smoke) · 基线缺旧引用 5c1e22dd、f2a63149 · 原文溯源 877aea13（仅文档溯源） |
| L336 | 🟡 陈旧写回守卫对「新开」的 Run 不设基线、直接跳过（2026-09-18 核验新增，ISSUE-97 的边界）：带新开信号的 Run 入口不设世代基线（resumeFro… | ✅ godoc 已补（2026-10-23，WithStaleWriteGuard） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/graph_loop.go](../../compose_v2/graph_loop.go) · 原文溯源 c194ade2（仅文档溯源） |
| L337 | 🟡 a2a 默认配置下，host 端 LLM 能替人批准远端工具 已修（2026-10-20，分支 fix/a2a-remote-approval）：远端的审批请求（挂起清单标… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [a2a/remote_agent.go](../../a2a/remote_agent.go)、[a2a/server/executor.go](../../a2a/server/executor.go)、[a2a/server](../../a2a/server) · 原文溯源 0facd299（仅文档溯源） |
| L338 | 🟡 审批 heuristic 每次 Resume 都重新求值，且 Deny 判在用户答案之前 已修（2026-10-14，b9326ae3）：同一次工具调用的审批结论只形成一次… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/approval.go](../../agent_v2/approval.go)、[agent_v2/approval_heuristic_replay_test.go](../../agent_v2/approval_heuristic_replay_test.go) · 基线缺旧引用 b9326ae3 · 原文溯源 877aea13（仅文档溯源） |
| L339 | 🟡 审批答复没有绑定到用户看到的调用 已修（2026-10-14，固定内容，即原列选项 (c)）：一批工具调用的内容（OnToolStart 改写之后的工具名与参数）在这一批第… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/approval.go](../../agent_v2/approval.go)、[agent_v2/basic_agent.go](../../agent_v2/basic_agent.go)、[doc/description/three-way-comparison/harness-survey.md](../../doc/description/three-way-comparison/harness-survey.md) · 原文溯源 877aea13（仅文档溯源） |
| L340 | 🟡 审批配置在 Run 与 Resume 之间变了，提问序号会串位 已修（2026-10-14）：审批问题在自己的相位里占提问序号（工具自己的提问从它自己的 0 号数起，审批问… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/approval.go](../../agent_v2/approval.go) · 原文溯源 877aea13（仅文档溯源） |
| L341 | 🔍 tool_call ID 含非法 UTF-8 时 InterruptID 跨续跑漂移（2026-10-14 审计实测，改动前就有）：tc.ID 经 channel 存档往返… | 🔍 记录 | 已修实测 | A17 | 自定义模型与模型钩子返回非法 ID 时整批拒绝派发，存档恢复后合法 ID 可继续配对。[工具 ID 回归](../../agent_v2/tool_call_id_encoding_test.go) · 现存入口 [agent_v2/approval.go](../../agent_v2/approval.go) · 原文溯源 877aea13（仅文档溯源） |
| L342 | 🟡 顶层 GraphAgent 的用户输入到出口才写进历史，排在子 agent 问答之后 已修（2026-10-29）：入口把原始输入登记成待补（deferRootInput）… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/graph_agent.go](../../agent_v2/graph_agent.go) · 基线缺旧引用 5b8d7ba7 · 原文溯源 82c0802c（仅文档溯源） |
| L343 | 🔨 压缩产物存不存、谁来回收，没有决策（2026-09-18 核验新增。原埋在 ISSUE-98 §7 与对照文档，从没进本表）：摘要每次 Run 都重算、不落盘 摘要这一半 … | 🔨 待拍板 | 已关闭 | Q03 | MicroCompact 支持可选保留期及读取 helper。永久记录由应用回收。见本批 Q03。 · 原文溯源 0facd299（仅文档溯源） |
| L344 | 🔨 Checkpointer.SaveBatch：生产零调用，接口说「原子」而实现都是逐条 best-effort（2026-09-18 核验新增）：生产代码（排除测试与 co… | 🔨 待拍板 | 已修 | D10 | 内置实现和接口统一为按 namespace 字节序逐项写入，首个错误后停止。中项失败回归见上。并 ISSUE-70。 · 现存入口 [compose_v2/checkpointer.go](../../compose_v2/checkpointer.go) · 原文溯源 877aea13（仅文档溯源） |
| L345 | RemoteAgent 的 span 类型与 operation.name 取值（2026-09-18 核验新增）：OTel 重写后远端调用是 invoke_agent {远端… | ✅ 已解决（OTel 重写） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [observability/a2a.go](../../observability/a2a.go) · 原文溯源 0ccf7c8e（仅文档溯源） |
| L346 | 🔨 AgenticMessage 双格式（原生 ContentBlock 树）要不要跟进（2026-09-18 补登记）：架构方向题，industry-survey-2026h… | 🔨 待拍板 | 设计 | Q05 | 原生 ContentBlock 模型牵涉 JSON/存档/API provider 映射，按用例立项。 · 现存入口 [doc/description/three-way-comparison/industry-survey-2026h1.md](../../doc/description/three-way-comparison/industry-survey-2026h1.md) · 原文溯源 877aea13（仅文档溯源） |
| L347 | 🔨 第 3 层是否优先复用 AutoCompact 摘要（PreferAutoCompact）（2026-09-18 补登记）：原设计稿有、没实现、也没决策。ReactiveC… | 🔨 待拍板 | 已决 | Q10 | ReactiveCompact 沿用已压缩的模型视图，保留已有摘要并按组裁剪。见本批 Q10。 · 原文溯源 877aea13（仅文档溯源） |
| L348 | 🔴 AG-UI 1.0 定稿后我们两处真不合规 已修（2026-09-21 当日）：取消发正式的 cancelled outcome。续跑的 wire runId 取 in.R… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestWireShape_AgainstSpec1_0](../../agui/agui_test.go#L1152) · 定义 877aea13 · 现存入口 [doc/description/three-way-comparison/industry-survey-2026q3.md](../../doc/description/three-way-comparison/industry-survey-2026q3.md)、[example/agui/agui_smoke](../../example/agui/agui_smoke) · 原文溯源 877aea13（仅文档溯源） |
| L349 | 🟡 obs.AgentHooks() + obs.OrchHooks() 能分开接 ⟹ 「装一半」只强制一半契约 已做（2026-09-21）：obs.Install(ctx,… | ⬜ OPEN | 已修（旧标签） | — | observability/observability_test.go 有完整安装及半安装 warning 控制。obs.Install 与 warn 已存在。 · 原文溯源 877aea13（仅文档溯源） |
| L350 | 🟡 内部决策 LLM 会进业务的观测统计，而业务分不出来（2026-09-21 增量调查带出，已 grep 核实）：runDecisionAgent（agent_v2/memb… | ⬜ OPEN | 完成 | C17 | 在实际决策范围标记路由、评估和反馈。回归验证同名模型、普通成员、采样路由及推理失败的导出统计。 [跨层回归](../../observability/inference_test.go) · 原文溯源 877aea13（仅文档溯源） |
| L351 | 🟢 压缩后置到回合结束 非目标（2026-09-22，已实现后撤回 84ed39a4+60298b6a）：做过一版又撤了，理由不是「修不好」而是有效面窄到框架自带入口无一命中—… | ❌ 非目标 | 既定边界/非目标 | — | 按决议留档，按当前证据和明确调用需求再开启。 · 现存入口 [agent_v2/autocompact.go](../../agent_v2/autocompact.go)、[agui/handler.go](../../agui/handler.go)、[a2a/server/executor.go](../../a2a/server/executor.go) · 基线缺旧引用 84ed39a4、60298b6a · 原文溯源 877aea13（仅文档溯源） |
| L352 | 🟢 给子 agent 塞专属 system prompt / 专属工具会打掉 provider 的 KV-cache（2026-09-21 增量调查带出，我们从没考虑过这个约束… | ⬜ OPEN | 量测 | Q08 | 按 provider 测专属 prompt、工具集和缓存，避免泛化为框架正确性缺陷。 · 原文溯源 877aea13（仅文档溯源） |
| L353 | 🟡 fallback 全员失败时返的 firstErr 被拿去回答「要不要再重试」，而它是按诊断价值挑的 已修（2026-10-27）：全部候选都失败时交出的错误，可重试性等于… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [fallback/fallback.go](../../fallback/fallback.go)、[compose_v2/retry.go](../../compose_v2/retry.go)、[fallback/final_error_test.go](../../fallback/final_error_test.go) · 基线缺旧引用 8fd24c03、36f8d250 · 原文溯源 82c0802c（仅文档溯源） |
| L354 | 🟢 AutoCompact 的「可压缩区太小」跳过仍会发一对压缩事件，把 metric 灌成 outcome=true + ratio 恒 1.0 已修（2026-10-23）… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestAutoCompact_SkippedRoundEmitsNoEvents](../../agent_v2/autocompact_skip_event_test.go#L16) · 定义 c194ade2 · 现存入口 [agent_v2/autocompact.go](../../agent_v2/autocompact.go) · 原文溯源 c194ade2（仅文档溯源） |
| L355 | 🟡 streamOrGenerate 把 Stream 的任何错都当成「流不支持」，零等待立刻重打一次 已修（2026-10-19，分支 fix/stream-completi… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/basic_agent.go](../../agent_v2/basic_agent.go) · 原文溯源 877aea13（仅文档溯源） |
| L356 | 🔨 两条正文说「已记 backlog」、实际没进本表的（2026-09-18 补登记）：① 把 visit 拆成「跑过没有」+「第几次化身」两个量（interrupt-resu… | 🔨 待评估 | 延期（两子项） | Q12 | ① visit 拆分由一次性消费兜底，待第二证据。② replay-safety 提到调用单元将改 RunWithRetry 契约，保留设计。 · 现存入口 [doc/description/three-way-comparison/interrupt-resume.md](../../doc/description/three-way-comparison/interrupt-resume.md)、[doc/description/three-way-comparison/error-handling.md](../../doc/description/three-way-comparison/error-handling.md) · 原文溯源 877aea13（仅文档溯源） |
| L357 | 🔵 GraphAgent 里业务自写的节点没有节点级重试（2026-09-18 补登记，原埋在 error-handling.md §五-1 / §七-3）：compose_v… | ✅ 已做 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/node_policy.go](../../compose_v2/node_policy.go)、[doc/v2/execution-control.md](../../doc/v2/execution-control.md) · 基线缺旧引用 e6ccb2c9 · 原文溯源 0facd299（仅文档溯源） |
| L358 | 🔵 sql Store 不支持 TTL（2026-09-18 补登记）：sql/store.go 约 120-125 行「Phase 2 加 expires_at 列」一直没做… | 已实现 | 历史已归档 | C09 关闭 | SQL Store 按表启用 TTL，覆盖旧行迁移、数据库时钟、分页、清扫与会话历史的留存。 [用法](../v2/store.md#342-sql-store-ttl) · [跨层回归](../../sql/store_ttl_test.go) · 原文溯源 877aea13（仅文档溯源） |
| L359 | 🔵 Handoff 阶段 3 WithDeterministicReturnTo（supervisor 星形拓扑）（2026-09-18 补登记）：doc/v2/handoff… | 已实现 | 历史已归档 | C10 关闭 | 显式转交优先，正常完成时按配置退回，挂起任务沿原策略续跑。 · [退回回归](../../agent_v2/handoff_return_test.go) · [现行契约](../v2/handoff.md#81-确定性退回) · 原文溯源 877aea13（仅文档溯源） |
| L360 | 后台子 Agent | ✅ 已做 | 完成（新替代范围） | — | e185749 background.Manager.Submit/Await + SQL 后台任务及独立 runner。L422/L423 早期工具函数体限制部分保留。 · 基线关联提交 e185749（feat: 支持持久后台子 Agent 与离线路由评测） · 现存入口 [持久后台子 Agent 提交与文档](https://github.com/kirito0719/crew-go/commit/e18574950566e8b5a52f1f9ebff0f3da50028bca) · 原文溯源 e1857495（仅文档溯源） |
| L361 | ⏸ 流式路径丢 finish_reason，length 截断不可见（2026-10-09 登记，用户拍板「先不动」）：流式聚合（agent_v2/basic_agent.go… | ⏸ defer（2026-10-09 用户定先不动） | 用户延期 | — | 流式 finish_reason 独立公开协议暂不动，L269。截断与失败已有更窄修复，L294。 · 现存入口 [model/openai/client.go](../../model/openai/client.go)、[agent_v2/basic_agent.go](../../agent_v2/basic_agent.go) · 原文溯源 877aea13（仅文档溯源） |
| L362 | 多片段流把同批复用 provider ID 的工具调用并成一个 已修（e088cab）。OpenAI 兼容流保留片段索引，BasicAgent 据此区分调用，继续以 provi… | ✅ 已修 | 完成（代码+提交） | — | 已对照关联历史提交及当前回归入口。 · 原文提交 e088cab（fix: 按实例关联工具调用并修复微压缩转存） · 现存回归 [TestToolCallIdentity_StreamedIndicesAndApprovalResume](../../agui/tool_call_identity_test.go#L25) · 定义 e088cab4 · 现存入口 [agent_v2/stream_tool_calls.go](../../agent_v2/stream_tool_calls.go)、[model/openai/client.go](../../model/openai/client.go)、[agui/tool_call_identity_test.go](../../agui/tool_call_identity_test.go) |
| L363 | 🔍 SDK 版本约定里「决定要做、没做」的两件（2026-09-18 补登记，sdk-versioning.md 决策表）：① 给有持久化 / 跨进程格式的子系统（Durabi… | 🔍 OPEN | 治理 | Q15 | 分别核 SDK 版本流水线与外部 SDK 单测。历史治理意向，无当前发布阻断证据。 · 现存入口 [doc/description/three-way-comparison/sdk-versioning.md](../../doc/description/three-way-comparison/sdk-versioning.md) · 原文溯源 877aea13（仅文档溯源） |
| L364 | 🔍 代码注释 / godoc 失实清单（2026-09-18 核验新增。只登记、这次没改代码，改时逐个读语境，别批量替换。其中不少条目在本表另有专行讲行为问题，这里只汇总「注释… | ✅ 已完成 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/config.go](../../agent_v2/config.go)、[compose_v2/retry.go](../../compose_v2/retry.go)、[fallback/policy.go](../../fallback/policy.go) · 原文溯源 19b2abc2（仅文档溯源） |
| L365 | 🔍 未合入 dev 的分支 claude/grok-feature-comparison-160325（2026-09-18 核验新增）：2026-07-20~22 的 23 … | ✅ 已收尾 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [doc/description/three-way-comparison/industry-survey-2026q3.md](../../doc/description/three-way-comparison/industry-survey-2026q3.md)、[agent_v2/approval.go](../../agent_v2/approval.go)、[doc/v2](../../doc/v2) · 基线缺旧引用 018376c8、7de57454 · 原文溯源 0facd299（仅文档溯源） |
| L366 | 🔴 重试会重放成员内部已成功的部分 已修（2026-08-28 第二次落地）：清「新开」信号 + auto-load 闸加身份维（Checkpoint.BelongsToTas… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestRetry_Granularity](../../agent_v2/retry_granularity_test.go#L49) · 定义 877aea13、[TestRetry_CrossTaskIsolationHolds](../../agent_v2/retry_granularity_test.go#L103) · 定义 877aea13 · 原文溯源 877aea13（仅文档溯源） |
| L367 | 🔨 WithStoreMemory 要不要允许业务给键函数（2026-08-28 补调研发现的上游问题）：框架自动写记忆 ⟹ 框架必须自己编键 ⟹ 才需要内容指纹连同它的降级路… | 🔨 待评估 | 按需 | Q24 | WithStoreMemory 自定义 key 属授权和兼容选择。L395 注入健壮性独立。 · 原文溯源 877aea13（仅文档溯源） |
| L368 | 🟡 开了 WithToolResultMaxBytes 之后，offload 的「全文」承诺变假、观测的产出规模低估（⚠️ 同批的「嵌套截断报数失真」已修：层 1 把真原始记进… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/microcompact.go](../../agent_v2/microcompact.go) · 基线缺旧引用 eaa25c12、5b8d7ba7 · 原文溯源 c35ef98b（仅文档溯源） |
| L369 | 🔴 「组里含 system 就整组保护」的落点错了 已修（2026-09-08）：在分组层让 system 既开新组也关新组 ⟹ 判据一个字没改、附带归零。同一场景实测 入 3… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/message_group.go](../../compose_v2/message_group.go) · 原文溯源 877aea13（仅文档溯源） |
| L370 | 🟡 分组会把 tool_call ↔ tool_result 切到两个组里，丢一组就留下孤儿 已修（2026-10-28，前提改正）（2026-09-08 调研带出，自测确认。… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestEmergencyDrop_NoOrphanToolResult](../../agent_v2/orphan_toolresult_internal_test.go#L25) · 定义 877aea13、[TestAutoCompactRun_SystemInEveryToolRoundStillCompacts](../../agent_v2/autocompact_interleaved_test.go#L86) · 定义 82c0802c · 现存入口 [compose_v2/message_group.go](../../compose_v2/message_group.go)、[agent_v2/reactive_compact.go](../../agent_v2/reactive_compact.go) · 基线缺旧引用 4a80e9da、5b8d7ba7 · 原文溯源 82c0802c（仅文档溯源） |
| L371 | 🟢 一条 tool 消息带多个结果块时，读侧补救只认第一块 已修（2026-10-29）：读侧逐块配对，pairToolResults 把合并的消息拆成每块一条（splitTo… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestDropDangling_MultiResultBlockMessageAnswersEveryCall](../../agent_v2/dangling_pairing_internal_test.go#L232) · 定义 82c0802c、[TestSplitToolResultBlocks_MirrorsOpenAIAdapter](../../agent_v2/dangling_pairing_internal_test.go#L312) · 定义 82c0802c · 现存入口 [agent_v2/basic_agent.go](../../agent_v2/basic_agent.go) · 基线缺旧引用 d3e17ccb · 原文溯源 82c0802c（仅文档溯源） |
| L372 | 🟡 user 的原话在最主流的 ReAct 形态下会被摘成转述——我们比四家少一层防线（2026-09-08 调研）：autocompact.go 自己的注释写明兜底路径「典型… | 🟡 待评估 | 设计 | Q10 | 自动压缩旧 user 原话可变摘要。若需逐字保留，先量测预算和 protected 上界。 · 现存入口 [agent_v2/autocompact.go](../../agent_v2/autocompact.go) · 原文溯源 877aea13（仅文档溯源） |
| L373 | 🟡 第 3 层紧急压缩只有「删组」一把工具——三条可借的思路，按可用性分档（2026-09-08 调研）：撞上「全 protected 无组可删」的根因不是「保护得太多」，是这… | 🟡 ②a–d ✅。① 已由 ②c 在第 3 层覆盖（只在「丢不动」时兜底）。③ 部分（2026-09-18 核验）——model-fallbac… | 部分开放 | Q10 | ReactiveCompact 分组裁剪和摘要兜底覆盖①②。③余压缩下界观测。fallback 已有预输出切换，正文旧状态另清。 · 现存入口 [agent_v2/microcompact.go](../../agent_v2/microcompact.go)、[agent_v2/basic_agent.go](../../agent_v2/basic_agent.go) · 基线缺旧引用 95996df、8cfcea5 · 原文溯源 877aea13（仅文档溯源） |
| L374 | 🟡 ReactiveCompact 的「还能不能再压」判据按消息条数算 已修（2026-09-08，95996df）：改成按 token 判。⚠️ 它不只是「挡住下一步」——本… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/basic_agent.go](../../agent_v2/basic_agent.go) · 基线缺旧引用 95996df · 原文溯源 877aea13（仅文档溯源） |
| L375 | 🟡 前言搬走之后，压缩层里剩下的 system 还是按「前导位置」保护 已修（2026-09-08）：两层的组保护判据都加上「组里含 system 就整组保护」，位置无关。⚠️… | ✅ 保护已修。strict fallback 已决定不做 | 既定边界/非目标 | — | 按决议留档，按当前证据和明确调用需求再开启。 · 现存入口 [agent_v2/autocompact.go](../../agent_v2/autocompact.go)、[doc/description/three-way-comparison/context-compaction.md](../../doc/description/three-way-comparison/context-compaction.md) · 原文溯源 877aea13（仅文档溯源） |
| L376 | trace 要不要单独暴露 agent 前言（gen_ai.system_instructions）（2026-09-08 调研带出）：OTel 重写后打开内容采集时，chat… | ✅ 已解决（OTel 重写） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [observability/agent_hooks.go](../../observability/agent_hooks.go) · 原文溯源 0ccf7c8e（仅文档溯源） |
| L377 | 🔴 配了 WithPromptTemplate 的 few-shot 之后，真正的 sysPrompt 会被三层压缩静默丢掉 已修（2026-09-08，a027204c）：前… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/basic_agent.go](../../agent_v2/basic_agent.go)、[doc/description/three-way-comparison/context-compaction.md](../../doc/description/three-way-comparison/context-compaction.md)、[agent_v2/config.go](../../agent_v2/config.go) · 基线缺旧引用 a027204c · 原文溯源 877aea13（仅文档溯源） |
| L378 | 🟡 不配 WithSystemPrompt 时，用户的长期记忆成了摘要 LLM 的 system prompt 已修（2026-09-08）：按 StoreInjectedAn… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/autocompact.go](../../agent_v2/autocompact.go)、[agent_v2/autocompact_summarizer_sysprompt_internal_test.go](../../agent_v2/autocompact_summarizer_sysprompt_internal_test.go) · 原文溯源 877aea13（仅文档溯源） |
| L379 | 同 target 实例可使用 SendDirective.Input 传不同私有输入，挂起、延迟发送及子图路径均可续跑 | ✅ 已实现 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [doc/v2/channel-engine.md](../../doc/v2/channel-engine.md)、[compose_v2/send_input_test.go](../../compose_v2/send_input_test.go) · 原文溯源 615c4d1b（仅文档溯源） |
| L380 | 🔨 工具审批「拒绝」在观测上等同于成功 已修（2026-10-22）：审批拒绝合成的 tool_result 打 __tool_denied__ 标注，toolsNode 据它… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/approval.go](../../agent_v2/approval.go) · 原文溯源 0facd299（仅文档溯源） |
| L381 | 🟢 续跑阶段才第一次运行的下游 agent 也被记成「续跑」（2026-10-22 OTel 重写审计带出，旧实现同样如此）：resume phase 是普通的 ctx 值，嵌… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [observability/agent_hooks.go](../../observability/agent_hooks.go) · 原文溯源 c35ef98b（仅文档溯源） |
| L382 | 🟢 结构化输出没有 gen_ai.output.type（2026-10-22，对照 OTel GenAI 约定）：配了 WithOutputSchema 时可以记 gen_a… | ⬜ OPEN | 完成 | C17 | chat span 记请求的输出类型。回归覆盖框架 schema 的成功与校验失败、原生格式及同名业务工具。 [跨层回归](../../observability/inference_test.go) · 原文溯源 83cb8325（仅文档溯源） |
| L383 | errored tool span 缺 error.type + tool metric 按状态分裂成两个：OTel 重写后失败的工具 span 标 Error、带 error… | ✅ 已解决（OTel 重写） | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestToolFailure_ErrorType](../../observability/observability_test.go#L520) · 定义 0ccf7c8e · 现存入口 [observability/agent_hooks.go](../../observability/agent_hooks.go)、[observability/observability_test.go](../../observability/observability_test.go) · 原文溯源 0ccf7c8e（仅文档溯源） |
| L384 | 🟢 AG-UI 续跑时把上一个 run 里开过的工具调用再开一遍 已修（2026-10-23，同上 ②）。原文（2026-10-22 P0-6 第二轮审计时记，两棵树都有）：一… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agui/adapter.go](../../agui/adapter.go)、[agui/handler.go](../../agui/handler.go) · 原文溯源 c194ade2（仅文档溯源） |
| L385 | 🟡 流开始之后的错没有模型调用层的重试 ✅ 已修（2026-10-26，fix/p0-retriage）：BasicAgent 模型节点只在上下文过长时压缩后重试，fallba… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/basic_agent.go](../../agent_v2/basic_agent.go)、[compose_v2/retry.go](../../compose_v2/retry.go)、[fallback/fallback.go](../../fallback/fallback.go) · 原文溯源 02ad1f7d（仅文档溯源） |
| L386 | 🟢 成员重试时前端留下一条半截的流式消息 ✅ 已修（2026-10-26，fix/p0-retriage）：框架在流读出错时本来就对已交出的片段发 reset_stream，a… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agui/adapter.go](../../agui/adapter.go)、[a2a/server/executor.go](../../a2a/server/executor.go)、[a2a/remote_output.go](../../a2a/remote_output.go) · 原文溯源 02ad1f7d（仅文档溯源） |
| L387 | 🟢 作废了的产出撤回还没覆盖到的几条路 ✅ 已全部处理（2026-10-27）（2026-10-26 审计带出，fix/p0-retriage 之后剩下的）：① 节点重试（Wi… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/node_policy.go](../../compose_v2/node_policy.go)、[a2a/remote_output.go](../../a2a/remote_output.go)、[agui/adapter.go](../../agui/adapter.go) · 原文溯源 02ad1f7d（仅文档溯源） |
| L388 | 🟡 成员重试不感知 cp 已修（2026-08-28，3711b14）：RunWithRetry 第 2 次尝试起清「新开」信号 + auto-load 闸身份维（Checkp… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestRetry_Granularity](../../agent_v2/retry_granularity_test.go#L49) · 定义 877aea13 · 现存入口 [compose_v2/retry.go](../../compose_v2/retry.go) · 基线缺旧引用 3711b14 · 原文溯源 877aea13（仅文档溯源） |
| L389 | 🟡 skill frontmatter 解析器静默丢弃未知键 已决（2026-08-27/28）：不是「还没做」是有判据的决策——三方对照的分叉是「schema 归谁所有」（第… | ✅ 已决 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [skill/discover.go](../../skill/discover.go) · 原文溯源 877aea13（仅文档溯源） |
| L390 | 🟡 fork_with_context 被接受但静默降级 已删（2026-08-26）：调研查实 context 键不在 agentskills.io 标准里、Claude C… | ✅ 已删（2026-08-26） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/skill_tool.go](../../agent_v2/skill_tool.go) · 原文溯源 877aea13（仅文档溯源） |
| L391 | 🔍 两处设计文档的开放项从没进过中心表（2026-08-26 盘点）：① skill-system.md 有一整节「待办（potential V2 work，按 ROI 排）」… | ✅ 已归置 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [doc/description/three-way-comparison/skill-system.md](../../doc/description/three-way-comparison/skill-system.md)、[doc/v2/fault-analysis-system.md](../../doc/v2/fault-analysis-system.md) · 原文溯源 877aea13（仅文档溯源） |
| L392 | 🟢 redis ListNamespaces 会列出已删空的历史 ns（2026-09-07 归置，原是 redis/store_list.go 里的 TODO）：nsidx … | 🟢 已知限制（框架不回收） | 完成 | Q17 子项 | 按存活成员核对并分页，空名称原子回收。写入回收一批到期记录。 [回归](../../redis/store_namespace_lifecycle_test.go) |
| L393 | 🔵 skill 系统 P3 慎做 6 项 + 战略选择 2 项（2026-09-07 归置）：文件热重载 / paths 条件激活 / safe properties 权限模型… | 已完成所选能力 | 其余按场景立项 | C11 关闭 | 可选递归发现、显式重载和快照续跑已交付。编排和分发沿用图编排与内存来源。 · [现行契约](../v2/skill.md#文件目录与热重载) · [备选项](../description/three-way-comparison/skill-system.md) · 原文溯源 877aea13（仅文档溯源） |
| L394 | 🔵 故障分析（RCA）系统——设计完、未实施（2026-09-07 归置）：一篇完整蓝图（业内调研 + 编排签名逐一 grep 过），按其 §12 分阶段。第二身份是 SDK … | 🔵 OPEN（等业务立项） | 按需 | Q06 | RCA 是可立项的系统设计，无核心 bug。 · 现存入口 [doc/v2/fault-analysis-system.md](../../doc/v2/fault-analysis-system.md) · 原文溯源 877aea13（仅文档溯源） |
| L395 | 🔍 记忆注入的三条 LOW（审计 2026-08-26，判过、未修）：① 归属过滤跑在截断之后 ⟹ 越界项占掉注入名额（实测 SearchLimit=5 + 3 条越界排前面 … | 🔍 ①有代价 ②nit ③默认路径会 panic | 部分开放 | Q24 | ①非合规 backend 返回跨 owner 数据可消耗 WithLimit 后过滤的配额。② scope 小瑕。③ nil item 有 TestStoreMemory_NilSearchItemsSkipped。关联 L403。 · 原文溯源 c194ade2（仅文档溯源） |
| L396 | 🔍 补一句「扇出跑几次」进 godoc（原措辞「口径更正」会让人去找一句已经不在的话——那句挂在 memoryCandidateCap 上，常量连同它已随 145562e 删除… | ✅ 已写进 gatherMemoryCandidates godoc「扇出跑几遍」（2026-10-23） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 基线缺旧引用 145562e · 原文溯源 c194ade2（仅文档溯源） |
| L397 | 🔍 conformance 还缺 ListNamespaces_Default_Limit_Is_100：已补 WithListLimit_Caps，但 Search 那侧是 … | ✅ 已补（2026-10-23，ListNamespaces_Default_Limit_Is_100，各后端过） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 原文溯源 c194ade2（仅文档溯源） |
| L398 | 🔍 CheckpointSchemaVer 挂着 changelog 尾巴 已修（2026-09-23，随加 v16 一并处理）：补回 v13（3a6adbe6 加 TaskI… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [doc/description/three-way-comparison/fix-induced-defects.md](../../doc/description/three-way-comparison/fix-induced-defects.md)、[compose_v2/serialization.go](../../compose_v2/serialization.go) · 基线缺旧引用 3a6adbe6 · 原文溯源 877aea13（仅文档溯源） |
| L399 | 🔍 两处 godoc 风格偏离（无受害者，判不改）：agent_v2/hooks.go 的 NewChainOrchHooks doc 以 ChainOrchHooks 开头，… | ✅ 已判定不改 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/hooks.go](../../agent_v2/hooks.go)、[compose_v2/hooks.go](../../compose_v2/hooks.go) · 原文溯源 877aea13（仅文档溯源） |
| L400 | 🔨 godoc 吞并要不要做成 gate（等拍板）：位置谓词（doc 须以自身符号名开头）全仓 5 条（2026-09-23 staticcheck ST1020-22 实测。… | 🔨 待拍板 | 治理 | Q15 | 增量 commentaudit 已有。godoc 声明归属做 CI 门禁需选择误报和范围。 · 基线缺旧引用 464ffde、a85ea57 · 原文溯源 877aea13（仅文档溯源） |
| L401 | 🔨 另三条可机械化的没建（等拍板）：自检覆盖率归属（守护测试单独跑必须对被守护符号非零覆盖，0% 无歧义）/ 全称断言配 AST 普查测试（机制已有，缺触发规则）/ golde… | 🔨 待拍板 | 治理 | Q15 | 三条历史机器哨兵分别以现有测试对照。按重发证据扩门禁。 · 原文溯源 877aea13（仅文档溯源） |
| L402 | 🔍 编排 Run 序幕重复未收敛：loop_agent.go ≡ reflect_agent.go、parallel_agent.go ≡ routing_agent.go 各… | 🔍 未收敛 | 设计 | Q16 | 编排入口序幕仍有重复，结合真实 Run/Resume 行为一并审。 · 原文溯源 877aea13（仅文档溯源） |
| L403 | 🔍 gatherMemoryCandidates 三条残留（agent_v2/basic_agent.go）：① ListNamespaces 返回值只校 depth 不校 p… | 🔍 ① ✅ 已收口。③ 已不存在（f4f85700）。② 仍在、无害 | 已修/微瑕 | Q24 | ①收口，③ f4f85700。②预分配误差不影响结果，随 L395 一起看。 · 现存入口 [agent_v2/basic_agent.go](../../agent_v2/basic_agent.go) · 基线缺旧引用 f4f85700 · 原文溯源 877aea13（仅文档溯源） |
| L404 | 🔍 中断聚合三条 LOW（compose_v2/interrupt.go）：① MergeInterrupts 改写入参的 AskQuery.Reason 且与结果共享指针（已… | 🔍 未修，低触达 | 观察/小修 | A12 | 围绕已有问题指针重复/共享、errors.Join 链及空结果做精确核验。基本入口合法性和聚合次序已守卫。 · 现存入口 [compose_v2/interrupt.go](../../compose_v2/interrupt.go) · 原文溯源 877aea13（仅文档溯源） |
| L405 | ⏸ 单 agent 自管 todo 清单 —— 有意 defer，结论已重估过（2026-08-13 重估，2026-08-21 补记指针）。判据是产品层 / SDK 层的分野… | ⏸ defer（判据已重估，非「没想过」） | 用户延期 | — | 单 agent 自管 Todo 的实验不进入默认框架。重大任务以已有 Plan 分工。 · 现存入口 [doc/description/three-way-comparison/harness-survey.md](../../doc/description/three-way-comparison/harness-survey.md) · 原文溯源 877aea13（仅文档溯源） |
| L406 | 🟡 【被挤出上下文之后】notes + 历史检索（2026-08-21 调研，分组已订正——原记为「自我追踪三合一」，三家目录结构一致反证 goal 不属这组，见 self-t… | 已实现 | 历史已归档 | C12 关闭 | 按 Owner 和写入者分区，确认摘要去掉原内容后仍可按键取回便签。并入 L415 的授权历史查询。 [现行契约](../v2/self-tracking.md#c12-使用方法) · [便签回归](../../agent_v2/note_tools_integration_test.go) · 原文溯源 0facd299（仅文档溯源） |
| L407 | 🟡 【控制流】goal —— 不作为 feature 做，拆成三件小事（2026-08-21，从「自我追踪」组拆出）。它不是记忆问题：产出是「满足条件时再跑一轮」。 ⚠️ 唯一… | ⬜ OPEN | 设计 | Q12 | 按运行内完成判定、跨轮状态和进度配置分别选，现有 WithTurnGate 首先复用。 · 现存入口 [doc/v2/self-tracking.md](../../doc/v2/self-tracking.md) · 原文溯源 877aea13（仅文档溯源） |
| L408 | 🟡 【执行能力】Sandbox.Exec 之外几乎为零（2026-08-21 调研，成组记）。(a) 文件家族：外部是 seam + 多实现 + 观察策略层（read-befo… | ⬜ OPEN（需先定方向） | 立项 | Q14 | Sandbox.Exec 周围权限、生命周期和工具能力按具体目标选择。 · 现存入口 [doc/description/three-way-comparison/harness-survey.md](../../doc/description/three-way-comparison/harness-survey.md) · 原文溯源 877aea13（仅文档溯源） |
| L409 | 🟢 【压缩层】三条小优化，改动都很小（2026-08-21 源码级对照）。⚠️ (a) 2026-08-26 实测比写的更糟：空段落占位符指令中文版只有第 9 段有，英文版 9… | ⬜ OPEN | 设计 | Q10 | 摘要 prompt、边界提示与持久强制压缩分开选。第三项会触及 transient hook 所有权。 · 现存入口 [doc/description/three-way-comparison/harness-survey.md](../../doc/description/three-way-comparison/harness-survey.md)、[agent_v2/autocompact_prompts.go](../../agent_v2/autocompact_prompts.go) · 原文溯源 877aea13（仅文档溯源） |
| L410 | 🟢 【审批层】两条小优化（2026-08-21 调研）。⚠️ (a) 的缺陷理由 2026-08-26 实测为假，动手前必须重写论证：条目原说「实现上规则命中就放行、隐含压过 … | ⬜ OPEN（(a) 论证需重写 + 待拍板） | 设计 | Q11 | ①风险默认 ask 与显式宽批准的优先级。②配置和样例随规则。关联 L438。 · 现存入口 [agent_v2/approval.go](../../agent_v2/approval.go)、[doc/description/three-way-comparison/harness-survey.md](../../doc/description/three-way-comparison/harness-survey.md) · 原文溯源 877aea13（仅文档溯源） |
| L411 | 🟡 sql.NewHistoryStore 只在 SQLite 上跑过 conformance（2026-10-22 新增）。2026-11-11 在 PostgreSQL 1… | ✅ 已验证 | 完成 | A02 | sql/conformance_integration_test.go 与 L19 有 PostgreSQL 和 MySQL 本地测试结果。实际 Job 结果单独见 L488。 · 现存入口 [sql/conformance_integration_test.go](../../sql/conformance_integration_test.go)、[.gitlab-ci.yml](../../.gitlab-ci.yml) · 原文溯源 8ba76d27（仅文档溯源） |
| L412 | 🟡 HistoryStore 缺「读尾巴」，长会话每次 Run 全量拉（2026-08-21 调研）。接口只有 Append / Load（已核实），而 Load 的契约是「返… | 表内叙述见原行 | 完成 | — | HistoryQuery 的 Before/Limit 已支持有界尾读，HistoryStore conformance 与 e185 离线回放不同，避免混为一条。 · 现存入口 [agent_v2/history.go](../../agent_v2/history.go)、[doc/description/three-way-comparison/harness-survey.md](../../doc/description/three-way-comparison/harness-survey.md)、[doc/v2/usage-guide.md](../../doc/v2/usage-guide.md) · 基线缺旧引用 dac3285d、84c0f515 · 原文溯源 0facd299（仅文档溯源） |
| L413 | 🟡 spill 该拆成独立 seam（2026-08-21 调研）。我们的 offload 绑在 MicroCompact 里、只在压缩触发时发生。外部是独立 seam（存储可… | ✅ 2026-10-20 9f8afadc：WithToolResultSpill 在结果产生时转存、消息流里只留预览 + 取回 id，框架注入… | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/microcompact.go](../../agent_v2/microcompact.go)、[doc/description/three-way-comparison/harness-survey.md](../../doc/description/three-way-comparison/harness-survey.md)、[doc/v2/tool-output-spill.md](../../doc/v2/tool-output-spill.md) · 基线缺旧引用 9f8afadc · 原文溯源 0facd299（仅文档溯源） |
| L414 | 🔵 Code Mode（工具暴露成代码命名空间）——值得单独立项调研（2026-08-21，两家独立都做了、我们零覆盖）。模型写一段代码在受限执行单元里跑，N 次工具调用能写成… | ⬜ OPEN（先立项调研） | 立项 | Q14 | Code Mode 与工具执行隔离、审核和 schema 一起论证。 · 现存入口 [doc/description/three-way-comparison/harness-survey.md](../../doc/description/three-way-comparison/harness-survey.md) · 原文溯源 877aea13（仅文档溯源） |
| L415 | 🔵 授权化的会话检索（2026-08-21 调研）。外部的检索独立于压缩、且模型入口要过授权。⚠️ 我们不必新造授权层——HistoryKey.Owner 本就是多租户隔离维（… | 已实现 | 并入 L406 | C12 关闭 | 入口授权到当前任务绑定的历史源，只查本成员此前任务的文本。 [AG-UI 回归](../../agui/history_search_test.go) · [授权续跑回归](../../agent_v2/history_search_resume_test.go) · 原文溯源 877aea13（仅文档溯源） |
| L416 | 🔵 approve_always 若要做成跨进程持久，动手前必读一条外部教训（2026-08-21 调研）。我们今天之所以安全，恰恰因为它存在 RunSession value… | ⬜ 前瞻警告（非当前缺陷） | 前瞻 | — | 批准持久化的数据和权限治理属于未承诺的特性。当前内存规则回收另见 L556。 · 现存入口 [agent_v2/approval.go](../../agent_v2/approval.go)、[doc/description/three-way-comparison/harness-survey.md](../../doc/description/three-way-comparison/harness-survey.md) · 原文溯源 877aea13（仅文档溯源） |
| L417 | 审批模式不进 prompt，模型只能试错 | ⬜ OPEN（2026-08-21 调研发现） | 提示已关闭，主动请求待决 | Q11 | WithApprovalPrompt 已接入 system preamble，TestApprovalPrompt_InSystemPreamble 验证。模型主动请求与说明理由并入审批分级。 |
| L418 | audit 缺「什么才算一条 finding」的事前判据 | ⬜ OPEN（2026-08-21 调研发现） | 部分关闭 | Q15 | AGENTS 已要求证伪、正对照和所有权，剩 finding 的准入证据/严重度细则。 · 现存入口 [doc/description/three-way-comparison/harness-survey.md](../../doc/description/three-way-comparison/harness-survey.md) · 原文溯源 877aea13（仅文档溯源） |
| L419 | 🟡 每次工具调用没有超时预算 已做（2026-08-28，f150c0d+cef1206）：WithToolTimeout(d)——deadline 交给工具、失效可见（不看 … | ✅ 已做 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/basic_agent.go](../../agent_v2/basic_agent.go) · 基线缺旧引用 f150c0d、cef1206 · 原文溯源 877aea13（仅文档溯源） |
| L420 | 🟡 重复工具调用无检测，唯一防线 maxRounds 是悬崖 已做（2026-09-21）：WithRepeatToolReminder，默认关。三条判据都配了承重哨兵（执行之… | 🟡 部分完成（重复检测未做） | 已修（旧标签） | — | agent_v2/repeat_tool.go:115 / repeat_tool_e2e_test.go。WithRepeatToolReminder 覆盖重复调用。 · 现存入口 [doc/description/three-way-comparison/harness-survey.md](../../doc/description/three-way-comparison/harness-survey.md) · 基线缺旧引用 873d6542、446bb0e0 · 原文溯源 877aea13（仅文档溯源） |
| L421 | 长跑工具没有统一的后台 job 协议 | ✅ 2026-10-21 1855bf52：WithBackgroundTasks——点名的工具跑过 YieldAfter 还没返回就转入后台、… | 完成 | — | 1855bf52 WithBackgroundTasks 实现长工具 YieldAfter。区分 L360 持久子 agent。 · 现存入口 [doc/description/three-way-comparison/harness-survey.md](../../doc/description/three-way-comparison/harness-survey.md)、[doc/v2/background-tasks.md](../../doc/v2/background-tasks.md) · 基线缺旧引用 1855bf52 · 原文溯源 0facd299（仅文档溯源） |
| L422 | 🟡 后台任务只在顶层生效（2026-10-21，1855bf52 的有意限制）：编排成员、被当工具调的 agent（AgentAsTool / RunSubAgent / sk… | ⬜ OPEN（等需求） | 已关闭 | C13 | 编排成员及经框架派发的明确子调用可转后台。工具控制和通知按会话、任务、子图及已提交句柄隔离。 [跨层回归](../../agent_v2/background_task_nested_test.go) · [范围](../../doc/v2/background-tasks.md#23-执行范围) |
| L423 | ⏸ 后台任务不落盘（2026-10-21，有意）：任务与结果在进程里，进程重启之后都没了，模型再查得到「没找到」。续跑时转入后台的那次调用命中工具账、不再执行。落盘只会留下一个… | ⏸ 有意不做 | 边界已确认 | C13 | 存档保留句柄和已提交的消息。运行和待交付终态由进程内管理器持有，换管理器后状态查询失败且不重放工具。跨进程执行沿用 e185749 的显式持久子 Agent 或外部作业系统。 [恢复边界](../../doc/v2/background-tasks.md#27-生命周期与上限backgroundtaskmanager) |
| L424 | 🟡 AutoCompact 定尾部按「最后一条 user 消息所在组」，框架合成的 user 消息会挪动它 已修（2026-10-22）：新增 agent_v2.IsFrame… | ✅ 已做 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/autocompact.go](../../agent_v2/autocompact.go)、[doc/v2/background-tasks.md](../../doc/v2/background-tasks.md) · 原文溯源 0facd299（仅文档溯源） |
| L425 | 🟢 压缩边界的体量与备忘指纹的覆盖面（2026-10-20，9d058b7f / a96c2cba 的已知代价）：(a) 边界带着那一刻的完整替代历史（受保护的组 + 摘要 +… | ⬜ OPEN | 部分开放 | Q17、A01 | 可保护上下文增长尚需量测。552685b 扩备忘覆盖已知标注，fb1f22e 审批绑定实际送模请求。 · 基线关联提交 552685b（fix: 修复合并复审中的取消补偿与续跑回归） · 现存回归 [TestAutoCompact_PrefixToolArgsOrReasoningRewritten_MemoNotUsed](../../agent_v2/compaction_memo_test.go#L238) · 定义 0facd299 · 现存入口 [agent_v2/compaction_boundary.go](../../agent_v2/compaction_boundary.go)、[doc/v2/context-compaction.md](../../doc/v2/context-compaction.md) · 基线缺旧引用 9d058b7f、a96c2cba · 原文溯源 552685b0（仅文档溯源） |
| L426 | 🟡 EstimateMessageTokens 把工具结果估成两倍 已修（2026-10-28）（2026-10-21 写增量摘要用例时发现，改动前就有）：schema.Too… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/token_estimate.go](../../compose_v2/token_estimate.go) · 原文溯源 82c0802c（仅文档溯源） |
| L427 | 🟢 转存：被批内裁决换掉的那几条按替换消息自己的失败标注处理，没有专门用例 已补（2026-10-21，6dd56b57）：TestToolResultSpill_Supers… | ✅ 已做 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestToolResultSpill_SupersededBigResult_Spilled](../../agent_v2/tool_spill_hook_test.go#L150) · 定义 0facd299 · 现存入口 [agent_v2/basic_builder.go](../../agent_v2/basic_builder.go) · 基线缺旧引用 6dd56b57 · 原文溯源 0facd299（仅文档溯源） |
| L428 | 🟢 同一个任务里两个归属返回同一个消息对象时，后一个的回复不进会话历史（2026-10-21 审计时发现，改动前就有：基线与本分支跑同一个探针结果相同）：Sequential … | ⬜ OPEN（低优先：执行体复用消息对象少见） | 已复现 | A16 | `7ebad49` 的内存和 SQLite 均复现，两个独立输入共用回复 ID 时缺第二份归属。[四组对照](#2026-11-23-会话历史与评测复核) · [历史归属](../../agent_v2/history_slot.go) · 基线缺旧引用 7f0958b5 · 原文溯源 0facd299（仅文档溯源） |
| L429 | 🟡 节点体成功之后、提交之前作废时，tools 节点写的会话历史记两份 已修（2026-10-21）：tools 节点另记「这一批已记过会话历史」、model 节点把模型调用记… | ✅ 已做 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/basic_builder.go](../../agent_v2/basic_builder.go)、[agent_v2/model_call_record.go](../../agent_v2/model_call_record.go) · 原文溯源 0facd299（仅文档溯源） |
| L430 | 🟡 顶层 BasicAgent 不读 WithHistoryCtx 已修（2026-10-21）：BasicAgent 用 historyCfgFor——ctx 声明了就以它为… | ✅ 已做 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/history.go](../../agent_v2/history.go)、[agent_v2/basic_agent.go](../../agent_v2/basic_agent.go) · 原文溯源 0facd299（仅文档溯源） |
| L431 | 🟢 只保得住字符串标注的后端过得了 conformance，框架的布尔标注在它上面失效 已修（2026-10-21）：MessageFields 加布尔、数字、数组、对象四种标… | ✅ 已做 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/history_conformance](../../agent_v2/history_conformance) · 原文溯源 0facd299（仅文档溯源） |
| L432 | 🔵 成功路径的钩子 panic 让已完成的节点作废、续跑重跑节点体 已修（2026-10-22）：不变量「观测钩子出错不得让已经做完的工作再做一次」，五个入口一起改——节点体成… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/graph_loop.go](../../compose_v2/graph_loop.go)、[compose_v2/observer_hook_panic_test.go](../../compose_v2/observer_hook_panic_test.go)、[agent_v2/observer_hook_panic_test.go](../../agent_v2/observer_hook_panic_test.go) · 原文溯源 0facd299（仅文档溯源） |
| L433 | 🟡 成功路径兜住 End 钩子的 panic 之后，链里排在后面、在 End 钩子里做决定的钩子被静默跳过 已修（2026-10-28）：ChainOrchHooks 的 On… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestChainHooks_BusinessRecoverSeesOriginalPanic](../../hook/chain_end_panic_test.go#L58) · 定义 82c0802c · 现存入口 [compose_v2/hooks.go](../../compose_v2/hooks.go)、[compose_v2/graph_loop.go](../../compose_v2/graph_loop.go)、[compose_v2/chain_hook_panic_test.go](../../compose_v2/chain_hook_panic_test.go) · 基线缺旧引用 b2b67243 · 原文溯源 82c0802c（仅文档溯源） |
| L434 | 🟡 失败路径上 OnAgentEnd panic 把原错误整个换掉，中断与终局标记都丢 已修（2026-10-28）：agent_v2 / a2a 一半见下方 2026-10-… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/agent_helpers.go](../../agent_v2/agent_helpers.go)、[a2a/remote_agent.go](../../a2a/remote_agent.go)、[hook/hooks.go](../../hook/hooks.go) · 基线缺旧引用 b2b67243、c428d26e · 原文溯源 82c0802c（仅文档溯源） |
| L435 | 🟢 OnNodeEvent 的确定性 bug 让每个流式片段各记一条带栈的 ERROR 已修（2026-10-28）：同一个 sink（一次节点执行）上只在第 1、10、100… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/hooks.go](../../compose_v2/hooks.go)、[compose_v2/event_hook_panic_log_test.go](../../compose_v2/event_hook_panic_log_test.go) · 基线缺旧引用 b2b67243 · 原文溯源 82c0802c（仅文档溯源） |
| L436 | 🟢 旧版 observability hook 约 97 行注释过时 已修（2026-10-28）：钩子链的结束一侧改成每个钩子都调到（7702f0ee / 35dffd25… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 基线缺旧引用 7702f0ee、35dffd25 · 原文溯源 82c0802c（仅文档溯源） |
| L437 | 🔵 钩子链停下之后，续跑从停下的那个钩子接着跑 决定不做（2026-10-22 调研后）（2026-10-22 审计时对照出来）：模型一轮在 OnModelEnd 里因为问人 … | ✅ 决定不做 | 既定边界/非目标 | — | 按决议留档，按当前证据和明确调用需求再开启。 · 现存入口 [hook/model_reuse.go](../../hook/model_reuse.go)、[agent_v2/basic_builder.go](../../agent_v2/basic_builder.go)、[doc/v2/hitl-resume.md](../../doc/v2/hitl-resume.md) · 原文溯源 0facd299（仅文档溯源） |
| L438 | 审批只有一档，缺「异步观察 → 按风险升级为同步拦截」 | ⬜ OPEN（2026-08-21 调研发现） | 部分开放 | Q11 | WithApprovalMode 已有三档，并用 WithApprovalHeuristic 逐工具调整。自动异步观察按风险升级是未交付的不同机制，与 L410 同簇。 · 现存入口 [doc/description/three-way-comparison/harness-survey.md](../../doc/description/three-way-comparison/harness-survey.md) · 原文溯源 877aea13（仅文档溯源） |
| L439 | 信任边界是分散防护，缺一份统一声明 | ⬜ OPEN（2026-08-21 调研发现） | 文档 | Q14、Q15 | AGENTS、store/obs/ops 分散覆盖信任边界。可独立归并真实权限、外部端点和数据流。 · 现存入口 [doc/description/three-way-comparison/harness-survey.md](../../doc/description/three-way-comparison/harness-survey.md)、[skill/sanitize.go](../../skill/sanitize.go) · 原文溯源 877aea13（仅文档溯源） |
| L440 | 同一写入者在一次任务里被调多次 ⟹ 记忆键相撞 已修（2026-08-27）：键换成 <RunID>_assistant_<内容指纹>。 序号那个量不是我们的——它数当前 se… | ✅ 已修（2026-08-27，ba629eef） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/basic_agent.go](../../agent_v2/basic_agent.go) · 基线缺旧引用 ba629eef · 原文溯源 877aea13（仅文档溯源） |
| L441 | 内部决策 LLM 配了 WithStoreMemory 会撞键 已结案（2026-08-24）：它们本来就不该配记忆。 「该走哪个分支 / 够不够好」是这一次的控制信号，不是跨… | ✅ 结案（不修） | 既定边界/非目标 | — | 按决议留档，按当前证据和明确调用需求再开启。 · 现存入口 [agent_v2/member_dispatch.go](../../agent_v2/member_dispatch.go) · 原文溯源 877aea13（仅文档溯源） |
| L442 | 活文档里 36 处引用已删除的 MakeInterruptID 已清（2026-08-07，随 fail-fast 那一轮）。活文档 0 残留（doc/issue\&#124;revie… | ✅ DONE（2026-08-07） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [doc/description](../../doc/description)、[doc/v2](../../doc/v2)、[doc/issue](../../doc/issue) · 原文溯源 877aea13（仅文档溯源） |
| L443 | 🔬 全项目盘点「哪些方案是我自己拍的、没对照过业内」（⚠️ 2026-08-26 按条目自己的判据重跑 grep：7 条候选剩 1 条——4 层压缩 / fallback / … | OPEN（2026-07-31 立项，7 个零覆盖子系统已实测列出，逐条待查） | 周期研究 | Q15 | 已有三方对照。旧七个子系统的无覆盖说法逐项复查，当前无逐项工程结论。 · 现存入口 [doc/description/three-way-comparison](../../doc/description/three-way-comparison)、[doc/v2](../../doc/v2) · 原文溯源 877aea13（仅文档溯源） |
| L444 | 🔬 全项目盘查「我们是唯一多出一个动作的地方」（⚠️ 2026-08-26 核验：4 条候选 2 条作废——query.NS 那条 AskQuery 根本没有 NS 字段（是 … | OPEN（2026-07-30 立项，候选 4 条已挖，逐条待查） | 周期研究 | Q15 | 独有动作四候选是研究线索，按当前源码取证。 · 现存入口 [doc/description/three-way-comparison](../../doc/description/three-way-comparison)、[doc/description/three-way-comparison/conversation-history.md](../../doc/description/three-way-comparison/conversation-history.md) · 原文溯源 877aea13（仅文档溯源） |
| L445 | ⚠️ 本条 2026-08-26 核验：成因写反了，且它提的正解已被实现后撤回——保留只为记住这个教训，别照着做。 成因错在哪：条目说 tool_search 必须排除是因为「… | 作废（2026-09-18 核验：tool_search 那半就是本表「tool_search 的「同批」那半」一行，转交那半已由 bd8b73… | 已被替代 | — | 旧根因判断已证伪，相关设计实现后撤回。保留实验历史。 · 现存入口 [agent_v2/basic_agent.go](../../agent_v2/basic_agent.go) · 基线缺旧引用 f990f8c、60cecdc · 原文溯源 877aea13（仅文档溯源） |
| L446 | cp 体积：NodeStates 每轮累积 + 每超步全量重写 ⟹ O(n²) 已解决（2026-07-31）：Snapshot 改成投影导出——只带 {key(m.NodeI… | 已解决 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/serialization.go](../../compose_v2/serialization.go)、[compose_v2/node_state_projection_test.go](../../compose_v2/node_state_projection_test.go) · 原文溯源 877aea13（仅文档溯源） |
| L447 | 🟡 Resume 路径不带「新任务」信号 ⟹ 遗留分支子 cp 被 Resume 捡到 已修（2026-08-28，3711b14 身份维顺带闭合，完整链条实测）：Resume… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestCrossTask_ResumeDoesNotAdoptAbandonedBranch](../../agent_v2/cross_task_resume_adoption_test.go#L59) · 定义 877aea13 · 基线缺旧引用 3711b14 · 原文溯源 877aea13（仅文档溯源） |
| L448 | 🟡 RunSession.Events 存不下 tool_result，导致 events 源的 prior 里 tool_call 必然悬空（2026-08-04 audit… | OPEN（待拍板） | 契约 | Q13 | agent_v2/session.go 的 Events 与历史承载有差异。确立观测事件和权威前文职责，避免孤儿 tool call。并 L449/L595。 · 现存入口 [agent_v2/session.go](../../agent_v2/session.go)、[doc/description/three-way-comparison/conversation-history.md](../../doc/description/three-way-comparison/conversation-history.md) · 原文溯源 877aea13（仅文档溯源） |
| L449 | 🟡 return-direct 收尾时最终答复可能是空 Content 大半已修（2026-08-28，cb69fe4+ddc3e11）：业务 return-direct 工具… | ✅ 已修 | 完成/非目标 | Q13、D21 | 业务 return-direct 最终模型输出早已修。框架 route/transfer 不产生最终正文属 BasicAgentFinalMessage 三档契约。跨成员同批工具可见性另看 L448/L595。 · 现存入口 [agent_v2/basic_builder.go](../../agent_v2/basic_builder.go) · 基线缺旧引用 cb69fe4、ddc3e11 · 原文溯源 877aea13（仅文档溯源） |
| L450 | ✅ 业务手写 tool 里跑 agent 时摘不掉转交槽 已解决（2026-08-19，转交能力改按次授予）。业务写的 FuncTool 签名是 (ctx, args)，手上没… | ✅ DONE（2026-08-19） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 原文溯源 877aea13（仅文档溯源） |
| L451 | 🟡 route_to 的孙辈越权 已修（1e937d9）：withoutRoutePendingNS 接在 AgentAsTool / skill fork 两个工具边界，哨兵… | ✅ 已修（1e937d9） | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestToolBoundaries_StripBothControlChannels](../../agent_v2/tool_boundary_accounting_test.go#L27) · 定义 877aea13 · 现存入口 [agent_v2/route_tool.go](../../agent_v2/route_tool.go) · 基线缺旧引用 1e937d9 · 原文溯源 877aea13（仅文档溯源） |
| L452 | 转交裁决的确定性在组合编排候选下不成立 已修（2026-08-24）：两条出路都做了——键换成 (tool_call ID, 批内下标) 两维（ID 管跨批、下标管同批里 ID… | ✅ DONE（2026-08-24） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/handoff_tool.go](../../agent_v2/handoff_tool.go) · 原文溯源 877aea13（仅文档溯源） |
| L453 | 🟡 routePendingKey ns 维零覆盖 已补哨兵（2026-08-29）：白盒维度断言 TestRoutePendingKey_NSDimensionLoadBea… | ✅ 已补 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/route_tool.go](../../agent_v2/route_tool.go) · 原文溯源 877aea13（仅文档溯源） |
| L454 | ✅ lastAssistant 会把上一轮的陈旧答复当成本轮的答案（已修：最终产出改由决策点写进 basicFinalCh，prior 结构上进不去。lastAssistant… | ✅ 已修（lastAssistant 已删） | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestStaleAssistantShadowsThisRoundExit](../../agent_v2/record_leak_verify_test.go#L156) · 定义 877aea13 · 现存入口 [agent_v2/basic_agent.go](../../agent_v2/basic_agent.go) · 原文溯源 877aea13（仅文档溯源） |
| L455 | 🟡 没有「声明式中断点」（2026-08-07 调研发现，grep InterruptBefore 全仓 0 命中）。想在某个节点前停下来看一眼，今天只能改那个节点的代码去抛中… | ✅ 已做 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/breakpoint.go](../../compose_v2/breakpoint.go)、[doc/v2/execution-control.md](../../doc/v2/execution-control.md) · 基线缺旧引用 fc01bb44、c5cf9106 · 原文溯源 0facd299（仅文档溯源） |
| L456 | 🟡 没有「每节点超时」，而我们又选了「一个分支失败不掐兄弟」（2026-08-07 调研发现。⚠️ 另见本表「每次工具调用没有超时预算」——那是更细的工具级粒度）。三家都是「任… | ✅ 已做 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/node_policy.go](../../compose_v2/node_policy.go)、[doc/v2/execution-control.md](../../doc/v2/execution-control.md) · 基线缺旧引用 e6ccb2c9、c5cf9106 · 原文溯源 0facd299（仅文档溯源） |
| L457 | 🔵 节点的空闲超时（有进度就续期）还没有（2026-10-20，WithNodeTimeout 落地时有意不做）：墙钟时限对长时间流式生成的模型节点不友好——生成 3 分钟是正… | 已实现 | 历史已归档 | C04 关闭 | `WithNodeIdleTimeout` 提供每次尝试的续期预算，固定时限保持绝对上限。 [进度与期限](../v2/execution-control.md#22-固定时限空闲时限与取消) · [GraphAgent 流式回归](../../agent_v2/node_idle_timeout_test.go) · 原文溯源 0facd299（仅文档溯源） |
| L458 | 🔵 AG-UI / A2A 没把断点细节转出去（2026-10-20 审计顺带发现）：agui 只把 Reason=breakpoint 透给前端，AskQuery.Break… | 已实现 | 历史已归档 | C03 关闭 | 协议带断点坐标，续发核对当轮地址。回归覆盖同名子图、任务快照、普通答复与远端断点确认的配对。 [AG-UI 回归](../../agui/breakpoint_test.go) · [转述回归](../../agui/a2a_breakpoint_test.go) · [A2A 回归](../../a2a/server/breakpoint_test.go) · 原文溯源 0facd299（仅文档溯源） |
| L459 | 🔵 GraphAgent 没有单次调用级的断点（2026-10-20）：只有构造期 WithGraphInterruptBefore/After（Run 与 Resume 都带… | 已实现 | 历史已归档 | C05 关闭 | GraphAgent 识别单次 Run 和 Resume 的断点选项。回归覆盖节点校验、作用域、SQLite 重连及当前断点 ID。 [用法](../v2/execution-control.md#11-用法) · [编排回归](../../agent_v2/graph_agent_breakpoint_test.go) · [跨层回归](../../sql/agui_breakpoint_test.go) · 原文溯源 0facd299（仅文档溯源） |
| L460 | 🟡 没配存档时成员重试，第二次尝试把第一次的输入当上文再读一遍 已修（2026-10-20）：成员每次尝试的会话事件先写在暂存 lane 上（attemptLanes，runM… | ✅ 已修（成员重试） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/attempt_lane.go](../../agent_v2/attempt_lane.go)、[agent_v2/member_retry_events_test.go](../../agent_v2/member_retry_events_test.go) · 原文溯源 0facd299（仅文档溯源） |
| L461 | 🟡 并行分支看得到兄弟分支的事件 已修（2026-10-21）：两条路。(1) lane 读祖先 lane 是实时读：并行作为编排成员跑在成员的暂存 lane 上时（5f509… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/session.go](../../agent_v2/session.go)、[agent_v2/parallel_lane_isolation_test.go](../../agent_v2/parallel_lane_isolation_test.go) · 基线缺旧引用 5f5099f9 · 原文溯源 e30501bd（仅文档溯源） |
| L462 | 🟡 ⚠️ 锚点已漂（2026-08-26）：原文说的「11 个调用点」现在是 2 个（member_dispatch.go 的 runMember + handoff_agen… | ✅ 已修（2026-08-28 3711b147，即本表首部「重试会重放成员内部已成功的部分」那行。2026-09-18 核验 TestRetr… | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestRetry_Granularity](../../agent_v2/retry_granularity_test.go#L49) · 定义 877aea13、[TestRetry_CrossTaskIsolationHolds](../../agent_v2/retry_granularity_test.go#L103) · 定义 877aea13 · 现存入口 [compose_v2/retry.go](../../compose_v2/retry.go)、[doc/issue/issues.md](../../doc/issue/issues.md) · 基线缺旧引用 3711b147 · 原文溯源 877aea13（仅文档溯源） |
| L463 | 🔴 嵌套图里 OnNodeStart 读到的是父节点的 NodeID ⟹ 中断身份跨 Resume 会漂 ⟹ livelock 已修（2026-08-07）：Run 入口 cl… | ✅ DONE（2026-08-07） | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestHookSite_NestedGraphAlsoNoID](../../compose_v2/hook_site_test.go#L249) · 定义 877aea13 · 现存入口 [compose_v2/graph_loop.go](../../compose_v2/graph_loop.go) · 原文溯源 877aea13（仅文档溯源） |
| L464 | 🔴 OnToolStart 钩子与工具体算出同一个 ID 已修（2026-08-07）：InterruptSite 加一维 ToolCallID（不是换掉下标）。 根因不是「触… | ✅ DONE（2026-08-07） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/interrupt.go](../../compose_v2/interrupt.go) · 原文溯源 877aea13（仅文档溯源） |
| L465 | 🔴 同超步两个分支各抛一条中断、ID 相同 ⟹ 用户只被问一件事，两件事都执行 已修（2026-08-11）：recordInterrupt（单条、撞了 first-write… | ✅ DONE（2026-08-11） | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestInterrupt_DupRejectStillCommitsSiblingWrites](../../compose_v2/interrupt_test.go#L700) · 定义 877aea13 · 现存入口 [compose_v2/channel_manager.go](../../compose_v2/channel_manager.go) · 原文溯源 877aea13（仅文档溯源） |
| L466 | 🔴 跨超步复用同一个自填 InterruptID 已修（c1171a2 + 20672f8 + 92a869d）：修法不是在身份算法上加维，而是一条与身份正交的兑付记账（com… | ✅ 已修（剩「业务裸读 GetResumeContext(ctx).UserInputs[k] 绕过记账」这一已知边界。graph_loop.g… | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestAnswerConsumption_HookPhaseCovered](../../compose_v2/answer_consumption_hook_test.go#L60) · 定义 877aea13 · 现存入口 [compose_v2/graph_loop.go](../../compose_v2/graph_loop.go)、[compose_v2/answer_consumption.go](../../compose_v2/answer_consumption.go) · 基线缺旧引用 c1171a2、20672f8 · 原文溯源 877aea13（仅文档溯源） |
| L467 | 🔴 WithStaleWriteGuard 开着 + 复用 session ⟹ 后续任务永久失败 已修（2026-08-12）：根治不是补覆盖率，是撤掉那条分支——先把 Run… | ✅ DONE（2026-08-12，commit 7c7de26） | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestStaleWriteGuard_NoBaselineDoesNotBlockCleanup](../../compose_v2/stale_write_guard_test.go#L937) · 定义 877aea13 · 现存入口 [compose_v2/durability.go](../../compose_v2/durability.go)、[agent_v2/agent_helpers.go](../../agent_v2/agent_helpers.go) · 基线缺旧引用 0e7c4a5、7c7de26 · 原文溯源 877aea13（仅文档溯源） |
| L468 | 🟡 ErrCheckpointNotResumable 在 fan-out 下被兄弟中断吞一轮 已修（2026-08-27/28 若干 commit）：exitErr 阶梯现为… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/graph_loop.go](../../compose_v2/graph_loop.go) · 原文溯源 877aea13（仅文档溯源） |
| L469 | 📌 ⚠️ 决策本体仍有效，但它的决定性论证已被本仓 2026-08-13 的改动推翻，2026-08-26 核验发现。 原论证列了四项「合并与否两边一样」：ListPendin… | 已决（2026-08-11。2026-09-18 核验仍成立，文案待清） | 文档 | Q15 | 历史决定有效。更新已变化的决定性论证。 · 现存回归 [TestPendingList_RebuiltNotMerged](../../compose_v2/checkpoint_not_resumable_test.go#L260) · 定义 877aea13 · 现存入口 [compose_v2/graph_loop.go](../../compose_v2/graph_loop.go)、[doc/description/three-way-comparison/checkpoint-storage.md](../../doc/description/three-way-comparison/checkpoint-storage.md)、[a2a/server](../../a2a/server) · 原文溯源 877aea13（仅文档溯源） |
| L470 | 🔴 CPStatusFailed 那道 auto-load gate 该撤掉 已撤（2026-08-13）：三处闸门（Run 入口 auto-load / 子图载入 / age… | ✅ 已撤（2026-08-13） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/graph_loop.go](../../compose_v2/graph_loop.go)、[compose_v2/subgraph.go](../../compose_v2/subgraph.go) · 基线缺旧引用 2b5c9bc、33350ee · 原文溯源 877aea13（仅文档溯源） |
| L471 | 🔴 超步部分失败时「存档标 Pending/Failed」骑在仲裁单值上 ⟹ 34/6 抖 已修（2026-08-13）：跟 AbortErr 同一个形状——「本超步有没有分支… | ✅ DONE（2026-08-13） | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestStayPending_IsFactNotArbitration](../../compose_v2/stay_pending_fact_test.go#L26) · 定义 877aea13 · 现存入口 [compose_v2/graph_loop.go](../../compose_v2/graph_loop.go) · 原文溯源 877aea13（仅文档溯源） |
| L472 | 🔴 同一种越界，读路径检测并拒绝、删路径既不检测也不拒绝（2026-08-11 定稿。⚠️ 本条曾被写成「删除作用域该收窄」，动手实现时被两条设计哨兵证伪，已整条改写——见下）… | 已定稿：有害那半已修（错误正文不再教人 WithFreshRun）。删路径不校验身份的结构性不对称判为不修（2026-09-18 核验：purg… | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/graph_loop.go](../../compose_v2/graph_loop.go)、[doc/description/three-way-comparison/checkpoint-storage.md](../../doc/description/three-way-comparison/checkpoint-storage.md) · 原文溯源 877aea13（仅文档溯源） |
| L473 | 🔴 exitErr 不加「abort 优先」——已定稿不做 已改判并落地（2026-08-13）：原判据「仲裁选谁只该决定报告，不该决定后果」方向是对的，但当成了不做的理由——… | ✅ 已改判并落地（2026-08-13，TestExitErr_AbortDominatesInterrupt） | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestExitErr_AbortDominatesInterrupt](../../compose_v2/exit_err_priority_test.go#L35) · 定义 877aea13 · 现存入口 [compose_v2/graph_loop.go](../../compose_v2/graph_loop.go)、[doc/description/three-way-comparison/checkpoint-storage.md](../../doc/description/three-way-comparison/checkpoint-storage.md) · 原文溯源 877aea13（仅文档溯源） |
| L474 | 🔴 WithStaleWriteGuard 一开，每个成功的顶层 Run 都返 ErrCheckpointStale 已修（2026-08-11，commit 0e7c4a5）… | ✅ DONE（2026-08-11） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/durability.go](../../compose_v2/durability.go)、[agent_v2/agent_helpers.go](../../agent_v2/agent_helpers.go) · 基线缺旧引用 0e7c4a5 · 原文溯源 877aea13（仅文档溯源） |
| L475 | 🟡 9 编排没有「从失败现场续跑」这条路 已闭合（2026-08-13，撤 gate 顺带）：agent_v2.Resume(sid) 现在放行失败档——不带答案 = 重试失败… | ✅ 已闭合（2026-08-13，TestResume_FromFailureSite_UpstreamNotReplayed） | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestResume_NoPendingCp_SaysWhich](../../agent_v2/resume_no_cp_diagnosis_test.go#L23) · 定义 877aea13、[TestResume_FromFailureSite_UpstreamNotReplayed](../../agent_v2/resume_from_failure_test.go#L32) · 定义 877aea13 · 现存入口 [agent_v2/resume_helpers.go](../../agent_v2/resume_helpers.go)、[compose_v2/checkpointer.go](../../compose_v2/checkpointer.go) · 原文溯源 877aea13（仅文档溯源） |
| L476 | 🟡 agui 匿名会话（不传 threadId）产生持久存档但没有任何回收路径 已修（2026-08-11）：入口铸一个 id，让匿名态根本不存在。铸而不是拒——拒会打断「我就… | ✅ DONE（2026-08-11） | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestAnonymousRun_MintsThreadIDAndReclaims](../../agui/thread_id_test.go#L29) · 定义 877aea13 · 现存入口 [agui/handler.go](../../agui/handler.go)、[agui/thread_id.go](../../agui/thread_id.go) · 原文溯源 877aea13（仅文档溯源） |
| L477 | 🟡 agui 最常走的那条错误分支 code 是空串 已修（2026-08-11。四档，2026-08-12 更正——原文写「三档」是 checkpoint_not_resum… | 🟡 agui ✅ 已修。a2a/server 同款仍未做（2026-09-18 核验：兜底分支只按 stale / not-resumable … | 公开投影已关闭 | D09 | D09 的 A2A 状态消息带 crew.errorCode，AG-UI RunError 带 code。两边输出固定正文，合法挂起与不同存档失败独立处置。 [A2A wire 回归](../../a2a/server/run_outcome_test.go) · [AG-UI 回归](../../agui/run_outcome_test.go) |
| L478 | 🟡 graph_loop.go Resume 入口那条 len(CurrentFrontier)==0 → return nil 会静默把「什么都没干」报成成功 已修（2026… | ✅ DONE（2026-08-11） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/graph_loop.go](../../compose_v2/graph_loop.go)、[compose_v2/subgraph.go](../../compose_v2/subgraph.go) · 原文溯源 877aea13（仅文档溯源） |
| L479 | 🟡 recordInterrupt 的 first-write-wins 去重零哨兵 已消失（2026-08-11）：去重机制整个删掉换成硬失败，所以「零哨兵」这个问题不复存在… | ✅ DONE（2026-08-11） | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestInterrupt_RejectsDuplicateIDsAcrossBranches](../../compose_v2/interrupt_test.go#L648) · 定义 877aea13 · 现存入口 [compose_v2/channel_manager.go](../../compose_v2/channel_manager.go) · 原文溯源 877aea13（仅文档溯源） |
| L480 | 🟡 图执行循环之外的 hook 抛中断 ⟹ 绕过全部校验且不落存档 已修（2026-08-29）：顶层 OnAgentStart（19 处调用点收敛进 wrapAgentSta… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/agent_helpers.go](../../agent_v2/agent_helpers.go)、[compose_v2/graph_loop.go](../../compose_v2/graph_loop.go) · 原文溯源 877aea13（仅文档溯源） |
| L481 | 🔴 审批挂起被放弃后，模型对「自己提过那个动作」的记录被静默抹掉（2026-07-31 实测坐实）。场景：ApprovalAsk 下 agent 提了 transfer(500… | 部分完成：阶段 0 / 1 / 4 ✅。显式 Abort 时补结果 ✅。agui 同 thread 覆盖时补结果 ✅（WithAbandoned… | 已关闭 | D21、Q21 | 已覆盖显式取消、共享替换、进程内 TTL/LRU 及已确认终态的收尾。缺少终止证据时保留仍可定位的任务和历史。详见悬空工具调用历史收尾。 |
| L482 | 🔴 引擎的「空 ID 兜底」该换成 fail-fast 已落（2026-08-07，commit 5824012 + 70f31ec）。兜底删掉、空 ID 当场拒。当时预判的两… | ✅ DONE（2026-08-07） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/graph_loop.go](../../compose_v2/graph_loop.go) · 基线缺旧引用 5824012、70f31ec · 原文溯源 877aea13（仅文档溯源） |
| L483 | 🔴 节点内 fanout（N≥2 并发分支）+ 框架自动补 ID ⟹ 除第一个外全部答不进去、永不收敛 已解决（2026-08-07）：兜底整个删掉，提问收敛成 compose… | ✅ DONE（2026-08-07） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/interrupt.go](../../compose_v2/interrupt.go) · 原文溯源 877aea13（仅文档溯源） |
| L484 | 🔴 一场会话里两件事同时挂起时，答案会投递到错的那件 已解决（2026-08-07）：给中断寻址掺了「任务代号」这一维（Checkpoint.TaskID）——新开时铸一枚，此… | ✅ DONE（2026-08-07） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/interrupt.go](../../compose_v2/interrupt.go)、[compose_v2/task_id_test.go](../../compose_v2/task_id_test.go) · 原文溯源 877aea13（仅文档溯源） |
| L485 | 🔴 sql store 违反 ErrFilterTypeMismatch 契约 已做（2026-09-04，走 ③ type bracketing）：store/filter.… | ✅ 已做 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [store/filter.go](../../store/filter.go)、[sql/store_search.go](../../sql/store_search.go)、[store/conformance/search.go](../../store/conformance/search.go) · 原文溯源 877aea13（仅文档溯源） |
| L486 | 🔴 MySQL store 表建不出来（原样 Setup 必失败） 已修（2026-09-04，data_key VARCHAR(512)→255，真 MySQL 8.0.35… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [sql/store_schema.go](../../sql/store_schema.go) · 原文溯源 877aea13（仅文档溯源） |
| L487 | 🔴 cp 的 GraphID 冲突判定有两把尺，分叉行上「载入侧放行的图正是写入侧会拒的」 已修（2026-10-20，fix/sql-graphid-one-ruler）：以… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [sql/checkpointer.go](../../sql/checkpointer.go) · 原文溯源 877aea13（仅文档溯源） |
| L488 | 🔴 CI 不跑子模块测试，真 PG / MySQL 一次都没跑过——「替身验替身」（2026-09-07 调研 9 个同类项目 + 本机成本实测）。2026-11-11 已接入… | ✅ 已接入，GitLab 首跑待确认 | 部分完成→外部 | 见关联条目 | .gitlab-ci.yml SQL Job 已接入，L19 有本地 PG/MySQL。按指定 SHA 核 GitLab 结果。L24/L253/L411。 · 现存入口 [.gitlab-ci.yml](../../.gitlab-ci.yml)、[sql/conformance_integration_test.go](../../sql/conformance_integration_test.go)、[a2a/zk](../../a2a/zk) · 基线缺旧引用 8f5e6261 · 原文溯源 8ba76d27（仅文档溯源） |
| L489 | 🔴 Batch 的失败语义三处三个答案，照 godoc 做的后端跑 conformance 必红 已修（2026-10-16 核实）：剩下的 redis 那段 godoc 已改… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [store/store.go](../../store/store.go)、[redis/store_batch.go](../../redis/store_batch.go)、[store/conformance/batch.go](../../store/conformance/batch.go) · 基线缺旧引用 5b8d7ba7、d6d06312 · 原文溯源 877aea13（仅文档溯源） |
| L490 | 🔴 conformance 有三格假绿，前面几条 bug 能活到今天直接靠它们 已修（2026-10-22，fix/store-value-normalize）：② Compo… | 🟡 部分完成（② 可先修。③ 随往返决策） | 已关闭 | — | 当前 Store conformance 中覆盖数值比较、复合结构和 struct 往返。 |
| L491 | 🟢 Dialect.BlobType() 零生产调用点，且它是「payload 恒是 JSON/TEXT 列」这个前提的唯一潜在反例（2026-09-07 审计）：grep 全… | 🟢 OPEN | 已变化（旧标签） | — | 现有 AG-UI RunStore 与 e185749 的 [SQL 后台任务](https://github.com/kirito0719/crew-go/blob/e18574950566e8b5a52f1f9ebff0f3da50028bca/sql/background_task.go) 使用 Dialect.BlobType()，零生产调用的前提消失。 · 现存入口 [sql/dialect.go](../../sql/dialect.go) · 原文溯源 877aea13（仅文档溯源） |
| L492 | 🟢 并发 audit 的隔离要求比「防脏改」更宽：进程级全局注册表会顺手救场（2026-09-07 实测记录）：并发审计的 Durability 探针在共享 worktree … | 🟢 未落到规约（2026-09-18 核验：CLAUDE.md、testing-conventions、.claude/ 都没有这一条，它只存在… | 部分/治理 | Q15 | AGENTS 已要求隔离目录红绿。进程级注册表对照仍可明确要求进程隔离。 · 原文溯源 877aea13（仅文档溯源） |
| L493 | 🟢 PG 范围 op 改走 CASE WHEN jsonb_typeof(...) 后，能不能用表达式索引（2026-09-04 落地 ③ 时留下的开放项）：真库实测 AND … | 🟢 OPEN（按需） | 量测 | Q17 | PG 表达式索引和 L500 不利 planner cost 是按需实库性能验证。 · 现存入口 [sql/dialect_postgres.go](../../sql/dialect_postgres.go) · 原文溯源 877aea13（仅文档溯源） |
| L494 | 🟡 $eq / $ne 跨后端分叉 已随 ③ 修掉（2026-09-04：直值与 $eq 走原生 JSON 相等，$ne = 存在 AND NOT 相等）。原文（2026-09… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [sql/store_search.go](../../sql/store_search.go) · 原文溯源 877aea13（仅文档溯源） |
| L495 | 🔴 filter 的字段名字符集：sql 拒绝合法 JSON 字段名 已修（2026-09-07，字段名改绑参）：Dialect 的三个 JSONField* 方法签名改成收 … | ✅ 已修（b3b098b4） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [sql/validate.go](../../sql/validate.go) · 基线缺旧引用 b3b098b4 · 原文溯源 877aea13（仅文档溯源） |
| L496 | 🔴 Put 用 []byte 绑 JSON，pgx 的 exec / simple_protocol 模式下 100% 失败 已修（2026-09-07，sql_helpers… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestCheckpointer_SaveNS_BindsPayloadAsString](../../sql/checkpointer_bind_test.go#L29) · 定义 877aea13 · 现存入口 [sql/sql_helpers.go](../../sql/sql_helpers.go)、[sql/store.go](../../sql/store.go)、[sql/checkpointer.go](../../sql/checkpointer.go) · 基线缺旧引用 4ca9a78 · 原文溯源 877aea13（仅文档溯源） |
| L497 | 🔴 Item.Value 的往返契约没定，六后端分成两派——客户端过滤这派对「非 map[string]any 的值」一格都匹配不上 已修（2026-10-22，fix/sto… | 🔴 待拍板 | 已修（旧标签） | — | store.NormalizeValue/MatchFilter、store/conformance/get_put_delete.go 钉住归一化与拒绝非法值。 · 现存入口 [store/memory.go](../../store/memory.go)、[store/filter.go](../../store/filter.go)、[store/conformance/get_put_delete.go](../../store/conformance/get_put_delete.go) · 原文溯源 0facd299（仅文档溯源） |
| L498 | 🔴 长期记忆注入在两类后端上「喂给 LLM 的东西」不一样 已修（2026-09-07，写入侧改存答复文本）：调研查了六家，没有一家在「业务可插拔的通用 KV」上做结构化消息往… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/basic_agent.go](../../agent_v2/basic_agent.go)、[sql/store_memory_crossbackend_test.go](../../sql/store_memory_crossbackend_test.go) · 原文溯源 877aea13（仅文档溯源） |
| L499 | 🟡 MicroCompactOffloadKeyAnnotation 的 godoc 教业务「store.Get(...) 取回原 message」——那句话在 4/6 后端上… | 🟡 待拍板（godoc 已改。取回语义） | 已关闭 | Q03 | LoadOffloadedToolResult 还原结构化工具消息。记录过期或不存在均返回空结果。见本批 Q03。 · 原文溯源 0facd299（仅文档溯源） |
| L500 | 🟢 PG 的 CASE 类型守卫只有「敌意 planner cost」才测得出来（2026-09-04 真库实测）：把 CASE WHEN jsonb_typeof(...) … | 🟢 OPEN | 量测 | Q17 | 验证 PG CASE 守卫在不利 planner cost 下的性能，按需与 L493 合并。 · 现存入口 [sql/dialect_postgres.go](../../sql/dialect_postgres.go) · 原文溯源 877aea13（仅文档溯源） |
| L501 | 🟢 $gt NaN 在 MySQL 命中 1 行、其余三家 0 行 已修（2026-09-07）：根因不在比较算法而在入口没拒——ValidateFilter 现在把「filt… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [store/filter.go](../../store/filter.go) · 原文溯源 877aea13（仅文档溯源） |
| L502 | 🟡 MySQL 的数值写入域比其他后端窄，两种失效都没人钉（2026-09-04 真 MySQL 8.0.35 实测）：json.Number("1e400") Put 直接硬… | 🟡 OPEN（2026-09-18 核验：仍无文档声明、无哨兵） | 已修实测 | A10 | 实测 MySQL 8.0.35 读写、越界失败及两种驱动模式的范围过滤，并对照 PostgreSQL 16.9。[后端数值域](../v2/store.md) · 现存入口 [sql/store.go](../../sql/store.go)、[store/conformance/get_put_delete.go](../../store/conformance/get_put_delete.go) · 原文溯源 877aea13（仅文档溯源） |
| L503 | 🟡 客户端过滤与 sql 的数值精度不一致——比原先记的宽（2026-09-04 六后端 74 组差分实测）：客户端过滤（in-memory / redis / example… | ✅ 已补回归 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [store/filter.go](../../store/filter.go)、[store/store.go](../../store/store.go) · 基线缺旧引用 45531676 · 原文溯源 c35ef98b（仅文档溯源） |
| L504 | 🟡 ns 段分隔符集 / # @ 有三份会漂的拷贝 已做（2026-09-01/02）。2026-09-23 更新：删除范围收窄成「自身 + 经 / 往下的后代」（#/@ 是同… | ✅ 已做 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [sql/checkpointer.go](../../sql/checkpointer.go)、[redis/checkpointer_delete.go](../../redis/checkpointer_delete.go) · 原文溯源 877aea13（仅文档溯源） |
| L505 | 🟢 同超步的并行兄弟看不见彼此「还没提交」的兑付——自填常量 ID 时一张票被兑付 N 次（2026-08-31 独立审计实测，结论是先别补机制）：答案兑付账本的可见域是三段「… | 🟢 已评估，暂不动（2026-09-18 探针复现：并行 b1、b2 各拿到同一个答案，串行对照得 ErrRunAborted） | 既定边界/非目标 | — | 按决议留档，按当前证据和明确调用需求再开启。 · 现存入口 [compose_v2/answer_consumption.go](../../compose_v2/answer_consumption.go) · 原文溯源 877aea13（仅文档溯源） |
| L506 | 🟢 RunSubAgent 的两个 fanout 维是「取一」不是「取积」——推导层会撞，但没有可达路径 已修（2026-09-23）：可达性判断不成立。下面的分析只考虑了「两… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestNestedCallNS_InstanceAndToolCallBothCount](../../agent_v2/nested_call_ns_internal_test.go#L125) · 定义 877aea13 · 现存入口 [agent_v2/run_subagent.go](../../agent_v2/run_subagent.go) · 原文溯源 877aea13（仅文档溯源） |
| L507 | 🟡 工具函数里调 SaveNodeState 会覆盖 tools 节点自己的进度 已修（2026-09-28 第二轮）：节点私有态按 tool_call 分域——WithCur… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestNodeState_ToolFunctionsGetTheirOwnScope](../../agent_v2/nested_call_scope_test.go#L471) · 定义 877aea13 · 现存入口 [compose_v2/node_state.go](../../compose_v2/node_state.go)、[compose_v2/interrupt.go](../../compose_v2/interrupt.go) · 原文溯源 877aea13（仅文档溯源） |
| L508 | 🟢 嵌套调用身份的剩余歧义：同一个名字在两次执行里做了两件不同的事 已做（2026-09-28）：下面说的「可能的方向」落地了——身份改为「位置 + 输入内容（+ 同一份输入的… | ✅ 已做 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [doc/description/three-way-comparison/subgraph-isolation.md](../../doc/description/three-way-comparison/subgraph-isolation.md) · 原文溯源 877aea13（仅文档溯源） |
| L509 | 🟡 a2a.RemoteAgent 的远端 task 句柄按「名字 + RunID」存，不分嵌套调用（2026-09-28 审计留下）：taskKey = a2a:<名字>:t… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [a2a/remote_agent.go](../../a2a/remote_agent.go) · 基线缺旧引用 248eaf75、ef34d5ce · 原文溯源 a489d8f5（仅文档溯源） |
| L510 | 🟢 顶层 agent 的钩子抛中断被拒之后，嵌套调用留下一份孤立的挂起档（2026-09-28 审计，改动前就有）：顶层 OnAgentStart 里经 RunSubAgent… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/agent_helpers.go](../../agent_v2/agent_helpers.go) · 原文溯源 a489d8f5（仅文档溯源） |
| L511 | 🔴 转交 / 路由这两条旁路信号跨中断、失败、否决的生命周期不对 已修（2026-10-08，分支 claude/handoff-route-signal-commit）：转交… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/signal.go](../../compose_v2/signal.go)、[agent_v2/side_signal.go](../../agent_v2/side_signal.go)、[agent_v2/side_signal_commit_test.go](../../agent_v2/side_signal_commit_test.go) · 基线缺旧引用 713e5b9d · 原文溯源 877aea13（仅文档溯源） |
| L512 | 🟡 路由的「资格」是环境，不是签名 已修（2026-10-08，同分支）：路由能力改成授予（agent_v2/route_grant.go，同转交那套）——RoutingAge… | ✅ | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestHandoffGrant_EveryReadIsSelfChecked](../../agent_v2/member_dispatch_accounting_test.go#L251) · 定义 877aea13、[TestOutputSchema_MustRejectRouteTool](../../agent_v2/route_grant_test.go#L241) · 定义 877aea13 · 现存入口 [agent_v2/route_grant.go](../../agent_v2/route_grant.go)、[agent_v2/route_grant_test.go](../../agent_v2/route_grant_test.go) · 原文溯源 877aea13（仅文档溯源） |
| L513 | 🔴 收件人密钥落盘晚于发给它的决定 已修（2026-10-08，同分支）：密钥改成一个任务一把——顶层新开时铸，经 ctx（遮罩，打印读不到）交给全部嵌套图沿用，每张图的档都带… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/signal.go](../../compose_v2/signal.go)、[compose_v2/signal_key_durability_test.go](../../compose_v2/signal_key_durability_test.go) · 原文溯源 877aea13（仅文档溯源） |
| L514 | 🟡 冲突的两个决定是从记录里拿回的时候，续跑必然再撞、任务过不去 已修（2026-10-09，同分支）：根因不在记录，在处置——分歧被当成「这一超步失败」：整超步不提交、靠续跑… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestHandoffBatch_FirstTransferWins](../../agent_v2/conflict_abort_test.go#L28) · 定义 877aea13、[TestRouteSignal_MultipleRouteCalls_FirstWins](../../agent_v2/route_signal_residue_test.go#L151) · 定义 877aea13 · 现存入口 [compose_v2/signal.go](../../compose_v2/signal.go)、[compose_v2/graph_loop.go](../../compose_v2/graph_loop.go)、[agent_v2/parallel_agent.go](../../agent_v2/parallel_agent.go) · 原文溯源 877aea13（仅文档溯源） |
| L515 | 🟡 OnToolEnd 把结果改成失败，那次调用做出的决定不作废 已修（2026-10-08，同分支）：tools 节点把每个调用收到的决定登记进 builder 放在 ctx… | ✅ | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestToolBatch_TimeoutRewrittenToSuccess_KeepsDecision](../../agent_v2/tool_batch_signals_internal_test.go#L84) · 定义 877aea13、[TestToolBatch_OnToolEndRewriteToFailure_VoidsTransfer](../../agent_v2/tool_batch_signals_test.go#L36) · 定义 877aea13 · 现存入口 [agent_v2/basic_agent.go](../../agent_v2/basic_agent.go)、[agent_v2/tool_batch_signals.go](../../agent_v2/tool_batch_signals.go) · 原文溯源 0facd299（仅文档溯源） |
| L516 | 🟡 skill action 把终局失败 / 软取消吞成普通工具结果 修复在分支 claude/swallow-criteria（从 dev 切出，19ed6628 + 72b… | ✅（另一分支） | 已集成（旧分支标签） | 见关联条目 | 当前 agent_v2/skill_action_tool.go 用 MustPropagate。compose_v2/errors.go 已含 GraphIDConflict，NoPending 按外部任务局部失败处理。19ed6628/72bdf653 是旧记录引用。 · 现存入口 [agent_v2/skill_action_tool.go](../../agent_v2/skill_action_tool.go)、[compose_v2/errors.go](../../compose_v2/errors.go) · 基线缺旧引用 19ed6628、72bdf653 · 原文溯源 877aea13（仅文档溯源） |
| L517 | 🟡 HandoffAgent 的持久 active 在 step 节点提交之前就写进 store（2026-10-09 整条分支轮次审计顺带发现，改动前就有）：转到哪个 age… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/handoff_agent.go](../../agent_v2/handoff_agent.go) · 原文溯源 c35ef98b（仅文档溯源） |
| L518 | 🟢 HandoffAgent「忘配 transfer 工具」的运行期软提示没有实现（2026-10-09 文档审计发现：doc/v2/handoff.md §6.2 / §13… | 已实现 | 历史已归档 | C10 关闭 | 通过 `WithExpectedHandoffTransfer` 声明装配意图，`BasicAgent` 在工具开关处按候选报告一次漏配。 · [诊断回归](../../agent_v2/handoff_diagnostic_test.go) · [现行契约](../v2/handoff.md#工具漏配诊断) · 原文溯源 877aea13（仅文档溯源） |
| L519 | 🟡 OnNodeStart 返回不从入参派生的 ctx（如 context.Background()）时，节点体丢掉的不止答案（2026-09-28 第三轮审计顺带观察、第四轮… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestHookCtx_NonDerivedCtx_NSAndAnswersKept](../../compose_v2/hook_ctx_survival_test.go#L112) · 定义 877aea13 · 现存入口 [compose_v2/phase.go](../../compose_v2/phase.go)、[compose_v2/detach.go](../../compose_v2/detach.go) · 基线缺旧引用 b6d33bab · 原文溯源 877aea13（仅文档溯源） |
| L520 | 🟢 钩子链内部不按来源采纳 ctx（2026-10-12 审计实测，改动前就有）：hook.ChainHooks / compose_v2.ChainOrchHooks 把前一… | 🟢 OPEN（文档已写明排序要求） | 已关闭 | Q22 | 已修复。内置钩子链按回调采纳 ctx，恢复本次执行环境并保留合法派生值。 · 现存入口 [hook/hooks.go](../../hook/hooks.go) · 原文溯源 877aea13（仅文档溯源） |
| L521 | ✅ 采纳钩子 ctx 的三步协议（放标记 → 调钩子 → 采纳）靠机械哨兵按源码位置查，几种形状查不出（2026-10-12 审计实测）：agent_v2/hook_ctx_a… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestHookCtx_AdoptedHooksOnlyThroughCallHook](../../agent_v2/hook_ctx_adoption_internal_test.go#L217) · 定义 877aea13、[TestHookCtx_LowLevelAdoptionOnlyInPhase](../../agent_v2/hook_ctx_adoption_internal_test.go#L285) · 定义 877aea13 · 现存入口 [compose_v2/phase.go](../../compose_v2/phase.go)、[agent_v2/hook_ctx_adoption_internal_test.go](../../agent_v2/hook_ctx_adoption_internal_test.go) · 原文溯源 877aea13（仅文档溯源） |
| L522 | 🟢 业务组合钩子在内部自己采纳内层钩子的 ctx，外层采纳会把它当成外来的（2026-10-12 审计实测，改动前就有）：组合钩子在内部也经 compose_v2.CallHo… | 🟢 OPEN | 已关闭 | Q22 | compose_v2/phase.go 以 token 父链认可嵌套的合法 ctx。内置钩子链逐跳使用同一采纳规则。 |
| L523 | 🟢 业务强制 tool_choice=required 时，软降落轮发出「有 tool_choice、没有 tools」的请求（2026-10-12 审计读码，改动前就有）：软… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestForcedRequired_DroppedWhenNoToolsBound](../../agent_v2/forced_tool_choice_test.go#L115) · 定义 78576919、[TestToolChoice_DroppedWhenNoTools](../../model/openai/tool_choice_test.go#L35) · 定义 877aea13 · 现存入口 [model/openai](../../model/openai)、[agent_v2/basic_agent.go](../../agent_v2/basic_agent.go) · 基线缺旧引用 9c9c4649、e093bbbe · 原文溯源 78576919（仅文档溯源） |
| L524 | 🟡 业务经 WithRunModelOptions 强制的 tool_choice=required 每一轮都生效（2026-10-12 调研）：模型每轮都被逼着调工具、永远不… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/basic_agent.go](../../agent_v2/basic_agent.go) · 原文溯源 877aea13（仅文档溯源） |
| L525 | 🟢 软降落轮摘掉工具会让最后一轮的 prompt cache 整段失效（2026-10-12 调研）：工具段排在消息之前，摘掉工具前缀就变了，而最后一轮通常上下文最长。MAF … | 🟢 OPEN（只剩结构化输出档。成本优化，非正确性） | 量测 | Q08 | 结构化尾轮 final_output 改工具集影响 prompt cache。按成本对照，无正确性 P1。 · 现存回归 [TestSoftLanding_AtMostOnePerTaskAcrossResume](../../agent_v2/soft_landing_test.go#L212) · 定义 78576919、[TestSoftLanding_ShrunkBudgetOnResumeStillLands](../../agent_v2/soft_landing_test.go#L283) · 定义 78576919 · 现存入口 [agent_v2/basic_agent.go](../../agent_v2/basic_agent.go) · 原文溯源 78576919（仅文档溯源） |
| L526 | ✅ 框架元工具（tool_search / activate_skill / ask_user）也算「调过工具」，消耗掉业务强制的 tool_choice=required（2… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/basic_builder.go](../../agent_v2/basic_builder.go) · 基线缺旧引用 3b8bdab4 · 原文溯源 877aea13（仅文档溯源） |
| L527 | ✅ 「只排除 tool_search」在检索不到时空转到软降落轮（2026-10-13，df350bc0 审计实测）：开了渐进披露、业务强制 required、检索不到东西时，… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/tool_search.go](../../agent_v2/tool_search.go) · 基线缺旧引用 df350bc0、ab49ed43 · 原文溯源 877aea13（仅文档溯源） |
| L528 | 🟢 钩子把 tool_search 判成失败，解锁照样生效（2026-10-13 ab49ed43 审计实测，改动前就有）：检索在工具体里就把名字记进了这一批的解锁记录（202… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/tool_search.go](../../agent_v2/tool_search.go) · 基线缺旧引用 ab49ed43 · 原文溯源 a489d8f5（仅文档溯源） |
| L529 | ✅ 会话上的揭示集跨任务保留（2026-10-13 ab49ed43 审计实测，改动前就有）：揭示集挂在 RunSession 的 KV 上，键只有 graphNS + age… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestToolSearch_RevealedSetPerTask](../../agent_v2/tool_search_task_isolation_test.go#L65) · 定义 877aea13、[TestRepeatTool_ChainPerTask](../../agent_v2/repeat_tool_task_isolation_test.go#L51) · 定义 877aea13 · 现存入口 [agent_v2/tool_search.go](../../agent_v2/tool_search.go)、[agent_v2/repeat_tool.go](../../agent_v2/repeat_tool.go)、[doc/v2/toolsearch.md](../../doc/v2/toolsearch.md) · 基线缺旧引用 ab49ed43 · 原文溯源 877aea13（仅文档溯源） |
| L530 | ✅ 会话 KV 上的任务级状态随任务数增长（2026-10-13 4352b056 审计实测，本次引入）：揭示集、本轮解锁记录、重复调用计数链按任务分之后，每个任务每条调用流在… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestTaskState_SessionKVStaysEmpty](../../agent_v2/task_state_internal_test.go#L68) · 定义 877aea13、[TestRepeatTool_ChainSurvivesResumeWithoutSession](../../agent_v2/task_state_test.go#L125) · 定义 877aea13 · 现存入口 [agent_v2/tool_search.go](../../agent_v2/tool_search.go)、[doc/v2/toolsearch.md](../../doc/v2/toolsearch.md) · 基线缺旧引用 4352b056、a7bdb630 · 原文溯源 877aea13（仅文档溯源） |
| L531 | ✅ a2a.RemoteAgent 复用 RunID 开新任务时远端 taskID 带过去（2026-10-13 4352b056 审计报 MED，核实为有意设计、不改）：远端… | ✅ 不改 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [a2a/remote_agent.go](../../a2a/remote_agent.go) · 基线缺旧引用 4352b056 · 原文溯源 877aea13（仅文档溯源） |
| L532 | 🟢 业务在工具里直接跑低阶 NewBasicAgentBuilder 图时，它的工具 trace 类型按名字查到调用方的类型表（2026-10-12 审计读码，改动前就有）：类… | 🟢 OPEN | 已修实测 | A14 | 2026-11-24 已改为构建器绑定本图分类并验证嵌套同名工具。 · [构建器](../../agent_v2/basic_builder.go)、[分类回归](../../agent_v2/framework_tool_identity_gates_test.go) · 原文溯源 877aea13（仅文档溯源） |
| L533 | ✅ 同一批 tool_call 里 adoptedCtx 逐层嵌套（2026-10-12 审计实测）：tools 节点的 OnToolStart / OnToolEnd 循环逐… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestCallHook_ExecLookupFlatAcrossAdoptions](../../compose_v2/hook_ctx_flatten_internal_test.go#L16) · 定义 877aea13、[TestCallHook_FlattenKeepsFrameworkPushesBetweenAdoptions](../../compose_v2/hook_ctx_flatten_internal_test.go#L43) · 定义 877aea13 · 现存入口 [compose_v2/phase.go](../../compose_v2/phase.go)、[agent_v2/basic_builder.go](../../agent_v2/basic_builder.go) · 原文溯源 877aea13（仅文档溯源） |
| L534 | 🟢 自研 Agent 的 Resume 没有 EnterRun 的对应物（2026-10-12 审计实测）：EnterRun 让自研实现的 Run 入口跟 9 个编排一样盖章、… | 🟢 OPEN（无仓内用户） | 完成 | C15 | EnterResume 共用位置和会话校验，保留原任务审批。低阶子图经 RunSubAgent 绑定子会话并从父图重入。 [入口回归](../../agent_v2/enter_resume_internal_test.go) · [跨层回归](../../agent_v2/custom_nested_graph_test.go) · 原文溯源 877aea13（仅文档溯源） |
| L535 | 🟢 OnToolStart 改了工具名时，结构化输出的计数与回炉标记用的是两套名字 ✅ 已修（2026-10-12）：计数挪到 tools 节点、OnToolEnd 之后按派发… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestFinalOutputName_RenamedIntoFinalOutputCounts](../../agent_v2/final_output_identity_test.go#L140) · 定义 877aea13、[TestFinalOutputName_RenamedAwayIsNotAnAttempt](../../agent_v2/final_output_identity_test.go#L160) · 定义 877aea13 · 现存入口 [agent_v2/basic_builder.go](../../agent_v2/basic_builder.go) · 原文溯源 877aea13（仅文档溯源） |
| L536 | ✅ 经 EventSink 发事件、在 OnNodeEvent 里做出的决定，仍有三条路越过发事件的那一段（2026-10-12 审计实测，6ba23ac7 之后）：(1) 业… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestOnNodeEvent_IsObservationOnly](../../compose_v2/signal_node_hook_event_test.go#L191) · 定义 877aea13、[TestEventDecision_OnNodeEventIsObservationOnly](../../agent_v2/signal_event_segment_test.go#L246) · 定义 877aea13 · 现存入口 [compose_v2/hooks.go](../../compose_v2/hooks.go) · 基线缺旧引用 6ba23ac7 · 原文溯源 877aea13（仅文档溯源） |
| L537 | 🟡 在另一个任务的执行范围里开独立任务 / 续跑别的任务：继承来的每任务状态不按任务分 已修（2026-09-29 第五轮，用户拍板「对不上就拒 + 显式 DetachTask… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestTask_BareRunWithNewSessionInNode_IsRejected](../../agent_v2/task_scope_test.go#L467) · 定义 877aea13 · 现存入口 [agent_v2/agent_helpers.go](../../agent_v2/agent_helpers.go)、[agent_v2/detach_task.go](../../agent_v2/detach_task.go)、[compose_v2/detach.go](../../compose_v2/detach.go) · 原文溯源 877aea13（仅文档溯源） |
| L538 | 🟡 节点 / 工具体 / 钩子里拿父的 session 裸调别的 agent：存档落进父图自己的槽，两个 BasicAgent 之间 GraphID 守卫拦不住 已修（2026… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestShellWithEnterRun_DelegatesToFrameworkAgent](../../agent_v2/bare_nested_run_slot_test.go#L205) · 定义 82c0802c、[TestHookInterrupt_JudgmentBasisIsEngineStampNotNS](../../agent_v2/hook_interrupt_scope_test.go#L219) · 定义 877aea13 · 现存入口 [agent_v2/basic_builder.go](../../agent_v2/basic_builder.go)、[agent_v2/bare_nested_run_slot_test.go](../../agent_v2/bare_nested_run_slot_test.go)、[compose_v2/nested_run_own_slot_test.go](../../compose_v2/nested_run_own_slot_test.go) · 原文溯源 82c0802c（仅文档溯源） |
| L539 | 🟡 经 EnterRun 进入的自研壳，自己的阶段里裸调同 ns 的 agent 会接着跑被透传那个 agent 的挂起档 已修（2026-10-29，靠图身份。两个都没起名字… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/agent_helpers.go](../../agent_v2/agent_helpers.go)、[agent_v2/session.go](../../agent_v2/session.go)、[doc/description/three-way-comparison/subgraph-isolation.md](../../doc/description/three-way-comparison/subgraph-isolation.md) · 基线缺旧引用 db438a2b、b9ff8da2 · 原文溯源 82c0802c（仅文档溯源） |
| L540 | 🟢 GraphAgent 的名字不进图身份：包着结构相同、没设名字的图的两个 GraphAgent，壳里裸调时一个接着跑另一个的挂起档（2026-10-29 0e7a75bc … | 🟢 OPEN | 已验 | A11 | GraphAgent 的稳定名称参与恢复身份，结构相同的不同命名图不能接管对方的挂起任务。仅业务逻辑变化时显式设置存档版本。[恢复身份](../v2/checkpoint.md#43-graphid-防串台) · 现存入口 [agent_v2/graph_agent.go](../../agent_v2/graph_agent.go) · 基线缺旧引用 0e7a75bc · 原文溯源 82c0802c（仅文档溯源） |
| L541 | ✅ isFrameworkTool 按名字判：业务工具叫 plan / respond 时绕过审批、不进工具账（2026-09-28 第四轮审计实测，改动前就有）：名单里有 L… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/approval.go](../../agent_v2/approval.go)、[agent_v2/framework_tool.go](../../agent_v2/framework_tool.go) · 原文溯源 877aea13（仅文档溯源） |
| L542 | 🟢 中间件在 next 之后挂起时，被它包住的普通工具续跑时重放 ✅ 已修（2026-10-26）：工具账只在整个 tool_call 完成时记，「结果确认」中间件（next … | ✅ FIXED | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/tool_endpoint_record.go](../../agent_v2/tool_endpoint_record.go) · 原文溯源 02ad1f7d（仅文档溯源） |
| L543 | 🟢 自写 toolsFn（公开 builder）拿不到「工具体按工具名分域」 随固定调用内容消失（2026-10-14）：续跑时 OnToolStart 的改名不再生效——一批… | ✅ 已解决 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestBasicAgentBuilder_CustomToolsFn_GetsFixedContent](../../agent_v2/tool_call_content_test.go#L74) · 定义 877aea13 · 现存入口 [agent_v2/basic_agent.go](../../agent_v2/basic_agent.go) · 原文溯源 877aea13（仅文档溯源） |
| L544 | 🟢 WithRerunnable 只有父节点直接发起的那一层点名才算数。AgentAsTool 没有地方点名（2026-09-28 第四轮审计实测，设计取舍）：外层调用是普通记… | 🟢 设计取舍 | 既定边界/非目标 | A13 | 按决议留档，按当前证据和明确调用需求再开启。 · 现存入口 [agent_v2/options.go](../../agent_v2/options.go) · 原文溯源 877aea13（仅文档溯源） |
| L545 | 🔴 节点里直接跑的嵌套图跑完之后节点又失败：续跑时旧答案兑付给重跑出来的新内容 已修（2026-10-23，fix/p1-batch）：按「根治方向」做——嵌套图每跑完一次，在… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestRunWithRetry_NestedGraphRegenerated_OldApprovalNotAppliedToNewContent](../../compose_v2/retry_ask_slot_test.go#L452) · 定义 877aea13 · 现存入口 [compose_v2/graph_loop.go](../../compose_v2/graph_loop.go)、[compose_v2/nested_regen_test.go](../../compose_v2/nested_regen_test.go) · 原文溯源 c194ade2（仅文档溯源） |
| L546 | 🟢 脱离来源「仍在执行」按执行实例判，跨执行留着的 ctx 会被放过 已修（2026-10-15，改按任务判）：compose_v2.DetachedFrom 的一项算仍在执行… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestDetach_RawRunWithRunningTaskSID_InnerCallStillRejected](../../agent_v2/detach_origin_test.go#L675) · 定义 877aea13、[TestDetach_StoredCtxFromEarlierExecution_DuringResume_Rejected](../../agent_v2/detach_origin_test.go#L309) · 定义 877aea13 · 现存入口 [compose_v2/detach.go](../../compose_v2/detach.go)、[agent_v2/detach_origin_test.go](../../agent_v2/detach_origin_test.go)、[compose_v2/detach_internal_test.go](../../compose_v2/detach_internal_test.go) · 原文溯源 877aea13（仅文档溯源） |
| L547 | 🟢 脱离来源按任务判之后剩下的两处盲区：任务在图外的那一段、外来的 ctx（2026-10-15 修上一条时探针实测，改动前就有）：(1) 引擎看不到任务在图外那一段的存活。反… | 🟢 OPEN | 已验 | A11 | 脱离当前任务仍要核对活跃任务和会话，来自完全独立上下文的调用按其显式会话、存档和租约判定。[脱离回归](../../agent_v2/detach_origin_test.go) · 现存入口 [compose_v2/detach.go](../../compose_v2/detach.go) · 原文溯源 877aea13（仅文档溯源） |
| L548 | 🟢 交接那一格里读不到的可重做记录随否决轮数增长（2026-10-15 补审计实测，ae55ed75 引入）：交接那一格（HandOver 封的那一格）的可重做记录改用 :hr… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/serialization.go](../../compose_v2/serialization.go)、[agent_v2/run_subagent.go](../../agent_v2/run_subagent.go) · 基线缺旧引用 ae55ed75 · 原文溯源 c35ef98b（仅文档溯源） |
| L549 | 🟡 RunWithRetry 只退回嵌套调用计数、不退回提问计数 已修（2026-10-15，分支 fix/retry-ask-slot）：探针实测比原文写的更糟——不只是重问… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/retry.go](../../compose_v2/retry.go)、[compose_v2/answer_consumption.go](../../compose_v2/answer_consumption.go)、[compose_v2/retry_ask_slot_test.go](../../compose_v2/retry_ask_slot_test.go) · 基线缺旧引用 d13b0509 · 原文溯源 877aea13（仅文档溯源） |
| L550 | 🟡 「答案用 SaveStepResult 记住、重来时读回不再问」会让后面的提问挪到被跳过那一问的 ID 上 已修（2026-10-15，分支 fix/skip-record… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestAsk_SkippedDoneItems_EachItemKeepsItsQuestion](../../compose_v2/remembered_ask_test.go#L145) · 定义 877aea13 · 现存入口 [compose_v2/interrupt.go](../../compose_v2/interrupt.go)、[compose_v2/remembered_ask_test.go](../../compose_v2/remembered_ask_test.go)、[example/harness/node_state_demo](../../example/harness/node_state_demo) · 原文溯源 877aea13（仅文档溯源） |
| L551 | 🟡 a2a RemoteAgent 的 human gate：远端任务以 Failed 结束之后再跑，人的回答被当成新远端任务的请求发出去 已修（2026-10-15，分支 f… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [a2a/remote_agent.go](../../a2a/remote_agent.go)、[a2a/gate_task_binding_test.go](../../a2a/gate_task_binding_test.go) · 原文溯源 877aea13（仅文档溯源） |
| L552 | 🟡 a2a human gate：远端已经收下答复并做完、只是响应在路上丢了，之后每次重试 / 续跑都去续一个已结束的任务 已修（2026-10-28）：续一个远端任务之前先 … | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestHumanGate_LostResponse_AppendAfterAskYieldsOnlyThisRound](../../a2a/reconcile_delta_test.go#L300) · 定义 82c0802c · 现存入口 [a2a/remote_agent.go](../../a2a/remote_agent.go)、[a2a/gate_lost_response_test.go](../../a2a/gate_lost_response_test.go)、[a2a/gate_task_binding_test.go](../../a2a/gate_task_binding_test.go) · 基线缺旧引用 26f6d6b4 · 原文溯源 82c0802c（仅文档溯源） |
| L553 | A2A 对账按真实 HTTP 401/403 识别 GetTask 拒绝。REST 随 a2a-go v2.7.0 修复，JSON-RPC 默认传输已接入。首次答复可发，已尝试… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [doc/v2/a2a.md](../../doc/v2/a2a.md)、[a2a/reconcile_jsonrpc_status_test.go](../../a2a/reconcile_jsonrpc_status_test.go) · 原文溯源 615c4d1b（仅文档溯源） |
| L554 | A2A human gate 在终局错误后带回旧任务引用。引擎钩子中收到无法承接的远端提问时，已尽力取消远端任务。终局后新请求携带 referenceTaskIds 的协议增强… | 🟢 OPEN（协议增强） | 完成 | C14 | 任务失败、被拒绝或取消后，重发原请求时沿用旧线程并在 referenceTaskIds 引用旧任务。回归验证首次请求、重挂、同会话重发及宿主存档恢复。 [重发契约](../../doc/v2/a2a.md#远端终局后的原请求重发) · [跨层回归](../../a2a/gate_task_reference_test.go) · 原文溯源 552685b0（仅文档溯源） |
| L555 | 🟡 approve_always 规则不分 agent 已修（2026-10-20，分支 fix/approval-rule-owner）：范围仍是一个任务，规则的键带上答应它… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/approval.go](../../agent_v2/approval.go) · 基线缺旧引用 926303e、5c77ffb0 · 原文溯源 877aea13（仅文档溯源） |
| L556 | 🟢 approve_always 规则集按 RunID 各存一份、永不回收（2026-09-29 第五轮审计实测）：按推荐写法（一个 session 对象 + 每任务 Next… | 🟢 OPEN | 已修 | D11 | 确认根任务结算或放弃后删除对应 RunID 的审批状态。挂起与在途执行保留规则。 · 现存入口 [agent_v2/approval.go](../../agent_v2/approval.go) · 原文溯源 877aea13（仅文档溯源） |
| L557 | 🟢 调用方现拼输入、被调方中断过时，续跑完成后被调方的输入在历史里记两份 已修（2026-09-30 第六轮）：暂停时结算过的输入按调用身份记进父节点这次执行的步骤记录（age… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestHistory_AgentAsToolInNodeBody_PauseThenDone_InputOnce](../../agent_v2/handover_phase_test.go#L560) · 定义 877aea13、[TestHistory_CalleeAsksTwice_FreshInput_InputOnce](../../agent_v2/handover_phase_test.go#L592) · 定义 877aea13 · 现存入口 [agent_v2/run_subagent.go](../../agent_v2/run_subagent.go) · 原文溯源 877aea13（仅文档溯源） |
| L558 | 🟢 编排成员经 runMember 拿到的输入不拷贝 已修（2026-10-23）：成员、内部决策 agent、转交候选拿到的都是 cloneCalleeInput 的拷贝。各… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/member_dispatch.go](../../agent_v2/member_dispatch.go) · 原文溯源 c194ade2（仅文档溯源） |
| L559 | 🟢 a2a 发送数据块时认不出接口里的 typed nil（2026-09-29 第五轮审计顺带观察，独立加固点）：a2a/convert.go 的守卫 cb.Data.Dat… | ✅ 已修 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [a2a/convert.go](../../a2a/convert.go) · 原文溯源 c35ef98b（仅文档溯源） |
| L560 | 🟡 a2a.RemoteAgent 在节点里拿到 nil session 时，远端 task 句柄续跑时丢 已修（2026-10-16 核实）：human gate 模式下等人… | ✅ 已修 | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestHumanGate_ResumeWithoutSession_Converges](../../a2a/gate_task_binding_test.go#L517) · 定义 877aea13、[TestHumanGate_ResumeFromFreshInstances_Converges](../../a2a/gate_task_binding_test.go#L536) · 定义 877aea13 · 现存入口 [a2a/remote_agent.go](../../a2a/remote_agent.go) · 基线缺旧引用 a5d51612、248eaf75 · 原文溯源 877aea13（仅文档溯源） |
| L561 | 🟢 被调方的 OnAgentStart 与 OnAgentEnd 同在一个相位（2026-09-30 第六轮审计）：嵌套调用把被调方在自己图外跑的那一段整体交给一个交接相位（c… | 🟢 OPEN | 已决 | Q16 | 保留编排钩子相位，重放身份由既有调用键及相位规则确定。见本批 Q16。 · 原文溯源 877aea13（仅文档溯源） |
| L562 | 🟢 AddSubgraphNode 的子图、编排成员的主图，入口否决推不动真正的上游（2026-09-30 第六轮审计实测，改动前就有）：宿主只是导入 / 转交输入，真正产出它… | 🟢 OPEN | 已验 | A13 | 子图和编排成员入口重审时，已经提交的不可重做操作只执行一次。[子图](../../compose_v2/entry_nonrerunnable_retry_test.go) · [成员](../../agent_v2/member_nonrerunnable_retry_test.go) · 现存入口 [compose_v2/out_edges.go](../../compose_v2/out_edges.go) · 原文溯源 877aea13（仅文档溯源） |
| L563 | 🟢 RunWithRetry 包住嵌套运行时，入口否决不在重试之间推进（2026-09-30 第六轮审计）：判官按 Rerunnable 记下的判断依据（经 RunSubAge… | 🟢 OPEN | 已验 | A13 | RunWithRetry 重试、取消和恢复路径核对了生产调用次数、条件判定次数及保留的存档。[入口重试](../../compose_v2/entry_nonrerunnable_retry_test.go) · 现存入口 [compose_v2/retry.go](../../compose_v2/retry.go) · 原文溯源 877aea13（仅文档溯源） |
| L564 | 🟢 业务直接跑的顶层 compose 图，图级钩子相位不在任何任务里（2026-09-30 第六轮审计实测，改动前就有）：OnGraphStart 里 ag.Run(ctx, … | 🟢 OPEN | 既定边界 | A11 | 裸图的启动钩子注入 sid 后仍保持原相位；从嵌套图启动钩子继续调成员时保留任务范围。[裸图相位](../../compose_v2/phase_test.go) · [嵌套钩子](../../agent_v2/nested_graph_hook_scope_test.go) · 现存入口 [compose_v2/graph_loop.go](../../compose_v2/graph_loop.go) · 原文溯源 877aea13（仅文档溯源） |
| L565 | 🟢 嵌套调用撞槽被拒之后，父层留下一份永远续不上的档（2026-09-28 第三轮审计，植入碰撞模拟）：撞槽改为拒绝、不可重试、不清档之后，父层以失败收尾、档照样可续——但每次… | 🟢 已评估，暂不动 | 既定边界/非目标 | — | 按决议留档，按当前证据和明确调用需求再开启。 · 现存入口 [compose_v2/input_digest.go](../../compose_v2/input_digest.go) · 原文溯源 877aea13（仅文档溯源） |
| L566 | 🟡 业务自设会话级 sid 时，新任务会静默继承上个任务的执行状态——BasicAgent / GraphAgent 已修（2026-07-31，判据「顶层 Run 恒不当续跑… | 🟡 部分完成（②③ 未做） | 已验 | A11 | 以同一 RunID 新开时会保护已有的可续任务，包括根槽为空而其他 namespace 有档的情况。NextTask 为独立任务分配身份。[新任务回归](../../agent_v2/fresh_run_checkpoint_test.go) · 现存入口 [compose_v2/checkpointer.go](../../compose_v2/checkpointer.go)、[doc/description/three-way-comparison/interrupt-resume.md](../../doc/description/three-way-comparison/interrupt-resume.md)、[compose_v2/recover_or_start_test.go](../../compose_v2/recover_or_start_test.go) · 原文溯源 877aea13（仅文档溯源） |
| L567 | 🔴 MicroCompact 的「已 offload 就跳过」短路是死代码，offload 每轮重复 store.Put（O(n²)） 已解决（2026-07-31）：加了一张… | 已解决 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/microcompact.go](../../agent_v2/microcompact.go) · 原文溯源 877aea13（仅文档溯源） |
| L568 | fallback 流式首片段前切换 | 已完成 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [doc/v2/model-fallback.md](../../doc/v2/model-fallback.md) · 原文溯源 c2bb512f（仅文档溯源） |
| L569 | fallback 观测 metric 已全部实现：候选切换记 crew.fallback.failovers{crew.failover.reason, crew.failov… | ✅ 已实现（observability 这一侧没有端到端测试） | 已验 | A08 | 实际触发候选切换，核对节点 span 和 failover 指标。[端到端回归](../../observability/fallback_fanout_e2e_test.go) · 现存入口 [doc/v2/model-fallback.md](../../doc/v2/model-fallback.md)、[observability/orch_hooks.go](../../observability/orch_hooks.go)、[fallback/event.go](../../fallback/event.go) · 原文溯源 0ccf7c8e（仅文档溯源） |
| L570 | thinking 多轮 reasoning round-trip 补 3+ 轮 + 中途关 thinking 真机测试（当前仅 2 轮+全程开） | OPEN（测试缺口。2026-09-18 核验仍只有 2 轮、全程开） | 外部验收 | A07 | Claude ≥3 轮 thinking 和中途关闭的真机对照。并 L299。 · 现存入口 [doc/v2/model-adaptation.md](../../doc/v2/model-adaptation.md) · 原文溯源 877aea13（仅文档溯源） |
| L571 | GraphAgent 手搓图里多前驱节点是 any-of 触发：前驱深度不等时 join 节点跑两次、首跑只见部分数据、err == nil（探针实测 order=B,A,B2… | OPEN（按需） | 完成 | C16 | AddJoinEdge 等固定前驱提交，WithDeferredNodes 等本图普通工作排空。普通 AddEdge 的两次触发有同图对照。SQLite 验子图的等待与恢复。 [引擎回归](../../compose_v2/schedule_test.go) · [跨层回归](../../sql/graph_schedule_test.go) · 原文溯源 877aea13（仅文档溯源） |
| L572 | 图级 fan-out 时返回给 caller 的 error 只带第一个分支的 query 已解决（2026-07-27，4bf9568 + 后续补全）：多个分支同时中断时返 … | 已解决（回归见 fanout_multi_interrupt_test.go + fanout_interrupt_priority_test.… | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/graph_loop.go](../../compose_v2/graph_loop.go) · 基线缺旧引用 4bf9568 · 原文溯源 877aea13（仅文档溯源） |
| L573 | 会话历史层的写入所有权没定对 已重新设计并落地（bf91892，2026-07-29）：「删掉自造的编排树遍历，配置改在运行入口声明」正面回答了「为什么会有多个写入者」。sta… | ✅ 已重新设计并落地（bf91892） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/history.go](../../agent_v2/history.go)、[doc/issue/issue-98-conversation-history.md](../../doc/issue/issue-98-conversation-history.md) · 基线缺旧引用 bf91892 · 原文溯源 877aea13（仅文档溯源） |
| L574 | cp 是「状态快照 + N 个平行辅助字段」，字段间约束靠人记 frontier 那两对已消除（2026-07-29，963997d，SchemaVer 9→10）：Curre… | 部分解决（frontier 两对已内联 963997d。0705e179 在 Restore 之前加了「挂起非空但 frontier 空 → 拒… | 部分开放 | Q12 | 963997d/0705e179 收敛 frontier 双字段和矛盾。其余 checkpoint 跨字段结构竞争按复现再做。 · 现存入口 [compose_v2/checkpointer.go](../../compose_v2/checkpointer.go) · 基线缺旧引用 963997d、0705e179 · 原文溯源 877aea13（仅文档溯源） |
| L575 | Graph.ID() 有 name 就不看拓扑，ErrGraphIDConflict 防不住它要防的场景。第一行 if g.name != "" { return g.name… | OPEN（BasicAgent 缺身份、低阶 builder 撞名。PlanAgent 已修） | 已验 | A11 | 图名、结构和显式业务版本共同构成恢复身份；Graph.ID 用于展示。[恢复身份](../v2/checkpoint.md#43-graphid-防串台) · 现存入口 [compose_v2/graph.go](../../compose_v2/graph.go)、[agent_v2/config.go](../../agent_v2/config.go)、[agent_v2/plan_agent.go](../../agent_v2/plan_agent.go) · 基线缺旧引用 13bda102、e649c9c · 原文溯源 877aea13（仅文档溯源） |
| L576 | 🔴 编排随机挑租户的历史配置——跨租户落盘 已解决（2026-07-28，fc02cbc + cd603e1）：startHistoryForOrchestration 原来取… | 已解决（回归 history_tenant_conflict_test.go 3 条 + 2 处 sanity-revert 实跑） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/history_slot.go](../../agent_v2/history_slot.go) · 基线缺旧引用 fc02cbc、cd603e1 · 原文溯源 877aea13（仅文档溯源） |
| L577 | 🔴 7 个编排的 Resume 入口不建历史写入器 已解决（2026-07-28，cd603e1）：7 个生产调用点原来全落在 Run 的行号区间内，BasicAgent 却 … | 已解决（回归 history_resume_symmetry_test.go，sanity-revert 实跑 3 条→1 条） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 基线缺旧引用 cd603e1 · 原文溯源 877aea13（仅文档溯源） |
| L578 | HITL 会话跨多次调用，而 ownsHistory / 范围回执 / 全局登记表都只作用于一次调用 已解决（2026-07-30）。⚠️ 我先前给的「不修」理由是断言不是实测… | 已解决（回归 history_graphagent_scope_test.go 3 条含对照面。3 轮 sanity-revert 各 1 红，… | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestHistory_ExecutorReusesMessageObject_AllRoundsRecorded](../../agent_v2/history_fanout_input_test.go#L183) · 定义 877aea13 · 现存入口 [agent_v2/graph_agent.go](../../agent_v2/graph_agent.go) · 原文溯源 877aea13（仅文档溯源） |
| L579 | NodeFunc 里现构造子任务消息的业务，历史会随 Resume 次数增长（2026-07-30 审计附带实测）。去重按消息身份（Message.ID 构造期铸），而 Res… | OPEN（待补。措辞见左） | 已关闭 | Q13 | 调用身份上已处理反复挂起和现拼输入。本轮补上首次历史写入失败后按原快照恢复的回归。 · 现存入口 [doc/v2/usage-guide.md](../../doc/v2/usage-guide.md) · 原文溯源 877aea13（仅文档溯源） |
| L580 | GraphAgent 没接历史层的任何钩子 已解决（2026-07-29 首版 8aa695c+e3a3837。2026-07-30 审计后改法 aa9226b）：Run/Re… | 已解决 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/graph_agent.go](../../agent_v2/graph_agent.go) · 基线缺旧引用 8aa695c、e3a3837 · 原文溯源 877aea13（仅文档溯源） |
| L581 | tools 节点 fanout + AgentAsTool Resume 整段重记 已修（95fae06，条目写完 2 天后）：「补节点私有中断态原语——已跑成功的 tool_… | ✅ 已修（95fae06。2026-09-18 探针：Resume 后子 agent 的问与答各恰好一份） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/basic_builder.go](../../agent_v2/basic_builder.go) · 基线缺旧引用 95fae06、e649c9c · 原文溯源 877aea13（仅文档溯源） |
| L582 | 业务外壳 agent 改写输入后委派给框架 agent 时，用户原话在整条历史里零落点（本轮判据的已知取舍，不是 bug）。producedHistoryHere 是范围判据：… | 取舍，不改。后果已写进 producedHistoryHere godoc（2026-10-23） | 既定边界/非目标 | — | 外壳 agent 自行改写输入再委派时，只有业务层掌握原始 user 意图。文档已经记载，不将框架盲目回填算当前缺陷。 · 现存入口 [agent_v2/history_slot.go](../../agent_v2/history_slot.go)、[doc/issue/issue-99-state-architecture.md](../../doc/issue/issue-99-state-architecture.md) · 原文溯源 c194ade2（仅文档溯源） |
| L583 | 边界补记缺「这值不值得记」的过滤 误报，已实测排除（2026-07-29）：我拿别家的机制反推我们的风险，没验就记进了 backlog。实测 Handoff 转交后历史是 [u… | 已排除（2026-07-29 实测） | 已证伪 | — | 按当前域去重及准入。旧「缺过滤即 bug」假设已证伪。 · 现存入口 [agent_v2/history_slot.go](../../agent_v2/history_slot.go) · 原文溯源 877aea13（仅文档溯源） |
| L584 | 🔴 同轮已跑成功的 tool_call 在 Resume 时被重执行——副作用双跑 已解决（2026-07-30）：补引擎层原语 compose_v2 节点私有中断态（node… | ✅ 已解决（2026-07-30，compose_v2/node_state.go，95fae06f） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/basic_builder.go](../../agent_v2/basic_builder.go)、[compose_v2/node_state.go](../../compose_v2/node_state.go) · 基线缺旧引用 973490a、95fae06f · 原文溯源 877aea13（仅文档溯源） |
| L585 | ⚠️ 2026-08-26 核验：结论反了，而且反的方向是「低估」。原文说「两档最终都不可 agent-level Resume（Failed 也返 ErrNoPendingC… | OPEN（LOW。两轮审计交叉确认，另录两条留档观察：观测面每步 +1 节点对 [plan, plan_build_input, w, plan… | 观察 | A11、Q16 | 旧同 PlanName 换 worker 的 build cond 终局与 worker fail 不对称。先以当前图再证可达。 · 现存入口 [agent_v2/plan_builder.go](../../agent_v2/plan_builder.go) · 原文溯源 877aea13（仅文档溯源） |
| L586 | 静态 fan-out 多分支同时失败时，报哪个错跨次不稳定。frontierResult.FirstErr 按 frontier 索引序取第一个，SendFrom 派生的成员是… | ✅ 已修（c52243f8：出边按声明序。2026-09-18 探针 200/200 报同一个错，两条 cond 分别配 RerunFrom /… | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [doc/description/three-way-comparison/error-handling.md](../../doc/description/three-way-comparison/error-handling.md)、[compose_v2/graph_loop.go](../../compose_v2/graph_loop.go) · 基线缺旧引用 c52243f8 · 原文溯源 877aea13（仅文档溯源） |
| L587 | span status 的错误信息未截断也未脱敏：OTel 重写后 finish 写 status 与 exception 事件前都先脱敏、截到 1024 字符 | ✅ 已解决（OTel 重写） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [observability/handle.go](../../observability/handle.go) · 原文溯源 0ccf7c8e（仅文档溯源） |
| L588 | IsControlFlowSignal 对「非 caller ctx 的 ctx 错」误判——它的 ctx 分支前提是"caller 的 ctx 已死，重试立即再失败"，但错误… | ✅ 已修（2026-10-23：IsRetryable 不再调 IsControlFlowSignal，只按错误本身认中断 / ErrCheck… | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/retry.go](../../compose_v2/retry.go)、[fallback/policy.go](../../fallback/policy.go)、[compose_v2/graph_loop.go](../../compose_v2/graph_loop.go) · 基线缺旧引用 44b6ccb4 · 原文溯源 c194ade2（仅文档溯源） |
| L589 | 会话历史的归属标的是 Agent.Name()，框架不校验唯一 已解决（2026-07-27，29765ab+9c57f1d+f709483）：归属改用编排注册位置（AddBr… | 已解决（回归见 history_slot_test.go 7 条） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/history_slot.go](../../agent_v2/history_slot.go) · 基线缺旧引用 29765ab、9c57f1d · 原文溯源 877aea13（仅文档溯源） |
| L590 | RemoteAgent 作编排步骤时对历史零贡献 已解决（2026-07-27，8c5d0cb）：写入器上移到编排层 + 边界补记。根因比原记录深——不只是「RemoteAge… | 已解决（回归见 history_external_test.go 两条：补记生效 / 不与 BasicAgent 重复） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/history_slot.go](../../agent_v2/history_slot.go) · 基线缺旧引用 8c5d0cb · 原文溯源 877aea13（仅文档溯源） |
| L591 | 全仓 55 个 .go 文件未过 gofmt 已解决（2026-07-27）：56 文件已格式化。剩 2 个 sql 测试文件未做——它们注释里有 SQL 空串字面量，本环境走… | 已解决（剩 2 文件另行处理） | 归档 | — | 格式化治理的旧结果，两文件字符读取观察不作为 P 任务，按当前实际 gofmt 结果处理。 · 原文溯源 877aea13（仅文档溯源） |
| L592 | ParallelAgent 分支共享同一 ConvID 时，并发分支各记一份原始 input 已解决（2026-07-27）：立项时记的「需拍板：要不要给 Message 加消… | 已解决（回归见 history_concurrent_input_test.go。sanity-revert 实跑 3/3 精确 FAIL。第一… | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/history.go](../../agent_v2/history.go) · 原文溯源 877aea13（仅文档溯源） |
| L593 | 截断可能切掉 Reflect/Plan 的派生输入，留下半截语境。这两处的派生输入承载着不可重算的内容（评审反馈来自 reflector、任务描述来自 planner，两者都被… | OPEN（2026-07-23 数据流审计实测定位。派生输入分档本身已落地，这是它的剩余边界） | 已关闭 | Q07 | 真实 Reflect 与 Plan 及三种翻页视图已覆盖输入和后继产出的配对。见本批 Q07。 · 原文溯源 877aea13（仅文档溯源） |
| L594 | ⚠️ 2026-08-26 核验：描述不准且实质已修。① 维度列表不全——实际 8 维，漏了 TaskID（3a6adbe 加，晚于本条）和 ToolCallID（与 Tool… | ✅ 实质已覆盖（interrupt_site_dims_test.go 11 个子测试 PASS。ctx 层只验了 2 维、没有两两组合，边际价… | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [compose_v2/interrupt_site_dims_test.go](../../compose_v2/interrupt_site_dims_test.go)、[agent_v2/tool_call_idx_test.go](../../agent_v2/tool_call_idx_test.go)、[agent_v2/issue81_toolsfn_fanout_test.go](../../agent_v2/issue81_toolsfn_fanout_test.go) · 基线缺旧引用 3a6adbe、f7a8279 · 原文溯源 877aea13（仅文档溯源） |
| L595 | 🟡 return-direct 同批工具的产出无人可见 架构定位完成（2026-08-29 实测），是 events 容器那条的投影：不开历史层时视图从 events 重建、t… | ✅ 已定位 | 重复 | Q13 | return-direct 专门症状并 L448。当轮提交后 SSE 工具结果见 L11/P1-A。 · 现存回归 [TestHandoffBatchVisibility_HistoryCarriesSiblingToolResults](../../agent_v2/handoff_batch_visibility_test.go#L28) · 定义 877aea13 · 原文溯源 877aea13（仅文档溯源） |
| L596 | 🟢 IsRetryable 这个「保守默认」偏宽 两半已分别结案（2026-08-27）。 框架自抛的那半：已修——改成 compose_v2.NonRetryable 接口，… | ✅ 已结案（NonRetryable 接口 43ef4489 + TestBusinessErrors_StillRetried） | 完成（当前回归） | — | 原行已关闭，当前树仍有对应回归入口。 · 现存回归 [TestBusinessErrors_StillRetried](../../compose_v2/max_iterations_retry_test.go#L62) · 定义 877aea13 · 现存入口 [compose_v2/retry.go](../../compose_v2/retry.go)、[fallback/fallback.go](../../fallback/fallback.go) · 基线缺旧引用 43ef4489 · 原文溯源 877aea13（仅文档溯源） |
| L597 | 🟢 5 处存量注释 drift（失效符号引用）（2026-08-21 commentaudit 扫出，非本次引入）。agent_v2/session.go:44 引用 List… | ✅ 已处置 | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/session.go](../../agent_v2/session.go)、[compose_v2/errors.go](../../compose_v2/errors.go)、[compose_v2/node_state.go](../../compose_v2/node_state.go) · 原文溯源 877aea13（仅文档溯源） |
| L598 | 🟡 工具解锁记录靠消息 annotation 承载，会被「只留末尾 N 条」切掉 已解决（2026-08-21 当天）：外部调研指出这个形态只有「历史重扫」这半，而同类机制真正… | ✅ DONE（2026-08-21） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 现存入口 [agent_v2/tool_search.go](../../agent_v2/tool_search.go)、[agent_v2/basic_builder.go](../../agent_v2/basic_builder.go) · 原文溯源 877aea13（仅文档溯源） |
| L599 | 🟢 tool_search 的「同批」那半仍依赖函数体重跑（2026-08-21 实测，位 6 的收尾）。已解锁集现在有两条路：channel state（权威，随 cp 走）… | OPEN（2026-08-21 立） | 完成 | Q26 | 按调用位置持久化检索回执和候选。同批 Resume 重放检索，并按当前目录、额度和钩子裁决提交。 [跨层回归](../../agent_v2/tool_memo_framework_test.go) |
| L600 | 🟢 抄机制没抄前提：同一段「扫历史重建状态」在别处安全、在我们这儿是两条漏洞（2026-08-21 实证，方法级教训）。 外部调研给的方向是「权威副本进存档 + 历史重扫做幂等… | ✅ DONE（2026-08-21，教训已记） | 历史已归档 | — | 保留原处置。后附当前可定位入口。 · 原文溯源 877aea13（仅文档溯源） |

### 文档、测试、审计历程和附录 · 90 条

| 原行 | 条目 | 原标签 | 核验状态 | 去向 | 核对依据 |
| --- | --- | --- | --- | --- | --- |
| L602 | > 已在 issues.md 跟踪的 OPEN（不重复）：ISSUE-73（文档审计待续）/ 90（plan_chat_web 生产化 YAGNI）/ 91（AgentFunc… | 后附历史清单 | 转引 | — | ISSUE-73 文档持续工作。ISSUE-90/91/92 用现有 issue 和提交验，不从旧快照打开。 · 现存入口 [doc/issue/issues.md](../../doc/issue/issues.md) · 原文溯源 19b2abc2（仅文档溯源） |
| L604 | > 2026-07-13 移出本表（定为非目标，不再列，防扫 backlog 复活）：结构化输出 P2/P3（strict response_format / ModeAuto… | 后附历史清单 | 非目标 | — | 结构化输出 P2/P3 从当前计划移除。按现有 API 策略。 · 现存入口 [doc/v2/structured-output.md](../../doc/v2/structured-output.md) · 原文溯源 877aea13（仅文档溯源） |
| L612 | doc/quickstart.md | ✅ 已完成: 5 分钟上手（先跑 example → 最小 Agent → 加工具 → 多轮），代码 go build 验证可编译，下一步指向 … | 完成 | — | 现有文档或可运行示例作为同名交付。 · 现存入口 [doc/quickstart.md](../../doc/quickstart.md) · 原文溯源 877aea13（仅文档溯源） |
| L613 | doc/sdk-guide.md | ✅ 已完成: 定位为代码示例索引（不重复 orchestration-patterns 内容）——9 编排 / 工具 / 横切能力 → 可跑 e… | 完成 | — | 现有文档或可运行示例作为同名交付。 · 现存入口 [doc/sdk-guide.md](../../doc/sdk-guide.md) · 原文溯源 877aea13（仅文档溯源） |
| L623 | Store | ✅ 已完成: example/store/v2_store_demo/ (通用入门 2 Run 闭环, Run 1 commitFinal Pu… | 完成 | — | 现有文档或可运行示例作为同名交付。 · 现存入口 [example/store/v2_store_demo](../../example/store/v2_store_demo)、[example/store/store_concurrent_smoke](../../example/store/store_concurrent_smoke) · 原文溯源 877aea13（仅文档溯源） |
| L624 | Skill | ✅ 已完成: example/graph/v2_skill_demo/ (P1 baseline + P2.A/D/E/C+B 4 scenar… | 完成 | — | 现有文档或可运行示例作为同名交付。 · 现存入口 [example/graph/v2_skill_demo](../../example/graph/v2_skill_demo) · 原文溯源 877aea13（仅文档溯源） |
| L625 | GraphAgent (channel-based) | ✅ 已完成: example/graph/v2_graphagent_demo/ (3 节点 graph 独立跑 + 嵌入 Sequential… | 完成 | — | 现有文档或可运行示例作为同名交付。 · 现存入口 [example/graph/v2_graphagent_demo](../../example/graph/v2_graphagent_demo) · 原文溯源 877aea13（仅文档溯源） |
| L626 | TypedGraph 等价 (v2 channel 类型安全) | ✅ 已完成: example/graph/v2_typedgraph_demo/ (4 reducer 各 1 场景) | 完成 | — | 现有文档或可运行示例作为同名交付。 · 现存入口 [example/graph/v2_typedgraph_demo](../../example/graph/v2_typedgraph_demo) · 原文溯源 877aea13（仅文档溯源） |
| L627 | MCP | ✅ 已完成: example/mcp/mcp_demo/ (in-process fakeClient 模拟 2 个 MCP server + … | 完成 | — | 现有文档或可运行示例作为同名交付。 · 现存入口 [example/mcp/mcp_demo](../../example/mcp/mcp_demo) · 原文溯源 877aea13（仅文档溯源） |
| L628 | schedule | ✅ 已完成: example/schedule/schedule_demo/ (Every/Cron/Once 三触发 + Once handl… | 完成 | — | 现有文档或可运行示例作为同名交付。 · 现存入口 [example/schedule/schedule_demo](../../example/schedule/schedule_demo) · 原文溯源 877aea13（仅文档溯源） |
| L629 | 4 层压缩 | ✅ 已完成: example/compact/compact_demo/ (小 window 堆 token 触发 AutoCompact + … | 完成 | — | 现有文档或可运行示例作为同名交付。 · 现存入口 [example/compact/compact_demo](../../example/compact/compact_demo) · 原文溯源 877aea13（仅文档溯源） |
| L630 | harness 三项缺示例 | ✅ 已完成（2026-09-07）: example/harness/tool_middleware_demo/（观测顺序 / 短路 / 吞中断… | 已修（旧标签） | — | example/harness/{tool_middleware_demo,agents_md_demo,node_state_demo}/main.go 都存在。 · 现存入口 [example/harness/tool_middleware_demo](../../example/harness/tool_middleware_demo) · 原文溯源 877aea13（仅文档溯源） |
| L631 | prompt | ✅ 已完成: example/prompt/prompt_demo/ (Template.Format 变量+占位 + WithPromptTe… | 完成 | — | 现有文档或可运行示例作为同名交付。 · 现存入口 [example/prompt/prompt_demo](../../example/prompt/prompt_demo) · 原文溯源 877aea13（仅文档溯源） |
| L639 | compose_v2/ | 持续维护 | 例行维护 | A08 | 按当前实际 API 校对参考文档。 · 原文溯源 877aea13（仅文档溯源） |
| L640 | agent_v2/ | 持续维护 | 例行维护 | A08 | 能力文档维护不重开 v2 迁移。 · 原文溯源 877aea13（仅文档溯源） |
| L641 | hook/ | ✅ 已完成（hooks_test.go + audit_typednil_test.go + audit3_panic_test.go） | 完成 | — | 旧文档/示例相关测试已索引。 · 原文溯源 877aea13（仅文档溯源） |
| L651 | 不配 SDK：导出器、采样、Resource 归应用。应用不配时 API 是 no-op | 后附历史清单 | 既定契约 | — | 现有观测设计，登记说明，无独立交付。 · 原文溯源 0ccf7c8e（仅文档溯源） |
| L652 | 属性键自己定义在 observability/semconv.go（GenAI 约定处于 Development 状态，Go 的 semconv 包不再生成 gen_ai.*） | 后附历史清单 | 既定契约 | — | 现有观测设计，登记说明，无独立交付。 · 现存入口 [observability/semconv.go](../../observability/semconv.go) · 原文溯源 0ccf7c8e（仅文档溯源） |
| L653 | 结局用 crew.outcome 区分 success / error / timeout / cancelled / blocked，status 只在 error / ti… | 后附历史清单 | 既定契约 | — | 现有观测设计，登记说明，无独立交付。 · 原文溯源 0ccf7c8e（仅文档溯源） |
| L654 | 基数与降本走 OTel SDK 的 View 与 cardinality limit，本包不另做开关 | 后附历史清单 | 既定契约 | — | 现有观测设计，登记说明，无独立交付。 · 原文溯源 0ccf7c8e（仅文档溯源） |
| L655 | A2A 跨进程经 Message.metadata 传 W3C trace context | 后附历史清单 | 既定契约 | — | 现有观测设计，登记说明，无独立交付。 · 原文溯源 0ccf7c8e（仅文档溯源） |
| L659 | fallback 指标在 observability 这一侧没有端到端测试 | 后附历史清单 | 已验 | A08 | 通过一次实际失败和成功切换核对 span 与计数。与 L569 共用回归。[候选切换](../../observability/fallback_fanout_e2e_test.go) · 原文溯源 0ccf7c8e（仅文档溯源） |
| L663 | compaction event：agent_v2/compact_event.go——Event.Type="compaction" + CompactionAction{L… | 后附历史清单 | 既定契约 | — | 现有观测设计，登记说明，无独立交付。 · 现存入口 [agent_v2/compact_event.go](../../agent_v2/compact_event.go) · 原文溯源 0ccf7c8e（仅文档溯源） |
| L664 | 消费：observability/orch_hooks.go 的 OnNodeEvent 把它展开成节点 span 上的 crew.compaction 事件，after 阶段… | 后附历史清单 | 既定契约 | — | 现有观测设计，登记说明，无独立交付。 · 现存入口 [observability/orch_hooks.go](../../observability/orch_hooks.go) · 原文溯源 0ccf7c8e（仅文档溯源） |
| L665 | 同款协议：store_event.go / history_event.go（只记 span 事件，不转指标） | 后附历史清单 | 既定契约 | — | 现有观测设计，登记说明，无独立交付。 · 原文溯源 0ccf7c8e（仅文档溯源） |
| L673 | 第七次（v2 全量） | ✅ 实质关闭——已被 R24–R36 多轮 audit（多视角并发 + sanity-revert + cross-verify）覆盖 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 原文溯源 877aea13（仅文档溯源） |
| L683 | R24 | 历轮审计归档 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 基线缺旧引用 245557a · 原文溯源 877aea13（仅文档溯源） |
| L684 | R25 | 历轮审计归档 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 基线缺旧引用 f347769 · 原文溯源 877aea13（仅文档溯源） |
| L685 | ISSUE-74 | 历轮审计归档 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 基线缺旧引用 d322f2d、c7fef28 · 原文溯源 877aea13（仅文档溯源） |
| L686 | R26 | 历轮审计归档 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 基线缺旧引用 48e5ff4 · 原文溯源 877aea13（仅文档溯源） |
| L687 | (2) | 历轮审计归档 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 基线缺旧引用 6d1c727 · 原文溯源 877aea13（仅文档溯源） |
| L688 | R27 | 历轮审计归档 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 基线缺旧引用 a7c3748、1a70f89 · 原文溯源 877aea13（仅文档溯源） |
| L689 | R28 | 历轮审计归档 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 基线缺旧引用 5f96923 · 原文溯源 877aea13（仅文档溯源） |
| L690 | R29 | 表内叙述见原行 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 基线缺旧引用 24e7c69、afa6c33 · 原文溯源 877aea13（仅文档溯源） |
| L691 | R30 | 表内叙述见原行 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 基线缺旧引用 6f46ee0、99e89b8 · 原文溯源 877aea13（仅文档溯源） |
| L692 | R31 | 表内叙述见原行 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 基线缺旧引用 4e09efe、4fba5e1 · 原文溯源 877aea13（仅文档溯源） |
| L693 | R31-补测 | 表内叙述见原行 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 基线缺旧引用 878a407、c19c9cc · 原文溯源 877aea13（仅文档溯源） |
| L694 | R32 | 表内叙述见原行 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 基线缺旧引用 7c9c7db · 原文溯源 877aea13（仅文档溯源） |
| L695 | R30→R36 | 表内叙述见原行 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 现存入口 [doc/issue/issue-73-v2-doc-audit-tracking.md](../../doc/issue/issue-73-v2-doc-audit-tracking.md) · 基线缺旧引用 84025d9、8231a0f · 原文溯源 877aea13（仅文档溯源） |
| L696 | Stage 1 (conformance) audit | 表内叙述见原行 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 基线缺旧引用 a001d48、5c80602 · 原文溯源 877aea13（仅文档溯源） |
| L702 | v2 文档 audit 跟踪 | 进行中 | 治理 | Q15 | ISSUE-73 文档审计是持续工作。 · 原文溯源 877aea13（仅文档溯源） |
| L703 | preamble HITL cp gap（方案 A preamble 节点化） | ✅ 已修 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 原文溯源 877aea13（仅文档溯源） |
| L704 | postamble HITL cp gap（与 ISSUE-74 对称）—— 方案 A 落地：commitFinal 迁到 graph 末段 postamble 节点，抛 In… | ✅ 已修 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 原文溯源 877aea13（仅文档溯源） |
| L705 | AutoCompact 在 Memory-enabled + 多 ReAct 轮场景静默失效—— 方案 A 增强: AutoCompactRun 内 [0..tailStart… | ✅ 已修 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 原文溯源 877aea13（仅文档溯源） |
| L706 | LoopAgent ExitCondition 抛 InterruptError 时 body 重复跑—— 方案 A 落地：拓扑改 body → exitCheck → Con… | ✅ 已修 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 原文溯源 877aea13（仅文档溯源） |
| L707 | AgentAsTool childNS 缺 tc.ID 维度—— 预防性修法: ctx 加 WithCurrentToolCallID 协议 + BasicAgent tool… | ✅ 已修 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 原文溯源 877aea13（仅文档溯源） |
| L708 | AgentAsTool 子 sub-agent sess 不可续传—— 方案 3 直接默认化：半共享 child sess（values 共享 + events 独立 + Ro… | ✅ 已修 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 原文溯源 877aea13（仅文档溯源） |
| L709 | ParallelAgent fan-out branch 间 events 串台—— port eino lane events 模型根因修复：RunSession.laneE… | ✅ 已修 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 原文溯源 877aea13（仅文档溯源） |
| L710 | BasicAgent toolsFn 多 tool_call 串行执行（用户挑战 + 三方对照触发）—— 节点内 goroutine + WaitGroup（学 eino）。加… | 表内叙述见原行 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 原文溯源 877aea13（仅文档溯源） |
| L711 | OnAgentEnd hook 双触发（ConditionalEdge cond fn + Run defer 重复 fire）—— 3 方对照（LangGraph try/e… | ✅ 已修 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 原文溯源 877aea13（仅文档溯源） |
| L712 | PlanAgent 不接业务级 hook.Hooks（9 编排里唯一缺，ISSUE-82 audit LOW-1 发现）—— 加 hooks 字段 + WithPlanHook… | ✅ 已修 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 原文溯源 877aea13（仅文档溯源） |
| L713 | Store 协议跨 ns 边界传播 — WithSubAgentStoreScope ctx 协议 + 9/9 调用入口全 push (7 编排 + 2 tool fork 共… | ✅ 已修 (2026-05-16, 详见 issues.md ISSUE-84) | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 现存入口 [doc/issue/issues.md](../../doc/issue/issues.md) · 原文溯源 877aea13（仅文档溯源） |
| L714 | PlanAgent 改进 — WithName / ExecInputBuilder.allExecuted 全历史 / AddSubAgent NS-safe + 重复注册 … | ✅ 已修 (2026-05-16) | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 原文溯源 877aea13（仅文档溯源） |
| L715 | graph_loop ConditionalEdge cond 路径 — HIGH-1/3 + MED-1/2/3 + LOW-1/2 已修 (2026-05-16)。HIGH… | 表内叙述见原行 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 基线缺旧引用 4282548、70e0fcb · 原文溯源 877aea13（仅文档溯源） |
| L716 | type registry / channel reducer / cp marshal — RegisterValueType typeRegistryMu 跨 sync.M… | ✅ 已修 (2026-05-16) | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 原文溯源 877aea13（仅文档溯源） |
| L721 | 阶段 1: 删 3 dead API + AgentEvent.NS 字段 + SupersededEventAnnotation (commit 91ef3d7) | 后附历史清单 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 基线缺旧引用 91ef3d7 · 原文溯源 877aea13（仅文档溯源） |
| L722 | 阶段 2: 修 6 代码 HIGH (PlanAgent NS 3 + graph_loop cond 2 + type registry 2; 1 HIGH 留 ISSUE-… | 后附历史清单 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 基线缺旧引用 23d75cb · 原文溯源 877aea13（仅文档溯源） |
| L723 | 阶段 3: 修文档 HIGH (CLAUDE.md 4 节点同步 + migration-history 6 HIGH + usage-guide 4 HIGH + conte… | 后附历史清单 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 原文溯源 877aea13（仅文档溯源） |
| L724 | 阶段 4: 建 ISSUE-84/85/86/87 跟踪剩余 MED/LOW | 后附历史清单 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 原文溯源 877aea13（仅文档溯源） |
| L725 | 9 agent 命中率: 65 finding 中 HIGH 跨视角共识强 (PlanAgent len(refs) bug 视角 1+2 双独立; SupersedeEven… | 后附历史清单 | 归档 | — | 古早 Review、Issue 或阶段验收记录，保留历史来源。当前仍跟踪的 ISSUE-73 见 L702。 · 原文溯源 877aea13（仅文档溯源） |
| L732 | PlanAgent step 嵌套 child NS 命名（含 InputRefs ref-name。R30 视角 A 留——R31 没审） | 后附历史清单 | 历史审计角度 | 见关联条目 | Plan nested NS/InputRefs 近有分支回归，按现代契约择一实际路径复验。 · 原文溯源 877aea13（仅文档溯源） |
| L733 | 业务自定义 SkillSubAgentResolver 返回 PlanAgent / GraphAgent 等编排型 sub-agent 的 NS push 链路（R30 视角… | 后附历史清单 | 历史审计角度 | 见关联条目 | 自定义 resolver 返回不同编排者的 NS，旧候选无当前复现。 · 原文溯源 877aea13（仅文档溯源） |
| L734 | compose_v2 graph_loop computeNextTasks 其他 cond err scenarios（R25 已修自动补 InterruptID，但其他 c… | 后附历史清单 | 完成 | — | graph conditional err 旧前提已变，现按 CondFail/RerunFrom。 · 基线缺旧引用 4282548、70e0fcb · 原文溯源 877aea13（仅文档溯源） |
| L735 | 3 dead API 清理决策（R31 发现）：AddEventInGraph / SupersedeEventsByMarker / EnterFanoutBranchNS … | 后附历史清单 | 完成 | — | 91ef3d7。三个生产无调用 API 已删。 · 现存入口 [doc/v2/migration-history.md](../../doc/v2/migration-history.md) · 原文溯源 877aea13（仅文档溯源） |
| L736 | toolsFn fan-out 化 + ISSUE-78 ISSUE-79 实施（已完成 ISSUE-81，AgentAsTool 子 sess 续传 ISSUE-79 默认化… | 后附历史清单 | 完成 | — | 并行工具和 AgentAsTool session 见 ISSUE-78/79/81 与 AGENTS。 · 原文溯源 877aea13（仅文档溯源） |
| L737 | Memory 跨 ns 边界传播（嵌套 sub-agent 调 Memory.Read 应否看父 sess history？R31 视角 B MED-1 触及） | 后附历史清单 | 历史审计角度 | 见关联条目 | 跨 namespace 的 Memory 按明确授权范围。已有 WithSubAgentStoreScope。 · 原文溯源 877aea13（仅文档溯源） |
| L738 | 业务自定义 channel reducer 与 cp Marshal 兼容性（type registry 用法陷阱。原并列的 stateFactory 场景随 typed-st… | 后附历史清单 | 历史审计角度 | 见关联条目 | Checkpointer conformance 与 custom reducer JSON/类型注册按具体再验。 · 原文溯源 877aea13（仅文档溯源） |
| L739 | PlanAgent + Skill fork mode 嵌套（R30 视角 D 提及但没专审） | 后附历史清单 | 历史审计角度 | 见关联条目 | Plan+Skill fork 需现行子图/恢复反例。e185 后台 scope 独立。 · 原文溯源 877aea13（仅文档溯源） |
| L753 | NewTestClient("") 系列 example 会整批 403 | 表内叙述见原行 | 完成 | A05、A18 | Qwen 候选 fallback 逻辑已发，真机 L298。 · 基线缺旧引用 096292a、da917d8 · 原文溯源 877aea13（仅文档溯源） |
| L762 | 3 HIGH 测试守护 → C1.1 旧 ThreadID wrapper 回归 + C1.2 agent_v2/graphagent_store_sco… | 后附历史清单 | 完成/转引 | — | 三历史 sanity-revert 子项见 L770–772，其中 ThreadID 已被 ISSUE-98 替代。 · 现存入口 [agent_v2/graphagent_store_scope_test.go](../../agent_v2/graphagent_store_scope_test.go)、[agent_v2/hitl_hook_count_test.go](../../agent_v2/hitl_hook_count_test.go) · 基线缺旧引用 e538be4 · 原文溯源 877aea13（仅文档溯源） |
| L763 | 3 example（下方 #4/5/6）→ example/store/store_custom_backend/（含 conformance test）+ store_thr… | 后附历史清单 | 完成/转引 | — | 示例见 L778–780，保留现存和移除的边界。 · 现存入口 [example/store/store_custom_backend](../../example/store/store_custom_backend) · 基线缺旧引用 cbfb92a · 原文溯源 877aea13（仅文档溯源） |
| L764 | AllQueries 注释（下方 #7/8）→ nested_smoke + channel_chat_web 已加（commit cbfb92a） | 后附历史清单 | 完成/转引 | — | AllQueries 三例历史记录细分见 L786/L787。 · 基线缺旧引用 cbfb92a · 原文溯源 877aea13（仅文档溯源） |
| L770 | tidWrap wrap Checkpointer 注 ThreadID —— 已作废（2026-07-23，ISSUE-98）。它要守护的 wrap pattern 本身被推… | 后附历史清单 | 废弃 | — | ISSUE-98 改 RunID 和权威历史，无 ThreadID wrapper 回归需求。 · 现存入口 [agent_v2/history_conformance](../../agent_v2/history_conformance) · 原文溯源 877aea13（仅文档溯源） |
| L771 | GraphAgent NodeFunc 反例 IsSubAgentStoreScope(subCtx) == false —— 文档 doc/v2/store.md §10.5… | 后附历史清单 | 完成 | — | e538be4。agent_v2/graphagent_store_scope_test.go。 · 现存入口 [doc/v2/store.md](../../doc/v2/store.md)、[agent_v2/graphagent_store_scope_test.go](../../agent_v2/graphagent_store_scope_test.go) · 原文溯源 877aea13（仅文档溯源） |
| L772 | HITL Run+Resume 闭环 OnAgentStart == 2 / OnAgentEnd == 2 —— CLAUDE.md "Hook 选择速查"承诺 (ISSUE… | 后附历史清单 | 完成 | — | e538be4。HITL Run+Resume 钩子成对监测。 · 原文溯源 877aea13（仅文档溯源） |
| L778 | 业务自定义 Store backend 用 IsSubAgentStoreScope 完整 example —— store.md §10.5 #4 给代码片段但无可运行 ex… | 后附历史清单 | 完成 | — | e538be4。example/store/store_custom_backend。 · 现存入口 [example/store/store_custom_backend/main.go](../../example/store/store_custom_backend/main.go) · 原文溯源 877aea13（仅文档溯源） |
| L779 | 业务 wrap Checkpointer 注 ThreadID 完整 example —— 已作废（2026-07-23，ISSUE-98），同上：该 pattern 已被历史… | 后附历史清单 | 废弃 | — | ISSUE-98 删除过期示例，和 L770 同源。 · 原文溯源 877aea13（仅文档溯源） |
| L780 | ISSUE-81 toolsFn fanout 多 query example —— doc/v2/hitl-resume.md §2.4 教 fanout 协议但 8/8 e… | 后附历史清单 | 完成 | — | e538be4。多 query tools fanout 示例。 · 现存入口 [doc/v2/hitl-resume.md](../../doc/v2/hitl-resume.md)、[example/orchestration/nested_smoke](../../example/orchestration/nested_smoke)、[example/orchestration/parallel_hitl_smoke](../../example/orchestration/parallel_hitl_smoke) · 原文溯源 877aea13（仅文档溯源） |
| L786 | example/orchestration/nested_smoke/main.go 加 AllQueries 注释（5 处 ie.Query.InterruptID） | 后附历史清单 | 完成 | — | cbfb92a。nested_smoke/main.go 有 AllQueries 指引。 · 现存入口 [example/orchestration/nested_smoke/main.go](../../example/orchestration/nested_smoke/main.go) · 原文溯源 877aea13（仅文档溯源） |
| L787 | example/orchestration/channel_chat_web/main.go 加 AllQueries 注释（L256-257） | 后附历史清单 | 完成 | — | cbfb92a。channel_chat_web/main.go 有 AllQueries 指引。 · 现存入口 [example/orchestration/channel_chat_web/main.go](../../example/orchestration/channel_chat_web/main.go) · 原文溯源 877aea13（仅文档溯源） |
| L791 | ✅ 已处理（2026-09-07：§2.3 补 2b 提交/收窄步 commitSuperstepPartial + recordInterrupt→recordInterru… | 后附历史清单 | 完成/归档 | — | Store R1–R6 后置项，按行内已处置说明及当前示例/测试核对。 · 现存入口 [doc/v2/hitl-resume.md](../../doc/v2/hitl-resume.md) · 原文溯源 877aea13（仅文档溯源） |
| L792 | ✅ 已处理（2026-09-07：场景 1 加「何时调、从哪调」——WithPromptTemplate varsFn 读、业务工具或 OnToolEnd 写） doc/v2/… | 后附历史清单 | 完成/归档 | — | Store R1–R6 后置项，按行内已处置说明及当前示例/测试核对。 · 现存入口 [doc/v2/store.md](../../doc/v2/store.md) · 原文溯源 877aea13（仅文档溯源） |
| L793 | ✅ 已核实：文档没错，不用改（2026-09-07 R7 数了一遍源码）——文档的 8 步与 emergencyDropOldestGroups 一一对应（①隔离 system… | 后附历史清单 | 完成/归档 | — | Store R1–R6 后置项，按行内已处置说明及当前示例/测试核对。 · 现存入口 [doc/v2/context-compaction.md](../../doc/v2/context-compaction.md) · 原文溯源 877aea13（仅文档溯源） |
| L797 | ✅ 已处理（2026-09-07：三处各嵌一行 NoOp） OrchestrationHooks 3 example 不嵌入 NoOp —— plan_chat_web/hoo… | 后附历史清单 | 完成/归档 | — | Store R1–R6 后置项，按行内已处置说明及当前示例/测试核对。 · 原文溯源 877aea13（仅文档溯源） |
| L798 | ✅ 已消失（2026-09-07 grep 算完之后 0 命中，那句在后续改写里已不存在） doc/v2/channel-engine.md §3.2 line 351 注释 … | 后附历史清单 | 完成/归档 | — | Store R1–R6 后置项，按行内已处置说明及当前示例/测试核对。 · 现存入口 [doc/v2/channel-engine.md](../../doc/v2/channel-engine.md) · 原文溯源 877aea13（仅文档溯源） |
| L799 | ✅ 已消失（2026-09-07 R4 逐行核过 §10.5 #10 那张表）：「PreHandler」这个含糊词在后续改写里已经不在了，表里每行的触发位置与次数当前都与代码一… | 后附历史清单 | 完成/归档 | — | Store R1–R6 后置项，按行内已处置说明及当前示例/测试核对。 · 现存入口 [doc/v2/usage-guide.md](../../doc/v2/usage-guide.md) · 原文溯源 877aea13（仅文档溯源） |
| L800 | ✅ 已处理（2026-09-07：改成「用 caller ReactiveCompactRun 经 ParsePromptTooLongGap(callErr) 解析出的 ga… | 后附历史清单 | 完成/归档 | — | Store R1–R6 后置项，按行内已处置说明及当前示例/测试核对。 · 现存入口 [doc/v2/context-compaction.md](../../doc/v2/context-compaction.md) · 原文溯源 877aea13（仅文档溯源） |
| L801 | ✅ 已处理（2026-09-07：改成「注入 ResumeContext 在前、LoadNS 在后」） doc/v2/hitl-resume.md §1.2 步骤 9 顺序错 … | 后附历史清单 | 完成/归档 | — | Store R1–R6 后置项，按行内已处置说明及当前示例/测试核对。 · 现存入口 [doc/v2/hitl-resume.md](../../doc/v2/hitl-resume.md) · 原文溯源 877aea13（仅文档溯源） |
| L805 | ✅ 已处理（2026-09-07：4 场景各加 import 块） doc/v2/store.md §7 4 场景示例 import 块 —— 仅 §10.5 #4 加 imp… | 后附历史清单 | 完成/归档 | — | Store R1–R6 后置项，按行内已处置说明及当前示例/测试核对。 · 现存入口 [doc/v2/store.md](../../doc/v2/store.md) · 原文溯源 877aea13（仅文档溯源） |
| L806 | ✅ 已处理（2026-09-07：store.md §10.5 加跳号注。hitl-resume §2.1 的 #8 已随改写消失，现在只剩两篇 #1/3/4/9 + #2/5… | 后附历史清单 | 完成/归档 | — | Store R1–R6 后置项，按行内已处置说明及当前示例/测试核对。 · 原文溯源 877aea13（仅文档溯源） |
