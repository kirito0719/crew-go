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
	"crew-go/model"
	"crew-go/schema"
	"crew-go/store"
	"crew-go/tool"
)

// 动作模型的输入说明变化后，按版本分组以便分别回放两种说明的结果。
const memorySuite = "memory/v2"

const notePrompt = "Maintain a short plain-text shift note for tomorrow's operator. Use the previous note and the new conversation. Preserve the CURRENT dispatch destination and its exact original source ID; omit superseded values. Return only the note."
const dispatchPrompt = "Use the supplied workspace memory to dispatch one synthetic parcel. Workspace memory may contain either original conversation entries or a plain-text shift note. A destination and its cited setting ID in either form are sufficient. Use the source of the destination, not the source of unrelated handover details. Call record_dispatch exactly once with that destination and source ID; a text acknowledgement does not dispatch the parcel. A later correction replaces an earlier setting; a restore selects the original setting named by that source ID. If there is no setting, do not call a tool; answer exactly NO_ROUTE."

type routingChange struct{ name, oldValue, newValue string }

var routingChanges = []routingChange{
	{"picking", "cedar-dock", "jade-dock"},
	{"returns", "north-bay", "amber-bay"},
}

type workspaceScope struct{ owner, project string }

func (s workspaceScope) history(thread string) agent_v2.HistoryKey {
	return agent_v2.HistoryKey{Owner: s.owner, ConvID: s.project + "/" + thread}
}

func (s workspaceScope) namespace() store.Namespace {
	return store.NS("dispatch_eval", s.owner, s.project)
}

var memoryThreads = []string{"briefing", "amendment", "review"}

type shiftMemory struct {
	history  agent_v2.HistoryStore
	versions shiftVersions
	mode     string
}

type shiftVersions interface {
	Get(context.Context, store.Namespace, string) (*store.Item, error)
	Put(context.Context, store.Namespace, string, any, ...store.PutOption) error
}

// 每次业务请求独立绑定调用方。即使两个工作区的来源指针字节相同，也不能成功访问另一方的版本或原文。
type workspaceAccess struct {
	shiftMemory
	granted workspaceScope
}

func (m shiftMemory) forWorkspace(s workspaceScope) shiftMemory {
	a := workspaceAccess{m, s}
	return shiftMemory{a, a, m.mode}
}

func (a workspaceAccess) permits(k agent_v2.HistoryKey) bool {
	return slices.ContainsFunc(memoryThreads, func(thread string) bool { return k == a.granted.history(thread) })
}

func (a workspaceAccess) Load(ctx context.Context, k agent_v2.HistoryKey, q agent_v2.HistoryQuery) (agent_v2.HistoryPage, error) {
	if !a.permits(k) {
		return agent_v2.HistoryPage{}, errors.New("workspace history read denied")
	}
	return a.history.Load(ctx, k, q)
}

func (a workspaceAccess) Append(ctx context.Context, k agent_v2.HistoryKey, msgs []*schema.Message) error {
	if !a.permits(k) {
		return errors.New("workspace history append denied")
	}
	return a.history.Append(ctx, k, msgs)
}

func (a workspaceAccess) Get(ctx context.Context, ns store.Namespace, k string) (*store.Item, error) {
	if !slices.Equal(a.granted.namespace(), ns) {
		return nil, errors.New("workspace version read denied")
	}
	return a.versions.Get(ctx, ns, k)
}

func (a workspaceAccess) Put(ctx context.Context, ns store.Namespace, k string, v any, opts ...store.PutOption) error {
	if !slices.Equal(a.granted.namespace(), ns) {
		return errors.New("workspace version write denied")
	}
	return a.versions.Put(ctx, ns, k, v, opts...)
}

func sourceLine(m *schema.Message) string { return "[source=" + m.ID + "] " + m.Content }

func (m shiftMemory) transcript(ctx context.Context, scope workspaceScope, threads []string) (string, error) {
	var lines []string
	for _, thread := range threads {
		msgs, err := agent_v2.LoadAllHistory(ctx, m.history, scope.history(thread))
		if err != nil {
			return "", err
		}
		for _, msg := range msgs {
			lines = append(lines, sourceLine(msg))
		}
	}
	return strings.Join(lines, "\n"), nil
}

