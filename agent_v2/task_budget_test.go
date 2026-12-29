package agent_v2_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/budget"
	"crew-go/compose_v2"
	"crew-go/fallback"
	"crew-go/model"
	"crew-go/schema"
	"crew-go/tool"
)

func TestTaskBudgetResume(t *testing.T) {
	for _, limit := range []int64{1, 2} {
		cp := compose_v2.NewInMemoryCheckpointer()
		base := compose_v2.WithCheckpointerCtx(t.Context(), cp)
		ledger := budget.New(budget.Limits{Calls: limit, Enforce: true})
		ctx := budget.WithTask(base, ledger)
		if budget.FromContext(agent_v2.DetachTask(ctx)) != nil {
			t.Fatal("独立任务继承预算")
		}
		var writes atomic.Int32
		tk := tool.NewToolkit()
		tk.Register(countingFuncTool("send", &writes, false))
		m := &captureToolsModel{responses: []*schema.Message{toolCallsMessage("send"), schema.AssistantMessage("done")}}
		build := func() *agent_v2.BasicAgent {
			return agent_v2.NewBasicAgent(agent_v2.WithName("bounded"), agent_v2.WithModel(m), agent_v2.WithToolkit(tk), agent_v2.WithApprovalMode(agent_v2.ApprovalAsk))
		}
		sess := agent_v2.NewRunSession()
		_, err := build().Run(ctx, sess, schema.UserMessage("派件"))
		ie, ok := compose_v2.IsInterrupt(err)
		if !ok || ledger.Snapshot().Calls != 1 {
			t.Fatalf("未审批 %v %+v", err, ledger.Snapshot())
		}
		answer := agent_v2.WithResumeUserInputs(map[string]*schema.Message{ie.Query.InterruptID: schema.UserMessage("approve")})
		for _, bad := range []context.Context{base, budget.WithTask(base, budget.New(ledger.Snapshot().Limits))} {
			if _, err := build().Resume(bad, sess.RunID, answer); !errors.Is(err, compose_v2.ErrGraphIDConflict) || writes.Load() != 0 {
				t.Fatalf("换账本续跑 %v 写 %d", err, writes.Load())
			}
		}
		wire, err := json.Marshal(ledger.Snapshot())
		if err != nil {
			t.Fatal(err)
		}
		var snap budget.State
		if err := json.Unmarshal(wire, &snap); err != nil {
			t.Fatal(err)
		}
		next, err := budget.Restore(snap)
		if err != nil {
			t.Fatal(err)
		}
		events, err := build().Resume(budget.WithTask(base, next), sess.RunID, answer)
		if writes.Load() != 1 || next.Snapshot().Calls != limit || int64(len(m.inputs)) != limit {
			t.Fatalf("写 %d，模型 %d，账本 %+v，错误 %v", writes.Load(), len(m.inputs), next.Snapshot(), err)
		}
		if limit == 1 {
			if !errors.Is(err, budget.ErrExhausted) {
				t.Fatalf("没有阻止下一次推理 %v", err)
			}
		} else if err != nil || agent_v2.FinalMessage(events).Content != "done" {
			t.Fatalf("正常执行失败 %v", err)
		}
	}
}

func TestTaskBudgetFallbackAndRetry(t *testing.T) {
	for _, useFallback := range []bool{false, true} {
		m := &scriptedStreamModel{openErr: func(n int) error {
			return model.WithFailureUsage(&model.APIError{Provider: "test", StatusCode: 503}, &schema.MessageUsage{InputTokens: 9, OutputTokens: 2}, "test", "busy")
		}}
		var llm model.ChatModel = m
		if useFallback {
			llm = fallback.New([]model.ChatModel{m, m}, fallback.WithPerModelRetry(fallback.PerModelRetry{MaxRetries: 1}))
		}
		b := budget.New(budget.Limits{Calls: 2, Enforce: true})
		a := agent_v2.NewBasicAgent(agent_v2.WithName("retry"), agent_v2.WithModel(llm), agent_v2.WithModelRetry(compose_v2.SimpleRetry(4)))
		_, err := a.Run(budget.WithTask(t.Context(), b), agent_v2.NewRunSession(), schema.UserMessage("重试"))
		s := b.Snapshot()
		if !errors.Is(err, budget.ErrExhausted) || s.Calls != 2 || s.InputTokens != 18 || s.OutputTokens != 4 || s.Unknown != 0 || m.calls.Load() != 2 || s.OverLimit != 1 {
			t.Fatalf("fallback=%v 错误 %v 真实请求 %d %+v", useFallback, err, m.calls.Load(), s)
		}
	}
}

type meteredStream struct{ calls atomic.Int32 }

func (m *meteredStream) WithTools([]*schema.ToolInfo) (model.ChatModel, error) { return m, nil }
func (m *meteredStream) Generate(context.Context, []*schema.Message, ...model.Option) (*schema.Message, error) {
	return nil, errors.New("unexpected generate")
}
func (m *meteredStream) Stream(_ context.Context, in []*schema.Message, _ ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	if len(in) == 0 {
		return nil, errors.New("empty input")
	}
	m.calls.Add(1)
	sr, send := schema.NewStreamReader[*schema.Message](2)
	for _, n := range []int32{1, 4} {
		send(&schema.Message{Role: schema.RoleAssistant, Content: "ok", Metadata: &schema.MessageMetadata{Usage: &schema.MessageUsage{InputTokens: 10, OutputTokens: n}}})
	}
	schema.CloseSend(sr)
	return sr, nil
}

