package agent_v2_test

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/schema"
	"crew-go/tool"
)

func TestMiddlewareAnswerAfterToolQuestion(t *testing.T) {
	for _, cumulative := range []bool{true, false} {
		t.Run(fmt.Sprintf("cumulative=%v", cumulative), func(t *testing.T) {
			var runs atomic.Int64
			tk := tool.NewToolkit()
			tk.Register(tool.NewFuncTool("issue", "issue", map[string]any{"type": "object"}, func(ctx context.Context, _ map[string]any) (*tool.Result, error) {
				if compose_v2.NextSubCallIndex(ctx, "same") != 0 || !compose_v2.InToolCall(ctx) || compose_v2.GetCurrentToolCallID(ctx) != "issue-call" {
					return nil, fmt.Errorf("lost tool identity")
				}
				ans, err := compose_v2.Ask(ctx, &compose_v2.AskQuery{Question: "工单名称"})
				if err != nil {
					return nil, err
				}
				return tool.Success(fmt.Sprintf("issue-%s-%d", ans.Content, runs.Add(1))), nil
			}))
			var seen []*schema.Message
			m := newStubModelCapturing([]*schema.Message{schema.AssistantToolCallMessage([]schema.ToolCall{evSegCall("issue-call", "issue")}), schema.AssistantMessage("done")}, &seen)
			checkMiddle := func(next agent_v2.ToolEndpoint) agent_v2.ToolEndpoint {
				return func(ctx context.Context, name string, args map[string]any) (*tool.Result, error) {
					if !compose_v2.InToolCall(ctx) || compose_v2.GetCurrentToolCallID(ctx) != "issue-call" || compose_v2.NextSubCallIndex(ctx, "same") != 0 {
						return nil, fmt.Errorf("middleware lost identity or position")
					}
					r, err := next(ctx, name, args)
					if compose_v2.NextSubCallIndex(ctx, "same") != 1 {
						return nil, fmt.Errorf("body moved middleware position")
					}
					return r, err
				}
			}
			ag := agent_v2.NewBasicAgent(agent_v2.WithName("test_endpoint"), agent_v2.WithModel(m), agent_v2.WithToolkit(tk), agent_v2.WithMaxRounds(5), agent_v2.WithToolMiddleware(checkMiddle, confirmAfterNext))
			parent, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			ctx := compose_v2.WithCheckpointerCtx(parent, compose_v2.NewInMemoryCheckpointer())
			sess := agent_v2.NewRunSession()
			_, err := ag.Run(ctx, sess, schema.UserMessage("run"))
			first, ok := compose_v2.IsInterrupt(err)
			if !ok || len(first.AllQueries()) != 1 || runs.Load() != 0 {
				t.Fatalf("unexpected first %v", err)
			}
			t.Logf("first=%s %s", first.Query.Question, first.Query.InterruptID)
			answers := map[string]*schema.Message{first.Query.InterruptID: schema.UserMessage("alpha")}
			_, err = ag.Resume(ctx, sess.RunID, agent_v2.WithResumeSession(sess), agent_v2.WithResumeUserInputs(answers))
			second, ok := compose_v2.IsInterrupt(err)
			if !ok || len(second.AllQueries()) != 1 || runs.Load() != 1 || first.Query.InterruptID == second.Query.InterruptID {
				t.Fatalf("unexpected second %v %d", err, runs.Load())
			}
			t.Logf("second=%s %s", second.Query.Question, second.Query.InterruptID)
			if !cumulative {
				answers = map[string]*schema.Message{}
			}
			answers[second.Query.InterruptID] = schema.UserMessage("否")
			_, err = ag.Resume(ctx, sess.RunID, agent_v2.WithResumeSession(sess), agent_v2.WithResumeUserInputs(answers))
			if ie, ok := compose_v2.IsInterrupt(err); ok {
				t.Fatalf("re-asked=%s %s", ie.Query.Question, ie.Query.InterruptID)
			}
			if err != nil {
				t.Fatal(err)
			}
			actual := lastResultFor(t, seen, "issue-call").Content
			t.Logf("runs=%d, model=%s", runs.Load(), actual)
			if runs.Load() != 1 || actual != "issue-alpha-1/否" {
				t.Errorf("wrong answer")
			}
		})
	}
}
