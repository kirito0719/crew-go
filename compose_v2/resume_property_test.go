package compose_v2_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"crew-go/compose_v2"
	"crew-go/schema"
)

// 同一任务、同一节点里的两个调用分别提问。给第一个位置的答案不能流向第二个位置，
// 即使分隔字节恰好落在实例 ID 的末尾或工具调用 ID 的开头。
func TestResumeAnswerBelongsToOriginalPosition(t *testing.T) {
	var accepted []string
	g, err := compose_v2.NewBuilder().AddNode("review", func(ctx context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		for i, pos := range []struct{ instance, call string }{{"a\x00b", "c"}, {"a", "b\x00c"}} {
			step := fmt.Sprintf("call-%d", i)
			if _, done := compose_v2.GetStepResult[bool](ctx, step); done {
				continue
			}
			slot := compose_v2.WithCurrentToolCallContext(compose_v2.WithNodeInstanceID(ctx, pos.instance), pos.call, 0)
			ans, err := compose_v2.Ask(slot, &compose_v2.AskQuery{Question: step})
			if err != nil {
				return nil, err
			}
			accepted = append(accepted, step+"="+ans.Content)
			if err := compose_v2.SaveStepResult(ctx, step, true); err != nil {
				return nil, err
			}
		}
		return nil, nil
	}).AddEdge(compose_v2.StartNode, "review").AddEdge("review", compose_v2.EndNode).Compile()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cp := compose_v2.NewInMemoryCheckpointer()
	answers := map[string]*schema.Message{}
	run := func() error {
		return compose_v2.Run(ctx, g, compose_v2.NewChannelManager(), compose_v2.WithCheckpointer(cp),
			compose_v2.WithSessionID("position"), compose_v2.WithResumeAnswers(answers))
	}
	for i, answer := range []string{"yes", "no"} {
		err := run()
		ie, ok := compose_v2.IsInterrupt(err)
		if !ok || len(ie.AllQueries()) != 1 || ie.AllQueries()[0].Question != fmt.Sprintf("call-%d", i) || len(accepted) != i {
			t.Fatalf("第 %d 个调用应单独挂起，实际答复 %v，错误 %v", i, accepted, err)
		}
		id := ie.AllQueries()[0].InterruptID
		if id == "" || answers[id] != nil {
			t.Fatalf("问题 ID 为空或复用 %q", id)
		}
		answers[id] = schema.UserMessage(answer)
	}
	if err := run(); err != nil || !slices.Equal(accepted, []string{"call-0=yes", "call-1=no"}) {
		t.Fatalf("实际答复 %v，错误 %v", accepted, err)
	}
}

// 改变字段边界，保留各段拼接后的原始字节不变。实例身份固定时，
// 兄弟节点抬高访问次数不能改变原问题 ID。
func FuzzResumePosition(f *testing.F) {
	f.Add("ns", "中", "call", byte(0))
	f.Add("", "\x00", "x", byte(1))
	f.Add("task", "#@/", "\xff", byte(2))
	f.Add("a", "b", "c", byte(3))
	f.Fuzz(func(t *testing.T, left, middle, right string, slot byte) {
		if len(left)+len(middle)+len(right) > 4096 {
			t.Skip()
		}
		fields := [5]string{"task", "ns", "node", "instance", "call"}
		i := int(slot % 4)
		fields[i], fields[i+1] = "a"+left+"\x00"+middle, "z"+right
		site := func() compose_v2.InterruptSite {
			return compose_v2.InterruptSite{TaskID: fields[0], GraphNS: fields[1], NodeID: fields[2],
				InstanceID: fields[3], ToolCallID: fields[4], InToolCall: true}
		}
		first := site()
		id := first.InterruptID()
		first.Visit++
		if id == "" || id != first.InterruptID() {
			t.Fatal("实例的提问身份随访问次数漂移")
		}
		fields[i], fields[i+1] = "a"+left, middle+"\x00z"+right
		if id == site().InterruptID() {
			t.Fatalf("位置字段 %d 和 %d 移动边界后问题 ID 仍为 %s", i, i+1, id)
		}
	})
}

