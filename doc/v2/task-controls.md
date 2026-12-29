# 长任务的实时工具权限与推理预算

默认不启用这两种控制。工具权限随 BasicAgent 配置，预算随任务的 ctx 传递。给已有挂起任务补配或移除这两项会改变图身份，升级前先用原配置完成或放弃旧任务。

## 等审批时撤权

```go
agent_v2.WithToolAccess(func(ctx context.Context, name string, op agent_v2.ToolAccessAction) bool {
    return permissions.Allowed(compose_v2.GetOwner(ctx), name, op)
})
```

`permissions` 由业务提供。按成员隔离时为各成员配置各自的策略。回调须只读、并发安全，可以多次调用。策略不可用时应拒绝访问。回调代码语义发生变化时，应用还需更新 `compose_v2.WithCheckpointRevisionCtx`。

| 操作 | 检查时机 | 拒绝效果 |
| --- | --- | --- |
| `agent_v2.ToolDiscover` | 绑定前、延迟检索和发布检索结果时、检索重放时 | 从候选或回执中移除，不能扩大原轮 `WithToolFilter` 允许范围 |
| `agent_v2.ToolExecute` | 审批前，以及中间件调用实际工具前 | 回传 `tool_denied`，旧批准和长期批准均不能绕过 |
| `agent_v2.ToolReplay` | 预检同批已落账结果，读取中间件端点记录时再次检查 | 返回 `agent_v2.ErrToolReplayDenied`，不重新执行已完成调用。恢复权限后可继续 |

授权检查只作用于框架派发的业务工具。单次批准只对原调用有效，长期批准仍按任务和审批范围复用。恢复时不重新计算原轮的工具过滤名单。后台工具接手时，若尚未经过执行前的实时授权，就不提前发布长期批准规则。已经交给模型的消息、历史记录、后台任务结果、转存、框架内置工具和中间件自行执行的操作，各有自己的访问边界。外部写入方仍须检查权限及幂等键。

## 全任务推理预算

```go
ledger := budget.New(budget.Limits{
    Calls: 12, Tokens: 50000, Deadline: time.Now().Add(10*time.Minute),
    Enforce: true,
})
ctx = budget.WithTask(ctx, ledger)
```

从 `crew-go/budget` 导入。用同一账本调用 Run 和 Resume，结束后检查 `ledger.Snapshot()` 和 `ledger.Err()`。每个独立任务创建新账本。框架内嵌套成员和点名后台工具共用父额度，显式 `agent_v2.DetachTask` 切断继承。

- **默认观察**。`Enforce` 默认为 false，达到限额时记录 `OverLimit`，继续执行。设为 true 时阻止后续请求，错误用 `errors.Is(err, budget.ErrExhausted)` 判断。零限额表示不限制。截止时间包含等待审批的墙钟时间，在预占开始时检查。持久化耗时可能使实际派发晚于截止时间，硬超时仍由调用方的 ctx 控制。
- **次数按尝试预占**。并发竞争最后一个名额时，强制模式最多放行一个。实际重试和备用候选分别计入。未发请求的流式能力探测退回名额，已保存的模型答复重放不计费。调用预算耗尽不撤销已经取得的模型决定，也不禁止已获授权的工具执行。
- **费用按回执估算**。`Cost` 和每 token 的 `InputPrice`、`OutputPrice` 使用同一整数单位，所有模型共用单价，不含差异定价、缓存折扣、工具和人审。流式累计快照取末次，失败回执也计入。未报告用量或仅给总量而无法拆分时记 `Unknown`。启用 token 或成本强制限制时，未知用量会阻止后续请求。已经在途的请求可能使累计值超过阈值。
- **计量范围**。覆盖 BasicAgent 主模型、摘要、技能选择、LLM 规划、框架路由模型、决策客户端与内置 fallback 的候选尝试。自定义模型内部的网络重试和业务直接调用供应方不自动拆账。自行包装 fallback 时需透传 `AccountsModelAttempts()` 标记，避免在外层也预占。自定义推理路径可用 `budget.Begin` 和 `Attempt.Finish` 手动记账，避免重复包裹已计量的路径。

### 跨进程恢复

图只绑定账本 ID。账本独立于检查点，以免回滚步骤时把实际消耗也退掉。暂停后保存 `budget.State`，接管方用 `budget.Restore` 载入**同一任务最新的可信快照**，再用 `budget.WithTask` 传入 Resume。漏传或换成新账本会造成图身份冲突。同一 ID 的旧副本不会自动失效，应用负责单写者交接和防止快照回退。

需要覆盖运行中崩溃时，在 `budget.New` 和 `budget.Restore` 都传入 `budget.WithRecorder(save)`。首次 Run 前，先将 `ledger.Snapshot()` 与任务关联并原子保存。构造账本时只安装回调，首次预占前不会自动存初值。`save` 在账本锁内串行执行，应原子持久化整份快照并自行设置超时，不能回调本账本。预占未确认就不发请求。结算保存失败时保留已返回的结果，`ledger.Err()` 可查 `budget.ErrPersistence`，停止新请求。重载时未结算的预占按已用一次、用量未知处理。未配置保存回调时，内存账本只覆盖当前进程及显式保存的进度。

[SQLite 断库回归](../../example/decision/trajectory_eval/task_budget_test.go)分别在预占和结算时停库。[工具权限回归](../../agent_v2/tool_access_test.go)检查审批、中间件、同批回执和目录检索。[推理回归](../../agent_v2/task_budget_test.go)检查并发、故障切换、模型重放和后台嵌套。
