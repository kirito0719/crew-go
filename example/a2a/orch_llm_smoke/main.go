// a2a_orch_llm_smoke 用真模型补齐 A2A × 编排矩阵的剩余 6 格：Parallel / Loop /
// Routing / Reflect / Handoff / GraphAgent 各自嵌入 A2A RemoteAgent（agent 形态或 tool
// 形态），远程侧是真模型 BasicAgent + 确定性 lookup_code 工具（"SECRET-7741"）。
// （Basic host / Sequential+HITL / Plan 四层 已由 a2a_llm_smoke / a2a_plan_smoke 覆盖。）
//
// 核对远程工具实际执行和返回的完整代号。并行分支分别访问两个独立的代号服务，循环逐轮核对。
//
// 跑（默认百炼，也可设置 CREW_TEST_PROVIDER=onepaas；六种编排，约 2–4 分钟）：
//
//	go run ./example/a2a/orch_llm_smoke
package main

import (
	"context"
	"fmt"
	"log"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"crew-go/a2a"
	"crew-go/a2a/server"
	"crew-go/agent_v2"
	"crew-go/example/envloader"
	"crew-go/example/llmtrace"
	"crew-go/model"
	"crew-go/schema"
	"crew-go/tool"
)

const primaryCode = "SECRET-7741"

var codePattern = regexp.MustCompile(`\bSECRET-[0-9]+\b`)

func hasCode(answer, code string) bool {
	return slices.Contains(codePattern.FindAllString(answer, -1), code)
}

type codeService struct {
	url   string
	code  string
	calls atomic.Int64
}

var primary *codeService

// 各场景共用模型与追踪器，加载 .env 后再创建客户端。
var (
	llm       model.ChatModel
	llmTracer *llmtrace.Tracer
)

func main() {
	envloader.Load()
	var err error
	llm, llmTracer, err = llmtrace.NewSmokeModel()
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()

	var closeService func()
	primary, closeService = serveCode(primaryCode)
	defer closeService()
	fmt.Printf("✓ 远程 code_service 已暴露 %s\n\n", primary.url)

	partParallel(ctx)
	partLoop(ctx)
	partRouting(ctx)
	partReflect(ctx)
	partHandoff(ctx)
	partGraph(ctx)

	fmt.Println("\n" + llmTracer.Report())
	fmt.Println("\n=== A2A × 编排矩阵冒烟全 PASS（Parallel / Loop / Routing / Reflect / Handoff / GraphAgent × A2A × 真模型）===")
}

// serveCode 在独立的 A2A 服务中记录实际执行的查询，返回该服务专属的代号。
func serveCode(code string) (*codeService, func()) {
	svc := &codeService{code: code}
	lookup := tool.NewFuncTool("lookup_code", "查询内部代号。无参数，返回当前内部代号。",
		map[string]any{"type": "object", "properties": map[string]any{}},
		func(_ context.Context, args map[string]any) (*tool.Result, error) {
			if len(args) != 0 {
				return nil, fmt.Errorf("lookup_code expects no arguments")
			}
			svc.calls.Add(1)
			return tool.Success(svc.code), nil
		})
	tk := tool.NewToolkit()
	tk.Register(lookup)
	remote := agent_v2.NewBasicAgent(
		agent_v2.WithName("code_service"),
		agent_v2.WithSystemPrompt("你是代号查询服务。收到任何请求都必须先调用 lookup_code 工具，然后把工具返回的代号原样完整地告诉对方（不要省略、不要改写）。"),
		agent_v2.WithModel(llm),
		agent_v2.WithToolkit(tk),
		agent_v2.WithHooks(llmTracer.Hooks()),
	)
	srv := httptest.NewUnstartedServer(nil)
	svc.url = "http://" + srv.Listener.Addr().String()
	srv.Config.Handler = server.Handler(remote, svc.url, server.WithOwnerResolver(func(context.Context) string { return "demo" }))
	srv.Start()
	return svc, srv.Close
}

// newRemote 建一个 RemoteAgent 实例（agent 形态）。Parallel 各分支必须独立实例
// （CLAUDE.md：同实例多并发分支 taskKey 互覆约束）。
func (svc *codeService) newRemote(ctx context.Context, name string) *a2a.RemoteAgent {
	ra, err := a2a.NewRemoteAgent(ctx, svc.url,
		a2a.WithName(name),
		a2a.WithDescription("查询内部代号：把请求委派给远程代号服务，返回其答复。"))
	if err != nil {
		log.Fatalf("NewRemoteAgent(%s): %v", name, err)
	}
	return ra
}

