package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

const testRoutes = `[{"id":"business","title":"业务请求","routes":[
	{"name":"order","desc_zh":"查订单"},
	{"name":"refund","desc_zh":"查退款"}
]}]`

func TestExternalCasesUseDeclaredBranchesAndCache(t *testing.T) {
	dir := t.TempDir()
	scenarios := writeFixture(t, dir, "routes.json", testRoutes)
	cases := writeFixture(t, dir, "requests.jsonl",
		`{"id":"first","sc":"business","gold":"order","tags":["repeat"],"zh":"历史：已付款。最新：订单到了吗？"}`+"\n")
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var body struct {
			State     string                     `json:"state"`
			Questions map[string]json.RawMessage `json:"questions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		question := string(body.Questions["route"])
		if !strings.Contains(body.State, "已付款") || !strings.Contains(question, "查订单") || !strings.Contains(question, "查退款") {
			t.Errorf("external context or branches missing: %+v %s", body, question)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"model":"mock","answers":{"route":{"type":"choice","choice":"order","confidence":0.98,"probabilities":{"order":0.98,"refund":0.02}}},"usage":{"input_tokens":3,"output_tokens":1}}`) // 本地测试响应。
	}))
	defer srv.Close()
	t.Setenv("TYPESAFE_API_KEY", "fixture")
	opt := options{
		systems: []string{"jev"}, conds: []string{"zh", "zh-en", "en"}, jevBaseURL: srv.URL, jevModel: "mock",
		casePath: cases, scenarioPath: scenarios, concurrency: 1, outDir: filepath.Join(dir, "out"),
	}
	for range 2 {
		if err := run(opt); err != nil {
			t.Fatal(err)
		}
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("want one call across two runs and unavailable language conditions, got %d", got)
	}
	report, err := os.ReadFile(filepath.Join(opt.outDir, "report.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"外部业务集", "业务请求", "100.0%", "p50 / p90 / p95", "| repeat |"} {
		if !strings.Contains(string(report), want) {
			t.Errorf("report lacks %q", want)
		}
	}
	writeFixture(t, dir, "requests.jsonl",
		`{"id":"first","sc":"business","gold":"refund","zh":"历史：已付款。最新：订单到了吗？"}`+"\n")
	if err := run(opt); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 1 {
		t.Fatalf("editing gold should reuse the prediction, got %d requests", requests.Load())
	}
	report, err = os.ReadFile(filepath.Join(opt.outDir, "report.md"))
	if err != nil || !strings.Contains(string(report), "0.0%") {
		t.Fatalf("cached prediction was not evaluated with the new label: %v\n%s", err, report)
	}
}

func TestExternalCasesRejectDuplicateAndUnknownGold(t *testing.T) {
	dir := t.TempDir()
	scenarios := writeFixture(t, dir, "routes.json", testRoutes)
	good := `{"id":"first","sc":"business","gold":"order","zh":"查订单"}`
	for _, line := range []string{good, `{"id":"second","sc":"business","gold":"other","zh":"别的"}`} {
		path := writeFixture(t, dir, "cases.jsonl", good+"\n"+line+"\n")
		if _, err := loadCases(path, scenarios); err == nil || !strings.Contains(err.Error(), "line 2:") {
			t.Fatalf("invalid line should report its location, got %v", err)
		}
	}
}

func TestCascadeReportSeparatesAutoErrorsAndEscalation(t *testing.T) {
	no, yes := false, true
	cases := []evalCase{
		{ID: "a", Gold: "order"}, {ID: "b", Gold: "refund"}, {ID: "c", Gold: "order"},
	}
	result := runResult{System: "cascade:jev>qwen@0.85", Cond: "zh", Pass: 1, Records: map[string]record{
		"a": {Pred: "order", Escalated: &no, TotalMS: 10},
		"b": {Pred: "order", Escalated: &no, TotalMS: 20},
		"c": {Pred: "order", Escalated: &yes, TotalMS: 30},
	}}
	r := newReporter(cases, []runResult{result}, roles{})
	r.cascade()
	if got := r.b.String(); !strings.Contains(got, "| 3 | 66.7% | 33.3% | 50.0% |") {
		t.Fatalf("wrong auto and escalation denominators: %s", got)
	}
}

