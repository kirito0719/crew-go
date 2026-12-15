package compose_v2

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	"crew-go/schema"
)

func TestInstanceNumberBoundaries(t *testing.T) {
	a, okA := instanceFanoutIndex("izij8cl")
	b, okB := instanceFanoutIndex("izik3b0")
	if !okA || !okB || a != 2147446533 || b != 2147486652 {
		t.Errorf("不同实例不能共用子图位置，得到 %d 与 %d", a, b)
	}
	for _, cp := range []*Checkpoint{
		{SchemaVer: CheckpointSchemaVer, InstanceHighWater: math.MaxUint64},
		{SchemaVer: 25, CurrentFrontier: []FrontierMember{{NodeID: "worker", InstanceID: "izik3b0"}}},
		{CurrentFrontier: []FrontierMember{{NodeID: "worker", InstanceID: "i3w5e11264sgsf"}}},
	} {
		before := instanceCounter.Load()
		err := NewChannelManager().Restore(cp)
		after := instanceCounter.Load()
		if !errors.Is(err, ErrCheckpointNotResumable) || before != after {
			t.Errorf("越界存档影响进程，计数 %d → %d，错误 %v", before, after, err)
		}
	}
	cm := NewChannelManager()
	cp := &Checkpoint{SchemaVer: CheckpointSchemaVer, InstanceHighWater: math.MaxInt64 - 1}
	if err := cm.Restore(cp); err != nil {
		t.Fatal(err)
	}
	if _, err := cm.reserveInstances(2); !errors.Is(err, ErrRunAborted) {
		t.Fatalf("剩余一个序号时整批必须拒绝，实际 %v", err)
	}
	if id, err := cm.reserveInstances(1); err != nil || id != math.MaxInt64 {
		t.Fatalf("被拒批次占用了最后一号 %d，错误 %v", id, err)
	}
	if _, err := cm.reserveInstances(1); !errors.Is(err, ErrRunAborted) {
		t.Fatalf("不能从最大序号回绕，实际 %v", err)
	}
}

// 同一组原始字节按不同字段切开，不能共用私有态、钩子或断点。
func TestPositionFieldBoundaries(t *testing.T) {
	a, b := NodeID("a\x00b"), NodeID("a")
	if nodeStateKey(a, "c", 0) == nodeStateKey(b, "b\x00c", 0) {
		t.Error("两个节点实例共用私有态")
	}
	if nodeHookScope("start", a, "c", 0) == nodeHookScope("start", b, "b\x00c", 0) {
		t.Error("两个钩子使用了同一个相位")
	}
	cm := NewChannelManager()
	at := func(nodes ...NodeID) string {
		return breakpointInterruptID(cm, "ns", nil, nil, nodes, nil)
	}
	if at("a,b", "c") == at("a", "b,c") {
		t.Error("逗号改变了断点成员边界")
	}
	x := breakpointInterruptID(cm, "ns", []FrontierMember{{NodeID: a, InstanceID: "c"}}, nil, nil, nil)
	y := breakpointInterruptID(cm, "ns", []FrontierMember{{NodeID: b, InstanceID: "b\x00c"}}, nil, nil, nil)
	if x == y {
		t.Error("两个实例共用断点 ID")
	}
}

// 相同字节按不同层切开，嵌套键只认这一条链。特殊标签也可以是业务传来的普通值。
func FuzzStateScopeChain(f *testing.F) {
	for _, seed := range []string{"a", "entry", "tool", "tool_hook", "tool_middleware", "sealed", "parent", "framed", "a\x00tool"} {
		f.Add(seed, "sealed", "b")
	}
	f.Add("handover\x0011:x", "xx;", "step")
	f.Add("tool_memo\x0011:x", "xx;", "step")
	f.Add("tool", "entry", "charge")
	f.Add("tool_hook", "charge", "step")
	f.Fuzz(func(t *testing.T, a, b, c string) {
		if len(a)+len(b)+len(c) > 4096 {
			t.Skip()
		}
		const sep = "\x00sealed\x00"
		base := withNodeStateAccessor(t.Context(), NewChannelManager(), "node", "", 0)
		key := func(parts ...string) string {
			ctx := base
			for _, part := range parts {
				ctx = WithNodeStateSealed(ctx, part)
			}
			return nodeStateAccessorFrom(ctx).base()
		}
		keys := []string{key(a, b, c), key(a+sep+b, c), key(a, b+sep+c), key(a + sep + b + sep + c)}
		if key(a, b, c) != keys[0] {
			t.Fatal("同一条分域链的私有态键漂移")
		}
		slices.Sort(keys)
		if len(slices.Compact(keys)) != 4 {
			t.Fatal("分域层次被参数里的分隔符覆盖")
		}
	})
}

