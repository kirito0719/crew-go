package schema_test

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"

	"crew-go/schema"
)

func TestStreamTerminalOrder(t *testing.T) {
	producerErr := errors.New("上游失败")
	for _, tc := range []struct {
		name    string
		prepare func(*schema.StreamReader[int])
		want    error
	}{
		{"关流后生产者退出", func(sr *schema.StreamReader[int]) { sr.Close(); schema.CloseSend(sr) }, schema.ErrStreamCanceled},
		{"生产者已退出但还未消费完", func(sr *schema.StreamReader[int]) { schema.CloseSend(sr); sr.Close() }, schema.ErrStreamCanceled},
		{"提前关闭后收到网络错误", func(sr *schema.StreamReader[int]) {
			sr.Close()
			schema.SendError(sr, producerErr)
			schema.CloseSend(sr)
		}, schema.ErrStreamCanceled},
		{"未消费的上游错误不影响主动放弃", func(sr *schema.StreamReader[int]) {
			schema.SendError(sr, producerErr)
			sr.Close()
			schema.CloseSend(sr)
		}, schema.ErrStreamCanceled},
		{"读到真实错误再关流", func(sr *schema.StreamReader[int]) { schema.SendError(sr, producerErr); schema.CloseSend(sr) }, producerErr},
		{"已发出的错误无需等待关流", func(sr *schema.StreamReader[int]) { schema.SendError(sr, producerErr) }, producerErr},
		{"正常读完", func(sr *schema.StreamReader[int]) { schema.CloseSend(sr) }, io.EOF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sr, send := schema.NewStreamReader[int](2)
			defer sr.Close()
			var notified []error
			sr.ObserveEnd(func(err error) { notified = append(notified, err) })
			send(1)
			send(2)
			tc.prepare(sr)
			for _, v := range []int{1, 2} {
				if got, err := sr.Recv(t.Context()); err != nil || got != v {
					t.Fatalf("已送达的片段 %d 收到 %d，错误 %v", v, got, err)
				}
			}
			if _, err := sr.Recv(t.Context()); !errors.Is(err, tc.want) {
				t.Fatalf("终态 %v，期望 %v", err, tc.want)
			}
			sr.Close()
			if len(notified) != 1 || !errors.Is(notified[0], tc.want) {
				t.Fatalf("终态通知 %v，期望 %v", notified, tc.want)
			}
			var after error
			sr.ObserveEnd(func(err error) { after = err })
			if !errors.Is(after, tc.want) {
				t.Fatalf("迟到的观察者收到 %v，期望 %v", after, tc.want)
			}
		})
	}
}

func TestStreamCloseAfterReadAhead(t *testing.T) {
	for _, failed := range []bool{false, true} {
		sr, send := schema.NewStreamReader[int](1)
		send(7)
		peekEnd := io.EOF
		if failed {
			peekEnd = io.ErrUnexpectedEOF
			schema.SendError(sr, peekEnd)
		}
		schema.CloseSend(sr)
		var observed error
		sr.ObserveEnd(func(err error) { observed = err })
		n, err := sr.ReadAhead(t.Context(), func(int) bool { return false })
		if n != 1 || !errors.Is(err, peekEnd) || observed != nil {
			t.Fatalf("预读 n=%d err=%v observed=%v", n, err, observed)
		}
		sr.Close()
		want := schema.ErrStreamCanceled
		if n, err := sr.ReadAhead(t.Context(), func(int) bool { return false }); n != 1 || !errors.Is(err, want) {
			t.Fatalf("关闭后再次预读 n=%d err=%v", n, err)
		}
		if got, err := sr.Recv(t.Context()); got != 7 || err != nil {
			t.Fatalf("预读片段 %d，错误 %v", got, err)
		}
		if _, err := sr.Recv(t.Context()); !errors.Is(err, want) || !errors.Is(observed, want) {
			t.Fatalf("预读后终态 %v，观察者收到 %v，期望 %v", err, observed, want)
		}
	}
}

func TestStreamCloseDrainsOnlyExistingItems(t *testing.T) {
	sr, send := schema.NewStreamReader[int](2)
	send(1)
	sr.Close()
	send(2)
	schema.CloseSend(sr)
	if got, err := sr.Recv(t.Context()); got != 1 || err != nil {
		t.Fatalf("关闭前已入队的片段 %d，错误 %v", got, err)
	}
	if got, err := sr.Recv(t.Context()); !errors.Is(err, schema.ErrStreamCanceled) {
		t.Fatalf("关闭后仍入队的片段 %d，错误 %v", got, err)
	}
}

func TestStreamCloseAfterConsumerEOFStaysComplete(t *testing.T) {
	sr, _ := schema.NewStreamReader[int](0)
	schema.CloseSend(sr)
	if _, err := sr.Recv(t.Context()); err != io.EOF {
		t.Fatalf("正常闭流 %v", err)
	}
	sr.Close()
	if _, err := sr.ReadAhead(t.Context(), func(int) bool { return false }); err != io.EOF {
		t.Fatalf("读完关闭后预读 %v", err)
	}
	if _, err := sr.Recv(t.Context()); err != io.EOF {
		t.Fatalf("读完关闭后读取 %v", err)
	}
}

func TestStreamConcurrentCloseAndEOFHaveOneOutcome(t *testing.T) {
	for range 100 {
		sr, _ := schema.NewStreamReader[int](0)
		var end error
		sr.ObserveEnd(func(err error) { end = err })
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Go(func() { <-start; sr.Close() })
		wg.Go(func() { <-start; schema.CloseSend(sr) })
		close(start)
		_, err := sr.Recv(t.Context())
		wg.Wait()
		if end != err || (end != io.EOF && end != schema.ErrStreamCanceled) {
			t.Fatalf("终态 %v 观察者收到 %v", err, end)
		}
	}
}

func TestStreamReceiveDeadlineDoesNotSettleStream(t *testing.T) {
	sr, send := schema.NewStreamReader[int](1)
	defer sr.Close()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var observed error
	sr.ObserveEnd(func(err error) { observed = err })
	if _, err := sr.Recv(ctx); !errors.Is(err, context.Canceled) || observed != nil {
		t.Fatalf("单次读取取消 %v 观察者收到 %v", err, observed)
	}
	send(7)
	schema.CloseSend(sr)
	if got, err := sr.Recv(t.Context()); err != nil || got != 7 {
		t.Fatalf("恢复读取 %d，错误 %v", got, err)
	}
	if _, err := sr.Recv(t.Context()); err != io.EOF || observed != io.EOF {
		t.Fatalf("正常终态 %v 观察者收到 %v", err, observed)
	}
}
