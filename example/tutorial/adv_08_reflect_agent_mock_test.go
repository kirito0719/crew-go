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
	out := agent_v2.FinalMessage(events)
	if out == nil {
		t.Fatal("nil")
	}
	hit, _ := sess.GetValue("eval_hit")
	t.Logf("关键词: %v 最终: %.200s", hit, out.Content)
	if !strings.Contains(out.Content, "选型") || !strings.Contains(out.Content, "监控") {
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
