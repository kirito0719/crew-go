// a2a_llm_smoke 使用真实模型端到端验证 A2A 全链路，三部分：
//
//  1. 全互通环：crew-go agent 被 server 适配暴露成 A2A server + 注册进服务目录，
//     host BasicAgent（真模型）发现它、当工具，由 LLM 自主 tool-calling 调度远程 agent。
//  2. 流式：served BasicAgent 的 LLM chunk 经 server 桥接为 A2A artifact 事件，
//     裸 a2aclient 直接数 wire 上的 TaskArtifactUpdateEvent。
//  3. server 侧 HITL：served BasicAgent + ask_user 抛中断 → A2A input-required →
//     客户端 RemoteAgent(WithHumanGate) 中断 → Resume 答复 → 服务端按 taskID Resume → 终答。
//
// 同目录的本地回归使用 Qwen 客户端与 HTTP 桩，验证工具分片、A2A 补答与续跑 artifact。
// 本程序默认验证 Qwen，也可用 CREW_TEST_PROVIDER 选择 OnePaaS 或 OpenAI。
//
// 跑（需项目根 .env 的 QWEN_API_KEY，envloader 自动加载）：
//
//	go run ./example/a2a/llm_smoke
package main

import (
	"context"
	"fmt"
	"iter"
	"log"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"crew-go/a2a"
	"crew-go/a2a/registry"
	"crew-go/a2a/server"
	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/example/envloader"
	"crew-go/example/internal/testllm"
	"crew-go/hook"
	"crew-go/model"
	"crew-go/schema"
	"crew-go/tool"

	a2atypes "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2aclient"
)

// shoutAgent 是被暴露的远程 agent——把文本变"响亮"（大写 + "!!!"）。确定性，不需 LLM，
// 让断言只依赖"工具是否被调 + 结果是否确定变换"，不依赖 host LLM 的措辞。
type shoutAgent struct{}

func (shoutAgent) Name() string { return "shout_agent" }
func (shoutAgent) Description() string {
	return "make text loud: returns the UPPERCASED text followed by !!!"
}

func (shoutAgent) Run(_ context.Context, sess *agent_v2.RunSession, input *schema.Message, _ ...agent_v2.RunOption) ([]*agent_v2.AgentEvent, error) {
	out := schema.AssistantMessage(strings.ToUpper(input.Content) + "!!!")
	ev := agent_v2.NewExitEvent("shout_agent", out)
	sess.AddEvent(ev)
	return []*agent_v2.AgentEvent{ev}, nil
}

func (shoutAgent) Resume(_ context.Context, _ string, _ ...agent_v2.ResumeOption) ([]*agent_v2.AgentEvent, error) {
	return nil, fmt.Errorf("shout: resume not supported")
}

// toolTracer 记录工具调用（OnToolStart/End 串行触发，无需加锁）。
type toolTracer struct {
	hook.NoOpHooks
	calls     int
	successes []string
}

func (t *toolTracer) OnToolStart(ctx context.Context, _ *hook.AgentInfo, in *schema.ToolInput) (context.Context, error) {
	fmt.Printf("  [tool→] %s args=%s\n", in.Name, in.ArgumentsJSON)
	return ctx, nil
}

func (t *toolTracer) OnToolEnd(ctx context.Context, _ *hook.AgentInfo, out *schema.ToolOutput) (context.Context, error) {
	t.calls++
	if out.Result != nil {
		res := out.Result.Output
		if out.Result.Success {
			t.successes = append(t.successes, res)
		}
		fmt.Printf("  [tool←] success=%v output=%q\n", out.Result.Success, res)
	}
	return ctx, nil
}

// serve 把 agent 起成 in-process A2A server，返回 baseURL（进程退出自动回收）。
func serve(ag agent_v2.Agent) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatalf("listen: %v", err)
	}
	baseURL := "http://" + ln.Addr().String()
	go func() {
		_ = http.Serve(ln, server.Handler(ag, baseURL, server.WithOwnerResolver(func(context.Context) string { return "demo" })))
	}()
	return baseURL
}

func main() {
	envloader.Load()
	provider := strings.TrimSpace(os.Getenv("CREW_TEST_PROVIDER"))
	if provider == "" {
		provider = "qwen"
	}
	if err := testllm.CheckProvider(provider); err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()

	fmt.Printf("模型服务 %s\n", provider)
	if err := smokeInteropLoop(ctx, testllm.New(provider, 0), serve(shoutAgent{})); err != nil {
		log.Fatal(err)
	}
	smokeStreaming(ctx, testllm.New(provider, 0))
	smokeServerHITL(ctx, testllm.New(provider, 0))

	fmt.Printf("\n=== A2A 真 LLM 冒烟全 PASS（%s，全互通环 + 流式 artifact + server 侧 HITL）===\n", provider)
}

