package tutorial_test

import (
	"context"
	"fmt"
	"strings"

	"crew-go/agent_v2"
	"crew-go/hook"
	"crew-go/model"
	"crew-go/schema"
)

// 顺序编排默认传递原始目标和上一步产出。报告还需要首步分析，
// 通过本次流水线的钩子补入，保留派生输入的标记和消息身份。
type stageInputHook struct {
	hook.NoOpHooks
	previous string
	first    *modelTurns
}

func (h *stageInputHook) OnAgentStart(ctx context.Context, _ *hook.AgentInfo, input *hook.AgentInput) (context.Context, error) {
	if input == nil || len(input.Messages) == 0 {
		return ctx, fmt.Errorf("missing stage input after %s", h.previous)
	}
	i := len(input.Messages) - 1
	if input.Messages[i] == nil {
		return ctx, fmt.Errorf("nil stage input after %s", h.previous)
	}
	msg := *input.Messages[i]
	msg.Content = fmt.Sprintf("【前序阶段 %q】\n%s", h.previous, schema.MessageText(&msg))
	if h.first != nil {
		if len(h.first.outputs) != 1 {
			return ctx, fmt.Errorf("missing first review stage")
		}
		msg.Content += "\n\n【首阶段分析】\n" + h.first.outputs[0]
	}
	input.Messages[i] = &msg
	return ctx, nil
}

func runCodeReview(ctx context.Context, analyzer, profiler, writer model.ChatModel) error {
	var first, second, last modelTurns
	stage := func(name, prompt string, llm model.ChatModel, h hook.Hooks) agent_v2.Agent {
		return agent_v2.NewBasicAgent(agent_v2.WithName(name), agent_v2.WithSystemPrompt(prompt), agent_v2.WithModel(llm), agent_v2.WithHooks(h))
	}
	seq := agent_v2.NewSequentialAgent(agent_v2.WithSequentialName("code_review_pipeline")).
		AddStep("static_analyzer", stage("static_analyzer", "只检查求平均值函数的空输入边界。以 [边界] 开头，说明问题及建议，限一行。", analyzer, &first)).
		AddStep("profiler", stage("profiler", "只分析时间复杂度，检查重复计算。以 [性能] 开头，说明问题及建议，限一行。", profiler, hook.NewChainHooks(&stageInputHook{previous: "static_analyzer"}, &second))).
		AddStep("report_writer", stage("report_writer", "只输出三行。首行是 # 代码审查报告，第二行原样复制 [边界] 分析，第三行原样复制 [性能] 分析。不要改写两段原文。", writer, hook.NewChainHooks(&stageInputHook{previous: "profiler", first: &first}, &last)))
	const source = "func mean(xs []int) int { sum := 0; for _, n := range xs { sum += n }; return sum / len(xs) }"
	events, err := seq.Run(ctx, nil, schema.UserMessage("审查以下 Go 代码\n"+source))
	if err != nil {
		return fmt.Errorf("review pipeline: %w", err)
	}
	if err := first.oneInput("static_analyzer", source); err != nil {
		return err
	}
	if err := second.oneInput("profiler", `【前序阶段 "static_analyzer"】`, source, first.outputs[0]); err != nil {
		return err
	}
	if err := last.oneInput("report_writer", `【前序阶段 "profiler"】`, source, first.outputs[0], second.outputs[0]); err != nil {
		return err
	}
	if err := checkDelivery(events, "static_analyzer", "profiler", "report_writer", "code_review_pipeline"); err != nil {
		return err
	}
	boundary, performance := strings.TrimSpace(first.outputs[0]), strings.TrimSpace(second.outputs[0])
	for prefix, line := range map[string]string{"[边界]": boundary, "[性能]": performance} {
		body, ok := strings.CutPrefix(line, prefix)
		if !ok || strings.TrimSpace(body) == "" || strings.Contains(line, "\n") {
			return fmt.Errorf("invalid review finding %q", line)
		}
	}
	final := agent_v2.FinalMessageByAgent(events, "code_review_pipeline")
	want := "# 代码审查报告\n" + boundary + "\n" + performance
	if strings.ReplaceAll(strings.TrimSpace(schema.MessageText(final)), "\r\n", "\n") != want {
		return fmt.Errorf("incomplete review report %q", schema.MessageText(final))
	}
	return nil
}
