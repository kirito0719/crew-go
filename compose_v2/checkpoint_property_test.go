package compose_v2_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"crew-go/compose_v2"
)

// 同一个挂起节点有四个使用者。任一使用者修改拿到的问题或私有态，
// 不能改变下一次快照，更不能改变实际在存储中等待回答的问题。
func TestCheckpointOwnership(t *testing.T) {
	for i, label := range []string{"返回的中断", "导出的问题", "导出的节点状态", "恢复来源的节点状态"} {
		t.Run(label, func(t *testing.T) {
			checkCheckpointOwnership(t, "原始问题", "选项", "私有态", byte(i))
		})
	}
}

func FuzzCheckpointOwnership(f *testing.F) {
	f.Add("继续？", "是", "记录", byte(0))
	f.Add("", "\x00", "", byte(1))
	f.Add("phase:a:1", "{}", "\x00\"\n", byte(2))
	f.Add("a/b#1", "a@2", "中", byte(3))
	f.Fuzz(checkCheckpointOwnership)
}

func checkCheckpointOwnership(t *testing.T, question, option, state string, side byte) {
	t.Helper()
	if len(question)+len(option)+len(state) > 4096 {
		t.Skip()
	}
	question = "q:" + strings.ToValidUTF8(question, "�")
	option = strings.ToValidUTF8(option, "�")
	state = "v:" + strings.ToValidUTF8(state, "�")
	g, err := compose_v2.NewBuilder().AddNode("ask", func(ctx context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		if err := compose_v2.SaveNodeState(ctx, state); err != nil {
			return nil, err
		}
		_, err := compose_v2.Ask(ctx, &compose_v2.AskQuery{
			Question: question, Options: []string{option}, ResponseSchema: json.RawMessage(`{"type":"string"}`),
		})
		return nil, err
	}).AddEdge(compose_v2.StartNode, "ask").AddEdge("ask", compose_v2.EndNode).Compile()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	store := compose_v2.NewInMemoryCheckpointer()
	cm := compose_v2.NewChannelManager()
	err = compose_v2.Run(ctx, g, cm, compose_v2.WithCheckpointer(store), compose_v2.WithSessionID("snapshot"))
	ie, ok := compose_v2.IsInterrupt(err)
	if !ok || len(ie.AllQueries()) != 1 {
		t.Fatalf("没有按预期挂起 %v", err)
	}
	q := ie.AllQueries()[0]
	id := q.InterruptID
	want, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	check := func(cp *compose_v2.Checkpoint) {
		t.Helper()
		if cp == nil || len(cp.PendingInterrupts) != 1 || len(cp.NodeStates) != 1 {
			t.Fatalf("挂起档缺少问题或节点状态 %+v", cp)
		}
		p := cp.PendingInterrupts[0]
		if id == "" || p.InterruptID != id || p.Question != question || len(p.Options) != 1 ||
			p.Options[0] != option || string(p.ResponseSchema) != `{"type":"string"}` {
			t.Fatalf("挂起问题被改写 %+v", p)
		}
		for _, v := range cp.NodeStates {
			if !bytes.Equal(v.Data, want) {
				t.Fatalf("私有态被改写，期望 %s，实际 %s", want, v.Data)
			}
		}
	}
	snapshot := func() *compose_v2.Checkpoint {
		t.Helper()
		cp, err := cm.SnapshotForGraph(g)
		if err != nil {
			t.Fatal(err)
		}
		check(cp)
		return cp
	}
	cp := snapshot()
	changeQuery := func(query *compose_v2.AskQuery) {
		query.Question += "!"
		query.Options[0] += "!"
		query.ResponseSchema[2] = 'x'
	}
	changeState := func(src *compose_v2.Checkpoint) {
		for _, v := range src.NodeStates {
			v.Data[1] = 'x'
		}
	}
	switch side % 4 {
	case 0:
		changeQuery(q)
	case 1:
		changeQuery(cp.PendingInterrupts[0])
	case 2:
		changeState(cp)
	case 3:
		data, err := compose_v2.MarshalCheckpoint(cp)
		if err != nil {
			t.Fatal(err)
		}
		src, err := compose_v2.UnmarshalCheckpoint(data)
		if err != nil {
			t.Fatal(err)
		}
		check(src)
		cm = compose_v2.NewChannelManager()
		if err := cm.Restore(src); err != nil {
			t.Fatal(err)
		}
		changeState(src)
		changeQuery(src.PendingInterrupts[0])
	}
	snapshot()
	saved, err := store.LoadNS(ctx, "snapshot", "")
	if err != nil {
		t.Fatal(err)
	}
	check(saved)
}

