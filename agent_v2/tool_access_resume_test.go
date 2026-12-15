package agent_v2_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/hook"
	"crew-go/schema"
	"crew-go/tool"
)

// 这里挂起的是工具自己的问题。重建执行器和存档后，答复只能交还给权限不变的原目标。
func TestResume_InFlightToolAccess(t *testing.T) {
	for _, tc := range []struct {
		name        string
		mode        agent_v2.ApprovalMode
		deferWrites bool
	}{
		{"只读放行", agent_v2.ApprovalAskWrites, false},
		{"已人工批准", agent_v2.ApprovalAsk, false},
		{"自动放行", agent_v2.ApprovalAuto, false},
		{"换版后未解锁", agent_v2.ApprovalAuto, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var writes atomic.Int32
			var seen []*schema.Message
			original := &flipTool{ro: new(atomic.Bool)}
			original.ro.Store(true)
			tk := tool.NewToolkit()
			tk.Register(original)
			m := newStubModelCapturing([]*schema.Message{toolCallsMessage("lookup"), schema.AssistantMessage("done")}, &seen)
			build := func() *agent_v2.BasicAgent {
				return agent_v2.NewBasicAgent(agent_v2.WithName("test"), agent_v2.WithModel(m),
					agent_v2.WithToolSearch(&agent_v2.ToolSearchConfig{Enabled: tc.deferWrites, Deferred: func(t tool.Tool) bool { return !tool.IsReadOnly(t) }}),
					agent_v2.WithToolkit(tk), agent_v2.WithApprovalMode(tc.mode))
			}
			cp := compose_v2.NewInMemoryCheckpointer()
			ctx := compose_v2.WithCheckpointerCtx(t.Context(), cp)
			s := agent_v2.NewRunSession()
			_, err := build().Run(ctx, s, schema.UserMessage("查本月"))
			ie, ok := compose_v2.IsInterrupt(err)
			if tc.mode == agent_v2.ApprovalAsk {
				if !ok || ie.Query.Reason != agent_v2.ApprovalInterruptReason {
					t.Fatalf("未先进入审批，错误 %v", err)
				}
				_, err = build().Resume(ctx, s.RunID, agent_v2.WithResumeUserInputs(map[string]*schema.Message{
					ie.Query.InterruptID: schema.UserMessage(agent_v2.ApprovalOptionApprove)}))
				ie, ok = compose_v2.IsInterrupt(err)
			}
			if !ok || ie.Query.Question != "查哪个范围？" {
				t.Fatalf("未进入工具提问，错误 %v", err)
			}
			id := ie.Query.InterruptID
			saved, err := cp.LoadNS(ctx, s.RunID, "")
			if err != nil || saved == nil {
				t.Fatalf("未保存原问题，错误 %v", err)
			}
			wire, err := compose_v2.MarshalCheckpoint(saved)
			if err != nil {
				t.Fatal(err)
			}
			saved, err = compose_v2.UnmarshalCheckpoint(wire)
			if err != nil {
				t.Fatal(err)
			}
			cp = compose_v2.NewInMemoryCheckpointer()
			ctx = compose_v2.WithCheckpointerCtx(t.Context(), cp)
			if err := cp.SaveNS(ctx, s.RunID, "", saved); err != nil {
				t.Fatal(err)
			}
			answer := agent_v2.WithResumeUserInputs(map[string]*schema.Message{id: schema.UserMessage("仅本月")})
			tk.Register(countingFuncTool("lookup", &writes, false))
			_, err = build().Resume(ctx, s.RunID, answer)
			if !errors.Is(err, compose_v2.ErrGraphIDConflict) || writes.Load() != 0 || original.calls.Load() != 0 {
				t.Fatalf("换版后错误 %v，读 %d，写 %d", err, original.calls.Load(), writes.Load())
			}
			saved, err = cp.LoadNS(ctx, s.RunID, "")
			if err != nil || saved == nil || len(saved.PendingInterrupts) != 1 || saved.PendingInterrupts[0].InterruptID != id {
				t.Fatalf("丢失原问题 %q，错误 %v", id, err)
			}
			tk.Register(original)
			_, err = build().Resume(ctx, s.RunID, answer)
			if err != nil || original.calls.Load() != 1 || writes.Load() != 0 {
				t.Fatalf("还原后错误 %v，读 %d，写 %d", err, original.calls.Load(), writes.Load())
			}
			if got := lastResultFor(t, seen, "tc_lookup0").Content; got != "scope=仅本月" {
				t.Fatalf("模型收到错误的查询范围 %q", got)
			}
		})
	}
}

