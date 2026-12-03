package evalreport_test

import (
	"math"
	"testing"

	"crew-go/internal/evalreport"
)

func num(n float64) *float64 { return &n }

func TestCohortsCutoffAndCost(t *testing.T) {
	p := evalreport.Prices{Input: 10, Read: 1, Write: 20, Output: 50}
	u := evalreport.Usage{Complete: true, CacheKnown: true, Input: 100, Read: 60, Write: 20, Output: 10}
	a := evalreport.Trial{Group: "g", Source: "fresh", Run: 1, Case: "deliver", State: "terminal", Success: true, Trace: true, ElapsedMS: num(2), Usage: u, Billed: num(3)}
	b := a
	b.Run = 2
	b.Success = false
	b.Trace = false
	b.ElapsedMS = num(7)
	b.Billed = num(5)
	c := a
	c.Case = "ask"
	c.State = "pending"
	c.Success = false
	c.ExpectPending = true
	c.Questions = 2
	c.Pending = 1
	c.WaitMS = num(91)
	c.ElapsedMS = num(100)
	d := c
	d.Run = 2
	rows := []evalreport.Trial{a, b, c, d}
	s, err := evalreport.Summarize(rows, 2, p)
	if err != nil {
		t.Fatal(err)
	}
	if s.CompleteCases != 2 || s.PassAny != 1 || s.PassAll != 0 || s.Success != 1 || s.TraceRate != .75 || s.HumanRate != .5 || s.TerminalRate != .5 || s.ExpectedPending != 2 || s.Pending != 2 {
		t.Fatalf("业务与轨迹分母错误 %+v", s)
	}
	if s.Observed.N != 4 || *s.Observed.P95 != 100 || s.Terminated.N != 2 || *s.Terminated.P95 != 7 || s.Censored.N != 2 || s.Wait.N != 2 || *s.Wait.P95 != 91 {
		t.Fatalf("P95 错误 %+v", s)
	}
	want := 4 * (20.*10 + 60*1 + 20*20 + 10*50) / 1e6
	if s.Estimate.KnownTrials != 4 || math.Abs(*s.Estimate.PerSuccess-want) > 1e-12 || *s.Bill.PerSuccess != 14 {
		t.Fatalf("每成功任务成本 %+v %+v", s.Estimate, s.Bill)
	}
	b.Usage.Complete = false
	b.Billed = nil
	s, err = evalreport.Summarize([]evalreport.Trial{a, b}, 2, p)
	if err != nil || s.UnknownUsage != 1 || s.Estimate.PerSuccess != nil || s.Bill.PerSuccess != nil || s.Estimate.KnownTrials != 1 || math.Abs(s.Estimate.KnownSubtotal-want/2) > 1e-12 {
		t.Fatalf("部分计费 %+v %v", s, err)
	}
	s, err = evalreport.Summarize([]evalreport.Trial{c}, 2, p)
	if err != nil || s.IncompleteCases != 1 || s.AtKRate != nil || s.Estimate.KnownSubtotal == 0 || s.Estimate.PerSuccess != nil || s.Terminated.N != 0 || s.Terminated.P95 != nil {
		t.Fatalf("缺轮或零成功 %+v %v", s, err)
	}
}

func TestRejectDuplicateMixedAndInvalidRows(t *testing.T) {
	r := evalreport.Trial{Group: "g", Source: "fresh", Run: 1, Case: "a", State: "terminal"}
	for _, change := range []func(*evalreport.Trial){func(*evalreport.Trial) {}, func(b *evalreport.Trial) { b.Source = "replay" }, func(b *evalreport.Trial) { b.Run = 3 }, func(b *evalreport.Trial) { b.Run = 2; b.Usage.Read = 1 }, func(b *evalreport.Trial) { b.Run = 2; b.Success = true; b.State = "censored" }} {
		b := r
		change(&b)
		if _, err := evalreport.Summarize([]evalreport.Trial{r, b}, 2, evalreport.Unpriced()); err == nil {
			t.Fatalf("接受了不一致的记录 %+v", b)
		}
	}
	r.Usage = evalreport.Usage{Complete: true, Input: 120, Output: 10}
	p := evalreport.Prices{Input: 3, Read: 1, Write: 5, Output: 2}
	s, err := evalreport.Summarize([]evalreport.Trial{r}, 1, p)
	if err != nil || s.Estimate.KnownTrials != 0 || s.Estimate.KnownSubtotal != .00002 || s.UnknownCache != 1 || s.Observed.P95 != nil {
		t.Fatalf("缺历史计时或缓存分档 %+v %v", s, err)
	}
}
