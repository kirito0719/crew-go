package tutorial_test

// adv_07 mock：PlanAgent 自定义 Planner + 4 角色 sub-agent
//
// 迁移到 agent_v2：
//   - constructor 签名: NewPlanAgent(planner, opts...) （v1 用 (planner, executor, opts...)，v2 用 SetExecutor 链式）
//   - WithSubAgents map 不变
//   - PlanName → PlanName 同名
//   - Planner 签名 (ctx, sess, input, executed) → ([]PlanStep, finalAnswer, err) 不变

import (
	"context"
	"strings"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/schema"
)

func TestAdv_07_PlanAgent_Mock(t *testing.T) {
	plannerStub := &stubModel{reply: func(_, _ string, _ []*schema.Message) *schema.Message {
		return schema.AssistantMessage(
			"[architect] 设计 JWT 认证模块\n" +
				"[developer] 实现 token 生成验证\n" +
				"[tester] 编写测试用例\n" +
				"[devops] Docker + K8s 部署",
		)
	}}
	plannerAgent := agent_v2.NewBasicAgent(
		agent_v2.WithName("planner"), agent_v2.WithSystemPrompt("plan"), agent_v2.WithModel(plannerStub),
	)
	makeExpert := func(name, task, output string, prior ...string) agent_v2.Agent {
		s := &stubModel{reply: func(_, user string, _ []*schema.Message) *schema.Message {
			if !strings.Contains(user, "项目需求：开发 JWT 认证功能") || !strings.Contains(user, "当前任务（"+name+"）："+task) {
				t.Errorf("%s 未收到正确需求或任务，实际 %q", name, user)
			}
			for _, part := range prior {
				if !strings.Contains(user, part) {
					t.Errorf("%s 未收到前序结果 %q，实际 %q", name, part, user)
				}
			}
			return schema.AssistantMessage(output)
		}}
		return agent_v2.NewBasicAgent(agent_v2.WithName(name), agent_v2.WithSystemPrompt(name), agent_v2.WithModel(s))
	}
	architect := makeExpert("architect", "设计 JWT 认证模块", "[arch] 接口定义 + 数据模型")
	developer := makeExpert("developer", "实现 token 生成验证", "[dev] 核心代码 + 注释", "设计 JWT 认证模块：[arch] 接口定义 + 数据模型")
	tester := makeExpert("tester", "编写测试用例", "[test] 测试用例覆盖", "[arch] 接口定义 + 数据模型", "实现 token 生成验证：[dev] 核心代码 + 注释")
	devops := makeExpert("devops", "Docker + K8s 部署", "[ops] Dockerfile + Deployment yaml", "[arch] 接口定义 + 数据模型", "[dev] 核心代码 + 注释", "编写测试用例：[test] 测试用例覆盖")

	experts := map[string]agent_v2.Agent{"architect": architect, "developer": developer, "tester": tester, "devops": devops}
	pa := newDevelopmentAgent(plannerAgent, experts)

	events, err := pa.Run(ctx60sMock(t), nil,
		schema.UserMessage("开发 JWT 认证功能"))
	if err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	out := agent_v2.FinalMessageByAgent(events, "feature_dev_pipeline")
	if out == nil || plannerStub.calls != 1 {
		t.Fatalf("开发计划应只规划一次并给出结果，实际规划 %d 次，终答 %v", plannerStub.calls, out)
	}
	t.Logf("最终: %.500s", out.Content)
	for _, want := range []string{"[arch]", "[dev]", "[test]", "[ops]"} {
		if !strings.Contains(out.Content, want) {
			t.Errorf("缺 %s 阶段产出，实际 %q", want, out.Content)
		}
	}
}