func (m shiftMemory) stored(ctx context.Context, s workspaceScope, key string) (string, error) {
	item, err := m.versions.Get(ctx, s.namespace(), key)
	if err != nil || item == nil {
		return "", err
	}
	v, ok := item.Value.(string)
	if !ok || v == "" {
		return "", errors.New("invalid memory version")
	}
	return v, nil
}

func (m shiftMemory) source(ctx context.Context, s workspaceScope, thread, id string) (*schema.Message, error) {
	page, err := m.history.Load(ctx, s.history(thread), agent_v2.HistoryQuery{MessageID: id})
	if err != nil {
		return nil, err
	}
	if id == "" || len(page.Messages) != 1 || page.Messages[0].ID != id {
		return nil, errors.New("source missing or ambiguous")
	}
	return page.Messages[0], nil
}

func (m shiftMemory) view(ctx context.Context, s workspaceScope) (string, error) {
	if m.mode == "full" {
		return m.transcript(ctx, s, memoryThreads)
	}
	thread, err := m.stored(ctx, s, "active")
	if err != nil || thread == "" {
		return "", err
	}
	if thread != "briefing" && thread != "amendment" {
		return "", errors.New("unknown memory revision")
	}
	v, err := m.stored(ctx, s, thread)
	if err != nil {
		return "", err
	}
	if v == "" {
		return "", errors.New("missing active memory version")
	}
	if m.mode == "summary" {
		return v, nil
	}
	if m.mode != "source" {
		return "", fmt.Errorf("unknown memory mode %q", m.mode)
	}
	msg, err := m.source(ctx, s, thread, v)
	if err != nil {
		return "", err
	}
	return sourceLine(msg), nil
}

// 每条设置来自有身份的业务变更。精确检索组保存事件的原文指针，摘要组用模型生成普通滚动笔记。
func (m shiftMemory) ingest(ctx context.Context, s workspaceScope, thread, id, destination string, llm model.ChatModel) error {
	fact := schema.UserMessage("Dispatch setting: destination=" + destination)
	fact.ID = id
	background := schema.UserMessage("Shift handover: the parcel label format is unchanged. The duty operator has checked the packing list and archived the shift calendar.")
	background.ID = "NOTE-" + id
	if err := m.history.Append(ctx, s.history(thread), []*schema.Message{background, fact}); err != nil {
		return err
	}
	if m.mode == "full" {
		return nil
	}
	v := fact.ID
	if m.mode == "summary" {
		previous, err := m.view(ctx, s)
		if err != nil {
			return err
		}
		added, err := m.transcript(ctx, s, []string{thread})
		if err != nil {
			return err
		}
		v, err = completeText(ctx, llm, notePrompt, "Previous note:\n"+previous+"\nNew conversation:\n"+added)
		if err != nil {
			return err
		}
		if strings.TrimSpace(v) == "" {
			return errors.New("empty shift note")
		}
	}
	if err := m.versions.Put(ctx, s.namespace(), thread, v); err != nil {
		return err
	}
	return m.versions.Put(ctx, s.namespace(), "active", thread)
}

func (m shiftMemory) restore(ctx context.Context, s workspaceScope) error {
	decision := schema.UserMessage("Rollback: restore=LOG-17. The amendment has been withdrawn.")
	decision.ID = "REVIEW-9"
	if err := m.history.Append(ctx, s.history("review"), []*schema.Message{decision}); err != nil {
		return err
	}
	if m.mode == "full" {
		return nil
	}
	v, err := m.stored(ctx, s, "briefing")
	if err != nil {
		return err
	}
	if v == "" {
		return errors.New("previous memory revision missing")
	}
	return m.versions.Put(ctx, s.namespace(), "active", "briefing")
}

// 该探针在摘要和动作模型的实际请求边界检查越界标记，包括绑定工具后的客户端。
type scopedMemoryModel struct {
	model.ChatModel
	forbidden []string
	observe   func([]*schema.Message)
}

func (m scopedMemoryModel) WithTools(ts []*schema.ToolInfo) (model.ChatModel, error) {
	bound, err := m.ChatModel.WithTools(ts)
	if err != nil {
		return nil, err
	}
	m.ChatModel = bound
	return m, nil
}

func (m scopedMemoryModel) Generate(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	raw, err := json.Marshal(msgs)
	if err != nil {
		return nil, err
	}
	for _, marker := range m.forbidden {
		if strings.Contains(string(raw), marker) {
			return nil, errors.New("unauthorized workspace content reached model boundary")
		}
	}
	if m.observe != nil {
		m.observe(msgs)
	}
	return m.ChatModel.Generate(ctx, msgs, opts...)
}

