package tutorial_test

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"crew-go/agent_v2"
	"crew-go/schema"
)

// ──────────────────────────────────────────────────────────────────
// 7. PlanAgent（进阶）— 功能开发（多专家子 Agent + 自定义 Planner）
//
// **v2 迁移说明**：
//   - PlanAgent constructor: NewPlanAgent(planner, opts...) + .SetExecutor(developer)
//   - Planner 闭包签名 (ctx, sess, input, executed) → 不变
//   - StepResultMapper：v2 暂未提供等价 API（默认拼步骤内容），定制需走 ExecInputBuilder 路径
// ──────────────────────────────────────────────────────────────────

func newDevelopmentAgent(plannerAgent agent_v2.Agent, experts map[string]agent_v2.Agent) agent_v2.Agent {
	execInputBuilder := agent_v2.ExecInputBuilder(func(
		_ context.Context,
		original string,
		executed []agent_v2.ExecutedStep,
		current agent_v2.PlanStep,
		_ []int,
	) (*schema.Message, error) {
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("项目需求：%s\n\n", original))
		if len(executed) > 0 {
			sb.WriteString("已完成工作摘要：\n")
			for _, e := range executed {
				sb.WriteString(fmt.Sprintf("- %s：%.200s\n", e.Step, e.Result))
			}
			sb.WriteString("\n")
		}
		sb.WriteString(fmt.Sprintf("当前任务（%s）：%s\n这是教学演示。只交付当前步骤的核心片段和说明，控制在 300 字以内。", current.SubAgentName, current.Description))
		return schema.UserMessage(sb.String()), nil
	})

	return agent_v2.NewPlanAgent(
		newDevelopmentPlanner(plannerAgent, experts),
		agent_v2.PlanName("feature_dev_pipeline"),
		agent_v2.WithSubAgents(experts),
		agent_v2.WithExecInputBuilder(execInputBuilder),
	).SetExecutor(experts["developer"])
}

func newDevelopmentPlanner(plannerAgent agent_v2.Agent, experts map[string]agent_v2.Agent) agent_v2.Planner {
	var cachedSteps []agent_v2.PlanStep
	return func(ctx context.Context, sess *agent_v2.RunSession, input string, executed []agent_v2.ExecutedStep) ([]agent_v2.PlanStep, string, error) {
		if len(executed) == 0 {
			events, err := plannerAgent.Run(ctx, sess, schema.UserMessage(input))
			if err != nil {
				return nil, "", fmt.Errorf("planner: %w", err)
			}
			msg := agent_v2.FinalMessage(events)
			if msg == nil {
				return nil, "", errors.New("planner nil")
			}
			cachedSteps = cachedSteps[:0]
			for _, line := range strings.Split(msg.Content, "\n") {
				line = strings.TrimSpace(line)
				if line == "" {
					continue
				}
				body, tagged := strings.CutPrefix(line, "[")
				role, desc, closed := strings.Cut(body, "]")
				role, desc = strings.TrimSpace(role), strings.TrimSpace(desc)
				if !tagged || !closed || experts[role] == nil || desc == "" {
					return nil, "", fmt.Errorf("invalid development step %q", line)
				}
				cachedSteps = append(cachedSteps, agent_v2.PlanStep{Description: desc, SubAgentName: role})
			}
			if len(cachedSteps) < 4 || len(cachedSteps) > 6 {
				return nil, "", fmt.Errorf("expected four to six development steps, got %d", len(cachedSteps))
			}
		}
		for i, step := range executed {
			if i >= len(cachedSteps) || step.Agent != cachedSteps[i].SubAgentName || step.Step != cachedSteps[i].Description || strings.TrimSpace(step.Result) == "" {
				return nil, "", fmt.Errorf("unexpected development step result at position %d: %+v", i+1, step)
			}
		}
		return cachedSteps[len(executed):], "", nil
	}
}
