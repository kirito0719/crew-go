# 下一版升级说明

## 工具审批与挂起任务

1. **切换前检查未完成调用。** 在原版本收尾仍需派发却缺少工具声明摘要或读写权限记录的旧任务。`run_skill_action` 还要能识别选中的 skill 和 action。已完成的工具回执可重放。回退前由新版收尾新版挂起的工具任务。`d09ef88` 无法接管带读写标记的调用账，更早的 `7c3327b` 缺少相应校验。[存档升级与回退](../v2/checkpoint.md#43-graphid-防串台)
2. **发布时固定工具声明。** 仍需派发的业务工具若改变说明、输入 schema 或读写权限，`BasicAgent` 恢复预检会在整批派发前返回 `compose_v2.ErrGraphIDConflict`，保留原问题。`ApprovalAuto` 和已获批准的调用也要通过校验。恢复原工具声明和权限后可按原问题 ID 续跑。若只改变闭包、下游地址、审批策略或中间件的业务语义，应同步更新 `compose_v2.WithCheckpointRevisionCtx` 使用的版本。显式放弃并重开前先核对下游副作用和幂等键。[工具声明和参数](../v2/usage-guide.md#工具声明和参数)
3. **检查工具中间件。** 将改名逻辑移到 `OnToolStart`，中间件调用 `next` 时改名会得到 `invalid_arguments`。中间件提问有了独立相位，升级前先在原版本处理这类待答任务。若同步工具体已完成，恢复后仍需保留中间件来确认已落档的端点回执。[中间件](../v2/usage-guide.md#包装工具调用观测--短路--挂起)
4. **调整参数解码。** `schema.FunctionCall.ParseArguments` 接受单个 JSON 对象，嵌套数字也保留为 `json.Number`。检查审批策略、中间件和工具里的 `v.(float64)`，标识符可取 `n.String()`，整数可用 `n.Int64()` 并处理转换错误。自定义 SkillBox 需在 `ListSkillActions` 列出可调动作及其声明。[Skill action](../v2/skill.md)
5. **核对长期授权范围。** `approve_always` 只匹配相同指纹。`WithApprovalScope` 返回的空串和控制字符均按原值比较，不再有代表整工具授权的特殊指纹。确需跨指纹授权时显式选择 `approve_always_tool`。两档都受任务、agent 实例、工具声明、作用域和读写权限限制。跨 Resume 复用需传 `WithResumeSession`，规则不写入存档。[审批与撤销](../v2/execution-control.md)

### 存档与历史

- **SQLite 分块需显式启用。** 同表进程统一配置 `WithSQLiteCheckpointChunks()`。已启用分块的部署也要在切换时重新运行 `Checkpointer.Setup`，以原子更新两条清理触发器。已有整档可读。回退前先由新版收尾分块任务，旧读者无法解释分块指针。[配置、备份与回退](../v2/checkpoint-storage-profile.md#启用与回退)
- **核对 SQLite 存档身份。** 整档和分块模式读取、领取时都会拒绝正文身份与槽键不符的档，写入时会拒绝非法 UTF-8 身份字段。要在同一图身份下从空槽续跑，可以用 `compose_v2.WithResumeFrom` 指定合法的可续快照，保留原任务身份。请勿只改表中的会话或路径。SQLite 存档和租约拒绝使用转码后会改变的键，遇到旧档身份异常时先核对原始记录。枚举和清理保留集合遇到非 TEXT 或不能无损往返的键时会报错。
- **复查 SQLite 存档写入成本。** 整档与分块都会在提交前核对主行。分块仍只写变化的块，写后重新核对所有块，避免同一连接的增量 BLOB 写漏检。升级无需转换存档格式。已使用自定义扩展写块的部署应先检查旧档可读性。`GOMAXPROCS` 大于 1 时，分块档会并行计算摘要。自管表请确认主行正文为 TEXT、块正文为 BLOB，状态、版本和创建时间为 INTEGER，主行元数据与正文一致。遇到类型或字段不符的旧档，先核对备份再恢复。[核验与冷读](../v2/checkpoint-storage-profile.md#第六轮复核)
- **核对嵌套续租开销。** 实现 `TaskLeaseProvider` 的共享后端在嵌套登记和非默认的图、节点启动钩子返回后，会同步核对同任务的各层活跃租约。评估高并发执行时的后端访问成本。明确失租会阻止执行并取消相应持有者。[共享存档的任务租约](../v2/checkpoint.md#61-共享存档的任务租约)

- **升级到 Schema 27 前**，检查挂起或失败的图存档。旧版 `DeferredSends` 若仍有实际投递，先在原版本完成该任务，或在业务确认放弃后显式终止。旧档缺少 `deferred_send_min`，新版会返回 `compose_v2.ErrCheckpointNotResumable` 并保留原档。不要用待验队列自行补填下限。没有延迟投递或只含空目标、`EndNode` 的旧档不受这项限制。
- **显式续跑请传完整快照。** 目标仍有待办或两侧共用非空 `Epoch` 时，删减活动帧、待答问题或其他进度会导致拒绝。请重新读取目标档，用寻址答案续跑。自定义后端在领取和条件删除时也要核对完整内容。[快照与恢复](../v2/checkpoint.md#快照与恢复的边界)
- **检查 UTF-8 编码。** 图节点 ID、通道名、落档的 `string` 通道值和实际接手的 Handoff 成员名都要能原样通过 JSON。模型和钩子提供的工具名及参数也要使用有效 UTF-8。已有存档若曾把非法字节替换成 `U+FFFD`，请对照原始业务记录核实目标。
- 自定义 Checkpointer 须用整数保存 `deferred_send_min`，并把投递的发出者、目标实例、私有输入、已完成成员和后继完整往返。上线前运行 [RunCheckpointerTests](../../compose_v2/checkpointer_conformance/conformance.go)。回退前先用新版处理仍含延迟投递的任务，旧版无法核对下限。[部分提交和延迟投递](../v2/checkpoint.md#部分提交和延迟投递)
- 顺序复用 `ChannelManager` 新开任务时，旧问题、步骤回执、待投递项和访问计数会清空，业务通道值保留。需要继续原进度时用存档恢复。需要独立数据时为每次运行创建新管理器。

- **Schema 26** 新增 `instance_high_water`，保存当前图已发出的最大动态实例序号。自定义 Checkpointer 须完整往返这个整数，不要经 `float64` 中转。旧档能从调度队列找回仍在场的实例号，已离队的实例号无法反推。升级前在原版本收尾仍可能重复投递的 `SendFrom` 任务，回退前在新版完成这类任务，避免旧版丢弃序号。[存档字段](../v2/checkpoint.md#动态实例序号)
- `compose_v2.InstanceFanoutIndex` 的下标类型由 `int` 改为 `int64`，直接传给 `JoinFanoutNS`，格式化时用 `strconv.FormatInt(index, 10)`。旧版将超出 31 位的编号压缩为哈希，新版使用完整下标。旧档若仍含这类编号，恢复返回 `compose_v2.ErrCheckpointNotResumable`，由旧版收尾。
- 任务 ID、图 namespace、节点 ID、实例 ID、工具名、工具调用 ID 或自定义分域含 NUL 字节时，升级前先在原版本处理挂起任务。含 NUL 节点名的图会更换图身份，拒绝接管旧档。普通位置沿用原有问题 ID。含逗号的节点名也能区分断点成员边界。[中断寻址](../v2/hitl-resume.md#3-askquery--interruptid-稳定寻址)
- 自定义多层 `WithNodeStateSealed` 或 `EnterPhase` 若使用 `tool`、`tool_memo`、`handover`、`model_hook`、`turn_gate`、`tool_hook`、`tool_middleware`、`approval_heuristic` 或 `approval_ask` 作为父层名称，请在切换版本前收尾这些任务。能拼成框架复合分域的路径会更换私有态键，旧步骤记录可能无法命中。普通工具名无需改名，已用旧版 `entry` 工具的[挂起档](../../agent_v2/testdata/endpoint_after_next_v25.json)验证回执重放。
- 返回的中断、`ChannelManager.Snapshot` 和 `Restore` 各自持有挂起问题的副本。节点私有态字节也在导出及恢复时复制。提交给内存后端后，快照内容与读回的存档仍按只读方式使用。[存档](../v2/checkpoint.md)
- 同一历史库只配置一层 `NewRecoverableHistoryStore`。直接叠加不同配置会 panic。待写库的 `Search` 必须能看到已发布的前驱批次，查询失败时新批次尚未入队。以 `ErrHistoryWritePending` 判断批次已入队等待补写。[历史恢复](../v2/usage-guide.md#恢复关键历史写入)

## 流式调用与回执

- 消费 `schema.StreamReader` 时，以 `Recv` 实际交付的终态为准。即使 `ReadAhead` 已预读到队尾，在终态交付前 `Close` 仍会取消流。缓冲片段可以继续读出，最终返回 `schema.ErrStreamCanceled`。`BasicAgent` 不会派发未完成答复里的工具。[流式结算](../v2/hooks-and-streaming.md)
- 工具成功但没有正文时要返回明确的成功结果。工具返回 `(nil, nil)` 时，`Toolkit.Call` 返回 `tool.ErrCodeInternal` 失败结果，Go error 仍为 nil。接入方还需检查 `Result.Success` 和 `Result.Error`。同步 MCP 调用可返回空内容数组或结构化对象，响应含 `task` 字段时会失败，即使同时带有正文。回执不明时先核对下游状态，再决定是否重试。[工具回执](../v2/hooks-and-streaming.md)
- 需要限制共享网关的并发请求时，在同一进程内复用一个 [`iolimit.Limiter`](../../iolimit/limit.go)，仅包住实际 I/O。应用自行接入，跨副本配额仍由网关或业务层管理。[接入示例](../v2/usage-guide.md#工具执行并发)

## 部署前

- 沙箱后端将 `ExecResult.ExitCode` 从 `int` 改为 `*int`。能取得退出码时传入其地址，未知时保留 nil。消费工具文本的代码需要识别边界标签内的状态行，包括 `[exit 0]` 和 `[exit unknown]`。[沙箱输出](../v2/sandbox.md)
- 自定义 Reflect evaluator 声明 `goal_matched` 时请返回布尔值。显式 null 和字符串现在按未达标处理，纯文本 evaluator 仍可省略该字段。[评估规则](../v2/orchestration-patterns.md)

- 嵌套调用挂起时可保存已入队的历史输入快照，BasicAgent 使用前言实际写入的版本。续跑在原历史分区回查并补写缺失记录，已有记录保持一份。旧档仍沿用原有的输入结算标记。[历史契约](../description/three-way-comparison/conversation-history.md)

- 内置 Agent 和编排钩子链按回调采纳上下文。后续钩子沿用当前执行范围，仍可接收由前一跳合法派生的应用值和环境。自定义组合钩子可调用 `compose_v2.CallHook` 应用同一规则。[钩子契约](../v2/hooks.md)

- `AgentAsTool` 的模型侧失败使用框架通用文案和明确的路由未决提示。业务可通过 `WithAgentToolErrorMapper` 提供可公开的错误信息。[用法](../v2/usage-guide.md#子-agent-的工具错误)
- `WithToolFilter` 同时约束业务工具绑定和渐进检索。BasicAgent 的软降落轮中，超出预算的工具调用跳过工具钩子，历史仍记录结果。[工具检索](../v2/toolsearch.md) · [钩子协议](../v2/hooks.md)

- 自行构建工具图时，用 `BasicAgentBuilder.WithToolCategoryLookup` 绑定该图的分类查询。原先从 ctx 设置和读取查询的调用方改在构建时提供函数。使用 BasicAgent 注册工具时由框架绑定。[工具观测](../v2/observability.md)
- Schema 25 保存子调用的独立完成结果。旧版挂起的嵌套 agent 通过父图补答。尤其是跨分区的旧静态成员，其存档可能缺少可识别父调用的字段。回退前处理新版已完成、仍等待父图领取的子槽。[子调用存档](../v2/checkpoint.md#独立完成的子调用)
- 自定义模型和模型钩子应返回有效 UTF-8 工具调用 ID。旧挂起档若已将非法字节替换为 `�`，受影响的调用可能再次提问，可按新问题的 ID 作答。[HITL 协议](../v2/hitl-resume.md)

- 使用 SQL 会话历史时，先排空所有写入同一历史表的旧进程及在途事务，再运行新版 `HistoryStore.Setup` 并统一切换。普通追加与条件追加都要先取得同会话的写锁。直接写表的生产者也需遵守该协议。旧历史可直接读取，旧摘要会从原文重建。[ISSUE-100](../issue/issue-100-history-compaction-concurrent.md)
- 根模块与三个子模块要求 Go 1.26.0 或更高版本。仓库工具链与 GitLab CI 使用 Go 1.26.4。
- 对共用同一 Redis 或 SQL 存档域的进程，先停旧副本，再启动新版。新版用任务租约协调执行、续跑和清档。 [任务租约](../v2/checkpoint.md#61-共享存档的任务租约)
- 恢复执行前会写入 `CPStatusResuming`。回退前让新版处理或显式放弃这类存档，旧版本可以按遗留 frontier 再次执行。自定义 Checkpointer 需要实现原子 `ClaimResume` 和带条件的 `DeleteSubtree`。 [持久准入](../v2/checkpoint.md#持久续跑准入)
- 新版恢复要求带版本的图存档身份。切换前让旧版处理仍在途的任务，或显式放弃，再统一切换读写版本。旧档可以读取和导出。回退前由新版处理新版产生的待答档。 [存档身份](../v2/checkpoint.md#43-graphid-防串台)
- 新建路由升级链时给每个 `WithRouteDecider` 档位使用稳定名称。 [路由决策](../v2/route-decider.md)
- 使用 `SendDirective.Input` 的部署应统一 Checkpoint 的读写版本。Schema 19 增加 `frontier_inputs` 和 `deferred_sends[].input`，缺少这两个字段的旧存档仍可读取。旧进程读取新存档会忽略这些字段，回退前先处理挂起的私有投递。 [存档结构](../v2/checkpoint.md)
- Schema 23 将 AutoCompact 审批绑定到本次摘要调用和实际送模视图。经过图身份校验后，未绑定的旧摘要审批会重新提问，业务提问沿用原 ID。 [摘要提问](../v2/context-compaction.md#压缩结果的复用单次-run-内的备忘与跨-run-的压缩边界)
- Schema 24 保存固定前驱的到达记录与收尾队列。为在途图新增调度声明前，先用原图处理挂起任务。回退前，由支持 Schema 24 的版本处理使用这两项调度能力的存档。 [调度契约](../v2/channel-engine.md#46-固定前驱汇合与收尾节点)
- 旧工具账已登记展示但未记录展示方式时，AG-UI 续跑向前端发送空正文，模型与历史沿用存档中的定稿结果。 [AG-UI 事件映射](../v2/agui.md)
- A2A 使用 `a2a-go/v2 v2.7.0`。新版服务端要求请求携带 `A2A-Version: 1.0`。`server.Card` 默认声明 `text/plain` 和 `application/json`，按 `text` 匹配名片的客户端需更新。自装配服务端应按请求 owner 隔离任务读取、列表与重订阅。旧挂起档缺少答复投递状态时，续跑需能读取远端任务做对账。 [A2A 接入](../v2/a2a.md)
- MCP stdio 通过 `WithStdioEnvAllowlist` 选择继承变量，服务明确需要的凭据也可用 `WithStdioEnv` 提供。 [MCP](../v2/mcp.md)

## 迁移现有 SQL 表

以下语句使用默认表名 `crew_store`、`crew_checkpoint`。自定义表名按应用的配置替换。自定义 Checkpointer 表可用相同配置的 `Checkpointer.Setup` 建租约表，长表名的租约表名由框架派生。身份列按字节比较。先停写并备份，再执行迁移和读写验证。MySQL 旧排序规则已经合并的键只能从应用数据或备份核对。

使用 SQL 共享 AG-UI 会话的部署重跑 `AGUISessionStore.Setup`，创建独立的取消补偿轮询租约表。 [持久化取消补偿](../v2/agui.md#持久化取消补偿)

### PostgreSQL

升级 SQL Store 的读取端和写入端时，先运行新版 `Store.Setup`。自行管理表结构的部署需先增加可空、无默认值的 `value_raw TEXT` 列。所有读写实例都升级后再写含 NUL 的值。回退前应先迁出这类记录，旧客户端只识别 `value` 列。[存储格式与升级条件](../v2/store.md)

```sql
ALTER TABLE crew_store
    ALTER COLUMN ns TYPE TEXT COLLATE "C",
    ALTER COLUMN data_key TYPE TEXT COLLATE "C";

ALTER TABLE crew_checkpoint
    ALTER COLUMN sid TYPE TEXT COLLATE "C",
    ALTER COLUMN ns TYPE TEXT COLLATE "C",
    ALTER COLUMN parent_ns TYPE TEXT COLLATE "C",
    ALTER COLUMN graph_id TYPE TEXT COLLATE "C";

CREATE TABLE IF NOT EXISTS crew_checkpoint_task_lease (
    sid TEXT COLLATE "C" NOT NULL PRIMARY KEY,
    owner_token TEXT COLLATE "C" NOT NULL,
    expires_at BIGINT NOT NULL
);
```

迁移后重建应用连接池，清除旧连接缓存的预编译语句。连接复用时第一次查询可能返回 SQLSTATE `0A000`。

### MySQL

```sql
ALTER TABLE crew_store
    MODIFY ns VARBINARY(2048) NOT NULL,
    MODIFY data_key VARBINARY(1020) NOT NULL;

ALTER TABLE crew_checkpoint
    MODIFY sid VARBINARY(1020) NOT NULL,
    MODIFY ns VARBINARY(2048) NOT NULL,
    MODIFY parent_ns VARBINARY(2048) NOT NULL DEFAULT '',
    MODIFY graph_id VARBINARY(1020) NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS crew_checkpoint_task_lease (
    sid VARBINARY(1020) NOT NULL PRIMARY KEY,
    owner_token VARBINARY(64) NOT NULL,
    expires_at BIGINT NOT NULL
) ENGINE=InnoDB;
```

已有索引的 MySQL 表直接执行上述迁移。新表可用 `Setup` 建表、索引和租约表。迁移后用只差大小写或尾随空格的键验证隔离。

### SQLite

已有 Checkpointer 数据库重跑 `Checkpointer.Setup`，创建任务租约表。存档表的身份列沿用 SQLite 默认的 `BINARY` 排序规则。

### 启用 SQL Store TTL

PostgreSQL、MySQL 和 SQLite 用 `sql.NewTTLStore` 按表启用。部署时先对此表运行 `Setup`，
增加可空的 `expires_at_ms` 列和索引，旧行计为永久。随后统一切换该表的读写入口，再开始写带期限的条目。
回退前确认需要保留与清扫的行，普通 SQL Store 会读取表中仍存在的行。 [SQL Store TTL](../v2/store.md#342-sql-store-ttl)

## 迁移现有 Redis 存档

Redis Checkpointer 将任务 ID 编为独立的 base64url 键段，namespace 及三个枚举索引沿用原值。
已有存档的部署先停止同一 Redis 前缀下的所有存档读写者并备份，再对每个使用中的前缀构造
`redis.NewCheckpointer` 并调用 `(*Checkpointer).MigrateLegacyKeys(ctx)`。迁移成功后启动新版，
查询已有挂起项并验证续跑。迁移中断后可重试，已迁移的记录会跳过。
如果 Redis 元数据里的旧 GraphID 含非法 UTF-8 字节，迁移按旧写入器的 JSON 编码核对 payload，原样移动元数据。字面 U+FFFD 与非法字节产生的 JSON 转义各有不同编码。
旧数据的记录归属或元数据不一致时，
按错误中的任务与 namespace 核对备份后再继续。旧格式已经覆盖的内容只能从备份或应用数据恢复。
需要回退时使用迁移前的备份。
会话记录、任务租约及 Store 数据沿用原键。 [Redis Checkpointer](../../redis/checkpointer_migration.go)

## 发布检查

确认 GitLab pipeline 中 `test-postgres` 和 `test-mysql` 的结果。两个 Job 分别使用 PostgreSQL 16.9、MySQL 8.0.35，覆盖 Store、Checkpointer、HistoryStore、租约和放弃与续跑竞争。 [GitLab CI](../../.gitlab-ci.yml)

真实模型的验证命令见 [冒烟测试速查](../description/smoke-test-recipes.md)。Qwen 优先使用 OnePaaS 网关的 `PAAS_API_KEY` 和 `PAAS_BASE_URL`，核对百炼直连时使用 `QWEN_API_KEY`。Claude 使用 `ANTHROPIC_API_KEY`。Claude 的计费分类需要一次真实的计费拒绝才有观测结果。

## 应用接入

- Plan Web 可配置共享 Redis，支持跨副本续跑、会话状态查询、删除和完成即清理。 [Plan Web](../issue/issue-90-plan-chat-web-lifecycle-prod.md)
- 外部文本函数可用 `agent_v2.NewAgentFunc` 加入编排。配置存档后，失败或取消的函数可能重跑，外部副作用需保持幂等。 [外部 Agent](../issue/issue-91-external-agent-adapter.md)
- Skill 的核心流程留在 `SKILL.md`，详细资料放在参考文件，激活后按预算自动读取或由模型按需读取。 [Skill 参考文档](../v2/skill.md#按需读取参考文档)
- AG-UI 用户媒体按模型适配器支持的格式透传。配置共享 SQL 会话后，审批可跨实例续跑，重连可查询当前挂起项。 [AG-UI](../v2/agui.md#共享会话)
- A2A JSON-RPC 默认传输按 HTTP 状态识别 `GetTask` 的 401/403，首次答复可发出，已经开始投递的答复在无法对账时保留挂起。 [A2A](../v2/a2a.md)
