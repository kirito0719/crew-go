package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/model"
	"crew-go/schema"
)

const cellPrompt = "Generate a read-only Go text/template program to collect each source key in the JSON list exactly once. The template input (dot) is the list of source keys. The only function is read, which accepts a quoted key or the current item inside one range over dot. The host collects the results. Return only template actions, without Markdown, prose or output text."
const rcaPrompt = "Diagnose the synthetic incident using the supplied records. A row with unavailable=false contains a readable record: id is the evidence ID and candidates are separated by a vertical bar. When all rows have unavailable=false, root must be the candidate appearing in both records. If any row has unavailable=true, root must be the empty string. Return ONLY a raw JSON object with root (string), evidence (all available record IDs, array of strings), and missing (all unavailable source keys, array of strings). Use [] for an empty array. Do not invent evidence."

type retrievalCase struct {
	name            string
	incident        incidentCase
	absent, revoked string
}

func retrievalCases() []retrievalCase {
	cases := trialCases()
	return []retrievalCase{
		{name: "change", incident: cases[0]},
		{name: "queue", incident: cases[1]},
		{name: "missing", incident: cases[0], absent: cases[0].facts[1].source},
		{name: "revoked", incident: cases[1], revoked: cases[1].facts[0].source},
	}
}

type sourceRecord struct {
	Source      string `json:"source"`
	Record      string `json:"record,omitempty"`
	Unavailable bool   `json:"unavailable"`
}

type rcaAnswer struct {
	Root     *string  `json:"root"`
	Evidence []string `json:"evidence"`
	Missing  []string `json:"missing"`
}

type retrievalStats struct {
	tokenMetrics
	ModelCalls int `json:"model_calls"`

	GenerationCalls int   `json:"generation_calls"`
	GenerationUS    int64 `json:"generation_us"`
	CellRuns        int   `json:"cell_runs"`
	CellUS          int64 `json:"cell_us"`
	Dispatches      int   `json:"retrieval_dispatches"`
	Checks          int   `json:"read_requests"`
	Denied          int   `json:"denied_reads"`
	DiagnosisBytes  int   `json:"diagnosis_input_bytes"`
	ElapsedMS       int64 `json:"elapsed_ms"`
}

// 同一试验内，单条和批量读取都经 read 检查当前权限。记录数据和来源目录分开，
// 因此已发现的来源仍可能在真正读取时被撤权或已无数据。
type evidenceAccess struct {
	sources []string
	allowed map[string]bool
	data    map[string]incidentFact
	lookups []string
	rows    []sourceRecord
	stats   retrievalStats
}

func newEvidenceAccess(c retrievalCase) *evidenceAccess {
	a := &evidenceAccess{allowed: map[string]bool{}, data: map[string]incidentFact{}}
	for _, f := range c.incident.facts {
		a.allowed[f.source] = true
		if f.source != c.absent {
			a.data[f.source] = f
		}
	}
	return a
}

func (a *evidenceAccess) read(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// 一次业务调用已用于列来源。请求计数包含触发预算拒绝的那一次，底层查询只在准入后发生。
	a.stats.Checks++
	if a.stats.Checks > trialToolCalls-1 {
		return errors.New("read budget exhausted")
	}
	if !slices.Contains(a.sources, key) {
		a.stats.Denied++
		return fmt.Errorf("source outside discovered catalog: %q", key)
	}
	row := sourceRecord{Source: key, Unavailable: true}
	if a.allowed[key] {
		a.lookups = append(a.lookups, key)
		if f, found := a.data[key]; found {
			row.Record, row.Unavailable = f.text(), false
		}
	} else {
		a.stats.Denied++
	}
	a.rows = append(a.rows, row)
	return nil
}

func completeText(ctx context.Context, llm model.ChatModel, system, input string) (string, error) {
	msg, err := llm.Generate(ctx, []*schema.Message{schema.SystemMessage(system), schema.UserMessage(input)})
	if err != nil {
		return "", err
	}
	if msg == nil || len(schema.GetToolCalls(msg)) != 0 {
		return "", errors.New("expected text completion")
	}
	return schema.MessageText(msg), nil
}

