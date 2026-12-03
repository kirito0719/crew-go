package main

import (
	"errors"
	"testing"

	"crew-go/compose_v2"
)

func TestRecorderOnlyKeepsCommittedSnapshots(t *testing.T) {
	r := &recCp{InMemoryCheckpointer: compose_v2.NewInMemoryCheckpointer()}
	if err := r.SaveNS(t.Context(), "sid", "", &compose_v2.Checkpoint{GraphID: "first"}); err != nil {
		t.Fatal(err)
	}
	err := r.SaveNS(t.Context(), "sid", "", &compose_v2.Checkpoint{GraphID: "second"})
	if !errors.Is(err, compose_v2.ErrGraphIDConflict) {
		t.Fatalf("conflicting save: %v", err)
	}
	snapshots := r.dataCopy()
	if r.count() != 1 || len(snapshots) != 1 {
		t.Fatalf("saves=%d snapshots=%d", r.count(), len(snapshots))
	}
	cp, err := compose_v2.UnmarshalCheckpoint(snapshots[0])
	if err != nil || cp.GraphID != "first" {
		t.Fatalf("snapshot=%v err=%v", cp, err)
	}
}
