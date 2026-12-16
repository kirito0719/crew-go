package compose_v2_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"crew-go/compose_v2"
)

// 模拟数据库保存 JSON 对象时重新排列键，不改调用方的快照。
type reorderedQuestionStore struct{ compose_v2.Checkpointer }

func (s reorderedQuestionStore) SaveNS(ctx context.Context, sid, ns string, cp *compose_v2.Checkpoint) error {
	if len(cp.PendingInterrupts) != 1 || cp.PendingInterrupts[0].Question != "two" {
		return s.Checkpointer.SaveNS(ctx, sid, ns, cp)
	}
	saved, q := *cp, *cp.PendingInterrupts[0]
	q.ResponseSchema = []byte(`{"type":"object","required":["x"]}`)
	saved.PendingInterrupts = []*compose_v2.AskQuery{&q}
	return s.Checkpointer.SaveNS(ctx, sid, ns, &saved)
}

// 同一管理器连续接管自己的进度，既要识别后端实际写入的新世代，也要识别无后端的导出快照。
func TestResumeManagerTracksPublishedProgress(t *testing.T) {
	for _, mode := range []string{"auto", "explicit", "preload", "export", "reorder"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			const sid, ns = "agent", "parent/review"
			var accepted []string
			ask := func(q string) compose_v2.NodeFunc {
				return func(ctx context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
					query := &compose_v2.AskQuery{Question: q}
					if mode == "reorder" && q == "two" {
						query.ResponseSchema = []byte(`{"required":["x"],"type":"object"}`)
					}
					answer, err := compose_v2.Ask(ctx, query)
					if err != nil {
						return nil, err
					}
					accepted = append(accepted, q+"/"+answer.Content)
					return nil, nil
				}
			}
			g, err := compose_v2.NewBuilder().AddNode("first", ask("one")).AddNode("second", ask("two")).
				AddEdge(compose_v2.StartNode, "first").AddEdge("first", "second").Compile()
			if err != nil {
				t.Fatal(err)
			}
			cm := compose_v2.NewChannelManager()
			var store compose_v2.Checkpointer = compose_v2.NewInMemoryCheckpointer()
			if mode == "reorder" {
				store = reorderedQuestionStore{store}
			}
			opts := []compose_v2.RunOption{compose_v2.WithSessionID(sid), compose_v2.WithRunNS(ns)}
			if mode != "export" {
				opts = append(opts, compose_v2.WithCheckpointer(store), compose_v2.WithStaleWriteGuard())
			}
			switch mode {
			case "auto":
				opts = append(opts, compose_v2.WithDurability(compose_v2.DurabilitySync))
			case "reorder":
				opts = append(opts, compose_v2.WithDurability(compose_v2.DurabilityAsync))
			}
			err = compose_v2.Run(ctx, g, cm, opts...)
			for _, q := range []string{"one", "two"} {
				_, answer := graphConflictAnswer(t, err, q)
				var cp *compose_v2.Checkpoint
				if mode == "export" {
					cp, err = cm.SnapshotForGraph(g)
				} else {
					cp, err = store.LoadNS(ctx, sid, ns)
				}
				if err != nil || cp == nil || cp.TaskID == "" || len(cp.PendingInterrupts) != 1 || cp.PendingInterrupts[0].Question != q {
					t.Fatalf("缺少问题 %s 的存档，错误 %v", q, err)
				}
				next := append(slices.Clone(opts), answer)
				if mode != "auto" && mode != "reorder" {
					raw, err := compose_v2.MarshalCheckpoint(cp)
					if err != nil {
						t.Fatal(err)
					}
					reloaded, err := compose_v2.UnmarshalCheckpoint(raw)
					if err != nil {
						t.Fatal(err)
					}
					if mode == "preload" {
						// 查看快照不能替换已持久化的来源。
						if _, err := cm.SnapshotForGraph(g); err != nil {
							t.Fatal(err)
						}
						if err := cm.Restore(reloaded); err != nil {
							t.Fatal(err)
						}
					}
					next = append(next, compose_v2.WithResumeFrom(reloaded))
				}
				err = compose_v2.Run(ctx, g, cm, next...)
			}
			if err != nil || !slices.Equal(accepted, []string{"one/approve-original", "two/approve-original"}) {
				t.Fatalf("连续恢复未完成，实际答复 %v，错误 %v", accepted, err)
			}
			if left, err := store.LoadNS(ctx, sid, ns); err != nil || left != nil {
				t.Fatalf("完成后仍有存档 %t，错误 %v", left != nil, err)
			}
			if mode == "export" {
				final, err := cm.SnapshotForGraph(g)
				if err != nil {
					t.Fatal(err)
				}
				if err := compose_v2.Run(ctx, g, cm, compose_v2.WithResumeFrom(final)); err != nil || len(accepted) != 2 {
					t.Fatalf("已完成快照应幂等返回，实际答复 %v，错误 %v", accepted, err)
				}
			}
		})
	}
}

