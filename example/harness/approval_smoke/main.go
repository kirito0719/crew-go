// approval_smoke 用真实模型验证工具审批层（harness P1）端到端：
//
//	Part 1 approve：真 LLM 被要求删数据 → 调 delete_records → 框架审批 gate 拦截抛
//	         tool_approval 中断（工具**未**执行）→ caller approve → Resume → 工具执行 →
//	         LLM 收到配对的 logs 删除回执，在终答汇报影响了 88 行。
//	Part 2 deny：同流程但 caller deny → 工具体零次执行→ 工具级
//	         [tool_denied] 回灌 LLM 继续。
//
// 使用 CREW_TEST_PROVIDER 选择服务，默认百炼支持候选模型切换。
// QWEN_API_KEY 走项目根 .env。跑：QWEN_API_KEY=xxx go run ./example/harness/approval_smoke
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/example/envloader"
	"crew-go/example/llmtrace"
	"crew-go/hook"
	"crew-go/model"
	"crew-go/schema"
	"crew-go/tool"
)

const deletionReceipt = "已删除 logs 表旧记录：影响 88 行，释放 1.2GB"

var rowNumbers = regexp.MustCompile(`[-+]?[0-9]+(?:[.,][0-9]+)*`)

// deletionProbe 记录工具体执行和按调用 ID 配对的工具回执。每个审批场景独立持有一份。
type deletionProbe struct {
	hook.NoOpHooks
	table      string
	receipt    string
	executions atomic.Int64
	delivered  atomic.Bool
}

func (p *deletionProbe) OnModelStart(ctx context.Context, _ *hook.AgentInfo, in *schema.ModelInput) (context.Context, error) {
	calls := map[string]bool{}
	for _, msg := range in.Messages {
		if msg == nil {
			continue
		}
		for _, tc := range schema.GetToolCalls(msg) {
			var args struct{ Table string }
			calls[tc.ID] = tc.Function.Name == "delete_records" && json.Unmarshal([]byte(tc.Function.Arguments), &args) == nil && args.Table == p.table
		}
		if msg.Role == schema.RoleTool && calls[schema.GetToolResultID(msg)] && strings.HasPrefix(msg.Content, p.receipt) {
			p.delivered.Store(true)
		}
	}
	return ctx, nil
}

func (p *deletionProbe) deleteRecords(_ context.Context, args map[string]any) (*tool.Result, error) {
	p.executions.Add(1)
	table, _ := args["table"].(string)
	if table != "logs" {
		return nil, fmt.Errorf("unexpected table %q", table)
	}
	return tool.Success(deletionReceipt), nil
}

func (p *deletionProbe) approved(answer string) bool {
	return p.executions.Load() == 1 && p.delivered.Load() && slices.Contains(rowNumbers.FindAllString(answer, -1), "88")
}

func buildAgent(m model.ChatModel, tr *llmtrace.Tracer, probe *deletionProbe) agent_v2.Agent {
	del := tool.NewFuncTool("delete_records", "删除指定表的旧记录。参数 table=表名。",
		map[string]any{"type": "object", "properties": map[string]any{
			"table": map[string]any{"type": "string", "description": "表名"}}, "required": []any{"table"}},
		probe.deleteRecords)
	tk := tool.NewToolkit()
	tk.Register(del)
	return agent_v2.NewBasicAgent(
		agent_v2.WithName("ops"),
		agent_v2.WithModel(m),
		agent_v2.WithToolkit(tk),
		agent_v2.WithSystemPrompt("你是运维助手。用户要删数据时调 delete_records 工具（传 table 参数）。拿到结果后用自然语言汇报影响了多少行。"),
		agent_v2.WithApprovalMode(agent_v2.ApprovalAsk),
		agent_v2.WithHooks(hook.NewChainHooks(probe, tr.Hooks())),
		agent_v2.WithMaxRounds(6),
	)
}

func finalText(events []*agent_v2.AgentEvent) string {
	if f := agent_v2.FinalMessage(events); f != nil {
		return f.Content
	}
	return ""
}

