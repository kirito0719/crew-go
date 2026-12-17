//go:build integration

// Package example_test 展示 crew-go SDK 进阶用法（v2 channel-based）：
//   - 9 种编排模式（贴近真实业务场景，覆盖更多 API 参数）
//   - Hooks 可观测性（timingHook / auditHook + ChainHooks）
//
// 运行（必须带 integration build tag，否则文件不会被编译）：
//
//	# 默认 qwen (跟 CLAUDE.md "测试用 LLM" 默认对齐, dashscope 兼容 OpenAI):
//	QWEN_API_KEY=<your-key> go test -tags=integration ./example/... -v -run TestAdv -timeout 600s
//
//	# 备选 DeepSeek (CLAUDE.md 仍可备选, observability_demo 等 -provider deepseek|qwen 两路兼容):
//	DEEPSEEK_API_KEY=<your-key> go test -tags=integration ./example/... -v -run TestAdv -timeout 600s
package tutorial_test

import (
	"context"
	"os"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/example/envloader"
	"crew-go/example/internal/testllm"
	"crew-go/model"
	"crew-go/schema"
)

// TestMain 在所有测试运行前自动加载项目根目录的 .env 文件。
func TestMain(m *testing.M) {
	envloader.Load()
	os.Exit(m.Run())
}

// requireAPIKey 使用明确指定的测试服务，默认优先千问，其次 DeepSeek。
func requireAPIKey(t *testing.T) testllm.Factory {
	t.Helper()
	return testllm.LiveFactory(t, testllm.Provider(t))
}

// ctx60s 返回 60 秒超时的 context。
func ctx60s(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// ctx300s 返回 300 秒超时的 context，适合多轮编排。
func ctx300s(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// newLLM 为当前教学用例创建真实客户端。
func newLLM(provider testllm.Factory) model.ChatModel { return provider(0) }

// newBasicAgentV2 快速创建只带 system prompt 的 v2 BasicAgent。
func newBasicAgentV2(provider testllm.Factory, name, system string) agent_v2.Agent {
	return basicAgentWithModel(newLLM(provider), name, system)
}

func basicAgentWithModel(llm model.ChatModel, name, system string) agent_v2.Agent {
	return agent_v2.NewBasicAgent(
		agent_v2.WithName(name),
		agent_v2.WithSystemPrompt(system),
		agent_v2.WithModel(llm),
	)
}

// mustFinalMessageV2 从 v2 事件列表提取最终消息，失败则 t.Fatal。
func mustFinalMessageV2(t *testing.T, events []*agent_v2.AgentEvent) *schema.Message {
	t.Helper()
	out := agent_v2.FinalMessage(events)
	if out == nil {
		t.Fatal("FinalMessage 返回 nil")
	}
	return out
}

// minInt 返回两个整数中的较小值。
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
