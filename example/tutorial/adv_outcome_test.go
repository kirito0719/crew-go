package tutorial_test

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"testing"

	"crew-go/agent_v2"
	"crew-go/schema"
)

// 这两条示例链路由指定成员交付终答。只看退出事件，忽略 chunk 和过程消息。
func checkDelivery(events []*agent_v2.AgentEvent, path ...string) error {
	var exits []string
	for _, ev := range events {
		if ev != nil && ev.Action != nil && ev.Action.Exit {
			exits = append(exits, ev.AgentName)
		}
	}
	if len(path) < 2 || !slices.Equal(exits, path) {
		return fmt.Errorf("exit path %v, want %v", exits, path)
	}
	member := agent_v2.FinalMessageByAgent(events, path[len(path)-2])
	final := agent_v2.FinalMessageByAgent(events, path[len(path)-1])
	if member == nil || final == nil || member.Role != schema.RoleAssistant || final.Role != schema.RoleAssistant {
		return fmt.Errorf("missing assistant output from %q or %q", path[len(path)-2], path[len(path)-1])
	}
	if strings.TrimSpace(schema.MessageText(member)) == "" || schema.MessageText(member) != schema.MessageText(final) {
		return fmt.Errorf("final message does not match %q output", path[len(path)-2])
	}
	return nil
}

func checkTriage(events []*agent_v2.AgentEvent) error {
	if err := checkDelivery(events, "reception", "triage", "emergency", "hospital_triage"); err != nil {
		return err
	}
	text := strings.TrimSpace(schema.MessageText(agent_v2.FinalMessageByAgent(events, "hospital_triage")))
	if text != "急诊科已接收" {
		return fmt.Errorf("unexpected department receipt %q", text)
	}
	return nil
}

func TestDeliveryRejectsWrongMember(t *testing.T) {
	exit := func(name string) *agent_v2.AgentEvent {
		return agent_v2.NewExitEvent(name, schema.AssistantMessage("同一份回复"))
	}
	for _, ev := range [][]*agent_v2.AgentEvent{
		{exit("reception"), exit("emergency"), exit("hospital_triage")},
		{exit("reception"), exit("triage"), exit("orthopedics"), exit("hospital_triage")},
		{exit("reception"), exit("triage"), exit("emergency"), agent_v2.NewExitEvent("hospital_triage", schema.AssistantMessage("旧答复"))},
	} {
		if err := checkDelivery(ev, "reception", "triage", "emergency", "hospital_triage"); err == nil {
			t.Fatal("误接受跳过分诊、错误科室或错误终答")
		}
	}
	echo := schema.UserMessage("原始输入")
	if err := checkDelivery([]*agent_v2.AgentEvent{agent_v2.NewExitEvent("database", echo), agent_v2.NewExitEvent("tech_support_router", echo)}, "database", "tech_support_router"); err == nil {
		t.Fatal("把输入回显误判为专家答复")
	}
	if err := checkDelivery([]*agent_v2.AgentEvent{exit("network"), exit("tech_support_router")}, "database", "tech_support_router"); err == nil {
		t.Fatal("误接受其他专家的同文答复")
	}
}

func translationLabels() map[string]string {
	return map[string]string{"translate_en": "🇬🇧 英文", "translate_ja": "🇯🇵 日文", "translate_de": "🇩🇪 德文"}
}

// 合并前核对分支身份和实际产出，不依赖完成顺序或 Markdown 标记数量。
func mergeTranslations(_ context.Context, results []agent_v2.ParallelBranchResult) (*schema.Message, error) {
	labels := translationLabels()
	var sb strings.Builder
	sb.WriteString("## 多语言版本\n\n")
	for _, r := range results {
		label, ok := labels[r.Name]
		if !ok {
			return nil, fmt.Errorf("duplicate or unknown translator %q", r.Name)
		}
		text := strings.TrimSpace(schema.MessageText(r.Output))
		if text == "" {
			return nil, fmt.Errorf("empty translation from %q", r.Name)
		}
		delete(labels, r.Name)
		fmt.Fprintf(&sb, "**%s**：\n%s\n\n", label, text)
	}
	if len(labels) > 0 {
		return nil, fmt.Errorf("missing translations %v", labels)
	}
	return schema.AssistantMessage(sb.String()), nil
}

