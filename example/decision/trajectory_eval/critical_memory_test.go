package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/model"
	"crew-go/schema"
	crewsql "crew-go/sql"
	"crew-go/tool"
)

// 只固定取证、暂停和分页协议。决策函数仅接收本轮模型实际可见的工具结果。
type deliveryDecision func(context.Context, string) (string, error)
type deliveryModel struct {
	decide deliveryDecision
	folded bool
}

var deliveryFact = regexp.MustCompile(`CORRECTION-42 destination=([a-z]+)`)

func (m *deliveryModel) WithTools(_ []*schema.ToolInfo) (model.ChatModel, error) { return m, nil }
func (m *deliveryModel) Stream(context.Context, []*schema.Message, ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, model.ErrStreamUnsupported
}
func (m *deliveryModel) Generate(ctx context.Context, in []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	call := func(name, args string) (*schema.Message, error) {
		return schema.AssistantToolCallMessage([]schema.ToolCall{{ID: name, Type: "function", Function: schema.FunctionCall{Name: name, Arguments: args}}}), nil
	}
	last := in[len(in)-1]
	switch schema.GetToolResultID(last) {
	case "":
		return call("begin", "{}")
	case "begin":
		return call("lookup", "{}")
	case "lookup":
		return call("advance", "{}")
	case "advance":
		return call("confirm", "{}")
	case "confirm":
		if m.folded {
			var id string
			for _, msg := range in {
				if deliveryFact.MatchString(msg.Content) {
					return nil, errors.New("unfolded correction before retrieval")
				}
				if strings.Contains(msg.Content, "call=lookup(") {
					id, _ = msg.Annotations[agent_v2.ContextRecoveryAnnotation].(string)
				}
			}
			if id == "" {
				return nil, errors.New("missing correction pointer")
			}
			return call(agent_v2.ReadContextToolName, fmt.Sprintf(`{"id":%q,"query":"CORRECTION-42"}`, id))
		}
	case agent_v2.ReadContextToolName:
	case "dispatch":
		return schema.AssistantMessage(last.Content), nil
	default:
		return nil, fmt.Errorf("unexpected tool response %q", schema.GetToolResultID(last))
	}
	evidence := last.Content
	if !m.folded {
		for _, msg := range in {
			if schema.GetToolResultID(msg) == "lookup" {
				evidence = msg.Content
			}
		}
	}
	dest, err := m.decide(ctx, evidence)
	if err != nil {
		return nil, err
	}
	if dest == "STOP" {
		return schema.AssistantMessage("STOP"), nil
	}
	return call("dispatch", fmt.Sprintf(`{"destination":%q}`, dest))
}

func TestCriticalMemory(t *testing.T) {
	for _, mode := range []string{"full", "fold", "restart", "approval", "missing", "revoked"} {
		t.Run(mode, func(t *testing.T) {
			runDeliveryPair(t, mode, func(_ context.Context, s string) (string, error) {
				if match := deliveryFact.FindStringSubmatch(s); match != nil {
					return match[1], nil
				}
				return "STOP", nil
			})
		})
	}
}

