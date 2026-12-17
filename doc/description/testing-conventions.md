# 测试规约

> 默认测试必过，集成测试按环境运行。新增 API 配套测试，黑盒或白盒按测试对象决定。
>
> 来源：ISSUE-52 测试与 CI 流程缺口梳理。

## 1. 单元测试 vs 集成测试

| 维度 | 单元测试 | 集成测试 |
|---|---|---|
| 位置 | 各包内默认编译的 `*_test.go` | `example/tutorial/` 的教学用例，以及各功能对应的集成用例 |
| 依赖 | 手写 stub、内存实现和本地服务，部分用例监听本地端口 | 真模型或其他外部服务，按用例提供凭据和服务地址 |
| 触发 | `make test` 覆盖根模块和三个子模块，根目录 `go test ./...` 仅覆盖根模块 | `make test-integration` 启用 `integration` 标签并筛选 `example/` 下匹配 `TestAdv` 的用例，其余集成用例按包运行 |
| 时间预算 | 单包毫秒~秒级 | 单条 60~300s，整体 5min+ |
| CI 角色 | [GitLab CI](../../.gitlab-ci.yml) 的必过门 | PostgreSQL 和 MySQL 由独立 job 提供测试库，其他集成用例按环境运行 |

集成测试统一加 `//go:build integration`，默认测试路径不编译这些文件。教学用例用 `make test-integration`，其中同名模式的 mock 测试也会运行。其余集成用例进入对应模块，用 `go test -tags=integration` 按包运行。

依赖真实外部服务、外部凭据或宿主预置资源的测试使用 `integration` 标签。测试自行创建的临时资源、本地 mock 服务或子进程可走默认测试路径。

### PostgreSQL 与 MySQL

GitLab 的 `test-postgres` 和 `test-mysql` 分别运行 PostgreSQL 16.9 和 MySQL 8.0.35。Checkpointer、Store、HistoryStore 一致性与租约测试在 PostgreSQL 上覆盖 pgx 的 `cache_statement`、`exec`、`simple_protocol`，在 MySQL 上覆盖 `interpolateParams` 开关两档。每个 job 另按其 DSN 跑一套放弃任务与续跑的双进程回归。

本地给对应测试设置 DSN。账号须有创建和删除表的权限，测试使用带随机前缀的表并在结束时清理。

```bash
CREW_SQL_POSTGRES_DSN='host=127.0.0.1 port=5432 user=crew_test password=crew_test dbname=crew_test sslmode=disable' \
  go -C sql test -race -tags=integration -count=1 -timeout=5m -run '^TestPostgresIntegration$' .
CREW_SQL_MYSQL_DSN='crew_test:crew_test@tcp(127.0.0.1:3306)/crew_test?parseTime=true' \
  go -C sql test -race -tags=integration -count=1 -timeout=5m -run '^TestMySQLIntegration$' .
```

### 使用 OpenAI 和 OnePaaS 跑真模型用例

教学用例、编排对照实验和 A2A 真模型冒烟支持显式选择服务。OpenAI 使用官方 Chat Completions API，读取 `OPENAI_API_KEY`，模型由 `OPENAI_SMOKE_MODEL` 指定，默认 `gpt-5.4-mini`。OnePaaS 读取独立的 `PAAS_API_KEY` 和 HTTPS 地址 `PAAS_BASE_URL`（到 API 版本前缀），模型由 `PAAS_MODEL` 指定，默认 `qwen3.8-max`。显式选定服务后，缺少配置会使测试失败。[客户端配置](../../example/internal/testllm/client.go)

示例自动加载 crew-go 根目录的 `.env`，已导出的环境变量优先。已有其他项目的可用配置时，可在测试进程中注入所选服务对应的密钥及原网关地址。Qwen 真模型验收优先显式指定 `CREW_TEST_PROVIDER=onepaas`，使用 `PAAS_API_KEY` 和 `PAAS_BASE_URL`。需要核对百炼官方端点时另跑 `CREW_TEST_PROVIDER=qwen`，使用 `QWEN_API_KEY`。直连返回 `AllocationQuota.FreeTierOnly` 时，将额度问题记在直连项下，继续通过 OnePaaS 验证 Qwen。

**真模型验收用 `make test-live`**。从仓库根目录运行，未指定服务时使用 OnePaaS。仅支持 `onepaas` 和 `openai`。以下命令分别演示全量、单项和指定服务的选跑方式，实际调用会消耗模型额度。

