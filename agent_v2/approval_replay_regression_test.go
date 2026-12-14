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
	"crew-go/schema"
	"crew-go/skill"
	"crew-go/store"
	"crew-go/tool"
)

func TestApprovalResume_SkillActionRunsOnce(t *testing.T) {
	var action, plain atomic.Int64
	box := actionSkillBox(t, false, skill.WithSkillActionFunc("calc", skill.SkillActionDescriptor{Name: "post", Description: "写入"},
		func(ctx context.Context, args map[string]any) (*skill.SkillExecutionResult, error) {
			return &skill.SkillExecutionResult{Success: true, Output: fmt.Sprintf("action-receipt-%d", action.Add(1))}, nil
		}))
	tk := tool.NewToolkit()
	tk.Register(tool.NewFuncTool("post", "post", map[string]any{"type": "object"}, func(context.Context, map[string]any) (*tool.Result, error) {
		return tool.Success(fmt.Sprintf("plain-receipt-%d", plain.Add(1))), nil
	}))
	tk.Register(tool.NewFuncTool("other", "other", map[string]any{"type": "object"}, func(ctx context.Context, _ map[string]any) (*tool.Result, error) {
		_, err := compose_v2.Ask(ctx, &compose_v2.AskQuery{Question: "继续吗"})
		if err != nil {
			return nil, err
		}
		return tool.Success("ok"), nil
	}))
	var seen []*schema.Message
	m := newStubModelCapturing([]*schema.Message{schema.AssistantToolCallMessage([]schema.ToolCall{
		{ID: "act", Type: "function", Function: schema.FunctionCall{Name: agent_v2.RunSkillActionToolName, Arguments: `{"skill":"calc","action":"post","args":{}}`}},
		evSegCall("plain", "post"), evSegCall("other", "other"),
	}), schema.AssistantMessage("done")}, &seen)
	ag := agent_v2.NewBasicAgent(agent_v2.WithName("test_approval"), agent_v2.WithModel(m), agent_v2.WithSkills(skill.SkillSource{SkillBox: box}), agent_v2.WithToolkit(tk), agent_v2.WithApprovalMode(agent_v2.ApprovalAsk), agent_v2.WithMaxRounds(5))
	parent, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ctx := compose_v2.WithCheckpointerCtx(parent, compose_v2.NewInMemoryCheckpointer())
	sess := agent_v2.NewRunSession()
	_, err := ag.Run(ctx, sess, schema.UserMessage("run"))
	first, ok := compose_v2.IsInterrupt(err)
	if !ok || len(first.AllQueries()) != 3 || action.Load() != 0 || plain.Load() != 0 {
		t.Fatalf("unexpected first %v", err)
	}
	answers := map[string]*schema.Message{}
	for _, q := range first.AllQueries() {
		answers[q.InterruptID] = schema.UserMessage(agent_v2.ApprovalOptionApprove)
	}
	_, err = ag.Resume(ctx, sess.RunID, agent_v2.WithResumeSession(sess), agent_v2.WithResumeUserInputs(answers))
	second, ok := compose_v2.IsInterrupt(err)
	if !ok || len(second.AllQueries()) != 1 || action.Load() != 1 || plain.Load() != 1 {
		t.Fatalf("unexpected second %v %d %d", err, action.Load(), plain.Load())
	}
	t.Logf("approved once: action=%d plain=%d other=%s", action.Load(), plain.Load(), second.AllQueries()[0].Question)
	_, err = ag.Resume(ctx, sess.RunID, agent_v2.WithResumeSession(sess), agent_v2.WithResumeUserInputs(map[string]*schema.Message{second.AllQueries()[0].InterruptID: schema.UserMessage("继续")}))
	if err != nil {
		t.Fatal(err)
	}
	ar := lastResultFor(t, seen, "act").Content
	pr := lastResultFor(t, seen, "plain").Content
	t.Logf("answered other question: action=%d plain=%d model=(%s, %s)", action.Load(), plain.Load(), ar, pr)
	if action.Load() != 1 || ar != "action-receipt-1" || plain.Load() != 1 || pr != "plain-receipt-1" {
		t.Errorf("duplicate execution or receipt mismatch")
	}
}
func TestApprovalResume_SkillDenialSurvivesToolGrant(t *testing.T) {
	var action, plain, denied atomic.Int64
	box := actionSkillBox(t, false, skill.WithSkillActionFunc("calc", skill.SkillActionDescriptor{Name: "post", Description: "写入"},
		func(ctx context.Context, args map[string]any) (*skill.SkillExecutionResult, error) {
			if args["id"] == "denied" {
				return &skill.SkillExecutionResult{Success: true, Output: fmt.Sprintf("denied-receipt-%d", denied.Add(1))}, nil
			}
			return &skill.SkillExecutionResult{Success: true, Output: fmt.Sprintf("action-receipt-%d", action.Add(1))}, nil
		}))
	tk := tool.NewToolkit()
	tk.Register(tool.NewFuncTool("post", "post", map[string]any{"type": "object"}, func(context.Context, map[string]any) (*tool.Result, error) {
		return tool.Success(fmt.Sprintf("plain-receipt-%d", plain.Add(1))), nil
	}))
	tk.Register(tool.NewFuncTool("other", "other", map[string]any{"type": "object"}, func(ctx context.Context, _ map[string]any) (*tool.Result, error) {
		_, err := compose_v2.Ask(ctx, &compose_v2.AskQuery{Question: "继续吗"})
		if err != nil {
			return nil, err
		}
		return tool.Success("ok"), nil
	}))
	var seen []*schema.Message
	m := newStubModelCapturing([]*schema.Message{schema.AssistantToolCallMessage([]schema.ToolCall{
		{ID: "act", Type: "function", Function: schema.FunctionCall{Name: agent_v2.RunSkillActionToolName, Arguments: `{"skill":"calc","action":"post","args":{}}`}},
		{ID: "denied", Type: "function", Function: schema.FunctionCall{Name: agent_v2.RunSkillActionToolName, Arguments: `{"skill":"calc","action":"post","args":{"id":"denied"}}`}},
		evSegCall("plain", "post"), evSegCall("other", "other"),
	}), schema.AssistantMessage("done")}, &seen)
	ag := agent_v2.NewBasicAgent(agent_v2.WithName("test_approval"), agent_v2.WithModel(m), agent_v2.WithSkills(skill.SkillSource{SkillBox: box}), agent_v2.WithToolkit(tk), agent_v2.WithApprovalMode(agent_v2.ApprovalAsk), agent_v2.WithMaxRounds(5))
	parent, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ctx := compose_v2.WithCheckpointerCtx(parent, compose_v2.NewInMemoryCheckpointer())
	sess := agent_v2.NewRunSession()
	_, err := ag.Run(ctx, sess, schema.UserMessage("run"))
	first, ok := compose_v2.IsInterrupt(err)
	if !ok || len(first.AllQueries()) != 4 || action.Load() != 0 || plain.Load() != 0 {
		t.Fatalf("unexpected first %v", err)
	}
	answers := map[string]*schema.Message{}
	for _, q := range first.AllQueries() {
		answers[q.InterruptID] = schema.UserMessage(agent_v2.ApprovalOptionApprove)
		if q.ToolCallID == "act" {
			answers[q.InterruptID] = schema.UserMessage(agent_v2.ApprovalOptionApproveAlwaysTool)
		}
		if q.ToolCallID == "denied" {
			answers[q.InterruptID] = schema.UserMessage(agent_v2.ApprovalOptionDeny)
		}
	}
	_, err = ag.Resume(ctx, sess.RunID, agent_v2.WithResumeSession(sess), agent_v2.WithResumeUserInputs(answers))
	second, ok := compose_v2.IsInterrupt(err)
	if !ok || denied.Load() != 0 || len(second.AllQueries()) != 1 || action.Load() != 1 || plain.Load() != 1 {
		t.Fatalf("unexpected second %v %d %d", err, action.Load(), plain.Load())
	}
	t.Logf("approved once: action=%d plain=%d other=%s", action.Load(), plain.Load(), second.AllQueries()[0].Question)
	_, err = ag.Resume(ctx, sess.RunID, agent_v2.WithResumeSession(sess), agent_v2.WithResumeUserInputs(map[string]*schema.Message{second.AllQueries()[0].InterruptID: schema.UserMessage("继续")}))
	if err != nil {
		t.Fatal(err)
	}
	ar := lastResultFor(t, seen, "act").Content
	pr := lastResultFor(t, seen, "plain").Content
	t.Logf("denied calls=%d denied model receipt=%s", denied.Load(), lastResultFor(t, seen, "denied").Content)
	t.Logf("answered other question: action=%d plain=%d model=(%s, %s)", action.Load(), plain.Load(), ar, pr)
	if denied.Load() != 0 || !strings.Contains(lastResultFor(t, seen, "denied").Content, "tool_denied") || action.Load() != 1 || ar != "action-receipt-1" || plain.Load() != 1 || pr != "plain-receipt-1" {
		t.Errorf("duplicate execution or receipt mismatch")
	}
}

