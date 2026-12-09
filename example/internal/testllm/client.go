// Package testllm 为教学、冒烟和编排对照实验选择真实模型服务。
package testllm

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"

	"crew-go/fallback"
	"crew-go/model"
	"crew-go/model/deepseek"
	"crew-go/model/openai"
	"crew-go/model/qwen"
)

// SmokeProvider 选择命令行冒烟使用的服务并校验配置，未指定时沿用 Qwen。
func SmokeProvider() (string, error) {
	provider := strings.TrimSpace(os.Getenv("CREW_TEST_PROVIDER"))
	if provider == "" {
		provider = "qwen"
	}
	return provider, CheckProvider(provider)
}

// CheckProvider 在发起真模型测试前核对服务名称和所需配置。
func CheckProvider(provider string) error {
	keys := map[string]string{"openai": "OPENAI_API_KEY", "onepaas": "PAAS_API_KEY", "qwen": "QWEN_API_KEY", "deepseek": "DEEPSEEK_API_KEY"}
	key, ok := keys[provider]
	if !ok {
		return fmt.Errorf("未知的真实服务 %q", provider)
	}
	if os.Getenv(key) == "" {
		return fmt.Errorf("真实服务 %q 缺少 %s", provider, key)
	}
	if provider == "onepaas" {
		u, err := url.Parse(os.Getenv("PAAS_BASE_URL"))
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
			return fmt.Errorf("OnePaaS 需要配置 HTTPS 的 PAAS_BASE_URL")
		}
	}
	return nil
}

// liveHTTPOption 沿用传入客户端的连接池、超时、cookie 与重定向策略，仅补充握手错误上下文。
func liveHTTPOption(c *http.Client) openai.ClientOption {
	base := c.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	return openai.WithHTTPClient(&http.Client{Transport: handshakeTransport{base}, Timeout: c.Timeout, Jar: c.Jar, CheckRedirect: c.CheckRedirect})
}

// New 创建指定服务的客户端。maxOutput 为正时限制对照实验的单次输出。
func New(provider string, maxOutput int) model.ChatModel {
	return NewWithHTTPClient(provider, maxOutput, http.DefaultClient)
}

// NewWithHTTPClient 供冒烟测试在请求发送时核对协议字段，client 为 nil 时使用默认客户端。
func NewWithHTTPClient(provider string, maxOutput int, client *http.Client) model.ChatModel {
	if client == nil {
		client = http.DefaultClient
	}
	switch provider {
	case "openai":
		name := os.Getenv("OPENAI_SMOKE_MODEL")
		if name == "" {
			name = "gpt-5.4-mini"
		}
		opts := []openai.ClientOption{liveHTTPOption(client)}
		if maxOutput > 0 {
			opts = append(opts, openai.WithExtraBody(map[string]any{"max_completion_tokens": maxOutput}))
		}
		return openai.NewClient(os.Getenv("OPENAI_API_KEY"), name, opts...)
	case "onepaas":
		return NewOnePaaS(os.Getenv("PAAS_BASE_URL"), os.Getenv("PAAS_API_KEY"), os.Getenv("PAAS_MODEL"), maxOutput, client)
	case "deepseek":
		return deepseek.NewClient(os.Getenv("DEEPSEEK_API_KEY"), "", openai.WithHTTPClient(client))
	case "qwen":
		models := make([]model.ChatModel, 0, len(qwen.TestModelCandidates))
		for _, name := range qwen.TestModelCandidates {
			models = append(models, qwen.NewTestClient(name, openai.WithHTTPClient(client)))
		}
		return fallback.New(models)
	default:
		panic("unknown test provider: " + provider)
	}
}

// NewOnePaaS 为指定网关和模型构造客户端，供冒烟和固定模型对照共用相同的请求配置。
func NewOnePaaS(baseURL, key, modelName string, maxOutput int, client *http.Client) model.ChatModel {
	if client == nil {
		client = http.DefaultClient
	}
	extra := map[string]any{"enable_thinking": false}
	if maxOutput > 0 {
		extra["max_tokens"] = maxOutput
	}
	return openai.NewCompatible(openai.Preset{System: "onepaas", BaseURL: strings.TrimRight(baseURL, "/"), DefaultModel: DefaultOnePaaSModel, ExtraBody: extra}, key, modelName, liveHTTPOption(client))
}

// DefaultOnePaaSModel 是网关未显式指定模型时用于评测的 Qwen 模型。
const DefaultOnePaaSModel = "qwen3.8-max"