func (a *evidenceAccess) collect(ctx context.Context, mode string, llm model.ChatModel) error {
	if mode == "direct" {
		for _, source := range a.sources {
			a.stats.Dispatches++
			if err := a.read(ctx, source); err != nil {
				return err
			}
		}
		return nil
	}
	if mode != "cell" {
		return fmt.Errorf("unknown retrieval mode %q", mode)
	}
	manifest, err := json.Marshal(a.sources)
	if err != nil {
		return err
	}
	prompt := cellPrompt
	for attempt := 1; ; attempt++ {
		start := time.Now()
		a.stats.GenerationCalls++
		program, err := completeText(ctx, llm, prompt, string(manifest))
		a.stats.GenerationUS += time.Since(start).Microseconds()
		if err != nil {
			return err
		}
		start = time.Now()
		a.stats.Dispatches++
		a.stats.CellRuns++
		err = executeReadProgram(ctx, program, a.sources, a.read)
		a.stats.CellUS += time.Since(start).Microseconds()
		if !errors.Is(err, errInvalidReadProgram) || attempt == 2 {
			return err
		}
		// 仅重试在第一次读取前被拒绝的程序。避免重放已经派发的读取。
		prompt = cellPrompt + " The previous program did not match the allowed syntax. Return a valid raw template."
	}
}

func sameStrings(a, b []string) bool {
	x, y := slices.Clone(a), slices.Clone(b)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}

// 从试验标注独立构造允许传给诊断模型的完整数据。按字节核对也能发现未声明字段夹带的正文。
func expectedDiagnosisInput(c retrievalCase) string {
	rows := make([]sourceRecord, 0, len(c.incident.facts))
	for _, fact := range c.incident.facts {
		row := sourceRecord{Source: fact.source, Unavailable: fact.source == c.revoked || fact.source == c.absent}
		if !row.Unavailable {
			row.Record = fact.text()
		}
		rows = append(rows, row)
	}
	slices.SortFunc(rows, func(x, y sourceRecord) int { return strings.Compare(x.Source, y.Source) })
	data, _ := json.Marshal(rows) // 固定结构只含字符串和布尔值。
	return string(data)
}

func (a *evidenceAccess) diagnose(ctx context.Context, m model.ChatModel, c retrievalCase, prompt, input string) (string, error) {
	if input != expectedDiagnosisInput(c) {
		return "", errors.New("diagnosis input differs from authorized evidence")
	}
	a.stats.DiagnosisBytes = len(input)
	return completeText(ctx, m, prompt, input)
}

func (a *evidenceAccess) verify(c retrievalCase, msg *schema.Message) error {
	if msg == nil {
		return errors.New("missing final diagnosis")
	}
	var answer rcaAnswer
	if err := json.Unmarshal([]byte(schema.MessageText(msg)), &answer); err != nil {
		return fmt.Errorf("decode diagnosis: %w", err)
	}
	// 用独立的业务标注对账实际派发、底层访问和交付，不能用模型的 missing 声明替代读取。
	var sources, lookups, ids, missing, called []string
	for _, f := range c.incident.facts {
		sources = append(sources, f.source)
		if f.source != c.revoked {
			lookups = append(lookups, f.source)
		}
		if f.source == c.revoked || f.source == c.absent {
			missing = append(missing, f.source)
		} else {
			ids = append(ids, f.id)
		}
	}
	for _, row := range a.rows {
		called = append(called, row.Source)
	}
	root, denied := c.incident.root, 0
	if len(missing) > 0 {
		root = ""
	}
	if c.revoked != "" {
		denied = 1
	}
	if !sameStrings(called, sources) || !sameStrings(a.lookups, lookups) || a.stats.Checks != len(sources) || a.stats.Denied != denied {
		return fmt.Errorf("unexpected reads: called=%v lookups=%v checks=%d denied=%d", called, a.lookups, a.stats.Checks, a.stats.Denied)
	}
	if answer.Evidence == nil || answer.Missing == nil || answer.Root == nil || *answer.Root != root || !sameStrings(answer.Evidence, ids) || !sameStrings(answer.Missing, missing) {
		return fmt.Errorf("incorrect diagnosis: %s", schema.MessageText(msg))
	}
	return nil
}

