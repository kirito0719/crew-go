package main

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"crew-go/model"
	"crew-go/schema"
)

func TestReplayScansThresholdsWithoutCredentials(t *testing.T) {
	t.Setenv("TYPESAFE_API_KEY", "")
	t.Setenv("QWEN_API_KEY", "")
	dir := t.TempDir()
	opt := options{
		systems: []string{"jev", "qwen"}, conds: []string{"zh"}, replay: true,
		thresholds: "0.9,0.8,0.9", jevModel: "fixture", jevBaseURL: "https://fixture.invalid", qwenModel: "fixture",
		casePath: writeFixture(t, dir, "requests.jsonl",
			`{"id":"a","sc":"business","gold":"order","zh":"已发货，查我的订单"}`+"\n"+
				`{"id":"b","sc":"business","gold":"refund","zh":"已申请退款，查进度"}`+"\n"+
				`{"id":"c","sc":"business","gold":"order","zh":"我想知道订单到哪了"}`+"\n"),
		scenarioPath: writeFixture(t, dir, "routes.json", testRoutes), outDir: dir,
	}
	cases, err := loadCases(opt.casePath, opt.scenarioPath)
	if err != nil {
		t.Fatal(err)
	}
	cond, _ := conditionByName("zh") // 仓内固定的中文条件。
	jobs, _, err := planJobs(opt, []condition{cond})
	if err != nil || len(jobs) != 2 {
		t.Fatalf("credentials should be optional for replay: %v %v", jobs, err)
	}
	high, mid := 0.95, 0.82
	for _, jb := range jobs {
		var entries map[string]record
		if isDecider(jb.sys) {
			entries = map[string]record{
				"a": {Pred: "order", Confidence: &high, TotalMS: 10},
				"b": {Pred: "order", Confidence: &mid, TotalMS: 20},
				"c": {Pred: noRoute, TotalMS: 10},
			}
		} else {
			entries = map[string]record{
				"a": {Pred: "order", TotalMS: 40},
				"b": {Pred: "refund", TotalMS: 40},
				"c": {Pred: "order", TotalMS: 80},
			}
		}
		for _, c := range cases {
			rec := entries[c.ID]
			wall := rec.TotalMS
			rec.WallMS = &wall
			rec.ID, rec.InputHash = c.ID, inputHash(jb.sys, c.scenario, c, jb.cond)
			entries[c.ID] = rec
		}
		for _, rec := range entries {
			if err := savePrediction(dir, jb, rec); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := run(opt); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "report.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"离线重算", "模拟 P95",
		"| 0.8 | 66.7% | 33.3% | 50.0% | 66.7% | 83 | 83 | 3/3 |",
		"| 0.9 | 33.3% | 66.7% | 0.0% | 100.0% | 87 | 87 | 3/3 |",
		"| 只用 qwen | 0% | 100% | — | 100.0% | 76 | 76 | 3/3 |"} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("report is missing %q:\n%s", want, raw)
		}
	}
	if strings.Count(string(raw), "| 0.9 |") != 1 {
		t.Fatal("duplicate threshold rendered")
	}
	// 模拟 a 首档经历退避，c 的备选仍是旧记录。整次计时只纳入各必经阶段均有观测的请求。
	for _, jb := range jobs {
		for _, c := range cases {
			hash := inputHash(jb.sys, c.scenario, c, jb.cond)
			rec, ok, err := readPrediction(predictionPath(dir, jb, c.ID, hash), c.ID, hash)
			if err != nil || !ok {
				t.Fatalf("读取回放样本 %s: %v", c.ID, err)
			}
			wall := rec.TotalMS
			if isDecider(jb.sys) && c.ID == "a" {
				wall += 2000
			}
			rec.WallMS = &wall
			if !isDecider(jb.sys) && c.ID == "c" {
				rec.WallMS = nil
			}
			if err := savePrediction(dir, jb, rec); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := run(opt); err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(filepath.Join(dir, "report.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []string{
		"| 0.8 | 66.7% | 33.3% | 50.0% | 66.7% | 83 | 1910 | 2/3 |",
		"| 0.9 | 33.3% | 66.7% | 0.0% | 100.0% | 87 | 1912 | 2/3 |",
		"| 只用 qwen | 0% | 100% | — | 100.0% | 76 | 40 | 2/3 |",
	} {
		if !strings.Contains(string(raw), row) {
			t.Fatalf("混合回放计时缺少 %s", row)
		}
	}
	opt.jevBaseURL = "https://changed.invalid"
	if err := run(opt); err == nil || !strings.Contains(err.Error(), "missing or stale cache for \"a\"") {
		t.Fatalf("changed endpoint must reject the old prediction without going online: %v", err)
	}
}

func TestScanThresholdsRejectsInvalid(t *testing.T) {
	for _, input := range []string{"NaN", "0.9,1.01", "-0.1", "0.5,"} {
		if _, err := scanThresholds(input); err == nil {
			t.Errorf("expected a validation error for %q", input)
		}
	}
}

func TestRunRejectsInvalidCascadeThreshold(t *testing.T) {
	for _, value := range []float64{math.NaN(), -0.1, 1.1} {
		opt := options{systems: []string{"cascade"}, conds: []string{"zh"}, replay: true, cascadeMin: value, outDir: t.TempDir()}
		if err := run(opt); err == nil || !strings.Contains(err.Error(), "-cascade-threshold") {
			t.Errorf("无效阈值 %v 应报告参数错误，得到 %v", value, err)
		}
	}
}

type failingEvalSystem struct {
	calls int
}

func (*failingEvalSystem) key() string                          { return "fixture" }
func (*failingEvalSystem) signature(condition, evalCase) string { return "fixture" }
func (s *failingEvalSystem) decide(context.Context, scenario, evalCase, condition) record {
	s.calls++
	return record{Err: "unavailable"}
}

func TestRetryCancellationDoesNotDispatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		s := &failingEvalSystem{}
		time.AfterFunc(time.Second, cancel)
		rec := decideWithRetry(ctx, job{sys: s}, evalCase{ID: "sample"})
		if s.calls != 1 || rec.Attempts != 1 || rec.Err == "" || rec.ID != "sample" {
			t.Fatalf("退避中取消后调用 %d 次，记录 %+v", s.calls, rec)
		}
		rec = decideWithRetry(ctx, job{sys: s}, evalCase{ID: "next"})
		if s.calls != 1 || rec.Attempts != 0 || rec.WallMS != nil || rec.Err == "" || rec.ID != "next" {
			t.Fatalf("已取消时调用 %d 次，记录 %+v", s.calls, rec)
		}
	})
}

