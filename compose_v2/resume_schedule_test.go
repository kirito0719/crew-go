package compose_v2_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"crew-go/compose_v2"
	"crew-go/schema"
)

// 同一份进度中，待执行、已完成、等待收尾和待投递的实例各占一个位置。
// 发出者只是对已完成实例的引用，多条投递可以来自同一个发出者。
func TestResumeScheduleIdentity(t *testing.T) {
	var reads, writes atomic.Int32
	b := compose_v2.NewBuilder().WithName("resume-schedule")
	b.AddNode("start", func(ctx context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		compose_v2.SendFrom(ctx, compose_v2.SendDirective{Target: "fork"})
		return nil, nil
	})
	var retired string
	b.AddNode("fork", func(ctx context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		retired = compose_v2.GetCurrentInstanceID(ctx)
		compose_v2.SendFrom(ctx, compose_v2.SendDirective{Target: "read"}, compose_v2.SendDirective{Target: "approve"})
		return nil, nil
	})
	b.AddNode("read", func(ctx context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		reads.Add(1)
		compose_v2.SendFrom(ctx, compose_v2.SendDirective{Target: "write"}, compose_v2.SendDirective{Target: "write"})
		return nil, nil
	})
	var answers atomic.Int32
	b.AddNode("approve", func(ctx context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		ans, err := compose_v2.Ask(ctx, &compose_v2.AskQuery{Question: "确认提交？"})
		if err != nil {
			return nil, err
		}
		if ans.Content != "yes" {
			return nil, fmt.Errorf("unexpected answer %q", ans.Content)
		}
		answers.Add(1)
		return nil, nil
	})
	b.AddNode("write", func(context.Context, compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		writes.Add(1)
		return nil, nil
	})
	g, err := b.AddEdge(compose_v2.StartNode, "start").Compile()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	const sid, ns = "checkout", "orders"
	store := compose_v2.NewInMemoryCheckpointer()
	opts := []compose_v2.RunOption{compose_v2.WithSessionID(sid), compose_v2.WithRunNS(ns), compose_v2.WithCheckpointer(store)}
	err = compose_v2.Run(ctx, g, compose_v2.NewChannelManager(), opts...)
	ie, ok := compose_v2.IsInterrupt(err)
	if !ok || len(ie.AllQueries()) != 1 {
		t.Fatalf("应有一个确认问题，实际 %v", err)
	}
	query := ie.AllQueries()[0].InterruptID
	cp, err := store.LoadNS(ctx, sid, ns)
	if err != nil || cp == nil || retired == "" || len(cp.CurrentFrontier) != 1 || len(cp.CompletedFrontier) != 1 || len(cp.DeferredSends) != 2 ||
		cp.DeferredSends[0].OwnerInstanceID != cp.CompletedFrontier[0].InstanceID || cp.CurrentFrontier[0].NodeID != "approve" {
		t.Fatalf("缺少真实的部分提交进度 %+v，错误 %v", cp, err)
	}
	wire, err := compose_v2.MarshalCheckpoint(cp)
	if err != nil {
		t.Fatal(err)
	}
	answer := compose_v2.WithResumeAnswers(map[string]*schema.Message{query: schema.UserMessage("yes")})
	for _, tc := range []struct {
		name, node string
		change     func(*compose_v2.Checkpoint)
	}{
		{"duplicate_active", "approve", func(c *compose_v2.Checkpoint) { c.CurrentFrontier = append(c.CurrentFrontier, c.CurrentFrontier[0]) }},
		{"pending_only", "pending", func(c *compose_v2.Checkpoint) {
			*c = compose_v2.Checkpoint{ID: c.ID, NS: c.NS, TaskID: c.TaskID, GraphID: c.GraphID, SchemaVer: c.SchemaVer,
				Epoch: c.Epoch, Status: c.Status, PendingInterrupts: c.PendingInterrupts}
		}},
		{"duplicate_static", "approve", func(c *compose_v2.Checkpoint) {
			c.CurrentFrontier = []compose_v2.FrontierMember{{NodeID: "approve"}, {NodeID: "approve"}}
		}},
		{"leading_zero", "approve", func(c *compose_v2.Checkpoint) {
			c.CurrentFrontier[0].InstanceID = "i0" + c.CurrentFrontier[0].InstanceID[1:]
		}},
		{"active_already_committed", "approve", func(c *compose_v2.Checkpoint) { c.CurrentFrontier[0].InstanceID = c.CompletedFrontier[0].InstanceID }},
		{"reissued", "write", func(c *compose_v2.Checkpoint) { c.DeferredSends[0].InstanceID = retired }},
		{"queued_twice", "write", func(c *compose_v2.Checkpoint) { c.DeferredSends[1].InstanceID = c.DeferredSends[0].InstanceID }},
		{"queued_active", "write", func(c *compose_v2.Checkpoint) { c.DeferredSends[0].InstanceID = c.CurrentFrontier[0].InstanceID }},
		{"missing_delivery_id", "write", func(c *compose_v2.Checkpoint) { c.DeferredSends[0].InstanceID = "" }},
		{"unversioned_delivery", "write", func(c *compose_v2.Checkpoint) {
			c.SchemaVer = 0
			for i := range c.DeferredSends {
				c.DeferredSends[i].InstanceID = ""
			}
		}},
		{"missing_owner", "read", func(c *compose_v2.Checkpoint) {
			c.SchemaVer = 7
			c.DeferredSends[0].OwnerInstanceID = ""
		}},
		{"orphaned_input", "unused", func(c *compose_v2.Checkpoint) {
			c.FrontierInputs = map[string][]compose_v2.SerializedWrite{"unused": nil}
		}},
		{"wrong_owner", "read", func(c *compose_v2.Checkpoint) { c.DeferredSends[0].OwnerInstanceID = c.CurrentFrontier[0].InstanceID }},
		{"unknown_destination", "gone", func(c *compose_v2.Checkpoint) { c.DeferredSends[0].Target = "gone" }},
		{"unknown_active", "gone", func(c *compose_v2.Checkpoint) { c.CurrentFrontier[0].NodeID = "gone" }},
		{"unknown_completed_target", "gone", func(c *compose_v2.Checkpoint) { c.CompletedTargets = []compose_v2.NodeID{"gone"} }},
		{"registered_but_wrong_successor", "write", func(c *compose_v2.Checkpoint) { c.CompletedTargets = []compose_v2.NodeID{"write"} }},
		{"missing_successor", "read", func(c *compose_v2.Checkpoint) { c.CompletedTargets = nil }},
		{"extra_successor", "write", func(c *compose_v2.Checkpoint) { c.CompletedTargets = append(c.CompletedTargets, "write") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad, err := compose_v2.UnmarshalCheckpoint(wire)
			if err != nil {
				t.Fatal(err)
			}
			tc.change(bad)
			isolated := compose_v2.NewInMemoryCheckpointer()
			if err := isolated.SaveNS(ctx, sid, ns, bad); err != nil {
				t.Fatal(err)
			}
			hooks := &compose_v2.RecordingHooks{}
			readsBefore, writesBefore, answersBefore := reads.Load(), writes.Load(), answers.Load()
			runErr := compose_v2.Run(ctx, g, compose_v2.NewChannelManager(), compose_v2.WithSessionID(sid), compose_v2.WithRunNS(ns),
				compose_v2.WithCheckpointer(isolated), compose_v2.WithHooks(hooks), answer)
			starts, _ := hooks.SnapshotGraphLifecycle()
			after, loadErr := isolated.LoadNS(ctx, sid, ns)
			if !errors.Is(runErr, compose_v2.ErrCheckpointNotResumable) || !strings.Contains(runErr.Error(), ns) || !strings.Contains(runErr.Error(), tc.node) ||
				starts != 0 || reads.Load() != readsBefore || writes.Load() != writesBefore || answers.Load() != answersBefore || loadErr != nil || after == nil ||
				after.Epoch != cp.Epoch || after.Status != cp.Status || len(after.PendingInterrupts) != 1 || after.PendingInterrupts[0].InterruptID != query {
				t.Fatalf("损坏档未在接管前拒绝，图启动 %d 次，答复 %d 次，写入 %d 次，保留原档 %t，错误 %v / %v",
					starts, answers.Load()-answersBefore, writes.Load()-writesBefore, after != nil && after.Epoch == cp.Epoch, runErr, loadErr)
			}
		})
	}
	// 顺序由提交顺序决定。倒序的实例号也必须能按原样投递。
	reversed, err := compose_v2.UnmarshalCheckpoint(wire)
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(reversed.DeferredSends)
	if err := store.SaveNS(ctx, sid, ns, reversed); err != nil {
		t.Fatal(err)
	}
	if err := compose_v2.Run(ctx, g, compose_v2.NewChannelManager(), append(opts, answer)...); err != nil {
		t.Fatal(err)
	}
	left, err := store.LoadNS(ctx, sid, ns)
	if err != nil || left != nil || reads.Load() != 1 || writes.Load() != 2 || answers.Load() != 1 {
		t.Fatalf("原问题续跑结果有误，读取 %d 次，答复 %d 次，写入 %d 次，残留 %t，错误 %v", reads.Load(), answers.Load(), writes.Load(), left != nil, err)
	}
}