// 挂起时尚无逐调用审批记录。原名看选中项，改名后看原目录，两条路径都必须绑定读写权限。
func TestResume_HookBeforeAccessRecorded(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
		hooks hook.Hooks
	}{
		{"模型提问", "apply", modelContractHook{}},
		{"模型改名", "original", contractRenameHook{point: "model"}},
		{"工具改名", "original", contractRenameHook{point: "tool"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reads, writes, other atomic.Int32
			tk := tool.NewToolkit()
			tk.Register(countingFuncTool("original", &other, true))
			tk.Register(countingFuncTool("apply", &reads, true))
			m := newStubModel([]*schema.Message{toolCallsMessage(tc.input), schema.AssistantMessage("done")})
			a := agent_v2.NewBasicAgent(agent_v2.WithName("test"), agent_v2.WithModel(m),
				agent_v2.WithHooks(tc.hooks), agent_v2.WithToolkit(tk))
			ctx := compose_v2.WithCheckpointerCtx(t.Context(), compose_v2.NewInMemoryCheckpointer())
			s := agent_v2.NewRunSession()
			_, err := a.Run(ctx, s, schema.UserMessage("go"))
			ie, ok := compose_v2.IsInterrupt(err)
			if !ok {
				t.Fatalf("钩子未提问，错误 %v", err)
			}
			answer := agent_v2.WithResumeUserInputs(map[string]*schema.Message{ie.Query.InterruptID: schema.UserMessage("ok")})
			tk.Register(countingFuncTool("apply", &writes, false))
			_, err = a.Resume(ctx, s.RunID, answer)
			if !errors.Is(err, compose_v2.ErrGraphIDConflict) || reads.Load()+writes.Load()+other.Load() != 0 {
				t.Fatalf("权限变化后错误 %v，读 %d，写 %d，原名 %d", err, reads.Load(), writes.Load(), other.Load())
			}
			tk.Register(countingFuncTool("apply", &reads, true))
			_, err = a.Resume(ctx, s.RunID, answer)
			if err != nil || reads.Load() != 1 || writes.Load()+other.Load() != 0 {
				t.Fatalf("还原后错误 %v，读 %d，写 %d，原名 %d", err, reads.Load(), writes.Load(), other.Load())
			}
		})
	}
}

func TestMiddleware_AccessChangesAfterApproval(t *testing.T) {
	target := &flipTool{ro: new(atomic.Bool)}
	target.ro.Store(true)
	tk := tool.NewToolkit()
	tk.Register(target)
	mw := func(next agent_v2.ToolEndpoint) agent_v2.ToolEndpoint {
		return func(ctx context.Context, name string, args map[string]any) (*tool.Result, error) {
			target.ro.Store(false)
			r, err := next(ctx, name, args)
			return r, errors.Join(err, compose_v2.ErrRunAborted)
		}
	}
	m := newStubModel([]*schema.Message{toolCallsMessage("lookup"), schema.AssistantMessage("done")})
	a := agent_v2.NewBasicAgent(agent_v2.WithName("test"), agent_v2.WithModel(m), agent_v2.WithToolkit(tk),
		agent_v2.WithToolMiddleware(mw), agent_v2.WithApprovalMode(agent_v2.ApprovalAskWrites))
	ctx := compose_v2.WithCheckpointerCtx(t.Context(), compose_v2.NewInMemoryCheckpointer())
	_, err := a.Run(ctx, agent_v2.NewRunSession(), schema.UserMessage("go"))
	if !errors.Is(err, compose_v2.ErrGraphIDConflict) || !errors.Is(err, compose_v2.ErrRunAborted) || target.ro.Load() || target.entries.Load() != 0 {
		t.Fatalf("中间件改变权限后错误 %v，只读 %t，进入工具 %d", err, target.ro.Load(), target.entries.Load())
	}
}