// ---- Part 1：全互通环（宿主模型 LLM 调度发现到的 A2A 工具）----

func smokeInteropLoop(ctx context.Context, llm model.ChatModel, baseURL string) error {
	fmt.Println("───── Part 1: 全互通环（宿主模型 → 发现 → A2A 工具）─────")

	// 1. 把 shout_agent 暴露成 A2A server + 注册进服务目录。
	dir := registry.NewInMemory()
	if _, err := dir.Register(ctx, registry.DefaultNamespace, server.Instance("shout-svc", "", "i1", baseURL)); err != nil {
		return fmt.Errorf("register: %w", err)
	}
	fmt.Printf("✓ shout_agent 已暴露为 A2A server (%s) 并注册为 shout-svc\n", baseURL)

	// 2. 从服务目录发现它，包成 host 可用的 tool。
	shoutTool, err := a2a.NewRemoteAgentToolFromService(ctx, dir, registry.DefaultNamespace, "shout-svc", nil)
	if err != nil {
		return fmt.Errorf("discover shout tool: %w", err)
	}
	fmt.Printf("✓ 发现并包装成 tool: %s\n", shoutTool.Name())

	// 3. host BasicAgent（真模型）+ 该 A2A 工具。
	tracer := &toolTracer{}
	tk := tool.NewToolkit()
	tk.Register(shoutTool)
	host := agent_v2.NewBasicAgent(
		agent_v2.WithName("host"),
		agent_v2.WithSystemPrompt(`你有一个名为 shout_agent 的工具，能把一段文本变"响亮"（转大写并加感叹号）。`+
			`当用户要求让某句话变响亮 / 喊出来 / 变大声时，必须调用 shout_agent 工具（input 传要处理的那句话），`+
			`拿到结果后在最终答复中原样引用工具返回的文本。`),
		agent_v2.WithModel(llm),
		agent_v2.WithToolkit(tk),
		agent_v2.WithHooks(tracer),
	)

	// 4. 给一个需要调用远程工具的任务。
	runCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	fmt.Println(">>> 任务：请把 hello a2a 这句话变得很响亮")
	events, err := host.Run(runCtx, agent_v2.NewRunSession(), schema.UserMessage("请把 hello a2a 这句话变得很响亮"))
	if err != nil {
		return fmt.Errorf("run host: %w", err)
	}
	final := agent_v2.FinalMessage(events)
	const expected = "HELLO A2A!!!"
	if !slices.Contains(tracer.successes, expected) {
		return fmt.Errorf("工具回执缺少 %q，已成功的回执为 %q", expected, tracer.successes)
	}
	if !strings.Contains(final.GetContent(), expected) {
		return fmt.Errorf("最终答复缺少远端结果 %q，收到 %q", expected, final.GetContent())
	}
	fmt.Printf("agent> %s\n", final.Content)
	fmt.Printf("✓ Part 1 PASS：宿主调用了发现到的 A2A 工具 %d 次，并向用户交付远端结果\n\n", tracer.calls)
	return nil
}

// ---- Part 2：流式（模型 chunk → A2A artifact，裸 client 数 wire 事件）----

func smokeStreaming(ctx context.Context, llm model.ChatModel) {
	fmt.Println("───── Part 2: 流式（模型 chunk → A2A artifact）─────")

	streamer := agent_v2.NewBasicAgent(
		agent_v2.WithName("streamer"),
		agent_v2.WithSystemPrompt("你是简洁的助手，用一两句话回答。"),
		agent_v2.WithModel(llm),
	)
	baseURL := serve(streamer)

	client, err := a2aclient.NewFromCard(ctx, server.Card(streamer, baseURL))
	if err != nil {
		log.Fatalf("NewFromCard: %v", err)
	}
	runCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()

	msg := a2atypes.NewMessage(a2atypes.MessageRoleUser, a2atypes.NewTextPart("用一句话介绍一下你自己"))
	result, err := streamText(client.SendStreamingMessage(runCtx, &a2atypes.SendMessageRequest{Message: msg}))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("✓ Part 2 PASS：收到流式 artifact 与完成终态，聚合文本 %.60s\n\n", result)
}

