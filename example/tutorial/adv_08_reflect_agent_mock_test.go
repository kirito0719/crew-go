package tutorial_test

// adv_08 mock：ReflectAgent actor + 确定性 EvalFunc 关键词评分（EvalFunc 档）。
//
// 评估档位互斥（NewReflectAgent fail-fast）：本例展示 EvalFunc 档——关键词命中
// 真 gate 循环（第 1 轮 v1 不过 → 第 2 轮 v2 命中 5/5 通过）。sub-agent 档
//（Evaluator+ReflectorAgent）见 adv_08 真 LLM 孪生。

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"crew-go/agent_v2"
	"crew-go/schema"
)

func TestAdv_08_ReflectAgent_Mock(t *testing.T) {
	round := int32(0)
	actorStub := &stubModel{reply: func(_, _ string, _ []*schema.Message) *schema.Message {
		n := atomic.AddInt32(&round, 1)
		if n == 1 {
			return schema.AssistantMessage("v1 简单架构 + 接口" + strings.Repeat("文字", 100))
		}
		return schema.AssistantMessage("v2 完整方案：技术选型 Go + Redis；数据模型 Order/User；接口 RESTful + gRPC；" +
			"性能 QPS 10000 延迟 < 50ms；监控 Prometheus + Grafana；灾备 多活" +
			strings.Repeat("详细描述", 50))
	}}
	actor := agent_v2.NewBasicAgent(agent_v2.WithName("proposal_writer"), agent_v2.WithSystemPrompt("写方案"), agent_v2.WithModel(actorStub))

	requiredKeywords := []string{"选型", "数据模型", "接口", "性能", "监控"}
	sess := agent_v2.NewRunSession()
	evalFunc := agent_v2.EvalFunc(func(_ context.Context, output *schema.Message) (bool, error) {
		hit := 0
		for _, kw := range requiredKeywords {
			if strings.Contains(output.Content, kw) {
				hit++
			}
		}
		passed := hit >= 4 && len([]rune(output.Content)) > 300
		sess.SetValue("eval_hit", fmt.Sprintf("%d/%d", hit, len(requiredKeywords)))
		return passed, nil
	})
	ra := agent_v2.NewReflectAgent(
		agent_v2.WithReflectName("proposal_review"),
		agent_v2.WithEvalFunc(evalFunc),
		agent_v2.WithReflectMaxRounds(4),
	).WithActor(actor)
	events, err := ra.Run(ctx60sMock(t), sess, schema.UserMessage("订单系统方案 QPS 10000"))
	if err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	out := agent_v2.FinalMessageByAgent(events, "proposal_review")
	if out == nil {
		t.Fatal("nil")
	}
	hit, _ := sess.GetValue("eval_hit")
	t.Logf("关键词: %v 最终: %.200s", hit, out.Content)
	if hit != "5/5" || actorStub.calls != 2 || out.Annotations["reflect_goal_matched"] != true || out.Annotations["reflect_rounds"] != 2 || !strings.Contains(out.Content, "选型") || !strings.Contains(out.Content, "监控") {
		t.Errorf("最终方案应含完整关键词，实际 %q", out.Content)
	}
}

// 合成发布策略只放行通过证据校验的最终版本，评审预算耗尽时转人工。
func TestAdv_SimulationReflectReviewCost(t *testing.T) {
	const accepted = "order=42 evidence=receipt-42"
	for _, tc := range []struct {
		name    string
		drafts  []string
		reviews int
	}{
		{"first_pass", []string{accepted}, 0},
		{"corrected", []string{"order=42 evidence=unknown", accepted}, 0},
		{"unresolved", []string{"order=42 evidence=unknown", "order=42 evidence=missing"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			m := &stubModel{reply: func(_, _ string, _ []*schema.Message) *schema.Message {
				draft := tc.drafts[min(calls, len(tc.drafts)-1)]
				calls++
				return schema.AssistantMessage(draft)
			}}
			actor := agent_v2.NewBasicAgent(agent_v2.WithName("order-review"), agent_v2.WithModel(m))
			ra := agent_v2.NewReflectAgent(agent_v2.WithReflectName("receipt-review"), agent_v2.WithReflectMaxRounds(2), agent_v2.WithEvalFunc(func(_ context.Context, m *schema.Message) (bool, error) { return m.Content == accepted, nil })).WithActor(actor)
			ev, err := ra.Run(ctx60sMock(t), agent_v2.NewRunSession(), schema.UserMessage("核对订单 42 与原始回执"))
			if err != nil {
				t.Fatal(err)
			}
			out := agent_v2.FinalMessage(ev)
			if out == nil {
				t.Fatal("缺少最终产出")
			}
			reviews := 0
			if out.Content != accepted {
				reviews = 1
			}
			if calls != len(tc.drafts) || reviews != tc.reviews {
				t.Fatalf("模型调用 %d 次，送审 %d 次，最终 %q", calls, reviews, out.Content)
			}
			t.Logf("模型调用 %d，每次 1 单位；人工复核 %d，每次 5 单位；合计 %d", calls, reviews, calls+5*reviews)
		})
	}
}

