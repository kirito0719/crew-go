package agent_v2_test

import (
	"context"
	"slices"
	"testing"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/schema"
	"crew-go/tool"
)

// 业务可以按解码后的资源名归一化。任何字符串都只能匹配同一指纹，只有明确的工具级批准才跨资源生效。
func TestApproval_CustomFingerprintIsNeverAToolGrant(t *testing.T) {
	for _, tc := range []struct {
		name, choice, resource string
		toolWide               bool
	}{
		{"特殊字符", agent_v2.ApprovalOptionApproveAlways, `\u0001*`, false},
		{"空串", agent_v2.ApprovalOptionApproveAlways, "", false},
		{"显式工具级", agent_v2.ApprovalOptionApproveAlwaysTool, `\u0001*`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var executed []string
			tk := tool.NewToolkit()
			tk.Register(tool.NewFuncTool("save", "记录请求", nil, func(_ context.Context, args map[string]any) (*tool.Result, error) {
				executed = append(executed, args["request"].(string))
				return tool.Success("ok"), nil
			}))
			call := func(id, resource string) *schema.Message {
				return schema.AssistantToolCallMessage([]schema.ToolCall{recallCall(id, "save",
					`{"resource":"`+resource+`","request":"`+id+`"}`)})
			}
			m := newStubModel([]*schema.Message{
				call("first", tc.resource), call("same", tc.resource), call("different", "other"),
				schema.AssistantMessage("done"),
			})
			ag := agent_v2.NewBasicAgent(agent_v2.WithName("approval_scope"), agent_v2.WithToolkit(tk),
				agent_v2.WithModel(m), agent_v2.WithApprovalMode(agent_v2.ApprovalAsk),
				agent_v2.WithApprovalScope(func(call schema.ToolCall) string {
					args, err := call.Function.ParseArguments()
					if err != nil {
						t.Errorf("参数解码失败 %v", err)
						return call.Function.Arguments
					}
					return args["resource"].(string)
				}))
			ctx := compose_v2.WithCheckpointerCtx(t.Context(), compose_v2.NewInMemoryCheckpointer())
			s := agent_v2.NewRunSession()
			_, err := ag.Run(ctx, s, schema.UserMessage("保存"))
			ie, ok := compose_v2.IsInterrupt(err)
			if !ok || ie.Query.Reason != agent_v2.ApprovalInterruptReason || ie.Query.ToolCallID != "first" || len(executed) != 0 {
				t.Fatalf("首次审批异常，执行 %v，错误 %v", executed, err)
			}
			resume := func(id, choice string) error {
				_, err := ag.Resume(ctx, s.RunID, agent_v2.WithResumeSession(s),
					agent_v2.WithResumeUserInputs(map[string]*schema.Message{id: schema.UserMessage(choice)}))
				return err
			}
			err = resume(ie.Query.InterruptID, tc.choice)
			if tc.toolWide {
				if err != nil || !slices.Equal(executed, []string{"first", "same", "different"}) {
					t.Fatalf("工具级批准应覆盖新资源，执行 %v，错误 %v", executed, err)
				}
				return
			}
			ie, ok = compose_v2.IsInterrupt(err)
			want := []string{"first", "same"}
			if !ok || ie.Query.Reason != agent_v2.ApprovalInterruptReason || ie.Query.ToolCallID != "different" || !slices.Equal(executed, want) {
				t.Fatalf("换资源应先审批，执行 %v，错误 %v", executed, err)
			}
			if err := resume(ie.Query.InterruptID, agent_v2.ApprovalOptionDeny); err != nil || !slices.Equal(executed, want) {
				t.Fatalf("拒绝后只应有前两次执行，执行 %v，错误 %v", executed, err)
			}
		})
	}
}
