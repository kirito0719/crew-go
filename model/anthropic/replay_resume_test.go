package anthropic_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/model"
	"crew-go/model/anthropic"
	"crew-go/schema"
	"crew-go/tool"
)

func TestBasicAgent_ClaudeCompactionReplayAfterToolApproval(t *testing.T) {
	const (
		original = "先查订单状态"
		summary  = "需查询订单 123 的当前状态"
		callID   = "toolu_lookup"
		input    = `{"region":"east","order":"123"}`
		result   = "订单已经发货"
	)
	srv, rec := newServer(t, func(w http.ResponseWriter, _ *http.Request, n int) {
		if n == 1 {
			events := sseFor([]any{
				map[string]any{"type": "compaction", "content": "", "encrypted_content": ""},
				map[string]any{"type": "thinking", "thinking": "", "signature": "sig-before-tool"},
				map[string]any{"type": "tool_use", "name": "lookup", "id": callID, "input": json.RawMessage(input)},
				map[string]any{"type": "thinking", "thinking": "", "signature": "sig-after-tool"},
			}, "tool_use")
			events = slices.Insert(events, 2, evDelta(0, map[string]any{
				"type": "compaction_delta", "content": summary, "encrypted_content": "sealed-summary",
			}))
			replySSE(w, events...)
			return
		}
		replySSE(w, sseFor([]any{map[string]any{"type": "text", "text": "查询完成"}}, "end_turn")...)
	})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	toolArgs := make(chan map[string]any, 2)
	newAgent := func() *agent_v2.BasicAgent {
		kit := tool.NewToolkit()
		kit.Register(tool.NewFuncTool("lookup", "查询订单", map[string]any{"type": "object"},
			func(_ context.Context, args map[string]any) (*tool.Result, error) {
				select {
				case toolArgs <- args:
					return tool.Success(result), nil
				default:
					return nil, errors.New("lookup called too many times")
				}
			}))
		return agent_v2.NewBasicAgent(agent_v2.WithName("claude-replay-approval"),
			agent_v2.WithSystemPrompt("仅从工具结果报告订单状态"), agent_v2.WithToolkit(kit),
			agent_v2.WithApprovalMode(agent_v2.ApprovalAsk),
			agent_v2.WithModel(newClient(srv, anthropic.WithCompaction(anthropic.Compaction{}),
				anthropic.WithPrefixMismatch(anthropic.PrefixMismatchError))))
	}
	cp := compose_v2.NewInMemoryCheckpointer()
	session := agent_v2.NewRunSession()
	_, err := newAgent().Run(compose_v2.WithCheckpointerCtx(ctx, cp), session, schema.UserMessage(original))
	interrupt, blocked := compose_v2.IsInterrupt(err)
	if !blocked || len(interrupt.AllQueries()) != 1 || len(toolArgs) != 0 || rec.count() != 1 {
		t.Fatalf("应先挂起审批，请求数=%d，工具已执行=%d，错误=%v", rec.count(), len(toolArgs), err)
	}
	saved, err := cp.LoadNS(ctx, session.RunID, "")
	if err != nil {
		t.Fatal(err)
	}
	wire, err := compose_v2.MarshalCheckpoint(saved)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := compose_v2.UnmarshalCheckpoint(wire)
	if err != nil {
		t.Fatal(err)
	}
	fresh := compose_v2.NewInMemoryCheckpointer()
	if err := fresh.SaveNS(ctx, session.RunID, "", restored); err != nil {
		t.Fatal(err)
	}
	finished, err := newAgent().Resume(compose_v2.WithCheckpointerCtx(ctx, fresh), session.RunID,
		agent_v2.WithResumeUserInputs(map[string]*schema.Message{
			interrupt.AllQueries()[0].InterruptID: schema.UserMessage(agent_v2.ApprovalOptionApprove),
		}),
		agent_v2.WithResumeModelOptions(model.WithExtraBody(map[string]any{
			"metadata": map[string]string{"user_id": "resume-tag"},
		})))
	if answer := agent_v2.FinalMessage(finished); err != nil || answer == nil || answer.Content != "查询完成" ||
		rec.count() != 2 || len(toolArgs) != 1 {
		t.Fatalf("续跑应执行一次工具并拿到答复，请求数=%d，工具已执行=%d，答复=%+v，错误=%v",
			rec.count(), len(toolArgs), answer, err)
	}
	if args := <-toolArgs; args["region"] != "east" || args["order"] != "123" {
		t.Fatalf("工具收到的参数 = %v", args)
	}
	initial, resumed := rec.at(t, 0), rec.at(t, 1)
	startFields, resumeFields := initial.jsonFields(t), resumed.jsonFields(t)
	for _, key := range []string{"system", "tools", "thinking", "cache_control", "context_management"} {
		if want, got := startFields[key], resumeFields[key]; len(want) == 0 || !bytes.Equal(want, got) {
			t.Errorf("续跑额外发送 metadata 时应保留 %s 的原始 JSON\n首轮 %s\n续跑 %s", key, want, got)
		}
	}
	if str(initial.body, "messages", 0, "content", 0, "text") != original ||
		str(resumed.body, "metadata", "user_id") != "resume-tag" {
		t.Fatal("应先收到用户输入，并在续跑请求携带 metadata")
	}
	messages := resumed.body["messages"]
	if len(asSlice(messages)) != 2 || str(messages, 0, "content", 0, "content") != summary ||
		str(messages, 0, "content", 0, "encrypted_content") != "sealed-summary" ||
		str(messages, 0, "content", 1, "signature") != "sig-before-tool" ||
		str(messages, 0, "content", 2, "id") != callID ||
		str(messages, 0, "content", 3, "signature") != "sig-after-tool" ||
		str(messages, 1, "content", 0, "tool_use_id") != callID ||
		str(messages, 1, "content", 0, "content", 0, "text") != result {
		t.Fatalf("应从原始摘要开始回放签名块并配对工具结果，实际 %s", resumeFields["messages"])
	}
	if !bytes.Contains(resumeFields["messages"], []byte(`"input":`+input)) {
		t.Errorf("签名前的工具参数应按原始键序回放，实际 %s", resumeFields["messages"])
	}
}