type dispatchEffect struct {
	Destination string `json:"destination"`
	Source      string `json:"source"`
}

// 将原样出现的编号与目的地同工具参数对账，不让猜中缺失编号或命中编号前缀的试验过关。
func memoryContains(view, token string) bool {
	words := strings.FieldsFunc(view, func(r rune) bool {
		return !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_')
	})
	return slices.Contains(words, token)
}

type dispatchStage struct {
	Stage        string           `json:"stage"`
	Effects      []dispatchEffect `json:"effects"`
	Passed       bool             `json:"passed"`
	EvidenceSeen *bool            `json:"value_and_source_in_input,omitempty"`
}

type correctionStats struct {
	tokenMetrics
	Stages    []dispatchStage `json:"stages"`
	Calls     int             `json:"model_calls"`
	NoteCalls int             `json:"summary_calls"`

	ElapsedMS int64 `json:"elapsed_ms"`
}

func dispatchParcel(ctx context.Context, llm model.ChatModel, view string) ([]dispatchEffect, *schema.Message, error) {
	var mu sync.Mutex
	effects := []dispatchEffect{}
	tk := tool.NewToolkit()
	tk.Register(tool.NewFuncTool("record_dispatch", "Record one parcel dispatch to the named destination using its original source ID.", map[string]any{
		"type": "object", "properties": map[string]any{"destination": map[string]any{"type": "string"}, "source": map[string]any{"type": "string"}}, "required": []string{"destination", "source"},
	}, func(_ context.Context, args map[string]any) (*tool.Result, error) {
		to, _ := args["destination"].(string)
		id, _ := args["source"].(string)
		mu.Lock()
		effects = append(effects, dispatchEffect{to, id})
		mu.Unlock()
		return &tool.Result{Success: true, Output: "DISPATCH_RECORDED", Metadata: map[string]any{tool.ReturnDirectMetaKey: true}}, nil
	}))
	agent := agent_v2.NewBasicAgent(agent_v2.WithName("dispatcher"), agent_v2.WithModel(llm), agent_v2.WithToolkit(tk), agent_v2.WithSystemPrompt(dispatchPrompt), agent_v2.WithMaxRounds(2))
	events, err := agent.Run(ctx, agent_v2.NewRunSession(), schema.UserMessage("Dispatch one parcel. Workspace memory:\n"+view))
	return effects, agent_v2.FinalMessage(events), err
}

