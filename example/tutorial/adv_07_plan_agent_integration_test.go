//go:build integration

package tutorial_test

import (
	"testing"

	"crew-go/agent_v2"
	"crew-go/schema"
)

func TestAdv_07_PlanAgent(t *testing.T) {
	provider := requireAPIKey(t)

	plannerAgent := agent_v2.NewBasicAgent(
		agent_v2.WithName("planner"),
		agent_v2.WithSystemPrompt(
			"你是软件项目规划师。将用户的功能需求拆解为 4~6 个开发步骤，每步骤格式为：\n"+
				"[角色] 描述\n\n"+
				"角色只能是：architect（架构）、developer（开发）、tester（测试）、devops（部署）\n"+
				"示例：\n"+
				"[architect] 设计用户认证模块的数据模型和接口\n"+
				"[developer] 实现 JWT Token 生成和验证逻辑\n"+
				"四种角色每种至少安排一步。只输出步骤列表，一步一行。",
		),
		agent_v2.WithModel(newLLM(provider)),
	)

	architect := newBasicAgentV2(provider, "architect",
		"你是软件架构师。为给定任务设计清晰的技术架构，给出接口定义和数据模型。")
	developer := newBasicAgentV2(provider, "developer",
		"你是 Go 高级工程师。根据架构设计编写核心代码，附详细注释。")
	tester := newBasicAgentV2(provider, "tester",
		"你是 QA 工程师。为给定功能设计测试用例，包含正常流程和边界条件。")
	devops := newBasicAgentV2(provider, "devops",
		"你是 DevOps 工程师。提供 Docker 构建和 Kubernetes 部署配置。")

	experts := map[string]agent_v2.Agent{"architect": architect, "developer": developer, "tester": tester, "devops": devops}
	pa := newDevelopmentAgent(plannerAgent, experts)

	events, err := pa.Run(ctx300s(t), nil,
		schema.UserMessage("为电商平台开发用户登录和 JWT 认证功能（支持短信验证码和密码两种方式）"))
	if err != nil {
		t.Fatalf("PlanAgent 运行失败: %v", err)
	}
	out := agent_v2.FinalMessageByAgent(events, "feature_dev_pipeline")
	if out == nil || out.Role != schema.RoleAssistant || schema.MessageText(out) == "" {
		t.Fatal("未收到开发计划交付结果")
	}
	t.Logf("开发计划执行结果（前 600 字符）: %.600s", out.Content)
}
