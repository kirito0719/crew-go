package main

import (
	"sync"
	"testing"

	"crew-go/agent_v2"
	"crew-go/schema"
)

func TestSkillSmokeRequiresRightSKUAndDeliveredResult(t *testing.T) {
	p := new(stockProbe)
	box, err := buildBox(t.TempDir(), p)
	if err != nil {
		t.Fatal(err)
	}
	run := func(sku string) (string, error) {
		res, err := box.RunSkillAction(t.Context(), "inventory", "get_stock", map[string]any{"sku": sku})
		if err != nil {
			return "", err
		}
		return res.Output, nil
	}
	if _, err := run("SKU-0000"); err == nil || p.executions.Load() != 0 {
		t.Fatalf("错误 SKU 返回库存: %v", err)
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 2 {
		wg.Go(func() {
			<-start
			got, err := run(stockSKU)
			if err != nil || got != stockReceipt {
				t.Errorf("执行结果 %q: %v", got, err)
			}
		})
	}
	close(start)
	wg.Wait()
	if p.executions.Load() != 2 || p.passed("237 件") {
		t.Fatal("库存结果未送模")
	}
	const arguments = `{"skill":"inventory","action":"get_stock","args":{"sku":"SKU-7788"}}`
	observe := func(arguments, resultID, receipt string) {
		t.Helper()
		call := schema.AssistantToolCallMessage([]schema.ToolCall{{
			ID: "lookup", Function: schema.FunctionCall{Name: agent_v2.RunSkillActionToolName, Arguments: arguments},
		}})
		input := &schema.ModelInput{Messages: []*schema.Message{call, schema.ToolResultMessage(resultID, receipt)}}
		if _, err := p.OnModelStart(t.Context(), nil, input); err != nil {
			t.Fatal(err)
		}
	}
	observe(arguments, "other", stockReceipt)
	observe(`{"skill":"inventory","action":"get_stock","args":{"sku":"WRONG"}}`, "lookup", stockReceipt)
	observe(arguments, "lookup", "[not_found] "+stockReceipt)
	if p.passed("237 件") {
		t.Fatal("接受了错误调用、商品或报错回执")
	}
	observe(arguments, "lookup", stockReceipt)
	if !p.passed("库存 **237** 件") || p.passed("1237 件") || p.passed("237.5 件") {
		t.Fatal("最终库存数量判断错误")
	}
}
