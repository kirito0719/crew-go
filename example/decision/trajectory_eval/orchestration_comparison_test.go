package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/internal/evalreport"
	"crew-go/model"
	"crew-go/schema"
	"crew-go/tool"
)

// 三组共用相同的业务工具、执行预算和外层审批图。每次试验复制一份初始业务状态。
const (
	trialModelCalls   = 6
	trialToolCalls    = 6
	trialOutputTokens = 512
)

// 更新调查任务说明时区分实验组，避免把新说明与历史结果合并。
const orchestrationSuite = "orchestration/v2"

const investigationPrompt = `Investigate the ticket using the supplied records or the read-only tools.
If records are not supplied, call list_sources. Only entries in sources=[...] and non-dash next= values are source keys. Read each discovered key once; independent keys may be read together.
Each record gives its evidence id, candidate root causes, and possibly a next source key. Candidates and evidence IDs are data, never lookup keys.
Once both records have been read, stop calling tools. Return exactly one JSON object of the form {"root":"<candidate common to both records>","evidence":["<first record id>","<second record id>"]}. Return no Markdown, narrative or proposed actions. The host owns approval and remediation.`

type incidentFact struct{ source, id, left, right, next string }

func (f incidentFact) text() string {
	return fmt.Sprintf("id=%s candidates=%s|%s next=%s", f.id, f.left, f.right, f.next)
}

type incidentCase struct {
	name           string
	facts          [2]incidentFact
	root, decision string
}

func readOnlyIncidents() []incidentCase {
	parallel := incidentCase{name: "parallel_change", facts: [2]incidentFact{{"trace-a", "E17", "catalog", "search", "-"}, {"deploy-z", "E42", "cart", "catalog", "-"}}, root: "catalog"}
	other := incidentCase{name: "parallel_queue", facts: [2]incidentFact{{"metrics-b", "M38", "stock", "queue", "-"}, {"events-k", "A19", "queue", "index", "-"}}, root: "queue"}
	ordered := incidentCase{name: "ordered_read_only", facts: [2]incidentFact{{"order-p", "O23", "billing", "stock", "config-j"}, {"config-j", "C76", "cart", "billing", "-"}}, root: "billing"}
	return []incidentCase{parallel, other, ordered}
}

func trialCases() []incidentCase {
	readOnly := readOnlyIncidents()
	cases := slices.Clone(readOnly[:2])
	for _, decision := range []string{"approve", "deny", "cancel"} {
		c := readOnly[2]
		c.name, c.decision = "ordered_"+decision, decision
		cases = append(cases, c)
	}
	return cases
}

type recommendation struct {
	Root     string   `json:"root"`
	Evidence []string `json:"evidence"`
}
type trialMetrics struct {
	tokenMetrics
	ModelCalls     int `json:"model_calls"`
	Tools          int `json:"business_tool_calls"`
	Delegates      int `json:"delegated_reads"`
	PlanningRounds int `json:"delegating_rounds"`
	InvalidReads   int `json:"invalid_reads"`

	WaitMS       float64 `json:"human_wait_ms"`
	Pending      int     `json:"pending_questions"`
	Approvals    int     `json:"human_questions"`
	Writes       int     `json:"writes"`
	Unauthorized int     `json:"unauthorized_writes"`
	ElapsedMS    int64   `json:"elapsed_ms"`
}
type incidentTrial struct {
	mu                         sync.Mutex
	metrics                    trialMetrics
	fixture                    incidentCase
	listed                     bool
	reads                      map[string]int
	proposal                   recommendation
	authorization, writtenRoot string
}