func TestTaskBudgetParallel(t *testing.T) {
	m := &meteredStream{}
	branch := func(n string) *agent_v2.BasicAgent {
		return agent_v2.NewBasicAgent(agent_v2.WithName(n), agent_v2.WithModel(fallback.New([]model.ChatModel{m})))
	}
	a := agent_v2.NewParallelAgent(agent_v2.WithParallelName("team")).AddBranch("left", branch("left")).AddBranch("right", branch("right"))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	b := budget.New(budget.Limits{Calls: 1, Enforce: true})
	_, err := a.Run(budget.WithTask(ctx, b), agent_v2.NewRunSession(), schema.UserMessage("查库存"))
	s := b.Snapshot()
	if !errors.Is(err, budget.ErrExhausted) || m.calls.Load() != 1 || s.Pending != 0 || s.Unknown != 0 || s.InputTokens != 10 || s.OutputTokens != 4 {
		t.Fatalf("并行请求 %d，错误 %v %+v", m.calls.Load(), err, s)
	}
}

func TestTaskBudgetBackgroundTool(t *testing.T) {
	mgr := agent_v2.NewBackgroundTaskManager(nil)
	closeMgr(t, mgr)
	cfg := bgConfig(mgr)
	cfg.YieldAfter = 2 * time.Second
	tk := tool.NewToolkit()
	sub := &meteredStream{}
	child := agent_v2.NewBasicAgent(agent_v2.WithName("nested"), agent_v2.WithModel(sub))
	result := make(chan error, 1)
	tk.Register(tool.NewFuncTool("build", "构建", nil, func(c context.Context, _ map[string]any) (*tool.Result, error) {
		_, err := child.Run(c, agent_v2.NewRunSession(), schema.UserMessage("构建"))
		result <- err
		return tool.Success("ok"), nil
	}))
	m := &captureToolsModel{responses: []*schema.Message{toolCallsMessage("build")}}
	a := bgAgent("host", m, tk, cfg)
	b := budget.New(budget.Limits{Calls: 1, Enforce: true})
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	_, err := a.Run(budget.WithTask(ctx, b), agent_v2.NewRunSession(), schema.UserMessage("执行"))
	select {
	case subErr := <-result:
		if !errors.Is(subErr, budget.ErrExhausted) || sub.calls.Load() != 0 || !errors.Is(err, budget.ErrExhausted) {
			t.Fatalf("子请求 %d，子错误 %v，父错误 %v", sub.calls.Load(), subErr, err)
		}
	case <-ctx.Done():
		t.Fatalf("未执行 %v", err)
	}
}

func TestTaskBudgetRawReplay(t *testing.T) {
	b := budget.New(budget.Limits{Calls: 1, Enforce: true})
	ctx := budget.WithTask(compose_v2.WithCheckpointerCtx(t.Context(), compose_v2.NewInMemoryCheckpointer()), b)
	m := &meteredStream{}
	ask := &modelEndFunc{fn: func(ctx context.Context, out *schema.ModelOutput) error {
		_, err := compose_v2.Ask(ctx, &compose_v2.AskQuery{Question: out.Message.Content})
		return err
	}}
	a := agent_v2.NewBasicAgent(agent_v2.WithName("reuse"), agent_v2.WithModel(m), agent_v2.WithHooks(ask))
	s := agent_v2.NewRunSession()
	_, err := a.Run(ctx, s, schema.UserMessage("查询"))
	ie, ok := compose_v2.IsInterrupt(err)
	if !ok || ie.Query.Question != "okok" {
		t.Fatalf("模型未挂起 %v", err)
	}
	ev, err := a.Resume(ctx, s.RunID, agent_v2.WithResumeUserInputs(map[string]*schema.Message{ie.Query.InterruptID: schema.UserMessage("是")}))
	if err != nil || m.calls.Load() != 1 || b.Snapshot().Calls != 1 || b.Snapshot().OverLimit != 0 || agent_v2.FinalMessage(ev).Content != "okok" {
		t.Fatalf("原答复未复用 %v %+v", err, b.Snapshot())
	}
}

func TestTaskBudgetUnsplitUsage(t *testing.T) {
	b := budget.New(budget.Limits{Tokens: 20, Enforce: true})
	m := &scriptedStreamModel{openErr: func(int) error {
		return model.WithFailureUsage(&model.APIError{StatusCode: 503}, &schema.MessageUsage{TotalTokens: 50}, "test", "busy")
	}}
	ag := agent_v2.NewBasicAgent(agent_v2.WithName("quota"), agent_v2.WithModel(m), agent_v2.WithModelRetry(compose_v2.SimpleRetry(3)))
	_, err := ag.Run(budget.WithTask(t.Context(), b), agent_v2.NewRunSession(), schema.UserMessage("query"))
	if !errors.Is(err, budget.ErrExhausted) || compose_v2.IsRetryable(err) || m.calls.Load() != 1 || b.Snapshot().Unknown != 1 {
		t.Fatalf("用量不明仍重试 %v %+v", err, b.Snapshot())
	}
}

func TestTaskBudgetStreamAbandoned(t *testing.T) {
	m := &meteredStream{}
	b := budget.New(budget.Limits{Calls: 1, Enforce: true})
	ctx := budget.WithTask(t.Context(), b)
	sr, err := fallback.New([]model.ChatModel{m}).Stream(ctx, []*schema.Message{schema.UserMessage("query")})
	if err != nil {
		t.Fatal(err)
	}
	sr.Close()
	sr.Close()
	if s := b.Snapshot(); s.Calls != 1 || s.Pending != 0 || s.InputTokens != 10 || s.OutputTokens != 1 {
		t.Fatalf("预读后关流 %+v", s)
	}
}
