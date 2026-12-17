package tutorial_test

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"crew-go/model"

	"crew-go/agent_v2"
	"crew-go/schema"
)

// ──────────────────────────────────────────────────────────────────
// 8. ReflectAgent（进阶）— 技术方案评审（Evaluator + ReflectorAgent 双 sub-agent 档）
//
// 评估档位互斥（NewReflectAgent fail-fast）：本例展示 sub-agent 档——模型
// evaluator 判过/不过（本例要求单独回复 approved），reflector 产改进
// 意见。确定性 EvalFunc 档见 adv_08 mock 孪生。
// ──────────────────────────────────────────────────────────────────

func runProposal(ctx context.Context, writer, reviewer, coach model.ChatModel) error {
	var drafts, verdicts, advice modelTurns

	actor := agent_v2.NewBasicAgent(
		agent_v2.WithName("proposal_writer"),
		agent_v2.WithSystemPrompt(
			"你是高级架构师，负责撰写技术方案。方案必须涵盖：\n"+
				"1. 系统架构图（文字描述）\n2. 核心技术选型（含备选方案）\n"+
				"3. 数据模型设计\n4. 接口定义（RESTful/gRPC）\n"+
				"5. 性能预估和压测方案\n6. 监控告警策略\n7. 灾备方案\n"+
				"每项一行，保留架构、选型、数据模型、接口、QPS 10000、监控、灾备这些关键词，限 400 字。收到改进意见后针对性修改。",
		),
		agent_v2.WithModel(writer),
		agent_v2.WithHooks(&drafts),
	)

	evaluator := agent_v2.NewBasicAgent(
		agent_v2.WithName("tech_reviewer"),
		agent_v2.WithSystemPrompt(
			"你是严格的技术评审员。评估收到的技术方案是否完整，重点检查：\n"+
				"- 是否有具体技术选型（必须包含 '选型' 或 'stack'）\n"+
				"- 是否有性能指标（必须包含 QPS/TPS/延迟等数字）\n"+
				"- 是否有监控方案（必须包含 'Prometheus' 或 '监控'）\n"+
				"通过时只输出一个单词：approved（小写、不要任何其他文字）；"+
				"不通过时列出具体不足项（不要出现 approved 字样）。",
		),
		agent_v2.WithModel(reviewer),
		agent_v2.WithHooks(&verdicts),
	)

	reflector := agent_v2.NewBasicAgent(
		agent_v2.WithName("improvement_coach"),
		agent_v2.WithSystemPrompt(
			"你是技术写作教练。根据评审意见，给出 3 条具体可操作的改进建议：\n"+
				"1. [具体缺失项] 如何补充\n"+
				"格式要精准，避免泛泛而谈。",
		),
		agent_v2.WithModel(coach),
		agent_v2.WithHooks(&advice),
	)

	session := agent_v2.NewRunSession()
	ra := agent_v2.NewReflectAgent(
		agent_v2.WithReflectName("proposal_review"),
		agent_v2.WithEvaluator(evaluator),
		agent_v2.WithReflectorAgent(reflector),
		agent_v2.WithReflectMaxRounds(4),
	).WithActor(actor)

	const goal = "请设计一个高并发订单处理系统的技术方案（目标 QPS 10000）"
	events, err := ra.Run(ctx, session, schema.UserMessage(goal))
	if err != nil {
		return fmt.Errorf("review proposal: %w", err)
	}
	return checkProposal(goal, &drafts, &verdicts, &advice, agent_v2.FinalMessageByAgent(events, "proposal_review"))
}

var targetQPS = regexp.MustCompile(`QPS[ \t]+10000(?:$|[^0-9.,eE]|[.,](?:$|[^0-9]))`)

// 预算用尽也会正常返回最后一稿。校验编排记录的达标状态、审稿结论和实际交付版本。
func checkProposal(goal string, drafts, verdicts, advice *modelTurns, final *schema.Message) error {
	n := len(drafts.outputs)
	if n < 1 || n > 4 || len(drafts.inputs) != n || len(verdicts.inputs) != n || len(verdicts.outputs) != n || len(advice.inputs) != n-1 || len(advice.outputs) != n-1 {
		return fmt.Errorf("unexpected review counts: drafts %d, verdicts %d, feedback %d", n, len(verdicts.outputs), len(advice.outputs))
	}
	if final == nil || final.Role != schema.RoleAssistant || schema.MessageText(final) != drafts.outputs[n-1] {
		return fmt.Errorf("final proposal differs from reviewed draft")
	}
	if final.Annotations["reflect_goal_matched"] != true || final.Annotations["reflect_rounds"] != n || strings.TrimSpace(verdicts.outputs[n-1]) != "approved" {
		return fmt.Errorf("proposal was not approved after %d rounds", n)
	}
	if drafts.inputs[0] != goal {
		return fmt.Errorf("initial draft missing goal")
	}
	for i, draft := range drafts.outputs {
		// 把标题和对应正文一同核对，避免正文恰好包含评语时误判为已传递。
		review := fmt.Sprintf("原始目标：%s\n\n待评估方案：\n%s\n\n", goal, draft)
		if strings.TrimSpace(draft) == "" || !strings.HasPrefix(verdicts.inputs[i], review) {
			return fmt.Errorf("reviewer missing goal or draft at round %d", i+1)
		}
		if i == n-1 {
			break
		}
		reason, tip := verdicts.outputs[i], advice.outputs[i]
		feedback := fmt.Sprintf("原始目标：%s\n\n待改进方案：\n%s\n\n评审意见：\n%s\n\n", goal, draft, reason)
		revision := fmt.Sprintf("原始目标：%s\n\n上一轮你的回答：\n%s\n\n评审反馈：\n%s\n\n", goal, draft, tip)
		if strings.TrimSpace(reason) == "" || strings.TrimSpace(tip) == "" || !strings.HasPrefix(advice.inputs[i], feedback) || !strings.HasPrefix(drafts.inputs[i+1], revision) {
			return fmt.Errorf("missing feedback for round %d", i+1)
		}
	}
	text := schema.MessageText(final)
	for _, part := range []string{"架构", "选型", "数据模型", "接口", "监控", "灾备"} {
		if !strings.Contains(text, part) {
			return fmt.Errorf("proposal missing %q", part)
		}
	}
	if !targetQPS.MatchString(text) {
		return fmt.Errorf("proposal missing target QPS")
	}
	return nil
}
