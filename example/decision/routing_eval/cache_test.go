package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// cachedPrediction 只替换模型执行，指纹和模型配置仍走真实评测系统。
type cachedPrediction struct {
	system
	pred string
}

func (s cachedPrediction) decide(context.Context, scenario, evalCase, condition) record {
	return record{Pred: s.pred}
}

func TestModelCachesCoexist(t *testing.T) {
	cascade := func(model string) system {
		return &cascadeSystem{decider: &deciderSystem{provider: "jev", model: model}, qwen: &qwenSystem{modelName: "classifier"}, threshold: 0.85}
	}
	for _, tc := range []struct {
		name          string
		first, second system
	}{
		{"model names", &qwenSystem{modelName: "org/model"}, &qwenSystem{modelName: "org_model"}},
		{"cascade deciders", cascade("first"), cascade("second")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opt := options{outDir: t.TempDir()}
			cases := []evalCase{{ID: "a", Tier: externalTierID, ZH: "查订单"}}
			jobs := []job{
				{sys: cachedPrediction{tc.first, "order"}, cond: allConditions[0], pass: 1},
				{sys: cachedPrediction{tc.second, "refund"}, cond: allConditions[0], pass: 1},
			}
			for _, jb := range jobs {
				if _, err := runJob(t.Context(), jb, cases, opt); err != nil {
					t.Fatal(err)
				}
			}
			opt.replay = true
			for i, jb := range jobs {
				result, err := runJob(t.Context(), jb, cases, opt)
				if err != nil {
					t.Fatal(err)
				}
				if got := result.Records["a"].Pred; got != []string{"order", "refund"}[i] {
					t.Fatalf("回放得到 %q", got)
				}
			}
		})
	}
}

func TestCacheAcrossProcesses(t *testing.T) {
	const childURL = "CREW_ROUTING_EVAL_TEST_SERVER"
	runSample := func(ctx context.Context, dir, endpoint, id string, replay bool) error {
		jb := job{sys: newJevSystem("fixture", endpoint, "mock", 1), cond: allConditions[0], pass: 1}
		cases := []evalCase{{ID: id, ZH: id, scenario: scenario{Routes: []route{{Name: "order", DescZH: "订单"}, {Name: "refund", DescZH: "退款"}}}}}
		res, err := runJob(ctx, jb, cases, options{outDir: dir, replay: replay})
		if err != nil {
			return err
		}
		if res.Records[id].Pred != "order" {
			return fmt.Errorf("样本 %s 预测为 %q", id, res.Records[id].Pred)
		}
		return nil
	}
	if endpoint := os.Getenv(childURL); endpoint != "" {
		if err := runSample(t.Context(), os.Getenv("CREW_ROUTING_EVAL_TEST_DIR"), endpoint, "first", false); err != nil {
			t.Fatal(err)
		}
		return
	}
	dir := t.TempDir()
	started, release := make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if strings.Contains(string(body), "first") {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return
			}
		}
		_, _ = io.WriteString(w, `{"model":"mock","answers":{"route":{"type":"choice","choice":"order","confidence":1,"probabilities":{"order":1,"refund":0}}},"usage":{"input_tokens":1}}`) // 本地响应。
	}))
	defer server.Close()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCacheAcrossProcesses$")
	cmd.Env = append(os.Environ(), childURL+"="+server.URL, "CREW_ROUTING_EVAL_TEST_DIR="+dir)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		close(release)
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := runSample(ctx, dir, server.URL, "second", false); err != nil {
		t.Fatal(err)
	}
	// 两个进程均写回后再回放，覆盖慢进程持有旧快照的情况。
	t.Cleanup(func() {
		for _, id := range []string{"first", "second"} {
			if err := runSample(context.Background(), dir, server.URL, id, true); err != nil {
				t.Error(err)
			}
		}
	})
}

// cancelPrediction 在首条样本成功后阻塞下一条，直到调用方取消。
type cancelPrediction struct {
	system
	started chan struct{}
}