func writeFixture(t *testing.T, dir, name, data string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestExternalRoutesMustBeUsablePredictions(t *testing.T) {
	for _, name := range []string{"desk/sales", "desk#1", "desk@1", "__end__", fallbackBranch, noRoute, "__start__"} {
		t.Run(name, func(t *testing.T) {
			file := writeFixture(t, t.TempDir(), "routes.json", strings.Replace(testRoutes, `"order"`, fmt.Sprintf("%q", name), 1))
			_, err := loadScenarios(file)
			if name == "__start__" {
				if err != nil {
					t.Fatalf("合法分支被拒绝: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), name) {
				t.Fatalf("场景应定位不可用分支 %q，实际 %v", name, err)
			}
		})
	}
}

func TestReportWithNoValidSamples(t *testing.T) {
	cases := []evalCase{{ID: "a", Gold: "order"}}
	runs := []runResult{
		{System: "jev", Cond: "zh", Pass: 1, Records: map[string]record{"a": {Err: "timeout"}}},
		{System: "qwen", Cond: "zh", Pass: 1, Records: map[string]record{"a": {Pred: "order"}}},
	}
	render := func() string {
		r := newReporter(cases, runs, roles{jev: "jev", qwen: "qwen"})
		r.overview()
		r.pairs()
		return r.b.String()
	}
	got := render()
	if !strings.Contains(got, "| jev / zh | 0 | 1 | - | - |") || !strings.Contains(got, "| jev / zh | qwen / zh | 0 | - | - | 0 | 0 | - |") {
		t.Fatalf("无有效样本时生成了统计推断: %s", got)
	}
	runs[0].Records["a"] = record{Pred: "order"}
	got = render()
	if !strings.Contains(got, "| jev / zh | qwen / zh | 1 | 100.0% | 100.0% | 0 | 0 | 1 |") {
		t.Fatalf("两边有效且预测相同时应保留配对结果: %s", got)
	}
}

func TestDeciderHTTPUsageAcrossStatusCodes(t *testing.T) {
	for _, tc := range []struct {
		name                           string
		input, output, wantIn, wantOut int
	}{
		{"reported", 5, 1, 18, 3},
		{"invalid_input", -5, 1, 13, 3},
		{"invalid_output", 5, -1, 18, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				raw, err := io.ReadAll(req.Body)
				if err != nil || !strings.Contains(string(raw), "查订单") {
					t.Errorf("请求应含业务输入: %s, %v", raw, err)
				}
				if calls.Add(1) == 1 {
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = fmt.Fprintf(w, `{"usage":{"input_tokens":%d,"output_tokens":%d}}`, tc.input, tc.output) // 本地 HTTP 桩响应。
					return
				}
				w.WriteHeader(http.StatusCreated)
				_, _ = fmt.Fprint(w, `{"model":"mock","answers":{"route":{"type":"choice","choice":"order","confidence":1,"probabilities":{"order":1,"refund":0}}},"usage":{"input_tokens":13,"output_tokens":2}}`) // 本地 HTTP 桩响应。
			}))
			defer srv.Close()
			sys := newJevSystem("fixture", srv.URL, "mock", 1)
			c := evalCase{ID: "retry", ZH: "查订单", scenario: scenario{Routes: []route{{Name: "order", DescZH: "订单"}, {Name: "refund", DescZH: "退款"}}}}
			got := decideWithRetry(t.Context(), job{sys: sys, cond: allConditions[0]}, c)
			if got.Pred != "order" || got.Err != "" || got.InTokens != tc.wantIn || got.OutTokens != tc.wantOut || calls.Load() != 2 {
				t.Fatalf("HTTP 请求 %d 次，样本记录 %+v", calls.Load(), got)
			}
		})
	}
}

