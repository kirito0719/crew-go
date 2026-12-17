//go:build integration

package testllm

import (
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"crew-go/model"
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
		t.Skip("未选择真实服务，请设置本用例支持的 CREW_TEST_PROVIDER，或提供 QWEN_API_KEY / DEEPSEEK_API_KEY")
	}
	if err := CheckProvider(provider); err != nil {
		t.Fatal(err)
	}
	return provider
}

// Factory 为同一用例创建独立的客户端，所有成员共享本次测试的请求计数。
type Factory func(maxOutput int) model.ChatModel

// LiveFactory 只记录请求结果，不读取请求或响应正文。
func LiveFactory(t *testing.T, provider string) Factory {
	t.Helper()
	if provider != "onepaas" && provider != "openai" {
		return func(limit int) model.ChatModel { return New(provider, limit) }
	}
	probe := &responseCounter{base: http.DefaultTransport}
	t.Cleanup(func() {
		t.Logf("crew_live provider=%s responses=%d blocked=%d", provider, probe.responses.Load(), probe.blocked.Load())
	})
	client := *http.DefaultClient
	if client.Transport != nil {
		probe.base = client.Transport
	}
	client.Transport = probe
	return func(limit int) model.ChatModel { return NewWithHTTPClient(provider, limit, &client) }
}

type responseCounter struct {
	base               http.RoundTripper
	responses, blocked atomic.Int64
}

func (c *responseCounter) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := c.base.RoundTrip(r)
	switch {
	case err != nil || resp == nil:
		c.blocked.Add(1)
	case resp.StatusCode == http.StatusOK:
		c.responses.Add(1)
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests:
		c.blocked.Add(1)
	}
	return resp, err
}
