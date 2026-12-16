//go:build integration

package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/model"
	"crew-go/schema"
	"crew-go/tool"
)

const ticketReceipt = "RCP-8731"

// 只在模型入口观察，避免把钩子执行或恢复旧答复算成新请求。
type handoffTrace struct {
	calls, paired atomic.Int32
	approvedID    string
}

type handoffModel struct {
	model.ChatModel
	trace *handoffTrace
}

func (m handoffModel) WithTools(tools []*schema.ToolInfo) (model.ChatModel, error) {
	bound, err := m.ChatModel.WithTools(tools)
	if err != nil || bound == nil {
		return bound, err
	}
	m.ChatModel = bound
	return m, nil
}

func (m handoffModel) Stream(ctx context.Context, in []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	m.trace.observe(in)
	return m.ChatModel.Stream(ctx, in, opts...)
}

func (m handoffModel) Generate(ctx context.Context, in []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	m.trace.observe(in)
	return m.ChatModel.Generate(ctx, in, opts...)
}

func (p *handoffTrace) observe(in []*schema.Message) {
	p.calls.Add(1)
	if p.approvedID == "" {
		return
	}
	found := false
	for _, msg := range in {
		if msg == nil {
			continue
		}
		for _, call := range schema.GetToolCalls(msg) {
			if call.ID == p.approvedID && call.Function.Name == "lookup_ticket" {
				found = true
			}
		}
		if found && msg.Role == schema.RoleTool && schema.GetToolResultID(msg) == p.approvedID && strings.Contains(schema.MessageText(msg), ticketReceipt) {
			p.paired.Add(1)
		}
	}
}

