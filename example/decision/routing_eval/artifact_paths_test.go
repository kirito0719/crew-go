package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRun_ProtectsInputAcrossSymlinks(t *testing.T) {
	for _, name := range []string{"data.jsonl", "report.md"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			raw := `{"id":"a","sc":"business","gold":"order","zh":"查订单"}` + "\n"
			dest := writeFixture(t, dir, name, raw)
			path := filepath.Join(dir, "requests.jsonl")
			if err := os.Symlink(dest, path); err != nil {
				t.Fatal(err)
			}
			opt := options{systems: []string{"qwen"}, conds: []string{"zh"}, replay: true, qwenModel: "fixture", casePath: path, scenarioPath: writeFixture(t, dir, "routes.json", testRoutes), outDir: dir}
			cases, err := loadCases(opt.casePath, opt.scenarioPath)
			if err != nil {
				t.Fatal(err)
			}
			c := cases[0]
			cond, _ := conditionByName("zh")
			jobs, _, err := planJobs(opt, []condition{cond})
			if err != nil || len(jobs) != 1 {
				t.Fatalf("jobs %d err %v", len(jobs), err)
			}
			jb := jobs[0]
			rec := record{ID: c.ID, InputHash: inputHash(jb.sys, c.scenario, c, jb.cond), Pred: "order", TotalMS: 10}
			if err := savePrediction(dir, jb, rec); err != nil {
				t.Fatal(err)
			}
			err = run(opt)
			if name == "report.md" {
				if err == nil || !strings.Contains(err.Error(), "conflicts with input") {
					t.Fatalf("expected a path conflict, got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != raw {
				t.Errorf("input replaced by %q", strings.Split(string(got), "\n")[0])
			}
		})
	}
}

func TestArtifactsProtectScenarioAndPrediction(t *testing.T) {
	dir := t.TempDir()
	scenarios := writeFixture(t, dir, "scenarios.json", testRoutes)
	jb := job{sys: &failingEvalSystem{}}
	rec := record{ID: "entry", InputHash: "input"}
	path := predictionPath(dir, jb, rec.ID, rec.InputHash)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(scenarios, path); err != nil {
		t.Fatal(err)
	}
	if err := savePrediction(dir, jb, rec, "", scenarios); err == nil || !strings.Contains(err.Error(), "conflicts with input") {
		t.Fatalf("expected a path conflict, got %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != testRoutes {
		t.Fatalf("scenario replaced: %q %v", got, err)
	}
}