// 一侧已经完成并发出投递，另一侧返回普通业务错误，原本就没有待答项。
// 后端丢失活动帧时，既不能重新执行成功侧，也不能把进度当作已经完成。
func TestResumePartialCommitRequiresFrontier(t *testing.T) {
	var reads, writes, attempts atomic.Int32
	fail := errors.New("try again")
	b := compose_v2.NewBuilder()
	b.AddNode("read", func(ctx context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		reads.Add(1)
		compose_v2.SendFrom(ctx, compose_v2.SendDirective{Target: "write"})
		return nil, nil
	})
	b.AddNode("retry", func(context.Context, compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		if attempts.Add(1) == 1 {
			return nil, fail
		}
		return nil, nil
	})
	b.AddNode("write", func(context.Context, compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		writes.Add(1)
		return nil, nil
	})
	var decisions atomic.Int32
	b.AddEdge("read", compose_v2.EndNode).AddConditionalEdge("read", func(context.Context, compose_v2.Channels) (compose_v2.NodeID, error) {
		decisions.Add(1)
		return compose_v2.EndNode, nil
	})
	g, err := b.AddEdge(compose_v2.StartNode, "read").AddEdge(compose_v2.StartNode, "retry").Compile()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	store := compose_v2.NewInMemoryCheckpointer()
	run := func(cp compose_v2.Checkpointer, opts ...compose_v2.RunOption) error {
		opts = append(opts, compose_v2.WithSessionID("partial"), compose_v2.WithCheckpointer(cp))
		return compose_v2.Run(ctx, g, compose_v2.NewChannelManager(), opts...)
	}
	if err := run(store); !errors.Is(err, fail) {
		t.Fatal(err)
	}
	good, err := store.LoadNS(ctx, "partial", "")
	if err != nil || good == nil || !good.FrontierStarted || len(good.CompletedFrontier) != 1 || len(good.CurrentFrontier) != 1 ||
		len(good.DeferredSends) != 1 || len(good.PendingInterrupts) != 0 {
		t.Fatalf("缺少真实的部分提交存档 %+v，错误 %v", good, err)
	}
	for _, mode := range []string{"auto", "explicit", "started_only"} {
		t.Run(mode, func(t *testing.T) {
			bad := *good
			bad.CurrentFrontier = nil
			// 分别验证两种独立证据，避免只靠开始标志挡住部分提交的反例。
			if mode == "started_only" {
				bad.CompletedFrontier, bad.CompletedTargets, bad.DeferredSends = nil, nil, nil
				bad.CompletedWriteOwners = nil
			} else {
				bad.FrontierStarted = false
			}
			other := compose_v2.NewInMemoryCheckpointer()
			if err := other.SaveNS(ctx, "partial", "", &bad); err != nil {
				t.Fatal(err)
			}
			hooks := &compose_v2.RecordingHooks{}
			opts := []compose_v2.RunOption{compose_v2.WithHooks(hooks)}
			if mode == "explicit" {
				opts = append(opts, compose_v2.WithResumeFrom(&bad))
			}
			runErr := run(other, opts...)
			starts, _ := hooks.SnapshotGraphLifecycle()
			after, err := other.LoadNS(ctx, "partial", "")
			if !errors.Is(runErr, compose_v2.ErrCheckpointNotResumable) || compose_v2.IsRetryable(runErr) || starts != 0 ||
				reads.Load() != 1 || attempts.Load() != 1 || writes.Load() != 0 || err != nil || after == nil || after.Epoch != good.Epoch || after.Status != good.Status {
				t.Fatalf("丢帧后启动 %d 次，累计读取 %d 次，尝试 %d 次，写入 %d 次，保留原档 %t，错误 %v / %v",
					starts, reads.Load(), attempts.Load(), writes.Load(), after != nil && after.Epoch == good.Epoch, runErr, err)
			}
		})
	}
	if err := run(store); err != nil || reads.Load() != 1 || attempts.Load() != 2 || writes.Load() != 1 || decisions.Load() != 1 {
		t.Fatalf("完整档应该只补齐失败侧和投递，读取 %d 次，计算条件 %d 次，尝试 %d 次，写入 %d 次，错误 %v", reads.Load(), decisions.Load(), attempts.Load(), writes.Load(), err)
	}
}