// TestAdv_HandoffApprovalResume 让真模型先转交，再发起工单查询。审批和选区各暂停一次。
// 每次只携带 RunID 和本次答案，关闭 SQLite 后重新打开，重建编排与工具。
func TestAdv_HandoffApprovalResume(t *testing.T) {
	provider, name, llm := liveComparisonClient(t)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	ctx = compose_v2.WithStaleWriteGuardCtx(compose_v2.WithDurabilityCtx(ctx, compose_v2.DurabilitySync))
	path := filepath.Join(t.TempDir(), "handoff.db")
	front, desk := &handoffTrace{}, &handoffTrace{}
	var entries, reads atomic.Int32
	const regionQuestion = "请选择查询区域"
	build := func() *agent_v2.HandoffAgent {
		toolkit := tool.NewToolkit()
		toolkit.Register(tool.NewFuncTool("lookup_ticket", "查询指定工单的回执编号，区域由工具向用户询问。",
			map[string]any{"type": "object", "properties": map[string]any{"ticket": map[string]any{"type": "string"}}, "required": []string{"ticket"}},
			func(ctx context.Context, args map[string]any) (*tool.Result, error) {
				entries.Add(1)
				if args["ticket"] != "TK-42" {
					return nil, fmt.Errorf("unexpected ticket %v", args["ticket"])
				}
				answer, err := compose_v2.Ask(ctx, &compose_v2.AskQuery{Question: regionQuestion})
				if err != nil {
					return nil, err
				}
				if answer == nil || answer.Content != "华东" {
					return nil, fmt.Errorf("unexpected region answer %v", answer)
				}
				reads.Add(1)
				return tool.Success(ticketReceipt), nil
			}))
		intake := agent_v2.NewBasicAgent(agent_v2.WithName("intake"), agent_v2.WithModel(handoffModel{llm, front}),
			agent_v2.WithHandoffTransfer(), agent_v2.WithSystemPrompt("你是接线员。必须调用一次 transfer_to_agent，将工单查询转交给 desk，不要回答。"))
		worker := agent_v2.NewBasicAgent(agent_v2.WithName("desk"), agent_v2.WithModel(handoffModel{llm, desk}),
			agent_v2.WithToolkit(toolkit), agent_v2.WithApprovalMode(agent_v2.ApprovalAsk),
			agent_v2.WithSystemPrompt("你是工单专员。调用一次 lookup_ticket，ticket 为用户提供的完整工单号。收到工具回执后原样返回回执编号。"))
		return agent_v2.NewHandoffAgent(agent_v2.WithHandoffName("support"), agent_v2.WithHandoffInitial("intake"),
			agent_v2.WithHandoffTargets("intake", "desk"), agent_v2.WithHandoffTargets("desk")).
			AddAgent("intake", intake).AddAgent("desk", worker)
	}

	session := agent_v2.NewRunSession()
	sid := session.RunID
	db, store := openReplayArchive(t, path)
	_, err := build().Run(compose_v2.WithCheckpointerCtx(ctx, store), session, schema.UserMessage("查询工单 TK-42 的回执编号"))
	var events []*agent_v2.AgentEvent
	var previousID string
	for i, answer := range []string{agent_v2.ApprovalOptionApprove, "华东"} {
		pause, ok := compose_v2.IsInterrupt(err)
		if !ok || len(pause.AllQueries()) != 1 {
			t.Fatalf("第 %d 次挂起错误 %v", i+1, err)
		}
		q := pause.AllQueries()[0]
		if q == nil || q.InterruptID == "" || q.InterruptID == previousID {
			t.Fatalf("第 %d 次挂起未生成独立问题 ID，问题 %+v", i+1, q)
		}
		if entries.Load() != int32(i) || reads.Load() != 0 || front.calls.Load() != 1 || desk.calls.Load() != 1 {
			t.Fatalf("第 %d 次挂起时进度错误，转交 %d，接手 %d，进入工具 %d，实际查询 %d", i+1, front.calls.Load(), desk.calls.Load(), entries.Load(), reads.Load())
		}
		if i == 0 {
			if q.Reason != agent_v2.ApprovalInterruptReason || q.ToolName != "lookup_ticket" || q.ToolCallID == "" {
				t.Fatalf("首次挂起未收到工单审批 %+v", q)
			}
			desk.approvedID = q.ToolCallID
		} else if q.Question != regionQuestion {
			t.Fatalf("审批后未进入选区，收到 %q", q.Question)
		}
		previousID = q.InterruptID
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		db, store = openReplayArchive(t, path)
		cp, loadErr := store.LoadNS(ctx, sid, "")
		if loadErr != nil || cp == nil || len(cp.PendingInterrupts) != 1 || cp.PendingInterrupts[0] == nil || cp.PendingInterrupts[0].InterruptID != q.InterruptID {
			t.Fatalf("第 %d 次重开未读到原问题，错误 %v", i+1, loadErr)
		}
		events, err = build().Resume(compose_v2.WithCheckpointerCtx(ctx, store), sid,
			agent_v2.WithResumeUserInputs(map[string]*schema.Message{q.InterruptID: schema.UserMessage(answer)}))
	}
	if err != nil {
		t.Fatal(err)
	}
	final := agent_v2.FinalMessage(events)
	t.Logf("provider=%s model=%s 转交模型=%d 专员模型=%d 进入工具=%d 实际查询=%d 原调用回执=%d", provider, name, front.calls.Load(), desk.calls.Load(), entries.Load(), reads.Load(), desk.paired.Load())
	// 选区前先提问，拿到答案后重新进入工具，只有后者可以读取工单。
	if entries.Load() != 2 || reads.Load() != 1 || desk.paired.Load() != 1 || front.calls.Load() != 1 || desk.calls.Load() != 2 {
		t.Fatal("模型调用、工单查询或回执配对次数错误")
	}
	if final == nil || !strings.Contains(schema.MessageText(final), ticketReceipt) {
		t.Fatalf("续跑重复执行或未交付原工单回执，终答 %v", final)
	}
	if slots, err := store.LoadAllInSession(ctx, sid); err != nil || len(slots) != 0 {
		t.Fatalf("完成后残留 %d 个存档，错误 %v", len(slots), err)
	}
}
