package testllm_test

import (
	"strings"
	"testing"

	"crew-go/example/internal/testllm"
)

func TestSmokeProvider(t *testing.T) {
	t.Setenv("QWEN_API_KEY", "fixture")
	t.Setenv("PAAS_API_KEY", "fixture")
	for _, tc := range []struct {
		selector, endpoint, want, wantErr string
	}{
		{"", "", "qwen", ""},
		{" onepaas ", "https://example.invalid/v1", "onepaas", ""},
		{"onepaas", "http://example.invalid", "onepaas", "HTTPS"},
		{"typo", "", "typo", "未知"},
	} {
		t.Setenv("CREW_TEST_PROVIDER", tc.selector)
		t.Setenv("PAAS_BASE_URL", tc.endpoint)
		provider, err := testllm.SmokeProvider()
		if provider != tc.want || (tc.wantErr == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.wantErr) {
			t.Fatalf("selector=%q provider=%q err=%v", tc.selector, provider, err)
		}
	}
}
