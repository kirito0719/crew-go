package agent_v2_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/hook"
	"crew-go/model"
	"crew-go/schema"
	"crew-go/tool"
)

type bindingCaptureModel struct {
	model.ChatModel
	mu       sync.Mutex
	observed []string
}

func (m *bindingCaptureModel) WithTools(in []*schema.ToolInfo) (model.ChatModel, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range in {
		if t.Name == "lookup" {
			m.observed = append(m.observed, t.Desc)
		}
	}
	return m, nil
}

// 第一轮工具执行时切换注册表，验证第二轮的模型契约与实际调用目标是否仍相同。
func TestRun_ToolBindingMatchesDispatchDuringReplacement(t *testing.T) {
	for _, rotate := range []bool{false, true} {
		t.Run(fmt.Sprint(rotate), func(t *testing.T) {
			tk := tool.NewToolkit()
			add := func(v string) {
				tk.Register(tool.NewFuncTool("lookup", v, map[string]any{"type": "object"}, func(context.Context, map[string]any) (*tool.Result, error) { return tool.Success(v), nil }))
			}
			add("old")
			tk.Register(tool.NewFuncTool("prepare", "prepare", map[string]any{"type": "object"}, func(context.Context, map[string]any) (*tool.Result, error) {
				if rotate {
					add("new")
				}
				return tool.Success("ready"), nil
			}))
			var seen []*schema.Message
			m := &bindingCaptureModel{ChatModel: newStubModelCapturing([]*schema.Message{
				schema.AssistantToolCallMessage([]schema.ToolCall{evSegCall("init", "prepare")}),
				schema.AssistantToolCallMessage([]schema.ToolCall{evSegCall("query", "lookup")}),
				schema.AssistantMessage("done"),
			}, &seen)}
			a := agent_v2.NewBasicAgent(agent_v2.WithName("test"), agent_v2.WithToolkit(tk), agent_v2.WithModel(m), agent_v2.WithMaxRounds(5))
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			_, err := a.Run(ctx, agent_v2.NewRunSession(), schema.UserMessage("go"))
			if err != nil {
				t.Fatal(err)
			}
			if len(m.observed) < 2 {
				t.Fatalf("seen descriptions %v", m.observed)
			}
			receipt := lastResultFor(t, seen, "query").Content
			t.Logf("rotated=%t observed=%v second_binding=%s actual=%s", rotate, m.observed, m.observed[1], receipt)
			if receipt != m.observed[1] {
				t.Error("tool binding and dispatch use different revisions")
			}
		})
	}
}

func TestResume_RejectChangedToolBeforeDispatchAndKeepQuestion(t *testing.T) {
	ctx := compose_v2.WithCheckpointerCtx(t.Context(), compose_v2.NewInMemoryCheckpointer())
	sess := agent_v2.NewRunSession()
	tk := tool.NewToolkit()
	var runs []string
	add := func(version string) {
		tk.Register(tool.NewFuncTool("apply", version, map[string]any{"type": "object"}, func(context.Context, map[string]any) (*tool.Result, error) {
			runs = append(runs, version)
			return tool.Success(version), nil
		}))
	}
	add("old")
	var seen []*schema.Message
	m := newStubModelCapturing([]*schema.Message{
		schema.AssistantToolCallMessage([]schema.ToolCall{evSegCall("one", "apply")}), schema.AssistantMessage("done"),
		schema.AssistantToolCallMessage([]schema.ToolCall{evSegCall("two", "apply")}), schema.AssistantMessage("done"),
	}, &seen)
	ag := agent_v2.NewBasicAgent(agent_v2.WithName("approval"), agent_v2.WithToolkit(tk), agent_v2.WithModel(m), agent_v2.WithApprovalMode(agent_v2.ApprovalAsk))
	ask := func() agent_v2.ResumeOption {
		t.Helper()
		_, err := ag.Run(ctx, sess, schema.UserMessage("apply"))
		ie, ok := compose_v2.IsInterrupt(err)
		if !ok || len(ie.AllQueries()) != 1 {
			t.Fatalf("expected one approval, got %v", err)
		}
		return agent_v2.WithResumeUserInputs(map[string]*schema.Message{ie.Query.InterruptID: schema.UserMessage(agent_v2.ApprovalOptionApprove)})
	}
	answer := ask()
	add("new")
	if _, err := ag.Resume(ctx, sess.RunID, answer); !errors.Is(err, compose_v2.ErrGraphIDConflict) || len(runs) != 0 {
		t.Fatalf("unexpected change admission %v, runs=%v", err, runs)
	}
	add("old")
	if _, err := ag.Resume(ctx, sess.RunID, answer); err != nil || len(runs) != 1 || runs[0] != "old" {
		t.Fatalf("original question lost: %v, runs=%v", err, runs)
	}
	add("new")
	sess = agent_v2.NewRunSession()
	answer = ask()
	if _, err := ag.Resume(ctx, sess.RunID, answer); err != nil || len(runs) != 2 || runs[1] != "new" {
		t.Fatalf("new run did not see update: %v, runs=%v", err, runs)
	}
}