// 已经离队的动态成员之后，活动帧和成功队列都可能只剩静态成员。
// 即使看不到旧序号，也不能把同一节点的新投递改回旧实例。
func TestDeferredSendAfterStaticFrontier(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	store := compose_v2.NewInMemoryCheckpointer()
	var calls atomic.Int32
	var retired string
	b := compose_v2.NewBuilder()
	send := func(ctx context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		compose_v2.SendFrom(ctx, compose_v2.SendDirective{Target: "work"})
		return nil, nil
	}
	b.AddNode("start", send).AddNode("read", send)
	b.AddNode("work", func(ctx context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		if calls.Add(1) == 1 {
			retired = compose_v2.GetCurrentInstanceID(ctx)
		}
		return nil, nil
	})
	b.AddNode("approve", func(ctx context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		_, err := compose_v2.Ask(ctx, &compose_v2.AskQuery{Question: "再次执行？"})
		return nil, err
	})
	next := func(target compose_v2.NodeID) compose_v2.EdgeCondition {
		return func(context.Context, compose_v2.Channels) (compose_v2.NodeID, error) {
			if calls.Load() == 1 {
				return target, nil
			}
			return compose_v2.EndNode, nil
		}
	}
	g, err := b.AddEdge(compose_v2.StartNode, "start").AddConditionalEdge("work", next("read")).AddConditionalEdge("work", next("approve")).Compile()
	if err != nil {
		t.Fatal(err)
	}
	opts := []compose_v2.RunOption{compose_v2.WithSessionID("static"), compose_v2.WithCheckpointer(store)}
	err = compose_v2.Run(ctx, g, compose_v2.NewChannelManager(), opts...)
	ie, ok := compose_v2.IsInterrupt(err)
	if !ok || len(ie.AllQueries()) != 1 {
		t.Fatalf("应有一个审批问题，实际 %v", err)
	}
	cp, err := store.LoadNS(ctx, "static", "")
	if err != nil || cp == nil || retired == "" || len(cp.DeferredSends) != 1 || cp.DeferredSends[0].InstanceID == retired ||
		len(cp.CurrentFrontier) != 1 || cp.CurrentFrontier[0].InstanceID != "" || len(cp.CompletedFrontier) != 1 || cp.CompletedFrontier[0].InstanceID != "" {
		t.Fatalf("未停在静态帧 %+v，错误 %v", cp, err)
	}
	bad := *cp
	bad.DeferredSends = slices.Clone(cp.DeferredSends)
	bad.DeferredSends[0].InstanceID = retired
	answer := compose_v2.WithResumeAnswers(map[string]*schema.Message{ie.AllQueries()[0].InterruptID: schema.UserMessage("yes")})
	err = compose_v2.Run(ctx, g, compose_v2.NewChannelManager(), compose_v2.WithResumeFrom(&bad), answer)
	if !errors.Is(err, compose_v2.ErrCheckpointNotResumable) || calls.Load() != 1 {
		t.Fatalf("已离队的实例 %q 被重新派发，执行 %d 次，错误 %v", retired, calls.Load(), err)
	}
	wire, err := compose_v2.MarshalCheckpoint(cp)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(wire, &fields); err != nil {
		t.Fatal(err)
	}
	n, err := strconv.ParseUint(strings.TrimPrefix(cp.DeferredSends[0].InstanceID, "i"), 36, 64)
	if err != nil || string(fields["deferred_send_min"]) != strconv.FormatUint(n, 10) {
		t.Fatalf("未保存最小序号 %d，读到 %s，错误 %v", n, fields["deferred_send_min"], err)
	}
	delete(fields, "deferred_send_min")
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	missing, err := compose_v2.UnmarshalCheckpoint(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, version := range []int{26, compose_v2.CheckpointSchemaVer} {
		missing.SchemaVer = version
		if err := g.CheckCheckpointIdentity(missing); !errors.Is(err, compose_v2.ErrCheckpointNotResumable) {
			t.Errorf("版本 %d 丢失延迟投递下限却能接管，错误 %v", version, err)
		}
	}
	if err := compose_v2.Run(ctx, g, compose_v2.NewChannelManager(), append(opts, answer)...); err != nil || calls.Load() != 2 {
		t.Fatalf("正确投递应执行一次，累计 %d 次，错误 %v", calls.Load(), err)
	}
}

// 公开恢复入口和图恢复入口应对同一份身份做同样的判定，拒绝时保留管理器原进度。
func FuzzCheckpointInstanceIdentity(f *testing.F) {
	for _, id := range []string{"", "i0", "i1", "i01", "ia", "iA", "i1\x00", "i-1", "i1y2p0ij32e8e7", "i1y2p0ij32e8e8", "i3w5e11264sgsg", "worker"} {
		f.Add(id)
	}
	g, err := compose_v2.NewBuilder().AddNode("work", noScheduleWrites).AddEdge(compose_v2.StartNode, "work").Compile()
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, id string) {
		if len(id) > 128 {
			t.Skip()
		}
		n, err := strconv.ParseUint(strings.TrimPrefix(id, "i"), 36, 63)
		valid := id == "" || err == nil && n > 0 && id == "i"+strconv.FormatUint(n, 36)
		cm := compose_v2.NewChannelManager()
		old := []string{"old-answer"}
		if err := cm.Restore(&compose_v2.Checkpoint{TaskID: "old", ConsumedAnswers: old}); err != nil {
			t.Fatal(err)
		}
		cp := &compose_v2.Checkpoint{SchemaVer: compose_v2.CheckpointSchemaVer, GraphID: g.CheckpointIdentity(), TaskID: "new", CurrentFrontier: []compose_v2.FrontierMember{{NodeID: "work", InstanceID: id}}}
		graphErr := g.CheckCheckpointIdentity(cp)
		restoreErr := cm.Restore(cp)
		got, err := cm.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		if valid {
			if graphErr != nil || restoreErr != nil || got.TaskID != "new" || !slices.Equal(got.CurrentFrontier, cp.CurrentFrontier) || got.InstanceHighWater != n {
				t.Fatalf("合法实例 %q 未能恢复，序号 %d，错误 %v / %v", id, got.InstanceHighWater, graphErr, restoreErr)
			}
		} else if !errors.Is(graphErr, compose_v2.ErrCheckpointNotResumable) || !errors.Is(restoreErr, compose_v2.ErrCheckpointNotResumable) ||
			got.TaskID != "old" || !slices.Equal(got.ConsumedAnswers, old) || got.HasResumableWork() {
			t.Fatalf("非法实例 %q 改写了进度或未被拒绝，任务 %q，错误 %v / %v", id, got.TaskID, graphErr, restoreErr)
		}
	})
}