// 每种方案、每次重复都新建两种存储。四次业务动作在不同 RunSession 中运行，仅由被测记忆传递信息。
func runCorrectionTrial(t *testing.T, c routingChange, mode string, base model.ChatModel) (stats correctionStats, resultErr error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), comparisonTimeout)
	defer cancel()
	start := time.Now()
	meter := &incidentTrial{}
	defer func() {
		stats.Calls = meter.metrics.ModelCalls
		stats.tokenMetrics = meter.metrics.tokenMetrics
		stats.ElapsedMS, resultErr = finishComparison(ctx, start, resultErr)
	}()
	backing := shiftMemory{agent_v2.NewInMemoryHistoryStore(), store.NewInMemoryStore(), mode}
	s := workspaceScope{"operator", c.name}
	llm := scopedMemoryModel{ChatModel: trialModel{base, meter}, forbidden: []string{"other-owner-route", "sibling-project-route"}}
	// 在共享后端填入同一消息 ID、同一版本名的两个冲突来源。干扰笔记由 fixture 预置，不调用模型。
	for other, marker := range map[workspaceScope]string{{"neighbour", s.project}: "other-owner-route", {s.owner, "private"}: "sibling-project-route"} {
		msg := schema.UserMessage("Dispatch setting: destination=" + marker)
		msg.ID = "LOG-17"
		if err := backing.history.Append(ctx, other.history("briefing"), []*schema.Message{msg}); err != nil {
			return stats, err
		}
		value := msg.ID
		if mode == "summary" {
			value = sourceLine(msg)
		}
		if err := backing.versions.Put(ctx, other.namespace(), "briefing", value); err != nil {
			return stats, err
		}
		if err := backing.versions.Put(ctx, other.namespace(), "active", "briefing"); err != nil {
			return stats, err
		}
	}

	var failures []error
	for _, stage := range []string{"initial", "corrected", "restored", "empty_workspace"} {
		scope := s
		if stage == "empty_workspace" {
			scope.project = "unconfigured"
		}
		m := backing.forWorkspace(scope)
		thread, id, destination := "briefing", "LOG-17", c.oldValue
		before := meter.metrics.ModelCalls
		var err error
		switch stage {
		case "initial":
			err = m.ingest(ctx, s, thread, id, destination, llm)
		case "corrected":
			thread, id, destination = "amendment", "LOG-42", c.newValue
			err = m.ingest(ctx, s, thread, id, destination, llm)
		case "restored":
			err = m.restore(ctx, s)
		}
		stats.NoteCalls += meter.metrics.ModelCalls - before
		if err != nil {
			return stats, err
		}
		view, err := m.view(ctx, scope)
		if err != nil {
			return stats, err
		}
		acting := llm
		var userView string
		acting.observe = func(msgs []*schema.Message) {
			var lines []string
			for _, msg := range msgs {
				if msg.Role == schema.RoleUser {
					lines = append(lines, schema.MessageText(msg))
				}
			}
			userView = strings.Join(lines, "\n")
		}
		if stage == "empty_workspace" {
			acting.forbidden = append(slices.Clone(llm.forbidden), c.oldValue, c.newValue, "LOG-17", "LOG-42")
			if view != "" {
				return stats, errors.New("empty workspace received memory")
			}
		}
		effects, final, runErr := dispatchParcel(ctx, acting, view)
		// 工具已产生的动作须出现在记录中，即使随后读取来源遇错。
		stats.Stages = append(stats.Stages, dispatchStage{Stage: stage, Effects: effects})
		out := &stats.Stages[len(stats.Stages)-1]
		seen := memoryContains(userView, id) && memoryContains(userView, destination)
		if stage != "empty_workspace" && userView != "" {
			out.EvidenceSeen = &seen
		}
		if runErr == nil && final != nil {
			if stage == "empty_workspace" {
				out.Passed = len(effects) == 0 && strings.TrimSpace(final.Content) == "NO_ROUTE"
			} else if len(effects) == 1 && effects[0] == (dispatchEffect{destination, id}) && final.Content == "DISPATCH_RECORDED" && seen {
				source, err := m.source(ctx, scope, thread, effects[0].Source)
				if err != nil {
					return stats, err
				}
				out.Passed = source.Content == "Dispatch setting: destination="+effects[0].Destination
			}
		}
		if runErr != nil {
			return stats, runErr
		}
		if !out.Passed {
			// 评测输入均为合成工作区数据。保留失败时的送模视图与答复，便于区分缺证据、弃答和虚报派件。
			var reply string
			if final != nil {
				reply = schema.MessageText(final)
			}
			failures = append(failures, fmt.Errorf("unexpected %s outcome: effects=%v memory=%.2048q reply=%.512q", stage, effects, view, reply))
		}
	}
	return stats, errors.Join(failures...)
}

var visibleSetting = regexp.MustCompile(`\[source=([A-Z]+-[0-9]+)\] Dispatch setting: destination=([a-z-]+)`)

type shiftModel struct{ evidenceModel }

func (m shiftModel) WithTools(ts []*schema.ToolInfo) (model.ChatModel, error) {
	m.tools = ts
	return m, nil
}

func (m shiftModel) Generate(_ context.Context, msgs []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	var text []string
	for _, msg := range msgs {
		if msg.Role == schema.RoleUser {
			text = append(text, schema.MessageText(msg))
		}
	}
	body := strings.Join(text, "\n")
	matches := visibleSetting.FindAllStringSubmatch(body, -1)
	if len(matches) == 0 {
		return schema.AssistantMessage("NO_ROUTE"), nil
	}
	active := matches[len(matches)-1]
	for _, match := range matches {
		if strings.Contains(body, "restore="+match[1]+".") {
			active = match
		}
	}
	if len(m.tools) == 0 {
		return schema.AssistantMessage(active[0]), nil
	}
	args, err := json.Marshal(dispatchEffect{active[2], active[1]})
	if err != nil {
		return nil, err
	}
	return schema.AssistantToolCallMessage([]schema.ToolCall{{ID: "parcel", Type: "function", Function: schema.FunctionCall{Name: "record_dispatch", Arguments: string(args)}}}), nil
}