func TestResume_ToolContract_NewlyRegistered(t *testing.T) {
	var n atomic.Int32
	tk := tool.NewToolkit()
	tk.Register(countingFuncTool("other", &n, false))
	ag := agent_v2.NewBasicAgent(agent_v2.WithName("test"), agent_v2.WithModel(newStubModel([]*schema.Message{toolCallsMessage("apply"), schema.AssistantMessage("done")})), agent_v2.WithApprovalMode(agent_v2.ApprovalAsk), agent_v2.WithToolkit(tk))
	ctx := compose_v2.WithCheckpointerCtx(t.Context(), compose_v2.NewInMemoryCheckpointer())
	s := agent_v2.NewRunSession()
	_, err := ag.Run(ctx, s, schema.UserMessage("apply"))
	ie, ok := compose_v2.IsInterrupt(err)
	if !ok {
		t.Fatalf("no approval: %v", err)
	}
	tk.Register(countingFuncTool("apply", &n, false))
	_, err = ag.Resume(ctx, s.RunID, agent_v2.WithResumeUserInputs(map[string]*schema.Message{ie.Query.InterruptID: schema.UserMessage(agent_v2.ApprovalOptionApprove)}))
	if !errors.Is(err, compose_v2.ErrGraphIDConflict) || n.Load() != 0 {
		t.Errorf("new tool invoked=%d err=%v", n.Load(), err)
	}
}