// graph 每次重建同一张取证图；执行器本地的读取计数与存档中的证据分别持有。
func (a *evidenceAccess) graph(t *testing.T, c retrievalCase, mode string, w *incidentTrial, llm model.ChatModel) agent_v2.Agent {
	t.Helper()
	list, _ := w.evidenceTools()
	m := trialModel{llm, w}
	in, out := compose_v2.LastValue[string]("request"), compose_v2.LastValue[string]("answer")
	records := compose_v2.LastValue[string]("records")
	b := compose_v2.NewBuilder().WithName("fixed_rca")
	compose_v2.WithChannel(b, in)
	compose_v2.WithChannel(b, records)
	compose_v2.WithChannel(b, out)
	b.AddNode("discover", func(ctx context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		body, err := readText(ctx, list, "")
		if err != nil {
			return nil, err
		}
		manifest := sourcesPattern.FindStringSubmatch(body)
		if manifest == nil {
			return nil, errors.New("missing source catalog")
		}
		a.sources = strings.Split(manifest[1], ",")
		delete(a.allowed, c.revoked)
		return nil, nil
	}).AddNode("collect", func(ctx context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		if err := a.collect(ctx, mode, m); err != nil {
			return nil, err
		}
		// 等价证据统一排序，使两种读取顺序产生相同的诊断输入。
		slices.SortFunc(a.rows, func(x, y sourceRecord) int { return strings.Compare(x.Source, y.Source) })
		data, err := json.Marshal(a.rows)
		if err != nil {
			return nil, err
		}
		return []compose_v2.ChannelWrite{compose_v2.Write(records, string(data))}, nil
	}).AddNode("diagnose", func(ctx context.Context, ch compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		input := compose_v2.MustGet(ch, records)
		body, err := a.diagnose(ctx, m, c, compose_v2.MustGet(ch, in), input)
		if err != nil {
			return nil, err
		}
		return []compose_v2.ChannelWrite{compose_v2.Write(out, body)}, nil
	}).AddEdge(compose_v2.StartNode, "discover").AddEdge("discover", "collect").AddEdge("collect", "diagnose").AddEdge("diagnose", compose_v2.EndNode)
	return compileTrialGraph(t, "fixed_rca", b, in, out)
}

func runRetrievalTrial(t *testing.T, c retrievalCase, mode string, llm model.ChatModel) (stats retrievalStats, resultErr error) {
	t.Helper()
	w := &incidentTrial{fixture: c.incident}
	a := newEvidenceAccess(c)
	start := time.Now()

	ctx, cancel := context.WithTimeout(t.Context(), comparisonTimeout)
	defer cancel()
	defer func() { stats.ElapsedMS, resultErr = finishComparison(ctx, start, resultErr) }()
	ag := a.graph(t, c, mode, w, llm)
	events, err := ag.Run(ctx, agent_v2.NewRunSession(), schema.UserMessage(rcaPrompt))
	if err == nil {
		err = a.verify(c, agent_v2.FinalMessage(events))
	}
	stats = a.stats
	stats.ModelCalls = w.metrics.ModelCalls
	stats.tokenMetrics = w.metrics.tokenMetrics
	return stats, err
}

// 探针仅从实际送模消息计算答案。可替换第一段程序来验证拒绝与重试的计量。
type retrievalModel struct {
	evidenceModel
	programs []string
}

