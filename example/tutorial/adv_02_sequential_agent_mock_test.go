package tutorial_test

import (
	"strings"
	"testing"

	"crew-go/schema"
)

func TestAdv_02_SequentialAgent_Mock(t *testing.T) {
	const first = "[边界] 空切片需提前返回"
	const second = "[性能] 单次遍历，时间复杂度 O(n)"
	const report = "# 代码审查报告\n" + first + "\n" + second
	for _, answer := range []string{report, strings.ReplaceAll(report, "\n", "\r\n"), "# 代码审查报告", report + "\n" + second} {
		a := toolScenario(schema.AssistantMessage(first))
		b := toolScenario(schema.AssistantMessage(second))
		w := toolScenario(schema.AssistantMessage(answer))
		err := runCodeReview(ctx60sMock(t), a, b, w)
		valid := strings.ReplaceAll(answer, "\r\n", "\n") == report
		if valid && err != nil {
			t.Fatal(err)
		}
		if !valid && (err == nil || !strings.Contains(err.Error(), "incomplete review report")) {
			t.Fatalf("不完整报告的判定 %v", err)
		}
		if len(w.lastSeen) == 0 || !strings.Contains(schema.MessageText(w.lastSeen[len(w.lastSeen)-1]), "【首阶段分析】\n"+first) {
			t.Fatal("撰写模型未收到首阶段原文")
		}
	}
}
