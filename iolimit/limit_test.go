package iolimit_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/iolimit"
)

func limiter(t *testing.T, limits iolimit.Limits) *iolimit.Limiter {
	t.Helper()
	l, err := iolimit.New(limits)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func acquire(t *testing.T, l *iolimit.Limiter, ctx context.Context) func() {
	t.Helper()
	c, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	release, err := l.Acquire(c)
	if err != nil {
		t.Fatal(err)
	}
	return release
}

func blocked(t *testing.T, l *iolimit.Limiter, ctx context.Context) {
	t.Helper()
	c, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if release, err := l.Acquire(c); !errors.Is(err, context.DeadlineExceeded) || release != nil {
		t.Fatalf("expected blocked, got %v", err)
	}
}

func TestOwnerAndTaskDoNotReserveOtherSlots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := limiter(t, iolimit.Limits{Total: 3, PerOwner: 2, PerRun: 1})
		owner := compose_v2.WithOwner(t.Context(), "a")
		session := agent_v2.NewRunSession()
		run := agent_v2.WithSession(owner, session)
		first := acquire(t, l, run)
		blocked(t, l, agent_v2.WithSession(owner, agent_v2.NewSharedChildSession(session)))
		second := acquire(t, l, agent_v2.WithSession(owner, agent_v2.NewRunSession()))
		wait, cancel := context.WithCancel(owner)
		defer cancel()
		done := make(chan error, 1)
		go func() {
			release, err := l.Acquire(wait)
			if release != nil {
				release()
			}
			done <- err
		}()
		synctest.Wait()
		// 同一 RunID 的不同 Owner 可以用到剩余名额，队首饱和的分组不能挡住它。
		b := agent_v2.WithSession(compose_v2.WithOwner(t.Context(), "b"), session)
		third := acquire(t, l, b)
		blocked(t, l, t.Context())
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		first()
		first()
		one := acquire(t, l, run)
		blocked(t, l, t.Context())
		one()
		second()
		third()
		acquire(t, l, owner)()
	})
}

func TestAcquireCancellationAndRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := limiter(t, iolimit.Limits{Total: 1})
		for range 40 {
			release := acquire(t, l, t.Context())
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() {
				end, err := l.Acquire(ctx)
				if end != nil {
					end()
				}
				done <- err
			}()
			synctest.Wait()
			go cancel()
			release()
			if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		}
		acquire(t, l, t.Context())()
	})
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestTransportHoldsUntilBodySettles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := limiter(t, iolimit.Limits{Total: 1})
		req, err := http.NewRequestWithContext(t.Context(), "GET", "https://example.invalid/", nil)
		if err != nil {
			t.Fatal(err)
		}
		rt := l.Transport(transport(func(*http.Request) (*http.Response, error) {
			return &http.Response{Body: io.NopCloser(strings.NewReader("stream"))}, nil
		}))
		for _, drain := range []bool{true, false} {
			resp, err := rt.RoundTrip(req)
			if err != nil {
				t.Fatal(err)
			}
			blocked(t, l, t.Context())
			if drain {
				b, err := io.ReadAll(resp.Body)
				if err != nil || string(b) != "stream" {
					t.Fatalf("got %q %v", b, err)
				}
				acquire(t, l, t.Context())()
			}
			if err := resp.Body.Close(); err != nil {
				t.Fatal(err)
			}
			acquire(t, l, t.Context())()
		}
		bad := l.Transport(transport(func(*http.Request) (*http.Response, error) { return nil, io.ErrUnexpectedEOF }))
		if _, err := bad.RoundTrip(req); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("got %v", err)
		}
		acquire(t, l, t.Context())()
	})
}

func TestInvalidLimits(t *testing.T) {
	for _, limits := range []iolimit.Limits{{}, {Total: 1, PerOwner: -1}, {Total: 1, PerRun: -1}} {
		if _, err := iolimit.New(limits); err == nil {
			t.Fatalf("invalid limits accepted: %+v", limits)
		}
	}
}

type upgradeTransport struct{ idle bool }
type duplex struct{ bytes.Buffer }

func (*duplex) Close() error                      { return nil }
func (t *upgradeTransport) CloseIdleConnections() { t.idle = true }
func (t *upgradeTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusSwitchingProtocols, Body: &duplex{}}, nil
}

func TestUpgradeHoldsSlotUntilClosed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := limiter(t, iolimit.Limits{Total: 1})
		base := &upgradeTransport{}
		client := &http.Client{Transport: l.Transport(base)}
		resp, err := client.Get("https://example.invalid/")
		if err != nil {
			t.Fatal(err)
		}
		rw, ok := resp.Body.(io.ReadWriteCloser)
		if !ok {
			t.Fatal("response lost writer")
		}
		if _, err := io.ReadAll(rw); err != nil {
			t.Fatal(err)
		}
		blocked(t, l, t.Context())
		if _, err := io.WriteString(rw, "still open"); err != nil {
			t.Fatal(err)
		}
		if err := rw.Close(); err != nil {
			t.Fatal(err)
		}
		acquire(t, l, t.Context())()
		client.CloseIdleConnections()
		if !base.idle {
			t.Fatal("idle connections retained")
		}
	})
}
