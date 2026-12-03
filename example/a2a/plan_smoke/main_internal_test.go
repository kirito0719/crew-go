package main

import (
	"testing"

	"crew-go/schema"
)

func TestWorkerCountsOnlySuccessfulCompleteCode(t *testing.T) {
	p := &workerReceipts{}
	for _, tc := range []struct {
		output  string
		success bool
		want    int64
	}{
		{"SECRET-77410", true, 0},
		{"SECRET-7741", false, 0},
		{"结果是 **SECRET-7741**。", true, 1},
	} {
		out := &schema.ToolOutput{Result: &schema.ToolCallResult{Success: tc.success, Output: tc.output}}
		if _, err := p.OnToolEnd(t.Context(), nil, out); err != nil || p.calls.Load() != tc.want {
			t.Fatalf("output=%q count=%d err=%v", tc.output, p.calls.Load(), err)
		}
	}
}
