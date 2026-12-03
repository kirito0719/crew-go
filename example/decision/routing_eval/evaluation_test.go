package main

import (
	"strings"
	"testing"

	"crew-go/internal/evalreport"
)

func TestFixedRunsBypassPredictionsAndSeparateSources(t *testing.T) {
	opts := options{outDir: t.TempDir()}
	cases := []evalCase{{ID: "a", Gold: "new", Tier: "external", ZH: "查订单"}}
	base := &qwenSystem{modelName: "fixture"}
	jb := job{sys: cachedPrediction{base, "old"}, cond: allConditions[0], pass: 1}
	if _, err := runJob(t.Context(), jb, cases, opts); err != nil {
		t.Fatal(err)
	}
	jb.sys = cachedPrediction{base, "new"}
	warm, err := runJob(t.Context(), jb, cases, opts)
	if err != nil {
		t.Fatal(err)
	}
	opts.runs = 2
	first, err := runJob(t.Context(), jb, cases, opts)
	if err != nil {
		t.Fatal(err)
	}
	jb.pass = 2
	second, err := runJob(t.Context(), jb, cases, opts)
	if err != nil {
		t.Fatal(err)
	}
	opts.replay = true
	jb.pass = 1
	jb.sys = cachedPrediction{base, "ignored"}
	offline, err := runJob(t.Context(), jb, cases, opts)
	if err != nil {
		t.Fatal(err)
	}
	if warm.Records["a"].Pred != "old" || first.Records["a"].Pred != "new" || offline.Records["a"].Pred != "new" {
		t.Fatal("新试验未绕开预测缓存，或回放发起了新预测")
	}
	report, _, err := routingSummary(cases, []runResult{first, second, warm, offline}, evalreport.Unpriced())
	if err != nil || !strings.Contains(report, "(fresh) · 业务 2/2") || !strings.Contains(report, "(warm_cache) · 业务 0/1") || !strings.Contains(report, "(replay) · 业务 1/1") {
		t.Fatalf("%s %v", report, err)
	}
	opts.systems = []string{"jev", "cascade"}
	opts.qwenRef = "ref"
	jobs, _, err := planJobs(opts, []condition{allConditions[0]})
	if err != nil || len(jobs) != 4 || jobs[3].pass != 2 {
		t.Fatalf("级联漏轮 %+v %v", jobs, err)
	}
}
