package agent_v2_test

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/schema"
	"crew-go/tool"
)

// 两个同名并发成员都使用 tc1。屏障确保先声明的调用后完成，检查真正送给下一轮模型的证据。
func TestHistoryProjection_ParallelInstances(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	hs := agent_v2.NewInMemoryHistoryStore()
	key := agent_v2.HistoryKey{Owner: "t", ConvID: "pair"}
	ctx = compose_v2.WithThreadIDCtx(ctx, key.ConvID)
	ctx = agent_v2.WithHistoryCtx(ctx, hs, key.Owner)
	start := make(chan struct{})
	finish := make(chan struct{})
	var count atomic.Int32
	g, err := compose_v2.NewBuilder().
		AddNode("split", func(c context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
			compose_v2.SendFrom(c, compose_v2.SendDirective{Target: "worker"}, compose_v2.SendDirective{Target: "worker"})
			return nil, nil
		}).
		AddNode("worker", func(c context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
			name := "first"
			if count.Add(1) == 2 {
				name = "second"
				defer close(finish)
				select {
				case <-start:
				case <-c.Done():
					return nil, c.Err()
				}
			}
			tk := tool.NewToolkit()
			tk.Register(tool.NewFuncTool(name, "lookup", map[string]any{"type": "object"}, func(c context.Context, _ map[string]any) (*tool.Result, error) {
				if name == "first" {
					close(start)
					select {
					case <-finish:
					case <-c.Done():
						return nil, c.Err()
					}
				}
				return tool.Success("answer-" + name), nil
			}))
			sub := agent_v2.NewBasicAgent(agent_v2.WithName("leaf"), agent_v2.WithModel(newStubModel([]*schema.Message{oneToolCall(name), schema.AssistantMessage("done-" + name)})), agent_v2.WithToolkit(tk))
			_, err := agent_v2.RunSubAgent(c, "leaf", sub, schema.UserMessage("lookup "+name))
			return nil, err
		}).
		AddEdge(compose_v2.StartNode, "split").AddEdge("split", compose_v2.EndNode).AddEdge("worker", compose_v2.EndNode).Compile()
	if err != nil {
		t.Fatal(err)
	}
	parent := agent_v2.NewGraphAgent(g, agent_v2.WithGraphAgentName("parent"),
		agent_v2.WithGraphInputWriter(func(*schema.Message) []compose_v2.ChannelWrite { return nil }),
		agent_v2.WithGraphOutputReader(func(compose_v2.Channels) *schema.Message { return schema.AssistantMessage("all done") }))
	if _, err := parent.Run(ctx, agent_v2.NewRunSession(), schema.UserMessage("lookup both")); err != nil {
		t.Fatal(err)
	}
	raw, err := agent_v2.LoadCommittedHistory(ctx, hs, key)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, m := range raw {
		if m.Role == schema.RoleTool {
			order = append(order, m.Content)
		}
	}
	if !slices.Equal(order, []string{"answer-second", "answer-first"}) {
		t.Fatalf("前提：两个分支的结果必须反序落库，实际 %v", order)
	}
	next := &capturingModel{}
	if _, err := agent_v2.NewBasicAgent(agent_v2.WithName("leaf"), agent_v2.WithModel(next), agent_v2.WithMaxHistoryPairs(0)).Run(ctx, agent_v2.NewRunSession(), schema.UserMessage("check")); err != nil {
		t.Fatal(err)
	}
	n := 0
	for i, m := range next.captured[0] {
		for _, tc := range schema.GetToolCalls(m) {
			n++

			if i+1 >= len(next.captured[0]) {
				t.Fatal("工具调用缺少结果")
			}
			result := next.captured[0][i+1]
			ref, actual := agent_v2.HistoryToolReferences(m), agent_v2.HistoryToolReferences(result)
			if tc.ID != "tc1" || result.Content != "answer-"+tc.Function.Name || len(ref) != 1 || ref[0].InstanceID == "" || !slices.Equal(ref, actual) {
				t.Errorf("%q 的调用 %v 收到 %q，结果身份 %v", tc.Function.Name, ref, result.Content, actual)
			}
		}
	}
	if n != 2 {
		t.Fatalf("期望两条调用，实际 %d", n)
	}
}

