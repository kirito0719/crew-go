package compose_v2

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math"
	"strconv"
	"sync/atomic"
)

// FrontierMember 是超步 frontier 的一个成员——**一个待执行的节点实例**。
//
// # 为什么 frontier 不能只是 []NodeID（ISSUE-96 根因）
//
// 同一个 NodeID 可以有 **N 个并发实例**：`SendFrom` 同 Target 投递多次时
// 下一帧逐条追加投递实例（`SendDirective` godoc 的头号示例
// 就是 N 个并发 worker）。而静态边 / cond 边走 `evalOutEdges` / `assembleFrontier` 的去重集合
// （`map[NodeID]struct{}`）→ 同 NodeID 恒 1 份。
//
// 只有 NodeID 时，框架无法区分这 N 个实例。此前靠 **branchIdx（实例在 frontier 里的
// 位置）** 当身份——但部分失败时 `updateFrontier(res.FailedBranches)` 把 frontier
// **缩成失败子集**，位置随即重排（{1,2}→{0,1}）。已实证 6 个静默丢数据的侧面，
// 详见 `doc/issue/issue-96-branch-instance-identity.md`。
//
// # InstanceID 的语义
//
//   - **静态边 / cond 边成员**：空串。它们恒单实例，NodeID 本身就够唯一。
//     其"跨完成访问的代际"由 `visit`（`cm.visitCount`）承担。**该计数器只由空身份
//     成员推进**（守卫在 `advanceVisitsLocked`——`runNodeWithHooks` 自己明写「visit 不在这里推进」）——同一个 NodeID 可以同时是静态边
//     目标和 SendFrom 目标，两类成员并存于同一超步；若让 fan-out 实例也推进，静态
//     那个读到的 visit 就会被兄弟推高，跨 Resume 漂移。
//   - **SendFrom 派生成员**：非空，按批分配新序号并随 frontier 持久化。
//
// # 为什么 fresh-mint 就够（不需要确定性、不需要路径哈希）
//
// 身份**持久化**而非每次重算，所以不要求可复现：
//   - 嵌套 fanout（Z×2 各自 `SendFrom(W)`）→ 各自 mint，天然不撞
//   - 代际（父重跑 ⟹ 旧答案作废）→ 重跑 = 新一次产出 = 新 token，天然带代际
//   - 不含 visit → 躲开共享计数器的竞态；不含位置 → 躲开子集化重排
//
// # 它同时是 cp 的 wire 形态
//
// `cp.CurrentFrontier` / `cp.CompletedFrontier` / `cp.DeferredFrontier` 直接是 `[]FrontierMember`，**身份内联
// 在记录里**，不是「NodeID 数组 + 平行的身份数组按下标对齐」。
//
// 引入实例身份时先做的是后者，理由是「绝大多数图没有多实例，平行数组让缺字段天然退化
// 成静态边语义」。**退化那半仍然成立**（缺 `instance_id` 键 → 空串 → 静态边语义，与
// 平行数组缺字段等价），但下标对齐那半是**类型系统够不着的外部约束**：两个数组第 i 项
// 必须指同一个东西这件事没有任何东西管得着，只能靠 godoc 写「漏了不报错」靠人记，而错
// 位的后果是实例互相冒充——静默的错误结果。内联之后没有对齐可错，那类约束整个不存在。
//
// # 但它换来了一条新的约束，别只记前半句
//
// 内联之前 `cp.CurrentFrontier` 是 `[]NodeID`、`cm.frontierAtExit` 是 `[]FrontierMember`,
// 两个方向都得过元素类型转换 ⟹ **cp 与引擎共享底层数组在类型层就不可表达**。内联之后
// 两侧同类型，`cm.frontierAtExit = cp.CurrentFrontier` 能干净编译且静默错——这条不变量
// 从编译器保证降级成了 5 处手写 `make`+`copy`。
//
// 危害具体而隐蔽：`updateFrontier` 是 `append(frontierAtExit[:0], ...)` **就地复用底层
// 数组**，而 `make([]T, n)` 给出 cap==len ⟹ 别名只在 frontier **收缩或等长**时才写回原
// 数组、**变长会 realloc 自动躲开**。哨兵见
// `TestRestore_FrontierCopyProtectsCallerCheckpoint`（专门构造收缩）。
type FrontierMember struct {
	// NodeID 待执行的节点。
	NodeID NodeID `json:"node_id"`

	// InstanceID 实例身份。**空串 = 静态边/cond 边成员**（恒单实例，见类型 godoc）。
	// 非空仅来自 SendFrom 派生，值是不透明 token——业务不应解析它的内部结构。
	//
	// 自定义存储必须原样往返。恢复会拒绝重复静态成员和身份冲突的投递。
	// 单个动态成员丢失身份后，若无私有输入等关联记录，仍可能被当成静态成员。
	InstanceID string `json:"instance_id,omitempty"`
}

