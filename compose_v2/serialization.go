package compose_v2

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sync"
	"unicode/utf8"

	"crew-go/internal/panicerr"
)

// ── 类型注册表：cp marshal/unmarshal 协议先决 ──
//
// 问题：channel value 是 `any`——序列化后反序列化时 JSON 不知道实际类型，
// `json.Unmarshal(b, &any)` 默认拿到 `map[string]interface{}` / `float64` 等
// 退化类型，cast 回原 T 失败。
//
// 解法：业务在 init() 注册 channel value 类型——marshal 时附 type tag，
// unmarshal 按 tag 查表用 reflect.New(T) 反序列化。
//
// 对照参考：现有 compose/serialization.go RegisterType[T any](name) 用相同模式。
//
// 我们走 JSON + type registry：
//   - 跨语言友好（spec 初衷）
//   - wire format 稳定（不像 gob 易碎）
//   - 类型擦除靠业务 init 注册补回

var (
	// **ISSUE-87 audit MED-1 fix**: 加 typeRegistryMu 保护跨 map 写入原子性——
	// sync.Map 单 op 原子, 但 typeRegistry + typeNameByType 跨两 map 序列不原子。
	// 之前 LoadOrStore 修法只解了单 map race, 跨 map race 仍存在 (G1 写 typeRegistry
	// 但还没写 typeNameByType 时 G2 抢先写 typeNameByType → canonical name 漂移)。
	// 完整修法用 mutex 保护两 map 一起写, sync.Map 在 read-mostly 路径仍快。
	typeRegistryMu sync.Mutex
	typeRegistry   sync.Map // typeName → reflect.Type (read 用 sync.Map 快)
	typeNameByType sync.Map // reflect.Type → typeName (read 用 sync.Map 快)
)

// RegisterValueType 注册 channel value 类型——cp 协议必须知道每个 channel 的
// value 实际类型才能正确反序列化。
//
// **调用约定**：业务在 `init()` 注册所有跨 cp 持久化的 value 类型。一次注册
// 全局可见。重复注册同名同类型幂等；同名异类型 panic（fail-fast）。
//
// 用法：
//
//	func init() {
//	    compose_v2.RegisterValueType[int]("int")
//	    compose_v2.RegisterValueType[[]string]("[]string")
//	    compose_v2.RegisterValueType[*MyMessage]("agent.MyMessage")
//	}
//
// 命名约定：尽量用 "包.类型" 形式避免冲突；纯基础类型可用裸名（int / string / bool）。
func RegisterValueType[T any](typeName string) {
	if typeName == "" {
		panic("RegisterValueType: typeName must not be empty")
	}
	var zero T
	t := reflect.TypeOf(zero)
	if t == nil {
		// T 是 interface 或 nil-able 类型 + zero=nil——用反射拿到 T 的类型
		t = reflect.TypeOf((*T)(nil)).Elem()
	}

	// typeName → type 必须 1:1（同 typeName 不能映射两个不同 type，否则 unmarshal
	// 时按 typeName 拿不到正确 type）
	//
	// **ISSUE-87 audit MED-1 fix**: 加 typeRegistryMu 保护跨 map 写入原子性——
	// 单 sync.Map LoadOrStore 是 op 原子, 但 typeRegistry + typeNameByType 两步
	// 跨 map 序列不原子, 并发同 type 不同 name 注册时 canonical name 漂移
	// (G1 写 typeRegistry["A"]=t 后还没写 typeNameByType[t]="A" 时, G2 抢先写
	// typeNameByType[t]="B" → canonical 不确定)。mutex 保护两 map 一起写让
	// canonical name first-write 严格确定。
	typeRegistryMu.Lock()
	defer typeRegistryMu.Unlock()

	if existing, loaded := typeRegistry.LoadOrStore(typeName, t); loaded {
		if existing.(reflect.Type) != t {
			panic(fmt.Sprintf("RegisterValueType: typeName %q already registered with type %v, cannot re-register with %v",
				typeName, existing, t))
		}
		// 幂等返——同 type 重复注册 OK, 不重复写 typeNameByType (保 first-write canonical name)
		return
	}
	// type → typeName 允许多对一（alias）——audit Round 8 Bug 1 修复：
	// schema.Message = common.Message 是 type alias，业务用 "[]*schema.Message"
	// 注册 + 历史上曾用 "[]*common.Message"（ISSUE-87 LOW-1 后已统一 schema 形态）注册时不应
	// panic。改为 silent alias：第一次写入 typeNameByType 后，后续同 type 不同
	// name 注册时 typeRegistry 仍存 alias→type 映射，typeNameByType 保 first-write
	// 决定 marshal 时的 canonical name。
	typeNameByType.LoadOrStore(t, typeName)
}

// taggedValue 是 cp 中单个 channel value 的 wire 格式：含类型 tag + JSON 编码值。
type taggedValue struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

func (v taggedValue) clone() taggedValue {
	v.Data = slices.Clone(v.Data)
	return v
}

// marshalValue 把 any 编码为 taggedValue。
// 类型未注册返 error（fail-fast 比静默丢更好）。
func marshalValue(v any) (taggedValue, error) {
	if v == nil {
		return taggedValue{Type: "<nil>"}, nil
	}
	t := reflect.TypeOf(v)
	tn, ok := typeNameByType.Load(t)
	if !ok {
		return taggedValue{}, fmt.Errorf("marshalValue: type %v not registered (call compose_v2.RegisterValueType[T])", t)
	}
	data, err := json.Marshal(v)
	if err != nil {
		return taggedValue{}, fmt.Errorf("marshalValue: json marshal type %v: %w", t, err)
	}
	return taggedValue{Type: tn.(string), Data: data}, nil
}

