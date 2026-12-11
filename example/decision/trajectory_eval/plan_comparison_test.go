package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/model"
	"crew-go/schema"
	"crew-go/tool"
)

type planningLedger struct {
	tools  []string
	models int
	in     int
	out    int
}

// taskPlanner 根据相同的工具证据选择下一步，校验真实 NewLLMPlanner 提供的步骤回执。
type taskPlanner struct {
	ledger *planningLedger
	tools  []*schema.ToolInfo
}

func (p taskPlanner) WithTools(tools []*schema.ToolInfo) (model.ChatModel, error) {
	p.tools = tools
	return p, nil
}

func (p taskPlanner) Stream(context.Context, []*schema.Message, ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, model.ErrStreamUnsupported
}

func (p taskPlanner) Generate(_ context.Context, messages []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	input := messages[len(messages)-1].Content
	name, step := "plan", "primary"
	var result string
	switch {
	case strings.Contains(input, "→ status=ready"):
		name, result = "respond", "status=ready"
	case strings.Contains(input, "→ status=missing"):
		name, result = "respond", "status=missing"
	case strings.Contains(input, "→ status=try-secondary"):
		step = "secondary"
	case !strings.Contains(input, "目标：check inventory"):
		return nil, fmt.Errorf("unexpected planning input: %s", input)
	}
	if !slices.ContainsFunc(p.tools, func(info *schema.ToolInfo) bool { return info.Name == name }) {
		return nil, fmt.Errorf("planner tool %q is unavailable", name)
	}
	var args any
	if name == "plan" {
		refs := []int{}
		if step == "secondary" {
			refs = []int{0}
		}
		args = map[string]any{"steps": []map[string]any{{"description": "Read inventory from the selected warehouse", "sub_agent": step, "depends_on": refs}}}
	} else {
		args = map[string]string{"answer": result}
	}
	data, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	reply := schema.AssistantToolCallMessage([]schema.ToolCall{
		{ID: name, Function: schema.FunctionCall{Name: name, Arguments: string(data)}},
	})
	p.ledger.models++
	p.ledger.in += compose_v2.EstimateMessageTokens(messages)
	p.ledger.out += compose_v2.EstimateMessageTokens([]*schema.Message{reply})
	return reply, nil
}

func TestPlanAndFixedGraphCompareSameTask(t *testing.T) {
	compareInventory(t, nil)
}

func compareInventory(t *testing.T, live model.ChatModel) {
	t.Helper()
	for _, tc := range []struct {
		name, primary, secondary, final string
		steps                           []string
	}{
		{"primary_hit", "status=ready", "status=missing", "status=ready", []string{"primary"}},
		{"secondary_hit", "status=try-secondary", "status=ready", "status=ready", []string{"primary", "secondary"}},
		{"no_inventory", "status=try-secondary", "status=missing", "status=missing", []string{"primary", "secondary"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, strategy := range []string{"fixed", "plan"} {
				t.Run(strategy, func(t *testing.T) {
					metrics := &planningLedger{}
					lookup := tool.NewFuncTool("inventory", "查库存状态", nil,
						func(_ context.Context, args map[string]any) (*tool.Result, error) {
							source, _ := args["source"].(string)
							metrics.tools = append(metrics.tools, source)
							switch source {
							case "primary":
								return tool.Success(tc.primary), nil
							case "secondary":
								return tool.Success(tc.secondary), nil
							default:
								return nil, fmt.Errorf("unknown inventory source %q", source)
							}
						})
					var planner model.ChatModel = taskPlanner{ledger: metrics}
					meter := &incidentTrial{}
					if live != nil {
						planner = trialModel{live, meter}
					}
					agent := inventoryComparisonAgent(t, strategy, planner, lookup)
					ctx, cancel := context.WithTimeout(t.Context(), comparisonTimeout)
					defer cancel()
					start := time.Now()
					events, err := agent.Run(ctx, agent_v2.NewRunSession(), schema.UserMessage(inventoryGoal))
					elapsed := time.Since(start)
					final := agent_v2.FinalMessage(events)
					if err != nil || final == nil || final.Content != tc.final || !slices.Equal(metrics.tools, tc.steps) {
						t.Fatalf("最终产出 %v，工具 %v，错误 %v", final, metrics.tools, err)
					}
					if live != nil {
						got := meter.metrics
						if got.Unknown != 0 || (strategy == "plan" && (got.ModelCalls == 0 || got.Input == 0 || got.Output == 0)) || (strategy == "fixed" && got.ModelCalls != 0) {
							t.Fatalf("模型用量不完整: %+v", got)
						}
						t.Logf("inventory_result status=%s sources=%v model_calls=%d input=%d output=%d elapsed_ms=%d", final.Content, metrics.tools, got.ModelCalls, got.Input, got.Output, elapsed.Milliseconds())
						return
					}
					wantModels := 0
					if strategy == "plan" {
						wantModels = len(tc.steps) + 1
					}
					if metrics.models != wantModels || (wantModels != 0 && (metrics.in == 0 || metrics.out == 0)) {
						t.Fatalf("调用次数和估算 token 不符，实际 %+v", metrics)
					}
					t.Logf("correct=1 tools=%d model_calls=%d estimated_input_tokens=%d estimated_output_tokens=%d elapsed_us=%d",
						len(metrics.tools), metrics.models, metrics.in, metrics.out, elapsed.Microseconds())
				})
			}
		})
	}
}

