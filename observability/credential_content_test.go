package observability_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"crew-go/agent_v2"
	"crew-go/hook"
	"crew-go/observability"
	"crew-go/schema"
)

func TestStructuredCredentialFieldsInSpans(t *testing.T) {
	const sample = "synthetic-value-for-test"
	const visible = "visible-control"
	payload := `{"accounts":[{"aws_secret_access_key":"` + sample + `","db_passwd":"` + sample + `","clientSecret":"` + sample + `","x-amz-signature":"` + sample + `"}],"secretary":"` + visible + `","prompt_token_count":7}`
	h := newHarness(t, observability.WithContentRecording(true))
	ah := h.obs.AgentHooks()
	info := &hook.AgentInfo{Name: "a", Type: "base"}
	message := schema.UserMessage(payload)
	message.ContentBlocks = []*schema.ContentBlock{{Data: &schema.DataContentBlock{Data: map[string]any{"password": sample, "control": visible}}}}
	ctx, _ := ah.OnAgentStart(context.Background(), info, &hook.AgentInput{Messages: []*schema.Message{message}})
	tctx, _ := ah.OnToolStart(ctx, info, &schema.ToolInput{Name: "lookup", CallId: "c1", ArgumentsJSON: payload})
	ah.OnToolEnd(tctx, info, &schema.ToolOutput{CallId: "c1", Result: &schema.ToolCallResult{Output: payload}})
	ah.OnAgentEnd(ctx, info, &hook.AgentOutput{})
	tool := h.span(t, "execute_tool lookup")
	for name, text := range map[string]string{
		"工具参数": strAttr(t, tool, observability.AttrToolCallArguments),
		"工具返回": strAttr(t, tool, observability.AttrToolCallResult),
		"失败详情": tool.Status().Description,
		"输入消息": strAttr(t, h.span(t, "invoke_agent a"), observability.AttrInputMessages),
	} {
		if strings.Contains(text, sample) || !strings.Contains(text, visible) || !strings.Contains(text, "[REDACTED]") || !strings.Contains(text, "prompt_token_count") {
			t.Errorf("%s 未正确区分凭据与普通字段: %s", name, text)
		}
	}
	if message.Content != payload || message.ContentBlocks[0].Data.Data.(map[string]any)["password"] != sample {
		t.Fatal("观测修改了原始业务消息")
	}
}

func TestEventCredentialMetadataWithoutContentRecording(t *testing.T) {
	h := newHarness(t)
	oh := h.obs.OrchHooks()
	ctx, _ := oh.OnNodeStart(context.Background(), "worker")
	oh.OnNodeEvent(ctx, "worker", agent_v2.Event{Type: "custom", Metadata: map[string]any{
		"secret_key": "synthetic-event-value", "db_passwd": 900123, "secretary": "ordinary-field",
	}})
	oh.OnNodeEnd(ctx, "worker", nil)
	ev, ok := hasEvent(h.span(t, "node worker"), "crew.custom")
	if !ok {
		t.Fatal("缺少自定义事件")
	}
	if text := fmt.Sprint(ev.Attributes); strings.Contains(text, "synthetic-event-value") || strings.Contains(text, "900123") || !strings.Contains(text, "ordinary-field") {
		t.Errorf("事件元数据未正确区分凭据与普通字段: %s", text)
	}
}
