package agent_v2_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/schema"
	"crew-go/tool"
)

func TestApprovalResume_LargeIntegerArguments(t *testing.T) {
	for _, id := range []string{"9007199254740992", "9007199254740993"} {
		t.Run(id, func(t *testing.T) {
			tk := tool.NewToolkit()
			var received []string
			tk.Register(tool.NewFuncTool("apply", "apply", map[string]any{"type": "object", "properties": map[string]any{"order": map[string]any{"type": "integer"}}}, func(ctx context.Context, args map[string]any) (*tool.Result, error) {
				b, err := json.Marshal(args)
				if err != nil {
					return nil, err
				}
				received = append(received, string(b))
				return tool.Success(string(b)), nil
			}))
			var seen []*schema.Message
			raw := `{"order":` + id + `}`
			m := newStubModelCapturing([]*schema.Message{schema.AssistantToolCallMessage([]schema.ToolCall{{ID: "act", Type: "function", Function: schema.FunctionCall{Name: "apply", Arguments: raw}}}), schema.AssistantMessage("done")}, &seen)
			ag := agent_v2.NewBasicAgent(agent_v2.WithName("approve"), agent_v2.WithModel(m), agent_v2.WithToolkit(tk), agent_v2.WithApprovalMode(agent_v2.ApprovalAsk), agent_v2.WithMaxRounds(5))
			parent, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			ctx := compose_v2.WithCheckpointerCtx(parent, compose_v2.NewInMemoryCheckpointer())
			sess := agent_v2.NewRunSession()
			_, err := ag.Run(ctx, sess, schema.UserMessage("apply"))
			first, ok := compose_v2.IsInterrupt(err)
			if !ok || len(first.AllQueries()) != 1 || len(received) != 0 {
				t.Fatalf("unexpected initial run %v", err)
			}
			q := first.AllQueries()[0]
			if !strings.Contains(q.Question, raw) {
				t.Fatalf("unexpected question %s", q.Question)
			}
			_, err = ag.Resume(ctx, sess.RunID, agent_v2.WithResumeSession(sess), agent_v2.WithResumeUserInputs(map[string]*schema.Message{q.InterruptID: schema.UserMessage(agent_v2.ApprovalOptionApprove)}))
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("shown=%s received=%v model receipt=%s", q.Question, received, lastResultFor(t, seen, "act").Content)
			if len(received) != 1 || received[0] != raw {
				t.Errorf("argument changed")
			}
		})
	}
}

func TestToolkit_IsolatesBoundSchema(t *testing.T) {
	tk := tool.NewToolkit()
	tk.Register(tool.NewFuncTool("act", "act", map[string]any{"type": "object", "required": []string{"order"}}, func(ctx context.Context, args map[string]any) (*tool.Result, error) { return tool.Success("ok"), nil }))
	info := tk.ToolInfos()[0]
	info.Params["required"].([]string)[0] = "other"
	if got := tk.Get("act").InputSchema()["required"].([]string)[0]; got != "order" {
		t.Errorf("schema changed to %v", got)
	}
}
