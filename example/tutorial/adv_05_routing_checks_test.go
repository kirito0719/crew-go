package tutorial_test

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"crew-go/agent_v2"
	"crew-go/hook"
	"crew-go/model"
	"crew-go/schema"
)

func TestAdv_05_RoutingDescriptionsInjection_Mock(t *testing.T) {
	classifier := &stubModel{reply: func(_ string, user string, _ []*schema.Message) *schema.Message {
		if !strings.Contains(user, "配送进度") {
			t.Errorf("分类器缺少原始问题：%q", user)
		}
		for line := range strings.SplitSeq(user, "\n") {
			name, desc, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(line), "- "), ": ")
			if ok && strings.Contains(desc, "签收") {
				return schema.AssistantMessage(name)
			}
		}
		return schema.AssistantMessage("missing_shipping_description")
	}}
	expert := &stubModel{reply: func(_ string, _ string, _ []*schema.Message) *schema.Message {
		return schema.AssistantMessage("查询配送进度")
	}}
	runShippingQuestion(ctx60sMock(t), t, classifier, expert)
}

func runShippingQuestion(ctx context.Context, t *testing.T, classifierModel, expertModel model.ChatModel) {
	t.Helper()

	// 检查实际送模的清单，防止分类器猜对目标掩盖描述未注入。
	var turns, expert modelTurns
	classifier := agent_v2.NewBasicAgent(
		agent_v2.WithName("classifier"),
		agent_v2.WithSystemPrompt(
			"你是路由分类器。用户消息里会给出一份『可路由的目标分支』清单（每行格式 branch_name: 描述）。"+
				"请严格从该清单里挑出最匹配用户问题的 branch_name，只输出这个 branch_name 本身，"+
				"不要输出任何其他文字，也不要编造清单里没有的名字。",
		),
		agent_v2.WithModel(classifierModel),
		agent_v2.WithHooks(&turns),
	)

	billing := basicAgentWithModel(expertModel, "billing", "你处理账单/发票问题，简短回复。")
	shipping := agent_v2.NewBasicAgent(agent_v2.WithName("shipping"), agent_v2.WithSystemPrompt("你处理物流/配送问题，简短回复。"), agent_v2.WithModel(expertModel), agent_v2.WithHooks(&expert))
	refund := basicAgentWithModel(expertModel, "refund", "你处理退款/售后问题，简短回复。")

	ra := agent_v2.NewRoutingAgent(
		agent_v2.WithRoutingName("ecommerce_support"),
		agent_v2.WithRoutingClassifier(classifier),
		agent_v2.WithRoutingDescriptions(map[string]string{
			"billing":  "账单、发票、扣费、付款方式相关问题",
			"shipping": "物流、配送、快递、签收、发货时效相关问题",
			"refund":   "退货、退款、售后、商品质量相关问题",
		}),
	).
		AddBranch("billing", billing).
		AddBranch("shipping", shipping).
		AddBranch("refund", refund)

	const question = "我下单的快递已经五天了还没送到，能帮我查下配送进度吗？"
	events, err := ra.Run(ctx, nil,
		schema.UserMessage(question))
	if err != nil {
		t.Fatalf("RoutingAgent 运行失败: %v", err)
	}
	if err := turns.oneInput("classifier", question, "billing: 账单、发票、扣费、付款方式相关问题", "shipping: 物流、配送、快递、签收、发货时效相关问题", "refund: 退货、退款、售后、商品质量相关问题"); err != nil {
		t.Fatal(err)
	}
	if err := checkExpertDelivery(events, &expert, question, "shipping", "ecommerce_support"); err != nil {
		t.Fatal(err)
	}
}

func TestAdv_05_RoutingAgent_RouteTool_Mock(t *testing.T) {
	classifier := &stubModel{reply: func(_ string, user string, _ []*schema.Message) *schema.Message {
		if !strings.Contains(user, "PostgreSQL") || !strings.Contains(user, "database:") {
			t.Errorf("分类器缺少问题或候选：%q", user)
		}
		return schema.AssistantToolCallMessage([]schema.ToolCall{{ID: "route", Type: "function", Function: schema.FunctionCall{Name: agent_v2.RouteTool, Arguments: `{"target":"database"}`}}})
	}}
	expert := &stubModel{reply: func(_ string, _ string, _ []*schema.Message) *schema.Message {
		return schema.AssistantMessage("检查索引")
	}}
	runDatabaseRoute(ctx60sMock(t), t, classifier, expert)
	if classifier.calls != 1 {
		t.Fatalf("分类器没有在 route_to 后直接交回，模型调用 %d 次", classifier.calls)
	}
}

