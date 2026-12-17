//go:build integration

package testllm

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// 读完整个 ClientHello 再关连接，让客户端在收到 ServerHello 之前得到 EOF。
func TestAdv_TransportHandshakeEOF(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err == nil {
			defer conn.Close()
			err = conn.SetDeadline(time.Now().Add(5 * time.Second))
			var header [5]byte
			if err == nil {
				_, err = io.ReadFull(conn, header[:])
			}
			if err == nil {
				_, err = io.CopyN(io.Discard, conn, int64(binary.BigEndian.Uint16(header[3:])))
			}
		}
		done <- err
	}()
	client := &http.Client{Transport: handshakeTransport{&http.Transport{}}, Timeout: 5 * time.Second}
	_, err = client.Get("https://" + ln.Addr().String())
	ln.Close()
	if serverErr := <-done; serverErr != nil {
		t.Fatal(serverErr)
	}
	if !isEOF(err) || !strings.Contains(err.Error(), "tls handshake") {
		t.Fatalf("没有定位握手阶段或丢失 EOF：%v", err)
	}
}

func TestAdv_TransportHTTPAndBodyEOF(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/status", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) })
	mux.HandleFunc("/body", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "20")
		if _, err := io.WriteString(w, "short"); err != nil {
			t.Error(err)
		}
	})
	mux.HandleFunc("/headers", func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		conn.Close()
	})
	s := httptest.NewTLSServer(mux)
	defer s.Close()
	tr := s.Client().Transport.(*http.Transport).Clone()
	defer tr.CloseIdleConnections()
	probe := &responseCounter{base: tr}
	client := &http.Client{Transport: handshakeTransport{probe}, Timeout: 5 * time.Second}
	res, err := client.Get(s.URL + "/status")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("服务端状态码=%d", res.StatusCode)
	}
	res, err = client.Get(s.URL + "/body")
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.ReadAll(res.Body)
	res.Body.Close()
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("响应正文截断时得到 %v", err)
	}
	_, err = client.Get(s.URL + "/headers")
	if !isEOF(err) || strings.Contains(err.Error(), "tls handshake") {
		t.Fatalf("握手成功后的断连被误归因：%v", err)
	}
	// 403 和响应头前的断连各阻塞一次。正文截断已收到 200，仍由模型用例判定失败。
	if probe.responses.Load() != 1 || probe.blocked.Load() != 2 {
		t.Fatalf("响应计数错误，HTTP 200 为 %d，阻塞为 %d", probe.responses.Load(), probe.blocked.Load())
	}
}