// 入口终止尚未选中当前任务时，不能把复用管理器的上一个任务 ID 盖在终局标记上。
func TestTerminalConflictBeforeTaskSelection(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cm, store := compose_v2.NewChannelManager(), compose_v2.NewInMemoryCheckpointer()
	g := newProgressGate(t)
	run := func(sid string, extra ...compose_v2.RunOption) error {
		opts := []compose_v2.RunOption{compose_v2.WithCheckpointer(store), compose_v2.WithSessionID(sid), compose_v2.WithStaleWriteGuard()}
		return compose_v2.Run(ctx, g, cm, append(opts, extra...)...)
	}
	_, answer := graphConflictAnswer(t, run("previous"), "继续？")
	previous := cm.TaskID()
	reject := compose_v2.WithHooks(rejectProgressStart{err: errors.Join(compose_v2.ErrRunAborted, compose_v2.ErrGraphIDConflict)})
	runErr := run("other", reject)
	cp, err := store.LoadNS(ctx, "other", "")
	if previous == "" || !errors.Is(runErr, compose_v2.ErrRunAborted) || err != nil || cp == nil || cp.Status != compose_v2.CPStatusAborted || cp.TaskID != "" {
		t.Fatalf("终局标记的任务归属错误，旧任务 %q，标记 %+v，错误 %v / %v", previous, cp, runErr, err)
	}
	if err := run("previous", answer); err != nil {
		t.Fatal(err)
	}
}

// 同一世代只能代表同一份现场。显式来源丢失活动帧时，不能当作完成快照清掉仍挂起的目标。
func TestResumeRejectsDifferentContentAtSameEpoch(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	store := compose_v2.NewInMemoryCheckpointer()
	g := newProgressGate(t)
	run := func(extra ...compose_v2.RunOption) error {
		opts := []compose_v2.RunOption{compose_v2.WithCheckpointer(store), compose_v2.WithSessionID("active")}
		return compose_v2.Run(ctx, g, compose_v2.NewChannelManager(), append(opts, extra...)...)
	}
	id, answer := graphConflictAnswer(t, run(), "继续？")
	cp, err := store.LoadNS(ctx, "active", "")
	if err != nil || cp == nil || cp.Epoch == "" {
		t.Fatalf("缺少首轮存档 %v", err)
	}
	other := *cp
	other.CurrentFrontier, other.PendingInterrupts, other.FrontierStarted = nil, nil, false
	hooks := &compose_v2.RecordingHooks{}
	runErr := run(compose_v2.WithResumeFrom(&other), compose_v2.WithHooks(hooks))
	starts, _ := hooks.SnapshotGraphLifecycle()
	after, err := store.LoadNS(ctx, "active", "")
	if !errors.Is(runErr, compose_v2.ErrCheckpointStale) || starts != 0 || err != nil || after == nil || after.Epoch != cp.Epoch || len(after.PendingInterrupts) != 1 || after.PendingInterrupts[0].InterruptID != id {
		t.Fatalf("同世代内容错位，图启动 %d 次，保留原档 %t，错误 %v / %v", starts, after != nil, runErr, err)
	}
	// 反过来，目标已无待办，原来的副本也不能凭相同世代重新执行一次。
	if err := store.SaveNS(ctx, "active", "", &other); err != nil {
		t.Fatal(err)
	}
	if err := run(compose_v2.WithResumeFrom(cp), answer); !errors.Is(err, compose_v2.ErrCheckpointStale) {
		t.Fatalf("目标已结束，仍然执行了旧副本 %v", err)
	}
	if err := store.SaveNS(ctx, "active", "", cp); err != nil {
		t.Fatal(err)
	}
	if err := run(answer); err != nil {
		t.Fatal(err)
	}
}