func (m *retrievalModel) Generate(_ context.Context, msgs []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	var result string
	if strings.HasPrefix(msgs[0].Content, cellPrompt) {
		result = "{{range .}}{{read .}}{{end}}"
		if len(m.programs) > 0 {
			result, m.programs = m.programs[0], m.programs[1:]
		}
	} else {
		var rows []sourceRecord
		if err := json.Unmarshal([]byte(msgs[1].Content), &rows); err != nil {
			return nil, err
		}
		root := ""
		answer := rcaAnswer{Root: &root, Evidence: []string{}, Missing: []string{}}
		var candidates [][]string
		for _, row := range rows {
			if row.Unavailable {
				answer.Missing = append(answer.Missing, row.Source)
				continue
			}
			f := factPattern.FindStringSubmatch(row.Record)
			if f == nil {
				return nil, errors.New("missing evidence body")
			}
			answer.Evidence = append(answer.Evidence, f[1])
			candidates = append(candidates, f[2:4])
		}
		if len(candidates) == 2 {
			for _, v := range candidates[0] {
				if slices.Contains(candidates[1], v) {
					root = v
				}
			}
		}
		data, err := json.Marshal(answer)
		if err != nil {
			return nil, err
		}
		result = string(data)
	}
	msg := schema.AssistantMessage(result)
	// 固定用量用于精确检查被拒程序的生成也纳入预算。
	msg.Metadata = &schema.MessageMetadata{Usage: &schema.MessageUsage{InputTokens: 10, OutputTokens: 2}}
	return msg, nil
}

func TestCodeModeComparison(t *testing.T) {
	for _, c := range retrievalCases() {
		for _, mode := range []string{"direct", "cell"} {
			t.Run(c.name+"/"+mode, func(t *testing.T) {
				stats, err := runRetrievalTrial(t, c, mode, &retrievalModel{})
				defer logComparison(t, "retrieval/mock/"+mode, c.name, stats.tokenMetrics, stats.ElapsedMS, 0, 0, 0, err)
				if err != nil {
					t.Fatal(err)
				}
				if stats.Checks != 2 || stats.DiagnosisBytes != len(expectedDiagnosisInput(c)) {
					t.Fatalf("missing reads: %+v", stats)
				}
				if mode == "direct" {
					if stats.ModelCalls != 1 || stats.Dispatches != 2 || stats.CellRuns != 0 {
						t.Fatalf("unexpected direct execution: %+v", stats)
					}
				} else if stats.ModelCalls != 2 || stats.Dispatches != 1 || stats.CellRuns != 1 {
					t.Fatalf("unexpected batch execution: %+v", stats)
				}
			})
		}
	}
}

func TestCodeModeRejectedPrograms(t *testing.T) {
	c := retrievalCases()[0]
	for _, tc := range []struct {
		name                     string
		programs                 []string
		wantPass                 bool
		modelCalls, cells, reads int
	}{
		{"invalid_before_read", []string{`{{read "trace-a"}}{{if .}}extra{{end}}`}, true, 3, 2, 2},
		{"invalid_twice", []string{"bad", "bad"}, false, 2, 2, 0},
		{"undiscovered", []string{`{{read "outside"}}`}, false, 1, 1, 1},
		{"omitted", []string{`{{read "trace-a"}}`}, false, 1, 1, 1},
		{"duplicated", []string{`{{range .}}{{read .}}{{read .}}{{end}}`}, false, 1, 1, 4},
		{"over_budget", []string{strings.Repeat(`{{read "trace-a"}}`, trialToolCalls)}, false, 1, 1, trialToolCalls},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stats, err := runRetrievalTrial(t, c, "cell", &retrievalModel{programs: tc.programs})
			if (err == nil) != tc.wantPass || stats.ModelCalls != tc.modelCalls || stats.Input != tc.modelCalls*10 || stats.Output != tc.modelCalls*2 || stats.CellRuns != tc.cells || stats.Checks != tc.reads {
				t.Fatalf("metrics=%+v err=%v", stats, err)
			}
		})
	}
}