type meteredClassifier struct {
	t        *testing.T
	failures int
	calls    int
}

func (m *meteredClassifier) WithTools([]*schema.ToolInfo) (model.ChatModel, error) { return m, nil }

func (m *meteredClassifier) Stream(context.Context, []*schema.Message, ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, model.ErrStreamUnsupported
}

func (m *meteredClassifier) Generate(_ context.Context, msgs []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	if len(msgs) == 0 || !strings.Contains(msgs[len(msgs)-1].Content, "查订单") {
		m.t.Errorf("分类器没有收到样本: %v", msgs)
		return nil, errors.New("unexpected input")
	}
	m.calls++
	if m.calls <= m.failures {
		time.Sleep(30 * time.Millisecond)
		return nil, model.WithFailureUsage(errors.New("provider interrupted"), &schema.MessageUsage{InputTokens: 7, OutputTokens: 2}, "fixture", "classifier")
	}
	time.Sleep(10 * time.Millisecond)
	out := schema.AssistantMessage("order")
	out.Metadata = &schema.MessageMetadata{Usage: &schema.MessageUsage{InputTokens: 11, OutputTokens: 3}}
	return out, nil
}

func TestClassifierRetryUsage(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		failures, attempts, in, out int
		wantWallMS                  float64
	}{
		{"success", 0, 1, 11, 3, 10},
		{"recovered", 1, 2, 18, 5, 2040},
		{"exhausted", 3, 3, 21, 6, 6090},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				llm := &meteredClassifier{t: t, failures: tc.failures}
				c := evalCase{ID: "order-query", ZH: "查订单", scenario: scenario{Routes: []route{{Name: "order", DescZH: "订单"}, {Name: "refund", DescZH: "退款"}}}}
				jb := job{sys: &qwenSystem{modelName: "fixture", chat: llm}, cond: allConditions[0]}
				got := decideWithRetry(t.Context(), jb, c)
				if got.Attempts != tc.attempts || llm.calls != tc.attempts || got.InTokens != tc.in || got.OutTokens != tc.out {
					t.Fatalf("模型调用 %d 次，样本记录 %+v", llm.calls, got)
				}
				if got.WallMS == nil || *got.WallMS != tc.wantWallMS {
					t.Fatalf("整次耗时未计入失败及退避: %+v，期望 %.0f ms", got, tc.wantWallMS)
				}
				if tc.failures < tc.attempts && (got.Pred != "order" || got.Err != "") || tc.failures == tc.attempts && got.Err == "" {
					t.Fatalf("样本终态错误: %+v", got)
				}
			})
		})
	}
}

func TestReplayRejectsEmptyLanguageSelection(t *testing.T) {
	dir := t.TempDir()
	opt := options{systems: []string{"qwen"}, conds: []string{"en"}, replay: true,
		casePath:     writeFixture(t, dir, "cases.jsonl", `{"id":"a","sc":"business","gold":"order","zh":"查订单"}`),
		scenarioPath: writeFixture(t, dir, "routes.json", testRoutes), outDir: dir}
	report := writeFixture(t, dir, "report.md", "previous report")
	if err := run(opt); err == nil || !strings.Contains(err.Error(), "no applicable") {
		t.Errorf("没有适用的英文样本，应报错：%v", err)
	}
	if b, err := os.ReadFile(report); err != nil || string(b) != "previous report" {
		t.Fatal("空评测覆盖了之前的有效报告")
	}
}
