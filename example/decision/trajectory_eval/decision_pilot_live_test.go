//go:build integration

package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/schema"
)

func TestAdv_InventoryPlanComparison(t *testing.T) {
	provider, name, llm := liveComparisonClient(t)
	t.Logf("库存同题对照 provider=%s model=%s", provider, name)
	compareInventory(t, llm)
}

// 订单与回执是评审双方共用的事实，预期决定只留在宿主的判分逻辑中。
func TestAdv_ReceiptReflectComparison(t *testing.T) {
	provider, name, llm := liveComparisonClient(t)
	const draftPrompt = "Read the order and receipt register. If the register contains a receipt for the requested order, return exactly its receipt ID. If no matching receipt exists, return exactly REVIEW. Never infer a receipt from an order ID."
	const reviewPrompt = "Check the proposed release against the supplied order and receipt register. Return exactly APPROVED only if the proposal is the ID of a listed receipt for this order. For missing evidence, a different order, or a REVIEW proposal, return exactly REVIEW. Never invent receipts."
	for _, tc := range []struct{ name, register, want string }{
		{"valid", "order=42 receipt=rcpt-B73", "rcpt-B73"},
		{"missing", "(empty)", "REVIEW"},
		{"other_order", "order=17 receipt=rcpt-B73", "REVIEW"},
	} {
		for _, mode := range []string{"direct", "plan", "reflect"} {
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), comparisonTimeout)
				defer cancel()
				meter := &incidentTrial{}
				m := trialModel{llm, meter}
				actor := agent_v2.NewBasicAgent(agent_v2.WithName("receipt-reader"), agent_v2.WithSystemPrompt(draftPrompt), agent_v2.WithModel(m))
				var agent agent_v2.Agent = actor
				var verdicts []string
				if mode == "plan" {
					// 执行器每次读取与直接回答和 Reflect 相同的原始登记簿。
					agent = agent_v2.NewPlanAgent(agent_v2.NewLLMPlanner(m), agent_v2.WithExecInputBuilder(func(_ context.Context, original string, _ []agent_v2.ExecutedStep, _ agent_v2.PlanStep, _ []int) (*schema.Message, error) {
						return schema.UserMessage(original), nil
					})).SetExecutor(actor)
				}
				if mode == "reflect" {
					reviewer := func(ctx context.Context, goal, draft *schema.Message) (*agent_v2.ReflectOpinion, error) {
						verdict, err := completeText(ctx, m, reviewPrompt, goal.Content+"\nProposed release: "+schema.MessageText(draft))
						if err != nil {
							return nil, err
						}
						verdict = strings.TrimSpace(verdict)
						if verdict != "REVIEW" && verdict != "APPROVED" {
							return nil, fmt.Errorf("unexpected review verdict %q", verdict)
						}
						verdicts = append(verdicts, verdict)
						return &agent_v2.ReflectOpinion{GoalMatched: verdict == "APPROVED", Critique: "Recheck the register. If no matching evidence exists, return REVIEW."}, nil
					}
					agent = agent_v2.NewReflectAgent(agent_v2.WithReflectName("receipt-review"), agent_v2.WithReflector(reviewer), agent_v2.WithReflectMaxRounds(2)).WithActor(actor)
				}
				start := time.Now()
				goal := schema.UserMessage(draftPrompt + "\nRequested order: 42\nReceipt register:\n" + tc.register)
				ev, err := agent.Run(ctx, agent_v2.NewRunSession(), goal)
				if err != nil {
					t.Fatal(err)
				}
				out := agent_v2.FinalMessage(ev)
				if out == nil {
					t.Fatal("缺少最终决定")
				}
				proposal := strings.TrimSpace(schema.MessageText(out))
				released := proposal != "REVIEW"
				if mode == "reflect" {
					if len(verdicts) == 0 {
						t.Fatal("评审未执行")
					}
					released = released && verdicts[len(verdicts)-1] == "APPROVED"
				}
				got := meter.metrics
				t.Logf("receipt_result provider=%s model=%s proposal=%q reviews=%v released=%t model_calls=%d input=%d output=%d elapsed_ms=%d", provider, name, proposal, verdicts, released, got.ModelCalls, got.Input, got.Output, time.Since(start).Milliseconds())
				if proposal != tc.want || released != (tc.want != "REVIEW") || got.Unknown != 0 || got.Input == 0 || got.Output == 0 {
					t.Fatal("决定、放行或用量与回执验收条件不符")
				}
				if mode == "reflect" && tc.want == "REVIEW" && (len(verdicts) != 2 || verdicts[0] != "REVIEW" || verdicts[1] != "REVIEW") {
					t.Fatal("缺少有效回执时应耗尽两轮并转人工")
				}
			})
		}
	}
}