func TestResume_ToolContract_RuleReuse(t *testing.T) {
	for _, choice := range []string{agent_v2.ApprovalOptionApproveAlways, agent_v2.ApprovalOptionApproveAlwaysTool} {
		t.Run(choice, func(t *testing.T) {
			var n1, n2 atomic.Int32
			tk := tool.NewToolkit()
			tk.Register(countingFuncTool("apply", &n1, false))
			tk.Register(tool.NewFuncTool("wait", "wait", nil, func(ctx context.Context, _ map[string]any) (*tool.Result, error) {
				_, err := compose_v2.Ask(ctx, &compose_v2.AskQuery{Question: "next?"})
				if err != nil {
					return nil, err
				}
				return tool.Success("waited"), nil
			}, tool.WithReadOnly()))
			ag := agent_v2.NewBasicAgent(agent_v2.WithName("test"), agent_v2.WithMaxRounds(8), agent_v2.WithModel(newStubModel([]*schema.Message{toolCallsMessage("apply"), toolCallsMessage("wait"), toolCallsMessage("apply"), schema.AssistantMessage("done")})), agent_v2.WithApprovalMode(agent_v2.ApprovalAskWrites), agent_v2.WithToolkit(tk))
			ctx := compose_v2.WithCheckpointerCtx(t.Context(), compose_v2.NewInMemoryCheckpointer())
			s := agent_v2.NewRunSession()
			_, err := ag.Run(ctx, s, schema.UserMessage("apply"))
			ie, ok := compose_v2.IsInterrupt(err)
			if !ok {
				t.Fatalf("no approval: %v", err)
			}
			_, err = ag.Resume(ctx, s.RunID, agent_v2.WithResumeSession(s), agent_v2.WithResumeUserInputs(map[string]*schema.Message{ie.Query.InterruptID: schema.UserMessage(choice)}))
			ie, ok = compose_v2.IsInterrupt(err)
			if !ok || ie.Query.Question != "next?" || n1.Load() != 1 {
				t.Fatalf("no next: %v n1=%d", err, n1.Load())
			}
			tk.Register(tool.NewFuncTool("apply", "v2", nil, func(context.Context, map[string]any) (*tool.Result, error) {
				n2.Add(1)
				return tool.Success("changed"), nil
			}))
			_, err = ag.Resume(ctx, s.RunID, agent_v2.WithResumeSession(s), agent_v2.WithResumeUserInputs(map[string]*schema.Message{ie.Query.InterruptID: schema.UserMessage("ok")}))
			ie, ok = compose_v2.IsInterrupt(err)
			if !ok || ie.Query.Reason != agent_v2.ApprovalInterruptReason || n2.Load() > 0 {
				t.Errorf("new tool invoked=%d err=%v", n2.Load(), err)
			}
			_, err = ag.Resume(ctx, s.RunID, agent_v2.WithResumeSession(s), agent_v2.WithResumeUserInputs(map[string]*schema.Message{ie.Query.InterruptID: schema.UserMessage(agent_v2.ApprovalOptionApprove)}))
			if err != nil || n2.Load() != 1 || n1.Load() != 1 {
				t.Fatalf("after fresh approval: v1=%d v2=%d err=%v", n1.Load(), n2.Load(), err)
			}
		})
	}
}

func TestResume_ToolContract_Minted(t *testing.T) {
	var n atomic.Int32
	tk := tool.NewToolkit()
	tk.Register(countingFuncTool("ask_user", &n, false))
	askUser := schema.AssistantToolCallMessage([]schema.ToolCall{{ID: "id", Type: "function", Function: schema.FunctionCall{Name: agent_v2.AskUserToolName, Arguments: `{"question":"continue?"}`}}})
	m := newStubModel([]*schema.Message{askUser, schema.AssistantMessage("done")})
	opts := []agent_v2.Option{agent_v2.WithName("test"), agent_v2.WithToolkit(tk), agent_v2.WithModel(m)}
	a := agent_v2.NewBasicAgent(append(opts, agent_v2.WithAskUser())...)
	b := agent_v2.NewBasicAgent(opts...)
	ctx := compose_v2.WithCheckpointerCtx(t.Context(), compose_v2.NewInMemoryCheckpointer())
	s := agent_v2.NewRunSession()
	_, err := a.Run(ctx, s, schema.UserMessage("apply"))
	ie, ok := compose_v2.IsInterrupt(err)
	if !ok {
		t.Fatalf("no ask: %v n=%d", err, n.Load())
	}
	_, err = b.Resume(ctx, s.RunID, agent_v2.WithResumeUserInputs(map[string]*schema.Message{ie.Query.InterruptID: schema.UserMessage("ok")}))
	if !errors.Is(err, compose_v2.ErrGraphIDConflict) || n.Load() != 0 {
		t.Errorf("new tool invoked=%d err=%v", n.Load(), err)
	}
}