```bash
make test-live
CREW_LIVE_CASES=TestAdv_HandoffApprovalResume make test-live
CREW_TEST_PROVIDER=openai CREW_LIVE_CASES=TestAdv_06_HandoffAgent,TestAdv_HandoffApprovalResume make test-live
```

[验收清单](../../example/internal/livetest/main.go)包含 12 个教学场景、6 组对照评测和 1 个 [Handoff 连续恢复用例](../../example/decision/trajectory_eval/handoff_resume_live_test.go)。`CREW_LIVE_CASES` 接受以逗号分隔的完整顶层测试名，未设置或为空时运行全部。入口启用 `-count=1 -race`，覆盖 `GOFLAGS` 中的 `-run`、`-skip` 和 `-cpu`。例如，设置 `GOFLAGS=-cpu=1,2` 后，普通 Go 测试会按两个并行度分别执行，验收入口用 `-cpu=` 清空该列表。每个选中的顶层用例都要恰好启动一次并通过，且[模型客户端](../../example/internal/testllm/provider_integration.go)至少收到一次 HTTP 200。计数按顶层用例汇总，同一组内的固定对照可以不调用模型。此清单不含 A2A 等独立冒烟。

跳过用例或其子测试（`SKIP`）、缺项（`MISSING`）、顶层用例重复启动（`REPEATED`）、无终态（`INCOMPLETE`）、通过但没有成功响应记录（`NO_RESPONSE`）和失败（`FAIL`）均使命令返回非零。缺少必要配置时报告 `BLOCKED`。用例失败、没有 HTTP 200 且至少一次请求遇到传输错误、无响应或 HTTP 401、403、429 时也标为 `BLOCKED`。构建失败或测试进程异常同样返回非零。

[教学用例](../../example/tutorial/)还会核对实际执行过程。退款用例核对查单、库存、退款三步以及取消原因和唯一回执。翻译检查三份分支产出和合并结果。循环检查 Go 代码块内有可解析的非空 `sum` 函数，并核对末行整数评分与会话记录。路由检查数据库专家的答复，转交检查前台、分诊、急诊的顺序和接收回执。钩子用例用本地工具模拟网关探测，核对首个工具的目标、执行次数和生命周期。以上检查不评价译文质量，也不会执行模型生成的 Go 代码。

[顺序编排](../../example/tutorial/adv_02_sequential_agent_test.go)检查后两阶段收到的标注和原文，以及最终报告中的两条结论。[候选描述和工具路由](../../example/tutorial/adv_05_routing_checks_test.go)同时核对分类器看到的候选和专家收到的原问题。[Graph](../../example/tutorial/adv_09_graph_agent_test.go)核对准备节点的指令、助手消息角色、整数结果和父图交付。

[Plan](../../example/tutorial/adv_07_plan_agent_test.go) 只为本次 Run 保存开发计划，要求 4 到 6 步覆盖架构、开发、测试和部署。每步完成后检查专家的助手答复。[Reflect](../../example/tutorial/adv_08_reflect_agent_test.go) 核对每轮稿件、评审和改进意见，最后一稿必须得到明确的 `approved`，且父图的 `reflect_goal_matched` 为真、`reflect_rounds` 与实际轮数相同。评审用完预算时也可能返回正文，不能仅凭正文判断通过。

`make test-integration` 仍包含 mock，未指定服务时允许部分用例跳过。直接运行编排对照和连续恢复用例时，显式指定不受支持的服务会报错。仅在支持直连的教学用例和冒烟中使用 `qwen` 或 `deepseek`。

连续恢复用例在审批和选择区域时各关闭一次 SQLite，重新打开后按原问题 ID 补答。转交模型调用 1 次、专员模型调用 2 次。工具先提问、再接收答案，实际读取 1 次。送模时核对工单号、获批调用 ID、结果顺序和唯一回执，终答去掉首尾空白后应精确等于该编号。结束后该会话应无残留存档。以下命令可单独查看 Go 测试日志。

```bash
CREW_TEST_PROVIDER=onepaas go test -race -count=1 -tags=integration -v -timeout=4m -run '^TestAdv_HandoffApprovalResume$' ./example/decision/trajectory_eval
```

以下命令无需凭据，覆盖教学 mock、编排、Code Mode 和记忆纠错的本地对照，以及 TLS 握手断连、HTTP 403 和响应截断。真模型用例的结果单独记录。

