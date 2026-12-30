# 项目待办

## 2026-12-30 SQLite 存档第六轮复审

- [x] 新增 [13 组读写回归](../../sql/checkpointer_sqlite_consistency_test.go)，其中 12 组在 `45fed17` 上失败，修复后全部通过。冷读忽略缺失的长度提示，检查主行、块的存储类型、位置、原始键和主行元数据。损坏的兄弟槽不阻断目标子树。[范围与旧档检查](../v2/checkpoint-storage-profile.md#第六轮复核)
- [x] `GOMAXPROCS` 大于 1 时分块保存并行计算摘要，提交前仍在写事务内逐块复查。[五轮对照](../v2/checkpoint-storage-profile.md#2026-12-30-第六轮性能对照)中分块保存 p95 中位数降低 3.0% 至 7.8%，WAL 增量中位数不变。三组分块冷读 p95 中位数增加 0.284 至 0.315 ms。整档并发保存波动较大，Q17 的目标负载仍待业务验证。

## 2026-12-29 P2 增量存档与差异诊断

- [x] **SQLite 增量存档**。[第三轮整档与分块对照](../v2/checkpoint-storage-profile.md#第三轮修复前后对照)中，显式启用分块时，保存区间 WAL 增量比整档减少 81.8% 至 89.0%，完整序列化量不变，四组冷读 p95 均有上升。默认仍写整档。已核对失败回滚、并发读取、部分损坏、别名与租约、重建 agent 后续跑及清理。
- [x] **存档差异诊断**。[命令行与 API](../v2/checkpoint-storage-profile.md#比较两份存档)可定位任务、待答、已完成分支、子调用回执和父节点交接进度变化。仅输出结构、状态和计数，不输出消息、答案或业务标识符的值。
- [x] **增量存储与租约复审**。[故障注入](../../sql/checkpointer_chunk_commit_test.go)覆盖写入、领取、清理和租约变更被静默跳过，坏块隔离及包装器访问控制。[接管回归](../../sql/checkpointer_lease_boundary_test.go)覆盖跨表与跨池嵌套、表名别名、图和节点启动钩子。升级分块部署需[重新运行 Setup](../release/next.md#存档与历史)。
- [x] **分块存储第三轮独立复核**。[完整性回归](../../sql/checkpointer_chunk_integrity_test.go)覆盖错槽、非法身份编码、已有空对象、提交前内容改写、条件清理的兄弟隔离与写锁。另用文件库做 48 轮双连接并发领取，每轮只有一个成功，72 次提交前内容改写均回滚，旧档可读。[行为边界](../v2/checkpoint-storage-profile.md#第三轮复核)
- [x] **第四轮复核和核验开销优化**。[SQLite 回归](../../sql/checkpointer_sqlite_test.go)覆盖占位行被触发器改写、UTF-16 键混淆、回收残块和末批写回首批。五组用例在 `b0b7672` 上失败，修复后通过。另撤掉额外写入检查时，四种等长改写均被回归测试捕获。[当时的复用条件](../v2/checkpoint-storage-profile.md#第四轮复核)与[性能基线](../v2/checkpoint-storage-profile.md#第四轮性能对照)。提交核验中的复用已在第五轮撤销。
- [x] **第五轮复核和冷读优化**。[同连接增量 BLOB 写](../v2/checkpoint-storage-profile.md#第五轮复核)可在计数符合预期时改写旧块。现仅用写前比较减少更新，发布后复查主行和全部块。另修正已有槽触发插入、异常键合并和清理误删。六组回归在 `aab857a` 上失败，修复后通过。[五轮对照](../v2/checkpoint-storage-profile.md#第五轮性能对照)中分块冷读 p95 中位数下降 1.5% 至 4.0%，保存增加 0.092 至 0.713 ms，WAL 增量中位数不变。

本次 P2 属于 12 月调研后新增的工程项。下方编号待办保持原验收条件，Q17 仍需目标数据库读写负载和业务策略。

## 2026-12-29 三项 P1 合成验证

[12 月 23 日调研](../description/three-way-comparison/industry-survey-20261223.md)提出的三项 P1 已完成以下验证。原有外部验收条件保持不变。

- **决策记忆**。[本地 SQLite 轨迹](../../example/decision/trajectory_eval/critical_memory_test.go)固定当前请求，仅改变更正后的目的地。完整历史、折叠、决策前重启、决策后审批、原文缺失和审批中撤权共 6 对。每例原始查询一次，证据有效且有权限时仅向正确地址派送一次，缺失或撤权时零写入。[OnePaaS 决策](../../example/decision/trajectory_eval/critical_memory_live_test.go)用 qwen3.8-max 跑前 5 对，10 次实际响应全部通过。取证流程、读取时机和工具调用由宿主固定，真模型只根据工具返回的证据选择地址或停止。撤权只跑本地。
- **实时撤权**。[权限回归](../../agent_v2/tool_access_test.go)覆盖审批期间、慢检索、中间件实际执行和读取已完成端点前的权限变化。读权恢复后原工具体不重复执行。
- **任务预算**。[并行及重放](../../agent_v2/task_budget_test.go)检查并行成员争最后一个请求名额、模型重试、候选切换、流式关断和答复复用。[断库回归](../../example/decision/trajectory_eval/task_budget_test.go)分别在预占、结算时关闭 SQLite，重新载入后两种情形各累计派发一次。价格和额度为合成配置，Q12 仍等实际下游策略与回执。

[接入方法和限制](../v2/task-controls.md)。本轮未变更 Claude 暂缓项。

## 2026-12-11 待办总览

按 `test` 的 `749cf92` 汇总，仓内开放 **14 项编号待办**，其中 7 项待验收、7 项待输入。P1 为 0 项，P2 为 2 项，P3 为 12 项。Claude 相关的 A06、A07、A15、Q08 继续暂缓。**其余 10 项中，仅靠本地或 OnePaaS 可完成且尚未做过的正式验收为 0 项。** 这 10 项继续等材料。每项已取得的证据和下一步所需条件见[外部验收条件](#外部验收条件)，详细实测见[十项模拟记录](backlog-audit.md#2026-12-11-十项模拟验收)和[逐条核验台账](backlog-audit.md)。[仓内问题索引](../issue/issues.md)

### 业务输入（4 组）

| 材料 | 待办 | 需要提供 | 可以共用 |
| --- | --- | --- | --- |
| 脱敏请求与人工判分 | A03、Q18 | A03 的 JSONL 含唯一 `id`、场景 `sc`、输入 `zh`、人工路由 `gold`，附多意图判分规则。分支与内置场景不同时附业务路由表。Q18 需覆盖放行与转人工的任务、评分细则、逐题结论、单次人审成本和误放行损失或核定估值。 | 同一请求兼有路由和放行决策时，沿用脱敏 ID 与输入，分别标注正确路由和放行结论。 |
| 事故复盘与多工具轨迹 | Q06、Q14 | 脱敏事故 ID、服务、时间窗、人工确认的根因，以及关联的变更、链路、指标或日志。Q14 还需代表性任务的工具调用顺序、逐源授权、结果和耗时。 | 若同一事故经多工具调查，可用事故 ID 关联一份只读证据导出和调用轨迹，供两项验收。 |
| 下游工单回执与额度规则 | Q12 | 同一真实操作的脱敏提交、重试、终态查询及下游完成或取消回执。附幂等键作用域、键与回执的保留期、计量单位、扣减时点、耗尽处理和取消退额规则。 | 用原幂等键或句柄串起同一笔操作，以同一组记录核对重放结果和扣退额。 |
| 业务状态、保留与脱敏 | Q27、Q17 | Q27 需同一流程的新旧状态定义、逐字段映射、允许或拒绝回退的取值及续跑预期结果。Q17 需会话历史、挂起档和工具转存的保留期限、起算点、引用处理规则及字段脱敏后的预期样例。 | 同一流程可共用字段表及关联样例，在版本映射旁标明导出时各字段保留、遮盖或删除。 |

### 目标环境材料（3 组）

| 材料 | 待办 | 需要提供 | 可以共用 |
| --- | --- | --- | --- |
| 发布候选、CI 与 Plan Web 入口 | A02、A09（Q27 可复用挂起档） | A02 需正式候选的完整 SHA、对应的 GitLab 逐作业结果及目标后端的存量挂起档。A09 需测试 URL、部署版本、可创建会话的身份和实际鉴权、SSE 缓冲、写超时配置。 | Plan Web 部署了该候选时，可用同一 SHA 对齐 CI 和入口验收。挂起档若属于 Q27 的业务流程，也可用于迁移、回退和续跑。 |
| 可执行的隔离沙箱 | Q01、Q14 | 目标沙箱版本、有效执行身份，以及预期的出网、挂载读写和资源限额。Q14 核算实际费用另需合同单价或账单。 | 两项可共用同一版本、身份与策略。Q01 验证隔离与取消后进程终止，Q14 用业务轨迹核对授权、重放和耗时。 |
| 导出恢复位置与数据库负载 | Q17 | 导出接收库、存储桶或离线文件的目标、格式和恢复位置。目标库在代表性时间窗内的读写量、主要查询、租户冷热分布及延迟。 | 导出与恢复沿用上表的 Q17 字段规则和预期样例。索引成本初评可使用该时间窗的脱敏聚合统计。 |

### 2026-12-17 计划隔离和其余六个教学用例

- **计划串单**。在 `8ec6b2b` 上让甲执行共同的第一步，等乙完成再继续甲，甲收到“交付乙”且没有报错。[教学规划器](../../example/tutorial/adv_07_plan_agent_test.go)现在按单次 Run 保存计划，核对每步交付后才安排下一步。[并发回归](../../example/tutorial/adv_07_plan_agent_mock_test.go)在竞态检测下通过。用法和持久化边界见 [ISSUE-45](../issue/issue-45-plan-step-deps-and-auto-compact.md#只生成一次计划并逐步执行)。
- **误判回归**。原版接受只有标题的审查报告、物流分支空答复、数据库专家返回用户消息、仅开发角色的四步计划、四轮未通过的草案和以用户身份返回的正确算式答案。[修正验收条件](../description/testing-conventions.md#使用-openai-和-onepaas-跑真模型用例)后，六个反例全部被拒。另用临时替换验证，路由传错原问题和计划传错前序摘要都会触发失败。
- **实测**。OnePaaS 的 `qwen3.8-max` 通过 6/6 项。首轮分批记录 16 次 HTTP 200，补强断言后复跑两项路由、Plan 和 Reflect，4/4 通过，另记录 11 次 HTTP 200。本轮共 27 次。四模块无缓存全量测试通过 58 个包，教程包的竞态检查和 `make vet` 通过。其余 13 项真模型用例未重跑，10 项外部验收仍等材料，Claude 暂缓。

### 2026-12-17 教学用例与转交路径复查

- **验收反例**。在 `fc4915a` 上用固定回复替换模型，查错订单却声称退款、空白译文、`QUALITY:99x`、路由到网络专家、越过分诊转给骨科、未调用工具就给出诊断这 6 个反例全部通过。更新[教学用例的验收条件](../description/testing-conventions.md#使用-openai-和-onepaas-跑真模型用例)后，同一组反例全部被拒。
- **越级转交**。首轮 OnePaaS 通过 5/6。前台直接转给急诊，缺少分诊步骤。[分诊示例](../../example/tutorial/adv_06_handoff_agent_test.go)改用 `WithHandoffTargets` 限制每一跳，科室只返回接收回执。[本地回归](../../example/tutorial/adv_06_handoff_agent_mock_test.go)验证越级被拒后仍能重选。加上目标限制后，用持续越级的本地模型替身验证。沿用默认轮次预算时前台调用模型 11 次，设置 `WithMaxRounds(2)` 后共调用 3 次，第三轮禁用工具，其他成员调用 0 次。
- **真模型复验**。在 `GOFLAGS=-cpu=1,2` 下，用 OnePaaS 的 `qwen3.8-max` 分两批核对 6 项。退款、翻译、评分、钩子通过 4/4，路由和转交通过 2/2。最终两批共 17 次 HTTP 200，每项在所属批次只启动一次。计入首轮的 16 次和单独复跑转交的 3 次，本轮共 36 次 HTTP 200。未重跑另外 13 项。10 项外部验收仍等材料，Claude 继续暂缓。
- **存档摘要**。临时差分探针对比 165 组 JSON，覆盖对象宽度、嵌套深度、转义和重复键。新旧摘要一致，输入字节未改变。

### 2026-12-17 真模型验收和 Checkpoint 摘要

- **工单回执**。旧用例会把 `RCP-87310` 当作 `RCP-8731`。现在[逐条核对调用和结果](../../example/decision/trajectory_eval/handoff_receipt_test.go)，只允许唯一的正确终答。工单号被替换、其他工具混入、回执交给转交工具、用户消息插在调用和结果之间这四种情况已在修正前复现，修正后全部被拒绝。
- **真模型验收**。OnePaaS 的 `qwen3.8-max` 在[严格入口](../description/testing-conventions.md#使用-openai-和-onepaas-跑真模型用例)通过 19/19 项，共记录 154 次 HTTP 200。加强断言后另跑 Handoff 和库存对照，分别收到 3 次和 8 次 HTTP 200。即使 `GOFLAGS` 带子项过滤条件，库存命中样本也实际运行。显式选择不支持的服务、指定 mock、网关配置无效和本机端口拒绝连接都返回非零。OpenAI 官方端点的无凭据探测仍在 TLS 握手失败，未取得 HTTP 响应。Claude 继续暂缓。
- **存档摘要**。常规存档按键名排序并复制原字段字节，保留数组顺序和数字原文。重复键、转义键、过深嵌套等情况沿用标准库解码和重编码。[差分模糊测试](../description/testing-conventions.md#checkpoint-摘要一致性和性能)执行 60,000 次，对其中合法的 JSON 比较新旧算法，未发现差异。存档格式和版本不变。

同一台 Apple M1、Go 1.26.4，以 `3b80b4f` 的摘要实现作对照。下表是 1,051,745 字节合成存档各 3 轮的中位数，恢复包含通道管理器初始化，未计入后端 I/O。另测含 HTML 标签和 URL 的 1,068,129 字节合成存档，序列化并计算摘要从 11.48 ms 降到 5.78 ms。

| 操作 | 耗时（改前 → 改后） | 每次分配字节（改前 → 改后） |
| --- | --- | --- |
| 序列化并计算摘要 | 11.04 → 5.36 ms | 10,265,785 → 3,713,399 |
| 完整内存恢复 | 15.66 → 10.41 ms | 12,183,636 → 6,036,387 |

四模块无缓存 `make test` 的 58 个测试包及 `make vet` 通过。10 个核心包覆盖率合计 88.0%。图引擎、Agent、存档一致性、SQLite 与 miniredis 的 Checkpointer 竞态检查通过，嵌套冒烟 12/12、Plan Web mock 通过。

### 2026-12-16 Checkpoint 与 Resume 真模型补验

在 `47633fc` 上使用合成输入，OnePaaS 的 `qwen3.8-max` 通过 12 个教学场景、6 组对照评测和新增的 [Handoff 连续恢复用例](../../example/decision/trajectory_eval/handoff_resume_live_test.go)，共 19 项。另有 6 组真模型冒烟通过。`make test` 默认不编译带 `integration` 标签的用例，真模型需[单独运行](../description/testing-conventions.md#使用-openai-和-onepaas-跑真模型用例)。

- **连续恢复**。开启同步存档和陈旧写入检查，转交后依次等待工具审批和选区。两次都关闭 SQLite、重建执行器，核对持久化的问题 ID 后补答。审批前未进入工具，获批后先提问，收到区域后才读取一次工单。转交模型调用 1 次、专员模型调用 2 次，送模时原调用与回执配对 1 次，终答含正确回执，存档清零。用例通过 `-race`。
- **专项冒烟**。从中间存档恢复只需调用模型 1 次，完整执行为 2 次。工具审批通过后执行 1 次，拒绝后执行 0 次。技能调用、A2A 工具与流式补答、A2A 编排矩阵及四层 Plan 链路均通过。
- **OpenAI 官方端点待验**。Handoff、A2A 和连续恢复均在首个模型请求的 TLS 握手阶段遇到 `EOF`。不带密钥请求 `/v1/models` 同样未收到 HTTP 响应，无法据此判断密钥或额度。待当前网络能完成握手后复测。Claude 继续暂缓，上方 10 项的业务输入与目标环境要求不变。

### 2026-12-16 Checkpoint 与 Resume 复审

- 本轮确认 `614c7f6` 新增了一条串用旧任务 ID 的路径。开启陈旧写入检查后，空槽在启动阶段收到终局拒绝，可能借用上一个任务 ID。现在由进度、回执或终局标记各自确定任务身份。未选中任务时保持空 ID，原问题仍能按原 ID 回答。
- [连续恢复和槽位归属](../../compose_v2/resume_owner_test.go) 的两个问题在 `0f06364` 也能复现。同一管理器第二次补答被拒，或同世代的残缺副本被当成已完成进度并清掉原档。现在按已持久化的下一份进度继续，自动载入、显式、预载、手动导出及 JSON 键序变化均已验证。启动钩子无法改写已选定的副本，出口也会保留被替换的现场。[领取一致性](../../compose_v2/checkpointer_conformance/claim_resume.go) 覆盖同世代内容错位和相邻大整数。
- [动态投递](../../compose_v2/send_resume_test.go) 跳过空目标和 `EndNode`，复用写入切片不会改变已提交的共享值和私有输入。旧版只有占位投递的存档可恢复，仍有实际投递的升级要求见[升级说明](../release/next.md#存档与历史)。
- [转交和断点](../../agent_v2/handoff_resume_identity_test.go) 验证非法 UTF-8 无法在恢复时改派给名称含 `U+FFFD` 的另一成员。模型和工具钩子改写的参数在 JSON 解码前检查，合法的替换字符及转义可正常转交。

用独立 Go overlay 在 `614c7f6` 上对照，新增 11 个测试和扩展的领取一致性用例都复现了失败。修复后新增回归通过三轮竞态检查。存档恢复、实例身份、分批作答三组模糊测试各执行 30,000 次。`compose_v2`、`agent_v2`、内存和 JSON 一致性套件的整包竞态测试以及 SQLite、miniredis 的 Checkpointer 一致性竞态测试通过。

四模块无缓存 `make test` 的 57 个测试包及 `make vet` 通过。`make cover` 的 10 个核心包全部达标，合计 88.0%。嵌套冒烟 12/12、Plan Web mock 和 A2A HITL 通过。此轮本地复审未使用外部数据库或目标部署环境，后续真模型结果见上方补验记录。

### 2026-12-16 恢复前的调度校验与任务隔离

- [调度回归](../../compose_v2/resume_schedule_test.go) 用真实部分提交档逐项改变调度记录。在 `0f06364` 上，重复活动实例会把同一回答消费两次，错误的固定后继让两次写入变成三次。丢失活动队列时，自动恢复会重复读取，显式恢复会误报成功。现在均在启动钩子前拒绝并保留原档。恢复完整档只执行未完成分支，条件边仍只求值一次。
- 已复现动态成员离队后，全静态帧把新投递换成旧实例号仍可派发。Schema 27 增加 `deferred_send_min`，保留跨分支逆序提交的合法投递。内存、JSON 往返、SQLite 和 miniredis [一致性测试](../../compose_v2/checkpointer_conformance/save_load.go)通过。**旧版含延迟投递的任务须在原版本收尾**，无此类投递的 Schema 26 挂起档已验证可续跑。[升级说明](../release/next.md#存档与历史)
- [复用管理器](../../compose_v2/run_progress_test.go) 时，新任务保留业务通道值，独立执行步骤，不代发上一任务的投递。启动被拒绝不会写入其他任务的槽，解码失败不会给旧问题换绑任务。旧问题仍可用原 ID 恢复。另验[子图直接交付回执](../../compose_v2/run_progress_internal_test.go)时旧信号和已用答案不会传给父节点。

用 Go overlay 将新增的 7 个测试及 1 个模糊测试的种子与 `0f06364` 对照，旧版均复现失败，修复后通过三轮竞态复测。实例身份、快照恢复、分批作答三组[模糊测试](../description/testing-conventions.md#审批checkpoint-和-resume-的属性测试)各完成至少 30,000 次。

四模块无缓存 `make test` 的 57 个测试包、`make vet` 和 `make cover` 均通过。10 个核心包合计覆盖率 88.0%。`compose_v2`、`agent_v2` 和 `compose_v2/checkpointer_conformance` 全包竞态检查通过。嵌套图 12/12、Plan Web mock、A2A HITL 冒烟通过。以上均为本地验证，10 项外部材料和 4 项 Claude 验收状态不变。

### 2026-12-15 审批、Checkpoint 和 Resume 属性回归

- [审批](../../agent_v2/approval_property_internal_test.go) 覆盖任务、实例、工具、声明范围、指纹和授权档位的 64 种组合，也验证撤销后延迟到达的批准不会重新生效。两次请求共用会话存储时，各自的规则仍然隔离。
- [快照](../../compose_v2/checkpoint_property_test.go) 在 `45846e5` 复现了返回的中断、导出的问题、导出的节点状态和恢复来源互相影响。现按边界复制，业务解码器不能改写原档。连续恢复时，新档中的空进度会替换旧值，恢复失败保留原进度。
- [补答](../../compose_v2/resume_property_test.go) 覆盖同一模型调用 ID、部分回答、无效答案和重建执行器。旧版的相邻字段分隔符可以导致两问共用 ID。现在两问分别收到自己的答案，已完成的分支不会再运行。
- [重启](../../compose_v2/position_internal_test.go) 在动态成员完成、静态节点挂起后清零进程计数器，重建存储再续跑。Schema 26 为再次投递分配新序号，两次回执各提交一次。旧版映射到同一子图下标的两个实例现在独立。内存、Redis 测试后端和 SQLite 都能原样往返 `2^53+1`。
- [跨版本回执](../../agent_v2/tool_endpoint_record_test.go) 使用 `45846e5` 留下的 Schema 25 存档。工具 `entry` 已执行一次，中间件等待确认。升级测试曾复现恢复时重复派发，修正分域编码后新进程执行零次，模型收到原回执和本次回答。另验嵌套步骤、子调用交接和截断长度字段。[升级步骤](../release/next.md#存档与历史)

最终四模块无缓存 `make test` 通过，含测试的 57 个包全部通过。`make vet` 和 `make cover` 通过，10 个核心包合计 87.9%。重点回归在 `-race` 下连续通过三轮，`compose_v2` 与 `agent_v2` 的全包竞态检查通过。嵌套图 12/12、Plan Web mock 和 A2A HITL 冒烟通过。

[六个模糊测试目标](../description/testing-conventions.md#审批checkpoint-和-resume-的属性测试)各跑 30,000 次，合计 180,000 次通过。部分补答的首次限时跑报 `context deadline exceeded`，没有留下可复现输入。最终版用相同的 3 个 worker 和 25 秒配置单独复测，42,900 次通过。上述结果均使用本地合成数据，外部验收项不变。

### 2026-12-15 自定义审批指纹复查

在 `3c302ad` 上用 [BasicAgent 审批回归](../../agent_v2/approval_scope_test.go) 复现了跨资源误放行。业务按资源名生成指纹时，JSON 中的 `"\u0001*"` 解码后恰好等于旧的工具级授权标记。用户选择 `approve_always` 后，第三次请求换了资源仍被执行。

[审批规则](../../agent_v2/approval.go) 现在分开保存授权类型和指纹。相同资源的两次请求执行成功，换资源时重新询问，拒绝后第三次请求执行 0 次。空串指纹也只匹配空串。显式选择 `approve_always_tool` 时，三次请求均执行。规则仍保存在当前任务的会话内，无需迁移存档。

四模块无缓存 `make test` 通过，覆盖 57 个含测试的包。`make vet` 和 `make cover` 通过，10 个核心包合计覆盖率 87.8%。审批重点回归连续三轮和 `agent_v2` 整包均通过 `-race`。嵌套存档 12/12、Plan Web mock 和 A2A HITL 冒烟均通过。

### 2026-12-15 未完成工具的身份与审批复查

在 `d09ef88` 上用相同测试复现了 8 组问题。只读工具提问后重建执行器，注册同名、同说明、同 schema 的写工具，三种审批模式下原答复都会触发一次写入。旧测试还把同一实例改权后继续执行当作成功。修复后，审批只判一次，已批准的调用仍须通过工具身份校验。

| 范围 | 本地对照结果 |
| --- | --- |
| [在途调用与钩子](../../agent_v2/tool_access_resume_test.go) | 三种模式的写入都从 1 次降至 0 次。原问题 ID 保留，恢复只读声明后模型收到原答复，工具完成 1 次。模型钩子提问、改名、工具钩子改名都在派发前核对权限。 |
| [延迟加载与工具回执](../v2/toolsearch.md#24-fail-closed-执行拦截) | 原轮未解锁的调用不会因换版而执行。原本可执行的目标变为未解锁，预检保留原问题。中间件可重放已完成的端点结果。 |
| [并发审批](../../agent_v2/tool_access_resume_test.go)与[撤销](../../agent_v2/approval_internal_test.go) | 节点收到派发前冲突后，按原 ID 改答拒绝仍生效，下一轮重新询问。同步和后台同步等待路径仅保留受阻问题，已完成的兄弟执行 1 次。同一调用的两问都保留。中间件换题或 panic 不会提交批准，终局错误仍然生效。清除时尚未发布的长期规则不会重新生效。 |
| [升级与回滚](../v2/checkpoint.md#43-graphid-防串台) | 用新旧执行器分别生成 6 类合成存档，双向读回。旧调用账有权限证明的可恢复。旧版自动放行且未改名的样本只有裸摘要，新版拒绝接管。回滚时 `d09ef88` 拒绝新版未完成业务调用。两边都未误派发写工具。 |

本轮无缓存 `make test` 覆盖四模块，57 个含测试的包通过。`make vet` 和 `make cover` 通过，10 个核心包合计覆盖率 87.8%。关键回归连续三轮通过 `-race`，另跑 `agent_v2`、`compose_v2`、`tool`、`agui` 四包竞态检测通过。嵌套续跑 12/12、Plan Web 本机模拟和 A2A HITL 冒烟通过。未调用外部模型或部署环境，顶部 14 项状态不变。

### 2026-12-15 审计修复复查

以 `cfd62f8` 为基线，新增 9 组回归在原实现上均复现问题。修复后同一组用例连续三轮通过 `-race`，另用该版本实际生成的两份合成存档验证升级。顶部 14 项验收状态不变。

| 范围 | 复现和验证 |
| --- | --- |
| [注册和换版](../../skill/action_test.go) | 重复注册曾出现模型看到 v1、实际执行 v2。现在声明、函数和热加载版本同时更新，原位置不变。 |
| [审批与恢复](../../agent_v2/tool_binding_snapshot_test.go) | 只读改可写后，新调用不能沿用两种长期授权。等待审批时权限变化，整批零执行。已经执行且有端点回执的调用只完成中间件确认。 |
| [Skill 执行和路由](../../agent_v2/skill_action_contract_test.go) | 已选 action 换版保留原问题，无关静态 action 换版允许继续。非法参数不执行。失败和空回执经挂起重放后走兜底，成功时仍按子 Agent 的决定路由，三种情况下 action 都只执行一次。 |
| [升级处理](../v2/checkpoint.md#43-graphid-防串台) | 缺少原读写权限的待审批档和只有框架标记的 action 待审批档都返回 `ErrGraphIDConflict`，原问题 ID 保留，工具零执行。 |

本地无缓存全量测试覆盖根模块、Redis、SQL 和 ZooKeeper，57 个含测试的包通过。`make vet` 和 `make cover` 通过，核心包合计覆盖率 87.8%。`skill`、`agent_v2`、`compose_v2`、`tool`、`observability` 和 `agui` 均通过 `-race`。嵌套恢复 12/12、Plan Web mock 和 A2A HITL 冒烟通过。未调用真实模型或外部业务后端。

### 2026-12-14 两轮审计修复

以 `test` 的 `7c3327b` 为复现基线，第一轮 13 项与架构复审新增 3 项均已补回归。这里的编号对应审计报告，顶部 14 项验收状态不变。

| 审计项 | 修复与验证 |
| --- | --- |
| 1、2、3 | [逐项拒绝与 Skill 重放](../../agent_v2/approval_replay_regression_test.go)在兄弟调用挂起后保持生效，获准的实时便签仍重读。[工具体与中间件](../../agent_v2/tool_middleware_phase_test.go)各自提问、寻址子调用，累积答案和仅传新答案都能收尾。 |
| 4、12、R1 | [审批大整数与 schema 隔离](../../agent_v2/tool_arguments_precision_test.go)覆盖相邻的 2⁵³ 和 2⁵³+1。[声明绑定](../../agent_v2/tool_binding_snapshot_test.go)覆盖同次注册替换、框架工具和业务工具同名、长期授权、钩子改写、旧待答档和已完成端点。接入变更见[使用指南](../v2/usage-guide.md)及[恢复身份](../v2/checkpoint.md)。 |
| 5、9 | [中途关流](../../model/openai/stream_cancel_tool_test.go)后残缺工具调用执行零次。[失败用量](../../model/openai/stream_failed_usage_test.go)覆盖同帧、独立尾帧、空回执和短期限内切换候选。 |
| 6、8、11 | [历史投影](../../agent_v2/history_projection_test.go)按工具实例配对，放弃后的补写保留原尝试归属。作废尝试不再长期阻塞压缩，迟交时回读原文。 |
| 7、10 | [共享待写库](../../agent_v2/history_recovery_internal_test.go)按已发布前驱排序，隔层重复包装仍只落一批。并发提交同一尝试只写一个标记，[SQLite 触发器](../../sql/history_commit_trigger_test.go)的额外记录不影响普通提交。 |
| 13 | [路由评测](../../example/decision/routing_eval/artifact_paths_test.go)对输入与报告、缓存或逐轮记录共用文件的情况报错。复核时保留原输入字节断言，将原探针的冲突路径预期改为明确拒绝。 |
| R2、R3 | [工具回执](../../agent_v2/tool_result_contract_test.go)区分显式空成功、失败和缺失结果。[MCP 同步回执](../../mcp/call_result_contract_test.go)拒绝无正文和未协商的异步任务，保留显式空数组及结构化对象。 |

规模对照使用本地固定载荷。内存和 SQLite 各追加 256 条同 ID 历史，底库读取从 32,641 次降至 256 次，均保留 256 条记录。三个并行分支各调三次工具，单批上限 2 时峰值 6，启用[共享 I/O 名额](../../iolimit/limit.go)并设置每 Run 上限 2 后峰值 2，仍完成全部 9 次。

64 轮同步存档各返回 2,048 字节，记录声明后累计 JSON 从基线的 18,914,221 增至 19,710,637 字节。开启 1,024 字节阈值、192 字节预览的转存后降至 7,621,677 字节。[另一次挂起恢复](../../agent_v2/tool_spill_rebuild_test.go)重建执行器后通过读取工具核对 64 份原文，原工具总计执行 64 次。上述字节数只统计存档，未包含转存库成本。增量存档和跨进程资源额度仍需真实负载评估。

本地验证通过 `make test`、`make vet`、`make cover`、改动相关包及 SQL、Redis、ZooKeeper 子模块的 `-race`，以及嵌套恢复 12/12、Plan Web mock 和 A2A HITL 冒烟。未调用真实模型或目标环境。

### 12 月 11 日补验 Q12、Q06、Q18

| 待办 | 场景与结果 |
| --- | --- |
| Q12 | 两个执行器通过独立 SQLite 连接同时提交不同工单，争最后 1 单位额度。10 轮 race 每轮都只有一单入队。另一单被额度约束拒绝，未留下句柄或下游回执。成功单重放返回原句柄，构建表仍只有一行，余额为 0。用临时 overlay 移除额度约束后，同一回归捕获了两单均成功。[并发与顺序重放回归](../../sql/example/durable_job/workflow_test.go) |
| Q06 | OnePaaS `qwen3.8-max` 上，单 Agent、固定图和受控委派各完成一次顺序只读取证。从 `order-p` 取得下一来源 `config-j`，最终都用 `O23`、`C76` 将根因定位到 `billing`。三组各调用业务工具 3 次，非法读取、审批和写入均为 0。模型调用依次为 4、1、4 次，输入/输出 token 分别为 2226/79、222/16、2361/81。[真模型入口](../../example/decision/trajectory_eval/orchestration_live_test.go) |
| Q18 库存 | 固定图和 Plan 在主库命中、备库命中、均无库存三题上共通过 6/6。主库命中只读一次，其余先主后备。固定图均无模型调用，Plan 分别调用 2、3、3 次。首轮暴露示例把自由文本步骤当作仓库键，改为按规划器的 `sub_agent` 派发。复测发现模型省略 `status=` 前缀，明确完整回执的输出格式后通过原有精确断言。[派发与判分](../../example/decision/trajectory_eval/plan_comparison_test.go) |
| Q18 订单回执 | OnePaaS 同一模型、同一订单、同一登记簿与判分条件下，直接回答、Plan、Reflect 共通过 9/9。三者都只放行订单 42 的 `rcpt-B73`，遇到空登记簿或仅有订单 17 的回执均返回 `REVIEW`。每题直接回答调用模型 1 次，Plan 3 次，Reflect 分别为 2、4、4 次，后两题的两轮评审都要求人工复核。[真模型同题对照](../../example/decision/trajectory_eval/decision_pilot_live_test.go) |

交付检查通过无缓存 `make test-all`、两个改动包的 race 和 vet。全量命令在默认无密钥环境中跳过 18 个真模型入口。本次新增的三个入口已单独在 OnePaaS 实跑，Q06 通过 3/3，Q18 通过 15/15，零跳过。其余 15 个入口的既有实测见下文。

复跑 Q12 用 `go -C sql test -race -count=10 -run '^Test(ConcurrentLastBuildQuota|SimulationPersistedBuildQuota)$' ./example/durable_job`。配置 OnePaaS 后，在根目录运行 `go test -tags=integration -count=1 -v -run '^TestAdv_(OrderedReadOnlyIncident|InventoryPlanComparison|ReceiptReflectComparison)$' ./example/decision/trajectory_eval`。[OnePaaS 配置](../description/testing-conventions.md#使用-openai-和-onepaas-跑真模型用例)

**12 月 11 日已在 OnePaaS 补跑上轮跳过的全部 15 个真模型用例。** 显式使用 `qwen3.8-max`，12 个教学用例全部通过，编排对照 15/15、只读 Code Mode 8/8。记忆纠错首轮 5/6，拣货摘要组在有来源的三个阶段均未调用派件工具。明确了摘要也可作为派件依据，保留原业务断言，并补齐失败诊断。更新后整组独立跑两轮，各 6/6，真模型验收累计 15/15、零跳过。另跑无缓存 `make test-all` 通过，评测包的 race 和 vet 通过。Claude 继续暂缓。[首轮与复测记录](../../example/decision/trajectory_eval/memory-correction-results.md#2026-12-11-onepaas-复测)

**12 月 10 日已逐项复测这 10 项。** 修复了存档一致性套件遇到后端错误时误判或崩溃、路由评测无适用样本仍覆盖报告，以及 Plan Web 首次恢复查询和阻塞响应超过时限的问题。每项实测及所需业务输入、部署条件见[十项复测记录](backlog-audit.md#2026-12-10-十项待办复测)。

12 月 9 日已完成当时 12 项涉及非 Claude 工作的本地和 OnePaaS 验证。A02 用 CI 指定的两种数据库通过集成测试，Q17 验证了挂起档和历史的备份恢复。A03 打通百炼决策模型与 Qwen 的网关基线和升级链，A09 修复代理断流后执行仍等待超时，Q06 修复相似数据源误报订单故障。OnePaaS 的 15 项真模型用例全部通过。[逐项验收与外部条件](backlog-audit.md#2026-12-09-非-claude-待办复核)

**A05 已通过 OnePaaS 完成。A07 的 Qwen 和 DeepSeek 已通过，仅保留暂缓的 Claude 官方验收。** Qwen 真模型验收优先走 OnePaaS。只有任务明确要求 DashScope 直连证据时，才另跑该端点并记录其额度和结果。[服务选择与命令](../description/testing-conventions.md#使用-openai-和-onepaas-跑真模型用例) · [四轮回放与关流实测](backlog-audit.md#2026-12-09-a07-官方端点验收)

## 外部验收条件

表中“验收”表示已有实现，需要集成测试、供应商响应或目标环境来确认。“待输入”表示框架方向已定，下一步需要业务样本、部署条件或应用策略。缺陷以可复现问题或实际调用契约不一致为依据，能力缺口按独立的功能完成条件登记。

## P2 · 业务回归与发布验收

| ID | 类型 | 待办 | 已验过 | 剩余验收所需的输入或环境 |
| --- | --- | --- | --- | --- |
| A02 | 验收 | 发版候选 CI 与存档升级 | 本机 PostgreSQL 16.9、MySQL 8.0.35 通过 CI 同款 race 套件。SQLite 已用原问题 ID 演练升级和回退，Redis 旧键迁移通过。 [CI](../../.gitlab-ci.yml) · [升级说明](../release/next.md) | 提供 crew-go 正式发布候选的完整 SHA，以及能对应该 SHA、列出各作业结果的 GitLab 流水线链接或导出记录。升级与回退另需目标后端的存量挂起档。 |
| A03 | 验收 | 路由模型接管门槛 | OnePaaS 上百炼决策、Qwen 分类和级联均已实测。离线回放覆盖双意图分歧、自动错路由、退避和整次 P95。 [样本格式](../../example/decision/routing_eval/dataset.go) · [历史实测](../../example/decision/routing_eval/REPORT.md) · [接入和评测](../v2/route-decider.md) · [回放测试](../../example/decision/routing_eval/replay_test.go) | 提供真实业务请求脱敏后的 JSONL，每条含唯一 `id`、场景 `sc`、输入 `zh` 和人工确认的路由 `gold`。分支与内置场景不同时附业务路由表，并明确多意图判分规则，以确定错路由率、自动承接率和端到端 P95 门槛。 |

### 12 月 11 日核对记录（A02、A03 均待验）

**A02**　核对时，crew-go 远端 `test` 指向 `1eec4b0f3d8668119b32c130b9e675cf01c1f845`。远端没有发布标签，仓内也未查到将该提交指定为发布候选的记录。按完整 SHA 查询 GitHub，push 工作流运行记录和提交状态记录均为 0 条。内部 GitLab 匿名查询未返回可见的 crew-go 项目，私有流水线状态仍待确认。AgentDock 发版记录中的流水线 `#733457` 归属 `agentdock-go`。[本次核对的 crew-go 提交](https://github.com/kirito0719/crew-go/commit/1eec4b0f3d8668119b32c130b9e675cf01c1f845)

**A03**　AgentDock 本地 `dev@4ec9d3ed` 的标准集 189 条、困难集 180 条、会话集 89 条，共 458 条，均含 `gold`。三个文件逐字节与 crew-go 内置样本一致。AgentDock 的 `example/decision/routing_eval/main.go` 说明 `cases_real.jsonl` 按常见生产模板人工构造，其待办 T228 仍登记缺少脱敏且经人工标注的线上会话。本轮仅核对样本来源和文件内容，模型调用为 0 次。[业务样本格式与评测入口](../v2/route-decider.md#用外部业务样本复测)

## P3 · 发布验收与待输入项

| ID | 类型 | 待办 | 已验过 | 剩余验收所需的输入或环境 |
| --- | --- | --- | --- | --- |
| A09 | 验收 | Plan Web 生产入口与生命周期 | 本地 HTTPS 反代已验账号与 Cookie 隔离、TTL、SSE 背压、断流续跑及终态恢复。12 月 11 日核对 AgentDock `4ec9d3ed` 时只找到本机入口。使用说明指向 `localhost:8080`，冒烟脚本访问 `127.0.0.1`。仓内未找到目标部署 URL 或对应的 Ingress、反代配置。 [ISSUE-90](../issue/issue-90-plan-chat-web-lifecycle-prod.md) · [恢复回归](../../example/orchestration/plan_chat_web/completion_recovery_test.go) | 目标环境待验。需可访问的测试 URL、部署版本、能创建测试会话的身份，以及入口的鉴权、SSE 缓冲和写超时配置，用同一入口验证断流、续跑和终态回查。共享 Redis 迁移、双副本切换和跨副本续跑暂缓。 |
| Q01 | 待输入 | 真实 Sandbox 后端一致性 | macOS 受限子进程已验只读文件、禁网、文件大小限额及取消后进程回收。12 月 11 日用 AgentDock 示例身份访问 OnePaaS 测试沙箱版本 `28`。标记回显请求 `POST /open/v1/sandboxversion/28/bash` 返回 HTTP 401，只读请求 `GET /open/v1/sandboxversion/28/prompt` 也返回 HTTP 401。未取得远端执行回执。 [沙箱契约](../v2/sandbox.md) | 远端行为待验。需对目标沙箱版本有效的 `X-Open-Token` 和预期的出网、挂载读写及资源限额策略，以验证取消后远端进程终止及各项隔离约束。 |
| Q06 | 待输入 | 只读 RCA 试点 | OnePaaS 单 Agent、固定图、受控委派顺序只读取证 3/3 通过，均取到两条原始证据并命中根因，零审批、零写入。12 月 11 日核对的 AgentDock `b5b39050` 中，T13 的 S1–S4 均为模拟事故。S4 的本机只读服务提供 `metrics-4` 和 `traces-4`，对应预设根因 `gateway_rate_limit`。 [应用提案](../v2/fault-analysis-system.md) | 真实事故归因待验。需脱敏事故 ID、服务、时间窗、人工确认的根因，以及能按该服务和时间窗关联的变更、链路、指标或日志。只读查询或已有导出均可用于核对，再比较错误归因率与调查时间。 |
| Q12 | 待输入 | 业务写入重放与持久额度 | SQLite 两张工单并发争最后 1 单位额度，10 轮 race 均只有一单入队。成功单重放返回原句柄，失败单无回执。同一 AgentDock 版本的工单提交与取消回执来自独立的 SQLite 模拟下游，供应商账单的 96 个试次、335 笔请求也均为模拟数据。百炼的额度拒绝记录仅反映模型免费额度耗尽。 [后台任务](../v2/durable-background-agent.md) | 真实下游待验。需同一脱敏操作的提交、重试与终态查询记录，以原幂等键或句柄关联下游出具的完成或取消回执。还需键的作用域、键与回执的保留期，以及额度的计量单位、扣减时点、耗尽处理和取消退额规则。 |
| Q14 | 待输入 | Code Mode 试点 | OnePaaS 两种读取方式对照 8/8 通过。SQLite 取证落档后中断并重建执行器，续跑 8/8 通过，诊断拿到原证据，已完成读取重复派发 0 次。 [SQLite 重放回归](../../example/decision/trajectory_eval/code_mode_replay_test.go) | 业务试点待验。需代表性脱敏轨迹，能按任务关联工具调用顺序、逐源授权、结果和耗时。还需目标沙箱的执行身份与隔离策略，以核对授权、重放和端到端耗时。核算实际费用需合同单价或账单。 |
| Q17 | 待输入 | 数据保留、导出与索引 | SQLite 已验脱敏导出与恢复、保留期边界和 5 万行合成负载的索引开销。MySQL 快照恢复后能用原问题 ID 续跑。 [导出与保留边界](../../sql/history_export_simulation_test.go) | 业务策略待验。需会话历史、挂起档和工具转存各自的保留期限、起算点及引用处理规则，导出目标、格式与恢复位置，以及字段级保留、遮盖或删除规则和预期样例。索引验收需目标库代表性时间窗内的读写量、主要查询、租户冷热分布与延迟。 |
| Q18 | 待输入 | Plan、Reflect 决策模型试点 | OnePaaS 库存对照 6/6、订单回执对照 9/9 通过。Plan 和 Reflect 均仅放行有效回执，缺失或错单均转人工。AgentDock `592ef13f` 的 12 次试验来自同一张固定工单，其中 9 次模拟写入由同一人一次批准，重叠的等待时长无法换算逐单人工成本。Reflect 教学规则由模型评分。 [库存对照](../../example/decision/trajectory_eval/plan_comparison_test.go) · [回执对照](../../example/decision/trajectory_eval/decision_pilot_live_test.go) | 业务选型待验。需覆盖放行与转人工的脱敏任务、业务方认可的评分细则及逐题结论、单次人审成本和误放行损失或核定估值。 |
| Q27 | 待输入 | 版本化业务状态迁移 | SQLite 已验旧任务沿用原版本工厂，以及合成金额字段正向转换、回退和不可逆数据拒绝回退。AgentDock 有已发布的 MySQL 身份列迁移，改用 `VARBINARY` 后须在四项预检计数均为零时才能回退。另存的 `v0.10.1` 三层存档来自合成工单。 [挂起版本回归](../../sql/agui_workflow_version_test.go) | 业务状态迁移待验。需同一流程的新旧状态定义、可关联的脱敏样例、逐字段映射、允许或拒绝回退的取值条件，以及迁移或回退后续跑的预期业务结果。 |

### 12 月 11 日 AgentDock 核对记录（Q14、Q17 均待验）

**Q14 · 轨迹与执行环境。** AgentDock `592ef13f` 的归档收录三张固定 RCA 工单，使用 OnePaaS 真模型 `qwen3.8-max`。逐次读取和批量读取各通过 9/9，各调用业务工具 27 次、写入 0 次，模型调用分别为 9 和 18 次。批量读取程序运行在本机受限解释器中，费用按假设单价估算。Q01 对远端 OnePaaS 测试沙箱版本 `28` 的实测中，`POST /bash` 和 `GET /prompt` 均返回 HTTP 401，远端执行仍待验证。逐试次证据见该版本的 `doc/review/read-only-code-mode-2026-12-08.jsonl`。

**Q17 · 框架默认值与业务策略。** 同一版本中，后台终态任务默认保留 1 小时。工具结果转存的 TTL 为 0 时不过期。压缩转存由调用方保留至相关引用全部失效后再回收。AgentDock 支持 OTLP 遥测导出和可配置的内容脱敏。此次核对仅确认这些框架行为，仓内未找到目标业务采用的保留期限、数据导出目的地、字段脱敏规则或数据库读写负载。

### Claude 相关验收（暂缓）

| ID | 类型 | 待办 | 完成条件和证据 |
| --- | --- | --- | --- |
| A06 | 验收 | Anthropic 真流、错误分类与服务端上下文清理 | 核对空闲流处理、SSE 间隔、真实计费拒绝及 prompt-too-long 原文的可识别性。跑 `TestSmoke_ContextEditing` 确认两种清理的实际统计、与 compaction 组合的请求以及严格前缀回放。另核对实际触发压缩后的交互和编辑前后的缓存用量。依赖 `ANTHROPIC_API_KEY` 与实际返回条件。 [流式冒烟命令](../description/smoke-test-recipes.md) · [清理冒烟](../../example/model/anthropic_smoke/context_editing_test.go) |
| A07 | 验收 | 跑齐 thinking 多轮回放、关停和 provider 变体 | DeepSeek 官方端点和 OnePaaS 上的 Qwen 均通过四轮回放、按请求关闭 thinking 和推理中途关闭流。仅余 Claude 官方端点验收，当前暂缓。四轮签名回放和关流已完成本地验证。Anthropic 的空闲和计费见 A06。历史 TODO 570。[官方端点记录](backlog-audit.md#2026-12-09-a07-官方端点验收) · [OnePaaS 实测](backlog-audit.md#onepaas-真模型推理中途关闭流) · [Claude 官方复跑命令](../description/testing-conventions.md#a07-claude-官方端点) |
| A15 | 验收 | 把 Anthropic 回放的隐藏 thinking 纳入预算核对 | `CountInputTokens` 已通过签名回放与请求字段的本地回归。用 `TestSmoke_ThinkingInputTokens` 比较签名、可见文本、实际输入用量与本地估算，确定压缩触发点。需要 Anthropic 凭据。历史 TODO 329。 [计数入口](../../model/anthropic/token_count.go) · [实测用例](../../example/model/anthropic_smoke/anthropic_smoke_test.go) |
| Q08 | 验收 | 让 Claude 的签名 thinking 与压缩、工具和缓存前缀共存 | 服务端压缩从有效摘要开始回放，超窗重试按实际摘要窗口裁剪。调整无关 `ExtraBody` 字段时保留签名历史和工具定义的原始序列化。剩余真 API 验收核对 System 与工具集实际变化时的丢块和缓存读写量。历史 TODO 321、352、525。 [送模契约](../v2/model-adaptation.md#54-跟-crew-go-其他功能的冲突) · [本地回归](../../model/anthropic/replay_resume_test.go) |

## 其他条件性工作

OpenAI 官方的 15 个评测用例等可用出口后复测，上次遇到 TLS 握手 EOF 或地区限制 403。专用模型训练等积累可复现且有业务判分的失败轨迹后再决定。[OpenAI 复测记录](../../example/decision/trajectory_eval/orchestration-results.md#2026-12-03-复核) · [综合调研实验](#2026-12-02-综合调研实验)

既有 10 项设计已完成取舍，Q05、Q11、Q13 已结案，Q08 已完成本地修复，转入 Claude 实机验收。当前部署使用独立存档，A02、A09 的共用存档升级和跨副本恢复暂缓。[设计决定](../description/three-way-comparison/design-decisions-20261201.md) · [逐条核验台账](backlog-audit.md) · [历史 TODO](todo-history.md) · [仓内 Issue 索引](../issue/issues.md)

## 2026-12-04 进度

**A07 已通过 OnePaaS 四轮真模型验收。** `qwen3.8-max` 在同一段对话中连续三轮返回推理内容，第四轮关闭 thinking 后仍根据历史答出 39。实测核对了每轮发出的开关、对话正文和推理历史。[四轮实测记录](backlog-audit.md#2026-12-04-a07-onepaas-四轮验收)

**A07 已通过 OnePaaS 真模型推理中途关闭流验收。** 一条合成请求收到首个非空推理片段后，客户端主动关闭流，HTTP 请求随即取消，响应体释放，调用方上下文仍有效。[实测记录](backlog-audit.md#onepaas-真模型推理中途关闭流) · [复跑命令](../description/testing-conventions.md#a07-推理中途关闭流)

## 2026-12-03 进度

**本轮 OnePaaS 全量通过。** 审计覆盖 12 月 2–3 日的 13 个提交。修复工单迟到派发、路由缓存与评分、Graph 和 Plan 验收、超时记录及归档计费后，验证了本地回归和真模型链路。OnePaaS 运行无缓存 `make test-all`，59 条包测试结果通过，12 项教学与 3 项业务对照全部执行，0 项跳过。[审计证据](backlog-audit.md#2026-12-03-两日优化复审) · [前次基线](../../example/decision/trajectory_eval/orchestration-results.md#2026-12-03-复核)

**OpenAI 官方端点仍待复验。** 15 个顶层用例均已尝试，当前出口未取得可评分答复。有些连接在发出 API 请求前发生 TLS 握手 EOF，另一些收到了 HTTP 403 `unsupported_country_region_territory`。待官方端点在受支持的出口可用后，用同一批用例复测。[握手诊断与服务端响应](../../example/decision/trajectory_eval/orchestration-results.md#2026-12-03-复核)

**A05 真模型补验。** OnePaaS 的 `qwen3.8-max` 已覆盖九种编排与 A2A 的组合、流式输出、挂起补答、Skill Action、工具审批和存档恢复。百炼直连已取得服务端响应，其免费额度耗尽（HTTP 403 `AllocationQuota.FreeTierOnly`）。[逐项实测及用量](backlog-audit.md#2026-12-03-a05-onepaas-补验) · [复跑命令](../description/smoke-test-recipes.md)

**A06、A07、A15 本地补验。** Claude 的生成与流式调用现在区分未报告用量和明确报告零。模拟末帧只补缓存写入，成功与拒答均保留已报告的 9 个输出 token。Qwen 等兼容客户端对形如 `[DONE]tail` 的损坏帧也完成了回归。供应商实机条件仍见下表。[回归记录](backlog-audit.md#2026-12-03-供应商用量与流结束标记)

## 2026-12-02 综合调研实验

四项实验均已完成本地验证，后三项也已用 OnePaaS 实测。各实验以业务终态、实际工具调用和下游回执判分。[两仓综合报告与实验设计](../description/three-way-comparison/industry-survey-20261202.md#实验优先级)

| 顺序 | 工作与状态 | 已验证结果 | 仍需的外部条件 |
| --- | --- | --- | --- |
| 1 | 工单审批、接管与断线对账（Q12），本地基线已通过 | 将审批等待、默认策略变化、撤权、远端受理后本地回执丢失、重复或缺失通知串到同一业务链上。已获批准且下游已受理的原操作只提交一次。拒绝、入队前撤权、入队后由下游撤权均为零业务写入。缺通知靠扫描，重复回调仍认原回执，查询失败时保留待对账状态。取消早于准入，或在途提交晚于接管取消时，均不会新建构建。 [审批与接管](../../sql/example/durable_job/handoff_internal_test.go) · [回执与取消](../../sql/example/durable_job/workflow_test.go) | 核实下游按原键取消的能力、保留期、授权和真实回执。 |
| 2 | 编排对照（Q06、Q18），本地和 OnePaaS 已实测 | 12 月 2 日三轮对照中，固定图通过 15/15、单 Agent 8/15、受控委派 7/15。12 月 3 日，旧说明复跑通过 10/15；明确来源键、证据 ID 和 JSON 交付物后，`orchestration/v2` 在相同预算与判分下，定向和整套复测各通过 15/15。只读取证实验采用固定图作为基线。[两版结果与判分](../../example/decision/trajectory_eval/orchestration-results.md) | 生产选型仍需标注事故、代表性业务任务和人审成本。 |
| 3 | 只读 Code Mode（Q01、Q14），本地和 OnePaaS 已实测 | 在同一固定图、同一来源目录和逐条授权下，逐次与模板批量取证各通过 12/12。两组各实际请求读取 24 次，批量组多用 13 次模型调用，整次 P95 由 1.449 秒升至 4.077 秒。这批短工单继续用逐次读取。 [方法与逐次实测记录](../../example/decision/trajectory_eval/code-mode-results.md) | 远端沙箱隔离、代表性的多工具业务轨迹、网络耗时和实付账单仍待验证。 |
| 4 | 跨会话记忆纠错，本地和 OnePaaS 已实测 | 完整上下文、普通摘要、带来源的精确检索各通过 6/6 次完整试验。三组均按新值办事、回退后恢复旧值，空工作区零派件。精确检索比完整上下文少用 13.3% 输入 token。显式设置事件优先保留原文指针和历史版本。 [方法、回归和逐次实测](../../example/decision/trajectory_eval/memory-correction-results.md) | 后台整理仍需自由文本业务任务、长期使用轨迹和实际计费验证。 |

- [x] 路由评测已分别采集末次调用与整次耗时。模拟首次失败 30 毫秒、退避 2 秒、末次成功 10 毫秒，整次为 2,040 毫秒。旧记录离线回放继续显示末次耗时，缺少整次计时的样本单列覆盖数。 [计时回归](../../example/decision/routing_eval/replay_test.go) · [报告口径](../v2/route-decider.md)
- [x] A03、审批轨迹及四项实验共用逐次评分。固定轮数区分新预测、暖缓存与离线回放；单列轨迹、业务终态、待答、等待和按成功次数分摊的费用。旧记录的缺测值保留。三轮轨迹 12/12 符合预期，9/12 业务完成，仍有 3 个待答；业务 pass@3 与 pass^3 均为 3/4。另四项本地实验共 102 次，其中 3 次入队后撤权保留待对账，轨迹通过、业务仍未终结。外部计费与业务接管门槛仍由下表对应事项验收。[运行与计分](../../example/decision/eval_summary/README.md) · [分母和费用回归](../../internal/evalreport/report_test.go)

## 2026-12-02 路由评测复核

A03 本地使用真实 RoutingAgent、模型桩和 HTTP 服务核对费用与报告。分类器先失败再成功时累计 18 个输入、5 个输出 token；三次全失败也保留已报告用量。决策服务先返回 503 再返回 201 时累计两次响应用量。没有有效样本的行显示错误数，置信区间和无配对样本的 p 值留空。外部场景把 `order=domestic` 改成 `order` 并把 `domestic=` 移至描述后，离线回放会拒绝旧预测。A03 的业务接管门槛仍待人工标注样本和候选服务实测。[用量与重试回归](../../example/decision/routing_eval/replay_test.go) · [HTTP、统计与缓存回归](../../example/decision/routing_eval/dataset_test.go)

A03 缓存回归补验了两个进程先后完成不同样本、模型名 `org/model` 与 `org_model`、级联首档模型切换和慢进程取消。各配置均可回放自己的结果，已完成的样本可与旧 JSONL 中指纹匹配的记录一起回放。[缓存回归](../../example/decision/routing_eval/cache_test.go)

## 15 项的追加模拟（基线 `b839fdb`）

| 登记项 | 本地结果 | 外部条件 |
| --- | --- | --- |
| A03 | 外部场景曾通过校验，直到注册分支才因名称非法而 panic；无预测标识也能被作为正确标签。加载时现已检查框架分支名及评测保留值。验证合法的 `__start__` 仍可用，修订标注仍能复用预测。 [路由数据集回归](../../example/decision/routing_eval/dataset_test.go) | 实际接管率和错路由率需业务标签及模型。 |
| A06、A15、Q08 | 本地 HTTP 桩复现计数端点把小数截断、把字符串强转成整数。现在校验原始 JSON 中的非负整数，零和大于浮点精确范围的合法值均可保留。空闲流、上下文编辑和签名回放也已复跑。 [计数回归](../../model/anthropic/token_count_test.go) | 真实空闲间隔、隐藏 token、计费及缓存命中需实际 Claude 响应。 |
| Q12 | 在 SQLite 作业示例中复现已记录完成结果后重建被回收的外部作业，以及首次派发已经过期的意图。回调和扫描在同一条件更新中保存完成结果与句柄；读到完成回执后直接结算。已验旧版无句柄回执在外部库离线时仍可交付。 [作业回归](../../sql/example/durable_job/workflow_test.go) | 在途请求仍取决于下游幂等键的保留窗口。生产预算和实际外部回执另验。 |
| A02、A09、Q17、Q27 | 已重跑 Redis 旧键迁移、Plan Web 本地 HTTPS 反代与 SSE 背压，以及 SQLite 的旧版本审批续跑、历史分页与转存 TTL。 | 发布候选 CI、生产代理、真实负载及首组业务状态迁移另验。 |
| A05、A07、Q18 | 已重跑 Qwen/A2A 挂起补答、Qwen/DeepSeek 多轮回放、固定图与 Plan 对照及 Reflect 评估。 | 供应商行为、业务评分和误放行成本需外部输入。 |
| Q01、Q06、Q14 | 沙箱工具透传取消后，受控本机子进程退出并被等待回收。RCA 场景中三个实际 BasicAgent 用模型桩读取日志、表结构和代码，核对了订单故障线索与健康端点对照。已重跑共享 MCP 目录的成员级审批隔离。 | 远端沙箱隔离、真实事故归因和 Code Mode 收益需实际后端和业务轨迹。 |

## 2026-12-01 本地复核

| 登记项 | 本地验证与修复 | 剩余验收条件 |
| --- | --- | --- |
| A03 | 用三条合成请求回放决策模型和 Qwen 的路由结果。修复升级阈值非法时未在入口报错，以及退避期间取消后仍再次调用模型的问题。 [路由评测回归](../../example/decision/routing_eval/replay_test.go) | 用人工标注的业务请求和候选服务实测错路由、承接率和 P95。 |
| A05、A06、A07、A15、Q05、Q08 | 本地 Qwen/A2A 跑通挂起、补答和续跑。用兼容 HTTP 流复现结束帧与用量帧分开时结束原因丢失，修复多片聚合并核对逐词元概率。 [HTTP 回归](../../agent_v2/thinking_replay_http_test.go) · [流式聚合](../../agent_v2/stream_fallback_test.go) | 真服务的推理变体、计费、上下文清理、隐藏 token 和签名缓存仍需各自的供应商。Q05 的消息类型演进取决于具体内容块需求。 |
| A02、A09、Q27 | 本地重跑旧 Redis 键迁移和 Plan Web 挂起续跑。SQLite 上三个 AG-UI HTTP 服务验证断线重连、旧版本缺失返回 409、恢复后只执行旧分支。修复按 owner 查询时 404 可被代理缓存的问题。 [运行回执](../../sql/agui_run_store_test.go) · [挂起版本](../../sql/agui_workflow_version_test.go) | 发布候选 CI、目标入口鉴权及代理需要目标环境。通用状态迁移仍需真实的新旧状态结构。 |
| Q01、Q11、Q14 | 沙箱工具在构造时拒绝空后端，在派发前检查取消；桩验证执行中的取消能传回。用共享 MCP 目录重跑跨成员检索、审批及工具派发隔离。 [沙箱回归](../../sandbox/tool_test.go) · [成员策略](../../agent_v2/tool_search_member_policy_test.go) | 沙箱运行时的隔离和远端终止需实际后端。默认审批和 Code Mode 可执行范围需应用策略。 |
| Q12、Q13 | SQLite 重跑进程退出接手和历史写入确认丢失。修复可恢复历史把批末旧提交标记误认为本批回执的问题，覆盖过期游标和同标记前有新正文的批次。 [历史回归](../../agent_v2/history_recovery_internal_test.go) | 外部副作用的重放契约、任务预算，以及放弃任务的原话保留范围需应用决定。 |
| Q06、Q17、Q18 | Q06 的指标、调用链和变更关联已有本地桩记录。本轮重跑 SQLite 转存保留期，以及固定图和 Plan 的三个对照任务。 [既有 RCA 探针记录](../description/three-way-comparison/backlog-review-20261127.md#q06--故障分析-rca) · [转存](../../sql/microcompact_retention_test.go) · [规划对照](../../example/decision/trajectory_eval/plan_comparison_test.go) | RCA 准确率需要标注事故；数据保留和索引需要部署负载；Plan、Reflect 的接管门槛需要任务评分和人审标准。 |

## 已关闭及归并去向

- **A05 已关闭。** OnePaaS 上的 Qwen 已通过 A2A 工具互通、流式 artifact、远端挂起补答，以及编排、Skill Action、工具审批和存档恢复。[A05 真模型实测](backlog-audit.md#2026-12-03-a05-onepaas-补验) · [12 月 9 日复测](backlog-audit.md#2026-12-09-非-claude-待办复核)

11 月行业调研已通过 `5d29a77` 合入 `test`。11 月 27 日的复核记录保留了当时 7 项验收的本地证据和 11 项设计的取舍依据。[本地验证与设计建议](../description/three-way-comparison/backlog-review-20261127.md)

- **Q05、Q11、Q13 已决。** 消息沿用 `schema.Message`，审批由宿主针对实际调用决定。待写历史可以恢复，送模只取已提交内容。应用留存和导出条件归 Q17。[10 项设计决定及本地验证](../description/three-way-comparison/design-decisions-20261201.md) · [Q13 决策与回归](../description/three-way-comparison/conversation-history.md#q13-提交投影和待写恢复)

- **Q21 已关闭。** 共享任务凭已保存的终态记录继续清档和历史收尾。进程内 TTL/LRU 及可捕获的初次 Run 异常退出保留补写入口。缺少终态证据时保留仍可定位的任务和历史。[历史收尾复核](backlog-audit.md#悬空工具调用历史收尾--test-e185749)

- **Q22 已关闭。** Agent 与编排钩子链逐跳采纳本次执行的上下文，复现与回归见[台账](backlog-audit.md#2026-11-24-钩子链上下文隔离)。

- **本批关闭 A18、Q02、Q03、Q07、Q09、Q10、Q15、Q16、Q19、Q20、Q23、Q24、Q25。** 包括行为修复、历史长键验收及设计决定。旧模型候选的联网验收并入 A05、A07。[逐项结果](backlog-audit.md#2026-11-24-本地待办续做)

- A08、A10、A11、A13、A14、A17 已完成。覆盖重试与历史、MySQL 与 PostgreSQL 数值过滤、父子续跑与取消、工具分类和工具调用 ID。[实测及回归入口](backlog-audit.md#2026-11-24-本地验收)

- **A16、C18 和 Q17 的查询子项已完成。** 独立成员各自保留回复历史。Handoff 可按来源限制目标并按次暂停新转交。摘要边界后的前文按批量 ID 查重。[回归与数据库实测](backlog-audit.md#2026-11-23-历史归属转交策略与晚到前文)

- **失败用量、评测逐轮记录和 Folio 式恢复**已在 `bb3749c` 合入。**ISSUE-100** 已在 `7ebad49` 修复。[失败用量回归](../../observability/failed_usage_test.go) · [轨迹记录回归](../../example/decision/trajectory_eval/records_test.go) · [上下文恢复](../v2/context-recovery.md) · [ISSUE-100](../issue/issue-100-history-compaction-concurrent.md)
- **A04 已完成。** 2026-11-18 使用 `gpt-5.4-mini` 验收 Chat Completions 和 Responses，两种 API 的流式与工具调用共四项均通过。 [实测结果](../description/smoke-test-recipes.md#2026-11-18-实测结果)
- **AgentDock 对照发现的七项缺陷已修。** 涵盖同存档实例互斥、Plan Web 断线、同批检索（Q26）、A2A 补答、后台结果、同名调用统计和 Redis 空 namespace（Q17 的子项）。 [逐项回归](backlog-audit.md#2026-11-20-agentdock-对照修复)

- **C17 已实现。** 分类、采样路由、评估和反馈可按模型用途分组，结构化请求在 chat span 记录输出类型。回归覆盖同名模型、推理失败、原生格式、框架 schema 及业务同名工具。 [可观测性](../v2/observability.md#23-属性) · [跨层回归](../../observability/inference_test.go)

- **C16 已实现。** 固定前驱可跨超步汇合，已触发的收尾节点等普通工作排空后执行。SQLite 回归覆盖子图两次挂起、原地址续跑、等待实例的私有输入、已完成成员只执行一次和清档。 [调度用法](../v2/channel-engine.md#46-固定前驱汇合与收尾节点) · [跨层回归](../../sql/graph_schedule_test.go)

- **C15 已实现。** 自研 Agent 可用 `EnterResume` 校验独立续跑请求并保留原会话审批。低阶图嵌套时上下文绑定子会话，回归覆盖原提问续跑、完成记录重放、历史归属和清档。 [自研入口](../v2/usage-guide.md#自研-agent-的续跑) · [跨层回归](../../agent_v2/custom_nested_graph_test.go)

- **C14 已实现。** A2A human gate 在旧任务失败、被拒绝或取消后重发原始请求时带上旧任务引用。冷续跑恢复引用，新问题使用新任务身份。 [重发契约](../v2/a2a.md#远端终局后的原请求重发) · [跨层回归](../../a2a/gate_task_reference_test.go)

- **C13 已实现。** 普通慢工具可在有明确身份的子调用中转后台。存档恢复句柄，同一管理器可返回终态及附件。管理器丢失时报告找不到，工具账仍阻止已转后台的调用重跑。 [慢工具](../v2/background-tasks.md) · [跨层回归](../../agent_v2/background_task_nested_test.go)

- **C12 已实现。** 历史查询先检查本次请求授权，再读取当前成员的服务端会话摘录。便签按认证 Owner 和写入者分区，经业务审批写入并可在摘要后按需读取。 [用法](../v2/self-tracking.md#c12-使用方法) · [历史跨层回归](../../agui/history_search_test.go) · [便签跨层回归](../../agent_v2/note_tools_integration_test.go)

- **C11 已实现。** Skill 增加可选递归发现和原子重载，启用时执行绑定目录快照并校验续跑版本。`tool_search` 可限制任务内累计解锁。工作流和分发通过现有编排及内存 SkillBox 接入。 [Skill 用法](../v2/skill.md#文件目录与热重载) · [目录跨层回归](../../agent_v2/skill_reload_test.go) · [额度跨层回归](../../agent_v2/tool_search_limit_test.go)

- **C10 已实现。** 已完成的候选可按配置退回 supervisor。跨层回归覆盖历史接力、挂起续跑和只写一次。诊断按注册名报告有工具要求的候选漏配。 [用法](../v2/handoff.md#81-确定性退回) · [退回回归](../../agent_v2/handoff_return_test.go) · [诊断回归](../../agent_v2/handoff_diagnostic_test.go)

- **C09 已实现。** SQL Store 可按表启用 TTL，旧行保持永久。Get、Search、ListNamespaces 和 Batch 使用数据库时钟检查可见性，显式清扫只清当前 Store 表。 [用法](../v2/store.md#342-sql-store-ttl) · [跨层回归](../../sql/store_ttl_test.go)

- **C08 已实现。** 支持按供应商返回的标签词元概率校准 LLM 路由置信度。跨层回归覆盖校准后的门槛判定、元数据缺失和普通 classifier 的接手。真实业务校准和接管门槛由 A03 验收。 [用法](../v2/route-decider.md#48-校准-llm-路由的置信度) · [跨层回归](../../decision/llm_route_decider_test.go)

- **C07 已实现。** AG-UI 能按存档或线上消息身份准备编辑与重生分支。原会话保留，分支读取服务端前缀。SQLite 回归覆盖 BasicAgent 流式入口、媒体回放与工具实例映射。 [用法](../v2/agui.md#历史分叉与消息寻址) · [跨层回归](../../sql/agui_history_fork_test.go)

- **C05 已实现。** GraphAgent 可为每次 Run 或 Resume 添加断点。在原边界继续后按新配置停下，经 SQLite 重连仍以当前中断 ID 寻址。 [用法](../v2/execution-control.md#11-用法) · [跨层回归](../../sql/agui_breakpoint_test.go)

- **C04 已实现。** 节点空闲预算按进度续期，固定时限与调用方期限继续约束尝试。回归覆盖嵌套流、重试预算、超时后迟到结果及子图存档恢复。 [节点时限](../v2/execution-control.md#22-固定时限空闲时限与取消) · [跨层回归](../../agent_v2/node_idle_timeout_test.go)

- **C03 已实现。** AG-UI 和 A2A 的断点挂起包含 before、after 与图 namespace，继续时核对当轮中断 ID。回归覆盖同名子图、同边界双向命中、旧地址、同批提问和共享会话重连。 [AG-UI](../v2/agui.md#声明式断点) · [A2A](../v2/a2a.md#声明式断点)

- **C02 已实现。** MCP 图片和音频跟随原工具结果，Anthropic 与 OpenAI Responses 使用原生图片块，适用的 Chat Completions 模型按需接收图片或音频。BasicAgent 回归覆盖同批配对、结构化大整数、序列化续跑及附件清理。 [用法](../v2/mcp.md#10-工具结果的图片和音频) · [模型请求](../../mcp/tool_media_test.go) · [存档续跑](../../mcp/tool_media_resume_test.go)

- **C01 已实现。** MCP 客户端可独立订阅服务端通知，并按流游标接回握手或工具响应。Hub 回归确认写操作只执行一次，旧会话的迟到失败只影响原调用。 [用法](../v2/mcp.md#9-sse-推送与续订) · [传输回归](../../mcp/http_sse_test.go) · [会话并发回归](../../mcp/http_sse_lifecycle_test.go)

- **C06 已实现。** Anthropic 客户端可按需清理旧工具结果和 thinking。HTTP/SSE 回归覆盖请求合成、清理统计解析和签名回放，并核对了缓存请求选项。真实服务验收归 A06。 [用法](../v2/model-adaptation.md#51-默认请求与选项) · [回归](../../model/anthropic/context_editing_test.go)

- **D05、D07 已修。** AG-UI 的慢页能跨轮询窗口继续读取和派发。Redis 旧档迁移识别 JSON 对非法 UTF-8 的替换，保留原始元数据和索引。 [回归与关闭记录](backlog-audit.md#2026-11-18-剩余缺陷修复)

- **D06、D11、D08、D10 已修。** 写档保留调用方输入，确认整任务收尾后回收审批规则，Handoff 共享历史只在直接候选调用生效，批量写档按 namespace 字节序停止在首个错误。 [回归与关闭记录](backlog-audit.md#2026-11-17-四项缺陷修复)

- **终局扇出与跨分区清档已修。** `0f72f6b` 保留终局失败和图身份冲突两条错误链，封存本层存档并保留冲突子档。`0588906` 把续跑绑定到实际分区，由后端原子核对清档范围。取得清档清单后出现新后代时，整次删除被拒绝。 [扇出回归](../../agent_v2/terminal_checkpoint_conflict_test.go) · [分区回归](../../agent_v2/graph_checkpoint_late_backend_test.go) · [条件清档回归](../../sql/checkpointer_atomic_graph_test.go)
- **持久 Resume 准入已完成。** `0588906` 在派发节点之前领取存档世代。根档封存与 AG-UI 会话解绑都失败时，新请求或直接 Resume 都不能重复执行旧写入。Sync 和 Async 的子图过程档也有回归。合并态 `make test` 四个模块通过，`make cover` 的 10 个核心包达标，总覆盖率 88.2%。 [双失败回归](../../sql/agui_terminal_conflict_test.go) · [过程档回归](../../compose_v2/checkpoint_resume_test.go) · [本轮核验](backlog-audit.md#2026-11-17-合入-test-后的核验)
- **A12 已修。** 错误树中的中断按分支顺序公开及落档，合法问题可全部续跑，非法叶子终止本批。聚合结果有独立的问题副本。 [回归](../../compose_v2/interrupt_fanout_regression_test.go)
- **新任务准入和流式 fallback 已修。** 同 RunID 的可续档受任务登记保护。流预读有限，选中流的长限流影响后续请求，旧流的结束不会解除本次熔断。 [新任务回归](../../agent_v2/fresh_run_checkpoint_test.go) · [流式回归](../../fallback/stream_regression_test.go)
- **D01、D02、D21 已修。** AG-UI 阻止迟到的新 Run 重复执行，撤回后丢弃同一模型调用的迟到工具事件，跨历史分区的替换在原历史库收尾且可补偿。 [复核台账](backlog-audit.md#最近复审发布与设计入口)
- **D04、D09 已修。** Redis 清档复用已有权限并在写入前完成核对。AG-UI 和 A2A 共用运行结果分类，分别返回协议错误码与安全正文。 [复核台账](backlog-audit.md#最近复审发布与设计入口)
- OTel 错误正文脱敏与截断、fallback 首片段前切换、显式后台子 Agent 的跨进程恢复、离线路由回放和 PostgreSQL/MySQL CI 接入均有源码与回归依据。目标 CI 和业务数据的验收仍在 A02、A03。 [关闭依据](backlog-audit.md#最近复审发布与设计入口)
- **A01 已关闭。** AG-UI 展示定稿、AutoCompact 答复归属和摘要审批视图的合并态跨层回归通过。旧存档首次续跑遇到可重试错误后仍能继续，摘要按新问题重新确认，业务答复继续按原 ID 使用。四模块 `make test` 和 `make cover` 通过，核心包合并覆盖率 88.5%。 [验证记录](backlog-audit.md#最近复审发布与设计入口) · [升级约定](../release/next.md)
- ISSUE-48 与 ISSUE-64 同属子图接入。ISSUE-52 相关的 OpenAI 验收已随 A04 完成，其他外部测试归 A02、A05、A06。ISSUE-93、97、98 和 99 的现存范围及去向见[编号台账](backlog-audit.md#issue-6599-逐号核验)。