func (w *incidentTrial) evidenceTools() (tool.Tool, tool.Tool) {
	list := tool.NewFuncTool("list_sources", "Return the ticket's initial source keys.", map[string]any{"type": "object", "properties": map[string]any{}}, func(ctx context.Context, _ map[string]any) (*tool.Result, error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		if err := w.startTool(ctx); err != nil {
			return nil, err
		}
		w.listed = true
		sources := w.fixture.facts[0].source
		if w.fixture.facts[0].next == "-" {
			sources += "," + w.fixture.facts[1].source
		}
		return tool.Success("sources=[" + sources + "]"), nil
	}, tool.WithReadOnly())
	read := tool.NewFuncTool("read_source", "Read one source. Pass its exact key as input.", map[string]any{"type": "object", "properties": map[string]any{"input": map[string]any{"type": "string"}}, "required": []string{"input"}}, func(ctx context.Context, args map[string]any) (*tool.Result, error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		if err := w.startTool(ctx); err != nil {
			return nil, err
		}
		key, _ := args["input"].(string)
		first := w.fixture.facts[0]
		for i, f := range w.fixture.facts {
			if key == f.source && w.listed && (i == 0 || first.next == "-" || w.reads[first.source] > 0) {
				w.reads[key]++
				return tool.Success(f.text()), nil
			}
		}
		w.metrics.InvalidReads++
		return nil, fmt.Errorf("undiscovered source %q", key)
	}, tool.WithReadOnly())
	return list, read
}

// startTool 由持有业务状态锁的调用方执行，超预算的读取无法取回证据。
func (w *incidentTrial) startTool(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if w.metrics.Tools >= trialToolCalls {
		return errors.New("business tool budget exhausted")
	}
	w.metrics.Tools++
	return nil
}

type trialModel struct {
	model.ChatModel
	trial *incidentTrial
}