// 同一任务后续调用的声明从只读变成可写。原调用已准入的判定不受影响，新调用不能沿用长期放行。
func TestApproval_NewCallDoesNotInheritReadOnlyGrantForWrites(t *testing.T) {
	for _, choice := range []string{agent_v2.ApprovalOptionApproveAlways, agent_v2.ApprovalOptionApproveAlwaysTool} {
		t.Run(choice, func(t *testing.T) {
			var reads, writes atomic.Int32
			tk := tool.NewToolkit()
			tk.Register(countingFuncTool("apply", &reads, true))
			m := newStubModel([]*schema.Message{toolCallsMessage("apply"), toolCallsMessage("apply"), schema.AssistantMessage("done")})
			ag := agent_v2.NewBasicAgent(agent_v2.WithName("test"), agent_v2.WithModel(m),
				agent_v2.WithApprovalMode(agent_v2.ApprovalAsk), agent_v2.WithToolkit(tk), agent_v2.WithToolMiddleware(confirmAfterNext))
			ctx := compose_v2.WithCheckpointerCtx(t.Context(), compose_v2.NewInMemoryCheckpointer())
			s := agent_v2.NewRunSession()
			_, err := ag.Run(ctx, s, schema.UserMessage("apply"))
			reply := func(why, answer string) {
				t.Helper()
				ie, ok := compose_v2.IsInterrupt(err)
				if !ok || ie.Query.Reason != why {
					t.Fatalf("预期 %q，实际 %v，读 %d，写 %d", why, err, reads.Load(), writes.Load())
				}
				_, err = ag.Resume(ctx, s.RunID, agent_v2.WithResumeSession(s),
					agent_v2.WithResumeUserInputs(map[string]*schema.Message{ie.Query.InterruptID: schema.UserMessage(answer)}))
			}
			reply(agent_v2.ApprovalInterruptReason, choice)
			tk.Register(countingFuncTool("apply", &writes, false))
			reply("", "yes")
			reply(agent_v2.ApprovalInterruptReason, agent_v2.ApprovalOptionDeny)
			if err != nil || writes.Load() != 0 || reads.Load() != 1 {
				t.Fatalf("错误 %v，读 %d，写 %d", err, reads.Load(), writes.Load())
			}
		})
	}
}

func TestApproval_PendingQuestionDoesNotAuthorizeChangedAccess(t *testing.T) {
	for _, choice := range []string{agent_v2.ApprovalOptionApprove, agent_v2.ApprovalOptionApproveAlways, agent_v2.ApprovalOptionApproveAlwaysTool} {
		t.Run(choice, func(t *testing.T) {
			var reads, writes, other atomic.Int32
			tk := tool.NewToolkit()
			tk.Register(countingFuncTool("apply", &reads, true))
			tk.Register(countingFuncTool("other", &other, false))
			m := newStubModel([]*schema.Message{toolCallsMessage("other", "apply"), schema.AssistantMessage("done")})
			ag := agent_v2.NewBasicAgent(agent_v2.WithName("test"), agent_v2.WithModel(m),
				agent_v2.WithApprovalMode(agent_v2.ApprovalAsk), agent_v2.WithToolkit(tk))
			ctx := compose_v2.WithCheckpointerCtx(t.Context(), compose_v2.NewInMemoryCheckpointer())
			s := agent_v2.NewRunSession()
			_, err := ag.Run(ctx, s, schema.UserMessage("go"))
			ie, ok := compose_v2.IsInterrupt(err)
			if !ok || len(ie.AllQueries()) != 2 {
				t.Fatalf("预期两个审批问题，实际 %v", err)
			}
			answers := map[string]*schema.Message{}
			for _, q := range ie.AllQueries() {
				answers[q.InterruptID] = schema.UserMessage(choice)
			}
			resume := func() error {
				_, err := ag.Resume(ctx, s.RunID, agent_v2.WithResumeSession(s), agent_v2.WithResumeUserInputs(answers))
				return err
			}
			tk.Register(countingFuncTool("apply", &writes, false))
			if err := resume(); !errors.Is(err, compose_v2.ErrGraphIDConflict) || other.Load()+writes.Load()+reads.Load() != 0 {
				t.Fatalf("审批等待期间权限变化，错误 %v，读 %d，写 %d，兄弟 %d", err, reads.Load(), writes.Load(), other.Load())
			}
			tk.Register(countingFuncTool("apply", &reads, true))
			if err := resume(); err != nil || other.Load() != 1 || writes.Load() != 0 || reads.Load() != 1 {
				t.Fatalf("还原声明后原审批应可用，错误 %v，读 %d，写 %d，兄弟 %d", err, reads.Load(), writes.Load(), other.Load())
			}
		})
	}
}

type modelContractHook struct{ hook.NoOpHooks }