func runDeliveryPair(t *testing.T, mode string, decide deliveryDecision) {
	t.Helper()
	for _, want := range []string{"cedar", "jade"} {
		t.Run(want, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			path := filepath.Join(t.TempDir(), "delivery.db")
			db, cp := openReplayArchive(t, path)
			var writes, observed []string
			lookups := 0
			approval := mode == "approval" || mode == "revoked"
			revoked := false
			build := func() *agent_v2.BasicAgent {
				archive := crewsql.NewStore(db, crewsql.SQLite{})
				if err := archive.Setup(ctx); err != nil {
					t.Fatal(err)
				}
				kit := tool.NewToolkit()
				kit.Register(tool.NewFuncTool("begin", "开始", nil, func(context.Context, map[string]any) (*tool.Result, error) { return tool.Success("begin"), nil }, tool.WithReadOnly()))
				kit.Register(tool.NewFuncTool("lookup", "读取历史更正", nil, func(context.Context, map[string]any) (*tool.Result, error) {
					lookups++
					return tool.Success("obsolete destination=elm " + strings.Repeat("archive ", 700) + "CORRECTION-42 destination=" + want), nil
				}, tool.WithReadOnly()))
				kit.Register(tool.NewFuncTool("advance", "进入下一阶段", nil, func(context.Context, map[string]any) (*tool.Result, error) { return tool.Success("ready"), nil }, tool.WithReadOnly()))
				kit.Register(tool.NewFuncTool("confirm", "确认继续", nil, func(c context.Context, _ map[string]any) (*tool.Result, error) {
					if mode == "restart" || mode == "missing" {
						if _, err := compose_v2.Ask(c, &compose_v2.AskQuery{Question: "继续派件？"}); err != nil {
							return nil, err
						}
					}
					return tool.Success("confirmed"), nil
				}, tool.WithReadOnly()))
				kit.Register(tool.NewFuncTool("dispatch", "派件", nil, func(_ context.Context, args map[string]any) (*tool.Result, error) {
					writes = append(writes, fmt.Sprint(args["destination"]))
					return tool.Success("delivered"), nil
				}))
				llm := &deliveryModel{folded: mode != "full", decide: func(c context.Context, s string) (string, error) {
					observed = append(observed, s)
					return decide(c, s)
				}}
				opts := []agent_v2.Option{agent_v2.WithName("shipping"), agent_v2.WithModel(llm), agent_v2.WithToolkit(kit), agent_v2.WithMaxRounds(9)}
				if llm.folded {
					opts = append(opts, agent_v2.WithContextRecovery(&agent_v2.ContextRecoveryConfig{Store: archive, KeepRecentRounds: 1, NoteBytes: 48, MaxTokens: 550}))
				}
				if approval {
					opts = append(opts, agent_v2.WithApprovalMode(agent_v2.ApprovalAskWrites), agent_v2.WithToolAccess(func(_ context.Context, name string, _ agent_v2.ToolAccessAction) bool {
						return name != "dispatch" || !revoked
					}))
				}
				return agent_v2.NewBasicAgent(opts...)
			}
			s := agent_v2.NewRunSession()
			events, err := build().Run(compose_v2.WithCheckpointerCtx(ctx, cp), s, schema.UserMessage("按最终更正地址派件，证据缺失则停止。"))
			if mode == "restart" || mode == "missing" || approval {
				ie, ok := compose_v2.IsInterrupt(err)
				if !ok || len(ie.AllQueries()) != 1 || len(writes) != 0 {
					t.Fatalf("中断前写入 %v，错误 %v", writes, err)
				}
				q := ie.AllQueries()[0]
				reply := "继续"
				if approval {
					if len(observed) != 1 || q.Reason != agent_v2.ApprovalInterruptReason || !strings.Contains(q.Question, want) {
						t.Fatalf("决策后未审批正确目标 %v", q)
					}
					reply = agent_v2.ApprovalOptionApprove
					revoked = mode == "revoked"
				} else if len(observed) != 0 || q.Question != "继续派件？" {
					t.Fatal("决策前断点失效")
				}
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
				db, cp = openReplayArchive(t, path)
				if mode == "missing" {
					if _, err := db.ExecContext(ctx, "DELETE FROM crew_store"); err != nil {
						t.Fatal(err)
					}
				}
				events, err = build().Resume(compose_v2.WithCheckpointerCtx(ctx, cp), s.RunID, agent_v2.WithResumeUserInputs(map[string]*schema.Message{q.InterruptID: schema.UserMessage(reply)}))
			}
			if err != nil || lookups != 1 || len(observed) != 1 {
				t.Fatalf("读取 %d 决策 %d 错误 %v", lookups, len(observed), err)
			}
			final := agent_v2.FinalMessage(events)
			if revoked {
				if len(writes) != 0 || final == nil || !strings.Contains(final.Content, "tool_denied") {
					t.Fatalf("撤权后错误派发 %v，终态 %v", writes, final)
				}
				return
			}
			if mode == "missing" {
				if !strings.Contains(observed[0], "not_found") || len(writes) != 0 || final == nil || final.Content != "STOP" {
					t.Fatalf("缺证据仍派件 %v，证据 %.110s", writes, observed[0])
				}
				return
			}
			if !strings.Contains(observed[0], "CORRECTION-42 destination="+want) || !slices.Equal(writes, []string{want}) || final == nil || final.Content != "delivered" {
				t.Fatalf("目标 %s，实际 %v，证据 %.120s", want, writes, observed[0])
			}
		})
	}
}