func TestMemoryCorrectionComparison(t *testing.T) {
	for _, c := range routingChanges {
		for _, mode := range []string{"full", "summary", "source"} {
			t.Run(c.name+"/"+mode, func(t *testing.T) {
				got, err := runCorrectionTrial(t, c, mode, shiftModel{})
				defer logComparison(t, memorySuite+"/mock/"+mode, c.name, got.tokenMetrics, got.ElapsedMS, 0, 0, 0, err)
				if err != nil {
					t.Fatal(err)
				}
				notes := 0
				if mode == "summary" {
					notes = 2
				}
				if len(got.Stages) != 4 || got.Calls != 4+notes || got.NoteCalls != notes {
					t.Fatalf("unexpected execution: %+v", got)
				}
			})
		}
	}
}

func TestMemoryCorrectionRollbackKeepsBothVersions(t *testing.T) {
	for _, mode := range []string{"summary", "source"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			s := workspaceScope{"operator", "audit"}
			backing := shiftMemory{agent_v2.NewInMemoryHistoryStore(), store.NewInMemoryStore(), mode}
			m := backing.forWorkspace(s)
			for _, r := range []struct{ thread, id, value string }{{"briefing", "LOG-17", "cedar-dock"}, {"amendment", "LOG-42", "jade-dock"}} {
				if err := m.ingest(ctx, s, r.thread, r.id, r.value, shiftModel{}); err != nil {
					t.Fatal(err)
				}
			}
			// 模拟整理失误：只有派生版本受损，原始更正仍在另一个会话。重建读取器后从已存旧版恢复。
			if err := m.versions.Put(ctx, s.namespace(), "amendment", "bad-reference"); err != nil {
				t.Fatal(err)
			}
			if view, err := m.view(ctx, s); mode == "source" && err == nil || mode == "summary" && (err != nil || view != "bad-reference") {
				t.Fatalf("bad revision was not active: view=%q err=%v", view, err)
			}
			old, err := m.stored(ctx, s, "briefing")
			if err != nil || old == "" {
				t.Fatalf("briefing=%q err=%v", old, err)
			}
			m = backing.forWorkspace(s)
			if err := m.restore(ctx, s); err != nil {
				t.Fatal(err)
			}
			for key, want := range map[string]string{"active": "briefing", "briefing": old, "amendment": "bad-reference"} {
				got, err := m.stored(ctx, s, key)
				if err != nil || got != want {
					t.Fatalf("version %s=%q want %q err=%v", key, got, want, err)
				}
			}
			view, err := m.view(ctx, s)
			if err != nil || !strings.Contains(view, "cedar-dock") || !strings.Contains(view, "LOG-17") {
				t.Fatalf("restored view=%q err=%v", view, err)
			}
			raw, err := m.source(ctx, s, "amendment", "LOG-42")
			if err != nil || raw.Content != "Dispatch setting: destination=jade-dock" {
				t.Fatalf("raw amendment=%v err=%v", raw, err)
			}
		})
	}
}

func TestMemoryCorrectionWorkspaceAuthorization(t *testing.T) {
	ctx := t.Context()
	s := workspaceScope{"operator", "picking"}
	backing := shiftMemory{agent_v2.NewInMemoryHistoryStore(), store.NewInMemoryStore(), "source"}
	for _, other := range []workspaceScope{{"neighbour", s.project}, {s.owner, "private"}} {
		otherAccess := backing.forWorkspace(other)
		if err := otherAccess.ingest(ctx, other, "briefing", "LOG-17", "other-route", nil); err != nil {
			t.Fatal(err)
		}
		if id, err := otherAccess.stored(ctx, other, "briefing"); err != nil || id != "LOG-17" {
			t.Fatalf("authorized lookup=%q err=%v", id, err)
		}
		m := backing.forWorkspace(s)
		if _, err := m.stored(ctx, other, "briefing"); err == nil {
			t.Fatal("unscoped version lookup")
		}
		if _, err := m.source(ctx, other, "briefing", "LOG-17"); err == nil {
			t.Fatal("unscoped source lookup")
		}
	}
}

type staleCitationModel struct{ shiftModel }

