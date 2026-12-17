package main

import (
	"bytes"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"testing"
)

const handoff = "TestAdv_HandoffApprovalResume"

func TestSelection(t *testing.T) {
	all, err := selectCases("")
	if err != nil || len(all) != 19 {
		t.Fatalf("清单 %d，错误 %v", len(all), err)
	}
	for _, name := range []string{"TestAdv_01_BasicAgent_Mock", "TestAdv_.*", "missing", handoff + ","} {
		if _, err := selectCases(name); err == nil {
			t.Errorf("误接受 %q", name)
		}
	}
	cases, err := selectCases(handoff + "," + handoff)
	if err != nil || len(cases) != 1 {
		t.Fatalf("单项选择 %v，错误 %v", cases, err)
	}
	args := cases.args()
	for _, arg := range []string{"-count=1", "-cpu=", "-skip=", "-fullpath=false", "-json", "^(" + handoff + ")$", "crew-go/example/decision/trajectory_eval"} {
		if !slices.Contains(args, arg) {
			t.Errorf("缺少 %s，参数 %v", arg, args)
		}
	}
	if slices.Contains(args, "crew-go/example/tutorial") {
		t.Fatal("单项验收选中了其他包")
	}
}

func TestLiveVerdict(t *testing.T) {
	const pkg = "crew-go/example/decision/trajectory_eval"
	run := event{Package: pkg, Test: handoff, Action: "run"}
	pass := event{Package: pkg, Test: handoff, Action: "pass"}
	fail := event{Package: pkg, Test: handoff, Action: "fail"}
	skip := event{Package: pkg, Test: handoff, Action: "skip"}
	childSkip := event{Package: pkg, Test: handoff + "/second", Action: "skip"}
	childPass := event{Package: pkg, Test: handoff + "/first", Action: "pass"}
	proof := event{Package: pkg, Test: handoff, Action: "output", Output: "    provider_integration.go:45: crew_live provider=onepaas responses=3 blocked=0\n"}
	blocked := proof
	blocked.Output = "    provider_integration.go:45: crew_live provider=onepaas responses=0 blocked=1\n"
	other := proof
	other.Package = "crew-go/example/tutorial"
	wrong := proof
	wrong.Output = strings.ReplaceAll(proof.Output, "onepaas", "openai")
	for _, tc := range []struct {
		name, want string
		events     []event
	}{
		{"完整", "PASS", []event{run, childPass, proof, pass}},
		{"重复执行", "REPEATED", []event{run, proof, pass, run, proof, pass}},
		{"缺项", "MISSING", nil}, {"无开始", "MISSING", []event{proof, pass}},
		{"跳过", "SKIP", []event{run, skip}}, {"部分跳过", "SKIP", []event{run, childSkip, proof, pass}},
		{"有答复但断言失败", "FAIL", []event{run, proof, fail}},
		{"环境错误", "BLOCKED", []event{run, blocked, fail}},
		{"子项不能代替父项", "INCOMPLETE", []event{run, proof, childPass}},
		{"零成功响应", "NO_RESPONSE", []event{run, blocked, pass}},
		{"没调模型", "NO_RESPONSE", []event{run, pass}},
		{"错包", "NO_RESPONSE", []event{run, other, pass}},
		{"错服务", "NO_RESPONSE", []event{run, wrong, pass}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stream bytes.Buffer
			enc := json.NewEncoder(&stream)
			for _, e := range tc.events {
				if err := enc.Encode(e); err != nil {
					t.Fatal(err)
				}
			}
			selected, err := selectCases(handoff)
			if err != nil {
				t.Fatal(err)
			}
			if err := selected.consume("onepaas", &stream, io.Discard); err != nil {
				t.Fatal(err)
			}
			if got := selected[handoff].responses; tc.want == "REPEATED" && got != 6 {
				t.Errorf("重复执行的 HTTP 200 总数 %d，期望 6", got)
			}
			if got := selected[handoff].status(); got != tc.want {
				t.Errorf("结果 %s，期望 %s", got, tc.want)
			}
		})
	}
	if err := (report{}).consume("onepaas", strings.NewReader("{"), io.Discard); err == nil {
		t.Fatal("忽略截断的事件流")
	}
}