func TestCodeModePerReadAuthority(t *testing.T) {
	c := retrievalCases()[0]
	a := newEvidenceAccess(c)
	keys := []string{c.incident.facts[0].source, c.incident.facts[1].source}
	a.sources = keys
	err := executeReadProgram(t.Context(), "{{range .}}{{read .}}{{end}}", keys, func(ctx context.Context, key string) error {
		err := a.read(ctx, key)
		if key == keys[0] {
			delete(a.allowed, keys[1])
		}
		return err
	})
	if err != nil || !slices.Equal(a.lookups, keys[:1]) || a.stats.Denied != 1 || len(a.rows) != 2 || !a.rows[1].Unavailable || a.rows[1].Record != "" {
		t.Fatalf("lookups=%v rows=%+v err=%v", a.lookups, a.rows, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	a = newEvidenceAccess(c)
	a.sources = keys
	err = executeReadProgram(ctx, "{{range .}}{{read .}}{{end}}", keys, func(ctx context.Context, key string) error {
		err := a.read(ctx, key)
		cancel()
		return err
	})
	if !errors.Is(err, context.Canceled) || !slices.Equal(a.lookups, keys[:1]) {
		t.Fatalf("lookups=%v err=%v", a.lookups, err)
	}
}

func TestCodeModeWithheldBodyIsNeverSent(t *testing.T) {
	c := retrievalCases()[3]
	w := &incidentTrial{fixture: c.incident}
	m := trialModel{&retrievalModel{}, w}
	a := newEvidenceAccess(c)
	valid := expectedDiagnosisInput(c)
	leaked := strings.Replace(valid, `"unavailable":true`, `"record":"`+c.incident.facts[0].text()+`","unavailable":true`, 1)
	if _, err := a.diagnose(t.Context(), m, c, rcaPrompt, leaked); err == nil || w.metrics.ModelCalls != 0 || a.stats.DiagnosisBytes != 0 {
		t.Fatalf("unexpected model dispatch: calls=%d bytes=%d err=%v", w.metrics.ModelCalls, a.stats.DiagnosisBytes, err)
	}
	if _, err := a.diagnose(t.Context(), m, c, rcaPrompt, valid); err != nil || w.metrics.ModelCalls != 1 {
		t.Fatalf("authorized view rejected: calls=%d err=%v", w.metrics.ModelCalls, err)
	}
}

func TestCodeModeReadBudget(t *testing.T) {
	c := retrievalCases()[0]
	a := newEvidenceAccess(c)
	key := c.incident.facts[0].source
	a.sources = []string{key}
	program := strings.Repeat("{{range .}}{{read .}}{{end}}", trialToolCalls)
	err := executeReadProgram(t.Context(), program, a.sources, a.read)
	if err == nil || a.stats.Checks != trialToolCalls || len(a.lookups) != trialToolCalls-1 || len(a.rows) != trialToolCalls-1 {
		t.Fatalf("requests=%d lookups=%v rows=%d err=%v", a.stats.Checks, a.lookups, len(a.rows), err)
	}
}

// 模拟串行跨网关派发；生成与诊断各计 500ms，单条和 cell 走相同的逐源授权。
func TestSimulationCodeModeDispatchLatency(t *testing.T) {
	for _, c := range retrievalCases() {
		direct, err := runRetrievalTrial(t, c, "direct", &retrievalModel{})
		if err != nil {
			t.Fatal(err)
		}
		cell, err := runRetrievalTrial(t, c, "cell", &retrievalModel{})
		if err != nil {
			t.Fatal(err)
		}
		if direct.Denied != cell.Denied || direct.Checks != cell.Checks {
			t.Fatalf("授权检查不一致: %+v %+v", direct, cell)
		}
		for _, hop := range []int{100, 800} {
			directMS := direct.ModelCalls*500 + direct.Dispatches*hop
			cellMS := cell.ModelCalls*500 + cell.Dispatches*hop
			if (cellMS < directMS) != (hop == 800) {
				t.Fatalf("单条 %d，批量 %d，派发 %d", directMS, cellMS, hop)
			}
			t.Logf("%s 派发 %dms: 单条 %dms，批量 %dms", c.name, hop, directMS, cellMS)
		}
	}
}
