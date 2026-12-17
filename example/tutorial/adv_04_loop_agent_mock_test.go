package tutorial_test

// adv_04 mock 镜像：LoopAgent 迭代 + ExitCondition 解析 QUALITY 分
//
// 迁移到 agent_v2：
//   - constructor 改链式：NewLoopAgent + WithBody
//   - LoopName/WithMaxIterations → WithLoopName/WithLoopMaxIterations
//   - WithExitCondition 签名改：(sess, round, msg) → (ctx, lastOut, round)
//   - sess KV API 不变 (SetValue/GetValue)

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"crew-go/agent_v2"
	"crew-go/schema"
)

func TestAdv_04_LoopAgent_Mock(t *testing.T) {
	round := int32(0)
	stub := &stubModel{
		reply: func(_, _ string, _ []*schema.Message) *schema.Message {
			n := atomic.AddInt32(&round, 1)
			score := 2 + 2*int(n) // 4, 6, 8
			return schema.AssistantMessage(fmt.Sprintf("```go\nfunc sum(nums []int) int { var s int; for _, n := range nums { s += n }; return s }\n```\nQUALITY:%d", score))
		},
	}
	optimizer := agent_v2.NewBasicAgent(
		agent_v2.WithName("code_optimizer"),
		agent_v2.WithSystemPrompt("代码优化"),
		agent_v2.WithModel(stub),
		agent_v2.WithMaxRounds(3),
	)
	const qualityKey = "last_quality"
	var roundLog []string

	sess := agent_v2.NewRunSession()
	la := agent_v2.NewLoopAgent(
		agent_v2.WithLoopName("code_quality_loop"),
		agent_v2.WithLoopMaxIterations(5),
		agent_v2.WithLoopExitCondition(func(_ context.Context, output *schema.Message, r int) (bool, error) {
			score, err := qualityScore(output)
			if err != nil {
				return false, err
			}
			sess.SetValue(qualityKey, score)
			roundLog = append(roundLog, fmt.Sprintf("第 %d 轮: %d", r, score))
			return score >= 7 || r >= 3, nil
		}),
	).WithBody(optimizer)

	events, err := la.Run(ctx60sMock(t), sess, schema.UserMessage("优化代码"))
	if err != nil {
		t.Fatalf("Run 失败: %v", err)
	}
	out := agent_v2.FinalMessageByAgent(events, "code_quality_loop")
	finalScore, _ := sess.GetValue(qualityKey)
	score, err := qualityScore(out)
	if err != nil || score != 8 || finalScore != 8 || len(roundLog) != 3 || stub.calls != 3 {
		t.Fatalf("迭代 %v，调用 %d 次，末轮分 %d，会话分 %v，错误 %v", roundLog, stub.calls, score, finalScore, err)
	}
}
