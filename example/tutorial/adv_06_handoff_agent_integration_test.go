//go:build integration

package tutorial_test

import (
	"testing"

	"crew-go/model"
	"crew-go/schema"
)

func TestAdv_06_HandoffAgent(t *testing.T) {
	provider := requireAPIKey(t)
	ha := newHospitalTriage(func(string) model.ChatModel { return newLLM(provider) })
	events, err := ha.Run(ctx300s(t), nil,
		schema.UserMessage("我突然感到左胸剧烈疼痛，已经持续 10 分钟，伴有左臂麻木"))
	if err != nil {
		t.Fatalf("HandoffAgent 运行失败: %v", err)
	}

	final := mustFinalMessageV2(t, events)
	t.Logf("分诊最终响应: %s", final.Content)
	if err := checkTriage(events); err != nil {
		t.Fatal(err)
	}
}