// newWorker 建一个带 A2A tool 的本地模型 worker（tool 形态嵌入用）。
func newWorker(ctx context.Context, workerName, remoteName string) agent_v2.Agent {
	ra := primary.newRemote(ctx, remoteName)
	tk := tool.NewToolkit()
	tk.Register(agent_v2.AgentAsTool(ra))
	return agent_v2.NewBasicAgent(
		agent_v2.WithName(workerName),
		agent_v2.WithSystemPrompt(fmt.Sprintf("你负责查内部代号。必须调用 %s 工具完成查询（input 传查询请求），拿到答复后把其中的代号原样完整报告，不要改写。", remoteName)),
		agent_v2.WithModel(llm),
		agent_v2.WithHooks(llmTracer.Hooks()),
		agent_v2.WithToolkit(tk),
	)
}

func runCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, 180*time.Second)
}

func mustFinal(events []*agent_v2.AgentEvent, label string) *schema.Message {
	final := agent_v2.FinalMessage(events)
	if final == nil || strings.TrimSpace(final.Content) == "" {
		log.Fatalf("✗ FAIL [%s]：无终答", label)
	}
	return final
}

func checkLookup(answer, code string, calls int64) error {
	if calls < 1 {
		return fmt.Errorf("remote lookup_code was not executed")
	}
	if !hasCode(answer, code) {
		return fmt.Errorf("answer %q lacks code %s", answer, code)
	}
	return nil
}

// watchLookup 只验这处远程服务自上次核对以来的工具执行。每个场景或分支单独持有。
func (svc *codeService) watchLookup() func(string) error {
	previous := svc.calls.Load()
	return func(answer string) error {
		now := svc.calls.Load()
		err := checkLookup(answer, svc.code, now-previous)
		previous = now
		return err
	}
}

func verifyBranches(left, right *codeService) agent_v2.Aggregator {
	checkLeft, checkRight := left.watchLookup(), right.watchLookup()
	return func(_ context.Context, results map[string]string) (*schema.Message, error) {
		if err := checkLeft(results["branch_a"]); err != nil {
			return nil, fmt.Errorf("branch_a: %w", err)
		}
		if err := checkRight(results["branch_b"]); err != nil {
			return nil, fmt.Errorf("branch_b: %w", err)
		}
		return schema.AssistantMessage(fmt.Sprintf("A=%s | B=%s", results["branch_a"], results["branch_b"])), nil
	}
}

func assertAnchor(label string, final *schema.Message, calls int64) {
	if err := checkLookup(final.Content, primary.code, calls); err != nil {
		log.Fatalf("✗ FAIL [%s]：%v", label, err)
	}
	fmt.Printf("✓ %s PASS（lookup_code delta=%d，代号传回）\n\n", label, calls)
}

// ── 1. ParallelAgent：两分支各嵌一个独立 RemoteAgent 实例（agent 形态），并发打远程 ──
func partParallel(ctx context.Context) {
	fmt.Println("───── Part 1: ParallelAgent × A2A（两分支独立实例并发）─────")
	secondary, closeService := serveCode("SECRET-9152")
	defer closeService()
	pa := agent_v2.NewParallelAgent(
		agent_v2.WithParallelName("code_fanout"),
		agent_v2.WithAggregator(verifyBranches(primary, secondary)),
	).
		AddBranch("branch_a", primary.newRemote(ctx, "code_agent_a")).
		AddBranch("branch_b", secondary.newRemote(ctx, "code_agent_b"))
	rc, cancel := runCtx(ctx)
	defer cancel()
	events, err := pa.Run(rc, agent_v2.NewRunSession(), schema.UserMessage("查一下内部代号，原样返回"))
	if err != nil {
		log.Fatalf("Parallel.Run: %v", err)
	}
	final := mustFinal(events, "Parallel")
	fmt.Printf("parallel> %.120s\n", final.Content)
	fmt.Println("✓ Parallel×A2A PASS（两处远程工具均已执行，各分支结果与各自代号一致）")
}

