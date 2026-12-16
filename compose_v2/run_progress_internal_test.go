package compose_v2

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

// 完成回执已经向父节点交付信号和已兑付的答案。子图入口重放成功时并没有载入新的执行进度，
// 此时管理器可能属于之前的任务，不能用其中的旧决定覆盖父节点刚收到的结果。
func TestNestedReplaySkipsPreviousProgress(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	g, err := NewBuilder().AddNode("child", func(context.Context, Channels) ([]ChannelWrite, error) {
		return nil, errors.New("unexpected child execution")
	}).AddEdge(StartNode, "child").Compile()
	if err != nil {
		t.Fatal(err)
	}
	cm := NewChannelManager()
	signal := func(value string) []SignalRecord {
		return []SignalRecord{{Kind: "decision", Dest: "parent", Value: value}}
	}
	if err := cm.Restore(&Checkpoint{TaskID: "previous", Signals: signal("old"), ConsumedAnswers: []string{"old"}}); err != nil {
		t.Fatal(err)
	}
	const sid, ns = "next", "child"
	store := NewInMemoryCheckpointer()
	source := &Checkpoint{GraphID: g.CheckpointIdentity(), Status: CPStatusCompleted, TaskID: "next", Signals: signal("new"), ConsumedAnswers: []string{"new"}}
	if err := store.SaveNS(ctx, sid, ns, source); err != nil {
		t.Fatal(err)
	}
	scope, ledger := &signalScope{}, &answerLedger{}
	outer := withSignalScope(withAnswerLedger(ctx, ledger), scope)
	child, claim := OccupySlot(WithGraphNS(WithCheckpointerCtx(outer, store), ns), sid)
	receipt := &NestedCompletion{sid: sid, ns: ns}
	receipt.replay = func(_ context.Context, _ Checkpointer, cp *Checkpoint, _ bool) (bool, error) {
		if cp == nil || cp.Status != CPStatusCompleted {
			return false, errors.New("missing receipt")
		}
		EmitSignals(outer, Signals{items: cp.Signals})
		for _, id := range cp.ConsumedAnswers {
			getAnswerLedger(outer).record(id)
		}
		return true, nil
	}
	child = context.WithValue(child, nestedCallKey{}, receipt)
	if err := Run(child, g, cm, WithCheckpointer(store), WithSessionID(sid), WithRunNS(ns), WithSlotClaim(claim)); err != nil {
		t.Fatal(err)
	}
	if got, ids := scope.drain(), drainAnswerLedger(ledger); !slices.Equal(got, signal("new")) || !slices.Equal(ids, []string{"new"}) {
		t.Fatalf("重放后父节点收到信号 %+v，已兑付 %v", got, ids)
	}
}