func TestScopeUpgrade(t *testing.T) {
	root := &nodeStateAccessor{cm: NewChannelManager(), key: "root"}
	for _, names := range [][2]string{{"tool", "charge"}, {"tool", "entry"}, {"tool_hook", "charge"}} {
		first, second := "sealed\x00"+names[0], "sealed\x00"+names[1]
		p := scopedOf(scopedOf(root, first), second)
		if p.scope != first+"\x00"+second {
			t.Errorf("旧版嵌套步骤 %q 的分域发生了变化", names)
		}
	}
	// 子调用身份的各字段已有长度。相位里的分隔符不应改变交接时的私有态。
	handover := "sealed\x00handover\x003:key;10:OnTool\x00abc;1:k;"
	if actual := scopedOf(root, handover); actual.scope != handover {
		t.Error("带钩子相位的旧版子调用身份被重编码")
	}
	for _, part := range []string{
		"tc\x00sealed\x000", "sealed\x00tool\x00entry",
		"sealed\x00tool_hook\x00OnToolStart\x00tc\x00cond\x000",
		"sealed\x00tool_middleware\x00entry\x00sealed\x000",
		"sealed\x00approval_ask\x00framed\x00parent\x000",
		"sealed\x00tool", "sealed\x00entry", "cond\x00entry\x00\x000\x001",
	} {
		if encoded, _ := stateScopePart(part); encoded != part {
			t.Fatalf("原本合法的分域 %q 改变了编码", part)
		}
	}
}

func TestNestedStateAndRecipientBoundaries(t *testing.T) {
	ctx := withNodeStateAccessor(t.Context(), NewChannelManager(), "node", "", 0)
	s := WithNodeStateSealed(ctx, "a")
	deep := WithNodeStateSealed(s, "b")
	flat := WithNodeStateSealed(ctx, "a\x00sealed\x00b")
	if err := SaveNodeState(deep, "private"); err != nil {
		t.Fatal(err)
	}
	if got, ok := GetNodeState[string](deep); !ok || got != "private" {
		t.Fatal("原作用域读不到节点私有态")
	}
	if _, ok := GetNodeState[string](flat); ok {
		t.Error("单层作用域读到了两层作用域的私有态")
	}
	x := SignalRecipient(s, "b\x00c")
	y := SignalRecipient(WithNodeStateSealed(ctx, "a\x00b"), "c")
	if x == "" || x == y || x != SignalRecipient(s, "b\x00c") {
		t.Error("作用域和标签之间的分隔符导致信号收件人重合或漂移")
	}
}

// 旧图的三个位置来自 45846e5。含 NUL 节点的私有态可能有歧义，须在派发前保留原档并拒绝接管。
func TestPositionUpgrade(t *testing.T) {
	site := InterruptSite{TaskID: "task", GraphNS: "ns", NodeID: "node", InstanceID: "instance",
		ToolCallID: "call", InToolCall: true, Phase: "p\x00s", AnswerScope: "a"}
	if site.InterruptID() != "cfede44c8e90d98b" || nodeStateKey("node", "instance", 7) != "eed0033ea0f006d4" ||
		breakpointInterruptID(NewChannelManager(), "ns", nil, nil, []NodeID{"one", "two"}, nil) != "7ffaa64c7289bcc5" {
		t.Fatal("普通问题、私有态或断点的身份与旧版不一致")
	}
	const node NodeID = "a\x00b"
	calls := 0
	g, err := NewBuilder().AddNode(node, func(context.Context, Channels) ([]ChannelWrite, error) {
		calls++
		return nil, nil
	}).AddEdge(StartNode, node).AddEdge(node, EndNode).Compile()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	store := NewInMemoryCheckpointer()
	cp := &Checkpoint{GraphID: "graph-v1:18a9cc589b7592690a83ed1332dc4c5f6c2584847377fcc5abedfc92c95aeb30",
		Status: CPStatusPending, TaskID: "old", CurrentFrontier: []FrontierMember{{NodeID: node}},
		PendingInterrupts: []*AskQuery{{InterruptID: "old-query", Question: "继续？"}}}
	if err := store.SaveNS(ctx, "sid", "", cp); err != nil {
		t.Fatal(err)
	}
	err = Run(ctx, g, NewChannelManager(), WithCheckpointer(store), WithSessionID("sid"))
	saved, loadErr := store.LoadNS(ctx, "sid", "")
	if !errors.Is(err, ErrGraphIDConflict) || calls != 0 || loadErr != nil || saved == nil || saved.GraphID != cp.GraphID ||
		len(saved.PendingInterrupts) != 1 || saved.PendingInterrupts[0].InterruptID != "old-query" {
		t.Fatalf("旧档未保留或已执行节点 %d 次，执行错误 %v，回读错误 %v", calls, err, loadErr)
	}
}