// 失败的覆盖不能留下半份存档。成功的覆盖要整体替换运行进度，
// 同时保留调用方注册、但新档没有写入的 channel。
func FuzzCheckpointRestore(f *testing.F) {
	f.Add("task", "input", uint8(3))
	f.Add("", "", uint8(0))
	f.Add("a\x00b", "c#d", uint8(255))
	f.Fuzz(func(t *testing.T, task, digest string, visits byte) {
		if len(task)+len(digest) > 4096 {
			t.Skip()
		}
		task, digest = strings.ToValidUTF8(task, "�"), strings.ToValidUTF8(digest, "�")
		cm := compose_v2.NewChannelManager()
		name := compose_v2.LastValue[string]("name")
		if err := compose_v2.RegisterChannel(cm, name); err != nil {
			t.Fatal(err)
		}
		if err := cm.ApplyAll([]compose_v2.ChannelWrite{compose_v2.Write(name, "keep")}); err != nil {
			t.Fatal(err)
		}
		cp := &compose_v2.Checkpoint{
			TaskID: task, InputDigest: digest,
			NodeVisits:      map[compose_v2.NodeID]int{"ask": int(visits) + 1},
			CurrentFrontier: []compose_v2.FrontierMember{{NodeID: "ask"}}, FrontierStarted: true,
			PendingInterrupts: []*compose_v2.AskQuery{{InterruptID: "pending", Question: "确认"}},
			ConsumedAnswers:   []string{"spent"}, CompletedTargets: []compose_v2.NodeID{"done"},
			DeferredSends:     []compose_v2.SerializedSend{{Target: "after", InstanceID: "i1"}},
			PendingSendWrites: []compose_v2.SerializedWrite{{Channel: "name", Type: "string", Data: json.RawMessage(`"later"`)}},
		}
		if err := cm.Restore(cp); err != nil {
			t.Fatal(err)
		}
		read := func() *compose_v2.Checkpoint {
			t.Helper()
			out, err := cm.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			return out
		}
		before := read()
		if before.TaskID != task || before.InputDigest != digest {
			t.Errorf("身份丢失，恢复后 task=%q digest=%q", before.TaskID, before.InputDigest)
		}
		if !before.HasResumableWork() || len(before.ConsumedAnswers) != 1 || len(before.PendingSendWrites) != 1 {
			t.Fatal("对照档缺少运行进度")
		}
		invalid := &compose_v2.Checkpoint{TaskID: "invalid", FrontierInputs: map[string][]compose_v2.SerializedWrite{"unknown": nil}}
		if err := cm.Restore(invalid); !errors.Is(err, compose_v2.ErrCheckpointNotResumable) {
			t.Fatalf("缺失对应实例的输入应被拒绝，实际 %v", err)
		}
		wire := func(cp *compose_v2.Checkpoint) []byte {
			t.Helper()
			data, err := compose_v2.MarshalCheckpoint(cp)
			if err != nil {
				t.Fatal(err)
			}
			return data
		}
		if !bytes.Equal(wire(before), wire(read())) {
			t.Fatal("恢复失败后原进度发生变化")
		}
		if err := cm.Restore(&compose_v2.Checkpoint{}); err != nil {
			t.Fatal(err)
		}
		after := read()
		if after.HasResumableWork() || after.TaskID != "" || after.InputDigest != "" || after.FrontierStarted || after.InstanceHighWater != 0 ||
			len(after.ConsumedAnswers)+len(after.NodeVisits)+len(after.CompletedTargets)+len(after.DeferredSends)+len(after.PendingSendWrites) != 0 {
			t.Fatalf("恢复空档后残留旧进度 %+v", after)
		}
		if !bytes.Equal(after.Channels["name"].Data, []byte(`"keep"`)) {
			t.Fatal("新档中缺失的 channel 应保持原值")
		}
	})
}

type modifyingValue int

func (*modifyingValue) UnmarshalJSON(data []byte) error {
	data[0] = '9'
	return errors.New("拒绝解码")
}

func TestCheckpointDecoderCannotRewriteSource(t *testing.T) {
	compose_v2.RegisterValueType[modifyingValue]("test/modifying-value")
	ch := compose_v2.LastValue[modifyingValue]("value")
	cm := compose_v2.NewChannelManager()
	if err := compose_v2.RegisterChannel(cm, ch); err != nil {
		t.Fatal(err)
	}
	if err := cm.ApplyAll([]compose_v2.ChannelWrite{compose_v2.Write(ch, modifyingValue(1))}); err != nil {
		t.Fatal(err)
	}
	cp, err := cm.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err := cm.Restore(cp); err == nil || !strings.Contains(err.Error(), "拒绝解码") {
		t.Fatalf("预期自定义解码错误，实际 %v", err)
	}
	if got := string(cp.Channels["value"].Data); got != "1" {
		t.Fatalf("解码器将源存档改成了 %q", got)
	}
}