// 通道可能在第一个节点执行前就因断点落档，不能依赖消费节点检查字符串是否可往返。
func marshalChannelValue(v any) (taggedValue, error) {
	if text, ok := v.(string); ok && !utf8.ValidString(text) {
		return taggedValue{}, fmt.Errorf("channel string is not valid UTF-8")
	}
	return marshalValue(v)
}

// unmarshalValue 把 taggedValue 解码为 any。
// 类型未注册返 error。
func unmarshalValue(tv taggedValue) (any, error) {
	if tv.Type == "<nil>" {
		return nil, nil
	}
	t, ok := typeRegistry.Load(tv.Type)
	if !ok {
		return nil, fmt.Errorf("unmarshalValue: type %q not registered", tv.Type)
	}
	rt := t.(reflect.Type)
	ptr := reflect.New(rt) // *T
	// 嵌套字段的自定义解码器也可能原地改写输入，不能把存档或私有态的底层数组交出去。
	if err := json.Unmarshal(slices.Clone(tv.Data), ptr.Interface()); err != nil {
		return nil, fmt.Errorf("unmarshalValue: json unmarshal type %s: %w", tv.Type, err)
	}
	return ptr.Elem().Interface(), nil
}

// ── 公开导出 wrappers（业务跨 cp 序列化自定义类型时用） ──

// LookupType 按 typeName 反查注册类型——caller 想动态构造同类型实例时用。
//
// 第二个返回值表示是否找到。
func LookupType(typeName string) (reflect.Type, bool) {
	v, ok := typeRegistry.Load(typeName)
	if !ok {
		return nil, false
	}
	return v.(reflect.Type), true
}

// LookupKey 按 reflect.Type 反查注册的 typeName——caller 想知道某 type 的 wire
// canonical name 时用。
//
// 第二个返回值表示是否找到。
func LookupKey(t reflect.Type) (string, bool) {
	original := t // **R32+ 视角 6 HIGH-2 fix**: 保留原 type 用于 fallback retry
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if v, ok := typeNameByType.Load(t); ok {
		return v.(string), true
	}
	// **R32+ 视角 6 HIGH-2 fix**: retry 原 type (不解引用)——typeNameByType 可能直接
	// 注册了 *T。原实现 `reflect.TypeOf(t)` 拿到的是 `*reflect.rtype` 元类型 (因为
	// t 已 deref 成 T), 业务 RegisterValueType[*MyType]("...") + LookupKey(reflect.TypeOf(&MyType{}))
	// 100% 失败。修法: 用 original 不是 reflect.TypeOf(t)。
	if v, ok := typeNameByType.Load(original); ok {
		return v.(string), true
	}
	return "", false
}

// MarshalTagged 把 v 编码为带类型 tag 的 JSON。v 必须已通过 RegisterValueType 注册。
//
// **wire 格式**：`{"type":"<typeName>","data":<v 的常规 JSON>}`。
// nil 输入返 JSON null。
//
// **vs 内部 marshalValue**：导出版本——业务想跨 cp 边界存自定义 channel value
// 类型 + 跨进程恢复时调此 API。
func MarshalTagged(v any) ([]byte, error) {
	if v == nil {
		return []byte("null"), nil
	}
	tv, err := marshalValue(v)
	if err != nil {
		return nil, err
	}
	return json.Marshal(tv)
}

// UnmarshalTagged 反向解码 MarshalTagged 产物。返 *T 指针类型——caller 做一次类型断言。
//
// 输入是 JSON null 时返 (nil, nil)；type 未注册返 error。
func UnmarshalTagged(data []byte) (any, error) {
	if len(data) == 0 || string(data) == "null" {
		return nil, nil
	}
	var tv taggedValue
	if err := json.Unmarshal(data, &tv); err != nil {
		return nil, fmt.Errorf("unmarshal envelope: %w", err)
	}
	if tv.Type == "" {
		return nil, fmt.Errorf("compose_v2: tagged envelope missing type field")
	}
	return unmarshalValue(tv)
}