func TestProposalReview(t *testing.T) {
	const proposal = "架构分层，选型 Go，数据模型订单，接口 REST，QPS 10000，监控延迟，灾备双活"
	rejected := schema.AssistantMessage("approved")
	rejected.Annotations = map[string]any{"goal_matched": false}
	for _, tc := range []struct {
		name            string
		drafts, reviews []*schema.Message
		reason          string
	}{
		{"通过", []*schema.Message{schema.AssistantMessage(proposal)}, []*schema.Message{schema.AssistantMessage("approved")}, ""},
		{"改进", []*schema.Message{schema.AssistantMessage("初稿"), schema.AssistantMessage(proposal)}, []*schema.Message{schema.AssistantMessage("缺少技术选型"), schema.AssistantMessage("approved")}, ""},
		{"一直未通过", []*schema.Message{schema.AssistantMessage(proposal)}, []*schema.Message{schema.AssistantMessage("缺少细节")}, "not approved"},
		{"结构化否决", []*schema.Message{schema.AssistantMessage(proposal)}, []*schema.Message{rejected}, "not approved"},
		{"目标数字后缀", []*schema.Message{schema.AssistantMessage(strings.Replace(proposal, "10000", "100000", 1))}, []*schema.Message{schema.AssistantMessage("approved")}, "proposal missing target QPS"},
		{"未经核对就通过", []*schema.Message{schema.AssistantMessage("未完成")}, []*schema.Message{schema.AssistantMessage("approved")}, "proposal missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repeated := func(outputs []*schema.Message) *stubModel {
				i := 0
				return &stubModel{reply: func(_, _ string, _ []*schema.Message) *schema.Message {
					m := *outputs[min(i, len(outputs)-1)]
					i++
					return &m
				}}
			}
			actor, reviewer, coach := repeated(tc.drafts), repeated(tc.reviews), repeated([]*schema.Message{schema.AssistantMessage("给出量化数据和选型依据")})
			err := runProposal(ctx60sMock(t), actor, reviewer, coach)
			if tc.reason == "" && err != nil || tc.reason != "" && (err == nil || !strings.Contains(err.Error(), tc.reason)) {
				t.Fatalf("评审结果不符 %v", err)
			}
			want := len(tc.drafts)
			if tc.reason == "not approved" {
				want = 4
			}
			if actor.calls != want || reviewer.calls != want || coach.calls != want-1 {
				t.Fatalf("实际轮数 %d、%d、%d", actor.calls, reviewer.calls, coach.calls)
			}
		})
	}
}

func TestProposalEvidence(t *testing.T) {
	const goal = "订单系统"
	const draft = "架构选型、数据模型、接口、监控、灾备 QPS 10000"
	final := schema.AssistantMessage(draft)
	final.Annotations = map[string]any{"reflect_goal_matched": true, "reflect_rounds": 2}
	const review = "原始目标：订单系统\n\n待评估方案：\n" + draft + "\n\n请评估"
	writer := &modelTurns{inputs: []string{goal, "原始目标：订单系统\n\n上一轮你的回答：\n" + draft + "\n\n评审反馈：\n监控\n\n请改进"}, outputs: []string{draft, draft}}
	reviewer := &modelTurns{inputs: []string{review, review}, outputs: []string{"选型", "approved"}}
	coach := &modelTurns{inputs: []string{"原始目标：订单系统\n\n待改进方案：\n" + draft + "\n\n评审意见：\n选型\n\n请改进"}, outputs: []string{"监控"}}
	check := func() error { return checkProposal(goal, writer, reviewer, coach, final) }
	if err := check(); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"reflect_goal_matched", "reflect_rounds"} {
		original := final.Annotations[key]
		delete(final.Annotations, key)
		if err := check(); err == nil {
			t.Errorf("缺少 %s 仍通过", key)
		}
		final.Annotations[key] = original
	}
	for _, input := range []*string{&writer.inputs[1], &coach.inputs[0]} {
		original := *input
		*input = review
		if err := check(); err == nil {
			t.Error("把草稿本身的关键词当作了反馈")
		}
		*input = original
	}
}