// routeToolReceipt 只装在仅开放 route_to 的分类器上，记录工具实际成功的次数。
type routeToolReceipt struct {
	hook.NoOpHooks
	success atomic.Int32
}

func (r *routeToolReceipt) OnToolEnd(ctx context.Context, _ *hook.AgentInfo, out *schema.ToolOutput) (context.Context, error) {
	if out != nil && out.Result != nil && out.Result.Success {
		r.success.Add(1)
	}
	return ctx, nil
}

func runDatabaseRoute(ctx context.Context, t *testing.T, classifierModel, expertModel model.ChatModel) {
	t.Helper()
	receipt := &routeToolReceipt{}
	var turns, expert modelTurns

	classifier := agent_v2.NewBasicAgent(
		agent_v2.WithName("tool_classifier"),
		agent_v2.WithSystemPrompt(
			"你是技术支持工单路由器。必须调用 route_to 工具选择目标分支（target 只能是 "+
				"database / code 之一），不要自己回答用户问题。",
		),
		agent_v2.WithModel(classifierModel),
		agent_v2.WithHooks(hook.NewChainHooks(&turns, receipt)),
		agent_v2.WithRouteTool(),
	)

	dbExpert := agent_v2.NewBasicAgent(agent_v2.WithName("database"), agent_v2.WithSystemPrompt("你是数据库专家。回答必须包含关键词「索引」。"), agent_v2.WithModel(expertModel), agent_v2.WithHooks(&expert))
	codeExpert := basicAgentWithModel(expertModel, "code",
		"你是 Go 工程师。回答必须包含关键词「重构」。")

	r := agent_v2.NewRoutingAgent(
		agent_v2.WithRoutingName("tool_router"),
		agent_v2.WithRoutingClassifier(classifier),
		agent_v2.WithRoutingDescriptions(map[string]string{
			"database": "数据库问题（慢查询/索引/连接池）",
			"code":     "代码/逻辑问题",
		}),
	).
		AddBranch("database", dbExpert).
		AddBranch("code", codeExpert)

	const question = "我们的 PostgreSQL 订单表查询越来越慢，单表 5000 万行，怎么优化？"
	events, err := r.Run(ctx, agent_v2.NewRunSession(),
		schema.UserMessage(question))
	if err != nil {
		t.Fatalf("RoutingAgent 运行失败: %v", err)
	}
	if err := turns.oneInput("tool_classifier", question, "database: 数据库问题", "code: 代码/逻辑问题"); err != nil {
		t.Fatal(err)
	}
	if receipt.success.Load() != 1 {
		t.Fatalf("期望一次成功的 route_to，实际 %d 次", receipt.success.Load())
	}
	if err := checkExpertDelivery(events, &expert, question, "database", "tool_router"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(schema.MessageText(agent_v2.FinalMessageByAgent(events, "tool_router")), "索引") {
		t.Fatal("数据库专家答复缺少索引建议")
	}
}

func checkExpertDelivery(events []*agent_v2.AgentEvent, expert *modelTurns, question, branch, router string) error {
	if err := checkDelivery(events, branch, router); err != nil {
		return err
	}
	if err := expert.oneInput(branch, question); err != nil {
		return err
	}
	if expert.inputs[0] != question || expert.outputs[0] != schema.MessageText(agent_v2.FinalMessageByAgent(events, branch)) {
		return fmt.Errorf("unexpected question or reply for %s", branch)
	}
	return nil
}

func basicAgentWithModel(llm model.ChatModel, name, system string) agent_v2.Agent {
	return agent_v2.NewBasicAgent(
		agent_v2.WithName(name),
		agent_v2.WithSystemPrompt(system),
		agent_v2.WithModel(llm),
	)
}
