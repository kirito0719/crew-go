package tutorial_test

import (
	"strings"
	"testing"

	"crew-go/schema"
)

func TestAdv_10_Hooks_Mock(t *testing.T) {
	llm := toolScenario(
		tutorialCall("ping1", "ping", `{"host":"192.168.1.1"}`),
		schema.AssistantMessage("网关延迟 1ms，无丢包。"),
	)
	if err := runDiagnostics(ctx60sMock(t), t, llm); err != nil {
		t.Fatal(err)
	}
	if llm.calls != 2 {
		t.Fatalf("期望一次工具调用后直接答复，模型调用 %d 次", llm.calls)
	}
	assertToolInput(t, llm.lastSeen, "ping1", "延迟: 1ms，丢包率: 0%")
}

func TestDiagnosticsRejectsIncorrectPing(t *testing.T) {
	ping := tutorialCall("target", "ping", `{"host":"192.168.1.1"}`)
	other := tutorialCall("other", "ping", `{"host":"8.8.8.8"}`)
	dns := tutorialCall("dns", "dns_lookup", `{"domain":"example.com"}`)
	for _, calls := range [][]*schema.Message{nil, {other}, {other, ping}, {dns, ping}, {ping, tutorialCall("again", "ping", `{"host":"192.168.1.1"}`)}} {
		llm := toolScenario(append(calls, schema.AssistantMessage("网关正常"))...)
		if err := runDiagnostics(ctx60sMock(t), t, llm); err == nil || !strings.Contains(err.Error(), "expected one target ping first") {
			t.Fatalf("网关探测缺失、顺序错误或重复时未按预期拒绝，得到 %v", err)
		}
	}
}