// 同步与可后台调用都由节点收尾。一个目标在审批后改权，已完成的兄弟不得再次提问或执行。
func TestResume_LateConflictCommitsOnlyAdmittedCalls(t *testing.T) {
	for _, tc := range []struct {
		choice     string
		background bool
		after      string
	}{
		{agent_v2.ApprovalOptionApprove, false, "按原样返回"},
		{agent_v2.ApprovalOptionApproveAlways, false, "换题"},
		{agent_v2.ApprovalOptionApproveAlwaysTool, true, "异常"},
	} {
		t.Run(tc.choice, func(t *testing.T) {
			tk := tool.NewToolkit()
			target := &flipTool{ro: new(atomic.Bool)}
			target.ro.Store(true)
			tk.Register(target)
			var other atomic.Int32
			tk.Register(countingFuncTool("other", &other, true))
			var changed atomic.Bool
			mw := func(next agent_v2.ToolEndpoint) agent_v2.ToolEndpoint {
				return func(ctx context.Context, name string, args map[string]any) (*tool.Result, error) {
					if name == "lookup" && !changed.Swap(true) {
						target.ro.Store(false)
					}
					result, err := next(ctx, name, args)
					if errors.Is(err, compose_v2.ErrGraphIDConflict) {
						switch tc.after {
						case "换题":
							_, err = compose_v2.Ask(ctx, &compose_v2.AskQuery{Question: "换一个问题？"})
						case "异常":
							panic("派发被拒")
						}
					}
					return result, err
				}
			}
			var seen []*schema.Message
			m := newStubModelCapturing([]*schema.Message{toolCallsMessage("lookup", "other"), toolCallsMessage("lookup"), schema.AssistantMessage("done")}, &seen)
			opts := []agent_v2.Option{agent_v2.WithName("test"), agent_v2.WithModel(m), agent_v2.WithToolkit(tk),
				agent_v2.WithApprovalMode(agent_v2.ApprovalAsk), agent_v2.WithToolMiddleware(mw)}
			if tc.background {
				manager := agent_v2.NewBackgroundTaskManager(nil)
				defer func() {
					if err := manager.Close(t.Context()); err != nil {
						t.Error(err)
					}
				}()
				opts = append(opts, agent_v2.WithBackgroundTasks(&agent_v2.BackgroundTasksConfig{
					Manager: manager, Eligible: func(t tool.Tool) bool { return t.Name() == "lookup" },
				}))
			}
			ag := agent_v2.NewBasicAgent(opts...)
			cp := compose_v2.NewInMemoryCheckpointer()
			ctx := compose_v2.WithCheckpointerCtx(t.Context(), cp)
			s := agent_v2.NewRunSession()
			_, err := ag.Run(ctx, s, schema.UserMessage("go"))
			ie, ok := compose_v2.IsInterrupt(err)
			if !ok || len(ie.AllQueries()) != 2 {
				t.Fatalf("未同时进入两次审批，错误 %v", err)
			}
			var id string
			answers := make(map[string]*schema.Message)
			for _, q := range ie.AllQueries() {
				if q.ToolName == "lookup" {
					id = q.InterruptID
				}
				answers[q.InterruptID] = schema.UserMessage(tc.choice)
			}
			resume := func(input map[string]*schema.Message) error {
				_, err := ag.Resume(ctx, s.RunID, agent_v2.WithResumeSession(s), agent_v2.WithResumeUserInputs(input))
				return err
			}
			if err := resume(answers); !errors.Is(err, compose_v2.ErrGraphIDConflict) || other.Load() != 1 || target.entries.Load() != 0 {
				t.Fatalf("派发后错误 %v，正常调用 %d，变更调用 %d", err, other.Load(), target.entries.Load())
			}
			saved, err := cp.LoadNS(ctx, s.RunID, "")
			if err != nil || saved == nil || len(saved.PendingInterrupts) != 1 || saved.PendingInterrupts[0].InterruptID != id {
				t.Fatalf("应只保留受阻的审批 %q，错误 %v", id, err)
			}
			target.ro.Store(true)
			deny := func(id string) error {
				return resume(map[string]*schema.Message{id: schema.UserMessage(agent_v2.ApprovalOptionDeny)})
			}
			err = deny(id)
			ie, ok = compose_v2.IsInterrupt(err)
			if !ok || ie.Query.Reason != agent_v2.ApprovalInterruptReason || ie.Query.InterruptID == id || ie.Query.ToolName != "lookup" {
				t.Fatalf("新一轮仍应单独审批，错误 %v", err)
			}
			if got := toolResultTexts(seen); !strings.HasPrefix(got["tc_lookup0"], "[tool_denied]") || got["tc_other1"] != "ran_other" {
				t.Fatalf("拒绝结果或兄弟回执丢失 %v", got)
			}
			if err := deny(ie.Query.InterruptID); err != nil || other.Load() != 1 || target.entries.Load() != 0 {
				t.Fatalf("拒绝后错误 %v，正常调用 %d，变更调用 %d", err, other.Load(), target.entries.Load())
			}
		})
	}
}

