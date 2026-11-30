package server

import (
	"context"
	"errors"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/observability"
	"crew-go/schema"

	a2atypes "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestExecutor_StreamConsumerStopsExecutionAndCleansCheckpoint(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var sid string
	var executionErr error
	b := compose_v2.NewBuilder().WithName("stop-stream")
	b.AddNode("work", func(ctx context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		sid = compose_v2.GetSessionID(ctx)
		compose_v2.GetEventSink(ctx).Send(compose_v2.Event{
			Type: "chunk", Content: "partial", Metadata: map[string]any{"run_id": "model-run"},
		})
		<-ctx.Done()
		executionErr = ctx.Err()
		return nil, errors.New("business failure after stream stopped")
	}).AddEdge(compose_v2.StartNode, "work").AddEdge("work", compose_v2.EndNode)
	graph, err := b.Compile()
	if err != nil {
		t.Fatal(err)
	}
	ag := agent_v2.NewGraphAgent(graph, agent_v2.WithGraphAgentName("stop-stream"),
		agent_v2.WithGraphInputWriter(func(*schema.Message) []compose_v2.ChannelWrite { return nil }),
		agent_v2.WithGraphOutputReader(func(compose_v2.Channels) *schema.Message { return nil }))
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	defer tp.Shutdown(t.Context())
	obs := observability.New(observability.WithTracerProvider(tp),
		observability.WithMeterProvider(metricnoop.NewMeterProvider()))
	e := NewExecutor(ag, WithExecutorObservability(obs), WithOwnerResolver(func(context.Context) string { return "tenant" }))
	execCtx := &a2asrv.ExecutorContext{TaskID: "stop", ContextID: "thread",
		Message: a2atypes.NewMessage(a2atypes.MessageRoleUser, a2atypes.NewTextPart("run"))}
	var gotArtifact bool
	for event, err := range e.Execute(ctx, execCtx) {
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := event.(*a2atypes.TaskArtifactUpdateEvent); ok {
			gotArtifact = true
			break
		}
	}
	if !gotArtifact || !errors.Is(executionErr, context.Canceled) || ctx.Err() != nil {
		t.Fatalf("停止迭代应取消实际执行，收到 artifact %v，执行错误 %v，调用方错误 %v", gotArtifact, executionErr, ctx.Err())
	}
	if _, exists := e.tasks[taskKey{owner: "tenant", taskID: execCtx.TaskID}]; exists {
		t.Fatal("已结束的迭代留下任务入口")
	}
	if cp, err := e.cp.LoadNS(ctx, sid, ""); sid == "" || err != nil || cp != nil {
		t.Fatalf("已结束的迭代留下存档，任务 %q 存档 %v 错误 %v", sid, cp, err)
	}
	for _, span := range rec.Ended() {
		if span.Name() == "a2a.server message_stream" {
			for _, attr := range span.Attributes() {
				if attr.Key == "crew.outcome" && attr.Value.AsString() == observability.OutcomeCancelled {
					return
				}
			}
		}
	}
	t.Fatal("A2A server span 应报告实际执行已取消")
}

// 取消在执行权登记前后可能立即到达。对端一旦看到 canceled，该次请求
// 就不能再启动业务节点，挂起的任务也必须清理自己的存档。
func TestExecutor_CancelBeforeRunStarts(t *testing.T) {
	for _, name := range []string{"submitted", "stop-at-submitted", "resume"} {
		resume := name == "resume"
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var calls int
			b := compose_v2.NewBuilder().WithName("cancel-before-run")
			b.AddNode("ask", func(ctx context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
				calls++
				_, err := compose_v2.Ask(ctx, &compose_v2.AskQuery{Question: "继续吗"})
				return nil, err
			}).AddEdge(compose_v2.StartNode, "ask").AddEdge("ask", compose_v2.EndNode)
			graph, err := b.Compile()
			if err != nil {
				t.Fatal(err)
			}
			ag := agent_v2.NewGraphAgent(graph, agent_v2.WithGraphAgentName("ask"),
				agent_v2.WithGraphInputWriter(func(*schema.Message) []compose_v2.ChannelWrite { return nil }),
				agent_v2.WithGraphOutputReader(func(compose_v2.Channels) *schema.Message { return nil }))
			processor := &onServerSpanStart{SpanRecorder: tracetest.NewSpanRecorder()}
			tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(processor))
			defer tp.Shutdown(ctx)
			obs := observability.New(observability.WithTracerProvider(tp), observability.WithMeterProvider(metricnoop.NewMeterProvider()))
			e := NewExecutor(ag, WithExecutorObservability(obs), WithOwnerResolver(func(context.Context) string { return "tenant" }))
			req := &a2asrv.ExecutorContext{TaskID: "task", ContextID: "thread",
				Message: a2atypes.NewMessage(a2atypes.MessageRoleUser, a2atypes.NewTextPart("go"))}
			cancelTask := func() {
				task := &a2asrv.ExecutorContext{TaskID: req.TaskID, ContextID: req.ContextID}
				if got := lastStatus(drain(e.Cancel(ctx, task))); got != a2atypes.TaskStateCanceled {
					t.Fatalf("取消返回 %s", got)
				}
			}
			var sid string
			if !resume {
				e.agent = agentWithoutResume{Agent: ag}
			}
			if resume {
				if got := lastStatus(drain(e.Execute(ctx, req))); got != a2atypes.TaskStateInputRequired || calls != 1 {
					t.Fatalf("首轮应执行一次后挂起，实际 %s，次数 %d", got, calls)
				}
				sid = e.tasks[taskKey{owner: "tenant", taskID: req.TaskID}].sess.RunID
				req.StoredTask = &a2atypes.Task{ID: req.TaskID, ContextID: req.ContextID}
				req.Message = a2atypes.NewMessage(a2atypes.MessageRoleUser, a2atypes.NewTextPart("继续"))
				processor.onStart = cancelTask
			}
			before := calls
			events := 0
			for ev, err := range e.Execute(ctx, req) {
				if err != nil {
					t.Fatal(err)
				}
				if _, submitted := ev.(*a2atypes.Task); submitted && !resume {
					cancelTask()
					if name == "stop-at-submitted" {
						break
					}
					continue
				}
				events++
			}
			if calls != before || events != 0 || len(e.tasks) != 0 {
				t.Fatalf("取消后新增节点执行 %d 次、事件 %d 个、残留任务 %d 个", calls-before, events, len(e.tasks))
			}
			if sid != "" {
				if cp, err := e.cp.LoadNS(ctx, sid, ""); err != nil || cp != nil {
					t.Fatalf("取消后残留挂起存档 %v，错误 %v", cp, err)
				}
			}
		})
	}
}

type onServerSpanStart struct {
	*tracetest.SpanRecorder
	onStart func()
}

func (p *onServerSpanStart) OnStart(ctx context.Context, span sdktrace.ReadWriteSpan) {
	p.SpanRecorder.OnStart(ctx, span)
	if p.onStart != nil && span.Name() == "a2a.server message_stream" {
		p.onStart()
	}
}

type agentWithoutResume struct{ agent_v2.Agent }

func (agentWithoutResume) Resume(context.Context, string, ...agent_v2.ResumeOption) ([]*agent_v2.AgentEvent, error) {
	return nil, errors.New("resume unsupported")
}
