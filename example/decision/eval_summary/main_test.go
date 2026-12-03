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

func TestArchivedBilledCost(t *testing.T) {
	for _, tc := range []struct{ format, marker string }{
		{"retrieval", `"read_requests":2`},
		{"memory", `"stages":null`},
	} {
		t.Run(tc.format, func(t *testing.T) {
			const prefix = `{"provider":"p","model":"m","case":"c","mode":"x","outcome":"provider_error","input_tokens":2,"output_tokens":1,"calls_without_usage":0,`
			row := prefix + tc.marker
			for _, tcBill := range []struct {
				suffix string
				known  int
				amount float64
			}{
				{"}", 0, 0},
				{`,"billed_cost":null}`, 0, 0},
				{`,"billed_cost":0}`, 1, 0},
				{`,"billed_cost":0.25}`, 1, 0.25},
			} {
				var out bytes.Buffer
				if err := report(strings.NewReader(row+tcBill.suffix), &out, tc.format, 1, evalreport.Unpriced()); err != nil {
					t.Fatal(err)
				}
				var got struct{ Groups []evalreport.Summary }
				if err := json.Unmarshal(out.Bytes(), &got); err != nil || len(got.Groups) != 1 {
					t.Fatalf("输出 %s，错误 %v", out.String(), err)
				}
				bill := got.Groups[0].Bill
				if bill.KnownTrials != tcBill.known || bill.KnownSubtotal != tcBill.amount || bill.PerSuccess != nil {
					t.Errorf("输入 %s 的账单 %+v", tcBill.suffix, bill)
				}
			}
			var out bytes.Buffer
			if err := report(strings.NewReader(row+`,"billed_cost":-1}`), &out, tc.format, 1, evalreport.Unpriced()); err == nil || out.Len() != 0 {
				t.Fatalf("负账单产生了报告，err=%v", err)
			}
		})
	}
}

func TestArchiveReplaysObservedCacheAndCancellation(t *testing.T) {
	const row = `{"provider":"p","model":"m","case":"c","mode":"x","outcome":"cancelled","stages":null,"read_requests":1,"input_tokens":12,"output_tokens":3,"calls_without_usage":0`
	for _, format := range []string{"memory", "retrieval"} {
		for _, tc := range []struct {
			extra       string
			read, write int
			known       bool
		}{
			{"", 0, 0, false},
			{`,"cache_read_tokens":0,"cache_write_tokens":0`, 0, 0, false},
			{`,"cache_read_tokens":5,"cache_write_tokens":2`, 5, 2, true},
			{`,"cache_read_tokens":5,"cache_write_tokens":2,"missing_cache_split":true`, 5, 2, false},
			{`,"cache_read_tokens":5`, 5, 0, false},
		} {
			tr, err := decode([]byte(row+tc.extra+"}"), format, map[[2]string]int{})
			if err != nil || tr.State != "censored" || tr.Success || tr.Usage.Read != tc.read || tr.Usage.Write != tc.write || tr.Usage.CacheKnown != tc.known {
				t.Fatalf("format=%s fields=%s state=%s usage=%+v err=%v", format, tc.extra, tr.State, tr.Usage, err)
			}
		}
	}
}