// 避免父级没有交付时把最后完成的单个分支当成合并结果。
func checkTranslations(events []*agent_v2.AgentEvent) error {
	out := agent_v2.FinalMessageByAgent(events, "multilang_translator")
	if out == nil || out.Role != schema.RoleAssistant {
		return fmt.Errorf("missing merged translation")
	}
	for name, label := range translationLabels() {
		branch := agent_v2.FinalMessageByAgent(events, name)
		text := strings.TrimSpace(schema.MessageText(branch))
		if text == "" || branch.Role != schema.RoleAssistant || !strings.Contains(schema.MessageText(out), "**"+label+"**：\n"+text+"\n\n") {
			return fmt.Errorf("missing translation from %q in final answer", name)
		}
	}
	return nil
}

func TestTranslationBranches(t *testing.T) {
	en := agent_v2.ParallelBranchResult{Name: "translate_en", Output: schema.AssistantMessage("AI")}
	ja := agent_v2.ParallelBranchResult{Name: "translate_ja", Output: schema.AssistantMessage("人工知能")}
	de := agent_v2.ParallelBranchResult{Name: "translate_de", Output: schema.AssistantMessage("KI")}
	merged, err := mergeTranslations(t.Context(), []agent_v2.ParallelBranchResult{de, en, ja})
	if err != nil {
		t.Fatal(err)
	}
	events := []*agent_v2.AgentEvent{agent_v2.NewExitEvent(en.Name, en.Output), agent_v2.NewExitEvent(ja.Name, ja.Output), agent_v2.NewExitEvent(de.Name, de.Output)}
	if err := checkTranslations(events); err == nil {
		t.Fatal("缺少父级合并结果")
	}
	if err := checkTranslations(append(events, agent_v2.NewExitEvent("multilang_translator", de.Output))); err == nil {
		t.Fatal("误接受单个分支")
	}
	if err := checkTranslations(append(events, agent_v2.NewExitEvent("multilang_translator", merged))); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]agent_v2.ParallelBranchResult{{en}, {en, en, de}, {en, ja, {Name: de.Name}}, {en, ja, {Name: de.Name, Output: schema.AssistantMessage("  ")}}} {
		if _, err := mergeTranslations(t.Context(), bad); err == nil {
			t.Fatal("误接受缺失、重复或空译文")
		}
	}
}

// 只接受末行的完整十进制评分。缺少正文或分数越界时不能据此结束循环。
func qualityScore(output *schema.Message) (int, error) {
	text := strings.TrimSpace(schema.MessageText(output))
	end := strings.LastIndexByte(text, '\n')
	if end <= 0 || strings.Contains(text[:end], "QUALITY:") {
		return 0, fmt.Errorf("missing code or score line")
	}
	raw, ok := strings.CutPrefix(strings.TrimSpace(text[end+1:]), "QUALITY:")
	raw = strings.TrimSpace(raw)
	n, err := strconv.Atoi(raw)
	if !ok || err != nil || n < 1 || n > 10 || strconv.Itoa(n) != raw {
		return 0, fmt.Errorf("invalid quality score %q", text[end+1:])
	}
	// 本题只检查 sum 的语法和非空函数体，不执行模型返回的代码。
	_, after, ok := strings.Cut(text[:end], "```go")
	code, _, closed := strings.Cut(after, "```")
	if !ok || !closed {
		return 0, fmt.Errorf("missing Go code block")
	}
	file, err := parser.ParseFile(token.NewFileSet(), "sum.go", "package example\n"+code, 0)
	if err != nil {
		return 0, fmt.Errorf("parse Go code: %w", err)
	}
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "sum" && fn.Body != nil && len(fn.Body.List) > 0 {
			return n, nil
		}
	}
	return 0, fmt.Errorf("missing sum implementation")
}

func TestQualityScore(t *testing.T) {
	const code = "```go\nfunc sum(nums []int) int {return 0}\n```\n"
	for _, s := range []string{
		"", "QUALITY:8", "QUALITY:3\nQUALITY:10",
		"```go\n```\nQUALITY:9", "```go\nfunc sum(){}\n```\nQUALITY:9", "```go\nfunc sum(}\n```\nQUALITY:9",
		code + "QUALITY:3\nQUALITY:10", code + "QUALITY:0", code + "QUALITY:11",
		code + "QUALITY:99x", code + "QUALITY:7.5", code + "QUALITY:7\n附注",
	} {
		if _, err := qualityScore(schema.AssistantMessage(s)); err == nil {
			t.Errorf("误接受 %q", s)
		}
	}
	for _, n := range []int{1, 7, 10} {
		if got, err := qualityScore(schema.AssistantMessage(fmt.Sprintf("%s\r\nQUALITY: %d\n", code, n))); err != nil || got != n {
			t.Errorf("分数 %d 得到 %d, %v", n, got, err)
		}
	}
}
