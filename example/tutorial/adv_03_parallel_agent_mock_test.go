package tutorial_test

// adv_03 mock 镜像：验证 ParallelAgent 多 sub-agent fan-out + Merger + 重试配置
// 不依赖真 LLM。原 adv_03_parallel_agent_test.go 走真千问保留 //go:build integration。
//
// 迁移到 agent_v2：
//   - constructor 改链式：NewParallelAgent + AddBranch
//   - ParallelName / WithMerger / WithParallelRetryConfig → 同名 agent_v2 options
//   - compose.Merger / compose.ParallelResult → agent_v2.ParallelMerger / ParallelBranchResult

import (
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/schema"
)

func TestAdv_03_ParallelAgent_Mock(t *testing.T) {
	makeTranslator := func(lang, translation string) agent_v2.Agent {
		stub := &stubModel{
			reply: func(_, _ string, _ []*schema.Message) *schema.Message {
				return schema.AssistantMessage(translation)
			},
		}
		return agent_v2.NewBasicAgent(
			agent_v2.WithName("translate_"+lang),
			agent_v2.WithSystemPrompt("translate to "+lang),
			agent_v2.WithModel(stub),
		)
	}
	toEN := makeTranslator("en", "AI is profoundly transforming software engineering.")
	toJA := makeTranslator("ja", "AIはソフトウェア工学を深く変えつつあります。")
	toDE := makeTranslator("de", "KI verändert die Softwareentwicklung tiefgreifend.")

	pa := agent_v2.NewParallelAgent(
		agent_v2.WithParallelName("multilang_translator"),
		agent_v2.WithParallelMerger(mergeTranslations),
		agent_v2.WithParallelRetryConfig(compose_v2.ExponentialBackoff(2, 200*time.Millisecond, 2*time.Second)),
	).
		AddBranch("translate_en", toEN).
		AddBranch("translate_ja", toJA).
		AddBranch("translate_de", toDE)

	events, err := pa.Run(ctx60sMock(t), nil,
		schema.UserMessage("AI 改变软工"))
	if err != nil {
		t.Fatalf("ParallelAgent 运行失败: %v", err)
	}
	if err := checkTranslations(events); err != nil {
		t.Fatal(err)
	}
	t.Logf("多语言翻译结果:\n%s", schema.MessageText(agent_v2.FinalMessageByAgent(events, "multilang_translator")))
}
