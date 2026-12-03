package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"crew-go/internal/evalreport"
)

func TestArchivedCodeModeAndMemory(t *testing.T) {
	for _, tc := range []struct {
		file, format string
		groups, n    int
	}{{"code-mode-onepaas", "retrieval", 2, 12}, {"memory-correction-onepaas", "memory", 3, 6}} {
		f, err := os.Open("../trajectory_eval/" + tc.file + ".jsonl")
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		err = report(f, &out, tc.format, 3, evalreport.Unpriced())
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Mode   string               `json:"report_mode"`
			Groups []evalreport.Summary `json:"groups"`
		}
		if err := json.Unmarshal(out.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.Mode != "offline_replay" || len(got.Groups) != tc.groups {
			t.Fatal(out.String())
		}
		for _, s := range got.Groups {
			if s.Success != tc.n || s.PassAll != tc.n/3 || s.Terminated.N != tc.n || s.UnknownCache != tc.n || s.Estimate.PerSuccess != nil || s.Bill.PerSuccess != nil {
				t.Fatalf("%+v", s)
			}
		}
	}
}

func TestReplayRejectsIncompleteInput(t *testing.T) {
	for _, input := range []string{"{}", `{"group":"g","source":"fresh","case":"x","run":1,"state":"terminal","business_success":true,"trace_passed":true,"human_questions":0,"pending_questions":0,"usage":{"complete":true}}`, `{"evaluation":{"group":"g","case":"c","state":"terminal","run":1,"source":"fresh"}}`, "{"} {
		var out bytes.Buffer
		if err := report(strings.NewReader(input), &out, "trial", 1, evalreport.Unpriced()); err == nil || out.Len() != 0 {
			t.Fatalf("input=%s output=%s err=%v", input, out.String(), err)
		}
	}
}
