package mcp_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"crew-go/mcp"
)

type callReceiptTransport func(*http.Request) (*http.Response, error)

func (f callReceiptTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// 只替换 HTTP 传输，走真实握手、JSON-RPC 解析、RemoteTool 适配。
func TestCallResultRequiresReceipt(t *testing.T) {
	for _, x := range []struct {
		name, result string
		want         bool
	}{
		{"valid", `{"content":[{"type":"text","text":"receipt"}]}`, true},
		{"valid-empty", `{"content":[]}`, true},
		{"failed", `{"isError":true,"content":[{"type":"text","text":"no"}]}`, false},
		{"missing-text", `{"content":[{"type":"text"}]}`, false},
		{"empty-text", `{"content":[{"type":"text","text":""}]}`, true},
		{"primitive-structured", `{"structuredContent":false}`, false},
		{"no-block", `{"content":[null]}`, false},
		{"null-parts", `{"content":null,"structuredContent":null}`, false},
		{"structured-only", `{"structuredContent":{"ok":true}}`, true},
		{"null", `null`, false},
		{"missing", `{}`, false},
		{"unnegotiated-task", `{"task":{"taskId":"j1","status":"working"}}`, false},
	} {
		t.Run(x.name, func(t *testing.T) {
			var calls atomic.Int32
			tr := callReceiptTransport(func(req *http.Request) (*http.Response, error) {
				var msg struct {
					ID     json.RawMessage
					Method string
				}
				if err := json.NewDecoder(req.Body).Decode(&msg); err != nil {
					return nil, err
				}
				result := ""
				switch msg.Method {
				case "initialize":
					result = `{"protocolVersion":"2025-06-18","capabilities":{"tools":{}},"serverInfo":{"name":"stub","version":"1"}}`
				case "notifications/initialized":
					return &http.Response{StatusCode: 202, Body: http.NoBody, Header: make(http.Header)}, nil
				case "tools/call":
					calls.Add(1)
					result = x.result
				default:
					return nil, fmt.Errorf("unexpected method %s", msg.Method)
				}
				body := fmt.Sprintf(`{"id":%s,"jsonrpc":"2.0","result":%s}`, msg.ID, result)
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{"Content-Type": []string{"application/json"}}}, nil
			})
			c, err := mcp.NewStreamableHTTPClient("stub", "https://fixture.invalid/mcp", mcp.WithHTTPClient(&http.Client{Transport: tr}))
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			r, err := mcp.NewRemoteTool(c, mcp.ToolSpec{Name: "apply"}).Call(t.Context(), nil)
			if calls.Load() != 1 {
				t.Fatalf("unexpected invocation count %d, err=%v", calls.Load(), err)
			}
			ok := err == nil && r != nil && r.Success
			t.Logf("case=%s success=%t result=%+v err=%v", x.name, ok, r, err)
			if ok != x.want {
				t.Error("unexpected tool outcome")
			}
		})
	}
}

func TestListTools_CacheIsIsolated(t *testing.T) {
	srv := pagedServer(t, [][]string{{"read"}}, func(int) string { return "" })
	defer srv.Close()
	client, err := mcp.NewStreamableHTTPClient("read", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	for range 3 {
		specs, err := client.ListTools(t.Context())
		if err != nil || len(specs) != 1 || specs[0].InputSchema["type"] != "object" {
			t.Fatalf("schema changed: %+v %v", specs, err)
		}
		specs[0].InputSchema["type"] = "invalid"
	}
}