```bash
go test -count=1 -race -tags=integration -run '(_Mock$|^TestAdv_Transport|^Test(OrchestrationComparison|CodeModeComparison|MemoryCorrectionComparison)$)' ./example/tutorial ./example/decision/trajectory_eval ./example/internal/testllm
```

若真实请求报 `tls handshake ended before sending the API request`，可用 `curl -sS --max-time 15 -o /dev/null -w 'http=%{http_code} tcp=%{time_connect} tls=%{time_appconnect}\n' https://api.openai.com/v1/models` 对同一出口做无凭据对照。HTTP 403 和供应商错误码说明请求已收到 HTTP 响应，单列为服务端拒绝。网络错误的 Go 错误链仍可用 `errors.Is` 检查。[握手定位与回环回归](../../example/internal/testllm/transport_internal_test.go) · [12 月 3 日复核记录](../../example/decision/trajectory_eval/orchestration-results.md#2026-12-03-复核)

只跑编排对照时保留 `./example/decision/trajectory_eval`，指定 `-run '^TestAdv_OrchestrationComparison$'`。需要汇总三轮时，分别设置 `CREW_EVAL_RUN=1`、`2`、`3`，每轮使用 `-count=1`。[统一评分与回放](../../example/decision/eval_summary/README.md)

每次试验的 `trial_result` 含服务和模型、判分、实际调用量、未报告用量的调用数及耗时。判分失败会使测试返回非零，并继续采集同轮其他样本。收到 HTTP 401 或 403 时结束当轮对照。超过观测窗或达到上下文期限记为 `timeout`，调用方取消记为 `cancelled`，其余可识别为 `model.APIError` 的请求错误记为 `provider_error`，其他失败记为 `failed`。普通教学用例未指定服务时仍优先使用千问，其次是 DeepSeek。[编排对照入口](../../example/decision/trajectory_eval/orchestration_live_test.go)

同一组服务配置也可运行固定图的只读 Code Mode 对照。指定 `-run '^TestAdv_CodeModeComparison$'` 后，每条 `retrieval_result` 会记录两种读取方式的业务结果、模型用量、生成耗时和本地模板执行耗时。[实测结果和复跑命令](../../example/decision/trajectory_eval/code-mode-results.md)

跨会话记忆纠错用 `-run '^TestAdv_MemoryCorrectionComparison$'`。每条 `memory_result` 收录已经执行到的阶段及其实际派件、来源判分和整次用量，其中包含生成普通摘要的调用。完整试验覆盖四个阶段。[记忆纠错对照](../../example/decision/trajectory_eval/memory-correction-results.md)

### A07 四轮 thinking 回放

`TestSmoke_ThinkingReplay` 用同一会话的四次 BasicAgent Run 连续计算。前三轮开启 thinking，第四轮关闭。客户端在发送每次流式请求前，逐条核对历史里的用户输入、助手答复和原始 `reasoning_content`，并检查所选服务的开关字段。四次终答应依次为 9、18、13、39。运行日志只记录模型名称、开关和终答。[验收入口](../../example/model/thinking_smoke/replay_test.go)

```bash
CREW_TEST_PROVIDER=onepaas go test -count=1 -tags=integration -v -run '^TestSmoke_ThinkingReplay$' ./example/model/thinking_smoke
```

OnePaaS 选择支持 `enable_thinking` 的 Qwen 模型。百炼直连用 `CREW_TEST_PROVIDER=qwen`，DeepSeek 官方使用 `CREW_TEST_PROVIDER=deepseek`。同目录的 `TestAdv_ThinkingReplayFixture` 用本地 TLS 服务走同一个入口，另有缺失推理历史和错误开关的反例。两者随 `make test-all` 运行。

### A07 推理中途关闭流

`TestSmoke_ThinkingClose` 启用 thinking，发送一条合成算术题。消费端收到首个非空推理片段后主动调用 `reader.Close()`。通过条件是调用方上下文仍有效，流的 HTTP 请求已取消，客户端已释放响应体。若先收到正文、拒答、工具调用或结束原因，或关闭时响应体已读至 EOF，用例会失败。服务端停止生成的时刻和计费仍需供应商侧证据。[验收入口与本地反例](../../example/model/thinking_smoke/close_test.go)

```bash
CREW_TEST_PROVIDER=onepaas go test -count=1 -tags=integration -v -run '^TestSmoke_ThinkingClose$' ./example/model/thinking_smoke
```

### A07 Claude 本地签名回放与关流

以下命令使用本机 HTTP 服务模拟 Anthropic Messages SSE。Opus 5.5 在第四轮用 `adaptive` 和 `display: omitted` 保留签名。Haiku 5.5 在固定 `high` effort 下显式发送 `disabled`。关流用例在服务端等待读者主动断连。这些用例随根模块单测运行。[本地用例](../../model/anthropic/thinking_rounds_test.go) · [Anthropic 各模型的 thinking 配置](https://platform.claude.com/docs/en/build-with-claude/thinking-troubleshooting)

```bash
go test -count=1 -v -run '^(TestBasicAgent_ClaudeFourRoundThinkingReplay|TestStream_ClaudeCloseDuringThinking)$' ./model/anthropic
```

### A07 Claude 官方端点

设置 `ANTHROPIC_API_KEY` 后，以下命令向 Anthropic Messages 发送四轮同会话算术请求，并另发一条请求验证推理中途关流。默认模型是 Haiku 5.5。验 Opus 5.5 时将 `ANTHROPIC_SMOKE_MODEL` 改为 `claude-opus-5-5`。两种模型分别运行并记录结果。[实测入口](../../example/model/thinking_smoke/claude_test.go)

```bash
ANTHROPIC_SMOKE_MODEL=claude-haiku-5-5 go test -count=1 -tags=integration -v -run '^TestSmoke_ClaudeThinking(Replay|Close)$' ./example/model/thinking_smoke
```

前三轮要求实际收到可见推理和非空签名，下一轮逐块比对发出的历史。第四轮 Haiku 显式关闭 thinking，Opus 隐藏推理文本并保留签名。模型未提供所需证据时用例失败。缺少官方凭据时两个用例均跳过。`make test-all` 使用本地 Messages 服务执行同一组验收断言。[本地服务](../../example/model/thinking_smoke/claude_fixture_test.go)

### 千问默认用例的模型候选

使用千问默认服务的测试和示例通过候选列表选模型，带日期的固定快照在前、滚动别名兜底。

```go
// 单个：留空即取候选首位
m := qwen.NewTestClient("")

// 想让某个候选失效时自动切下一个（推荐给整套测试用）
models := make([]model.ChatModel, 0, len(qwen.TestModelCandidates))
for _, name := range qwen.TestModelCandidates {
    models = append(models, qwen.NewTestClient(name))
}
m := fallback.New(models)
```

**为什么**（都是踩过的）：

- **免费额度按模型耗尽**。`qwen3.6-flash` 耗尽那次，整套 15 个 integration 测试**全部 403**——而默认 `go test` 不带 tag 跑不到，一直没暴露。写死模型名 = 把整套测试绑在一个会过期的资源上。
- **候选入列前必须逐个探活**，不能只看"这个模型有额度"。两类失效：额度耗尽（403 `AllocationQuota`）/ **与 preset 参数不兼容**（如强制要求 `enable_thinking=true`，而 `presetDashscope` 写死 `false` → 恒 400）。
- **不兼容的比耗尽的更毒**：`fallback.DefaultFailoverPolicy` 只对额度类 4xx 切换，普通 400 直接抛——链走到这种候选会**硬停**，后面的健康候选一个都够不着。
- 守卫：`go test -tags integration ./model/qwen/ -run TestTestModelCandidates_AllReachable` 逐个探活，某个候选失效会指名报出来。

带日期的固定快照优先，是因为同名永远是同一个模型、测试行为可复现；滚动别名（`qwen3.7-max`）阿里侧会指向新版本，用例可能因换代而行为漂移。

## 2. 新增 / 修改公开 API → 必须带单测

**适用范围**（只要满足任一条就必须配套单测）：

- 新增 exported 函数 / 方法 / 类型；
- 新增 / 修改 `agent` `compose` `hook` `tool` `model` 等核心包的关键内部函数（即使未导出）；
- 修复了一个具体 bug（必须有用例锁住回归路径）。

**判断"关键内部函数"的标准**：
- 被多个 exported API 共用的辅助；
- 含错误分支 / 并发 / 状态变更逻辑；
- 出过 bug 或未来容易再出 bug 的位置。

不强制纯样板代码（getter/setter、纯结构体定义）走单测。

历史遗留盲区（基线覆盖 0%）按机会成本逐步补，不一次性堵上（注：下列 `agent/`、`compose/` 是 **v1 路径已删**，v2 等价见 `agent_v2/skill_tool.go` / `agent_v2/options.go::applyRunOptions` / `agent_v2/session.go::rewriteCrossAgentMessage`）：
- `agent/skill_tool.go`
- `agent/options.go applyRunOptions`
- `compose/rewrite.go rewriteMemoryMessages` / `rewriteCrossAgentMessage`

## 3. 黑盒 vs 白盒：按测试对象决定

CLAUDE.md 默认倾向黑盒（`package xxx_test`），但**不教条**。

| 测试对象 | 文件命名 | package 声明 |
|---|---|---|
| 公开 API 行为 | `xxx_test.go` | `package xxx_test`（黑盒） |
| 未导出函数 / 内部分支 | `xxx_internal_test.go` | `package xxx`（白盒） |

**关键原则**：不要为了"能测"而把内部函数 export，违背最小 API 表面。

实例参考：
- (v1 已删) `compose/resume_internal_test.go` 测 `IsResumeTarget` / `addNSAndAncestors` 等未导出 helper → v1 时代白盒范式. v2 同款范式见 `compose_v2/*_internal_test.go` (e.g., `parallel_sort_internal_test.go` 测 ParallelAgentBuilder 内部 sort)。
- `agent/architecture_audit_internal_test.go` 锁住 `package agent` 内部命名 / 依赖结构 → 白盒合理。
- `agent/autocompact_internal_test.go` 触发 `AutoCompactRun` 内部分支 + 断路器并发 → 白盒合理。

强行黑盒会逼出"仅为测试而 export"的反模式。

新增白盒测试文件统一加 `_internal_test.go` 后缀，便于 grep 区分。

## 4. 表驱动只用于纯输入→输出

CLAUDE.md "优先表驱动" 细化为：

**用表驱动**：
- 输入 / 输出都是简单值，断言一致（`{name, input, want}`）；
- 边界值枚举（empty / nil / 超长 / 特殊字符）。

**不用表驱动**（拆成独立 `TestXxx`）：
- 每个 case 需要不同的 stub / mock（如 `errToolModel`、`nilEventsAgent`）；
- 错误路径需要差异化 setup；
- 用例间逻辑差异 > 数据差异，硬塞表里反而拖累可读性。

参考：`agent/options_coverage_test.go` 表驱动合理；`agent/memory_errors_test.go` 拆函数合理。

## 5. mock 框架 ban 名单

CLAUDE.md 已明：**不引入 mock 框架**（gomock / mockery 等都不用）。

替代方案：
- 接口定义在调用方 → 测试时手写 stub 实现；
- 复杂场景写命名清晰的 stub struct（如 `errToolModel`、`stubChatModel`）；
- 流式 / 并发 stub 走标准库 `chan`、`sync` 即可。

## 6. 覆盖率使用建议

- 本地巡检：`go test -coverprofile=/tmp/x.cover ./<pkg>/... && go tool cover -func=/tmp/x.cover`；
- 不追单包 100%——盯**新增代码**和**已知盲区**，老代码维持基线即可；
- 覆盖率快照已纳入 CI（`.gitlab-ci.yml` 的 coverage job，`7672ceea`）；本规约不强制单包目标。

## 7. HITL Resume 测试矩阵

**背景**：HITL（ask_user 中断 + Resume）跨多层（cp 持久化 + ns 寻址 + UserInputs
注入 + 中断信号源）"语义层 feature × 注入路径"组合多，单测难穷举。强制约定：
每改 HITL 相关代码必查矩阵覆盖。

### 矩阵维度

| 维度 | 档 | 备注 |
|---|---|---|
| **ResumeAction** | Continue / Replan / Abort | Replan 接受 = PlanAgent + BasicAgent + GraphAgent (R21 audit MED-1 透传) 共 3 编排，其它 6 编排 (Sequential / Parallel / Loop / Routing / Reflect / Handoff) fail-fast `ResumeActionReplan not supported` |
| **UserInputs 注入路径** | 无 / 单 entry / 多 entry | v2 严格契约：所有 InterruptError 必须含 Query.InterruptID（hook-pause 业务也要填虚拟 Question）|
| **编排** | BasicAgent / Sequential / Loop / Reflect / Handoff / Parallel / Routing / Plan / GraphAgent | 9 编排都通过 `Agent.Resume(ctx, sid, opts...)` 同模式支持 |
| **中断节点位置** | ask_user tool / hook-pause / 业务节点 InterruptError | 工具与业务节点走 `compose_v2.Ask`：ID 由框架按执行位置派生，自填会被拒；hook 相位不在任何节点执行里、`Ask` 会被拒——直接返 `&InterruptError{Query: ...}` 并自填 InterruptID 作标签（空 ID 当场 `ErrRunAborted`）|

### 当前覆盖

除了下列单元测试和[本地冒烟](./smoke-test-recipes.md)，[真模型集成测试](#使用-openai-和-onepaas-跑真模型用例)还覆盖 Handoff 转交后连续两次从 SQLite 恢复。单跑 `make test` 不会触发模型调用。

**单元测试**（`agent_v2/*_test.go` + `compose_v2/*_test.go`）：
- `agent_v2/sequential_agent_test.go::TestSequentialAgent_HITLResume` — Continue + 单 entry + Sequential + ask_user
- `agent_v2/repro_round*_test.go` — 多个 reproducer（涵盖 InterruptID 5 维冲突 / streaming + ie 相互作用 / fan-out per-branch delta + Resume / 嵌套子图 cp 物理分离）
- `agent_v2/retry_integration_test.go` — Retry 不吃 InterruptError 守卫
- `compose_v2/audit_fixes_test.go` — fan-out / Resume / GraphID / ThreadID 多 audit 回归

**Binary smoke**（`example/`）：
- `example/orchestration/nested_smoke/main.go` — 12 个端到端场景，覆盖嵌套、存档清理、namespace 隔离和 GraphID 冲突
- `example/orchestration/channel_smoke/main.go` — 5 场景 compose_v2 底层（含 BasicAgent ReAct + Plan + 嵌套子图独立 cp + parallel per-branch delta）
- `example/orchestration/plan_chat_web/` mock 模式 — 验证 SSE 挂起、续跑完成及 HTTP 终态

### 强制约定

**改 HITL 相关代码（含 cp / 5 维 InterruptID / ns push / hook / Resume）的 PR**：
1. 查矩阵——本次改动是否引入新组合或改变现有组合行为
2. 新组合无测试 → **必须补**到对应 `agent_v2/*_test.go` / `compose_v2/*_test.go`
3. 改注释承诺的功能 → grep 实现是否真做（防 stale 注释）
4. 跑两个 binary smoke（nested_smoke + plan_chat_web mock）做端到端兜底

### 审批、Checkpoint 和 Resume 的属性测试

普通 `make test` 会跑审批的 64 种组合、旧版工具回执、进程重启和全部种子。需要扩展输入时，在仓库根目录逐个运行模糊测试。以下命令只使用本地组件。

```bash
set -e
go test ./agent_v2 -run '^$' -fuzz '^FuzzApprovalRuleScope$' -fuzztime=30000x -parallel=2
for target in FuzzCheckpointOwnership FuzzCheckpointRestore FuzzCheckpointInstanceIdentity FuzzResumePosition FuzzResumePartialAnswers FuzzStateScopeChain; do
    go test ./compose_v2 -run '^$' -fuzz "^$target$" -fuzztime=30000x -parallel=2
done
```

核对授权生效和撤销时机、快照与原对象的隔离、失败恢复前后的进度、实例号的规范编码和取值范围、不同调用的答复归属、分批作答后的真实执行次数以及私有态的分层。发现可复现输入后，先用生成的种子单独验证，再将触发条件保留为回归。

### Checkpoint 摘要一致性和性能

[差分测试和基准](../../compose_v2/checkpoint_digest_internal_test.go)把合成 JSON 嵌入实际存档，比较原有标准库算法与当前算法的摘要、是否报错及输入是否保持不变。基准中的 `origin` 覆盖序列化和摘要计算，`restore` 包含新建通道管理器、注册通道和恢复。两者都不含数据库和网络开销。

```bash
go test ./compose_v2 -run '^$' -fuzz '^FuzzCheckpointDigest$' -fuzztime=60000x -parallel=3
go test ./compose_v2 -run '^$' -bench '^BenchmarkCheckpointOrigin$' -benchmem -benchtime=400ms -count=3
```

## 参考

- CLAUDE.md "测试" / "交付纪律" 段落（本文档为其细化版）
- ISSUE-51 / ISSUE-52（推动本规约成文的两个 issue）
- [Makefile](../../Makefile) 的 `test-unit`、`test-integration` 和 `test-live`