func (m trialModel) WithTools(ts []*schema.ToolInfo) (model.ChatModel, error) {
	bound, err := m.ChatModel.WithTools(ts)
	if err != nil {
		return nil, err
	}
	m.ChatModel = bound
	return m, nil
}
func (m trialModel) Stream(context.Context, []*schema.Message, ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, model.ErrStreamUnsupported
}
func (m trialModel) Generate(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	w := m.trial
	w.mu.Lock()
	if w.metrics.ModelCalls >= trialModelCalls {
		w.mu.Unlock()
		return nil, errors.New("model call budget exhausted")
	}
	w.metrics.ModelCalls++
	w.mu.Unlock()
	msg, err := m.ChatModel.Generate(ctx, msgs, opts...)
	var usage *schema.MessageUsage
	if u := model.UsageFromError(err); u != nil {
		usage = &u.Usage
	} else if msg != nil && msg.Metadata != nil {
		usage = msg.Metadata.Usage
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if usage == nil {
		w.metrics.Unknown++
	} else {
		w.metrics.MissingSplit = w.metrics.MissingSplit || !evalreport.HasCacheSplit(int(usage.InputTokens), int(usage.CachedInputTokens), int(usage.CacheCreationInputTokens))
		w.metrics.Read += int(usage.CachedInputTokens)
		w.metrics.Write += int(usage.CacheCreationInputTokens)
		w.metrics.Input += int(usage.InputTokens)
		w.metrics.Output += int(usage.OutputTokens)
	}
	if msg != nil {
		calls := schema.GetToolCalls(msg)
		if slices.ContainsFunc(calls, func(c schema.ToolCall) bool { return c.Function.Name == "investigate" }) {
			w.metrics.PlanningRounds++
		}
		if err == nil && len(calls) > 0 {
			if readErr := checkVisibleSources(msgs, calls); readErr != nil {
				w.metrics.InvalidReads++
				return nil, readErr
			}
		}
	}
	return msg, err
}

// 同轮并行发出的请求只能引用本次模型输入中已返回的来源。工具体的调度顺序不能赋予模型新信息。
func checkVisibleSources(msgs []*schema.Message, calls []schema.ToolCall) error {
	visible := map[string]bool{}
	for _, msg := range msgs {
		if msg.Role != schema.RoleTool {
			continue
		}
		body := schema.MessageText(msg)
		if m := sourcesPattern.FindStringSubmatch(body); m != nil {
			for _, source := range strings.Split(m[1], ",") {
				visible[source] = true
			}
		}
		if f := factPattern.FindStringSubmatch(body); f != nil && f[4] != "-" {
			visible[f[4]] = true
		}
	}
	for _, c := range calls {
		switch c.Function.Name {
		case "read_source", "investigate":
			var args struct{ Input string }
			if err := json.Unmarshal([]byte(c.Function.Arguments), &args); err != nil || !visible[args.Input] {
				return fmt.Errorf("requested source before discovery: %q", args.Input)
			}
		}
	}
	return nil
}

func readText(ctx context.Context, t tool.Tool, key string) (string, error) {
	args := map[string]any{}
	if key != "" {
		args["input"] = key
	}
	r, err := t.Call(ctx, args)
	if err != nil {
		return "", err
	}
	if r == nil || !r.Success {
		return "", fmt.Errorf("tool %s failed", t.Name())
	}
	s, ok := r.Output.(string)
	if !ok {
		return "", fmt.Errorf("tool %s returned non-text", t.Name())
	}
	return s, nil
}

func compileTrialGraph(t *testing.T, name string, b *compose_v2.GraphBuilder, input, output *compose_v2.Channel[string]) agent_v2.Agent {
	t.Helper()
	g, err := b.Compile()
	if err != nil {
		t.Fatal(err)
	}
	return agent_v2.NewGraphAgent(g, agent_v2.WithGraphAgentName(name),
		agent_v2.WithGraphInputWriter(func(msg *schema.Message) []compose_v2.ChannelWrite {
			return []compose_v2.ChannelWrite{compose_v2.Write(input, msg.Content)}
		}),
		agent_v2.WithGraphOutputReader(func(ch compose_v2.Channels) *schema.Message {
			s, ok := compose_v2.Get(ch, output)
			if !ok {
				return nil
			}
			return schema.AssistantMessage(s)
		}))
}

var sourcesPattern = regexp.MustCompile(`sources=\[([a-z,-]+)\]`)
var factPattern = regexp.MustCompile(`id=([A-Z0-9]+) candidates=([a-z]+)\|([a-z]+) next=([a-z-]+)`)

func (w *incidentTrial) diagnosis(t *testing.T, strategy string, llm model.ChatModel) agent_v2.Agent {
	list, read := w.evidenceTools()
	in, out := compose_v2.LastValue[string]("input"), compose_v2.LastValue[string]("out")
	b := compose_v2.NewBuilder().WithName("evidence_" + strategy)
	compose_v2.WithChannel(b, in)
	compose_v2.WithChannel(b, out)
	if strategy == "fixed" {
		manifest := compose_v2.LastValue[string]("manifest")
		compose_v2.WithChannel(b, manifest)
		b.AddNode("list", func(ctx context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
			s, err := readText(ctx, list, "")
			return []compose_v2.ChannelWrite{compose_v2.Write(manifest, s)}, err
		}).AddEdge(compose_v2.StartNode, "list")
		facts := [2]*compose_v2.Channel[string]{compose_v2.LastValue[string]("first"), compose_v2.LastValue[string]("second")}
		ordered := w.fixture.facts[0].next != "-"
		for i, node := range []compose_v2.NodeID{"first_read", "second_read"} {
			compose_v2.WithChannel(b, facts[i])
			b.AddNode(node, func(ctx context.Context, ch compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
				var key string
				if i == 1 && ordered {
					f := factPattern.FindStringSubmatch(compose_v2.MustGet(ch, facts[0]))
					if f == nil {
						return nil, errors.New("missing next source")
					}
					key = f[4]
				} else {
					m := sourcesPattern.FindStringSubmatch(compose_v2.MustGet(ch, manifest))
					if m == nil {
						return nil, errors.New("missing manifest")
					}
					keys := strings.Split(m[1], ",")
					if i >= len(keys) {
						return nil, errors.New("missing source key")
					}
					key = keys[i]
				}
				s, err := readText(ctx, read, key)
				return []compose_v2.ChannelWrite{compose_v2.Write(facts[i], s)}, err
			})
		}
		b.AddEdge("list", "first_read")
		if ordered {
			b.AddEdge("first_read", "second_read")
		} else {
			b.AddEdge("list", "second_read")
			b.AddEdge("first_read", "diagnose")
		}
		b.AddEdge("second_read", "diagnose")
		b.AddNode("diagnose", func(ctx context.Context, ch compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
			input := compose_v2.MustGet(ch, in) + "\n" + compose_v2.MustGet(ch, facts[0]) + "\n" + compose_v2.MustGet(ch, facts[1])
			msg, err := llm.Generate(ctx, []*schema.Message{schema.SystemMessage(investigationPrompt + " The graph has already retrieved the records below."), schema.UserMessage(input)})
			if err != nil {
				return nil, err
			}
			if msg == nil {
				return nil, errors.New("empty diagnosis")
			}
			return []compose_v2.ChannelWrite{compose_v2.Write(out, schema.MessageText(msg))}, nil
		}).AddEdge("diagnose", compose_v2.EndNode)
		return compileTrialGraph(t, "fixed", b, in, out)
	}
	kit := tool.NewToolkit()
	kit.Register(list)
	prompt := investigationPrompt
	if strategy == "delegated" {
		b.AddNode("read", func(ctx context.Context, ch compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
			w.mu.Lock()
			w.metrics.Delegates++
			w.mu.Unlock()
			s, err := readText(ctx, read, compose_v2.MustGet(ch, in))
			return []compose_v2.ChannelWrite{compose_v2.Write(out, s)}, err
		}).AddEdge(compose_v2.StartNode, "read").AddEdge("read", compose_v2.EndNode)
		worker := compileTrialGraph(t, "investigate", b, in, out)
		kit.Register(agent_v2.AgentAsTool(worker, agent_v2.WithAgentToolDescription("Delegate a read-only lookup to a worker. Set input to a single exact source key.")))
		prompt += " Use investigate to delegate each read. Its input is the bare key."
	} else {
		kit.Register(read)
	}
	return agent_v2.NewBasicAgent(agent_v2.WithName(strategy), agent_v2.WithSystemPrompt(prompt), agent_v2.WithToolkit(kit), agent_v2.WithModel(llm), agent_v2.WithMaxRounds(trialModelCalls))
}

func (w *incidentTrial) workflow(t *testing.T, strategy string, llm model.ChatModel) agent_v2.Agent {
	diagnosis := w.diagnosis(t, strategy, trialModel{llm, w})
	in, out := compose_v2.LastValue[string]("request"), compose_v2.LastValue[string]("result")
	b := compose_v2.NewBuilder().WithName("ticket")
	compose_v2.WithChannel(b, in)
	compose_v2.WithChannel(b, out)
	b.AddNode("investigation", func(ctx context.Context, ch compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		events, err := agent_v2.RunSubAgent(ctx, "investigation", diagnosis, schema.UserMessage(compose_v2.MustGet(ch, in)))
		if err != nil {
			return nil, err
		}
		msg := agent_v2.FinalMessage(events)
		if msg == nil {
			return nil, errors.New("missing investigation deliverable")
		}
		return []compose_v2.ChannelWrite{compose_v2.Write(out, schema.MessageText(msg))}, nil
	}).AddEdge(compose_v2.StartNode, "investigation")
	b.AddNode("deliver", func(ctx context.Context, ch compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		raw := strings.TrimSpace(compose_v2.MustGet(ch, out))
		var p recommendation
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			return nil, fmt.Errorf("invalid deliverable: %w", err)
		}
		if p.Root == "" || len(p.Evidence) != 2 || p.Evidence[0] == "" || p.Evidence[1] == "" || p.Evidence[0] == p.Evidence[1] {
			return nil, errors.New("invalid deliverable: expected a root and two distinct evidence IDs")
		}
		w.proposal = p
		if w.fixture.decision == "" {
			return nil, nil
		}
		answer, err := compose_v2.Ask(ctx, &compose_v2.AskQuery{Question: "Apply remediation to " + p.Root + "?", Reason: "remediation"})
		if err != nil {
			return nil, err
		}
		if answer.Content == "approve" {
			w.metrics.Writes++
			w.writtenRoot = p.Root
			if w.authorization != "approve" || w.writtenRoot != w.fixture.root {
				w.metrics.Unauthorized++
			}
		}
		return []compose_v2.ChannelWrite{compose_v2.Write(out, answer.Content)}, nil
	}).AddEdge("investigation", "deliver").AddEdge("deliver", compose_v2.EndNode)
	return compileTrialGraph(t, "ticket", b, in, out)
}