// 模拟执行器重建。每次只回答一个并发分支，下一轮混入已提交的旧答案和无关 ID。
func FuzzResumePartialAnswers(f *testing.F) {
	f.Add("同一模型调用", "确认", "拒绝", false)
	f.Add("", "", "\x00", true)
	f.Add("p:1\x00a", "yes", "yes", true)
	f.Fuzz(func(t *testing.T, providerID, a, b string, reverse bool) {
		if len(providerID)+len(a)+len(b) > 4096 {
			t.Skip()
		}
		providerID = strings.ToValidUTF8(providerID, "�")
		want := [2]string{"0:" + strings.ToValidUTF8(a, "�"), "1:" + strings.ToValidUTF8(b, "�")}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		var accepted [2][]string
		var runs [2]int
		const sid = "partial"
		labels := [2]string{"left", "right"}
		var saved *compose_v2.Checkpoint
		run := func(answers map[string]*schema.Message) error {
			t.Helper()
			store := compose_v2.NewInMemoryCheckpointer()
			if saved != nil {
				if err := store.SaveNS(ctx, sid, "", saved); err != nil {
					t.Fatal(err)
				}
			}
			builder := compose_v2.NewBuilder()
			for i, label := range labels {
				node := compose_v2.NodeID(label)
				builder.AddNode(node, func(ctx context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
					runs[i]++
					ctx = compose_v2.WithCurrentToolCallContext(ctx, providerID, 0)
					ans, err := compose_v2.Ask(ctx, &compose_v2.AskQuery{Question: label})
					if err == nil {
						accepted[i] = append(accepted[i], ans.Content)
					}
					return nil, err
				}).AddEdge(compose_v2.StartNode, node).AddEdge(node, compose_v2.EndNode)
			}
			g, err := builder.Compile()
			if err != nil {
				t.Fatal(err)
			}
			runErr := compose_v2.Run(ctx, g, compose_v2.NewChannelManager(), compose_v2.WithCheckpointer(store),
				compose_v2.WithSessionID(sid), compose_v2.WithResumeAnswers(answers))
			saved, err = store.LoadNS(ctx, sid, "")
			if err != nil {
				t.Fatal(err)
			}
			if saved != nil {
				data, err := compose_v2.MarshalCheckpoint(saved)
				if err != nil {
					t.Fatal(err)
				}
				saved, err = compose_v2.UnmarshalCheckpoint(data)
				if err != nil {
					t.Fatal(err)
				}
			}
			return runErr
		}
		err := run(nil)
		ie, ok := compose_v2.IsInterrupt(err)
		if !ok || len(ie.AllQueries()) != 2 || saved == nil || len(saved.PendingInterrupts) != 2 {
			t.Fatalf("预期两个分支挂起并落档，实际 %v", err)
		}
		ids := make(map[string]string)
		for _, q := range ie.AllQueries() {
			ids[q.Question] = q.InterruptID
		}
		first, second := 0, 1
		if reverse {
			first, second = second, first
		}
		x, y := ids[labels[first]], ids[labels[second]]
		if x == "" || y == "" || x == y {
			t.Fatalf("两个分支的 ID 必须非空且不同 %v", ids)
		}
		err = run(map[string]*schema.Message{x: schema.UserMessage(want[first]), y: nil, "unknown": schema.UserMessage("other")})
		ie, ok = compose_v2.IsInterrupt(err)
		if !ok || len(ie.AllQueries()) != 1 || ie.AllQueries()[0].InterruptID != y ||
			saved == nil || len(saved.PendingInterrupts) != 1 || saved.PendingInterrupts[0].InterruptID != y ||
			!slices.Equal(accepted[first], []string{want[first]}) || len(accepted[second]) != 0 {
			t.Fatalf("部分答复未按原 ID 结算，实际 %v，错误 %v", accepted, err)
		}
		err = run(map[string]*schema.Message{x: schema.UserMessage("stale"), y: schema.UserMessage(want[second])})
		if err != nil || saved != nil || runs[first] != 2 || runs[second] != 3 ||
			!slices.Equal(accepted[0], []string{want[0]}) || !slices.Equal(accepted[1], []string{want[1]}) {
			t.Fatalf("续跑次数 %v，答复 %v，残留存档 %t，错误 %v", runs, accepted, saved != nil, err)
		}
	})
}