func TestHistoryProjection_AbortKeepsOriginalAttempt(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	key := agent_v2.HistoryKey{Owner: "t", ConvID: "abort"}
	hs := agent_v2.NewInMemoryHistoryStore()
	ctx = compose_v2.WithThreadIDCtx(ctx, key.ConvID)
	ctx = agent_v2.WithHistoryCtx(ctx, hs, key.Owner)
	ctx = compose_v2.WithCheckpointerCtx(ctx, compose_v2.NewInMemoryCheckpointer())
	tk := tool.NewToolkit()
	pending := &recordTool{name: "pending"}
	tk.Register(pending)
	leaf := agent_v2.NewBasicAgent(agent_v2.WithName("coder"), agent_v2.WithModel(newStubModel([]*schema.Message{oneToolCall(pending.name)})), agent_v2.WithToolkit(tk), agent_v2.WithApprovalMode(agent_v2.ApprovalAsk))
	host := rerunHost(t, func(c context.Context, m *schema.Message) (string, error) {
		events, err := agent_v2.RunSubAgent(c, "coder", leaf, m, agent_v2.WithRerunnable())
		return nestedFinal(events), err
	})
	sess := agent_v2.NewRunSession()
	_, err := host.Run(ctx, sess, schema.UserMessage("first"))
	if _, ok := compose_v2.IsInterrupt(err); !ok {
		t.Fatalf("missing interrupt %v", err)
	}
	if _, err := host.Resume(ctx, sess.RunID, agent_v2.WithResumeAction(agent_v2.ResumeActionAbort)); err != nil {
		t.Fatal(err)
	}
	if pending.calls.Load() != 0 {
		t.Fatal("tool executed")
	}
	raw, err := agent_v2.LoadAllHistory(ctx, hs, key)
	if err != nil {
		t.Fatal(err)
	}
	var decl, result []agent_v2.HistoryToolReference
	for _, msg := range raw {
		switch msg.Role {
		case schema.RoleAssistant:
			decl = append(decl, agent_v2.HistoryToolReferences(msg)...)
		case schema.RoleTool:
			result = append(result, agent_v2.HistoryToolReferences(msg)...)
		}
	}
	if len(decl) != 1 || decl[0].InstanceID == "" || !slices.Equal(result, decl) {
		t.Errorf("放弃补写必须继承原调用身份，声明 %v 结果 %v", decl, result)
	}
	if err := agent_v2.CloseAbandonedTaskHistory(ctx, agent_v2.TaskHistoryDestination{Store: hs, Key: key}, sess.RunID); err != nil {
		t.Fatal(err)
	}
	if again, err := agent_v2.LoadAllHistory(ctx, hs, key); err != nil || len(again) != len(raw) {
		t.Fatalf("重复收尾应幂等，前 %d 后 %d 错误 %v", len(raw), len(again), err)
	}
	committed, err := agent_v2.LoadCommittedHistory(ctx, hs, key)
	if err != nil {
		t.Fatal(err)
	}

	for _, msg := range committed {
		if msg.Role == schema.RoleTool || len(schema.GetToolCalls(msg)) != 0 {
			t.Error("已放弃的尝试不能导出调用或孤立结果")
		}
	}
}

func TestHistoryProjection_SupersededAttemptAllowsBoundary(t *testing.T) {
	for _, bad := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		key := agent_v2.HistoryKey{Owner: "t", ConvID: "mixed"}
		hs := agent_v2.NewInMemoryHistoryStore()
		ctx = compose_v2.WithThreadIDCtx(ctx, key.ConvID)
		ctx = agent_v2.WithHistoryCtx(ctx, hs, key.Owner)
		ctx = compose_v2.WithCheckpointerCtx(ctx, compose_v2.NewInMemoryCheckpointer())
		replies := []*schema.Message{schema.AssistantMessage("done")}
		if bad {
			replies = append([]*schema.Message{schema.AssistantMessage("BAD-DO-NOT-SHOW")}, replies...)
		}
		leaf := agent_v2.NewBasicAgent(agent_v2.WithName("coder"), agent_v2.WithModel(&promptRecorder{resp: replies}))
		host := rerunHost(t, func(c context.Context, m *schema.Message) (string, error) {
			events, err := agent_v2.RunSubAgent(c, "coder", leaf, m, agent_v2.WithRerunnable())
			return nestedFinal(events), err
		})
		sess := agent_v2.NewRunSession()
		_, err := host.Run(ctx, sess, schema.UserMessage("first"))
		if bad {
			if err == nil {
				t.Fatal("前提：第一次输出必须被否决")
			}
			_, err = host.Resume(ctx, sess.RunID)
		}
		if err != nil {
			t.Fatal(err)
		}
		for i, rounds := range []int{35, 0, 0} {
			m := &compactLoopModel{rounds: rounds}
			s := &countingSummarizer{}
			_, err := boundaryAgent("coder", hs, m, s).Run(ctx, agent_v2.NewRunSession(), schema.UserMessage("next"))
			if err != nil {
				t.Fatal(err)
			}
			all, err := agent_v2.LoadAllHistory(ctx, hs, key)
			if err != nil {
				t.Fatal(err)
			}

			if i > 0 && countBoundaries(all) == 0 {
				t.Errorf("否决=%t，第 %d 轮，持久摘要未写入", bad, i)
			}
			if i == 2 && s.count() != 0 {
				t.Errorf("否决=%t，第二次短问重摘了旧历史 %d 次", bad, s.count())
			}
			if i > 0 && !strings.Contains(inputText(m.inputs[0]), "SUMMARY-S") {
				t.Errorf("否决=%t，第 %d 轮未复用压缩摘要", bad, i)
			}
			for _, input := range append(s.inputs, m.inputs...) {
				if strings.Contains(inputText(input), "BAD-DO-NOT-SHOW") {
					t.Fatal("已否决内容进入模型或摘要")
				}
			}
		}
	}
}

