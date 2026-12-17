package tutorial_test

// ──────────────────────────────────────────────────────────────────
// 9. GraphAgent（进阶）— 自定义图编排 + 节点内调真 LLM sub-agent
//
// 补 adv 系列缺口：此前 9 编排只有 GraphAgent 没有真 LLM integration 测试
//（本地用例复用同一张图，在模型入口检查 prepare 节点写入的内容）。
//
// 拓扑：prepare（确定性节点，拼指令）→ answer（节点内经 RunSubAgent 调真 LLM BasicAgent，
// CLAUDE.md "GraphAgent 提示"的用户自定义 NodeFunc 调子 agent 范式）→
// OutputReader 抽终答。断言用确定性锚：prepare 节点真跑（指令进了 LLM 输入）+
// 终答含强制前缀 ANSWER: + 含确定性事实（2+3=5）。
// ──────────────────────────────────────────────────────────────────

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/model"
	"crew-go/schema"
)

func TestAdv_09_GraphAgent_Mock(t *testing.T) {
	llm := &stubModel{reply: func(_ string, user string, _ []*schema.Message) *schema.Message {
		if !strings.Contains(user, "请只用一句话回答") || !strings.Contains(user, "2 加 3") {
			t.Errorf("子 agent 没有收到 prepare 节点包装的问题：%q", user)
		}
		return schema.AssistantMessage("ANSWER: 5")
	}}
	if err := runGraphQuestion(t, llm); err != nil {
		t.Fatal(err)
	}
	if llm.calls != 1 {
		t.Fatalf("子 agent 调用了模型 %d 次", llm.calls)
	}
}

func TestAdv_09_GraphAgent_WrongResult_Mock(t *testing.T) {
	for _, wrong := range []string{"ANSWER: 15", "ANSWER: 5.1"} {
		llm := &stubModel{reply: func(_ string, _ string, _ []*schema.Message) *schema.Message {
			return schema.AssistantMessage(wrong)
		}}
		if err := runGraphQuestion(t, llm); err == nil || llm.calls != 1 {
			t.Fatalf("错误答案 %q，模型调用 %d 次，判分错误 %v", wrong, llm.calls, err)
		}
	}
}

func runGraphQuestion(t *testing.T, llm model.ChatModel) error {
	t.Helper()

	// 节点内被调的真 LLM sub-agent：强制锚定输出格式
	var turns modelTurns
	answerer := agent_v2.NewBasicAgent(
		agent_v2.WithHooks(&turns),
		agent_v2.WithName("graph_answerer"),
		agent_v2.WithSystemPrompt(`回答用户问题。回答必须以 "ANSWER: " 开头（大写、半角冒号、一个空格），后接计算得出的整数，不要单位或解释。`),
		agent_v2.WithModel(llm),
	)

	inputCh := compose_v2.LastValue[*schema.Message]("__adv09_input__")
	promptCh := compose_v2.LastValue[*schema.Message]("__adv09_prompt__")
	outputCh := compose_v2.LastValue[*schema.Message]("__adv09_output__")

	bld := compose_v2.NewBuilder()
	compose_v2.WithChannel(bld, inputCh)
	compose_v2.WithChannel(bld, promptCh)
	compose_v2.WithChannel(bld, outputCh)

	// prepare：确定性变换——把用户输入包成带约束的指令（验证图数据流真经过此节点）
	bld.AddNode("prepare", func(_ context.Context, chs compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		in, _ := compose_v2.Get(chs, inputCh)
		wrapped := schema.UserMessage("请只用一句话回答下面的问题，并在答案里写出计算结果数字：" + in.Content)
		return []compose_v2.ChannelWrite{compose_v2.Write(promptCh, wrapped)}, nil
	})
	// answer：节点内调真 LLM sub-agent。走 RunSubAgent——它给子 agent 一个自己的存档槽、让它属于
	// 这张图的任务（续跑续得上）。别写 answerer.Run(ctx, NewRunSession(), ...)：新 session 不属于所在
	// 的任务，入口直接拒（要开独立任务得先 agent_v2.DetachTask(ctx)）。
	bld.AddNode("answer", func(ctx context.Context, chs compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		prompt, _ := compose_v2.Get(chs, promptCh)
		events, err := agent_v2.RunSubAgent(ctx, "answer", answerer, prompt)
		if err != nil {
			return nil, err
		}
		final := agent_v2.FinalMessageByAgent(events, "graph_answerer")
		if final == nil || final.Role != schema.RoleAssistant {
			return nil, fmt.Errorf("missing graph answerer response")
		}
		return []compose_v2.ChannelWrite{compose_v2.Write(outputCh, final)}, nil
	})
	bld.AddEdge(compose_v2.StartNode, "prepare")
	bld.AddEdge("prepare", "answer")
	bld.AddEdge("answer", compose_v2.EndNode)
	g, err := bld.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	ga := agent_v2.NewGraphAgent(g,
		agent_v2.WithGraphAgentName("adv09_graph"),
		agent_v2.WithGraphInputWriter(func(input *schema.Message) []compose_v2.ChannelWrite {
			return []compose_v2.ChannelWrite{compose_v2.Write(inputCh, input)}
		}),
		agent_v2.WithGraphOutputReader(func(chs compose_v2.Channels) *schema.Message {
			out, _ := compose_v2.Get(chs, outputCh)
			return out
		}),
	)

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	events, err := ga.Run(ctx, agent_v2.NewRunSession(), schema.UserMessage("2 加 3 等于几？"))
	if err != nil {
		return fmt.Errorf("graph run: %w", err)
	}
	if err := turns.oneInput("graph_answerer", "请只用一句话回答下面的问题，并在答案里写出计算结果数字：2 加 3 等于几？"); err != nil {
		return err
	}
	final := agent_v2.FinalMessageByAgent(events, "adv09_graph")
	if final == nil || final.Role != schema.RoleAssistant || schema.MessageText(final) != turns.outputs[0] {
		return fmt.Errorf("graph did not deliver answerer output")
	}
	t.Logf("=== [GraphAgent 终答] ===\n%s", final.Content)

	// 对最终交付的完整算式结果判分，避免其他整数或小数也含数字 5。
	if strings.TrimRight(schema.MessageText(final), " \t\r\n") != "ANSWER: 5" {
		return fmt.Errorf("需要 ANSWER: 前缀和正确的整数结果，收到 %q", final.Content)
	}
	return nil
}

func TestGraphRejectsUserEcho(t *testing.T) {
	llm := toolScenario(schema.UserMessage("ANSWER: 5"))
	if err := runGraphQuestion(t, llm); err == nil || !strings.Contains(err.Error(), "missing assistant response") || llm.calls != 1 {
		t.Fatalf("用户回显未被正确拒绝，调用 %d 次，错误 %v", llm.calls, err)
	}
}
