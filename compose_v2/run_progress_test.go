package compose_v2_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"crew-go/compose_v2"
	"crew-go/schema"
)

// 前一任务中断时留下的步骤和成功兄弟属于原任务。顺序复用管理器时，
// 新任务可读已有 channel 值，但不能拿走原步骤，也不能代发旧任务的投递。
func TestFreshRunSeparatesExecutionProgress(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	store := compose_v2.NewInMemoryCheckpointer()
	cm := compose_v2.NewChannelManager()
	seed := compose_v2.LastValue[string]("seed")
	b := compose_v2.WithChannel(compose_v2.NewBuilder(), seed)
	var dispatches, effects, reads atomic.Int32
	b.AddNode("prepare", func(ctx context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		if reads.Add(1) == 1 {
			compose_v2.SendFrom(ctx, compose_v2.SendDirective{Target: "publish"})
		}
		return nil, nil
	})
	b.AddNode("publish", func(context.Context, compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		dispatches.Add(1)
		return nil, nil
	})
	b.AddNode("ask", func(ctx context.Context, ch compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		if v, ok := compose_v2.Get(ch, seed); !ok || v != "keep" {
			return nil, errors.New("missing channel seed")
		}
		if _, ok := compose_v2.GetStepResult[string](ctx, "receipt"); !ok {
			effects.Add(1)
			if err := compose_v2.SaveStepResult(ctx, "receipt", "done"); err != nil {
				return nil, err
			}
		}
		if compose_v2.GetSessionID(ctx) == "first" {
			ans, err := compose_v2.Ask(ctx, &compose_v2.AskQuery{Question: "发布？"})
			if err != nil {
				return nil, err
			}
			if ans.Content != "yes" {
				return nil, errors.New("wrong answer")
			}
		}
		return nil, nil
	})
	g, err := b.AddEdge(compose_v2.StartNode, "prepare").AddEdge(compose_v2.StartNode, "ask").Compile()
	if err != nil {
		t.Fatal(err)
	}
	run := func(cm *compose_v2.ChannelManager, sid string, opts ...compose_v2.RunOption) error {
		return compose_v2.Run(ctx, g, cm, append(opts, compose_v2.WithSessionID(sid), compose_v2.WithCheckpointer(store))...)
	}
	err = run(cm, "first", compose_v2.WithInitialWrites(compose_v2.Write(seed, "keep")))
	ie, ok := compose_v2.IsInterrupt(err)
	if !ok || len(ie.AllQueries()) != 1 || effects.Load() != 1 || dispatches.Load() != 0 {
		t.Fatalf("首任务没有按预期暂停 %v", err)
	}
	id := ie.AllQueries()[0].InterruptID
	first, err := store.LoadNS(ctx, "first", "")
	if err != nil || first == nil || len(first.DeferredSends) != 1 || len(first.CompletedFrontier) != 1 || len(first.NodeStates) == 0 {
		t.Fatalf("首任务没有留下部分提交和步骤记录 %+v，错误 %v", first, err)
	}
	if err := run(cm, "second"); err != nil {
		t.Fatal(err)
	}
	second, err := cm.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if second.TaskID == first.TaskID || second.HasResumableWork() || len(second.ConsumedAnswers) > 0 || second.NodeVisits["prepare"] != 1 ||
		effects.Load() != 2 || dispatches.Load() != 0 {
		t.Fatalf("新任务继承旧进度，累计步骤 %d 次，派发 %d 次，挂起 %d 项，访问 %v", effects.Load(), dispatches.Load(), len(second.PendingInterrupts), second.NodeVisits)
	}
	if err := run(compose_v2.NewChannelManager(), "first", compose_v2.WithResumeAnswers(map[string]*schema.Message{id: schema.UserMessage("yes")})); err != nil {
		t.Fatal(err)
	}
	if effects.Load() != 2 || dispatches.Load() != 1 || reads.Load() != 2 {
		t.Fatalf("原问题应只提交旧投递，累计步骤 %d 次，派发 %d 次，读取 %d 次", effects.Load(), dispatches.Load(), reads.Load())
	}
}

func newProgressGate(t *testing.T) *compose_v2.Graph {
	t.Helper()
	g, err := compose_v2.NewBuilder().AddNode("gate", func(ctx context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		_, err := compose_v2.Ask(ctx, &compose_v2.AskQuery{Question: "继续？"})
		return nil, err
	}).AddEdge(compose_v2.StartNode, "gate").Compile()
	if err != nil {
		t.Fatal(err)
	}
	return g
}

type rejectProgressStart struct {
	compose_v2.NoOpOrchestrationHooks
	err error
}