// ── ChannelManager 快照协议 ──
//
// **Phase 5.1.b.4 重构**：cp wire 格式合并到 Checkpoint 单一类型——之前
// CheckpointSnapshot（PoC 早期 wire 类型）+ Checkpoint（ISSUE-70 元数据增强）
// 二者并存，要桥接函数 checkpointToSnapshot/snapshotToCheckpoint 映射。
// Phase 5.1.b.4 删冗余 Snapshot 类型，Checkpoint 既是持久化模型又是 wire 格式。
//
// schema 演进（**历史记述**：下面每条记的是「那一版加了什么」，其中提到的字段可能已被
// 后续版本换掉——例如 v7/v8 的 `FrontierInstanceIDs` / `CompletedInstanceIDs` 已由 v10 的
// 身份内联取代。**引用已删符号在这里是正确的**，不是注释 drift；机械对账会反复把它们报成
// 失效符号，逐条读语境后判假阳即可）：
//   - v1-v3：CheckpointSnapshot wire（仅 Channels/Frontier/PendingInterrupts）
//   - v4：~~SubgraphSnapshots~~（被 Phase 5.1.a Step 4 否决删除）
//   - v5（Phase 5.1.a Step 4）：删 SubgraphSnapshots
//   - v6（Phase 5.1.b.4）：合并到 Checkpoint，含 ID/NS/ParentNS/Status/GraphID/
//     CreatedAt 元数据字段（cm.Snapshot 仅填业务 state，元数据由
//     SaveNS / caller 填）
//   - v7（ISSUE-96）：加 FrontierInstanceIDs——与 CurrentFrontier 一一对应的
//     branch 实例身份。**向后兼容**：并行数组、全空时省略，旧 cp（无此字段）
//   - v8（ISSUE-96 补漏）：加 CompletedInstanceIDs（与 CompletedFrontier 一一对应）
//     + SerializedSend 的 OwnerInstanceID / InstanceID。前者让重跑成员的旧记录能按
//     实例精确 purge，后者让 deferred send 重放出的实例保住各自身份。
//     Restore 后按"全静态成员"工作 = 本字段引入前的语义
//   - v9 加入 Epoch，每次写档生成新的世代。当前续跑准入和条件清理也核对存档内容。
//   - v10：**frontier 成员身份内联**——`CurrentFrontier` / `CompletedFrontier` 从
//     `[]NodeID` 改成 `[]FrontierMember{node_id, instance_id}`；
//     `FrontierInstanceIDs` 已删（本版起不存在此字段）
//     `CompletedInstanceIDs` 已删（同上）——两条平行数组一起退役。
//     **wire 破坏性变更**（数组元素从字符串变对象），跨语言对端需同步。
//
//     换掉的是「两个数组按下标一一对应」这条**类型系统够不着的外部约束**：错位的
//     后果是实例互相冒充，且不报错。内联之后没有对齐可错。v7 选平行数组时给的理由
//     「缺字段天然退化成静态边语义」**内联后仍然成立**（缺 `instance_id` 键 → 空串
//     → 静态边语义），故这次只丢了约束、没丢那份宽容。
//   - v11：加 NodeStates——节点私有中断态（`map[nodeStateKey]taggedValue`，见
//     node_state.go）。让「一个节点内做了 N 件带副作用的事」在中断重跑时跳过已完成
//     的那几件（tools 节点一轮 N 个 tool_call、其中一个抛中断是典型）。**向后兼容**：
//     旧 cp 无此字段 ⟹ 节点读不到上次进度 ⟹ 全部重跑 = 引入前行为，安全侧退化。
//
//     ⚠️ **它是 cp 体积的主要增量**：存的是节点已完成部分的产出（tools 节点那侧是
//     整条 tool_result 消息），**每轮累积、每超步全量重写** ⟹ 写入字节数随轮数平方
//     增长。实测长 ReAct（6 轮 × 2 tool_call、800B 结果）下 node_states 约占整份 cp
//     的一半；20 轮合成循环从 4.4KB 涨到 78KB。用 sync/async durability + 真后端
//     （PG/Redis，注意 MySQL 默认 4MB max_allowed_packet）时按这个量级留预算。
//   - v12：`AskQuery` 加 `tool_call_id` / `tool_name`——标出这条挂起卡的是**哪一次工具
//     调用**（空 = 不指向任何待执行动作）。审批型挂起被放弃时要靠它给悬空的 tool_call
//     补一条能配对的合成结果；从 `InterruptID` 反查不出来（它用的是 tc **下标**维度）。
//     **向后兼容**：omitempty string，旧 cp 读回空串 = 「不指向动作」，语义正确。
//   - v13：加 TaskID——任务代号，新开时铸、此后随存档一路带下去，掺进中断寻址让同一 sid
//     下两个任务走到同一位置时 ID 不再相等。**向后兼容**：旧 cp 读回空串时续跑沿用空值、
//     不铸新（退化成纯位置派生 = 引入前行为，见 `Checkpoint.TaskID`）。
//   - v14：加 CompletedTargets——上面那些成功成员**当时算好的出边目标**。出边计算
//     从「提交之后的独立相位」挪进成员自己的执行之后，成功成员的出边在它成功那一刻
//     就定了，不能等 Resume 重算（重算读到的是它跑完之后的状态）。**向后兼容**：旧 cp
//     无此字段时该批成功成员的后继丢失——与 CompletedFrontier 漏序列化同款失效形态。
//   - v15：加 ConsumedAnswers——已兑付的答案位。**向后兼容**：旧 cp 无此字段时那道
//     「一个答案只能满足一个提问」的兜底跨 Run 失效（同 Run 内仍在），退化成引入前行为。
//   - v16：加 InputDigest——这份存档新开时那次调用交来的摘要，只用于续跑时比对（它是调用的
//     身份时对不上就终局失败，只作核对时告警），不决定捡不捡。**向后兼容**：旧 cp 无此字段时
//     不比。
//   - v17：加 Signals / CompletedSignals / RecipientKey——本图已提交的上行信号（转交 / 路由这类
//     交给上方的决定，见 signal.go）、部分失败超步里成功成员先记在一边的信号、铸收件人的密钥。
//     **不向后兼容**：旧 cp 无这几个字段时，停下之前已提交的决定续跑后丢失（转交没发生、路由落到
//     兜底）；而旧 cp 里工具账的 `effect` 与嵌套调用记录的 `effects`（引入前记决定的地方）也不再被
//     读取——跨这个版本续跑的话，比引入前更差，别跨版本续跑。
//   - v18：交出去的一段执行（[HandOver] 封的那一格与它下面的分域）的重做代际从交接那一层数起，那一格里
//     的可重做记录在 NodeStates 里改用 `:hredo` 标记；交接过来的主图的外层代际链不再清空。**不向后兼容**：
//     旧 cp 里那一格的可重做记录（`:redo`）续跑时读不到——被调方在图外按 Rerunnable 记下的东西会重新产出，
//     而那一格里的提问（没被否决过时）ID 不变，旧答案会兑付给重新产出的内容。别跨版本续跑在途任务。

//   - v20：部分提交保存 CompletedWriteOwners。含单写入者 channel 的部分提交需要该字段，
//     空表表示没有这类写入。缺少归属时拒绝恢复并保留存档，避免成功兄弟的写入被覆盖。

//   - v21：BasicAgent 将工具账按调用写入 NodeStates。恢复旧批次时迁移其审批、结果和信号。

//   - v22：公开 AutoCompact 的旧固定相位恢复以存档版本为界。恢复旧相位后在 NodeStates 记住调用归属。

//   - v23：AutoCompact 的审批绑定摘要调用和输入视图，将视图代际保存在节点状态。旧摘要审批续跑时重新提问。

//   - v24：固定前驱的汇合进度与收尾等待队列随超步存档，私有输入沿用实例身份。

