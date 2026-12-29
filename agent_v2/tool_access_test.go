package agent_v2_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/schema"
	"crew-go/tool"
)

func TestToolAccessRevokedWhileWaiting(t *testing.T) {
	for _, phase := range []string{"keep", "approval", "middleware"} {
		t.Run(phase, func(t *testing.T) {
			var revoked atomic.Bool
			var reads, writes atomic.Int32
			tk := tool.NewToolkit()
			tk.Register(countingFuncTool("send", &writes, false))
			tk.Register(countingFuncTool("status", &reads, true))
			m := &captureToolsModel{responses: []*schema.Message{toolCallsMessage("send"), toolCallsMessage("status"), schema.AssistantMessage("done")}}
			build := func(policy bool) *agent_v2.BasicAgent {
				opts := []agent_v2.Option{agent_v2.WithName("delivery"), agent_v2.WithModel(m), agent_v2.WithToolkit(tk), agent_v2.WithApprovalMode(agent_v2.ApprovalAskWrites),
					agent_v2.WithToolMiddleware(func(next agent_v2.ToolEndpoint) agent_v2.ToolEndpoint {
						return func(c context.Context, name string, args map[string]any) (*tool.Result, error) {
							if phase == "middleware" && name == "send" {
								revoked.Store(true)
							}
							return next(c, name, args)
						}
					})}
				if policy {
					opts = append(opts, agent_v2.WithToolAccess(func(_ context.Context, name string, _ agent_v2.ToolAccessAction) bool {
						return name != "send" || !revoked.Load()
					}))
				}
				return agent_v2.NewBasicAgent(opts...)
			}
			ctx := compose_v2.WithCheckpointerCtx(t.Context(), compose_v2.NewInMemoryCheckpointer())
			s := agent_v2.NewRunSession()
			_, err := build(true).Run(ctx, s, schema.UserMessage("派件"))
			ie, ok := compose_v2.IsInterrupt(err)
			if !ok || writes.Load() != 0 || ie.Query.ToolName != "send" {
				t.Fatalf("审批前写入 %d，错误 %v", writes.Load(), err)
			}
			answer := agent_v2.WithResumeUserInputs(map[string]*schema.Message{ie.Query.InterruptID: schema.UserMessage(agent_v2.ApprovalOptionApproveAlwaysTool)})
			if phase == "approval" {
				revoked.Store(true)
				if _, err = build(false).Resume(ctx, s.RunID, answer); !errors.Is(err, compose_v2.ErrGraphIDConflict) {
					t.Fatalf("移除策略仍续跑 %v", err)
				}
			}
			_, err = build(true).Resume(ctx, s.RunID, answer)
			if err != nil || reads.Load() != 1 || len(m.inputs) != 3 || len(m.bound) != 3 {
				t.Fatalf("查询 %d 错误 %v 绑定 %v", reads.Load(), err, m.bound)
			}
			receipt := toolResultTexts(m.inputs[1])["tc_send0"]
			if phase == "keep" {
				if writes.Load() != 1 || receipt != "ran_send" {
					t.Fatalf("未正常执行 %d %s", writes.Load(), receipt)
				}
			} else if writes.Load() != 0 || !strings.Contains(receipt, "tool_denied") || slices.Contains(m.bound[1], "send") {
				t.Fatalf("撤权后写入 %d，回执 %s，绑定 %v", writes.Load(), receipt, m.bound)
			}
		})
	}
}

func TestToolAccessReplayChecksReadPermission(t *testing.T) {
	var reads, writes atomic.Int32
	tk := tool.NewToolkit()
	tk.Register(countingFuncTool("history", &reads, true))
	tk.Register(countingFuncTool("send", &writes, false))
	m := &captureToolsModel{responses: []*schema.Message{toolCallsMessage("history", "send"), schema.AssistantMessage("done")}}
	var canRead atomic.Bool
	a := agent_v2.NewBasicAgent(agent_v2.WithName("check"), agent_v2.WithToolkit(tk), agent_v2.WithModel(m), agent_v2.WithApprovalMode(agent_v2.ApprovalAskWrites),
		agent_v2.WithToolAccess(func(ctx context.Context, name string, op agent_v2.ToolAccessAction) bool {
			return name != "history" || op != agent_v2.ToolReplay || canRead.Load()
		}))
	ctx := compose_v2.WithCheckpointerCtx(t.Context(), compose_v2.NewInMemoryCheckpointer())
	s := agent_v2.NewRunSession()
	_, err := a.Run(ctx, s, schema.UserMessage("汇总"))
	ie, ok := compose_v2.IsInterrupt(err)
	if !ok || reads.Load() != 1 || writes.Load() != 0 {
		t.Fatalf("预期先读后挂起 %v", err)
	}
	answer := agent_v2.WithResumeUserInputs(map[string]*schema.Message{ie.Query.InterruptID: schema.UserMessage("approve")})
	_, err = a.Resume(ctx, s.RunID, answer)
	if !errors.Is(err, agent_v2.ErrToolReplayDenied) || len(m.inputs) != 1 || writes.Load() != 0 || reads.Load() != 1 {
		t.Fatalf("重放越权 %v 读 %d 写 %d", err, reads.Load(), writes.Load())
	}
	canRead.Store(true)
	_, err = a.Resume(ctx, s.RunID, answer)
	if err != nil || len(m.inputs) != 2 || toolResultTexts(m.inputs[1])["tc_history0"] != "ran_history" || reads.Load() != 1 || writes.Load() != 1 {
		t.Fatalf("恢复重放失败 %v 读 %d 写 %d", err, reads.Load(), writes.Load())
	}
}

