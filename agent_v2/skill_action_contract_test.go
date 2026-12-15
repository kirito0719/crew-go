package agent_v2_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/hook"
	"crew-go/schema"
	"crew-go/skill"
	"crew-go/tool"
)

func calcAction(id, name string) schema.ToolCall {
	return recallCall(id, agent_v2.RunSkillActionToolName, `{"skill":"calc","action":"`+name+`","args":{}}`)
}

// 只更换一个待审批 action 的输入声明。同批另一个 action 不得抢先执行，原问题须可用原答案继续。
func TestResume_SkillActionBindsSelectedDeclaration(t *testing.T) {
	parent, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cp := compose_v2.NewInMemoryCheckpointer()
	ctx := compose_v2.WithCheckpointerCtx(parent, cp)
	session := agent_v2.NewRunSession()
	var old, changed, sibling atomic.Int32
	var seen []*schema.Message
	m := newStubModelCapturing([]*schema.Message{
		schema.AssistantToolCallMessage([]schema.ToolCall{calcAction("one", "read"), calcAction("two", "post")}),
		schema.AssistantMessage("done"),
	}, &seen)
	build := func(version, unrelated string, calls *atomic.Int32) *agent_v2.BasicAgent {
		register := func(name, title string, n *atomic.Int32) skill.SkillBoxOption {
			return skill.WithSkillActionFunc("calc", skill.SkillActionDescriptor{
				Name: name, ArgumentsSchema: map[string]any{"type": "object", "title": title},
			}, func(context.Context, map[string]any) (*skill.SkillExecutionResult, error) {
				n.Add(1)
				return &skill.SkillExecutionResult{Success: true, Output: title}, nil
			})
		}
		box := actionSkillBox(t, false, register("read", "read", &sibling), register("post", version, calls), register("other", unrelated, &changed))
		return agent_v2.NewBasicAgent(agent_v2.WithName("calc"), agent_v2.WithModel(m),
			agent_v2.WithSkills(skill.SkillSource{SkillBox: box}), agent_v2.WithApprovalMode(agent_v2.ApprovalAsk))
	}
	_, err := build("v1", "a", &old).Run(ctx, session, schema.UserMessage("go"))
	ie, ok := compose_v2.IsInterrupt(err)
	if !ok || len(ie.AllQueries()) != 2 {
		t.Fatalf("应先审批两项，实际 %v", err)
	}
	answers := make(map[string]*schema.Message)
	for _, q := range ie.AllQueries() {
		answers[q.InterruptID] = schema.UserMessage(agent_v2.ApprovalOptionApprove)
	}
	answer := agent_v2.WithResumeUserInputs(answers)
	_, err = build("v2", "a", &changed).Resume(ctx, session.RunID, answer)
	if !errors.Is(err, compose_v2.ErrGraphIDConflict) || sibling.Load()+changed.Load()+old.Load() != 0 {
		t.Fatalf("待答换版未拦截，错误 %v，兄弟 %d，新版 %d，原版 %d", err, sibling.Load(), changed.Load(), old.Load())
	}
	saved, err := cp.LoadNS(ctx, session.RunID, "")
	if err != nil || saved == nil || len(saved.PendingInterrupts) != 2 {
		t.Fatalf("两个原问题应保留，实际 %v，%v", saved, err)
	}
	for _, q := range saved.PendingInterrupts {
		if answers[q.InterruptID] == nil {
			t.Fatalf("原问题 ID 被替换，%s", q.InterruptID)
		}
	}
	_, err = build("v1", "b", &old).Resume(ctx, session.RunID, answer)
	if err != nil || sibling.Load() != 1 || old.Load() != 1 || changed.Load() != 0 || lastResultFor(t, seen, "two").Content != "v1" {
		t.Fatalf("仅无关声明变化应允许原版继续，错误 %v，兄弟 %d，新版 %d，原版 %d", err, sibling.Load(), changed.Load(), old.Load())
	}
}