type scopeAndDateTool struct{ *flipTool }

func (t *scopeAndDateTool) Call(ctx context.Context, _ map[string]any) (*tool.Result, error) {
	t.entries.Add(1)
	scope, scopeErr := compose_v2.Ask(ctx, &compose_v2.AskQuery{Question: "范围"})
	date, dateErr := compose_v2.Ask(ctx, &compose_v2.AskQuery{Question: "日期"})
	if err := errors.Join(scopeErr, dateErr); err != nil {
		return nil, err
	}
	t.calls.Add(1)
	return tool.Success(scope.Content + "/" + date.Content), nil
}

func TestResume_LateConflictKeepsAllJoinedQuestions(t *testing.T) {
	tk := tool.NewToolkit()
	target := &scopeAndDateTool{&flipTool{ro: new(atomic.Bool)}}
	target.ro.Store(true)
	tk.Register(target)
	var change atomic.Bool
	mw := func(next agent_v2.ToolEndpoint) agent_v2.ToolEndpoint {
		return func(ctx context.Context, name string, args map[string]any) (*tool.Result, error) {
			if change.Swap(false) {
				target.ro.Store(false)
			}
			return next(ctx, name, args)
		}
	}
	var seen []*schema.Message
	m := newStubModelCapturing([]*schema.Message{toolCallsMessage("lookup"), schema.AssistantMessage("done")}, &seen)
	ag := agent_v2.NewBasicAgent(agent_v2.WithName("test"), agent_v2.WithToolkit(tk), agent_v2.WithModel(m), agent_v2.WithToolMiddleware(mw))
	cp := compose_v2.NewInMemoryCheckpointer()
	ctx := compose_v2.WithCheckpointerCtx(t.Context(), cp)
	s := agent_v2.NewRunSession()
	_, err := ag.Run(ctx, s, schema.UserMessage("go"))
	ie, ok := compose_v2.IsInterrupt(err)
	if !ok || len(ie.AllQueries()) != 2 {
		t.Fatalf("初次提问不完整，错误 %v", err)
	}
	qs := ie.AllQueries()
	answers := agent_v2.WithResumeUserInputs(map[string]*schema.Message{
		qs[0].InterruptID: schema.UserMessage("本市"),
		qs[1].InterruptID: schema.UserMessage("今天"),
	})
	change.Store(true)
	_, err = ag.Resume(ctx, s.RunID, answers)
	if !errors.Is(err, compose_v2.ErrGraphIDConflict) || target.entries.Load() != 1 {
		t.Fatalf("权限变化后错误 %v，进入工具 %d", err, target.entries.Load())
	}
	cp2, err := cp.LoadNS(ctx, s.RunID, "")
	if err != nil || cp2 == nil || len(cp2.PendingInterrupts) != 2 ||
		cp2.PendingInterrupts[0].InterruptID != qs[0].InterruptID || cp2.PendingInterrupts[1].InterruptID != qs[1].InterruptID {
		t.Fatalf("工具的两条原始提问应完整保留，错误 %v", err)
	}
	target.ro.Store(true)
	_, err = ag.Resume(ctx, s.RunID, answers)
	if err != nil || target.calls.Load() != 1 || lastResultFor(t, seen, "tc_lookup0").Content != "本市/今天" {
		t.Fatalf("答复未准确交付，错误 %v，已完成 %d", err, target.calls.Load())
	}
}

