package mcp

import (
	"net/http/httptest"
	"testing"
)

func TestHTTPHeaderOptionsReplaceCaseVariants(t *testing.T) {
	client, err := NewStreamableHTTPClient("headers", "https://example.invalid",
		WithHTTPHeader("X-Trace-Name", "first"),
		WithHTTPHeader("x-trace-name", "second"))
	if err != nil {
		t.Fatal(err)
	}
	if len(client.headers) != 1 {
		t.Fatalf("同一请求头保留了 %d 个配置值", len(client.headers))
	}
	req := httptest.NewRequest("POST", "/", nil)
	client.setRequestHeaders(req, nil)
	if values := req.Header.Values("X-Trace-Name"); len(values) != 1 || values[0] != "second" {
		t.Fatalf("请求应仅发送最后设置的值，实际为 %v", values)
	}
}
