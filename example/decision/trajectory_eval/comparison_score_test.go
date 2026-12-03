package main

import (
	"context"
	"errors"
	"testing"
	"time"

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

const comparisonTimeout = 120 * time.Second

// finishComparison 在原始记录和统一计分之前结算同一个观察窗，保留迟到调用的用量和原始错误。
func finishComparison(ctx context.Context, start time.Time, err error) (int64, error) {
	elapsed := time.Since(start)
	cutoff := ctx.Err()
	if cutoff == nil && elapsed > comparisonTimeout {
		cutoff = context.DeadlineExceeded
	}
	if cutoff != nil && !errors.Is(err, cutoff) {
		err = errors.Join(err, cutoff)
	}
	return elapsed.Milliseconds(), err
}

func TestComparisonDeadlineKeepsObservedTimeAndCause(t *testing.T) {
	rootCause := errors.New("late model response")
	for _, original := range []error{nil, rootCause} {
		elapsed, err := finishComparison(t.Context(), time.Now().Add(-comparisonTimeout-time.Second), original)
		if elapsed < comparisonTimeout.Milliseconds() || !errors.Is(err, context.DeadlineExceeded) || (original != nil && !errors.Is(err, original)) {
			t.Fatalf("迟到记录丢失截止状态或原始错误，elapsed=%d err=%v", elapsed, err)
		}
	}
	if _, err := finishComparison(t.Context(), time.Now(), nil); err != nil {
		t.Fatalf("及时完成被判失败：%v", err)
	}
}

// logComparison 以实际交付物、写入和断言结果计分；提前停在审批点的试验保留剩余观察窗。
func logComparison(t *testing.T, group, name string, tokens tokenMetrics, elapsed int64, questions, pending int, wait float64, err error) {
	t.Helper()
	r := comparisonScore(group, name, tokens, elapsed, questions, pending, wait, err)
	r.Trace = r.Trace && !t.Failed()
	evaltest.Log(t, r)
}

func comparisonScore(group, name string, tokens tokenMetrics, elapsed int64, questions, pending int, wait float64, err error) evalreport.Trial {
	ms := float64(elapsed)
	r := evalreport.Trial{
		Group: group, Case: name, State: "terminal", Success: err == nil, Trace: err == nil,
		ElapsedMS: &ms, Questions: questions, Pending: pending,
		Usage: evalreport.Usage{Input: tokens.Input, Output: tokens.Output, Read: tokens.Read, Write: tokens.Write,
			Complete: tokens.Unknown == 0, CacheKnown: !tokens.MissingSplit && tokens.Unknown == 0},
	}
	horizon := float64(comparisonTimeout.Milliseconds())
	if ms > horizon || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		ms = min(ms, horizon)
		r.State = "censored"
		r.Pending = 0
		r.Success = false
		r.Trace = false
	} else if pending > 0 {
		r.State = "pending"
		r.Success = false
		wait += horizon - ms
		ms = horizon
	}
	if questions > 0 {
		r.WaitMS = &wait
	}
	return r
}

func TestComparisonStopsWaitWhenObservationIsCancelled(t *testing.T) {
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		row := comparisonScore("test", "approval", tokenMetrics{}, 10, 1, 1, 2, cause)
		if row.State != "censored" || row.Pending != 0 || row.Success || row.Trace || *row.ElapsedMS != 10 || *row.WaitMS != 2 {
			t.Fatalf("取消后的等待被外推到完整观察窗：%+v", row)
		}
	}
	row := comparisonScore("test", "approval", tokenMetrics{}, 10, 1, 1, 2, nil)
	if row.State != "pending" || row.Pending != 1 || row.Success || *row.WaitMS != float64(comparisonTimeout.Milliseconds()-8) {
		t.Fatalf("仍然待答的试验未记录剩余观察窗：%+v", row)
	}
}
