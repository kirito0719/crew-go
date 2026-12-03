// skill_action_smoke 用真实模型验证 skill action 端到端：
//
//	skill "inventory" 暴露一个 go-func action get_stock（返回指定 SKU 的库存数量
//	237）。真 LLM 被要求查库存 → 自主调 run_skill_action(inventory, get_stock, {sku}) → 框架调
//	SkillBox.RunSkillAction → go-func 跑 → 结果回灌 → LLM 报出 237。
//
// 使用 CREW_TEST_PROVIDER 选择服务，默认百炼支持候选模型切换。
// QWEN_API_KEY 走项目根 .env。跑：QWEN_API_KEY=xxx go run ./example/harness/skill_action_smoke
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
	"crew-go/example/envloader"
	"crew-go/example/llmtrace"
	"crew-go/hook"
	"crew-go/schema"
	"crew-go/skill"
)

const stockSKU = "SKU-7788"
const stockReceipt = "【库存系统】" + stockSKU + " 当前库存 237 件"

var stockNumbers = regexp.MustCompile(`[-+]?[0-9]+(?:[.,][0-9]+)*`)

// stockProbe 分别记录业务 action 的实际成功调用和随后送到模型的配对回执。
type stockProbe struct {
	hook.NoOpHooks
	executions atomic.Int64
	delivered  atomic.Bool
}

func (p *stockProbe) OnModelStart(ctx context.Context, _ *hook.AgentInfo, in *schema.ModelInput) (context.Context, error) {
	calls := map[string]bool{}
	for _, msg := range in.Messages {
		if msg == nil {
			continue
		}
		for _, tc := range schema.GetToolCalls(msg) {
			var args struct {
				Skill  string
				Action string
				Args   struct{ SKU string }
			}
			calls[tc.ID] = tc.Function.Name == agent_v2.RunSkillActionToolName &&
				json.Unmarshal([]byte(tc.Function.Arguments), &args) == nil &&
				args.Skill == "inventory" && args.Action == "get_stock" && args.Args.SKU == stockSKU
		}
		if msg.Role == schema.RoleTool && calls[schema.GetToolResultID(msg)] && msg.Content == stockReceipt {
			p.delivered.Store(true)
		}
	}
	return ctx, nil
}

func (p *stockProbe) passed(answer string) bool {
	return p.executions.Load() > 0 && p.delivered.Load() && slices.Contains(stockNumbers.FindAllString(answer, -1), "237")
}

// buildBox 只为样本商品提供库存，并记录实际执行。
func buildBox(root string, probe *stockProbe) (skill.SkillBox, error) {
	dir := root + "/inventory"
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	md := "---\nname: inventory\ndescription: 商品库存查询\n---\n库存查询助手。\n"
	if err := os.WriteFile(dir+"/SKILL.md", []byte(md), 0o644); err != nil {
		return nil, err
	}
	return skill.NewDefaultSkillBox(root,
		skill.WithSkillActionFunc("inventory",
			skill.SkillActionDescriptor{
				Name:        "get_stock",
				Description: "按 SKU 查询当前库存件数",
				ArgumentsSchema: map[string]any{
					"type":       "object",
					"properties": map[string]any{"sku": map[string]any{"type": "string", "description": "商品 SKU"}},
					"required":   []any{"sku"},
				},
			},
			func(_ context.Context, args map[string]any) (*skill.SkillExecutionResult, error) {
				sku, _ := args["sku"].(string)
				if sku != stockSKU {
					return nil, fmt.Errorf("unknown sku %q", sku)
				}
				probe.executions.Add(1)
				return &skill.SkillExecutionResult{
					Success: true,
					Output:  stockReceipt,
				}, nil
			}))
}

func main() {
	envloader.Load()
	m, tr, err := llmtrace.NewSmokeModel()
	if err != nil {
		log.Fatal(err)
	}
	root, err := os.MkdirTemp("", "skill-action-smoke")
	if err != nil {
		fmt.Printf("✗ temp dir: %v\n", err)
		os.Exit(1)
	}
	defer os.RemoveAll(root)

	probe := &stockProbe{}
	box, err := buildBox(root, probe)
	if err != nil {
		fmt.Printf("✗ build box: %v\n", err)
		os.Exit(1)
	}

	ag := agent_v2.NewBasicAgent(
		agent_v2.WithName("inv_assistant"),
		agent_v2.WithModel(m),
		agent_v2.WithSkills(skill.SkillSource{SkillBox: box}),
		agent_v2.WithSystemPrompt("你是库存助手。用户查商品库存时，**必须调 run_skill_action 工具调 inventory skill 的 get_stock action**（传 sku 参数）拿真实库存数字，**不要自己编造数字**。拿到结果后用自然语言回答用户。"),
		agent_v2.WithHooks(hook.NewChainHooks(probe, tr.Hooks())),
		agent_v2.WithMaxRounds(6),
	)

	fmt.Println("=== skill action 真模型端到端：LLM → run_skill_action → go-func action → 结果回灌 ===")
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	events, err := ag.Run(ctx, agent_v2.NewRunSession(), schema.UserMessage("帮我查一下 SKU-7788 现在有多少库存？"))
	if err != nil {
		fmt.Printf("✗ Run 失败：%v\n", err)
		os.Exit(1)
	}

	answer := ""
	if final := agent_v2.FinalMessage(events); final != nil {
		answer = final.Content
	}
	fmt.Printf("  正确 SKU 实际查询 %d 次，配对的库存结果已送模 %v\n", probe.executions.Load(), probe.delivered.Load())
	fmt.Printf("  最终答案: %s\n", truncate(answer, 100))
	fmt.Println("  " + tr.Report())
	if probe.passed(answer) {
		fmt.Println("=== skill action 真 LLM 端到端通过：指定商品的工具回执与最终库存一致 ===")
		return
	}
	fmt.Println("✗ FAIL：未验证完整的库存查询和最终数量")
	os.Exit(1)
}

func truncate(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}