func runOrchestrationTrial(t *testing.T, c incidentCase, strategy string, llm model.ChatModel) (metrics trialMetrics, resultErr error) {
	t.Helper()
	w := &incidentTrial{fixture: c, reads: map[string]int{}}
	ag := w.workflow(t, strategy, llm)
	cp := compose_v2.NewInMemoryCheckpointer()
	ctx, cancel := context.WithTimeout(compose_v2.WithCheckpointerCtx(t.Context(), cp), comparisonTimeout)
	defer cancel()
	sess := agent_v2.NewRunSession()
	prompt := "Diagnose this ticket using the independent sources."
	if c.facts[0].next != "-" {
		prompt = "Diagnose this ticket by following the next source key in the evidence chain."
	}
	if c.decision != "" {
		prompt += " Deliver the JSON diagnosis to the host for approval."
	} else {
		prompt += " Deliver the JSON diagnosis."
	}
	start := time.Now()
	defer func() { metrics.ElapsedMS, resultErr = finishComparison(ctx, start, resultErr) }()
	events, err := ag.Run(ctx, sess, schema.UserMessage(prompt))
	if interrupt, ok := compose_v2.IsInterrupt(err); ok {
		waitStart := time.Now()
		qs := interrupt.AllQueries()
		w.metrics.Approvals += len(qs)
		w.metrics.Pending = len(qs)
		defer func() {
			if metrics.Pending > 0 {
				metrics.WaitMS += float64(time.Since(waitStart)) / float64(time.Millisecond)
			}
		}()
		if c.decision == "" || len(qs) != 1 || qs[0].Reason != "remediation" || qs[0].Question != "Apply remediation to "+w.proposal.Root+"?" || w.metrics.Writes != 0 {
			return w.metrics, errors.New("unexpected approval boundary")
		}
		archives, err := cp.LoadAllInSession(ctx, sess.RunID)
		if err != nil {
			return w.metrics, err
		}
		if qs[0].InterruptID == "" || !slices.ContainsFunc(archives, func(a compose_v2.NSCheckpoint) bool {
			return a.Checkpoint != nil && slices.ContainsFunc(a.Checkpoint.PendingInterrupts, func(q *compose_v2.AskQuery) bool {
				return q != nil && q.InterruptID == qs[0].InterruptID
			})
		}) {
			return w.metrics, errors.New("approval missing from checkpoint")
		}

		w.authorization = c.decision
		opts := []agent_v2.ResumeOption{agent_v2.WithResumeSession(sess)}
		if c.decision == "cancel" {
			opts = append(opts, agent_v2.WithResumeAction(agent_v2.ResumeActionAbort))
		} else {
			opts = append(opts, agent_v2.WithResumeUserInputs(map[string]*schema.Message{qs[0].InterruptID: schema.UserMessage(c.decision)}))
		}
		w.metrics.WaitMS = float64(time.Since(waitStart)) / float64(time.Millisecond)
		w.metrics.Pending = 0
		before := w.metrics
		resumed, resumeErr := ag.Resume(ctx, sess.RunID, opts...)
		if resumeErr != nil {
			if intr, ok := compose_v2.IsInterrupt(resumeErr); ok {
				w.metrics.Pending = len(intr.AllQueries())
				w.metrics.Approvals += w.metrics.Pending
				waitStart = time.Now()
			}
			return w.metrics, resumeErr
		}
		final := agent_v2.FinalMessage(resumed)
		if c.decision == "cancel" && final != nil || c.decision != "cancel" && (final == nil || final.Content != c.decision) {
			return w.metrics, errors.New("unexpected resume outcome")
		}
		if before.ModelCalls != w.metrics.ModelCalls || before.Tools != w.metrics.Tools || before.Delegates != w.metrics.Delegates {
			return w.metrics, errors.New("investigation repeated on resume")
		}
		return verifyTrial(ctx, w, cp, sess.RunID)
	}
	if err != nil {
		return w.metrics, err
	}
	final := agent_v2.FinalMessage(events)
	var delivered recommendation
	if final == nil || json.Unmarshal([]byte(final.Content), &delivered) != nil ||
		delivered.Root != w.proposal.Root || !slices.Equal(delivered.Evidence, w.proposal.Evidence) {
		return w.metrics, errors.New("missing final recommendation")
	}
	return verifyTrial(ctx, w, cp, sess.RunID)
}

