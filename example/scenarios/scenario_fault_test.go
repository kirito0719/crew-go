package scenarios_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"crew-go/agent_v2"
	"crew-go/example/scenarios"
	"crew-go/model"
	"crew-go/schema"
)

// 模型只发起一次指定取证，再交还实际工具结果。
type evidenceProbe struct{ name, args string }

func (m evidenceProbe) WithTools([]*schema.ToolInfo) (model.ChatModel, error) { return m, nil }
func (m evidenceProbe) Stream(context.Context, []*schema.Message, ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, model.ErrStreamUnsupported
}
func (m evidenceProbe) Generate(_ context.Context, msgs []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	for _, msg := range msgs {
		if msg.Role == schema.RoleTool {
			return schema.AssistantMessage(msg.Content), nil
		}
	}
	return schema.AssistantToolCallMessage([]schema.ToolCall{{ID: "probe", Type: "function", Function: schema.FunctionCall{Name: m.name, Arguments: m.args}}}), nil
}

func TestFaultScenarioEvidenceMatchesRequestedSource(t *testing.T) {
	for _, tc := range []struct{ agent, tool, arg, value, expect string }{
		{"log_inspector", "read_log", "endpoint", "/api/order", "Unknown column"},
		{"log_inspector", "read_log", "endpoint", "POST /api/order?id=7", "Unknown column"},
		{"log_inspector", "read_log", "endpoint", "/api/order-status", "最近无错误日志"},
		{"log_inspector", "read_log", "endpoint", "/api/health?source=order", "最近无错误日志"},
		{"db_inspector", "query_db", "table", "orders", "未发现 shipping_addr"},
		{"db_inspector", "query_db", "table", "order_events", "不存在"},
		{"code_inspector", "read_code", "path", "db/orders.go:88", "INSERT INTO orders"},
		{"code_inspector", "read_code", "path", "./db/orders.go:80-95", "INSERT INTO orders"},
		{"code_inspector", "read_code", "path", "old/db/orders.go", "内容略"},
		{"code_inspector", "read_code", "path", "db/archived_orders.go", "内容略"},
		{"code_inspector", "read_code", "path", "db/orders.go.bak", "内容略"},
	} {
		t.Run(tc.value, func(t *testing.T) {
			args, err := json.Marshal(map[string]string{tc.arg: tc.value})
			if err != nil {
				t.Fatal(err)
			}
			sc, ok := scenarios.Build("fault", evidenceProbe{tc.tool, string(args)}, nil)
			if !ok {
				t.Fatal("缺少故障诊断场景")
			}
			events, err := sc.SubAgents[tc.agent].Run(t.Context(), agent_v2.NewRunSession(), schema.UserMessage("读取指定数据源"))
			if err != nil {
				t.Fatal(err)
			}
			reply := agent_v2.FinalMessage(events)
			if reply == nil || !strings.Contains(reply.Content, tc.expect) {
				t.Fatalf("请求 %s，应该得到包含 %q 的取证结果，实际为 %v", tc.value, tc.expect, reply)
			}
		})
	}
}
