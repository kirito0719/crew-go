package agent_v2_test

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/iolimit"
	"crew-go/schema"
	"crew-go/tool"
)

// 节点上限和单批上限都生效时，通过屏障测同一 Run 内的工具并发量。
func TestSharedLimitAcrossParallelBranches(t *testing.T) {
	for _, cfg := range []struct{ nodes, tools, shared int }{{2, 1, 4}, {3, 2, 2}, {3, 2, 6}} {
		t.Run(fmt.Sprintf("%dx%d/%d", cfg.nodes, cfg.tools, cfg.shared), func(t *testing.T) {
			target := int32(min(cfg.nodes*cfg.tools, cfg.shared))
			l, err := iolimit.New(iolimit.Limits{Total: 8, PerRun: cfg.shared})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
			defer cancel()
			ctx = compose_v2.WithMaxConcurrentNodes(ctx, cfg.nodes)
			var active, peak, total atomic.Int32
			gate := make(chan struct{})
			var opened atomic.Bool
			p := agent_v2.NewParallelAgent(agent_v2.WithParallelName("bundle"))
			for i := 0; i < 3; i++ {
				tk := tool.NewToolkit()
				tk.Register(tool.NewFuncTool("lookup", "lookup", map[string]any{"type": "object"}, func(c context.Context, _ map[string]any) (*tool.Result, error) {
					release, err := l.Acquire(c)
					if err != nil {
						return nil, err
					}
					defer release()
					total.Add(1)
					n := active.Add(1)
					defer active.Add(-1)
					for b := peak.Load(); b < n && !peak.CompareAndSwap(b, n); b = peak.Load() {
					}
					if n == target && opened.CompareAndSwap(false, true) {
						close(gate)
					}
					select {
					case <-gate:
					case <-c.Done():
						return nil, c.Err()
					}
					return tool.Success("ok"), nil
				}))
				m := newStubModel([]*schema.Message{schema.AssistantToolCallMessage([]schema.ToolCall{evSegCall("a", "lookup"), evSegCall("b", "lookup"), evSegCall("c", "lookup")}), schema.AssistantMessage("done")})
				name := fmt.Sprintf("worker%d", i)
				p.AddBranch(name, agent_v2.NewBasicAgent(agent_v2.WithName(name), agent_v2.WithToolkit(tk), agent_v2.WithModel(m), agent_v2.WithMaxConcurrentTools(cfg.tools)))
			}
			_, err = p.Run(ctx, agent_v2.NewRunSession(), schema.UserMessage("go"))
			t.Logf("node_limit=%d batch_limit=%d max_active=%d calls=%d", cfg.nodes, cfg.tools, peak.Load(), total.Load())
			if err != nil || total.Load() != 9 || peak.Load() != target {
				t.Fatalf("unexpected run: %v", err)
			}
		})
	}
}
