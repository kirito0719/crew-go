package tutorial_test

import (
	"context"
	"fmt"
	"strings"

	"crew-go/hook"
	"crew-go/schema"
)

// 每个串行成员在本次示例中有自己的记录。内部决策的终答不一定出现在父会话里，
// 直接采集模型钩子的输入和答复，不能从编排最终消息反推哪一步执行过。
type modelTurns struct {
	hook.NoOpHooks
	inputs  []string
	outputs []string
}

func (h *modelTurns) OnModelStart(ctx context.Context, info *hook.AgentInfo, input *schema.ModelInput) (context.Context, error) {
	if input != nil {
		for i := len(input.Messages) - 1; i >= 0; i-- {
			msg := input.Messages[i]
			if msg != nil && msg.Role == schema.RoleUser {
				h.inputs = append(h.inputs, schema.MessageText(msg))
				return ctx, nil
			}
		}
	}
	return ctx, fmt.Errorf("missing user input for %s", info.Name)
}

func (h *modelTurns) OnModelEnd(ctx context.Context, info *hook.AgentInfo, out *schema.ModelOutput) (context.Context, error) {
	if out == nil || out.Message == nil || out.Message.Role != schema.RoleAssistant {
		return ctx, fmt.Errorf("missing assistant response from %s", info.Name)
	}
	h.outputs = append(h.outputs, schema.MessageText(out.Message))
	return ctx, nil
}

func (h *modelTurns) oneInput(name string, parts ...string) error {
	if len(h.inputs) != 1 || len(h.outputs) != 1 {
		return fmt.Errorf("expected one model turn for %s, got %d inputs and %d outputs", name, len(h.inputs), len(h.outputs))
	}
	for _, part := range parts {
		if strings.TrimSpace(part) == "" || !strings.Contains(h.inputs[0], part) {
			return fmt.Errorf("missing %s input fragment %.100q", name, part)
		}
	}
	return nil
}