// A 在子调用产出之后等待确认。B 的两个摘要都不能看见草稿，也不能在 A 迟交后遮住它。
func TestHistoryProjection_LateCommitInvalidatesInheritedBoundary(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	hs := agent_v2.NewInMemoryHistoryStore()
	key := agent_v2.HistoryKey{Owner: "t", ConvID: "late-commit"}
	cp := compose_v2.NewInMemoryCheckpointer()
	ctx = agent_v2.WithHistoryCtx(compose_v2.WithThreadIDCtx(ctx, key.ConvID), hs, key.Owner)
	ctx = compose_v2.WithCheckpointerCtx(ctx, cp)
	const proof = "独立任务迟交的证据"
	reply := &promptRecorder{resp: []*schema.Message{schema.AssistantMessage(proof)}}
	child := agent_v2.NewBasicAgent(agent_v2.WithName("coder"), agent_v2.WithModel(reply))
	parent := mkEchoGraph(t, "review", func(c context.Context, m *schema.Message) (*schema.Message, error) {
		es, err := agent_v2.RunSubAgent(c, "coder", child, m, agent_v2.WithRerunnable())
		if err != nil {
			return nil, err
		}
		if _, err := compose_v2.Ask(c, &compose_v2.AskQuery{Question: "接受结果吗？"}); err != nil {
			return nil, err
		}
		return agent_v2.FinalMessage(es), nil
	})
	sess := agent_v2.NewRunSession()
	_, err := parent.Run(ctx, sess, schema.UserMessage("调查"))
	id := partitionQuestionID(t, err)
	previous := 0
	for i := range 2 {
		for _, rounds := range []int{35, 0} {
			m, s := &compactLoopModel{rounds: rounds}, &countingSummarizer{}
			if _, err := boundaryAgent("coder", hs, m, s).Run(ctx, agent_v2.NewRunSession(), schema.UserMessage("继续")); err != nil {
				t.Fatal(err)
			}
			for _, input := range append(s.inputs, m.inputs...) {
				if strings.Contains(inputText(input), proof) {
					t.Fatal("根提交前，模型读到了待确认的结果")
				}
			}
		}
		all, err := agent_v2.LoadAllHistory(ctx, hs, key)
		if err != nil {
			t.Fatal(err)
		}
		if count := countBoundaries(all); count <= previous {
			t.Fatalf("第 %d 次压缩没产生新边界，之前 %d 当前 %d", i+1, previous, count)
		} else {
			previous = count
		}
	}
	ctx = compose_v2.WithCheckpointerCtx(ctx, reopenDirectChildStore(t, ctx, cp, sess.RunID))
	events, err := parent.Resume(ctx, sess.RunID, agent_v2.WithResumeUserInputs(map[string]*schema.Message{id: schema.UserMessage("是")}))
	if err != nil || nestedFinal(events) != proof || reply.call(1) != nil {
		t.Fatalf("冷恢复应直接接纳已完成产出，实际 %q 错误 %v", nestedFinal(events), err)
	}
	next := &capturingModel{}
	reader := agent_v2.NewBasicAgent(agent_v2.WithName("coder"), agent_v2.WithModel(next), agent_v2.WithMaxHistoryPairs(0))
	if _, err := reader.Run(ctx, agent_v2.NewRunSession(), schema.UserMessage("检查历史")); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(inputText(next.captured[0]), proof); n != 1 {
		t.Fatalf("后续模型应看到一次迟交结果，实际 %d 次", n)
	}
}