func streamText(events iter.Seq2[a2atypes.Event, error]) (string, error) {
	var lastState a2atypes.TaskState
	var updates int
	byID := make(map[a2atypes.ArtifactID]*strings.Builder)
	var ordered []*strings.Builder
	apply := func(artifact *a2atypes.Artifact, appendMode bool) {
		buf := byID[artifact.ID]
		if buf == nil {
			buf = new(strings.Builder)
			byID[artifact.ID] = buf
			ordered = append(ordered, buf)
		}
		if !appendMode {
			buf.Reset()
		}
		text, _ := a2a.PartsToContent(artifact.Parts)
		buf.WriteString(text)
	}
	for ev, e := range events {
		if e != nil {
			return "", fmt.Errorf("stream: %w", e)
		}
		switch v := ev.(type) {
		case *a2atypes.TaskArtifactUpdateEvent:
			if v.Artifact == nil || v.Artifact.ID == "" {
				return "", fmt.Errorf("artifact 更新缺少标识")
			}
			updates++
			apply(v.Artifact, v.Append)
		case *a2atypes.TaskStatusUpdateEvent:
			lastState = v.Status.State
		case *a2atypes.Task:
			lastState = v.Status.State
			for _, art := range v.Artifacts {
				if art != nil && art.ID != "" {
					apply(art, false)
				}
			}
		}
	}
	if updates == 0 {
		return "", fmt.Errorf("未收到 artifact 事件，终态 %s", lastState)
	}
	if lastState != a2atypes.TaskStateCompleted {
		return "", fmt.Errorf("终态应为 completed，实际 %s", lastState)
	}
	var artifactText strings.Builder
	for _, part := range ordered {
		artifactText.WriteString(part.String())
	}
	if strings.TrimSpace(artifactText.String()) == "" {
		return "", fmt.Errorf("artifact 聚合文本为空")
	}
	return artifactText.String(), nil
}

// ---- Part 3：server 侧 HITL（远端模型 ask_user 中断 → A2A input-required → Resume 闭环）----

func smokeServerHITL(ctx context.Context, llm model.ChatModel) {
	fmt.Println("───── Part 3: server 侧 HITL（远端模型 ask_user over A2A）─────")

	asker := agent_v2.NewBasicAgent(
		agent_v2.WithName("asker"),
		agent_v2.WithSystemPrompt(`无论用户说什么，你必须先调用一次 ask_user 工具问用户最喜欢什么颜色`+
			`（question 填"你最喜欢什么颜色？"）。拿到答案后用一句话回复，内容必须包含用户说的颜色。`+
			`没调用 ask_user 之前不要直接回答。`),
		agent_v2.WithModel(llm),
		agent_v2.WithAskUser(),
	)
	baseURL := serve(asker)

	ra, err := a2a.NewRemoteAgent(ctx, baseURL, a2a.WithHumanGate())
	if err != nil {
		log.Fatalf("NewRemoteAgent: %v", err)
	}
	seq := agent_v2.NewSequentialAgent(agent_v2.WithSequentialName("hitl_seq")).AddStep("remote", ra)
	hctx := compose_v2.WithCheckpointerCtx(ctx, compose_v2.NewInMemoryCheckpointer())
	runCtx, cancel := context.WithTimeout(hctx, 180*time.Second)
	defer cancel()
	sess := agent_v2.NewRunSession()

	fmt.Println(">>> 任务：给我点穿搭建议（期望模型先 ask_user 问颜色 → 中断冒泡到客户端）")
	_, err = seq.Run(runCtx, sess, schema.UserMessage("给我点穿搭建议"))
	ie, ok := compose_v2.IsInterrupt(err)
	if !ok {
		log.Fatalf("✗ FAIL：期望 InterruptError（模型未触发 ask_user？），got %v", err)
	}
	if ie.Query == nil || strings.TrimSpace(ie.Query.Question) == "" {
		log.Fatalf("✗ FAIL：中断 Question 为空: %+v", ie)
	}
	fmt.Printf("✓ 中断冒泡到客户端: q=%q id=%q\n", ie.Query.Question, ie.Query.InterruptID)

	fmt.Println(">>> 人类答复：蓝色 → Resume（客户端续 taskID → 服务端按映射 Resume）")
	events, err := seq.Resume(runCtx, sess.RunID,
		agent_v2.WithResumeSession(sess),
		agent_v2.WithResumeUserInputs(map[string]*schema.Message{
			ie.Query.InterruptID: schema.UserMessage("蓝色"),
		}))
	if err != nil {
		log.Fatalf("✗ FAIL：Resume: %v", err)
	}
	final := agent_v2.FinalMessage(events)
	if final == nil || strings.TrimSpace(final.Content) == "" {
		log.Fatal("✗ FAIL：Resume 后无终答")
	}
	fmt.Printf("agent> %s\n", final.Content)
	if !strings.Contains(final.Content, "蓝") {
		log.Fatalf("✗ FAIL：终答未包含用户答复的颜色（蓝），got %q", final.Content)
	}
	fmt.Println("✓ Part 3 PASS：server 侧 HITL 闭环（中断 → input-required → 续发 → Resume → 终答含人类答复）")
}
