package agent_v2

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"crew-go/schema"
)

// 只读查询不产生本轮的摘要覆盖证明。
func historyPrior(ctx context.Context, hc *historyConfig, owner string, mode HandoffHistoryMode, need int) ([]*schema.Message, bool) {
	return (*historyCoverage)(nil).historyPrior(ctx, hc, owner, mode, need)
}

func TestHistoryProjection_ExactAndLegacyReplies(t *testing.T) {
	declare := func(batch string) *schema.Message {
		m := stampHistoryAgent(tcMsg(tc("shared", "lookup")), "member", "", "task")
		m.Annotations[toolCallBatchIDAnnotation] = batch
		return m
	}
	respond := func(batch string) *schema.Message {
		m := stampHistoryAgent(schema.ToolResultMessage("shared", batch), "member", "", "task")
		if batch != "" {
			m.Annotations[ToolCallInstanceIDExtraKey] = batch + "/tool/0"
		}
		return m
	}
	a, b, old := declare("A"), declare("B"), declare("")
	ra, rb, legacy := respond("A"), respond("B"), respond("")
	for _, tt := range []struct {
		name        string
		input, want []*schema.Message
	}{
		{"实例反序", []*schema.Message{a, b, rb, ra}, []*schema.Message{ra, rb}},
		{"混合历史优先精确配对", []*schema.Message{a, b, legacy, ra}, []*schema.Message{ra, legacy}},
		{"未标记的旧声明", []*schema.Message{old, a, ra, rb}, []*schema.Message{rb, ra}},
		{"不能抢不相符的实例", []*schema.Message{a, rb}, []*schema.Message{nil}},
		{"重复回执不能认领其他声明", []*schema.Message{a, old, ra, ra}, []*schema.Message{ra, nil}},
		{"旧结果不能认领未来声明", []*schema.Message{legacy, a}, []*schema.Message{nil}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got []*schema.Message
			for _, p := range pairToolResults(tt.input) {
				got = append(got, p.result)
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("配对 %v，期望 %v", got, tt.want)
			}
		})
	}

	// 当前页只剩 A 的声明和 B 的结果，即使原始调用 ID 一样也要继续翻页。
	window := []*schema.Message{schema.UserMessage("前文"), a, schema.AssistantMessage("间隔"), rb}
	if priorWindowSatisfied(window, 1) {
		t.Error("漏读跨页的真实声明")
	}
	window[3] = ra
	if !priorWindowSatisfied(window, 1) {
		t.Error("完整配对时不应继续翻页")
	}

	// 同一批里也可能复用供应商 ID。放弃时只给缺结果的第 0 项补写。
	batch := stampHistoryAgent(tcMsg(tc("shared", "first"), tc("shared", "second")), "member", "", "task")
	batch.Annotations[toolCallBatchIDAnnotation] = "A"
	second := respond("A")
	second.Annotations[ToolCallInstanceIDExtraKey] = "A/tool/1"
	input := []*schema.Message{batch, second}
	if pending := danglingToolCalls(input); len(pending) != 1 || pending[0].instance != "A/tool/0" {
		t.Fatalf("缺少第一项的回执，实际 %v", pending)
	}
	got := dropDanglingToolCalls(input)
	if len(got) != 3 || got[2] != second || got[1].Annotations[ToolCallInstanceIDExtraKey] != "A/tool/0" {
		t.Error("未完成记录的占位没有继承对应实例")
	}
}

type projectionProofStore struct {
	*InMemoryHistoryStore
	queries []HistoryQuery
	fail    bool
}

func (s *projectionProofStore) Load(ctx context.Context, key HistoryKey, q HistoryQuery) (HistoryPage, error) {
	s.queries = append(s.queries, q)
	if s.fail {
		return HistoryPage{}, errors.New("proof unavailable")
	}
	return s.InMemoryHistoryStore.Load(ctx, key, q)
}

func TestHistoryProjection_BoundaryCoverageChecks(t *testing.T) {
	ctx := t.Context()
	key := HistoryKey{Owner: "owner", ConvID: "proof"}
	hs := &projectionProofStore{InMemoryHistoryStore: NewInMemoryHistoryStore()}
	boundary := schema.UserMessage("summary")
	boundary.Annotations = map[string]any{}
	const task = "pending"
	attempt := historyAttemptPrefix(task) + "pending-attempt"
	var excluded excludedAttempts
	excluded.add(attempt)
	excluded.add(attempt)
	excluded.stamp(boundary)
	at, ok, err := hs.AppendAfter(ctx, key, "", []*schema.Message{boundary}, 0)
	if err != nil || !ok {
		t.Fatalf("写入边界失败 %v", err)
	}
	view := historyCommitView{source: historySource{task: "reader", store: hs, key: key}, coverage: &historyCoverage{valid: true}}
	canReuse := func() bool { return view.boundaryCurrent(ctx, boundary, at) }
	if !canReuse() || !slices.Equal(view.coverage.excluded, excluded) {
		t.Fatal("无变化时不能丢掉再次压缩所依赖的尝试")
	}
	if len(hs.queries) != 1 || hs.queries[0].After != at || !slices.Equal(hs.queries[0].MessageIDs(), []string{historyCommitID(attempt)}) {
		t.Fatalf("核验应只读边界后的目标提交 %v", hs.queries)
	}
	hs.fail = true
	if canReuse() {
		t.Fatal("查证失败不能信任旧摘要")
	}
	hs.fail = false
	addProof := func(id string) {
		m := stampHistoryAgent(schema.SystemMessage(""), "", "", task)
		m.ID = historyCommitID(id)
		m.Annotations[historyCommitAnnotation] = id
		if err := hs.Append(ctx, key, []*schema.Message{m}); err != nil {
			t.Fatal(err)
		}
	}
	addProof(historyAttemptPrefix(task) + "sibling")
	if !canReuse() {
		t.Fatal("其他尝试的提交不应影响此边界")
	}
	addProof(attempt)
	if canReuse() {
		t.Fatal("迟交后旧摘要应失效")
	}
	for i := range historyPageMin + 1 {
		excluded.add(historyAttemptPrefix(task) + fmt.Sprint(i))
	}
	excluded.stamp(boundary)
	if !slices.Equal(excluded, excludedAttempts{anyHistoryCommit}) || canReuse() {
		t.Fatal("依赖超过一页应退化到核对所有新提交")
	}
	if q := hs.queries[len(hs.queries)-1]; q.After != at || q.MessageIDs() != nil {
		t.Fatalf("降级核验应只读尾段，实际 %v", q)
	}
	// 新边界后没有任何提交。外部读者可复用，嵌套成员可能已经在同一任务中接纳了兄弟结果。
	tail, err := hs.Load(ctx, key, HistoryQuery{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	at, ok, err = hs.AppendAfter(ctx, key, tail.Start, []*schema.Message{boundary}, 0)
	if err != nil || !ok || !canReuse() {
		t.Fatalf("普通读者应能复用刚写入的边界 %v", err)
	}
	if view.boundaryCurrent(openHistoryReceipt(ctx), boundary, at) {
		t.Fatal("排除项溢出后，嵌套调用不能证明当前任务没有局部接纳")
	}
}