// instanceCounter 只为本进程新发的投递提供起点。存档恢复的序号属于各自的图，
// 不能让一份存档推进整个进程的计数器。
var instanceCounter atomic.Uint64

// reserveInstances 一次预留整批连续序号。返回首个序号，失败时不发出半批投递。
func (cm *ChannelManager) reserveInstances(n int) (uint64, error) {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	count := uint64(n)
	if n <= 0 || count > math.MaxInt64-cm.instanceHighWater {
		return 0, fmt.Errorf("%w: cannot allocate %d instances after %d", ErrRunAborted, n, cm.instanceHighWater)
	}
	last := instanceCounter.Add(count)
	// 外部存档的序号可能大于本进程累计投递数。同一张图只向前分配。
	if last > math.MaxInt64 {
		last = 0
	}
	cm.instanceHighWater = max(cm.instanceHighWater+count, last)
	return cm.instanceHighWater - count + 1, nil
}

// staticMembers 把一组 NodeID 包成静态边成员（InstanceID 空）。
// 供 [assembleFrontier] 的出口 / StartNode 起跑等"恒单实例"路径用。
func staticMembers(ids []NodeID) []FrontierMember {
	if len(ids) == 0 {
		return nil
	}
	out := make([]FrontierMember, 0, len(ids))
	for _, id := range ids {
		out = append(out, FrontierMember{NodeID: id})
	}
	return out
}

// ⚠️ 这里原本有 memberNodeIDs / memberInstanceIDs / restoredFrontierMembers /
// restoredMembers 四个 helper，负责「成员列表 ↔ 两条平行数组」的来回转换与长度错位时
// 的降级。cp 改成内联身份之后四者一并删除：cp.CurrentFrontier 本身就是成员列表，没有
// 转换、也没有对齐可错。
//
// 尤其 restoredMembers 的整个存在理由是「两个数组长度可能对不上」——那是并行数组自带的
// 失败模式，不是需要长期兜的业务场景。它当年的 godoc 自己写着「这是止损不是修复」。
//
//（memberNodeIDs 是「抽出 NodeID 列表喂给按 NodeID 工作的下游」，它仅有的两个调用点都
// 在旧 Snapshot 里、随平行数组一起没了。仍在用的是 staticMembers / distinctNodeIDs，
// 别一起清。）

// instanceFanoutIndex 把 InstanceID 转成 `JoinFanoutNS` 要的非负整数下标——
// **给 cp namespace 派生用**（ISSUE-96 侧面 2）。
//
// **为什么不直接把 token 拼进 ns**：`SplitNS`/`parseSegment` 的既有契约是 `#` 后面
// 必须是十进制整数（`NSSegment.Index` 是导出 API）。塞字符串会让 ns 解析报错。
//
// **为什么无碰撞**：token 形态是 `"i" + base36(单调计数器)`，本函数解回那个计数器值——
// 是双射，不是 hash。（对比 `agent_v2.RunSubAgent` 的槽号：那里是整个调用身份的哈希，身份里
// 有模型给的 tool_call ID、业务给的输入，只能 hash，有理论碰撞面；我们的 token 天生是数字。）
//
// 非预期形态（业务伪造 / 未来换编码）返 (0,false)，caller 退回无 fanout 维度的
// `JoinNS`——退化成本字段引入前的行为，不 panic。
func instanceFanoutIndex(instanceID string) (int64, bool) {
	n, ok := instanceTokenValue(instanceID)
	if !ok || n > math.MaxInt64 {
		return 0, false
	}
	return int64(n), true
}

// instanceTokenValue 只认发号器能产出的正整数。ParseUint 本身还接受前导零和
// 大写字母，这会让不同的存档键在子图 namespace 中落到同一下标。
func instanceTokenValue(instanceID string) (uint64, bool) {
	if len(instanceID) < 2 || instanceID[0] != 'i' || instanceID[1] == '0' {
		return 0, false
	}
	for i := 1; i < len(instanceID); i++ {
		if c := instanceID[i]; c >= 'A' && c <= 'Z' {
			return 0, false
		}
	}
	n, err := strconv.ParseUint(instanceID[1:], 36, 64)
	return n, err == nil
}