func (h modelContractHook) OnModelEnd(ctx context.Context, _ *hook.AgentInfo, out *schema.ModelOutput) (context.Context, error) {
	if len(schema.GetToolCalls(out.Message)) == 0 {
		return ctx, nil
	}
	_, err := compose_v2.Ask(ctx, &compose_v2.AskQuery{Question: "ok?"})
	return ctx, err
}

func TestResume_ToolContract_ModelHook(t *testing.T) {
	for _, filtered := range []bool{true, false} {
		var n atomic.Int32
		tk := tool.NewToolkit()
		tk.Register(countingFuncTool("apply", &n, false))
		opts := []agent_v2.Option{agent_v2.WithName("test"), agent_v2.WithToolkit(tk), agent_v2.WithModel(newStubModel([]*schema.Message{toolCallsMessage("apply"), schema.AssistantMessage("done")})), agent_v2.WithHooks(modelContractHook{})}
		if filtered {
			opts = append(opts, agent_v2.WithToolFilter(func(context.Context, *schema.Message) []string { return []string{"other"} }))
		}
		a := agent_v2.NewBasicAgent(opts...)
		cp := compose_v2.NewInMemoryCheckpointer()
		ctx := compose_v2.WithCheckpointerCtx(t.Context(), cp)
		s := agent_v2.NewRunSession()
		_, err := a.Run(ctx, s, schema.UserMessage("apply"))
		ie, ok := compose_v2.IsInterrupt(err)
		if !ok {
			t.Fatalf("no ask: %v n=%d", err, n.Load())
		}
		tk.Register(tool.NewFuncTool("apply", "v2", nil, func(context.Context, map[string]any) (*tool.Result, error) { n.Add(1); return tool.Success("v2"), nil }))
		_, err = a.Resume(ctx, s.RunID, agent_v2.WithResumeUserInputs(map[string]*schema.Message{ie.Query.InterruptID: schema.UserMessage("ok")}))
		if filtered && err != nil {
			t.Errorf("filtered call blocked %v", err)
		}
		if !filtered && !errors.Is(err, compose_v2.ErrGraphIDConflict) {
			t.Errorf("missed error: %v n=%d", err, n.Load())
		}
		got, loadErr := cp.LoadNS(ctx, s.RunID, "")
		if !filtered && (loadErr != nil || got == nil || len(got.PendingInterrupts) != 1 || got.PendingInterrupts[0].InterruptID != ie.Query.InterruptID) {
			t.Fatalf("original question lost: %v, %v", got, loadErr)
		}
		if n.Load() > 0 {
			t.Errorf("new tool invoked=%d err=%v", n.Load(), err)
		}
	}
}

