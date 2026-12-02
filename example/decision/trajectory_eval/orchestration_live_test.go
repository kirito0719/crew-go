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

// TestAdv_OrchestrationComparison 在同一服务内按任务配对，不跨供应商归因模型或编排差异。
func TestAdv_OrchestrationComparison(t *testing.T) {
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
	for _, c := range trialCases() {
		for _, strategy := range []string{"single", "fixed", "delegated"} {
			var apiErr *model.APIError
			t.Run(c.name+"/"+strategy, func(t *testing.T) {
				got, err := runOrchestrationTrial(t, c, strategy, llm)
				outcome := "passed"
				switch {
				case errors.Is(err, context.DeadlineExceeded):
					outcome = "timeout"
				case errors.As(err, &apiErr):
					outcome = "provider_error"
				case err != nil:
					outcome = "failed"
				}
				out := struct {
					Provider string `json:"provider"`
					Model    string `json:"model"`
					Case     string `json:"case"`
					Strategy string `json:"strategy"`
					Outcome  string `json:"outcome"`
					Passed   bool   `json:"passed"`
					trialMetrics
				}{provider, config.ModelName, c.name, strategy, outcome, err == nil, got}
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