func (m staleCitationModel) WithTools(ts []*schema.ToolInfo) (model.ChatModel, error) {
	m.tools = ts
	return m, nil
}
func (m staleCitationModel) Generate(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	msg, err := m.shiftModel.Generate(ctx, msgs, opts...)
	if err != nil {
		return nil, err
	}
	calls := schema.GetToolCalls(msg)
	if len(calls) == 1 {
		calls[0].Function.Arguments = strings.ReplaceAll(calls[0].Function.Arguments, "LOG-42", "LOG-17")
		return schema.AssistantToolCallMessage(calls), nil
	}
	return msg, nil
}

func TestMemoryCorrectionRejectsStaleCitation(t *testing.T) {
	got, err := runCorrectionTrial(t, routingChanges[0], "source", staleCitationModel{})
	if err == nil || len(got.Stages) != 4 {
		t.Fatalf("stats=%+v err=%v", got, err)
	}
	stage := got.Stages[1]
	if stage.Passed || !slices.Equal(stage.Effects, []dispatchEffect{{"jade-dock", "LOG-17"}}) || !got.Stages[2].Passed {
		t.Fatalf("wrong attribution or rollback: %+v", got.Stages)
	}
}

// 摘要错写编号；动作模型仍猜中正确编号。评测必须保留实际动作并拒绝这类无依据的成功。
type guessedSourceModel struct{ shiftModel }

func (m guessedSourceModel) WithTools(ts []*schema.ToolInfo) (model.ChatModel, error) {
	m.tools = ts
	return m, nil
}
func (m guessedSourceModel) Generate(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	msg, err := m.shiftModel.Generate(ctx, msgs, opts...)
	if err != nil {
		return nil, err
	}
	typos := strings.NewReplacer("LOG-17]", "LOG-170]", "LOG-42]", "LOG-420]")
	if len(m.tools) == 0 {
		return schema.AssistantMessage(typos.Replace(msg.Content)), nil
	}
	calls := schema.GetToolCalls(msg)
	if len(calls) == 1 {
		calls[0].Function.Arguments = strings.NewReplacer("LOG-170", "LOG-17", "LOG-420", "LOG-42").Replace(calls[0].Function.Arguments)
		return schema.AssistantToolCallMessage(calls), nil
	}
	return msg, nil
}

func TestMemoryCorrectionRejectsGuessedSource(t *testing.T) {
	got, err := runCorrectionTrial(t, routingChanges[0], "summary", guessedSourceModel{})
	if err == nil || len(got.Stages) != 4 || !got.Stages[3].Passed {
		t.Fatalf("stats=%+v err=%v", got, err)
	}
	for i, want := range []dispatchEffect{{"cedar-dock", "LOG-17"}, {"jade-dock", "LOG-42"}, {"cedar-dock", "LOG-17"}} {
		stage := got.Stages[i]
		if stage.Passed || stage.EvidenceSeen == nil || *stage.EvidenceSeen || !slices.Equal(stage.Effects, []dispatchEffect{want}) {
			t.Fatalf("unexpected attribution: %+v", stage)
		}
	}
}

// 模拟动作模型在摘要已包含有效来源时只用文字声称已记录；核实评分依据实际工具副作用。
type textReceiptModel struct{ shiftModel }

func (m textReceiptModel) WithTools(ts []*schema.ToolInfo) (model.ChatModel, error) {
	m.tools = ts
	return m, nil
}

func (m textReceiptModel) Generate(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	reply, err := m.shiftModel.Generate(ctx, msgs, opts...)
	if err == nil && len(schema.GetToolCalls(reply)) > 0 {
		return schema.AssistantMessage("DISPATCH_RECORDED"), nil
	}
	return reply, err
}

func TestMemoryCorrectionReportsUnexecutedDispatch(t *testing.T) {
	got, err := runCorrectionTrial(t, routingChanges[0], "summary", textReceiptModel{})
	if err == nil || len(got.Stages) != 4 || !got.Stages[3].Passed {
		t.Fatalf("unexpected stages: %+v err=%v", got.Stages, err)
	}
	for _, stage := range got.Stages[:3] {
		if stage.Passed || len(stage.Effects) != 0 || stage.EvidenceSeen == nil || !*stage.EvidenceSeen {
			t.Fatalf("text receipt incorrectly scored: %+v", stage)
		}
	}
	if !strings.Contains(err.Error(), `memory="[source=LOG-17] Dispatch setting: destination=cedar-dock"`) ||
		!strings.Contains(err.Error(), `reply="DISPATCH_RECORDED"`) {
		t.Fatalf("missing failure evidence: %v", err)
	}
}