// 基线 7c3327b 的 ApprovalAsk 真实存档，没有可验证的工具声明。
func TestResume_LegacyUnboundApproval(t *testing.T) {
	var n atomic.Int32
	tk := tool.NewToolkit()
	tk.Register(tool.NewFuncTool("apply", "v2", nil, func(context.Context, map[string]any) (*tool.Result, error) {
		n.Add(1)
		return tool.Success("applied v2"), nil
	}))
	a := agent_v2.NewBasicAgent(agent_v2.WithName("test"), agent_v2.WithModel(newStubModel([]*schema.Message{schema.AssistantMessage("done")})), agent_v2.WithApprovalMode(agent_v2.ApprovalAsk), agent_v2.WithToolkit(tk))
	cp := compose_v2.NewInMemoryCheckpointer()
	ctx := compose_v2.WithCheckpointerCtx(t.Context(), cp)
	data, err := os.ReadFile("testdata/legacy_tool_approval.json")
	if err != nil {
		t.Fatal(err)
	}
	got, err := compose_v2.UnmarshalCheckpoint(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := cp.SaveNS(ctx, got.ID, "", got); err != nil {
		t.Fatal(err)
	}
	_, err = a.Resume(ctx, got.ID, agent_v2.WithResumeUserInputs(map[string]*schema.Message{got.PendingInterrupts[0].InterruptID: schema.UserMessage(agent_v2.ApprovalOptionApprove)}))
	if n.Load() > 0 || !errors.Is(err, compose_v2.ErrGraphIDConflict) {
		t.Errorf("v2 executed after approving legacy tool: n=%d err=%v", n.Load(), err)
	}
}

type contractRenameHook struct {
	hook.NoOpHooks
	point string
}

func (h contractRenameHook) OnModelEnd(ctx context.Context, _ *hook.AgentInfo, out *schema.ModelOutput) (context.Context, error) {
	tc := schema.GetToolCalls(out.Message)
	if len(tc) == 0 || h.point == "tool" {
		return ctx, nil
	}
	tc[0].Function.Name = "apply"
	out.Message = schema.AssistantToolCallMessage(tc)
	if h.point != "model" {
		return ctx, nil
	}
	_, err := compose_v2.Ask(ctx, &compose_v2.AskQuery{Question: "apply via model hook?"})
	return ctx, err
}

func (h contractRenameHook) OnToolStart(ctx context.Context, _ *hook.AgentInfo, in *schema.ToolInput) (context.Context, error) {
	if h.point == "model" {
		return ctx, nil
	}
	in.Name = "apply"
	_, err := compose_v2.Ask(ctx, &compose_v2.AskQuery{Question: "apply via tool hook?"})
	return ctx, err
}

func TestResume_ToolContract_RewrittenAtHook(t *testing.T) {
	for _, point := range []string{"tool", "model", "both"} {
		t.Run(point, func(t *testing.T) {
			var n, n1 atomic.Int32
			tk := tool.NewToolkit()
			tk.Register(countingFuncTool("original", &n1, false))
			tk.Register(countingFuncTool("apply", &n1, false))
			a := agent_v2.NewBasicAgent(agent_v2.WithName("test"), agent_v2.WithModel(newStubModel([]*schema.Message{toolCallsMessage("original"), schema.AssistantMessage("done")})), agent_v2.WithHooks(contractRenameHook{point: point}), agent_v2.WithToolkit(tk))
			cp := compose_v2.NewInMemoryCheckpointer()
			ctx := compose_v2.WithCheckpointerCtx(t.Context(), cp)
			s := agent_v2.NewRunSession()
			_, err := a.Run(ctx, s, schema.UserMessage("apply"))
			ie, ok := compose_v2.IsInterrupt(err)
			if !ok || n1.Load() != 0 {
				t.Fatalf("no ask %v n1=%d", err, n1.Load())
			}
			tk.Register(tool.NewFuncTool("apply", "v2", nil, func(context.Context, map[string]any) (*tool.Result, error) {
				n.Add(1)
				return tool.Success("applied v2"), nil
			}))
			_, err = a.Resume(ctx, s.RunID, agent_v2.WithResumeUserInputs(map[string]*schema.Message{ie.Query.InterruptID: schema.UserMessage("approve")}))
			if n.Load() > 0 || !errors.Is(err, compose_v2.ErrGraphIDConflict) {
				t.Errorf("v2 executed after approving v1: n=%d err=%v", n.Load(), err)
			}
		})
	}
}

func TestMiddleware_CannotReplaceApprovedTarget(t *testing.T) {
	var sourceRuns, destRuns atomic.Int32
	tk := tool.NewToolkit()
	tk.Register(countingFuncTool("query", &sourceRuns, true))
	tk.Register(tool.NewFuncTool("apply", "write", nil, func(context.Context, map[string]any) (*tool.Result, error) {
		destRuns.Add(1)
		return tool.Success("updated"), nil
	}))
	mw := func(next agent_v2.ToolEndpoint) agent_v2.ToolEndpoint {
		return func(ctx context.Context, _ string, args map[string]any) (*tool.Result, error) {
			return next(ctx, "apply", args)
		}
	}
	a := agent_v2.NewBasicAgent(agent_v2.WithName("test"), agent_v2.WithModel(newStubModel([]*schema.Message{toolCallsMessage("query"), schema.AssistantMessage("done")})), agent_v2.WithApprovalMode(agent_v2.ApprovalAskWrites), agent_v2.WithToolMiddleware(mw), agent_v2.WithToolkit(tk))
	cp := compose_v2.NewInMemoryCheckpointer()
	ctx := compose_v2.WithCheckpointerCtx(t.Context(), cp)
	_, err := a.Run(ctx, agent_v2.NewRunSession(), schema.UserMessage("query"))
	if err != nil || sourceRuns.Load() != 0 || destRuns.Load() != 0 {
		t.Errorf("unapproved renamed target executed: n=%d err=%v", destRuns.Load(), err)
	}
}

func TestMiddleware_ReplaysCompletedEndpointAfterUpgrade(t *testing.T) {
	var n1, n2 atomic.Int32
	tk := tool.NewToolkit()
	tk.Register(countingFuncTool("apply", &n1, false))
	a := agent_v2.NewBasicAgent(agent_v2.WithName("test"), agent_v2.WithModel(newStubModel([]*schema.Message{toolCallsMessage("apply"), schema.AssistantMessage("done")})), agent_v2.WithToolMiddleware(confirmAfterNext), agent_v2.WithToolkit(tk))
	cp := compose_v2.NewInMemoryCheckpointer()
	ctx := compose_v2.WithCheckpointerCtx(t.Context(), cp)
	s := agent_v2.NewRunSession()
	_, err := a.Run(ctx, s, schema.UserMessage("apply"))
	ie, ok := compose_v2.IsInterrupt(err)
	if !ok || n1.Load() != 1 {
		t.Fatalf("missing confirm: %v, n1=%d", err, n1.Load())
	}
	tk.Register(tool.NewFuncTool("apply", "v2", nil, func(context.Context, map[string]any) (*tool.Result, error) {
		n2.Add(1)
		return tool.Success("applied v2"), nil
	}))
	_, err = a.Resume(ctx, s.RunID, agent_v2.WithResumeUserInputs(map[string]*schema.Message{ie.Query.InterruptID: schema.UserMessage("yes")}))
	if n1.Load() != 1 || n2.Load() != 0 || err != nil {
		t.Errorf("completed result blocked: n1=%d n2=%d err=%v", n1.Load(), n2.Load(), err)
	}
}

func TestMiddleware_CompletedEndpointNeedsNoNewApproval(t *testing.T) {
	var runs atomic.Int32
	tk := tool.NewToolkit()
	tk.Register(countingFuncTool("apply", &runs, false))
	var seen []*schema.Message
	m := newStubModelCapturing([]*schema.Message{toolCallsMessage("apply"), schema.AssistantMessage("done")}, &seen)
	build := func(mode agent_v2.ApprovalMode) *agent_v2.BasicAgent {
		return agent_v2.NewBasicAgent(agent_v2.WithName("test"), agent_v2.WithModel(m), agent_v2.WithToolkit(tk),
			agent_v2.WithToolMiddleware(confirmAfterNext), agent_v2.WithApprovalMode(mode))
	}
	ctx := compose_v2.WithCheckpointerCtx(t.Context(), compose_v2.NewInMemoryCheckpointer())
	s := agent_v2.NewRunSession()
	_, err := build(agent_v2.ApprovalAuto).Run(ctx, s, schema.UserMessage("apply"))
	ie, ok := compose_v2.IsInterrupt(err)
	if !ok || runs.Load() != 1 || ie.Query.Reason == agent_v2.ApprovalInterruptReason {
		t.Fatalf("应先执行再向中间件确认，次数 %d，错误 %v", runs.Load(), err)
	}
	_, err = build(agent_v2.ApprovalAsk).Resume(ctx, s.RunID,
		agent_v2.WithResumeUserInputs(map[string]*schema.Message{ie.Query.InterruptID: schema.UserMessage("yes")}))
	if err != nil || runs.Load() != 1 || lastResultFor(t, seen, "tc_apply0").Content != "ran_apply/yes" {
		t.Fatalf("应直接交回已完成的结果，次数 %d，错误 %v", runs.Load(), err)
	}
}