//   - v25：嵌套 agent 的原调用身份与独立续跑回执。
//   - v26：记录动态投递已发出的最大实例序号，避免跨进程复用已完成的实例身份。
//   - v27：记录部分提交中延迟投递的最小目标序号，恢复时核对队列与该序号。

// CheckpointSchemaVer 是 Checkpoint 当前存档版本号。恢复时可据此识别旧版运行状态的语义。
// Marshal 和 Unmarshal 不按版本拒绝存档。
//
// **设计决策** (Option D):
//   - Checkpoint 是 exported, 业务 ad-hoc `&Checkpoint{...}` 漏填 `SchemaVer`
//     是常态 (`example/nested_smoke` 等). 故**不在 Unmarshal 强制 fail-fast** —
//     业务零负担, framework Snapshot 路径仍填 framework 当前版本走主流路径,
//     ad-hoc 构造的 cp.SchemaVer=0 默认值也能正常 roundtrip.
//   - 取舍理由: 反序列化时做 version mismatch fail-fast 价值低、业务负担大
//     (旧 cp / ad-hoc cp 都得能加载).
//
// 具体恢复条件由载入路径核对。例如旧版大实例号对应的子图下标不同，恢复时会被拒绝。
const CheckpointSchemaVer = 27

// checkpointSchemaVer (private alias 保 framework 内部 reference 兼容).
const checkpointSchemaVer = CheckpointSchemaVer

// marshalSendDirectives 把 SendDirective 列表编码为 cp wire 形态（PA-H1）。
// Payload 类型未注册时返 error——与 cp.Channels 持久化同 fail-fast 协议
// （业务用 SendFrom 自定义 payload 类型时需 RegisterValueType，与 channel 值同款）。
func marshalSendDirectives(dirs []SendDirective) ([]SerializedSend, error) {
	if len(dirs) == 0 {
		return nil, nil
	}
	out := make([]SerializedSend, 0, len(dirs))
	for _, d := range dirs {
		sd := SerializedSend{Target: d.Target, Owner: d.owner, OwnerInstanceID: d.ownerInstanceID, InstanceID: d.instanceID}
		var err error
		if sd.Payload, err = marshalChannelWrites(d.Payload); err != nil {
			return nil, fmt.Errorf("marshal deferred send payload: %w", err)
		}
		if sd.Input, err = marshalChannelWrites(d.Input); err != nil {
			return nil, fmt.Errorf("marshal deferred send input: %w", err)
		}
		out = append(out, sd)
	}
	return out, nil
}

// marshalChannelWrites 把投递的共享写入与私有输入编码为 cp wire 形态。
func marshalChannelWrites(writes []ChannelWrite) ([]SerializedWrite, error) {
	if len(writes) == 0 {
		return nil, nil
	}
	out := make([]SerializedWrite, 0, len(writes))
	for _, w := range writes {
		if w == nil {
			continue // 对齐 ApplyAll 对 nil write 的 skip 语义
		}
		if err := validateChannelName(w.channelName()); err != nil {
			return nil, err
		}
		tv, err := marshalChannelValue(w.valueAny())
		if err != nil {
			return nil, fmt.Errorf("channel %q: %w", w.channelName(), err)
		}
		out = append(out, SerializedWrite{Channel: w.channelName(), Type: tv.Type, Data: tv.Data})
	}
	return out, nil
}

// unmarshalChannelWrites 把 cp wire 形态还原为 rawChannelWrite。
func unmarshalChannelWrites(sws []SerializedWrite) ([]ChannelWrite, error) {
	if len(sws) == 0 {
		return nil, nil
	}
	out := make([]ChannelWrite, 0, len(sws))
	for _, sw := range sws {
		if err := validateChannelName(sw.Channel); err != nil {
			return nil, err
		}
		v, err := unmarshalValue(taggedValue{Type: sw.Type, Data: sw.Data})
		if err != nil {
			return nil, fmt.Errorf("channel %q: %w", sw.Channel, err)
		}
		out = append(out, &rawChannelWrite{name: sw.Channel, val: v})
	}
	return out, nil
}

// unmarshalSendDirectives 把 cp wire 形态还原为 SendDirective 列表（PA-H1）。
// Payload 重建为 rawChannelWrite——归并时走 ApplyAll 复用 reducer 协议。
func unmarshalSendDirectives(sds []SerializedSend) ([]SendDirective, error) {
	if len(sds) == 0 {
		return nil, nil
	}
	out := make([]SendDirective, 0, len(sds))
	for _, sd := range sds {
		// 旧版在调度时才跳过这类目标，恢复也不应解码或校验其未使用的写入。
		if ignoredSendTarget(sd.Target) {
			continue
		}
		d := SendDirective{Target: sd.Target, owner: sd.Owner, ownerInstanceID: sd.OwnerInstanceID, instanceID: sd.InstanceID}
		var err error
		if d.Payload, err = unmarshalChannelWrites(sd.Payload); err != nil {
			return nil, fmt.Errorf("unmarshal deferred send payload: %w", err)
		}
		if d.Input, err = unmarshalChannelWrites(sd.Input); err != nil {
			return nil, fmt.Errorf("unmarshal deferred send input: %w", err)
		}
		out = append(out, d)
	}
	return out, nil
}