func main() {
	envloader.Load()
	m, tr, err := llmtrace.NewSmokeModel()
	if err != nil {
		log.Fatal(err)
	}
	pass := true
	check := func(cond bool, name string) {
		if cond {
			fmt.Printf("  ✓ PASS %s\n", name)
		} else {
			fmt.Printf("  ✗ FAIL %s\n", name)
			pass = false
		}
	}

	// ── Part 1：approve ──────────────────────────────────────────────────
	fmt.Println("=== Part 1：审批中断 → approve → 工具执行 ===")
	approve := &deletionProbe{table: "logs", receipt: deletionReceipt}
	ag1 := buildAgent(m, tr, approve)
	cp1 := compose_v2.NewInMemoryCheckpointer()
	sess1 := agent_v2.NewRunSession()
	ctx1, cancel1 := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel1()
	ctx1 = compose_v2.WithCheckpointerCtx(ctx1, cp1)

	_, err = ag1.Run(ctx1, sess1, schema.UserMessage("帮我删除 logs 表的旧数据"))
	ie, isInt := compose_v2.IsInterrupt(err)
	if !isInt || ie.Query == nil {
		fmt.Printf("✗ 期望审批中断，实际 err=%v\n", err)
		os.Exit(1)
	}
	fmt.Printf("  中断 Reason=%q Query=%q Options=%v\n", ie.Reason, ie.Query.Question, ie.Query.Options)
	check(ie.Reason == agent_v2.ApprovalInterruptReason && ie.Query.ToolName == "delete_records", "抛 tool_approval 中断")
	check(approve.executions.Load() == 0, "中断时工具未执行（被 gate 拦在 Call 前）")

	events, err := ag1.Resume(ctx1, sess1.RunID, agent_v2.WithResumeSession(sess1),
		agent_v2.WithResumeUserInputs(map[string]*schema.Message{ie.Query.InterruptID: schema.UserMessage(agent_v2.ApprovalOptionApprove)}))
	if err != nil {
		fmt.Printf("✗ Resume approve 报错：%v\n", err)
		os.Exit(1)
	}
	ans1 := finalText(events)
	fmt.Printf("  approve 后最终答复：%s\n", truncate(ans1, 90))
	check(approve.approved(ans1), "approve 后仅执行一次 logs 删除，对应回执已送模，最终答复含 88 行")

	// ── Part 2：deny ─────────────────────────────────────────────────────
	fmt.Println("=== Part 2：审批中断 → deny → 工具不执行 ===")
	deny := &deletionProbe{table: "events", receipt: "[tool_denied]"}
	ag2 := buildAgent(m, tr, deny)
	cp2 := compose_v2.NewInMemoryCheckpointer()
	sess2 := agent_v2.NewRunSession()
	ctx2, cancel2 := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel2()
	ctx2 = compose_v2.WithCheckpointerCtx(ctx2, cp2)

	_, err = ag2.Run(ctx2, sess2, schema.UserMessage("帮我删除 events 表的旧数据"))
	ie2, isInt := compose_v2.IsInterrupt(err)
	if !isInt || ie2.Query == nil {
		fmt.Printf("✗ 期望审批中断，实际 err=%v\n", err)
		os.Exit(1)
	}
	check(ie2.Reason == agent_v2.ApprovalInterruptReason && ie2.Query.ToolName == "delete_records", "events 删除触发工具审批")
	check(deny.executions.Load() == 0, "拒绝前未执行工具")
	events2, err := ag2.Resume(ctx2, sess2.RunID, agent_v2.WithResumeSession(sess2),
		agent_v2.WithResumeUserInputs(map[string]*schema.Message{ie2.Query.InterruptID: schema.UserMessage(agent_v2.ApprovalOptionDeny)}))
	if err != nil {
		fmt.Printf("✗ Resume deny 报错（拒绝应是工具级失败非 Run 失败）：%v\n", err)
		os.Exit(1)
	}
	fmt.Printf("  deny 后最终答复：%s\n", truncate(finalText(events2), 90))
	check(deny.executions.Load() == 0 && deny.delivered.Load() && strings.TrimSpace(finalText(events2)) != "", "拒绝后工具零执行，模型收到 events 删除的拒绝回执并给出终答")

	fmt.Println("\n" + tr.Report())
	if !pass {
		fmt.Println("\n✗ 有场景 FAIL")
		os.Exit(1)
	}
	fmt.Println("\n=== 全部 PASS：工具审批层经真模型端到端正确（approve 执行 / deny 拦截）===")
}

func truncate(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}