// 两种编排只在选取数据源的方式上有别。Plan 通过命名执行器选库，步骤描述是自由文本。
const inventoryGoal = "check inventory. Use the primary sub_agent first, with depends_on=[]. Only after its receipt says status=try-secondary, plan a lookup with sub_agent=secondary and depends_on=[0]. Schedule one lookup at a time. As soon as a lookup returns status=ready or status=missing, call respond with answer exactly equal to the full receipt, including the literal prefix status=. The only allowed final strings are status=ready and status=missing."

func inventoryComparisonAgent(t *testing.T, strategy string, planner model.ChatModel, lookup tool.Tool) agent_v2.Agent {
	t.Helper()
	read := func(ctx context.Context, source string) (string, error) {
		r, err := lookup.Call(ctx, map[string]any{"source": source})
		if err != nil {
			return "", err
		}
		if r == nil || !r.Success {
			return "", fmt.Errorf("inventory lookup failed for %q", source)
		}
		text, ok := r.Output.(string)
		if !ok {
			return "", fmt.Errorf("inventory lookup produced no status for %q", source)
		}
		return text, nil
	}
	if strategy == "plan" {
		workers := map[string]agent_v2.Agent{}
		for _, src := range []string{"primary", "secondary"} {
			workers[src] = agent_v2.NewAgentFunc(src, "Look up the "+src+" warehouse", func(ctx context.Context, _ string) (string, error) { return read(ctx, src) })
		}
		return agent_v2.NewPlanAgent(agent_v2.NewLLMPlanner(planner, agent_v2.WithLLMPlannerSubAgents(workers)), agent_v2.WithSubAgents(workers),
			agent_v2.WithExecInputBuilder(func(_ context.Context, _ string, done []agent_v2.ExecutedStep, step agent_v2.PlanStep, refs []int) (*schema.Message, error) {
				if step.SubAgentName == "secondary" && (len(done) != 1 || done[0].Result != "status=try-secondary" || !slices.Equal(refs, []int{0})) {
					return nil, fmt.Errorf("secondary step did not receive the primary evidence")
				}
				return schema.UserMessage(step.Description), nil
			}))
	}
	input, output := compose_v2.LastValue[string]("source"), compose_v2.LastValue[string]("inventory")
	g := compose_v2.NewBuilder().WithName("inventory_fixed")
	compose_v2.WithChannel(g, input)
	compose_v2.WithChannel(g, output)
	for _, src := range []string{"primary", "secondary"} {
		g.AddNode(compose_v2.NodeID(src), func(ctx context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
			text, err := read(ctx, src)
			if err != nil {
				return nil, err
			}
			return []compose_v2.ChannelWrite{compose_v2.Write(output, text)}, nil
		})
	}
	g.AddEdge(compose_v2.StartNode, "primary")
	g.AddConditionalEdge("primary", func(_ context.Context, ch compose_v2.Channels) (compose_v2.NodeID, error) {
		if compose_v2.MustGet(ch, output) == "status=try-secondary" {
			return "secondary", nil
		}
		return compose_v2.EndNode, nil
	})
	g.AddEdge("secondary", compose_v2.EndNode)
	return compileTrialGraph(t, "inventory_fixed", g, input, output)
}
