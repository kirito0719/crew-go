package iolimit

import (
	"io"
	"net/http"
)

// Transport 给模型或工具的 HTTP 客户端限制并发，next 为 nil 时使用 http.DefaultTransport。
// 请求失败、响应体读到结尾、读取失败或主动关闭时归还名额。流式请求不在收到响应头时提前释放。
// 101 升级的双向连接保留写入能力，关闭连接才归还名额。
// 同一 I/O 在这里或在调用端使用 [Limiter.Acquire]，只选一处，避免重复申请。
func (l *Limiter) Transport(next http.RoundTripper) http.RoundTripper {
	if next == nil {
		next = http.DefaultTransport
	}
	return transport{l, next}
}

type transport struct {
	limiter *Limiter
	next    http.RoundTripper
}

func (t transport) RoundTrip(req *http.Request) (*http.Response, error) {
	release, err := t.limiter.Acquire(req.Context())
	if err != nil {
		// RoundTripper 接管了请求体，即使没有派发也要关闭。保留准入失败的原错。
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, err
	}
	handedOff := false
	defer func() {
		if !handedOff {
			release()
		}
	}()
	resp, err := t.next.RoundTrip(req)
	if err == nil && resp != nil && resp.Body != nil && resp.Body != http.NoBody {
		if duplex, ok := resp.Body.(io.ReadWriteCloser); ok && resp.StatusCode == http.StatusSwitchingProtocols {
			resp.Body = &limitedDuplex{duplex, release}
		} else {
			resp.Body = &limitedBody{resp.Body, release}
		}
		handedOff = true
	}
	return resp, err
}

func (t transport) CloseIdleConnections() {
	if idle, ok := t.next.(interface{ CloseIdleConnections() }); ok {
		idle.CloseIdleConnections()
	}
}

type limitedDuplex struct {
	io.ReadWriteCloser
	release func()
}

func (b *limitedDuplex) Close() error {
	defer b.release()
	return b.ReadWriteCloser.Close()
}

type limitedBody struct {
	io.ReadCloser
	release func()
}

func (b *limitedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		b.release()
	}
	return n, err
}

func (b *limitedBody) Close() error {
	defer b.release()
	return b.ReadCloser.Close()
}
