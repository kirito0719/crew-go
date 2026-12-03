package main

import (
	"testing"

	"crew-go/schema"
)

func TestApprovalRequiresActualCallAndMatchingDelivery(t *testing.T) {
	p := &deletionProbe{table: "logs", receipt: deletionReceipt}
	deliver := func(probe *deletionProbe, table, id, text string) {
		t.Helper()
		call := schema.AssistantToolCallMessage([]schema.ToolCall{{ID: "del", Function: schema.FunctionCall{Name: "delete_records", Arguments: `{"table":"` + table + `"}`}}})
		_, err := probe.OnModelStart(t.Context(), nil, &schema.ModelInput{Messages: []*schema.Message{call, schema.ToolResultMessage(id, text)}})
		if err != nil {
			t.Fatal(err)
		}
	}
	if result, err := p.deleteRecords(t.Context(), map[string]any{"table": "logs"}); err != nil || result == nil {
		t.Fatalf("delete: %v", err)
	}
	deliver(p, "logs", "other", deletionReceipt)
	deliver(p, "wrong", "del", deletionReceipt)
	if p.approved("88 行") {
		t.Fatal("接受了错误配对的回执")
	}
	deliver(p, "logs", "del", deletionReceipt)
	if !p.approved("影响 **88** 行") || p.approved("影响 188 行") || p.approved("影响 88.5 行") {
		t.Fatal("最终影响行数判断错误")
	}
	if _, err := p.deleteRecords(t.Context(), map[string]any{"table": "logs"}); err != nil {
		t.Fatal(err)
	}
	if p.approved("88 行") {
		t.Fatal("重复执行也通过")
	}

	deny := &deletionProbe{table: "events", receipt: "[tool_denied]"}
	deliver(deny, "logs", "del", "[tool_denied]")
	deliver(deny, "events", "del", "删除成功")
	if deny.delivered.Load() {
		t.Fatal("接受了不对应本次拒绝的结果")
	}
	deliver(deny, "events", "del", "[tool_denied] 用户拒绝执行")
	if !deny.delivered.Load() || deny.executions.Load() != 0 {
		t.Fatal("拒绝回执未配对")
	}
	if _, err := deny.deleteRecords(t.Context(), map[string]any{"table": "events"}); err == nil || deny.executions.Load() != 1 {
		t.Fatal("拒绝分支错误进工具体后仍可通过")
	}
}
