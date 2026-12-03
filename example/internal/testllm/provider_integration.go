//go:build integration

package testllm

import (
	"os"
	"strings"
	"testing"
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
	if err := CheckProvider(provider); err != nil {
		t.Fatal(err)
	}
	return provider
}
