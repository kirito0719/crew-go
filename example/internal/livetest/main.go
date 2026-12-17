// Command livetest 严格核对真模型用例、子测试和服务响应。请在仓库根目录运行。
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"crew-go/example/envloader"
	"crew-go/example/internal/testllm"
)

// 按包和完整测试名验收。重命名、误删或构建标签变化必须能被发现。
var suites = map[string][]string{
	"crew-go/example/tutorial": {
		"TestAdv_01_BasicAgent", "TestAdv_02_SequentialAgent", "TestAdv_03_ParallelAgent",
		"TestAdv_04_LoopAgent", "TestAdv_05_RoutingAgent", "TestAdv_05_RoutingDescriptionsInjection",
		"TestAdv_05_RoutingAgent_RouteTool", "TestAdv_06_HandoffAgent", "TestAdv_07_PlanAgent",
		"TestAdv_08_ReflectAgent", "TestAdv_09_GraphAgent", "TestAdv_10_Hooks",
	},
	"crew-go/example/decision/trajectory_eval": {
		"TestAdv_InventoryPlanComparison", "TestAdv_ReceiptReflectComparison", "TestAdv_OrchestrationComparison",
		"TestAdv_OrderedReadOnlyIncident", "TestAdv_CodeModeComparison", "TestAdv_MemoryCorrectionComparison",
		"TestAdv_HandoffApprovalResume",
	},
}

type result struct {
	pkg                     string
	runs                    int
	passed, failed, skipped bool
	responses, blocked      int
}

func (r *result) status() string {
	switch {
	case r.failed && r.blocked > 0 && r.responses == 0:
		return "BLOCKED"
	case r.failed:
		return "FAIL"
	case r.skipped:
		return "SKIP"
	case r.runs == 0:
		return "MISSING"
	case r.runs != 1:
		return "REPEATED"
	case !r.passed:
		return "INCOMPLETE"
	case r.responses <= 0:
		return "NO_RESPONSE"
	default:
		return "PASS"
	}
}

type report map[string]*result

func selectCases(filter string) (report, error) {
	selected := report{}
	if filter == "" {
		for pkg, names := range suites {
			for _, name := range names {
				selected[name] = &result{pkg: pkg}
			}
		}
		return selected, nil
	}
	for _, item := range strings.Split(filter, ",") {
		name := strings.TrimSpace(item)
		for pkg, names := range suites {
			if slices.Contains(names, name) {
				selected[name] = &result{pkg: pkg}
			}
		}
		if selected[name] == nil {
			return nil, fmt.Errorf("unknown live test %q", name)
		}
	}
	return selected, nil
}

func (r report) args() []string {
	var tests, pkgs []string
	for name, tc := range r {
		tests = append(tests, regexp.QuoteMeta(name))
		if !slices.Contains(pkgs, tc.pkg) {
			pkgs = append(pkgs, tc.pkg)
		}
	}
	slices.Sort(pkgs)
	slices.Sort(tests)
	// GOFLAGS 的 -skip 能在创建子测试之前过滤样本，不产生 skip 事件。
	// 专用入口的执行范围完全由清单和 CREW_LIVE_CASES 指定。
	// -count=1 仍会按 -cpu 列表重复执行付费请求。清空列表只跑默认并行度。
	// 固定日志来源为短文件名，避免 -fullpath 使响应计数失配。
	return append([]string{"test", "-count=1", "-cpu=", "-race", "-tags=integration", "-timeout=15m", "-json",
		"-fullpath=false", "-skip=", "-run", "^(" + strings.Join(tests, "|") + ")$"}, pkgs...)
}

type event struct{ Package, Test, Action, Output string }

// 子测试可单独跳过，此时 Go 仍会把父测试标为通过。
func (r report) record(provider string, e event) {
	name, _, sub := strings.Cut(e.Test, "/")
	tc := r[name]
	if tc == nil || tc.pkg != e.Package {
		return
	}
	switch e.Action {
	case "run":
		if !sub {
			tc.runs++
		}
	case "pass":
		if !sub {
			tc.passed = true
		}
	case "fail":
		tc.failed = true
	case "skip":
		tc.skipped = true
	case "output":
		if sub || !strings.HasPrefix(strings.TrimSpace(e.Output), "provider_integration.go:") {
			return
		}
		_, record, ok := strings.Cut(e.Output, ": crew_live ")
		if !ok {
			return
		}
		var source string
		var responses, blocked int
		if _, err := fmt.Sscanf(record, "provider=%s responses=%d blocked=%d", &source, &responses, &blocked); err == nil && source == provider {
			tc.responses += responses
			tc.blocked += blocked
		}
	}
}

func (r report) consume(provider string, in io.Reader, out io.Writer) error {
	decoder := json.NewDecoder(in)
	for {
		var e event
		if err := decoder.Decode(&e); err != nil {
			if err == io.EOF {
				return nil
			}
			return fmt.Errorf("read go test events: %w", err)
		}
		r.record(provider, e)
		if e.Output != "" {
			fmt.Fprint(out, e.Output)
		}
	}
}

func run() error {
	envloader.Load()
	provider := strings.TrimSpace(os.Getenv("CREW_TEST_PROVIDER"))
	if provider == "" {
		provider = "onepaas"
	}
	if provider != "onepaas" && provider != "openai" {
		return fmt.Errorf("unsupported live provider %q (onepaas/openai)", provider)
	}
	results, err := selectCases(os.Getenv("CREW_LIVE_CASES"))
	if err != nil {
		return err
	}
	if err := testllm.CheckProvider(provider); err != nil {
		return fmt.Errorf("BLOCKED %s: %w", provider, err)
	}
	cmd := exec.Command("go", results.args()...)
	cmd.Env = append(os.Environ(), "CREW_TEST_PROVIDER="+provider)
	cmd.Stderr = os.Stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	readErr := results.consume(provider, pipe, os.Stdout)
	if readErr != nil {
		// 读到非法事件时继续排空输出，不能让子进程卡在写管道。
		_, _ = io.Copy(io.Discard, pipe)
	}
	waitErr := cmd.Wait()
	var passed int
	for _, name := range slices.Sorted(maps.Keys(results)) {
		tc := results[name]
		if tc.status() == "PASS" {
			passed++
		}
		fmt.Printf("%-12s %s responses=%d blocked=%d\n", tc.status(), name, tc.responses, tc.blocked)
	}
	if readErr != nil {
		return readErr
	}
	fmt.Printf("真模型 %s 通过 %d/%d\n", provider, passed, len(results))
	if waitErr != nil {
		return fmt.Errorf("go test: %w", waitErr)
	}
	if passed != len(results) {
		return fmt.Errorf("live verification incomplete")
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
