package compose_v2_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"crew-go/compose_v2"
)

func TestDiffCheckpointsProgressAndPrivacy(t *testing.T) {
	before := &compose_v2.Checkpoint{
		TaskID: "secret-task", Status: compose_v2.CPStatusPending,
		PendingInterrupts: []*compose_v2.AskQuery{{Question: "secret question", InterruptID: "secret-id"}},
		CompletedFrontier: []compose_v2.FrontierMember{{NodeID: "secret-step"}},
		Caller:            &compose_v2.NestedCaller{Owner: "secret-owner"},
		RecipientKey:      []byte("secret-key"),
	}
	after := &compose_v2.Checkpoint{
		TaskID: "secret-other", Status: compose_v2.CPStatusCompleted,
		ConsumedAnswers:   []string{"secret-id"},
		CompletedFrontier: []compose_v2.FrontierMember{{NodeID: "secret-step"}, {NodeID: "secret-next"}},
		Caller:            &compose_v2.NestedCaller{Owner: "secret-owner", Result: json.RawMessage(`{"secret-result":"secret-body"}`)},
	}
	d, err := compose_v2.DiffCheckpoints(before, after)
	if err != nil {
		t.Fatal(err)
	}
	if d.Before.Status != "pending" || d.After.Status != "completed" || d.Before.Pending != 1 || d.After.Pending != 0 || d.After.Completed != 2 ||
		d.After.ConsumedAnswers != 1 || d.Before.CallerResult || !d.After.CallerResult {
		t.Fatalf("summaries: %+v", d)
	}
	var fields []string
	for _, c := range d.Changes {
		fields = append(fields, c.Field)
	}
	if !slices.Equal(fields, []string{"caller.result", "completed_frontier", "consumed_answers", "pending_interrupts", "recipient_key", "status", "task_id"}) {
		t.Fatal(fields)
	}
	for i, want := range []int{1, 0, 0} {
		if index := d.Changes[i+1].FirstIndex; index == nil || *index != want {
			t.Fatalf("index: %+v", d.Changes)
		}
	}
	data, err := json.Marshal(d)
	if err != nil || bytes.Contains(data, []byte("secret")) || bytes.Contains(data, []byte("c2VjcmV0")) {
		t.Fatal("sensitive data in diff")
	}
}

func TestDiffCheckpointsUsesWireSemantics(t *testing.T) {
	parse := func(raw string) *compose_v2.Checkpoint {
		t.Helper()
		cp, err := compose_v2.UnmarshalCheckpoint([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		return cp
	}
	a := parse(`{"channels":{"private":{"type":"value","data":{"b":9007199254740992,"a":[1,2]}},"old":{"type":"x","data":null}}}`)
	b := parse(`{"channels":{"old":{"type":"x","data":null},"private":{"type":"value","data":{"a":[1,2],"b":9007199254740992}}}}`)
	c := parse(`{"channels":{"new":{"type":"x","data":null},"private":{"type":"value","data":{"a":[1,2],"b":9007199254740993}}}}`)
	original := slices.Clone(a.Channels["private"].Data)
	diff, err := compose_v2.DiffCheckpoints(a, b)
	if err != nil || len(diff.Changes) != 0 {
		t.Fatalf("key order: %+v %v", diff, err)
	}
	want := []compose_v2.CheckpointChange{{Field: "channels", Added: 1, Removed: 1, Modified: 1}}
	for range 10 {
		got, err := compose_v2.DiffCheckpoints(a, c)
		if err != nil || !reflect.DeepEqual(got.Changes, want) {
			t.Fatalf("map diff: %+v %v", got, err)
		}
	}
	if !bytes.Equal(original, a.Channels["private"].Data) {
		t.Fatal("mutated input")
	}
	b.ConsumedAnswers = []string{"a", "b"}
	c.ConsumedAnswers = []string{"b", "a"}
	got, err := compose_v2.DiffCheckpoints(b, c)
	if err != nil || len(got.Changes) != 2 || got.Changes[1].FirstIndex == nil || *got.Changes[1].FirstIndex != 0 {
		t.Fatalf("array order: %+v %v", got, err)
	}
}

func TestDiffCheckpointsRejectsInvalidInputs(t *testing.T) {
	invalid := &compose_v2.Checkpoint{Caller: &compose_v2.NestedCaller{Result: json.RawMessage("secret!")}}
	valid := &compose_v2.Checkpoint{}
	for _, pair := range [][2]*compose_v2.Checkpoint{{nil, valid}, {valid, nil}, {invalid, valid}, {valid, invalid}} {
		if _, err := compose_v2.DiffCheckpoints(pair[0], pair[1]); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal("expected sanitized error")
		}
	}
}

func TestDiffCheckpointsParentTransfer(t *testing.T) {
	load := func(cleared string) *compose_v2.Checkpoint {
		t.Helper()
		cp, err := compose_v2.UnmarshalCheckpoint([]byte(`{"status":32,"node_states":{"secret-transfer":{"type":"compose_v2.nestedTransfer","data":{"source":{"status":5,"caller":{"result":{"secret":"private"}}},"cleared":` + cleared + `}}}}`))
		if err != nil {
			t.Fatal(err)
		}
		return cp
	}
	d, err := compose_v2.DiffCheckpoints(load("false"), load("true"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(d)
	if err != nil || d.Before.Transfers != 1 || d.After.Transfers != 1 || d.Before.ClearedTransfers != 0 || d.After.ClearedTransfers != 1 ||
		d.After.StatusCode != 32 || d.After.Status != "unknown" || bytes.Contains(data, []byte("secret")) || bytes.Contains(data, []byte("private")) {
		t.Fatal("missing transfer progress or exposed receipt")
	}
}
