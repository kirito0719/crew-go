//go:build integration

package tutorial_test

import (
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/schema"
)

// ──────────────────────────────────────────────────────────────────
// 3. ParallelAgent（进阶）— 多语言翻译 + 自定义 Merger
// ──────────────────────────────────────────────────────────────────

func TestAdv_03_ParallelAgent(t *testing.T) {
	provider := requireAPIKey(t)

	toEN := newBasicAgentV2(provider, "translate_en", "你是专业翻译。将用户输入的中文翻译为流畅的英文，只输出译文，不加任何解释。")
	toJA := newBasicAgentV2(provider, "translate_ja", "你是专业翻译。将用户输入的中文翻译为流畅的日文，只输出译文，不加任何解释。")
	toDE := newBasicAgentV2(provider, "translate_de", "你是专业翻译。将用户输入的中文翻译为流畅的德文，只输出译文，不加任何解释。")

	pa := agent_v2.NewParallelAgent(
		agent_v2.WithParallelName("multilang_translator"),
		agent_v2.WithParallelMerger(mergeTranslations),
		agent_v2.WithParallelRetryConfig(compose_v2.ExponentialBackoff(2, 200*time.Millisecond, 2*time.Second)),
	).
		AddBranch("translate_en", toEN).
		AddBranch("translate_ja", toJA).
		AddBranch("translate_de", toDE)

	events, err := pa.Run(ctx300s(t), nil,
		schema.UserMessage("人工智能正在深刻地改变软件工程的工作方式，自动化工具将替代大量重复性编码工作。"))
	if err != nil {
		t.Fatalf("ParallelAgent 运行失败: %v", err)
	}
	if err := checkTranslations(events); err != nil {
		t.Fatal(err)
	}
	t.Logf("多语言翻译结果:\n%s", schema.MessageText(agent_v2.FinalMessageByAgent(events, "multilang_translator")))
}
