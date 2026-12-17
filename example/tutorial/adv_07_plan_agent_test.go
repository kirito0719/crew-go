package tutorial_test

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"crew-go/agent_v2"
	"crew-go/hook"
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
		agent_v2.WithPlanHooks(developmentHook{}),
		agent_v2.WithSubAgents(experts),
		agent_v2.WithExecInputBuilder(execInputBuilder),
	).SetExecutor(experts["developer"])
}

// 这条教学流程只在单次 Run 内重用计划。并发调用同一 Agent 时，
// 各自的 plan 节点只能读取本次调用解析成功的步骤。
type developmentHook struct{ hook.NoOpHooks }
type developmentKey struct{}
type developmentRun struct{ steps []agent_v2.PlanStep }

func (developmentHook) OnAgentStart(ctx context.Context, _ *hook.AgentInfo, _ *hook.AgentInput) (context.Context, error) {
	return context.WithValue(ctx, developmentKey{}, &developmentRun{}), nil
}

func newDevelopmentPlanner(plannerAgent agent_v2.Agent, experts map[string]agent_v2.Agent) agent_v2.Planner {
	return func(ctx context.Context, sess *agent_v2.RunSession, input string, executed []agent_v2.ExecutedStep) ([]agent_v2.PlanStep, string, error) {
		run, ok := ctx.Value(developmentKey{}).(*developmentRun)
		if !ok {
			return nil, "", errors.New("missing development run")
		}
		if len(executed) == 0 {
			events, err := agent_v2.RunSubAgent(ctx, "planner", plannerAgent, schema.UserMessage(input))
			if err != nil {
				return nil, "", fmt.Errorf("planner: %w", err)
			}
			msg := agent_v2.FinalMessageByAgent(events, plannerAgent.Name())
			if msg == nil || msg.Role != schema.RoleAssistant {
				return nil, "", errors.New("missing development plan")
			}
			steps, err := parseDevelopmentSteps(schema.MessageText(msg), experts)
			if err != nil {
				return nil, "", err
			}
			run.steps = steps
		}
		for i, step := range executed {
			if i >= len(run.steps) || step.Agent != run.steps[i].SubAgentName || step.Step != run.steps[i].Description || strings.TrimSpace(step.Result) == "" {
				return nil, "", fmt.Errorf("unexpected development step result at position %d: %+v", i+1, step)
			}
		}
		// ExecutedStep 只保留结果文本。在安排下一步之前，核对刚完成的专家实际交付的角色和正文。
		if len(executed) > 0 {
			last := executed[len(executed)-1]
			reply := agent_v2.FinalMessageByAgent(sess.Events(), last.Agent)
			if reply == nil || reply.Role != schema.RoleAssistant || schema.MessageText(reply) != last.Result {
				return nil, "", fmt.Errorf("missing assistant result from %q", last.Agent)
			}
		}
		return run.steps[len(executed):], "", nil
	}
}

func parseDevelopmentSteps(text string, experts map[string]agent_v2.Agent) ([]agent_v2.PlanStep, error) {
	steps := make([]agent_v2.PlanStep, 0, 6)
	assigned := make(map[string]bool, len(experts))
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		body, tagged := strings.CutPrefix(line, "[")
		role, desc, closed := strings.Cut(body, "]")
		role, desc = strings.TrimSpace(role), strings.TrimSpace(desc)
		if !tagged || !closed || experts[role] == nil || desc == "" {
			return nil, fmt.Errorf("invalid development step %q", line)
		}
		assigned[role] = true
		steps = append(steps, agent_v2.PlanStep{Description: desc, SubAgentName: role})
	}
	if len(steps) < 4 || len(steps) > 6 {
		return nil, fmt.Errorf("expected four to six development steps, got %d", len(steps))
	}
	for _, name := range []string{"architect", "developer", "tester", "devops"} {
		if !assigned[name] {
			return nil, fmt.Errorf("development plan missing role %q", name)
		}
	}
	return steps, nil
}
