package tutorial_test

import (
	"strings"
	"testing"

	"crew-go/schema"
)

const mockReceipt = "退款已受理：订单 ORD-001234 款项将在 3~5 个工作日退回原支付方式"

func refundSteps() []*schema.Message {
	return []*schema.Message{
		tutorialCall("query", "query_order", `{"order_id":"ORD-001234"}`),
		tutorialCall("stock", "check_inventory", `{"product_name":"无线键盘"}`),
		tutorialCall("refund", "submit_refund", `{"order_id":"ORD-001234","reason":"缺货取消"}`),
		schema.AssistantMessage("订单因仓库库存不足取消。\n" + mockReceipt),
	}
}

func TestAdv_01_BasicAgent_Mock(t *testing.T) {
	llm := toolScenario(refundSteps()...)
	if err := runRefund(ctx60sMock(t), t, llm); err != nil {
		t.Fatal(err)
	}
	assertToolInput(t, llm.lastSeen, "query", "仓库库存不足")
	assertToolInput(t, llm.lastSeen, "stock", "无线键盘 暂时缺货")
	assertToolInput(t, llm.lastSeen, "refund", mockReceipt)
}

func TestRefundRejectsIncorrectExecution(t *testing.T) {
	for _, tc := range []struct {
		name   string
		index  int
		reply  *schema.Message
		reason string
	}{
		{"wrong order", 0, tutorialCall("query", "query_order", `{"order_id":"ORD-005678"}`), "sequence"},
		{"wrong product", 1, tutorialCall("stock", "check_inventory", `{"product_name":"机械鼠标"}`), "sequence"},
		{"failed refund", 2, tutorialCall("refund", "submit_refund", `{"order_id":"ORD-001234","reason":" "}`), "sequence"},
		{"only receipt", 3, schema.AssistantMessage(mockReceipt), "receipt"},
		{"mixed receipts", 3, schema.AssistantMessage("仓库库存不足\n" + strings.Replace(mockReceipt, "001234", "005678", 1) + "\n" + mockReceipt), "receipt"},
		{"changed receipt", 3, schema.AssistantMessage("退款今天到账"), "receipt"},
		{"duplicate receipt", 3, schema.AssistantMessage("仓库库存不足\n" + mockReceipt + "\n" + mockReceipt), "receipt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := refundSteps()
			steps[tc.index] = tc.reply
			err := runRefund(ctx60sMock(t), t, toolScenario(steps...))
			if err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("应拒绝 %s，得到 %v", tc.name, err)
			}
		})
	}
}