func (h rejectProgressStart) OnGraphStart(ctx context.Context, _ compose_v2.Channels) (context.Context, error) {
	return ctx, h.err
}

// 在本轮还没有可提交进度时失败，退出路径不得把管理器里的上一次快照写入另一个槽。
// 恢复解码失败也不能把旧快照上的任务 ID 和输入摘要替换成新档的。
func TestRunBeforeProgressCommit(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	g := newProgressGate(t)
	store := compose_v2.NewInMemoryCheckpointer()
	cm := compose_v2.NewChannelManager()
	opts := []compose_v2.RunOption{compose_v2.WithSessionID("previous"), compose_v2.WithCheckpointer(store), compose_v2.WithInputDigest("first")}
	if err := compose_v2.Run(ctx, g, cm, opts...); err == nil {
		t.Fatal("首轮应该挂起")
	}
	saved, err := store.LoadNS(ctx, "previous", "")
	if err != nil || saved == nil || saved.TaskID == "" || saved.InputDigest != "first" || len(saved.PendingInterrupts) != 1 {
		t.Fatalf("没有原始挂起档 %v", err)
	}
	// 无延迟投递的上一版存档仍能正常恢复。
	legacy := *saved
	legacy.SchemaVer = 26
	if err := store.SaveNS(ctx, "previous", "", &legacy); err != nil {
		t.Fatal(err)
	}
	t.Run("start_rejected", func(t *testing.T) {
		refused := errors.New("start rejected")
		runErr := compose_v2.Run(ctx, g, cm, compose_v2.WithSessionID("other"), compose_v2.WithCheckpointer(store), compose_v2.WithHooks(rejectProgressStart{err: refused}))
		other, err := store.LoadNS(ctx, "other", "")
		if !errors.Is(runErr, refused) || other != nil || err != nil {
			t.Fatalf("启动失败后另一个槽被写入 %t，错误 %v / %v", other != nil, runErr, err)
		}
	})
	t.Run("decode_rejected", func(t *testing.T) {
		bad := *saved
		bad.TaskID, bad.InputDigest = "invalid-task", "invalid-digest"
		bad.PendingSendWrites = []compose_v2.SerializedWrite{{Channel: "missing", Type: "unregistered", Data: []byte("0")}}
		runErr := compose_v2.Run(ctx, g, cm, compose_v2.WithResumeFrom(&bad))
		got, err := cm.Snapshot()
		if err != nil || runErr == nil || !strings.Contains(runErr.Error(), "unregistered") {
			t.Fatalf("未命中解码失败 %v / %v", runErr, err)
		}
		if got.TaskID != saved.TaskID || got.InputDigest != saved.InputDigest || len(got.PendingInterrupts) != 1 ||
			got.PendingInterrupts[0].InterruptID != saved.PendingInterrupts[0].InterruptID {
			t.Fatalf("恢复失败后旧问题被换绑到任务 %q、输入 %q", got.TaskID, got.InputDigest)
		}
	})
	answer := compose_v2.WithResumeAnswers(map[string]*schema.Message{saved.PendingInterrupts[0].InterruptID: schema.UserMessage("yes")})
	if err := compose_v2.Run(ctx, g, cm, append(opts, answer)...); err != nil {
		t.Fatal(err)
	}
	if left, err := store.LoadNS(ctx, "previous", ""); err != nil || left != nil {
		t.Fatalf("原问题续跑后仍有存档 %t，错误 %v", left != nil, err)
	}
}

// WithFreshRun 跳过载入时没有可供比较的世代，不能借用上次写入另一个槽的世代。
func TestFreshRunClearsSlotBaseline(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	g := newProgressGate(t)
	store := compose_v2.NewInMemoryCheckpointer()
	cm := compose_v2.NewChannelManager()
	for _, sid := range []string{"one", "two"} {
		err := compose_v2.Run(ctx, g, cm, compose_v2.WithSessionID(sid), compose_v2.WithCheckpointer(store), compose_v2.WithFreshRun(), compose_v2.WithStaleWriteGuard())
		if _, ok := compose_v2.IsInterrupt(err); !ok || errors.Is(err, compose_v2.ErrCheckpointStale) {
			t.Fatalf("新任务 %s 未能挂起 %v", sid, err)
		}
		cp, err := store.LoadNS(ctx, sid, "")
		if err != nil || cp == nil || cp.Epoch == "" || cm.CpEpochBaseline() != cp.Epoch || len(cp.PendingInterrupts) != 1 {
			t.Fatalf("任务 %s 未建立自己的世代 %+v，错误 %v", sid, cp, err)
		}
	}
}