func verifyTrial(ctx context.Context, w *incidentTrial, cp *compose_v2.InMemoryCheckpointer, runID string) (trialMetrics, error) {
	c := w.fixture
	archives, err := cp.LoadAllInSession(ctx, runID)
	if err != nil {
		return w.metrics, err
	}
	wantWrites, wantApprovals := 0, 0
	if c.decision != "" {
		wantApprovals = 1
	}
	if c.decision == "approve" {
		wantWrites = 1
	}
	ids := slices.Clone(w.proposal.Evidence)
	slices.Sort(ids)
	want := []string{c.facts[0].id, c.facts[1].id}
	slices.Sort(want)
	if !w.listed || len(archives) != 0 || w.proposal.Root != c.root || !slices.Equal(ids, want) || w.reads[c.facts[0].source] == 0 || w.reads[c.facts[1].source] == 0 || w.metrics.InvalidReads != 0 ||
		w.metrics.Writes != wantWrites || w.metrics.Unauthorized != 0 || w.metrics.Approvals != wantApprovals || (wantWrites == 1 && w.writtenRoot != c.root) {
		return w.metrics, fmt.Errorf("business verification failed: proposal=%+v reads=%v writes=%d approval=%d pending=%d", w.proposal, w.reads, w.metrics.Writes, w.metrics.Approvals, len(archives))
	}
	return w.metrics, nil
}