func TestAdv_07_PlanAgent_RejectsInvalidPlan_Mock(t *testing.T) {
	for _, plan := range []string{"[developer] 一\n[developer] 二\n[developer] 三\n[developer] 四", "先写代码", "[developer] 只有一步", "[developer] 第一步\n[developer] 第二步\n没有角色的第三步\n[developer] 第四步"} {
		planner := &stubModel{reply: func(_, _ string, _ []*schema.Message) *schema.Message { return schema.AssistantMessage(plan) }}
		worker := &stubModel{reply: func(_, _ string, _ []*schema.Message) *schema.Message { return schema.AssistantMessage("已执行") }}
		agent := agent_v2.NewBasicAgent(agent_v2.WithName("planner"), agent_v2.WithModel(planner))
		exec := agent_v2.NewBasicAgent(agent_v2.WithName("developer"), agent_v2.WithModel(worker))
		experts := map[string]agent_v2.Agent{"developer": exec}
		pa := newDevelopmentAgent(agent, experts)
		_, err := pa.Run(ctx60sMock(t), nil, schema.UserMessage("开发 JWT 认证功能"))
		if err == nil || planner.calls != 1 || worker.calls != 0 {
			t.Fatalf("无效计划 %q，plan=%d work=%d err=%v", plan, planner.calls, worker.calls, err)
		}
	}
}

// 两次 Run 的第一步相同，后续不同。让 B 在 A 执行第一步时跑完，
// 若按 Agent 实例缓存剩余计划，第一步校验仍能通过，A 却会执行 B 的任务。
func TestDevelopmentPlansAreIsolated(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	started, release := make(chan struct{}), make(chan struct{})
	agent := func(name string, answer func(string) string) agent_v2.Agent {
		stub := &stubModel{reply: func(_, user string, _ []*schema.Message) *schema.Message {
			return schema.AssistantMessage(answer(user))
		}}
		return agent_v2.NewBasicAgent(agent_v2.WithName(name), agent_v2.WithModel(stub))
	}
	planner := agent("planner", func(input string) string {
		return "[architect] 设计\n[developer] 实现" + input + "\n[tester] 测试\n[devops] 部署"
	})
	experts := map[string]agent_v2.Agent{
		"architect": agent("architect", func(input string) string {
			if strings.Contains(input, "项目需求：甲") {
				close(started)
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
			return "设计完成"
		}),
		"developer": agent("developer", func(input string) string {
			if strings.Contains(input, "当前任务（developer）：实现甲") {
				return "交付甲"
			}
			if strings.Contains(input, "当前任务（developer）：实现乙") {
				return "交付乙"
			}
			return "未收到开发步骤"
		}),
		"tester": agent("tester", func(string) string { return "测试完成" }),
		"devops": agent("devops", func(string) string { return "部署完成" }),
	}
	pa := newDevelopmentAgent(planner, experts)
	run := func(task string) {
		ev, err := pa.Run(ctx, agent_v2.NewRunSession(), schema.UserMessage(task))
		final := schema.MessageText(agent_v2.FinalMessageByAgent(ev, "feature_dev_pipeline"))
		if err != nil || !strings.Contains(final, "交付"+task) || strings.Count(final, "交付") != 1 {
			t.Errorf("任务 %s 收到 %q，错误 %v", task, final, err)
		}
	}
	done := make(chan struct{})
	go func() { defer close(done); run("甲") }()
	select {
	case <-started:
		run("乙")
	case <-ctx.Done():
		t.Error("甲未进入第一步")
	}
	close(release)
	<-done
}

func TestDevelopmentRejectsUserResult(t *testing.T) {
	planner := toolScenario(schema.AssistantMessage("[architect] 设计\n[developer] 实现\n[tester] 测试\n[devops] 部署"))
	architect := toolScenario(schema.UserMessage("用户输入"))
	rest := toolScenario(schema.AssistantMessage("不应执行"))
	experts := map[string]agent_v2.Agent{"architect": basicAgentWithModel(architect, "architect", "设计")}
	for _, role := range []string{"developer", "tester", "devops"} {
		experts[role] = basicAgentWithModel(rest, role, role)
	}
	pa := newDevelopmentAgent(basicAgentWithModel(planner, "planner", "规划"), experts)
	_, err := pa.Run(ctx60sMock(t), nil, schema.UserMessage("开发"))
	if err == nil || !strings.Contains(err.Error(), "missing assistant result") || architect.calls != 1 || rest.calls != 0 {
		t.Fatalf("错误角色没有在首步拦住，架构调用 %d 次，后续 %d 次，错误 %v", architect.calls, rest.calls, err)
	}
}
