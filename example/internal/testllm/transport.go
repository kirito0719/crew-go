//go:build integration

package testllm

import (
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"sync/atomic"
)

// handshakeTransport 为真模型测试中难以定位的 EOF 保留 TLS 阶段，沿用原传输的代理、证书校验和连接池。
type handshakeTransport struct{ base http.RoundTripper }

func (t handshakeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	var handshakeEOF, gotConn atomic.Bool
	trace := &httptrace.ClientTrace{
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
			if isEOF(err) {
				handshakeEOF.Store(true)
			}
		},
		GotConn: func(httptrace.GotConnInfo) { gotConn.Store(true) },
	}
	// 同一请求可能复用另一条空闲连接，只有始终未取得可用连接才归因于握手。
	ctx := httptrace.WithClientTrace(req.Context(), trace)
	resp, err := t.base.RoundTrip(req.WithContext(ctx))
	if isEOF(err) && handshakeEOF.Load() && !gotConn.Load() {
		return nil, fmt.Errorf("tls handshake ended before sending the API request: %w", err)
	}
	return resp, err
}

func isEOF(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}