// minDeferredSendInstance 取本批最早发出的实例号。并行分支按成员顺序提交，
// 首条记录不一定最早发出。恢复入口会另行拒绝缺失或无法解析的实例号。
func minDeferredSendInstance(sends []SerializedSend) uint64 {
	var first uint64
	for _, sd := range sends {
		if n, ok := instanceTokenValue(sd.InstanceID); ok && (first == 0 || n < first) {
			first = n
		}
	}
	return first
}

// validateCheckpointInstances 在图准入和直接 Restore 时共用同一套位置校验。
// 实例号在图内唯一，活动和等待收尾的实例才可以持有待消费的私有输入。
// 已完成成员可被多条投递引用，但每个投递目标必须有自己的新位置。
func validateCheckpointInstances(cp *Checkpoint) (uint64, error) {
	type position struct {
		node      NodeID
		completed bool
	}
	instances := make(map[string]position)
	static := make(map[NodeID]bool)
	var high uint64
	consider := func(node NodeID, id string, after uint64) error {
		n, ok := instanceTokenValue(id)
		if !ok || n > math.MaxInt64 {
			return fmt.Errorf("%w: namespace %q node %q has invalid instance %q", ErrCheckpointNotResumable, cp.NS, node, id)
		}
		if n <= after {
			return fmt.Errorf("%w: namespace %q deferred send to %q has instance %q at or before scheduled sequence %d", ErrCheckpointNotResumable, cp.NS, node, id, after)
		}
		high = max(high, n)
		return nil
	}
	var scheduledMax uint64
	record := func(node NodeID, id string, completed bool) error {
		if id == "" {
			if _, seen := static[node]; seen {
				return fmt.Errorf("%w: namespace %q repeats static node %q", ErrCheckpointNotResumable, cp.NS, node)
			}
			static[node] = completed
			return nil
		}
		if err := consider(node, id, scheduledMax); err != nil {
			return err
		}
		if old, seen := instances[id]; seen {
			return fmt.Errorf("%w: namespace %q nodes %q and %q repeat instance %q", ErrCheckpointNotResumable, cp.NS, old.node, node, id)
		}
		instances[id] = position{node, completed}
		return nil
	}
	for _, frame := range [][]FrontierMember{cp.CurrentFrontier, cp.DeferredFrontier} {
		for _, m := range frame {
			if err := record(m.NodeID, m.InstanceID, false); err != nil {
				return 0, err
			}
		}
	}
	for id := range cp.FrontierInputs {
		if _, ok := instances[id]; !ok {
			return 0, fmt.Errorf("%w: namespace %q has input without a scheduled instance %q", ErrCheckpointNotResumable, cp.NS, id)
		}
	}
	for _, m := range cp.CompletedFrontier {
		if err := record(m.NodeID, m.InstanceID, true); err != nil {
			return 0, err
		}
	}
	// 本帧的成员和等待队列在节点执行前已经排定。其后发出的投递只能使用更新的序号。
	// 并行分支的发号顺序和提交顺序可不同，投递间不比较大小。存档水位包含投递本身。
	scheduledMax = high
	// 带图身份的存档可直接进入执行器，省略版本也必须验证来源和目标。
	// 无图身份的早期手工快照可单独还原供诊断，Schema 8 起已有实例字段。
	requireDelivery := cp.GraphID != "" || cp.SchemaVer >= 8
	hasDelivery := false
	for _, sd := range cp.DeferredSends {
		hasDelivery = hasDelivery || !ignoredSendTarget(sd.Target)
		if requireDelivery {
			completed := static[sd.Owner]
			if sd.OwnerInstanceID != "" {
				source := instances[sd.OwnerInstanceID]
				completed = source.completed && source.node == sd.Owner
			}
			if !completed {
				return 0, fmt.Errorf("%w: namespace %q deferred send to %q has no completed owner %q instance %q",
					ErrCheckpointNotResumable, cp.NS, sd.Target, sd.Owner, sd.OwnerInstanceID)
			}
		} else if sd.OwnerInstanceID != "" {
			if err := consider(sd.Owner, sd.OwnerInstanceID, 0); err != nil {
				return 0, err
			}
		}
		if sd.InstanceID == "" {
			if requireDelivery || len(sd.Input) != 0 {
				return 0, fmt.Errorf("%w: namespace %q deferred send to %q lacks an instance", ErrCheckpointNotResumable, cp.NS, sd.Target)
			}
			continue
		}
		if err := record(sd.Target, sd.InstanceID, false); err != nil {
			return 0, err
		}
	}
	// 已离队的旧号一定早于本批最小号，即便当前帧全为静态节点也能识别。
	// 不能从待验的队列补填丢失的下限。无图身份的旧快照仍可单独解码作诊断。
	// 旧版只含空目标或结束标记时，没有要重放的实例。仍保留上面核对过的发号水位。
	if (cp.GraphID != "" && hasDelivery) || cp.SchemaVer >= 27 || cp.DeferredSendMin != 0 {
		if first := minDeferredSendInstance(cp.DeferredSends); first != cp.DeferredSendMin {
			return 0, fmt.Errorf("%w: namespace %q deferred send minimum %d does not match saved sequence %d",
				ErrCheckpointNotResumable, cp.NS, first, cp.DeferredSendMin)
		}
	}
	high = max(high, cp.InstanceHighWater)
	if high > math.MaxInt64 {
		return 0, fmt.Errorf("%w: instance sequence %d exceeds namespace range in %q", ErrCheckpointNotResumable, high, cp.NS)
	}
	// 旧版将大序号映射到 31 位子槽。直接改用完整序号可能把已有的子任务当成新调用。
	if cp.SchemaVer < 26 && high > math.MaxInt32 {
		return 0, fmt.Errorf("%w: legacy checkpoint in %q uses a hashed instance index for %d", ErrCheckpointNotResumable, cp.NS, high)
	}
	return high, nil
}