func (s cancelPrediction) decide(ctx context.Context, _ scenario, c evalCase, _ condition) record {
	if c.ID == "complete" {
		return record{Pred: "order"}
	}
	close(s.started)
	<-ctx.Done()
	return record{Err: ctx.Err().Error()}
}

func TestCancelledWriterPreservesCompletedSamples(t *testing.T) {
	dir := t.TempDir()
	base := &qwenSystem{modelName: "qwen"}
	started := make(chan struct{})
	slow := job{sys: cancelPrediction{base, started}, cond: allConditions[0], pass: 1}
	fast := job{sys: cachedPrediction{base, "refund"}, cond: slow.cond, pass: 1}
	cases := []evalCase{{ID: "complete", ZH: "查订单"}, {ID: "pending", ZH: "查退款"}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := runJob(ctx, slow, cases, options{outDir: dir, concurrency: 1}); done <- err }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	_, fastErr := runJob(ctx, fast, cases[1:], options{outDir: dir})
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) || fastErr != nil {
		t.Fatalf("慢任务 %v，快任务 %v", err, fastErr)
	}
	result, err := runJob(t.Context(), fast, cases, options{outDir: dir, replay: true})
	if err != nil {
		t.Fatal(err)
	}
	if result.Records["complete"].Pred != "order" || result.Records["pending"].Pred != "refund" {
		t.Fatalf("回放结果 %+v", result.Records)
	}
}

func TestLegacyCacheRemainsReadableAlongsideNewPredictions(t *testing.T) {
	dir := t.TempDir()
	cases := []evalCase{{ID: "old", ZH: "旧样本"}, {ID: "new", ZH: "新样本"}}
	jb := job{sys: cachedPrediction{&qwenSystem{modelName: "org/model"}, "new-result"}, cond: allConditions[0], pass: 1}
	old := cases[0]
	row := record{ID: old.ID, InputHash: inputHash(jb.sys, old.scenario, old, jb.cond), Pred: "old-result"}
	raw, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	path := writeFixture(t, dir, "qwen_org_model__zh.jsonl", string(raw)+"\n")
	_, err = runJob(t.Context(), jb, cases, options{outDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	result, err := runJob(t.Context(), jb, cases, options{outDir: dir, replay: true})
	if err != nil || result.Records["old"].Pred != "old-result" || result.Records["new"].Pred != "new-result" {
		t.Fatalf("混合回放 %+v, %v", result, err)
	}
	if _, err := runJob(t.Context(), jb, cases[:1], options{outDir: dir, rerun: true}); err != nil {
		t.Fatal(err)
	}
	result, err = runJob(t.Context(), jb, cases[:1], options{outDir: dir, replay: true})
	if err != nil || result.Records["old"].Pred != "new-result" {
		t.Fatalf("重跑后的回放 %+v, %v", result, err)
	}
	other := job{sys: &qwenSystem{modelName: "org_model"}, cond: jb.cond, pass: 1}
	if _, err := runJob(t.Context(), other, cases[:1], options{outDir: dir, replay: true}); err == nil || !strings.Contains(err.Error(), "missing or stale") {
		t.Fatalf("另一个模型复用了旧缓存: %v", err)
	}
	saved, err := os.ReadFile(path)
	if err != nil || string(saved) != string(raw)+"\n" {
		t.Fatalf("旧缓存被修改: %s, %v", saved, err)
	}
}

func TestAtomicPublishFailureCleansOnlyOwnFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "occupied")
	if err := os.Mkdir(target, 0755); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, dir, ".routing-eval-other", "unpublished")
	if err := writeAtomic(target, []byte("report")); err == nil {
		t.Fatal("不能覆盖目录")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 || entries[0].Name() != ".routing-eval-other" || entries[1].Name() != "occupied" {
		t.Fatalf("写失败后的目录 %v, %v", entries, err)
	}
}