func TestResumeCompletedInstanceAfterRestart(t *testing.T) {
	old := instanceCounter.Swap(0)
	t.Cleanup(func() { instanceCounter.Store(old) })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	store := NewInMemoryCheckpointer()
	var receipts []string
	dispatch := func(ctx context.Context) {
		SendFrom(ctx, SendDirective{Target: "worker"})
	}
	g, err := NewBuilder().
		AddNode("start", func(ctx context.Context, _ Channels) ([]ChannelWrite, error) {
			dispatch(ctx)
			return nil, nil
		}).
		AddNode("worker", func(ctx context.Context, _ Channels) ([]ChannelWrite, error) {
			a, err := Ask(ctx, &AskQuery{Question: "worker"})
			if err == nil {
				receipts = append(receipts, a.Content)
			}
			return nil, err
		}).
		AddNode("gate", func(ctx context.Context, _ Channels) ([]ChannelWrite, error) {
			if len(receipts) == 1 {
				if _, err := Ask(ctx, &AskQuery{Question: "gate"}); err != nil {
					return nil, err
				}
				dispatch(ctx)
			}
			return nil, nil
		}).
		AddEdge(StartNode, "start").AddEdge("worker", "gate").AddEdge("gate", EndNode).Compile()
	if err != nil {
		t.Fatal(err)
	}
	answers := map[string]*schema.Message{}
	run := func() error {
		return Run(ctx, g, NewChannelManager(), WithCheckpointer(store), WithSessionID("restart"), WithResumeAnswers(answers))
	}
	for i, q := range []string{"worker", "gate", "worker"} {
		if i == 2 {
			// 前一个 worker 已离开调度队列，只剩没有实例号的 gate。
			cp, err := store.LoadNS(ctx, "restart", "")
			if err != nil || cp == nil || len(cp.CurrentFrontier) != 1 || cp.CurrentFrontier[0].NodeID != "gate" ||
				cp.CurrentFrontier[0].InstanceID != "" || len(cp.ConsumedAnswers) != 1 {
				t.Fatalf("未到达静态中断边界 %+v，错误 %v", cp, err)
			}
			wire, err := MarshalCheckpoint(cp)
			if err != nil {
				t.Fatal(err)
			}
			cp, err = UnmarshalCheckpoint(wire)
			if err != nil {
				t.Fatal(err)
			}
			instanceCounter.Store(0)
			store = NewInMemoryCheckpointer()
			if err := store.SaveNS(ctx, "restart", "", cp); err != nil {
				t.Fatal(err)
			}
		}
		err := run()
		ie, ok := IsInterrupt(err)
		if !ok || len(ie.AllQueries()) != 1 || ie.AllQueries()[0].Question != q {
			t.Fatalf("第 %d 步应询问 %s，回执 %v，实际 %v", i, q, receipts, err)
		}
		id := ie.AllQueries()[0].InterruptID
		if id == "" || answers[id] != nil {
			t.Fatalf("第 %d 步重复问题 ID %q", i, id)
		}
		answers[id] = schema.UserMessage([]string{"first", "next", "second"}[i])
	}
	if err := run(); err != nil || !slices.Equal(receipts, []string{"first", "second"}) {
		t.Fatalf("实例回执 %v，错误 %v", receipts, err)
	}
}