// ── 2. LoopAgent：body 是带 A2A tool 的 worker，强制跑 2 轮（每轮都打远程）──
func partLoop(ctx context.Context) {
	fmt.Println("───── Part 2: LoopAgent × A2A（body 每轮经 A2A tool 打远程）─────")
	checkRound := primary.watchLookup()
	verifiedRounds := 0
	la := agent_v2.NewLoopAgent(
		agent_v2.WithLoopName("code_loop"),
		agent_v2.WithLoopMaxIterations(3),
		agent_v2.WithLoopExitCondition(func(_ context.Context, output *schema.Message, round int) (bool, error) {
			if output == nil {
				return false, fmt.Errorf("loop round %d has no output", round)
			}
			if err := checkRound(output.Content); err != nil {
				return false, fmt.Errorf("loop round %d: %w", round, err)
			}
			verifiedRounds++
			return round >= 2, nil
		}),
	).WithBody(newWorker(ctx, "loop_worker", "code_agent"))
	rc, cancel := runCtx(ctx)
	defer cancel()
	events, err := la.Run(rc, agent_v2.NewRunSession(), schema.UserMessage("查一下内部代号，原样返回"))
	if err != nil {
		log.Fatalf("Loop.Run: %v", err)
	}
	final := mustFinal(events, "Loop")
	fmt.Printf("loop> %.120s\n", final.Content)
	if verifiedRounds != 2 || !hasCode(final.Content, primary.code) {
		log.Fatalf("✗ FAIL [Loop×A2A]：实际验证 %d 轮，终答 %q", verifiedRounds, final.Content)
	}
	fmt.Println("✓ Loop×A2A PASS（两轮分别经远程工具取回完整代号）")
}

// ── 3. RoutingAgent：真模型 classifier 在 A2A code 分支 vs 本地 weather 分支间路由 ──
func partRouting(ctx context.Context) {
	fmt.Println("───── Part 3: RoutingAgent × A2A（LLM classifier 选中 A2A 分支）─────")
	before := primary.calls.Load()

	var weatherCalls atomic.Int64
	wt := tool.NewFuncTool("get_weather", "查天气。", map[string]any{"type": "object", "properties": map[string]any{}},
		func(_ context.Context, _ map[string]any) (*tool.Result, error) {
			weatherCalls.Add(1)
			return tool.Success("晴 25°C"), nil
		})
	wtk := tool.NewToolkit()
	wtk.Register(wt)
	weather := agent_v2.NewBasicAgent(
		agent_v2.WithName("weather_desk"),
		agent_v2.WithSystemPrompt("你是天气台。必须调 get_weather 工具后回答。"),
		agent_v2.WithModel(llm),
		agent_v2.WithToolkit(wtk),
		agent_v2.WithHooks(llmTracer.Hooks()),
	)
	classifier := agent_v2.NewBasicAgent(
		agent_v2.WithName("router_brain"),
		agent_v2.WithModel(llm),
		agent_v2.WithHooks(llmTracer.Hooks()),
	)
	ra := agent_v2.NewRoutingAgent(
		agent_v2.WithRoutingName("code_or_weather"),
		agent_v2.WithRoutingClassifier(classifier),
		agent_v2.WithRoutingDescriptions(map[string]string{
			"code":    "查询内部代号 / 编号 / code 类请求",
			"weather": "天气、气温、下雨等气象问题",
		}),
	).
		AddBranch("code", primary.newRemote(ctx, "code_route")).
		AddBranch("weather", weather)
	rc, cancel := runCtx(ctx)
	defer cancel()
	events, err := ra.Run(rc, agent_v2.NewRunSession(), schema.UserMessage("内部代号是什么？查出来原样告诉我"))
	if err != nil {
		log.Fatalf("Routing.Run: %v", err)
	}
	final := mustFinal(events, "Routing")
	fmt.Printf("routing> %.120s\n", final.Content)
	if weatherCalls.Load() != 0 {
		log.Fatalf("✗ FAIL [Routing×A2A]：负分支 weather 不应被调，calls=%d", weatherCalls.Load())
	}
	assertAnchor("Routing×A2A", final, primary.calls.Load()-before)
}

