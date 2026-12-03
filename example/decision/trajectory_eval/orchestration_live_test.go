//go:build integration

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"crew-go/example/envloader"
	"crew-go/example/internal/testllm"
	"crew-go/model"
)

func liveComparisonClient(t *testing.T) (string, string, model.ChatModel) {
	t.Helper()
	envloader.Load()
	switch strings.TrimSpace(os.Getenv("CREW_TEST_PROVIDER")) {
	case "", "qwen", "deepseek":
		t.Skip("指定 CREW_TEST_PROVIDER=openai 或 onepaas 运行真模型编排对照")
	}
	provider := testllm.Provider(t)
	llm := testllm.New(provider, trialOutputTokens)
	config := model.RequestConfig(llm)
	if config == nil || config.ModelName == "" {
		t.Fatal("缺少对照实验使用的模型名")
	}
	return provider, config.ModelName, llm
}

func comparisonOutcome(err error) (string, *model.APIError) {
	var apiErr *model.APIError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout", nil
	case errors.As(err, &apiErr):
		return "provider_error", apiErr
	case err != nil:
		return "failed", nil
	default:
		return "passed", nil
	}
}

// TestAdv_OrchestrationComparison 在同一服务内按任务配对，不跨供应商归因模型或编排差异。
func TestAdv_OrchestrationComparison(t *testing.T) {
	provider, name, llm := liveComparisonClient(t)
	for _, c := range trialCases() {
		for _, strategy := range []string{"single", "fixed", "delegated"} {
			var apiErr *model.APIError
			t.Run(c.name+"/"+strategy, func(t *testing.T) {
				got, err := runOrchestrationTrial(t, c, strategy, llm)
				defer logComparison(t, orchestrationSuite+"/"+provider+"/"+name+"/"+strategy, c.name, got.tokenMetrics, got.ElapsedMS, got.Approvals, got.Pending, got.WaitMS, err)
				outcome, cause := comparisonOutcome(err)
				apiErr = cause
				out := struct {
					Suite    string `json:"suite"`
					Provider string `json:"provider"`
					Model    string `json:"model"`
					Case     string `json:"case"`
					Strategy string `json:"strategy"`
					Outcome  string `json:"outcome"`
					Passed   bool   `json:"passed"`
					trialMetrics
				}{orchestrationSuite, provider, name, c.name, strategy, outcome, err == nil, got}
				line, encodeErr := json.Marshal(out)
				if encodeErr != nil {
					t.Fatal(encodeErr)
				}
				t.Logf("trial_result %s", line)
				if err != nil {
					t.Errorf("试验失败: %v", err)
				}
			})
			if apiErr != nil && (apiErr.StatusCode == 401 || apiErr.StatusCode == 403) {
				t.Fatalf("%s 拒绝此次访问（HTTP %d），后续样本未派发", provider, apiErr.StatusCode)
			}
		}
	}
}

// TestAdv_CodeModeComparison 使用相同固定图、业务来源与预算，分别记录逐次读取和受限程序的真实耗时及用量。
func TestAdv_CodeModeComparison(t *testing.T) {
	provider, name, llm := liveComparisonClient(t)
	for i, c := range retrievalCases() {
		modes := []string{"direct", "cell"}
		if i%2 == 1 {
			modes[0], modes[1] = modes[1], modes[0]
		}
		for _, mode := range modes {
			var apiErr *model.APIError
			t.Run(c.name+"/"+mode, func(t *testing.T) {
				stats, err := runRetrievalTrial(t, c, mode, llm)
				defer logComparison(t, "retrieval/"+provider+"/"+name+"/"+mode, c.name, stats.tokenMetrics, stats.ElapsedMS, 0, 0, 0, err)
				outcome, cause := comparisonOutcome(err)
				apiErr = cause
				row := struct {
					Provider string `json:"provider"`
					Model    string `json:"model"`
					Case     string `json:"case"`
					Mode     string `json:"mode"`
					Outcome  string `json:"outcome"`
					retrievalStats
				}{provider, name, c.name, mode, outcome, stats}
				raw, encodeErr := json.Marshal(row)
				if encodeErr != nil {
					t.Fatal(encodeErr)
				}
				t.Logf("retrieval_result %s", raw)
				if err != nil {
					t.Error(err)
				}
			})
			if apiErr != nil && (apiErr.StatusCode == 401 || apiErr.StatusCode == 403) {
				t.Fatalf("%s 拒绝访问（HTTP %d），结束本轮", provider, apiErr.StatusCode)
			}
		}
	}
}

// TestAdv_MemoryCorrectionComparison 给三种记忆方案相同的更正、回退和隔离任务，同时计入生成摘要的调用。
func TestAdv_MemoryCorrectionComparison(t *testing.T) {
	provider, name, llm := liveComparisonClient(t)
	for i, c := range routingChanges {
		modes := []string{"full", "summary", "source"}
		if i%2 == 1 {
			modes[0], modes[2] = modes[2], modes[0]
		}
		for _, mode := range modes {
			var apiErr *model.APIError
			t.Run(c.name+"/"+mode, func(t *testing.T) {
				stats, err := runCorrectionTrial(t, c, mode, llm)
				defer logComparison(t, "memory/"+provider+"/"+name+"/"+mode, c.name, stats.tokenMetrics, stats.ElapsedMS, 0, 0, 0, err)
				outcome, cause := comparisonOutcome(err)
				apiErr = cause
				row := struct {
					Provider string `json:"provider"`
					Model    string `json:"model"`
					Case     string `json:"case"`
					Mode     string `json:"mode"`
					Outcome  string `json:"outcome"`
					correctionStats
				}{provider, name, c.name, mode, outcome, stats}
				raw, encodeErr := json.Marshal(row)
				if encodeErr != nil {
					t.Fatal(encodeErr)
				}
				t.Logf("memory_result %s", raw)
				if err != nil {
					t.Error(err)
				}
			})
			if apiErr != nil && (apiErr.StatusCode == 401 || apiErr.StatusCode == 403) {
				t.Fatalf("%s 拒绝访问（HTTP %d），结束本轮", provider, apiErr.StatusCode)
			}
		}
	}
}
