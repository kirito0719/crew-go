//go:build integration

// Package testllm 为教学和编排对照实验选择真实模型服务。
package testllm

import (
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"crew-go/fallback"
	"crew-go/model"
	"crew-go/model/deepseek"
	"crew-go/model/openai"
	"crew-go/model/qwen"
)

// Provider 检查显式指定的服务。自动选择保留教学用例原有的千问、DeepSeek 顺序。
func Provider(t *testing.T) string {
	t.Helper()
	provider := strings.TrimSpace(os.Getenv("CREW_TEST_PROVIDER"))
	if provider == "" {
		if os.Getenv("QWEN_API_KEY") != "" {
			return "qwen"
		}
		if os.Getenv("DEEPSEEK_API_KEY") != "" {
			return "deepseek"
		}
		t.Skip("未选择真实服务，可设置 CREW_TEST_PROVIDER=openai 或 onepaas，或提供 QWEN_API_KEY / DEEPSEEK_API_KEY")
	}
	keys := map[string]string{"openai": "OPENAI_API_KEY", "onepaas": "PAAS_API_KEY", "qwen": "QWEN_API_KEY", "deepseek": "DEEPSEEK_API_KEY"}
	key, ok := keys[provider]
	if !ok || os.Getenv(key) == "" {
		t.Fatalf("真实服务 %q 未识别或缺少 %s", provider, key)
	}
	if provider == "onepaas" {
		u, err := url.Parse(os.Getenv("PAAS_BASE_URL"))
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
			t.Fatal("OnePaaS 需要配置 HTTPS 的 PAAS_BASE_URL")
		}
	}
	return provider
}

// liveHTTPOption 沿用默认客户端的连接池、超时、cookie 与重定向策略，仅补充握手错误上下文。
func liveHTTPOption() openai.ClientOption {
	c := http.DefaultClient
	base := c.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	return openai.WithHTTPClient(&http.Client{Transport: handshakeTransport{base}, Timeout: c.Timeout, Jar: c.Jar, CheckRedirect: c.CheckRedirect})
}

// New 创建指定服务的客户端。maxOutput 为正时限制对照实验的单次输出。
func New(provider string, maxOutput int) model.ChatModel {
	switch provider {
	case "openai":
		name := os.Getenv("OPENAI_SMOKE_MODEL")
		if name == "" {
			name = "gpt-5.4-mini"
		}
		opts := []openai.ClientOption{liveHTTPOption()}
		if maxOutput > 0 {
			opts = append(opts, openai.WithExtraBody(map[string]any{"max_completion_tokens": maxOutput}))
		}
		return openai.NewClient(os.Getenv("OPENAI_API_KEY"), name, opts...)
	case "onepaas":
		extra := map[string]any{"enable_thinking": false}
		if maxOutput > 0 {
			extra["max_tokens"] = maxOutput
		}
		return openai.NewCompatible(openai.Preset{System: "onepaas", BaseURL: strings.TrimRight(os.Getenv("PAAS_BASE_URL"), "/"), DefaultModel: "qwen3.8-max", ExtraBody: extra}, os.Getenv("PAAS_API_KEY"), os.Getenv("PAAS_MODEL"), liveHTTPOption())
	case "deepseek":
		return deepseek.NewClient(os.Getenv("DEEPSEEK_API_KEY"), "")
	case "qwen":
		models := make([]model.ChatModel, 0, len(qwen.TestModelCandidates))
		for _, name := range qwen.TestModelCandidates {
			models = append(models, qwen.NewTestClient(name))
		}
		return fallback.New(models)
	default:
		panic("unknown test provider: " + provider)
	}
}