type approvalNoteReads struct {
	store.Store
	reads, denied atomic.Int64
}

func (s *approvalNoteReads) Get(ctx context.Context, ns store.Namespace, key string) (*store.Item, error) {
	s.reads.Add(1)
	if key == "denied" {
		s.denied.Add(1)
	}
	return &store.Item{Namespace: ns, Key: key, Value: "sample-" + key}, nil
}
func TestApprovalResume_LiveReadPreservesDenial(t *testing.T) {
	notes := &approvalNoteReads{Store: store.NewInMemoryStore()}
	tk := tool.NewToolkit()
	tk.Register(tool.NewFuncTool("other", "other", map[string]any{"type": "object"}, func(ctx context.Context, _ map[string]any) (*tool.Result, error) {
		_, err := compose_v2.Ask(ctx, &compose_v2.AskQuery{Question: "继续吗"})
		if err != nil {
			return nil, err
		}
		return tool.Success("ok"), nil
	}))
	var seen []*schema.Message
	m := newStubModelCapturing([]*schema.Message{schema.AssistantToolCallMessage([]schema.ToolCall{
		recallCall("allow", "read_note", `{"key":"allowed"}`), recallCall("deny", "read_note", `{"key":"denied"}`), evSegCall("other", "other"),
	}), schema.AssistantMessage("done")}, &seen)
	ag := agent_v2.NewBasicAgent(agent_v2.WithName("planner"), agent_v2.WithModel(m), agent_v2.WithNoteTools(notes), agent_v2.WithToolkit(tk), agent_v2.WithApprovalMode(agent_v2.ApprovalAsk), agent_v2.WithMaxRounds(5))
	parent, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ctx := compose_v2.WithCheckpointerCtx(parent, compose_v2.NewInMemoryCheckpointer())
	ctx = compose_v2.WithThreadIDCtx(compose_v2.WithOwner(ctx, "test"), "thread")
	sess := agent_v2.NewRunSession()
	_, err := ag.Run(ctx, sess, schema.UserMessage("read"))
	first, ok := compose_v2.IsInterrupt(err)
	if !ok || len(first.AllQueries()) != 3 || notes.reads.Load() != 0 {
		t.Fatalf("unexpected first %v", err)
	}
	answers := map[string]*schema.Message{}
	for _, q := range first.AllQueries() {
		answers[q.InterruptID] = schema.UserMessage(agent_v2.ApprovalOptionApprove)
		if q.ToolCallID == "allow" {
			answers[q.InterruptID] = schema.UserMessage(agent_v2.ApprovalOptionApproveAlwaysTool)
		}
		if q.ToolCallID == "deny" {
			answers[q.InterruptID] = schema.UserMessage(agent_v2.ApprovalOptionDeny)
		}
	}
	_, err = ag.Resume(ctx, sess.RunID, agent_v2.WithResumeSession(sess), agent_v2.WithResumeUserInputs(answers))
	second, ok := compose_v2.IsInterrupt(err)
	if !ok || len(second.AllQueries()) != 1 || notes.reads.Load() != 1 || notes.denied.Load() != 0 {
		t.Fatalf("unexpected second %v %d %d", err, notes.reads.Load(), notes.denied.Load())
	}
	t.Logf("before second resume: reads=%d denied=%d", notes.reads.Load(), notes.denied.Load())
	_, err = ag.Resume(ctx, sess.RunID, agent_v2.WithResumeSession(sess), agent_v2.WithResumeUserInputs(map[string]*schema.Message{second.AllQueries()[0].InterruptID: schema.UserMessage("继续")}))
	if err != nil {
		t.Fatal(err)
	}
	actual := lastResultFor(t, seen, "deny").Content
	t.Logf("after second resume: reads=%d denied=%d denied result=%s", notes.reads.Load(), notes.denied.Load(), actual)
	if notes.denied.Load() != 0 || notes.reads.Load() != 2 || !strings.Contains(actual, "tool_denied") {
		t.Errorf("expected rejected read to remain rejected")
	}
}