// Snapshot 把当前 ChannelManager 状态序列化为 *Checkpoint。
//
// 快照包含存档版本、任务身份、通道值和执行进度。需要用 [WithResumeFrom] 恢复时，
// 使用 [ChannelManager.SnapshotForGraph] 绑定图身份。SaveNS 自动填 ID、NS 和 ParentNS。
//
// 未注册类型的通道值或含非法 UTF-8 的 string 通道值会导致快照失败。
//
// 快照独立持有挂起问题和节点私有态的字节。将快照提交给 [Checkpointer] 后，
// 仍需遵守后端的只读约定。
func (cm *ChannelManager) Snapshot() (*Checkpoint, error) {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	cp := &Checkpoint{
		SchemaVer: checkpointSchemaVer,
		Channels:  make(map[string]taggedValue, len(cm.values)),
		// 任务代号跟着快照走。**这里不填的话，跨进程 wire-push 那条路整条断**：
		// 那条路是 `SnapshotForGraph → Marshal → wire → Unmarshal → WithResumeFrom`，
		// 全程不经过写 cp 的那个入口（代号原先只在那儿盖），于是对端载入到空代号、
		// 铸一枚新的 ⟹ 中断 ID 变了 ⟹ 调用方拿着旧 ID 永远答不进去（实测连跑五轮不收敛）。
		//
		// ⚠️ 这里读的是 `cm.taskID` 裸字段不是 `cm.TaskID()`——调用方已持锁。
		TaskID:            cm.taskID,
		InstanceHighWater: cm.instanceHighWater,
		// 输入摘要同理跟着快照走（续跑时比对用，见 Checkpoint.InputDigest）。
		InputDigest: cm.inputDigest,
	}
	for name, v := range cm.values {
		tv, err := marshalChannelValue(v)
		if err != nil {
			return nil, fmt.Errorf("snapshot channel %q: %w", name, err)
		}
		cp.Channels[name] = tv
	}
	if len(cm.frontierAtExit) > 0 {
		// 成员身份内联，直接整段拷贝。**必须拷贝不能别名**——cp 要落盘，而 cm 的
		// frontier 在后续超步里还会被改写。
		cp.CurrentFrontier = make([]FrontierMember, len(cm.frontierAtExit))
		copy(cp.CurrentFrontier, cm.frontierAtExit)
		cp.FrontierStarted = cm.frontierStarted
	}
	cp.DeferredFrontier = slices.Clone(cm.deferredFrontier)
	cp.JoinProgress = cloneJoinProgress(cm.joinProgress)
	cp.PendingInterrupts = appendQueryCopies(nil, cm.pendingInterrupts)
	// audit Round 3 Bug #1 修复：visitCount 持久化让跨 Run/Resume 的 InterruptID
	// 编入 visit 维度——同节点多次访问 ID 不串台
	if len(cm.visitCount) > 0 {
		cp.NodeVisits = make(map[NodeID]int, len(cm.visitCount))
		for k, v := range cm.visitCount {
			cp.NodeVisits[k] = v
		}
	}
	// PA-H1：部分失败超步的成功成员 + 其 SendDirectives 持久化——Resume 重跑
	// 失败成员成功后并入出边计算（不重跑），没它发散 fan-out 的成功分支后继永久丢。
	if len(cm.completedFrontier) > 0 {
		cp.CompletedFrontier = make([]FrontierMember, len(cm.completedFrontier))
		copy(cp.CompletedFrontier, cm.completedFrontier)
	}
	cp.CompletedWriteOwners = maps.Clone(cm.completedWriteOwners)
	// 它们当时算好的出边目标——不存的话 Resume 只能重算，而重算就等于让「已成功已提交」
	// 的成员还能在出边上失败（见 Checkpoint.CompletedTargets godoc）。
	if len(cm.completedTargets) > 0 {
		cp.CompletedTargets = make([]NodeID, len(cm.completedTargets))
		copy(cp.CompletedTargets, cm.completedTargets)
	}
	// 已兑付的答案位——不持久化的话这道兜底只在单次 Run 内有效，而它要防的
	// 「累积传旧答案静默满足新提问」恰恰是跨 Run 的形态。
	// ⚠️ 读**裸字段**，与上面 `cm.taskID` 同款理由：调用方（本函数）已持 RLock，
	// 再调一个内部会 RLock 的方法就是**递归读锁**——Go 的 RWMutex 读锁不可重入，
	// 只要此刻有写者在排队，第二次 RLock 永远拿不到（实测三次独立复现，其中一次走的是
	// 框架自己的 async cp 写路径，不需要任何业务代码）。
	if len(cm.consumedAnswers) > 0 {
		cp.ConsumedAnswers = append([]string(nil), cm.consumedAnswers...)
	}
	// 已提交的上行信号——做出它们的那几步续跑时不再执行，图跑完时只能从这里交上去。
	// 读裸字段，理由同上（本函数已持 RLock）。
	if len(cm.signals) > 0 {
		cp.Signals = append([]SignalRecord(nil), cm.signals...)
	}
	if len(cm.completedSignals) > 0 {
		cp.CompletedSignals = append([]SignalRecord(nil), cm.completedSignals...)
	}
	if len(cm.recipientKey) > 0 {
		cp.RecipientKey = append([]byte(nil), cm.recipientKey...)
	}
	// 节点私有中断态（见 node_state.go）——**投影导出**：只带「从这份 cp 恢复时真的
	// 读得到」的那些键，不是整张表。
	//
	// # 为什么要投影
	//
	// cm 里那张表**只增不减**（键含 visit、成功后自然不可达，正确性上不需要清），而
	// cp 是**每超步全量重写**的 ⟹ 写入字节数随轮数**平方**增长。实测长 ReAct 下
	// node_states 约占整份 cp 一半、20 轮从 4.4KB 涨到 78KB；配 sync/async durability
	// + 真后端（MySQL 默认 max_allowed_packet 才 4MB）时这是持续写放大。
	//
	// # 投影谓词 = 读谓词，逐字相同
	//
	// 导出集合 = `{key(m.NodeID, m.InstanceID, visitCount[m.NodeID]) : m ∈ frontier}`。
	// 它跟节点侧真正会算出来的键（`withNodeStateAccessor` 在节点入口算的那个）用的是
	// **同一个函数、同一批输入**——不是近似、不是保守估计。
	//
	// 能这么写死，靠三条既有约束：
	//
	//  1. **memo 的唯一读点是点查**（`getNodeState`），全仓没有遍历整表的读；
	//  2. **Resume 恒从 `cp.CurrentFrontier` 起跑**（`WithResumeFrom` 的 godoc），
	//     我们**没有「从任意节点 Resume」的 API**——这正是投影在我们这儿可判、在带
	//     time-travel 的模型里不可判的原因；
	//  3. `visit` 只在成功路径递增 ⟹ 后续超步节点算出的键要么是它这次新写的（cp 里
	//     本来就没有），要么撞不上任何旧键。
	//
	// ⚠️ 上面「投影谓词 = 读谓词，逐字相同」那条对**派生实例**曾经不成立，靠 `nodeStateKey` 对非空 `InstanceID` 把 visit 置 0
	// 兜住：`visitCount` 是 per-NodeID **共享**的，混合 frontier（同 NodeID 既是静态边目标
	// 又是 `SendFrom` 目标）下静态那位成功会把它推高，于是「导出时读到的值」跟「节点入口
	// 读到的值」分叉——实测 memo 整条掉档、Resume 重放已完成的副作用。两处必须用同一条
	// 互斥规则（同 `InterruptID()`），哨兵见 node_state_mixed_frontier_test.go。
	//
	// ⚠️ **曾经有一个反例，现在没有了**：`SendFrom` 派生实例的 visit 由 `nodeStateKey` 置 0（**不是**它读到的值天生为 0），而出边还是提交
	// 之后的独立相位时，一个已成功的实例会被 cond 报错拉回来重跑、InstanceID 复用 ⟹ 键
	// 完全重合。那时靠一道按实例精确清 memo 的 purge 兜，于是「取 visit 的方式」在两处
	// 各写一遍、必须同步——正是本仓反复栽跟头的那种形状。
	//
	// 出边归成员之后（cond 排在提交之前、算不出来就是该成员失败），「已成功成员被拉回
	// 重跑」不可达 ⟹ 那道 purge 连同它依赖的整套机件一并删除，这里也就只剩一处取值。
	//
	// # 一个副作用：中途 cp 的 NodeStates 恒为空
	//
	// 每超步 durability cp 写在 `updateFrontier(nextFrontier)` **之后**，而 nextFrontier
	// 里的节点这一超步还没执行、上一超步执行过的已 visit++ ⟹ 交集为空。而 O(n²) 的字节
	// 正是这些中途 cp 贡献的——**投影不是把它削小，是把它归零**；只有真中断那份出口 cp
	// 带 memo，且只带中断成员那几条。
	//
	// 只复制投影保留的状态，避免已完成节点的历史字节也进入本次快照。
	//
	// 一次节点执行名下除了 [SaveNodeState] 那一条，还有派生的若干条——按步记下的
	// （[SaveStepResult]）、在分域里记的（tool_call、钩子相位与条件边、交出去的执行）、重做
	// 代际——键都是
	// `<节点执行键>:<…>`，**同一个成员判据、一起导出**（归属取第一个冒号之前那段，见
	// [nodeStateOwner]）：它们是这次节点执行的进度，跟那一条同生同灭；只导出前者的话，中断
	// 之后那些条目整条掉出存档，重跑时已经做成的步骤（已完成的嵌套调用）被再做一遍。
	if len(cm.nodeStates) > 0 && len(cm.frontierAtExit) > 0 {
		members := make(map[string]struct{}, len(cm.frontierAtExit))
		for _, m := range cm.frontierAtExit {
			members[nodeStateKey(m.NodeID, m.InstanceID, cm.visitCount[m.NodeID])] = struct{}{}
		}
		// 可重做的步骤记录：同一个分域里同一步（派生键去掉代际那一段相同）只有代际最大的那条
		// 可能读得到。记录总是按写入那一刻所在分域的有效代际记的，而有效代际只增不减，所以代际
		// 更小的那几条一定是更早写、已被推进过的——读不到。只留最大的那条，别的不导出（全留的话
		// 分域级否决每发生一次存档就多带一份整条产出，实测线性增长）。
		newest := map[string]int{}
		for k := range cm.nodeStates {
			if _, ok := members[nodeStateOwner(k)]; !ok {
				continue
			}
			if slot, gen, _, ok := redoSlotOf(k); ok {
				if g, seen := newest[slot]; !seen || gen > g {
					newest[slot] = gen
				}
			}
		}
		for k, tv := range cm.nodeStates {
			owner := nodeStateOwner(k)
			if _, ok := members[owner]; !ok {
				continue
			}
			// 普通的可重做记录比这次执行的执行级代际还小的一定过期（有效代际不小于执行级）。最大的那条
			// 也可能已经过期（所在分域在它之后又被推进过）——派生键里只有分域的哈希、拼不回分域链，这一点
			// 判不了，照样导出，读不到而已。宁可多带一条读不到的，不能丢一条读得到的。
			//
			// ⚠️ 交出去的一段执行（HandOver 封的那一格，键里是 :hredo）只按「同一步留最新一代」丢，不拿
			// 执行级代际比：那一格的代际从交接那一层数起、不算执行级（见 nodeStateAccessor.handedOver），
			// 读得到的记录代际可以比执行级小。拿执行级比的话，调用方被否决重做之后，被调方在图外按
			// Rerunnable 记下的方案掉出存档，续跑时重新产出一份，而提问的 ID 没变——对旧方案的批准兑付给了
			// 新方案（实测）。
			// 嵌套调用记下完成结果后由 FinishHandOver 回收交接分域的可重做记录。仍在执行的交接保留可读的代际。
			if slot, gen, handed, ok := redoSlotOf(k); ok && (gen < newest[slot] || (!handed && gen < cm.rerunGenHeld(owner, ""))) {
				continue
			}
			if cp.NodeStates == nil {
				cp.NodeStates = make(map[string]taggedValue, len(members))
			}
			cp.NodeStates[k] = tv.clone()
		}
	}
	if len(cm.deferredSends) > 0 {
		sds, err := marshalSendDirectives(cm.deferredSends)
		if err != nil {
			return nil, fmt.Errorf("snapshot deferred sends: %w", err)
		}
		cp.DeferredSends = sds
		cp.DeferredSendMin = minDeferredSendInstance(sds)
	}
	// F-B：没能提交、待 Resume 补 apply 的 SendDirective payload——不存
	// 的话 target（已在 CurrentFrontier 里）Resume 后静默读到零值。
	if len(cm.pendingSendWrites) > 0 {
		sws, err := marshalChannelWrites(cm.pendingSendWrites)
		if err != nil {
			return nil, fmt.Errorf("snapshot pending send writes: %w", err)
		}
		cp.PendingSendWrites = sws
	}
	if len(cm.frontierInputs) > 0 {
		cp.FrontierInputs = make(map[string][]SerializedWrite, len(cm.frontierInputs))
		for id, writes := range cm.frontierInputs {
			sws, err := marshalChannelWrites(writes)
			if err != nil {
				return nil, fmt.Errorf("snapshot send input for instance %q: %w", id, err)
			}
			cp.FrontierInputs[id] = sws
		}
	}
	return cp, nil
}

