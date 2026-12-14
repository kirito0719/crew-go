package agent_v2_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/schema"
	"crew-go/tool"
)

func TestToolEnd_UnconfirmedResult(t *testing.T) {
	for _, c := range []struct {
		name         string
		r            *tool.Result
		want         bool
		code, detail string
		override     bool
	}{
		{"success", tool.Success("receipt"), true, "", "receipt", false},
		{"empty-success", tool.Success(""), true, "", "", false},
		{"business-failure", tool.Failure("declined", "refused"), false, "declined", "refused", false},
		{"nil-result", nil, false, tool.ErrCodeInternal, "执行状态未确认", false},
		{"nil-middleware", tool.Success("receipt"), false, tool.ErrCodeInternal, "执行状态未确认", true},
		{"failure-without-code", &tool.Result{Success: false, Output: "write refused"}, false, tool.ErrCodeInternal, "write refused", false},
		{"contradictory", &tool.Result{Success: true, Error: &tool.Error{Code: "declined", Message: "refused"}}, false, "declined", "refused", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			tk := tool.NewToolkit()
			var calls atomic.Int32
			tk.Register(tool.NewFuncTool("write", "write", map[string]any{"type": "object"}, func(context.Context, map[string]any) (*tool.Result, error) {
				calls.Add(1)
				return c.r, nil
			}))
			var seen []*schema.Message
			m := newStubModelCapturing([]*schema.Message{schema.AssistantToolCallMessage([]schema.ToolCall{evSegCall("act", "write")}), schema.AssistantMessage("done")}, &seen)
			h := &toolEndRecorder{}
			var opts []agent_v2.Option
			if c.override {
				opts = append(opts, agent_v2.WithToolMiddleware(func(next agent_v2.ToolEndpoint) agent_v2.ToolEndpoint {
					return func(ctx context.Context, name string, args map[string]any) (*tool.Result, error) {
						_, err := next(ctx, name, args)
						return nil, err
					}
				}))
			}
			a := agent_v2.NewBasicAgent(append(opts, agent_v2.WithName("check"), agent_v2.WithToolkit(tk), agent_v2.WithModel(m), agent_v2.WithHooks(h))...)
			_, err := a.Run(t.Context(), agent_v2.NewRunSession(), schema.UserMessage("go"))
			got := h.snapshot()
			if calls.Load() != 1 {
				t.Fatal("tool did not run once")
			}
			if err != nil || len(got) != 1 {
				t.Fatalf("unexpected run err=%v hooks=%v", err, got)
			}
			body := lastResultFor(t, seen, "act").Content
			if got[0].Success != c.want || got[0].ErrorCode != c.code || got[0].Output != body || !strings.Contains(body, c.detail) {
				t.Errorf("hook=%+v body=%q", got[0], body)
			}
			if c.name == "contradictory" && !c.r.Success {
				t.Fatal("tool-owned result mutated")
			}
		})
	}
}

// Completed 只表明后台有回执，调用是否成功仍须读 Result。
func TestToolEnd_BackgroundDoesNotTurnUnknownIntoSuccess(t *testing.T) {
	mgr := agent_v2.NewBackgroundTaskManager(nil)
	closeMgr(t, mgr)
	tk := tool.NewToolkit()
	finish := make(chan struct{})
	tk.Register(tool.NewFuncTool("build", "build", nil, func(ctx context.Context, _ map[string]any) (*tool.Result, error) {
		select {
		case <-finish:
			return nil, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}))
	cfg := bgConfig(mgr)
	cfg.YieldAfter = 10 * time.Millisecond
	m := &bgScriptModel{steps: []func([]*schema.Message) (*schema.Message, error){callStep("build", "{}"), sayStep("started")}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ctx = compose_v2.WithThreadIDCtx(ctx, "background-unknown")
	_, err := bgAgent("worker", m, tk, cfg).Run(ctx, agent_v2.NewRunSession(), schema.UserMessage("build"))
	close(finish)
	if err != nil {
		t.Fatal(err)
	}
	id := lastTaskID(m.input(1))
	if id == "" {
		t.Fatal("missing task handle")
	}
	done := waitTerminal(t, mgr, id)
	if done.Status != agent_v2.BackgroundTaskCompleted || done.Result == nil || done.Result.Success || done.Result.Error == nil || done.Result.Error.Code != tool.ErrCodeInternal {
		t.Fatalf("unexpected receipt: %+v", done)
	}
}