// InstanceFanoutIndex 从 ctx 取当前节点实例身份并转成 fanout ns 下标（ISSUE-96）。
//
// 同一节点被 SendFrom 同 Target 投递多次时，N 个实例各自的子运行必须物理分离，否则子 cp 互相
// 覆盖、进度静默丢失——本函数给出区分它们的那个数。第二个返回值 false = 当前节点无实例身份
// （静态边 / cond 边节点，恒单实例），那种节点靠 visit 区分重访（[JoinVisitNS]）。
//
// ⚠️ 业务侧一般不该拿它自己拼子 ns：`agent_v2.RunSubAgent` 把它当作调用身份的一段，与调用方
// 所在的节点与相位、tool_call、visit、输入内容（或调用方给的 key）一起哈希成槽号，手拼等于
// 复制一份会漂的拷贝。
func InstanceFanoutIndex(ctx context.Context) (int64, bool) {
	return instanceFanoutIndex(GetCurrentInstanceID(ctx))
}

// distinctNodeIDs 按首次出现顺序去重取 NodeID —— 同 NodeID 的多个并发实例只算一份。
//
// 顺序稳定（不用 map 遍历）：调用方拿它做 maxVisit 触顶判定，谁先撞顶决定报哪个
// 节点，随机顺序会让同一张图报出不同的错。
func distinctNodeIDs(ms []FrontierMember) []NodeID {
	out := make([]NodeID, 0, len(ms))
	seen := make(map[NodeID]struct{}, len(ms))
	for _, m := range ms {
		if _, dup := seen[m.NodeID]; dup {
			continue
		}
		seen[m.NodeID] = struct{}{}
		out = append(out, m.NodeID)
	}
	return out
}

// newEpoch mint 一个新的 cp 世代标记（`Checkpoint.Epoch`）——框架每次写 cp 前调。
//
// 世代只需判断是否变化，随机值避免重启后从头计数。动态投递另需保存实例序号，见 [Checkpoint.InstanceHighWater]。
//
// 8 字节足够：守卫只比较"本次载入的那一代"与"槽里当前这一代"两个值，不是全局
// 唯一性要求。
//
// 不做失败兜底：Go 1.24 起 `crypto/rand.Read` **保证不失败**（内部失败直接 panic），
// 写个 fallback 分支既是死代码、又只能退回递增计数器——正是上面说要避免的东西。
func newEpoch() string {
	var b [8]byte
	_, _ = rand.Read(b[:]) // Go 1.24+ 恒成功，见上方 godoc
	return hex.EncodeToString(b[:])
}

// formatFrontierMember 把成员渲染成可读的定位串——`node` / `node#inst`。
// 只给错误正文用：定位信息给全（光有 NodeID 时 fan-out 的两个实例长得一样）。
func formatFrontierMember(m FrontierMember) string {
	if m.InstanceID == "" {
		return string(m.NodeID)
	}
	return string(m.NodeID) + "#" + m.InstanceID
}