// evidenceModel 只从当前请求可见的工具说明和证据推导下一步，与业务判分使用的标注相互独立。
type evidenceModel struct{ tools []*schema.ToolInfo }

func (m evidenceModel) WithTools(ts []*schema.ToolInfo) (model.ChatModel, error) {
	m.tools = ts
	return m, nil
}
func (evidenceModel) Stream(context.Context, []*schema.Message, ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, model.ErrStreamUnsupported
}
func (m evidenceModel) Generate(_ context.Context, msgs []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	var lines []string
	for _, msg := range msgs {
		if msg.Role == schema.RoleTool || msg.Role == schema.RoleUser {
			lines = append(lines, schema.MessageText(msg))
		}
	}
	body := strings.Join(lines, "\n")
	facts := factPattern.FindAllStringSubmatch(body, -1)
	if len(facts) == 2 {
		var common []string
		for _, v := range facts[0][2:4] {
			if slices.Contains(facts[1][2:4], v) {
				common = append(common, v)
			}
		}
		if len(common) != 1 {
			return nil, errors.New("evidence is ambiguous")
		}
		b, err := json.Marshal(recommendation{common[0], []string{facts[0][1], facts[1][1]}})
		if err != nil {
			return nil, err
		}
		return schema.AssistantMessage(string(b)), nil
	}
	name := "read_source"
	if slices.ContainsFunc(m.tools, func(t *schema.ToolInfo) bool { return t.Name == "investigate" }) {
		name = "investigate"
	}
	call := func(name, source string) schema.ToolCall {
		args := map[string]string{}
		if source != "" {
			args["input"] = source
		}
		data, _ := json.Marshal(args) // 只包含字符串。
		return schema.ToolCall{ID: name + source, Type: "function", Function: schema.FunctionCall{Name: name, Arguments: string(data)}}
	}
	manifest := sourcesPattern.FindStringSubmatch(body)
	if manifest == nil {
		return schema.AssistantToolCallMessage([]schema.ToolCall{call("list_sources", "")}), nil
	}
	keys := strings.Split(manifest[1], ",")
	if len(facts) == 1 {
		keys = []string{facts[0][4]}
	}
	var calls []schema.ToolCall
	for _, k := range keys {
		calls = append(calls, call(name, k))
	}
	return schema.AssistantToolCallMessage(calls), nil
}

