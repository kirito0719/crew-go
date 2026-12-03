package main

import (
	"context"
	"errors"
	"testing"

	"crew-go/internal/evalreport"
	"crew-go/internal/evaltest"
)

type tokenMetrics struct {
	MissingSplit bool `json:"missing_cache_split,omitempty"`
	Input        int  `json:"input_tokens"`
	Output       int  `json:"output_tokens"`
	Unknown      int  `json:"calls_without_usage"`
	Read         int  `json:"cache_read_tokens"`
	Write        int  `json:"cache_write_tokens"`
}

// logComparison 以实际交付物、写入和断言结果计分；提前停在审批点的试验保留剩余观察窗。
func logComparison(t *testing.T, group, name string, tokens tokenMetrics, elapsed int64, questions, pending int, wait float64, err error) {
	t.Helper()
	ms := float64(elapsed)
	r := evalreport.Trial{
		Group: group, Case: name, State: "terminal", Success: err == nil, Trace: err == nil && !t.Failed(),
		ElapsedMS: &ms, Questions: questions, Pending: pending,
		Usage: evalreport.Usage{Input: tokens.Input, Output: tokens.Output, Read: tokens.Read, Write: tokens.Write,
			Complete: tokens.Unknown == 0, CacheKnown: !tokens.MissingSplit && tokens.Unknown == 0},
	}
	if pending > 0 {
		r.State = "pending"
		r.Success = false
		remaining := max(0, 120000-ms)
		wait += remaining
		ms += remaining
	} else if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		r.State = "censored"
		r.Success = false
	}
	if ms > 120000 {
		ms = 120000
		r.State = "censored"
		r.Pending = 0
		r.Success = false
		r.Trace = false
	}
	if questions > 0 {
		r.WaitMS = &wait
	}
	evaltest.Log(t, r)
}
