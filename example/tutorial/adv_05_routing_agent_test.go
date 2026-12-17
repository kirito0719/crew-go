//go:build integration

package tutorial_test

import (
	"testing"

	"crew-go/agent_v2"
	"crew-go/schema"
)

// ──────────────────────────────────────────────────────────────────
// 5. RoutingAgent（进阶）— 四域技术支持路由（含 Fallback）
// ──────────────────────────────────────────────────────────────────

func TestAdv_05_RoutingAgent(t *testing.T) {
	provider := requireAPIKey(t)

	classifier := agent_v2.NewBasicAgent(
		agent_v2.WithName("classifier"),
		agent_v2.WithSystemPrompt(
			"你是技术支持工单分类器。根据用户描述，只输出下列类别之一（不加任何其他内容）：\n"+
				"database - 数据库问题\n"+
				"network  - 网络/连接问题\n"+
				"security - 安全/权限问题\n"+
				"code     - 代码/逻辑问题",
		),
		agent_v2.WithModel(newLLM(provider)),
	)

	dbExpert := newBasicAgentV2(provider, "database",
		"你是数据库专家（PostgreSQL/MySQL/Redis）。给出具体的查询优化、索引或连接池建议。")
	netExpert := newBasicAgentV2(provider, "network",
		"你是网络工程师。诊断 TCP/HTTP/DNS 问题，给出 Linux 命令级别的排查步骤。")
	secExpert := newBasicAgentV2(provider, "security",
		"你是安全工程师（OWASP Top10 专家）。分析漏洞并给出修复代码示例。")
	codeExpert := newBasicAgentV2(provider, "code",
		"你是高级 Go/Python 工程师。定位代码 Bug，给出带注释的修复版本。")
	generalSupport := newBasicAgentV2(provider, "general",
		"你是通用技术支持。对无法归类的问题给出初步排查建议，并告知用户可能需要升级工单。")

	ra := agent_v2.NewRoutingAgent(
		agent_v2.WithRoutingName("tech_support_router"),
		agent_v2.WithRoutingClassifier(classifier),
		agent_v2.WithRoutingFallback(generalSupport),
		agent_v2.WithRoutingDescriptions(map[string]string{
			"database": "SQL 慢查询、索引缺失、连接池耗尽、主从延迟等数据库问题",
			"network":  "API 超时、DNS 解析失败、TLS 握手错误、防火墙拦截等网络问题",
			"security": "SQL 注入、XSS、权限绕过、Token 泄露等安全漏洞",
			"code":     "空指针、内存泄漏、并发竞争、算法错误等代码逻辑问题",
		}),
	).
		AddBranch("database", dbExpert).
		AddBranch("network", netExpert).
		AddBranch("security", secExpert).
		AddBranch("code", codeExpert)

	events, err := ra.Run(ctx300s(t), nil,
		schema.UserMessage("我们的 PostgreSQL 查询在数据量超过 100 万行后变得非常慢，EXPLAIN 显示全表扫描，怀疑缺少索引"))
	if err != nil {
		t.Fatalf("RoutingAgent 运行失败: %v", err)
	}
	out := mustFinalMessageV2(t, events)
	t.Logf("路由后专家回复: %s", out.Content)

	if err := checkDelivery(events, "database", "tech_support_router"); err != nil {
		t.Fatal(err)
	}
}

// 分类器应收到全部候选的描述，并将配送问题交给物流分支。
func TestAdv_05_RoutingDescriptionsInjection(t *testing.T) {
	provider := requireAPIKey(t)
	runShippingQuestion(ctx300s(t), t, newLLM(provider), newLLM(provider))
}

// TestAdv_05_RoutingAgent_RouteTool 真 LLM × priority-1（tool_call 信号）：
// classifier 装备框架内置 route_to（WithRouteTool，return-direct）——四编排
// review RT-M3 后此路径首次有真 LLM 覆盖（TestAdv_05_RoutingAgent 走 priority-3
// 纯文本；单测 route_tool_test.go 走 stub model）。
func TestAdv_05_RoutingAgent_RouteTool(t *testing.T) {
	provider := requireAPIKey(t)
	runDatabaseRoute(ctx300s(t), t, newLLM(provider), newLLM(provider))
}
