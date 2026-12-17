package tutorial_test

import (
	"errors"
	"testing"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/model"
	"crew-go/schema"
)

func handoffCall(target string) *schema.Message {
	return tutorialCall("tc_"+target, agent_v2.HandoffTransferToolName, `{"agent_name":"`+target+`"}`)
}

func TestAdv_06_HandoffAgent_Mock(t *testing.T) {
	for _, retry := range []bool{false, true} {
		frontReplies := []*schema.Message{handoffCall("triage")}
		if retry {
			// 模拟真实模型跳过分诊，收到拒绝后改选合法目标。
			frontReplies = append([]*schema.Message{handoffCall("emergency")}, frontReplies...)
		}
		front := toolScenario(frontReplies...)
		nurse := toolScenario(handoffCall("emergency"))
		emergency := toolScenario(schema.AssistantMessage("急诊科已接收"))
		unused := toolScenario(schema.AssistantMessage("其他科室已接收"))
		ha := newHospitalTriage(func(name string) model.ChatModel {
			switch name {
			case "reception":
				return front
			case "triage":
				return nurse
			case "emergency":
				return emergency
			default:
				return unused
			}
		})
		events, err := ha.Run(ctx60sMock(t), nil, schema.UserMessage("胸痛 + 左臂麻木"))
		if err != nil {
			t.Fatal(err)
		}
		if err := checkTriage(events); err != nil {
			t.Fatal(err)
		}
		if front.calls != len(frontReplies) || nurse.calls != 1 || emergency.calls != 1 || unused.calls != 0 {
			t.Fatalf("转交次数错误，前台 %d，分诊 %d，急诊 %d，其他 %d", front.calls, nurse.calls, emergency.calls, unused.calls)
		}
		if retry {
			assertToolInput(t, front.lastSeen, "tc_emergency", "triage")
		}
	}
}

func TestTriageRejectsRepeatedBypass(t *testing.T) {
	front := &stubModel{reply: func(_, _ string, _ []*schema.Message) *schema.Message { return handoffCall("emergency") }}
	unused := toolScenario(schema.AssistantMessage("急诊科已接收"))
	ha := newHospitalTriage(func(name string) model.ChatModel {
		if name == "reception" {
			return front
		}
		return unused
	})
	_, err := ha.Run(ctx60sMock(t), nil, schema.UserMessage("胸痛 + 左臂麻木"))
	var limit *compose_v2.MaxIterationsError
	if !errors.As(err, &limit) || limit.Iterations != 3 || front.calls != 3 || unused.calls != 0 {
		t.Fatalf("持续越级时前台调用 %d 次，其他成员调用 %d 次，错误 %v", front.calls, unused.calls, err)
	}
	if front.lastChoice == nil || *front.lastChoice != schema.ToolChoiceNone {
		t.Fatal("收尾轮未明确禁用转交工具")
	}
}
