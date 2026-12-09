//go:build integration

package thinking_smoke_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"crew-go/example/internal/testllm"
	"crew-go/model"
	"crew-go/schema"
)

// 只观察成功建流的响应；百炼候选在建流时可能先遇到额度错误。
type closeTransport struct {
	base http.RoundTripper
	body *observedBody
}

func (tr *closeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := tr.base.RoundTrip(req)
	if err == nil && resp.StatusCode == http.StatusOK {
		tr.body = &observedBody{ReadCloser: resp.Body, requestErr: req.Context().Err, closed: make(chan error, 1)}
		resp.Body = tr.body
	}
	return resp, err
}

type observedBody struct {
	io.ReadCloser
	requestErr func() error
	readEOF    atomic.Bool
	closed     chan error
}

func (b *observedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if errors.Is(err, io.EOF) {
		b.readEOF.Store(true)
	}
	return n, err
}

func (b *observedBody) Close() error {
	cause := b.requestErr()
	err := b.ReadCloser.Close()
	var evidenceErr error
	switch {
	case err != nil:
		evidenceErr = fmt.Errorf("close response body: %w", err)
	case b.readEOF.Load():
		evidenceErr = errors.New("response already reached EOF")
	case !errors.Is(cause, context.Canceled):
		evidenceErr = fmt.Errorf("response closed without request cancellation: %v", cause)
	}
	select {
	case b.closed <- evidenceErr:
	default:
	}
	return err
}

func closeDuringThinking(t *testing.T, provider string, base http.RoundTripper) error {
	t.Helper()
	tr := &closeTransport{base: base}
	m := testllm.NewWithHTTPClient(provider, 0, &http.Client{Transport: tr})
	return checkThinkingClose(t, provider, m, tr, thinkingOption(provider, true))
}

func checkThinkingClose(t *testing.T, provider string, m model.ChatModel, tr *closeTransport, opts ...model.Option) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	msg := schema.UserMessage("计算 137 × 283 + 419 × 53，只回答十进制整数。")
	reader, err := m.Stream(ctx, []*schema.Message{msg}, append(opts, model.WithMaxTokens(512))...)
	if err != nil {
		return err
	}
	defer reader.Close()
	if tr.body == nil {
		return errors.New("stream has no observed HTTP response")
	}
	for {
		chunk, err := reader.Recv(ctx)
		if err != nil {
			return fmt.Errorf("ended before reasoning: %w", err)
		}
		if chunk == nil {
			return errors.New("received nil stream chunk")
		}
		if chunk.Content != "" || chunk.Refusal != "" || len(schema.GetToolCalls(chunk)) > 0 ||
			(chunk.Metadata != nil && chunk.Metadata.FinishReason != "") {
			return errors.New("received output or a finish reason before closing")
		}
		if strings.TrimSpace(chunk.ReasoningContent) != "" {
			break
		}
	}
	start := time.Now()
	reader.Close()
	select {
	case err := <-tr.body.closed:
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("caller context ended: %w", err)
		}
		t.Logf("服务 %s 收到推理片段后关闭流，HTTP 请求已取消并释放响应体，关闭耗时 %v", provider, time.Since(start))
		return nil
	case <-time.After(3 * time.Second):
		return errors.New("response body still open after reader close")
	}
}

func TestSmoke_ThinkingClose(t *testing.T) {
	if err := closeDuringThinking(t, thinkingProvider(t), http.DefaultTransport); err != nil {
		t.Fatal(err)
	}
}

func TestAdv_ThinkingCloseFixture(t *testing.T) {
	t.Setenv("PAAS_API_KEY", "fixture")
	for _, tc := range []struct {
		name  string
		delta string
	}{
		{"reasoning", `{"reasoning_content":"piece"}`},
		{"answer", `{"content":"42"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			disconnected := make(chan struct{})
			release := make(chan struct{})
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Thinking bool `json:"enable_thinking"`
					Stream   bool `json:"stream"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !req.Thinking || !req.Stream {
					http.Error(w, "expected a thinking stream", http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				if _, err := fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":%s}]}\n\n", tc.delta); err != nil {
					t.Errorf("write: %v", err)
					return
				}
				if err := http.NewResponseController(w).Flush(); err != nil {
					t.Errorf("flush: %v", err)
					return
				}
				select {
				case <-r.Context().Done():
					close(disconnected)
				case <-release:
				}
			}))
			defer server.Close()
			defer close(release)
			t.Setenv("PAAS_BASE_URL", server.URL)
			err := closeDuringThinking(t, "onepaas", server.Client().Transport)
			if tc.name == "answer" {
				if err == nil || !strings.Contains(err.Error(), "received output") {
					t.Fatalf("直接交付正文时应拒绝验收，得到 %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-disconnected:
			case <-time.After(time.Second):
				t.Fatal("客户端已退出，但服务端仍在等待")
			}
		})
	}
}

func TestAdv_ThinkingCloseRejectsDrainedBody(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	body := &observedBody{
		ReadCloser: io.NopCloser(strings.NewReader("data: [DONE]\n\n")),
		requestErr: ctx.Err,
		closed:     make(chan error, 1),
	}
	if _, err := io.Copy(io.Discard, body); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := body.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-body.closed; err == nil || !strings.Contains(err.Error(), "already reached EOF") {
		t.Fatalf("已读至 EOF 后取消请求应拒绝验收，得到 %v", err)
	}
}