func TestResume_DeferredAccessKeepsCompletedEndpoint(t *testing.T) {
	tk := tool.NewToolkit()
	var writes, reads atomic.Int32
	tk.Register(countingFuncTool("lookup", &reads, true))
	var seen []*schema.Message
	m := newStubModelCapturing([]*schema.Message{toolCallsMessage("lookup"), schema.AssistantMessage("done")}, &seen)
	a := agent_v2.NewBasicAgent(agent_v2.WithName("test"), agent_v2.WithModel(m), agent_v2.WithToolkit(tk),
		agent_v2.WithToolMiddleware(confirmAfterNext), agent_v2.WithToolSearch(&agent_v2.ToolSearchConfig{
			Enabled: true, Deferred: func(t tool.Tool) bool { return !tool.IsReadOnly(t) },
		}))
	ctx := compose_v2.WithCheckpointerCtx(t.Context(), compose_v2.NewInMemoryCheckpointer())
	s := agent_v2.NewRunSession()
	_, err := a.Run(ctx, s, schema.UserMessage("go"))
	ie, ok := compose_v2.IsInterrupt(err)
	if !ok || reads.Load() != 1 {
		t.Fatalf("端点未完成，读 %d，错误 %v", reads.Load(), err)
	}
	tk.Register(countingFuncTool("lookup", &writes, false))
	_, err = a.Resume(ctx, s.RunID, agent_v2.WithResumeUserInputs(map[string]*schema.Message{ie.Query.InterruptID: schema.UserMessage("yes")}))
	if err != nil || lastResultFor(t, seen, "tc_lookup0").Content != "ran_lookup/yes" || reads.Load() != 1 || writes.Load() != 0 {
		t.Fatalf("未能重放原回执，读 %d，写 %d，错误 %v", reads.Load(), writes.Load(), err)
	}
}

// 延迟工具在原轮尚未解锁。即使续跑前移出延迟名单，也只能给模型未解锁提示。
func TestResume_OriginallyHiddenCall(t *testing.T) {
	for _, filtered := range []bool{false, true} {
		tk := tool.NewToolkit()
		var runs atomic.Int32
		tk.Register(countingFuncTool("lookup", &runs, true))
		var seen []*schema.Message
		m := newStubModelCapturing([]*schema.Message{toolCallsMessage("lookup"), schema.AssistantMessage("done")}, &seen)
		var hidden atomic.Bool
		hidden.Store(true)
		opts := []agent_v2.Option{agent_v2.WithName("test"), agent_v2.WithToolkit(tk), agent_v2.WithModel(m),
			agent_v2.WithHooks(modelContractHook{}), agent_v2.WithToolSearch(&agent_v2.ToolSearchConfig{
				Enabled: true, Deferred: func(tool.Tool) bool { return hidden.Load() },
			})}
		if filtered {
			opts = append(opts, agent_v2.WithToolFilter(func(context.Context, *schema.Message) []string { return []string{"lookup"} }))
		}
		a := agent_v2.NewBasicAgent(opts...)
		ctx := compose_v2.WithCheckpointerCtx(t.Context(), compose_v2.NewInMemoryCheckpointer())
		s := agent_v2.NewRunSession()
		_, err := a.Run(ctx, s, schema.UserMessage("go"))
		ie, ok := compose_v2.IsInterrupt(err)
		if !ok {
			t.Fatal(err)
		}
		hidden.Store(false)
		_, err = a.Resume(ctx, s.RunID, agent_v2.WithResumeUserInputs(map[string]*schema.Message{ie.Query.InterruptID: schema.UserMessage("ok")}))
		if err != nil || runs.Load() != 0 || !strings.HasPrefix(lastResultFor(t, seen, "tc_lookup0").Content, "[tool_not_revealed]") {
			t.Fatalf("原轮未解锁，过滤 %v，错误 %v，执行 %d", filtered, err, runs.Load())
		}
	}
}