func TestSkillAction_ReceiptMatchesToolEnd(t *testing.T) {
	for _, tc := range []struct {
		name       string
		result     *skill.SkillExecutionResult
		err        error
		code, text string
	}{
		{"missing", nil, nil, tool.ErrCodeInternal, "执行状态未确认"},
		{"failed", &skill.SkillExecutionResult{Error: "rejected", ExitCode: 2, Stderr: "detail"}, nil, "failed", "[failed] rejected (exit 2)\n[stderr] detail"},
		{"declined", &skill.SkillExecutionResult{ErrorCode: "declined", Error: "quota"}, nil, "declined", "[declined] quota"},
		{"contradictory", &skill.SkillExecutionResult{Success: true, Error: "declined"}, nil, "failed", "declined"},
		{"exit", &skill.SkillExecutionResult{Success: true, ExitCode: 3}, nil, "failed", "exit 3"},
		{"local-error", nil, errors.New("not connected"), tool.ErrCodeInternal, "not connected"},
		{"empty-success", &skill.SkillExecutionResult{Success: true}, nil, "", "action succeeded"},
		{"warning", &skill.SkillExecutionResult{Success: true, Output: "ok", Stderr: "notice"}, nil, "", "ok\n[stderr] notice"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			box := actionSkillBox(t, false, skill.WithSkillActionFunc("calc", skill.SkillActionDescriptor{Name: "post"},
				func(context.Context, map[string]any) (*skill.SkillExecutionResult, error) {
					calls++
					return tc.result, tc.err
				}))
			h := &toolEndRecorder{}
			var seen []*schema.Message
			m := newStubModelCapturing([]*schema.Message{
				schema.AssistantToolCallMessage([]schema.ToolCall{calcAction("one", "post")}), schema.AssistantMessage("done"),
			}, &seen)
			a := agent_v2.NewBasicAgent(agent_v2.WithName("calc"), agent_v2.WithModel(m),
				agent_v2.WithSkills(skill.SkillSource{SkillBox: box}), agent_v2.WithHooks(h))
			_, err := a.Run(t.Context(), nil, schema.UserMessage("go"))
			got := h.snapshot()
			if err != nil || calls != 1 || len(got) != 1 {
				t.Fatalf("调用次数 %d，回执 %v，错误 %v", calls, got, err)
			}
			body := lastResultFor(t, seen, "one").Content
			if got[0].Success != (tc.code == "") || got[0].ErrorCode != tc.code || got[0].Output != body || !strings.Contains(body, tc.text) {
				t.Fatalf("钩子与模型应收到同一份回执，钩子 %+v，模型 %q", got[0], body)
			}
		})
	}
}

// action 内部的子 Agent 已作出路由选择，同批另一调用再挂起一次。恢复时只提交成功 action 的信号。
func TestSkillAction_ReplayedFailureDiscardsNestedRoute(t *testing.T) {
	for _, tc := range []struct {
		name     string
		result   *skill.SkillExecutionResult
		wantMath int32
		wantText string
	}{
		{"success", &skill.SkillExecutionResult{Success: true}, 1, "MATH 已处理"},
		{"failed", &skill.SkillExecutionResult{Error: "veto"}, 0, "FALLBACK 已处理"},
		{"missing", nil, 0, "FALLBACK 已处理"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router := agent_v2.NewBasicAgent(agent_v2.WithName("router_llm"), agent_v2.WithModel(sigRouteModel("math")), agent_v2.WithRouteTool())
			var calls, waits atomic.Int32
			box := actionSkillBox(t, false, skill.WithSkillActionFunc("calc", skill.SkillActionDescriptor{Name: "decide"},
				func(ctx context.Context, _ map[string]any) (*skill.SkillExecutionResult, error) {
					calls.Add(1)
					_, err := agent_v2.RunSubAgent(ctx, "decide", router, schema.UserMessage("算一下"), agent_v2.RegrantFromNode(ctx, router)...)
					return tc.result, err
				}))
			tk := tool.NewToolkit()
			tk.Register(tool.NewFuncTool("wait", "wait", nil, func(ctx context.Context, _ map[string]any) (*tool.Result, error) {
				waits.Add(1)
				_, err := compose_v2.Ask(ctx, &compose_v2.AskQuery{Question: "继续吗"})
				return tool.Success("ok"), err
			}))
			m := newStubModel([]*schema.Message{
				schema.AssistantToolCallMessage([]schema.ToolCall{calcAction("act", "decide"), evSegCall("wait", "wait")}),
				schema.AssistantMessage("分类结束"),
			})
			cls := agent_v2.NewBasicAgent(agent_v2.WithName("cls"), agent_v2.WithModel(m), agent_v2.WithToolkit(tk),
				agent_v2.WithSkills(skill.SkillSource{SkillBox: box}))
			rt, math, fallback := effRouting(cls)
			got := effDrive(t, rt, "算一下")
			if got != tc.wantText || math.runs.Load() != tc.wantMath || fallback.runs.Load() != 1-tc.wantMath ||
				calls.Load() != 1 || waits.Load() != 2 {
				t.Fatalf("最终 %q，math %d，fallback %d，action %d，wait %d", got, math.runs.Load(), fallback.runs.Load(), calls.Load(), waits.Load())
			}
		})
	}
}