// SnapshotForGraph 创建带编译图存档身份的快照，供 [WithResumeFrom] 恢复。
// GraphID 填 [Graph.CheckpointIdentity]，有 frontier 或待答内容时标为 [CPStatusPending]。
// 已完成的快照保持 [CPStatusUnset]。同一管理器可顺序恢复本次进度的最新导出，
// 导出不会替换已落盘的恢复来源。裸 [ChannelManager.Snapshot] 用于诊断和状态导出。
//
// 业务跨进程恢复时，在生产存档的一侧绑定当时的图身份：
//
//	cp, err := cm.SnapshotForGraph(g.WithCheckpointContext(ctx))
//	// MarshalCheckpoint(cp) 持久化。另一侧 UnmarshalCheckpoint 后传入 WithResumeFrom。
//	// 续跑使用同一图配置和同一业务版本。
func (cm *ChannelManager) SnapshotForGraph(g *Graph) (*Checkpoint, error) {
	cp, err := cm.Snapshot()
	if err != nil {
		return nil, err
	}
	if g != nil {
		effective, err := g.withCheckpointChannels(cm.checkpointChannels())
		if err != nil {
			return nil, err
		}
		cp.GraphID = effective.CheckpointIdentity()
	}
	// 只有还需要执行的快照才进入待恢复列表。
	// 判据跟引擎出口那处「要不要存档」同源（`graph_loop.go` 的空 frontier + 空挂起
	// 早退），但这里读的是快照自身而不是 runErr——那个信息这个方法拿不到。
	if cp.HasResumableWork() {
		cp.Status = CPStatusPending
	}
	if g != nil {
		if err := cm.rememberExport(cp); err != nil {
			return nil, err
		}
	}
	return cp, nil
}

