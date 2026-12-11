package sql_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"crew-go/compose_v2"
	"crew-go/schema"
	crewsql "crew-go/sql"
)

// 两版审批示例只接受 CNY 的非负整数分，缺字段和无法无损回退的币种均拒绝。
type approvalMoney struct {
	Minor    *int64 `json:"minor"`
	Currency string `json:"currency"`
}

func approvalMinor(version, raw string) (int64, error) {
	var state struct {
		Cents  *int64         `json:"cents"`
		Amount *approvalMoney `json:"amount"`
	}
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		return 0, err
	}
	switch version {
	case "v1":
		if state.Cents != nil && state.Amount == nil && *state.Cents >= 0 {
			return *state.Cents, nil
		}
	case "v2":
		if state.Cents == nil && state.Amount != nil && state.Amount.Currency == "CNY" && state.Amount.Minor != nil && *state.Amount.Minor >= 0 {
			return *state.Amount.Minor, nil
		}
	}
	return 0, fmt.Errorf("invalid %s approval amount", version)
}

func TestSimulationApprovalStateUpgradeAndRollback(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	newBackend := func() *crewsql.Checkpointer {
		cp := crewsql.NewCheckpointer(newSQLiteDB(t), crewsql.SQLite{})
		if err := cp.Setup(ctx); err != nil {
			t.Fatal(err)
		}
		return cp
	}
	original, candidate, rollback := newBackend(), newBackend(), newBackend()
	input := compose_v2.LastValue[string]("payment")
	var receipts []string
	graph := func(version string) *compose_v2.Graph {
		b := compose_v2.NewBuilder().WithName("payment")
		compose_v2.WithChannel(b, input)
		b.AddNode("approve", func(ctx context.Context, ch compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
			reply, err := compose_v2.Ask(ctx, &compose_v2.AskQuery{Question: "approve payment"})
			if err != nil {
				return nil, err
			}
			raw, ok := compose_v2.Get(ch, input)
			if !ok || reply.Content != "yes" {
				return nil, errors.New("missing approval")
			}
			minor, err := approvalMinor(version, raw)
			if err != nil {
				return nil, err
			}
			receipts = append(receipts, fmt.Sprintf("%s:%d", version, minor))
			return nil, nil
		}).AddEdge(compose_v2.StartNode, "approve").AddEdge("approve", compose_v2.EndNode)
		g, err := b.Compile()
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	const sid = "synthetic-payment"
	run := func(cp *crewsql.Checkpointer, version string, opt compose_v2.RunOption) error {
		return compose_v2.Run(ctx, graph(version), compose_v2.NewChannelManager(), compose_v2.WithSessionID(sid), compose_v2.WithCheckpointer(cp), opt)
	}
	err := run(original, "v1", compose_v2.WithInitialWrites(compose_v2.Write(input, `{"cents":1250}`)))
	if _, ok := compose_v2.IsInterrupt(err); !ok {
		t.Fatalf("expected approval: %v", err)
	}
	load := func(cp *crewsql.Checkpointer) *compose_v2.Checkpoint {
		snap, err := cp.LoadNS(ctx, sid, "")
		if err != nil || snap == nil || len(snap.PendingInterrupts) != 1 {
			t.Fatalf("missing pending approval: %+v %v", snap, err)
		}
		return snap
	}
	id := load(original).PendingInterrupts[0].InterruptID
	// 从后端快照复制到独立库，保持任务身份和问题 ID，只转换业务 channel。
	migrate := func(from, to *crewsql.Checkpointer, version string) error {
		snap := load(from)
		tagged := snap.Channels["payment"]
		var raw string
		if err := json.Unmarshal(tagged.Data, &raw); err != nil {
			return err
		}
		minor, err := approvalMinor(version, raw)
		if err != nil {
			return err
		}
		next := fmt.Sprintf(`{"amount":{"minor":%d,"currency":"CNY"}}`, minor)
		if version == "v2" {
			next = fmt.Sprintf(`{"cents":%d}`, minor)
		}
		tagged.Data, err = json.Marshal(next)
		if err != nil {
			return err
		}
		snap.Channels["payment"] = tagged
		return to.SaveNS(ctx, sid, "", snap)
	}
	if err := migrate(original, candidate, "v1"); err != nil {
		t.Fatal(err)
	}
	if err := migrate(candidate, rollback, "v2"); err != nil {
		t.Fatal(err)
	}
	for _, deploy := range []struct {
		cp      *crewsql.Checkpointer
		version string
	}{{candidate, "v2"}, {rollback, "v1"}} {
		if got := load(deploy.cp).PendingInterrupts[0].InterruptID; got != id || id == "" {
			t.Fatalf("question changed: %q", got)
		}
		if err := run(deploy.cp, deploy.version, compose_v2.WithResumeAnswers(map[string]*schema.Message{id: schema.UserMessage("yes")})); err != nil {
			t.Fatal(err)
		}
		if exists, err := deploy.cp.ExistsNS(ctx, sid, ""); err != nil || exists {
			t.Fatalf("completed archive remains: %v %v", exists, err)
		}
	}
	if fmt.Sprint(receipts) != "[v2:1250 v1:1250]" || load(original).PendingInterrupts[0].InterruptID != id {
		t.Fatalf("unexpected receipts or changed source: %v", receipts)
	}
	for _, bad := range []string{`{"amount":{"minor":1250,"currency":"USD"}}`, `{"amount":{"currency":"CNY"}}`} {
		snap := load(original)
		tagged := snap.Channels["payment"]
		tagged.Data, err = json.Marshal(bad)
		if err != nil {
			t.Fatal(err)
		}
		snap.Channels["payment"] = tagged
		if err := candidate.SaveNS(ctx, sid, "", snap); err != nil {
			t.Fatal(err)
		}
		if err := migrate(candidate, rollback, "v2"); err == nil {
			t.Fatal("accepted incompatible amount")
		}
		if exists, err := rollback.ExistsNS(ctx, sid, ""); err != nil || exists {
			t.Fatalf("failed conversion published archive: %v %v", exists, err)
		}
	}
}