func TestSkillAction_RejectMalformedArgsBeforeInvocation(t *testing.T) {
	var calls atomic.Int32
	box := actionSkillBox(t, false, skill.WithSkillActionFunc("calc", skill.SkillActionDescriptor{Name: "post"},
		func(context.Context, map[string]any) (*skill.SkillExecutionResult, error) {
			calls.Add(1)
			return &skill.SkillExecutionResult{Success: true}, nil
		}))
	var seen []*schema.Message
	m := newStubModelCapturing([]*schema.Message{
		schema.AssistantToolCallMessage([]schema.ToolCall{
			recallCall("bad", agent_v2.RunSkillActionToolName, `{"skill":"calc","action":"post","args":["bad"]}`),
			recallCall("null", agent_v2.RunSkillActionToolName, `{"skill":"calc","action":"post","args":null}`),
			recallCall("omitted", agent_v2.RunSkillActionToolName, `{"skill":"calc","action":"post"}`),
		}),
		schema.AssistantMessage("done"),
	}, &seen)
	a := agent_v2.NewBasicAgent(agent_v2.WithName("calc"), agent_v2.WithModel(m), agent_v2.WithSkills(skill.SkillSource{SkillBox: box}))
	if _, err := a.Run(t.Context(), nil, schema.UserMessage("go")); err != nil || calls.Load() != 1 {
		t.Fatalf("仅省略参数的调用应执行，次数 %d，错误 %v", calls.Load(), err)
	}
	for _, id := range []string{"bad", "null"} {
		if got := lastResultFor(t, seen, id).Content; !strings.HasPrefix(got, "["+tool.ErrCodeInvalidArguments+"]") {
			t.Errorf("无效参数回执 %q", got)
		}
	}
	if got := lastResultFor(t, seen, "omitted").Content; got != "(action succeeded, no output)" {
		t.Errorf("省略参数回执 %q", got)
	}
}

// 自定义 SkillBox 在本次构图之后、真正派发之前发布了新版。
type switchingActionBox struct {
	skill.SkillBox
	changed atomic.Bool
	calls   atomic.Int32
}

func (b *switchingActionBox) ListSkillActions(string) []skill.SkillActionDescriptor {
	desc := "v1"
	if b.changed.Load() {
		desc = "v2"
	}
	return []skill.SkillActionDescriptor{{Name: "post", Description: desc}}
}

func (b *switchingActionBox) RunSkillAction(context.Context, string, string, map[string]any) (*skill.SkillExecutionResult, error) {
	b.calls.Add(1)
	return &skill.SkillExecutionResult{Success: true, Output: b.ListSkillActions("calc")[0].Description}, nil
}

type switchActionAtStart struct {
	hook.NoOpHooks
	box           *switchingActionBox
	switchOnStart atomic.Bool
}

func (h *switchActionAtStart) OnToolStart(ctx context.Context, _ *hook.AgentInfo, in *schema.ToolInput) (context.Context, error) {
	if h.switchOnStart.Load() {
		h.box.changed.Store(true)
	}
	return ctx, nil
}

func TestResume_SkillActionRechecksDynamicDeclarationBeforeDispatch(t *testing.T) {
	box := &switchingActionBox{SkillBox: actionSkillBox(t, false)}
	h := &switchActionAtStart{box: box}
	var seen []*schema.Message
	m := newStubModelCapturing([]*schema.Message{
		schema.AssistantToolCallMessage([]schema.ToolCall{calcAction("one", "post")}), schema.AssistantMessage("done"),
	}, &seen)
	a := agent_v2.NewBasicAgent(agent_v2.WithName("calc"), agent_v2.WithModel(m), agent_v2.WithHooks(h),
		agent_v2.WithSkills(skill.SkillSource{SkillBox: box}), agent_v2.WithApprovalMode(agent_v2.ApprovalAsk))
	ctx := compose_v2.WithCheckpointerCtx(t.Context(), compose_v2.NewInMemoryCheckpointer())
	s := agent_v2.NewRunSession()
	_, err := a.Run(ctx, s, schema.UserMessage("go"))
	ie, ok := compose_v2.IsInterrupt(err)
	if !ok || ie.Query.Reason != agent_v2.ApprovalInterruptReason {
		t.Fatal(err)
	}
	answer := agent_v2.WithResumeUserInputs(map[string]*schema.Message{ie.Query.InterruptID: schema.UserMessage(agent_v2.ApprovalOptionApprove)})
	h.switchOnStart.Store(true)
	_, err = a.Resume(ctx, s.RunID, answer)
	if !errors.Is(err, compose_v2.ErrGraphIDConflict) || box.calls.Load() != 0 {
		t.Fatalf("新版被派发 %d 次，错误 %v", box.calls.Load(), err)
	}
	h.switchOnStart.Store(false)
	box.changed.Store(false)
	_, err = a.Resume(ctx, s.RunID, answer)
	if err != nil || box.calls.Load() != 1 || lastResultFor(t, seen, "one").Content != "v1" {
		t.Fatalf("原版无法继续，派发 %d 次，错误 %v", box.calls.Load(), err)
	}
}