func TestResumeKeepsValidatedSourceThroughStartHook(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	store, g := compose_v2.NewInMemoryCheckpointer(), newProgressGate(t)
	opts := []compose_v2.RunOption{compose_v2.WithCheckpointer(store), compose_v2.WithSessionID("source")}
	id, answer := graphConflictAnswer(t, compose_v2.Run(ctx, g, compose_v2.NewChannelManager(), opts...), "继续？")
	cp, err := store.LoadNS(ctx, "source", "")
	if err != nil || cp == nil {
		t.Fatalf("缺少待答档 %v", err)
	}
	copyOfSource := *cp
	hooks := &checkpointScopeHook{selectScope: func(ctx context.Context, _ string) context.Context {
		copyOfSource.CurrentFrontier, copyOfSource.PendingInterrupts, copyOfSource.FrontierStarted = nil, nil, false
		return ctx
	}}
	runErr := compose_v2.Run(ctx, g, compose_v2.NewChannelManager(), append(opts, compose_v2.WithResumeFrom(&copyOfSource), compose_v2.WithHooks(hooks))...)
	paused, ok := compose_v2.IsInterrupt(runErr)
	if hooks.starts != 1 || !ok || len(paused.AllQueries()) != 1 || paused.AllQueries()[0].InterruptID != id {
		t.Fatalf("启动钩子改变了已经确认的待答现场 %v", runErr)
	}
	if err := compose_v2.Run(ctx, g, compose_v2.NewChannelManager(), append(opts, answer)...); err != nil {
		t.Fatal(err)
	}
}

type replaceOnResumeEnd struct {
	compose_v2.NoOpOrchestrationHooks
	store   compose_v2.Checkpointer
	err     error
	changed bool
}

func (h *replaceOnResumeEnd) OnGraphEnd(ctx context.Context, _ compose_v2.Channels, _ error) context.Context {
	current, err := h.store.LoadNS(ctx, "owned", "")
	if err != nil || current == nil || current.Status != compose_v2.CPStatusResuming {
		h.err = err
		return ctx
	}
	replacement := *current
	replacement.PendingInterrupts = slices.Clone(current.PendingInterrupts)
	q := *current.PendingInterrupts[0]
	q.Question = "更换后的问题"
	replacement.PendingInterrupts[0] = &q
	h.err = h.store.SaveNS(ctx, "owned", "", &replacement)
	h.changed = true
	return ctx
}

// 即便任务、图、状态和世代号都一致，已被替换的现场也不能被本次成功出口清掉。
func TestResumeKeepsReplacedSlotAtExit(t *testing.T) {
	for _, guard := range []bool{true, false} {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		store, g := compose_v2.NewInMemoryCheckpointer(), newProgressGate(t)
		opts := []compose_v2.RunOption{compose_v2.WithCheckpointer(store), compose_v2.WithSessionID("owned")}
		if guard {
			opts = append(opts, compose_v2.WithStaleWriteGuard())
		}
		_, answer := graphConflictAnswer(t, compose_v2.Run(ctx, g, compose_v2.NewChannelManager(), opts...), "继续？")
		h := &replaceOnResumeEnd{store: store}
		runErr := compose_v2.Run(ctx, g, compose_v2.NewChannelManager(), append(opts, answer, compose_v2.WithHooks(h))...)
		after, err := store.LoadNS(ctx, "owned", "")
		if !h.changed || h.err != nil || err != nil || !errors.Is(runErr, compose_v2.ErrCheckpointStale) || after == nil || len(after.PendingInterrupts) != 1 || after.PendingInterrupts[0].Question != "更换后的问题" {
			t.Errorf("守卫 %t，替换 %t，保留 %t，执行错误 %v，存储错误 %v / %v", guard, h.changed, after != nil, runErr, h.err, err)
		}
	}
}
