package agent_v2_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/hook"
	"crew-go/schema"
)

// 注册名单按原始字节核对。进入存档的实际接手者必须能保持原名，合法的替换字符仍可用。
func TestHandoffResumePreservesSelectedName(t *testing.T) {
	const invalid, valid = "target\xff", "target\ufffd"
	for _, active := range []string{invalid, valid} {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		var names []string
		g, err := agent_v2.NewHandoffAgentBuilder().AddCandidate(invalid).AddCandidate(valid).WithInitial(valid).
			WithStepFn(func(ctx context.Context, _ *schema.Message, name string) (*schema.Message, error) {
				names = append(names, name)
				_, err := compose_v2.Ask(ctx, &compose_v2.AskQuery{Question: "继续？"})
				return schema.AssistantMessage("done"), err
			}).Compile()
		if err != nil {
			t.Fatal(err)
		}
		store := compose_v2.NewInMemoryCheckpointer()
		opts := []compose_v2.RunOption{compose_v2.WithSessionID("handoff"), compose_v2.WithCheckpointer(store),
			compose_v2.WithInitialWrites(compose_v2.Write(agent_v2.HandoffAgentInputChannel(), schema.UserMessage("start")), compose_v2.Write(agent_v2.HandoffAgentActiveChannel(), active))}
		if active == invalid {
			// 进入 step 之前就可能在断点落档。不能把另一个合法接手者写进断点。
			stopErr := compose_v2.Run(ctx, g, compose_v2.NewChannelManager(), append(opts, compose_v2.WithInterruptBefore("step"))...)
			saved, loadErr := store.LoadNS(ctx, "handoff", "")
			if !errors.Is(stopErr, compose_v2.ErrCheckpointNotPersisted) || loadErr != nil || saved != nil || len(names) != 0 {
				t.Errorf("断点保存了无法原样还原的接手者 %t，错误 %v / %v", saved != nil, stopErr, loadErr)
			}
		}
		err = compose_v2.Run(ctx, g, compose_v2.NewChannelManager(), opts...)
		if active == invalid && errors.Is(err, compose_v2.ErrRunAborted) && len(names) == 0 {
			continue
		}
		pause, ok := compose_v2.IsInterrupt(err)
		if !ok || len(pause.AllQueries()) != 1 {
			t.Fatalf("初次执行 %q 意外返回 %v", active, err)
		}
		answer := compose_v2.WithResumeAnswers(map[string]*schema.Message{pause.AllQueries()[0].InterruptID: schema.UserMessage("yes")})
		if err := compose_v2.Run(ctx, g, compose_v2.NewChannelManager(), append(opts, answer)...); err != nil || !slices.Equal(names, []string{valid, valid}) || active != valid {
			t.Errorf("初始接手者 %q，实际执行 %q，续跑错误 %v", active, names, err)
		}
	}
}

type lossyTransferHook struct{ hook.NoOpHooks }

func (lossyTransferHook) OnToolStart(ctx context.Context, _ *hook.AgentInfo, in *schema.ToolInput) (context.Context, error) {
	in.ArgumentsJSON = "{\"agent_name\":\"target\xff\"}"
	return ctx, nil
}

// 模型答复及工具改写都发生在工具参数解析前，转交目标不能被 JSON 解码替换。
func TestHandoffChecksTransferBeforeArgumentDecoding(t *testing.T) {
	for _, source := range []string{"model", "hook", "valid"} {
		t.Run(source, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			const invalid, valid = "target\xff", "target\ufffd"
			target := `target\ufffd`
			if source == "model" {
				target = invalid
			}
			m := &policyToolModel{scopeStub: newScopeStub(transferToolCall("one", target))}
			opts := []agent_v2.Option{agent_v2.WithName("front"), agent_v2.WithModel(m), agent_v2.WithHandoffTransfer()}
			if source == "hook" {
				opts = append(opts, agent_v2.WithHooks(lossyTransferHook{}))
			}
			other, selected := newProgAgent("other", "other", ""), newProgAgent("selected", "selected", "")
			h := agent_v2.NewHandoffAgent(agent_v2.WithHandoffName("exact"), agent_v2.WithHandoffInitial("front"), agent_v2.WithHandoffTargets("front", invalid, valid)).
				AddAgent("front", agent_v2.NewBasicAgent(opts...)).AddAgent(invalid, other).AddAgent(valid, selected)
			_, err := h.Run(ctx, agent_v2.NewRunSession(), schema.UserMessage("start"))
			m.checkTargets(t, valid)
			if source == "valid" {
				if err != nil || selected.runs != 1 || other.runs != 0 {
					t.Fatalf("合法转交失败 %d / %d，错误 %v", selected.runs, other.runs, err)
				}
				return
			}
			if !errors.Is(err, compose_v2.ErrRunAborted) || selected.runs != 0 || other.runs != 0 {
				t.Fatalf("无效参数被改派 %d / %d，错误 %v", selected.runs, other.runs, err)
			}
		})
	}
}

func TestHandoffRejectsLossyTransfer(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	const invalid, valid = "target\xff", "target\ufffd"
	front := newProgAgent("front", "first", invalid)
	other, wrong := newProgAgent("target", "target", ""), newProgAgent("other", "other", "")
	h := agent_v2.NewHandoffAgent(agent_v2.WithHandoffName("exact"), agent_v2.WithHandoffInitial("front")).
		AddAgent("front", front).AddAgent(invalid, other).AddAgent(valid, wrong)
	_, err := h.Run(ctx, agent_v2.NewRunSession(), schema.UserMessage("start"))
	// 程序化成员记录转交错误后仍交付自己的答复，父编排不应再启动另一候选。
	if err != nil || !errors.Is(front.lastErr, compose_v2.ErrRunAborted) || front.runs != 1 || other.runs != 0 || wrong.runs != 0 {
		t.Fatalf("转交调用错误 %v，执行次数 %d / %d / %d，最终错误 %v", front.lastErr, front.runs, other.runs, wrong.runs, err)
	}
}