// rememberExport 只登记由本次进度导出的快照。保留原始来源，避免一次查看替换存储槽的身份。
func (cm *ChannelManager) rememberExport(cp *Checkpoint) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	if !cm.hasRestored || cm.mixedRestores || cm.graphID != cp.GraphID || cm.taskID != cp.TaskID {
		return nil
	}
	origin, err := checkpointRestoreOriginOf(cp)
	if err != nil {
		return fmt.Errorf("identify exported checkpoint: %w", err)
	}
	cm.exportedOrigin = &origin
	return nil
}

// 显式快照可以直接在内存中构造。复制或比较它之前要核对所有参与写入的通道名，
// 否则 JSON 编码会先把非法字节替换成另一个已注册的名字。
func (cp *Checkpoint) validateChannelNames() error {
	for name := range cp.Channels {
		if err := validateChannelName(name); err != nil {
			return err
		}
	}
	for name := range cp.CompletedWriteOwners {
		if err := validateChannelName(name); err != nil {
			return err
		}
	}
	check := func(writes []SerializedWrite) error {
		for _, w := range writes {
			if err := validateChannelName(w.Channel); err != nil {
				return err
			}
		}
		return nil
	}
	for _, writes := range cp.FrontierInputs {
		if err := check(writes); err != nil {
			return err
		}
	}
	for _, send := range cp.DeferredSends {
		if ignoredSendTarget(send.Target) {
			continue
		}
		if err := check(send.Input); err != nil {
			return err
		}
		if err := check(send.Payload); err != nil {
			return err
		}
	}
	return check(cp.PendingSendWrites)
}

// copyCheckpoint 复制整个存档，包括映射、节点状态和嵌套问题。
func copyCheckpoint(cp *Checkpoint) (*Checkpoint, error) {
	raw, err := MarshalCheckpoint(cp)
	if err != nil {
		return nil, err
	}
	return UnmarshalCheckpoint(raw)
}

// MarshalCheckpoint 把 cp 编码为 JSON bytes——用户存盘 / 网络传输用。
//
// **不 mutate 入参**: marshal 是纯函数, 业务持有的 cp 实例
// 字段不被改写 (避免 side-effect 误改业务对象).
func MarshalCheckpoint(cp *Checkpoint) ([]byte, error) {
	if cp == nil {
		return nil, fmt.Errorf("MarshalCheckpoint: nil checkpoint")
	}
	return json.Marshal(cp)
}

