package tutorial_test

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"crew-go/hook"
	"crew-go/schema"
)

// ──────────────────────────────────────────────────────────────────
// timingHook / auditHook：Hook 是"框架回调"模式。
// 用户定义回调方法，框架在 LLM 调用、工具调用等生命周期节点自动触发。
// TestAdv_01 和 TestAdv_10 共用这两个 Hook 类型。
// ──────────────────────────────────────────────────────────────────

// timingHook 嵌入 hook.NoOpHooks，记录模型调用次数 / 工具调用次数 / 总 Token 消耗。
type timingHook struct {
	hook.NoOpHooks
	t                    *testing.T
	modelCalls           int32
	toolStarts           int32
	firstName, firstArgs string
	totalInputTok        int32
	totalOutputTok       int32
	mu                   sync.Mutex
	startTimes           map[int32]time.Time // round → 开始时刻
}

func newTimingHook(t *testing.T) *timingHook {
	return &timingHook{t: t, startTimes: make(map[int32]time.Time)}
}

func (h *timingHook) OnModelStart(ctx context.Context, info *hook.AgentInfo, _ *schema.ModelInput) (context.Context, error) {
	h.mu.Lock()
	h.startTimes[info.Round] = time.Now()
	h.mu.Unlock()
	return ctx, nil
}

func (h *timingHook) OnModelEnd(ctx context.Context, info *hook.AgentInfo, output *schema.ModelOutput) (context.Context, error) {
	h.mu.Lock()
	elapsed := time.Since(h.startTimes[info.Round])
	h.mu.Unlock()
	atomic.AddInt32(&h.modelCalls, 1)
	if output != nil && output.Usage != nil {
		atomic.AddInt32(&h.totalInputTok, output.Usage.InputTokens)
		atomic.AddInt32(&h.totalOutputTok, output.Usage.OutputTokens)
	}
	h.t.Logf("[hook] 第 %d 轮 LLM 调用耗时 %s", info.Round, elapsed.Round(time.Millisecond))
	return ctx, nil
}

func (h *timingHook) OnToolStart(ctx context.Context, _ *hook.AgentInfo, input *schema.ToolInput) (context.Context, error) {
	// 记录模型声明的调用次序，工具体可能并发执行。
	if atomic.AddInt32(&h.toolStarts, 1) == 1 {
		h.firstName, h.firstArgs = input.Name, input.ArgumentsJSON
	}
	h.t.Logf("[hook] 工具调用开始: %s", input.Name)
	return ctx, nil
}

// auditHook 记录成功且有输出的工具调用，用于操作审计。
type auditHook struct {
	hook.NoOpHooks
	mu      sync.Mutex
	entries []string
}

func (h *auditHook) OnToolEnd(ctx context.Context, info *hook.AgentInfo, output *schema.ToolOutput) (context.Context, error) {
	if output == nil || output.Result == nil || !output.Result.Success || output.Result.Output == "" {
		return ctx, nil
	}
	entry := fmt.Sprintf("[%s] → %s", info.Name, output.Result.Output)
	h.mu.Lock()
	h.entries = append(h.entries, entry)
	h.mu.Unlock()
	return ctx, nil
}

func (h *auditHook) snapshot() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	cp := make([]string, len(h.entries))
	copy(cp, h.entries)
	return cp
}
