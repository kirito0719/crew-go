# 统一评测与回放

每次对照固定样本、模型、配置、初始业务状态和轮数。一行代表一个样本的一次运行。每份输入文件只放一场实验，分别保留预跑、正式运行、模型或提示词变更后的数据。离线工具输出 `report_mode=offline_replay`，同时保留原始预测来源。报告中的耗时和费用属于原试验。

## 运行

在仓库根目录执行下列命令。第一组生成独立轨迹，第二组无需凭据，直接复算已归档的 OnePaaS 用量和业务结果。

```sh
go run ./example/decision/trajectory_eval -runs 3 -records /tmp/trajectory.jsonl
go run ./example/decision/eval_summary -k 3 -input /tmp/trajectory.jsonl

go run ./example/decision/eval_summary -k 3 -format retrieval -input example/decision/trajectory_eval/code-mode-onepaas.jsonl
go run ./example/decision/eval_summary -k 3 -format memory -input example/decision/trajectory_eval/memory-correction-onepaas.jsonl
```

A03 用 `routing_eval -runs 3` 对每个适用系统、语言条件和样本重新预测三次。相同配置加 `-replay -runs 3` 只读匹配指纹的三轮缓存。普通续跑会分别列出 `warm_cache` 与 `fresh`。Markdown 报告和按内容 SHA-256 命名的逐条 `evaluation-*.jsonl` 写入 `-out`，需保留多份报告时请分别归档。旧预测没有整次耗时的试验仍参与业务统计。[路由选项与执行](../routing_eval/main.go)

SQLite 工单、编排策略、只读取证和记忆纠错使用同一个逐次记录格式。下面示例每轮新建测试夹具和会话，保留测试错误退出状态。真模型对照使用相同的记录标记，服务选择见[编排实验](../trajectory_eval/orchestration-results.md)。

```bash
set -e
status=0
out=$(mktemp -d)
for i in 1 2 3; do
  CREW_EVAL_RUN=$i go test -count=1 -v -run '^Test(OrchestrationComparison|CodeModeComparison|MemoryCorrectionComparison)$' ./example/decision/trajectory_eval > "$out/agent-$i.log" || status=1
  (cd sql && CREW_EVAL_RUN=$i go test -count=1 -v -run '^Test(ApprovedOrderTakeoverAfterLostReceipt|OrderDenyAndRevocationBeforeWrite|OrderRevokedAfterQueueBeforeExternalSubmit|DurableJob_CancellationDuringLookup)$' ./example/durable_job) > "$out/sql-$i.log" || status=1
done
sed -n 's/^.*evaluation_trial //p' "$out"/*.log > "$out/trials.jsonl"
go run ./example/decision/eval_summary -k 3 -input "$out/trials.jsonl"
exit "$status"
```

## 分母、观察窗与单价

| 指标 | 计算方式 |
| --- | --- |
| 业务成功、轨迹通过 | 各除以同组全部试验数。交付物和实际副作用决定业务成功。预期挂起可以通过轨迹检查，业务成功仍为零。 |
| pass@k、pass^k | 同组同来源、具有完整 1 到 k 轮的样本作分母。至少一次业务成功、每轮均成功分别作分子。包含专门验证挂起的样本。缺轮样本单列；同一轮重复记录报错。旧版只读取证、记忆归档按同组同样本的文件行序还原轮次。 |
| 人工介入、等待 | 出现人工提问的试验数除以全部试验数。等待按每次试验内各批审批的等待总和取 P95，另报测得的样本数。示例使用脚本答复。 |
| 截止时终态、待答 | 终结数除以全部试验数，另列尚待答的问题总数。终态包括已经失败的执行。旧路由失败记录无法还原是否超时的，列入未知终态。 |
| 耗时 | 从派发起，按最近秩分别计算截至观察结束的全部试验、其中已终结和其中已知未终结的 P95 与样本数。轨迹夹具无人再答的孤立存档按剩余观察窗计等待，编排对照期限 120 秒。SQLite 入队后撤权的用例停在待对账状态，按无后续派发的 10 秒观测窗计时。 |
| 费用 | 同组全部试验的费用（含失败和重试）除以业务成功次数。逐项给出已知金额、完整计费覆盖数和每成功任务成本。零成功或覆盖不全时，比值为 `null`。本地估算与逐行导入的实际账单 `billed_cost` 分列。 |

报价参数为 `-input-price`、`-cache-read-price`、`-cache-write-price`、`-output-price`，均为同一币种每百万 token 单价。普通输入从总输入扣除缓存读写，缺少适用单价的部分保留未知。旧实验只记输入总量。新记录中，模型适配器有时把缺少明细和零命中都归一为零，此时缓存分档也标为未知。若三档输入单价相同，仍可进行平价估算。轨迹夹具传入多候选 fallback 时，钩子只观测到带回执的失败；保留已知用量，整次费用覆盖记为不完整。各行须适用同一组单价，包括级联的两档模型；费率不同时可导入逐次对账金额。报告的 `prices_per_million` 保存此次报价，-1 表示缺价。默认不提供供应商单价。历史回放的 token 不代表本次新发请求。

[统计实现](../../../internal/evalreport/report.go) · [轨迹采集](../trajectory_eval/runner.go) · [SQLite 工单断言](../../../sql/example/durable_job/handoff_internal_test.go)
