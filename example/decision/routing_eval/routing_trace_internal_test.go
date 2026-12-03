package main

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"crew-go/internal/evalreport"
	"crew-go/model"
	"crew-go/schema"
)

// 用真实分类器输入决定返回值，以便观测候选顺序、实际派发和统一报告之间的关系。
type firstChoiceModel struct {
	raw  string
	seen []string
}

func (m *firstChoiceModel) WithTools([]*schema.ToolInfo) (model.ChatModel, error) { return m, nil }
func (m *firstChoiceModel) Stream(context.Context, []*schema.Message, ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, model.ErrStreamUnsupported
}
func (m *firstChoiceModel) Generate(_ context.Context, msgs []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	text := msgs[len(msgs)-1].Content
	first := ""
	for _, line := range strings.Split(text, "\n") {
		if v, ok := strings.CutPrefix(line, "- "); ok {
			first, _, _ = strings.Cut(v, ": ")
			break
		}
	}
	if first == "" {
		return nil, fmt.Errorf("实际送模消息没有候选分支 %q", text)
	}
	m.seen = append(m.seen, first)
	if m.raw != "" {
		return schema.AssistantMessage(m.raw), nil
	}
	return schema.AssistantMessage(first), nil
}

func TestExternalClassifierReplaysOnlyMatchingBranchOrder(t *testing.T) {
	llm := &firstChoiceModel{}
	jb := job{sys: &qwenSystem{modelName: "fixture", chat: llm}, cond: allConditions[0], pass: 1}
	original := evalCase{ID: "a", Tier: externalTierID, ZH: "查订单", Gold: "order", scenario: scenario{Routes: []route{{Name: "order", DescZH: "订单"}, {Name: "refund", DescZH: "退款"}}}}
	reordered := original
	reordered.scenario.Routes = []route{original.scenario.Routes[1], original.scenario.Routes[0]}
	opt := options{outDir: t.TempDir()}
	check := func(c evalCase, pred, source string, wantCalls int) {
		t.Helper()
		got, err := runJob(t.Context(), jb, []evalCase{c}, opt)
		if err != nil {
			t.Fatal(err)
		}
		r := got.Records[c.ID]
		if r.Pred != pred || r.Source != source || len(llm.seen) != wantCalls {
			t.Fatalf("实际预测 %q（%s），送模候选首项 %v；期望 %q（%s），%d 次调用", r.Pred, r.Source, llm.seen, pred, source, wantCalls)
		}
	}
	check(original, "order", "fresh", 1)
	// 强制重跑用单独输出目录，独立确认改变顺序确实会改变送模和真实派发。
	warmDir := opt.outDir
	opt.outDir = t.TempDir()
	check(reordered, "refund", "fresh", 2)
	opt.outDir = warmDir
	check(reordered, "refund", "fresh", 3)
	opt.replay = true
	check(original, "order", "replay", 3)
	check(reordered, "refund", "replay", 3)
}

func TestRoutingTraceRequiresDeclaredBranch(t *testing.T) {
	c := evalCase{ID: "a", Tier: externalTierID, ZH: "查订单", Gold: "refund", scenario: scenario{Routes: []route{{Name: "order", DescZH: "订单"}, {Name: "refund", DescZH: "退款"}}}}
	llm := &firstChoiceModel{}
	jb := job{sys: &qwenSystem{modelName: "fixture", chat: llm}, cond: allConditions[0], pass: 1}
	for _, tc := range []struct{ raw, pred, trace string }{{"order", "order", "1/1"}, {"非候选输出", fallbackBranch, "0/1"}} {
		llm.raw = tc.raw
		r, err := runJob(t.Context(), jb, []evalCase{c}, options{outDir: t.TempDir()})
		if err != nil || r.Records["a"].Pred != tc.pred {
			t.Fatalf("实际派发 %+v %v", r, err)
		}
		report, _, err := routingSummary([]evalCase{c}, []runResult{r}, evalreport.Unpriced())
		if err != nil || !strings.Contains(report, "业务 0/1 · 轨迹 "+tc.trace) {
			t.Fatalf("输出 %s 的业务或轨迹统计错误，实际 %s %v", tc.raw, strings.Split(report, "<details>")[0], err)
		}
	}
}
