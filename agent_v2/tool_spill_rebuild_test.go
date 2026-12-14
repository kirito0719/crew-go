package agent_v2_test

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/model"
	"crew-go/schema"
	"crew-go/store"
	"crew-go/tool"
)

// 同步存档时先写入 64 份互不相同的原文，挂起后重建执行器。
// 恢复后只使用模型看到的引用逐项读回，不直接查 Store。
func TestToolResultSpill_RebuildAndReadAll(t *testing.T) {
	const count = 64
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	ctx = compose_v2.WithOwner(ctx, "tenant-A")
	ctx = compose_v2.WithThreadIDCtx(ctx, "long")
	ctx = compose_v2.WithDurabilityCtx(ctx, compose_v2.DurabilitySync)
	ctx = compose_v2.WithCheckpointerCtx(ctx, compose_v2.NewInMemoryCheckpointer())
	st := store.NewInMemoryStore()
	var calls atomic.Int32
	body := func(i int) string { return fmt.Sprintf("%08d", i) + strings.Repeat("x", 2040) }
	build := func(m model.ChatModel) *agent_v2.BasicAgent {
		tk := tool.NewToolkit()
		tk.Register(tool.NewFuncTool("lookup", "lookup", nil, func(context.Context, map[string]any) (*tool.Result, error) {
			return tool.Success(body(int(calls.Add(1)))), nil
		}))
		return agent_v2.NewBasicAgent(agent_v2.WithName("long"), agent_v2.WithToolkit(tk), agent_v2.WithModel(m),
			agent_v2.WithAskUser(), agent_v2.WithMaxRounds(count+4), agent_v2.WithMaxConcurrentTools(4),
			agent_v2.WithToolResultSpill(&agent_v2.ToolResultSpillConfig{Store: st, Threshold: 1024, PreviewBytes: 192}))
	}
	var replies, seen []*schema.Message
	for i := 1; i <= count; i++ {
		tc := evSegCall(fmt.Sprint("q", i), "lookup")
		tc.Function.Arguments = fmt.Sprintf(`{"index":%d}`, i)
		replies = append(replies, schema.AssistantToolCallMessage([]schema.ToolCall{tc}))
	}
	ask := evSegCall("check", agent_v2.AskUserToolName)
	ask.Function.Arguments = `{"question":"读取原文？"}`
	replies = append(replies, schema.AssistantToolCallMessage([]schema.ToolCall{ask}))
	sess := agent_v2.NewRunSession()
	_, err := build(newStubModelCapturing(replies, &seen)).Run(ctx, sess, schema.UserMessage("取证"))
	ie, ok := compose_v2.IsInterrupt(err)
	if !ok || len(ie.AllQueries()) != 1 || calls.Load() != count {
		t.Fatalf("before resume: calls=%d err=%v", calls.Load(), err)
	}
	var reads []schema.ToolCall
	for i := 1; i <= count; i++ {
		m := lastResultFor(t, seen, fmt.Sprint("q", i))
		matches := spillIDRe.FindStringSubmatch(m.Content)
		if len(matches) != 2 || strings.Contains(m.Content, body(i)) {
			t.Fatalf("invalid preview %d", i)
		}
		tc := evSegCall(fmt.Sprint("read", i), agent_v2.ReadToolOutputToolName)
		tc.Function.Arguments = fmt.Sprintf(`{"id":%q,"offset":1.0,"limit":2e0}`, matches[1])
		reads = append(reads, tc)
	}
	var restored []*schema.Message
	agent := build(newStubModelCapturing([]*schema.Message{schema.AssistantToolCallMessage(reads), schema.AssistantMessage("done")}, &restored))
	_, err = agent.Resume(ctx, sess.RunID, agent_v2.WithResumeUserInputs(map[string]*schema.Message{ie.Query.InterruptID: schema.UserMessage("yes")}))
	if err != nil || calls.Load() != count {
		t.Fatalf("after resume: calls=%d err=%v", calls.Load(), err)
	}
	for i := 1; i <= count; i++ {
		result := lastResultFor(t, restored, fmt.Sprint("read", i)).Content
		original := body(i)
		want := "1| " + original[:2000] + "\n2| " + original[2000:] + "\n"
		if !strings.Contains(result, want) {
			t.Fatalf("incorrect body %d, got %d bytes: %.150s", i, len(result), result)
		}
	}
}