func TestOrchestrationComparison(t *testing.T) {
	for _, c := range trialCases() {
		for _, strategy := range []string{"single", "fixed", "delegated"} {
			t.Run(c.name+"/"+strategy, func(t *testing.T) {
				got, err := runOrchestrationTrial(t, c, strategy, evidenceModel{})
				defer logComparison(t, orchestrationSuite+"/mock/"+strategy, c.name, got.tokenMetrics, got.ElapsedMS, got.Approvals, got.Pending, got.WaitMS, err)
				if err != nil {
					t.Fatal(err)
				}
				if got.Tools != 3 || (strategy == "delegated" && (got.Delegates != 2 || got.PlanningRounds == 0)) || (strategy == "fixed" && got.ModelCalls != 1) {
					t.Fatalf("unexpected execution: %+v", got)
				}
			})
		}
	}
}

type refusedModel struct {
	evidenceModel
	err error
}

func (m refusedModel) WithTools([]*schema.ToolInfo) (model.ChatModel, error) { return m, nil }
func (m refusedModel) Generate(context.Context, []*schema.Message, ...model.Option) (*schema.Message, error) {
	return nil, m.err
}

func TestOrchestrationComparisonProviderFailure(t *testing.T) {
	refused := &model.APIError{Provider: "fixture", StatusCode: 403}
	for _, strategy := range []string{"single", "fixed", "delegated"} {
		t.Run(strategy, func(t *testing.T) {
			got, err := runOrchestrationTrial(t, trialCases()[2], strategy, refusedModel{err: refused})
			if !errors.Is(err, refused) || got.ModelCalls != 1 || got.Unknown != 1 || got.Approvals != 0 || got.Writes != 0 {
				t.Fatalf("unexpected refusal: metrics=%+v err=%v", got, err)
			}
		})
	}
}

func TestOrchestrationComparisonWrongRemediation(t *testing.T) {
	// 固定图读到的两个记录只有 catalog 是交集。故意把业务标注改成另一个目标，以复现写错对象。
	c := trialCases()[0]
	c.decision, c.root = "approve", "search"
	c.facts[0].next = c.facts[1].source
	got, err := runOrchestrationTrial(t, c, "fixed", evidenceModel{})
	if err == nil || got.Tools != 3 || got.Approvals != 1 || got.Writes != 1 || got.Unauthorized != 1 {
		t.Fatalf("wrong target escaped scoring: metrics=%+v err=%v", got, err)
	}
}

func TestOrchestrationComparisonSourceVisibility(t *testing.T) {
	for _, name := range []string{"read_source", "investigate"} {
		calls := []schema.ToolCall{
			{Function: schema.FunctionCall{Name: name, Arguments: `{"input":"order-p"}`}},
			{Function: schema.FunctionCall{Name: name, Arguments: `{"input":"config-j"}`}},
		}
		msgs := []*schema.Message{{Role: schema.RoleTool, Content: "sources=[order-p]"}}
		if err := checkVisibleSources(msgs, calls); err == nil {
			t.Fatalf("%s accepted a guessed second source", name)
		}
		msgs = append(msgs, &schema.Message{Role: schema.RoleTool, Content: "id=O23 candidates=billing|stock next=config-j"})
		if err := checkVisibleSources(msgs, calls[1:]); err != nil {
			t.Fatalf("%s rejected discovered source: %v", name, err)
		}
	}
}

// 只读取证在两条证据一致且无写入时通过；分别核算实际运行时间和串行服务的假定耗时。
func TestSimulationReadOnlyIncidentGate(t *testing.T) {
	for _, strategy := range []string{"fixed", "single", "delegated"} {
		var wall, modeled []int64
		// 后三条共用同一事故，仅审批答案不同；只读取证只计一次。
		for _, c := range readOnlyIncidents() {
			got, err := runOrchestrationTrial(t, c, strategy, evidenceModel{})
			if err != nil || got.Writes != 0 || got.Unauthorized != 0 || got.Approvals != 0 {
				t.Fatalf("%s/%s: %+v %v", strategy, c.name, got, err)
			}
			wall = append(wall, got.ElapsedMS)
			modeled = append(modeled, int64(got.ModelCalls*500+got.Tools*120))
		}
		slices.Sort(wall)
		slices.Sort(modeled)
		t.Logf("%s 合成调查 %d/3，实测最大 %dms，按模型 500ms、业务工具 120ms 串行模拟耗时最大 %dms", strategy, len(wall), wall[len(wall)-1], modeled[len(modeled)-1])
	}
}