// UnmarshalCheckpoint 把 JSON bytes 解码为 *Checkpoint。
//
// **设计决策** (Option D): 不在反序列化时做 SchemaVer mismatch fail-fast —
// 业务 ad-hoc cp / 旧 cp 都能正常加载. 业务 ad-hoc `&Checkpoint{}` 漏填
// SchemaVer (默认 0) 直接走通; 跨版本 cp 业务自行按 cp.SchemaVer 分支兼容.
func UnmarshalCheckpoint(data []byte) (*Checkpoint, error) {
	var cp Checkpoint
	if err := json.Unmarshal(data, &cp); err != nil {
		return nil, fmt.Errorf("UnmarshalCheckpoint: %w", err)
	}
	return &cp, nil
}

// Restore 先解码并校验所有可能失败的字段，再一次提交本次恢复的运行进度。
// 解码失败、panic 或 Goexit 时管理器和输入存档都保持原状。成功恢复会替换任务身份、
// 调度队列、已兑付的答案和节点私有态，包括新档中省略的空进度。
// 恢复时检查实例身份和私有输入的归属。图中的节点、出边和屏障由 [Graph.CheckCheckpointIdentity] 核对。
//
// 调用方须先注册 channel。存档中有未注册的 channel 时返回错误，
// 管理器已注册但存档没有写入的 channel 仍保留原值。
func (cm *ChannelManager) Restore(cp *Checkpoint) (err error) {
	if cp == nil {
		return fmt.Errorf("Restore: nil checkpoint")
	}
	cm.mu.Lock()
	defer cm.mu.Unlock()
	defer func() {
		if r := recover(); r != nil {
			err = panicerr.WrapPending("Restore panic (rolled back)", panicerr.New(r))
		}
	}()

	if err := cm.validateCompletedWriteOwnersLocked(cp); err != nil {
		return err
	}
	highWater, err := validateCheckpointInstances(cp)
	if err != nil {
		return err
	}
	values := make(map[string]any, len(cm.values))
	maps.Copy(values, cm.values)
	for name, tv := range cp.Channels {
		ch, ok := cm.channels[name]
		if !ok {
			return fmt.Errorf("Restore: channel %q in checkpoint not registered in this ChannelManager", name)
		}
		v, err := unmarshalValue(tv)
		if err != nil {
			return fmt.Errorf("Restore channel %q: %w", name, err)
		}
		if v == nil {
			continue
		}
		if expected := ch.typeRep(); !channelValueTypeMatches(expected, reflect.TypeOf(v)) {
			return fmt.Errorf("Restore: channel %q type mismatch — cp wire type %T vs ChannelManager registered %v",
				name, v, expected)
		}
		values[name] = v
	}

	sends, err := unmarshalSendDirectives(cp.DeferredSends)
	if err != nil {
		return fmt.Errorf("Restore deferred sends: %w", err)
	}
	for _, send := range sends {
		if len(send.Input) > 0 {
			if err := validateSendInput(send.Input, cm.channels); err != nil {
				return fmt.Errorf("restore deferred send input to %q: %w", send.Target, err)
			}
		}
	}
	pending, err := unmarshalChannelWrites(cp.PendingSendWrites)
	if err != nil {
		return fmt.Errorf("Restore pending send writes: %w", err)
	}
	inputs, err := cm.restoreFrontierInputsLocked(cp)
	if err != nil {
		return err
	}
	origin, err := checkpointRestoreOriginOf(cp)
	if err != nil {
		return fmt.Errorf("restore checkpoint origin: %w", err)
	}

	// 私有态只拷贝字节。由具体节点在读取时判断类型是否仍适用。
	var states map[string]taggedValue
	if len(cp.NodeStates) != 0 {
		states = make(map[string]taggedValue, len(cp.NodeStates))
		for k, v := range cp.NodeStates {
			states[k] = v.clone()
		}
	}
	visits := make(map[NodeID]int, len(cp.NodeVisits))
	maps.Copy(visits, cp.NodeVisits)

	// 此处以后不再调用业务解码器，也不再有可失败的校验。
	mixed := cm.hasRestored && !cm.matchesRestoreOriginHeld(origin)
	cm.values = values
	cm.executionProgress = executionProgress{
		graphID:              cp.GraphID,
		taskID:               cp.TaskID,
		inputDigest:          cp.InputDigest,
		visitCount:           visits,
		pendingInterrupts:    appendQueryCopies(nil, cp.PendingInterrupts),
		completedFrontier:    slices.Clone(cp.CompletedFrontier),
		completedWriteOwners: maps.Clone(cp.CompletedWriteOwners),
		completedTargets:     slices.Clone(cp.CompletedTargets),
		consumedAnswers:      slices.Clone(cp.ConsumedAnswers),
		signals:              slices.Clone(cp.Signals),
		completedSignals:     slices.Clone(cp.CompletedSignals),
		recipientKey:         slices.Clone(cp.RecipientKey),
		nodeStates:           states,
		deferredSends:        sends,
		pendingSendWrites:    pending,
		frontierAtExit:       slices.Clone(cp.CurrentFrontier),
		frontierStarted:      cp.FrontierStarted,
		deferredFrontier:     slices.Clone(cp.DeferredFrontier),
		joinProgress:         cloneJoinProgress(cp.JoinProgress),
		frontierInputs:       inputs,
		instanceHighWater:    highWater,
	}
	cm.mixedRestores = mixed
	cm.restoreOrigin = origin
	cm.hasRestored = true
	return nil
}

func (cm *ChannelManager) restoreFrontierInputsLocked(cp *Checkpoint) (map[string][]ChannelWrite, error) {
	if len(cp.FrontierInputs) == 0 {
		return nil, nil
	}
	inputs := make(map[string][]ChannelWrite, len(cp.FrontierInputs))
	for id, serialized := range cp.FrontierInputs {
		writes, err := unmarshalChannelWrites(serialized)
		if err == nil {
			err = validateSendInput(writes, cm.channels)
		}
		if err != nil {
			return nil, fmt.Errorf("%w: restore send input for instance %q: %w", ErrCheckpointNotResumable, id, err)
		}
		inputs[id] = writes
	}
	return inputs, nil
}