func TestToolAccessRestrictsDeferredSearch(t *testing.T) {
	ct := &countingTools{}
	m := &captureToolsModel{responses: []*schema.Message{catalogSearch("find", "account"), callTool("bad", "delete_account"), callTool("ok", "lookup"), schema.AssistantMessage("done")}}
	a := agent_v2.NewBasicAgent(agent_v2.WithName("search"), agent_v2.WithModel(m), agent_v2.WithToolkit(ct.toolkit()),
		agent_v2.WithToolAccess(func(_ context.Context, name string, op agent_v2.ToolAccessAction) bool {
			return name != "delete_account"
		}),
		agent_v2.WithToolSearch(&agent_v2.ToolSearchConfig{Enabled: true, Deferred: func(tool.Tool) bool { return true }, Retriever: func(_ context.Context, _ string, c []tool.Tool) []string {
			if len(c) != 1 || c[0].Name() != "lookup" {
				t.Error("检索器看到了撤下的工具")
			}
			return []string{"delete_account", "lookup"}
		}}))
	_, err := a.Run(t.Context(), agent_v2.NewRunSession(), schema.UserMessage("查一下"))
	if err != nil || ct.deletes.Load() != 0 || ct.lookups.Load() != 1 || len(m.inputs) != 4 || strings.Contains(toolResultTexts(m.inputs[1])["find"], "delete_account") {
		t.Fatalf("检索结果越权 %v %v", err, m.bound)
	}
}

// 中间件第一次取得回执后提问，恢复时在批次预检之后、实际读取之前撤权。
func TestToolAccessRecheckAtRecordedEndpoint(t *testing.T) {
	var revoked atomic.Bool
	var attempts, writes atomic.Int32
	tk := tool.NewToolkit()
	tk.Register(countingFuncTool("send", &writes, false))
	m := &captureToolsModel{responses: []*schema.Message{toolCallsMessage("send"), schema.AssistantMessage("done")}}
	a := agent_v2.NewBasicAgent(agent_v2.WithName("delivery"), agent_v2.WithModel(m), agent_v2.WithToolkit(tk),
		agent_v2.WithToolAccess(func(_ context.Context, name string, op agent_v2.ToolAccessAction) bool {
			return op != agent_v2.ToolReplay || !revoked.Load()
		}),
		agent_v2.WithToolMiddleware(func(next agent_v2.ToolEndpoint) agent_v2.ToolEndpoint {
			return func(c context.Context, n string, args map[string]any) (*tool.Result, error) {
				if attempts.Add(1) == 2 {
					revoked.Store(true)
				}
				return confirmAfterNext(next)(c, n, args)
			}
		}))
	ctx := compose_v2.WithCheckpointerCtx(t.Context(), compose_v2.NewInMemoryCheckpointer())
	s := agent_v2.NewRunSession()
	_, err := a.Run(ctx, s, schema.UserMessage("派件"))
	ie, ok := compose_v2.IsInterrupt(err)
	if !ok || writes.Load() != 1 {
		t.Fatalf("未在工具执行后停下 %v", err)
	}
	answer := agent_v2.WithResumeUserInputs(map[string]*schema.Message{ie.Query.InterruptID: schema.UserMessage("是")})
	_, err = a.Resume(ctx, s.RunID, answer)
	if !errors.Is(err, agent_v2.ErrToolReplayDenied) || len(m.inputs) != 1 {
		t.Fatalf("泄漏旧回执 %v，模型调用 %d", err, len(m.inputs))
	}
	revoked.Store(false)
	_, err = a.Resume(ctx, s.RunID, answer)
	if err != nil || len(m.inputs) != 2 || toolResultTexts(m.inputs[1])["tc_send0"] != "ran_send/是" || writes.Load() != 1 {
		t.Fatalf("未正确恢复 %v 写入 %d", err, writes.Load())
	}
}

func TestToolAccessRevokedDuringSearch(t *testing.T) {
	var revoked atomic.Bool
	ct := &countingTools{}
	m := &captureToolsModel{responses: []*schema.Message{catalogSearch("find", "account"), callTool("ok", "lookup"), schema.AssistantMessage("done")}}
	a := agent_v2.NewBasicAgent(agent_v2.WithName("dynamic"), agent_v2.WithModel(m), agent_v2.WithToolkit(ct.toolkit()),
		agent_v2.WithToolAccess(func(_ context.Context, name string, op agent_v2.ToolAccessAction) bool {
			return name != "delete_account" || !revoked.Load()
		}),
		agent_v2.WithToolSearch(&agent_v2.ToolSearchConfig{Enabled: true, MaxRevealed: 1, Deferred: func(tool.Tool) bool { return true }, Retriever: func(_ context.Context, _ string, c []tool.Tool) []string {
			if len(c) != 2 {
				t.Errorf("候选数 %d", len(c))
			}
			revoked.Store(true)
			return []string{"delete_account", "lookup"}
		}}))
	_, err := a.Run(t.Context(), agent_v2.NewRunSession(), schema.UserMessage("查询"))
	if err != nil || ct.lookups.Load() != 1 || len(m.inputs) != 3 || strings.Contains(toolResultTexts(m.inputs[1])["find"], "delete_account") {
		t.Fatalf("撤权工具仍披露或占额 %v %v", err, m.bound)
	}
}