// ── 4. ReflectAgent：actor 是带 A2A tool 的 worker，EvalFunc 校验完整代号 ──
func partReflect(ctx context.Context) {
	fmt.Println("───── Part 4: ReflectAgent × A2A（actor 经 A2A tool 拿代号，EvalFunc 把关）─────")
	before := primary.calls.Load()
	ra := agent_v2.NewReflectAgent(
		agent_v2.WithReflectName("code_reflect"),
		agent_v2.WithEvalFunc(agent_v2.EvalFunc(func(_ context.Context, output *schema.Message) (bool, error) {
			return output != nil && hasCode(output.Content, primary.code), nil
		})),
		agent_v2.WithReflectMaxRounds(2),
	).WithActor(newWorker(ctx, "reflect_actor", "code_agent_r"))
	rc, cancel := runCtx(ctx)
	defer cancel()
	events, err := ra.Run(rc, agent_v2.NewRunSession(), schema.UserMessage("查一下内部代号，原样返回"))
	if err != nil {
		log.Fatalf("Reflect.Run: %v", err)
	}
	final := mustFinal(events, "Reflect")
	fmt.Printf("reflect> %.120s\n", final.Content)
	assertAnchor("Reflect×A2A", final, primary.calls.Load()-before)
}

// ── 5. HandoffAgent：前台模型 转交给带 A2A tool 的专员（模型 B transfer）──
func partHandoff(ctx context.Context) {
	fmt.Println("───── Part 5: HandoffAgent × A2A（前台 transfer → 专员经 A2A 拿代号）─────")
	before := primary.calls.Load()
	reception := agent_v2.NewBasicAgent(
		agent_v2.WithName("reception"),
		agent_v2.WithSystemPrompt("你是前台。用户的请求涉及内部代号/编号查询时，必须调用 transfer_to_agent 转交给 code_desk，不要自己回答。"),
		agent_v2.WithModel(llm),
		agent_v2.WithHooks(llmTracer.Hooks()),
		agent_v2.WithHandoffTransfer(),
	)
	codeDeskRA := primary.newRemote(ctx, "code_agent_h")
	dtk := tool.NewToolkit()
	dtk.Register(agent_v2.AgentAsTool(codeDeskRA))
	codeDesk := agent_v2.NewBasicAgent(
		agent_v2.WithName("code_desk"),
		agent_v2.WithSystemPrompt("你是代号专员。必须调用 code_agent_h 工具查代号，把答复里的代号原样完整报告。"),
		agent_v2.WithModel(llm),
		agent_v2.WithHooks(llmTracer.Hooks()),
		agent_v2.WithToolkit(dtk),
		agent_v2.WithHandoffTransfer(),
	)
	ha := agent_v2.NewHandoffAgent(
		agent_v2.WithHandoffName("code_triage"),
		agent_v2.WithHandoffInitial("reception"),
		agent_v2.WithHandoffMaxHops(4),
	).
		AddAgent("reception", reception).
		AddAgent("code_desk", codeDesk)
	rc, cancel := runCtx(ctx)
	defer cancel()
	events, err := ha.Run(rc, agent_v2.NewRunSession(), schema.UserMessage("帮我查一下内部代号，原样告诉我"))
	if err != nil {
		log.Fatalf("Handoff.Run: %v", err)
	}
	final := mustFinal(events, "Handoff")
	fmt.Printf("handoff> %.120s\n", final.Content)
	assertAnchor("Handoff×A2A", final, primary.calls.Load()-before)
}

// ── 6. GraphAgent：自定义 NodeFunc 内调 RemoteAgent.Run（agent 形态进图）──
func partGraph(ctx context.Context) {
	fmt.Println("───── Part 6: GraphAgent × A2A（NodeFunc 内调 RemoteAgent.Run）─────")
	before := primary.calls.Load()
	ra := primary.newRemote(ctx, "code_agent_g")

	// 复用 a2a 包外的 compose_v2 最小图范式（见 agent_v2/graph_agent_test.go）
	g, ga := buildCodeGraph(ra)
	_ = g
	rc, cancel := runCtx(ctx)
	defer cancel()
	events, err := ga.Run(rc, agent_v2.NewRunSession(), schema.UserMessage("查一下内部代号，原样返回"))
	if err != nil {
		log.Fatalf("Graph.Run: %v", err)
	}
	final := mustFinal(events, "Graph")
	fmt.Printf("graph> %.120s\n", final.Content)
	assertAnchor("GraphAgent×A2A", final, primary.calls.Load()-before)
}