func TestExternalReplaySeparatesRouteNameAndDescription(t *testing.T) {
	dir := t.TempDir()
	original := strings.Replace(testRoutes, `"order","desc_zh":"查订单"`, `"order=domestic","desc_zh":"查订单"`, 1)
	opt := options{
		systems: []string{"jev"}, conds: []string{"zh"}, replay: true, jevModel: "fixture", jevBaseURL: "https://fixture.invalid",
		casePath:     writeFixture(t, dir, "requests.jsonl", `{"id":"a","sc":"business","gold":"refund","zh":"查退款"}`),
		scenarioPath: writeFixture(t, dir, "routes.json", original), outDir: dir,
	}
	cases, err := loadCases(opt.casePath, opt.scenarioPath)
	if err != nil {
		t.Fatal(err)
	}
	jobs, _, err := planJobs(opt, allConditions[:1])
	if err != nil || len(jobs) != 1 {
		t.Fatalf("构建离线评测: %v, %v", jobs, err)
	}
	jb, c := jobs[0], cases[0]
	rec := record{ID: c.ID, Pred: "order=domestic", InputHash: inputHash(jb.sys, c.scenario, c, jb.cond)}
	if err := savePrediction(dir, jb, rec); err != nil {
		t.Fatal(err)
	}
	if err := run(opt); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, dir, "routes.json", strings.Replace(testRoutes, "查订单", "domestic=查订单", 1))
	if err := run(opt); err == nil || !strings.Contains(err.Error(), "missing or stale cache") {
		t.Fatalf("分支改名后仍回放了旧预测: %v", err)
	}
}

func TestReportWallLatencyIncludesFailuresAndDistinguishesLegacy(t *testing.T) {
	cases := []evalCase{{ID: "a", Gold: "order"}, {ID: "b", Gold: "order"}}
	zero, failure := 0.0, 6090.0
	records := map[string]record{"a": {Pred: "order", WallMS: &zero}, "b": {Err: "timeout", WallMS: &failure}}
	run := runResult{System: "qwen", Cond: "zh", Pass: 1, Records: records}
	report := func() string {
		r := newReporter(cases, []runResult{run}, roles{qwen: "qwen"})
		r.overview()
		return r.b.String()
	}
	if got := report(); !strings.Contains(got, "| 6090 | 2/2 |") {
		t.Fatalf("应纳入最终失败及零耗时的样本: %s", got)
	}
	records["a"] = record{Pred: "order", TotalMS: 5}
	if got := report(); !strings.Contains(got, "| - | 1/2 |") {
		t.Fatalf("旧缓存只有末次耗时，整次 P95 应留空: %s", got)
	}
}

func TestDuplicateRoutingJobRejectedBeforeDispatch(t *testing.T) {
	var calls atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = fmt.Fprint(w, `{"model":"fixture","answers":{"route":{"type":"choice","choice":"order","confidence":1,"probabilities":{"order":1,"refund":0}}},"usage":{"input_tokens":3,"output_tokens":1}}`) // 测试响应。
	}))
	t.Cleanup(model.Close)
	t.Setenv("TYPESAFE_API_KEY", "fixture")
	dir := t.TempDir()
	opt := options{systems: []string{"jev", "jev"}, conds: []string{"zh"}, runs: 2, jevModel: "fixture", jevBaseURL: model.URL, casePath: writeFixture(t, dir, "case.jsonl", `{"id":"a","sc":"business","gold":"order","zh":"查订单"}`), scenarioPath: writeFixture(t, dir, "routes.json", testRoutes), outDir: filepath.Join(dir, "result")}
	err := run(opt)
	if err == nil || !strings.Contains(err.Error(), "duplicate") || calls.Load() != 0 {
		t.Fatalf("重复配置实际发送 %d 次，错误 %v", calls.Load(), err)
	}
}
