package schema

import (
	"context"
	"errors"
	"io"
	"sync"
)

// StreamReader 为消耗流项提供基于拉取的接口。
//
// 生命周期：
//   - 生产者：调用 send 函数推送项；出错时调用 SendError 标记错误；
//     完成时调用 CloseSend 信号流正常结束
//   - 消费者：调用 Recv 直到返 io.EOF（正常结束）或具体业务错；
//     ErrStreamCanceled 表示消费者主动 Close
//
// **API 演进**（Phase 5.6 audit）：
//   - 旧 Recv 返 (T, bool) — ok=false 不区分 EOF / error / cancel
//   - 新 Recv 返 (T, error) — 业务错通过 SendError 推到消费端，区分 io.EOF 与
//     具体错。compose_v2 chunk streaming 等业务能正确传播 LLM 流式中途出错。
type StreamReader[T any] struct {
	ch       chan T
	errCh    chan error // 业务错通道——SendError 写入；Recv 优先排空 ch 后从此读
	done     chan struct{}
	cancel   context.CancelFunc
	recvOnce sync.Once // 保护 close(done)   — 消费者端
	sendOnce sync.Once // 保护 close(ch)      — 生产者端

	// heldErr 是 Recv 已经从 errCh 取出、但 ch 里还有错误之前发出的项而暂缓交出的错误：
	// 错误必须排在它之前发出的项后面。只有 Recv 读写它。
	mu            sync.Mutex
	heldErr       error
	terminal      error
	observers     []func(error)
	readObservers []func(T, error)

	// 预读队列仅由串行的流消费者访问。
	prefetched    []T
	prefetchedEnd error
}

// ErrStreamCanceled 表示消费者主动调 Close 中止了流（Recv 返回此错给消费方）。
var ErrStreamCanceled = errors.New("stream canceled by consumer")

// NewStreamReader 创建 StreamReader 和发送函数。
// 生产者调用 send(item) 推送项，然后在完成时调用 CloseSend(sr)。
// 出错时调用 SendError(sr, err)——下次 Recv 返 err。
//
// **review-v6 M-24 文档化协议** (consumer 必读):
//
// caller 必须 defer reader.Close() — 否则消费者 abandon 时 producer 在
// `sr.ch <- item` (line 44) 阻塞 (buffer 满 + 无人读 + done 未 fire) 永久泄漏
// goroutine + 持有的 HTTP body / connection 不释放. send 闭包不监听 ctx 是
// 设计权衡 (改接 ctx 需 API 改动), caller 侧 defer Close 是必修规则.
//
// 错误 pattern (会泄漏):
//
//	reader, _ := llm.Stream(ctx, msgs)
//	if panic { return } // ★ reader 没关 → producer 永久阻塞
//
// 正确 pattern:
//
//	reader, _ := llm.Stream(ctx, msgs)
//	defer reader.Close() // ★ 必须 defer
func NewStreamReader[T any](bufSize int) (*StreamReader[T], func(T)) {
	return NewStreamReaderWithCancel[T](bufSize, nil)
}

// NewStreamReaderWithCancel 创建流，消费方第一次 Close 时取消生产方的读取。
// 生产方结束时仍负责释放自己的资源并调用 CloseSend。
func NewStreamReaderWithCancel[T any](bufSize int, cancel context.CancelFunc) (*StreamReader[T], func(T)) {
	sr := &StreamReader[T]{
		ch:     make(chan T, bufSize),
		errCh:  make(chan error, 1), // 容量 1：业务错只投递一次
		done:   make(chan struct{}),
		cancel: cancel,
	}
	send := func(item T) {
		// 关闭之后不再排入新片段。若已阻塞在发送上，下面的 done 分支负责唤醒。
		select {
		case <-sr.done:
			return
		default:
		}
		select {
		case sr.ch <- item:
		case <-sr.done:
		}
	}
	return sr, send
}

// Recv 返回下一个项。
//
// 返回值的含义：
//   - nil：成功取到项，T 是有效值
//   - io.EOF：流正常结束（生产者调 CloseSend 且无 pending err）
//   - ErrStreamCanceled：消费者主动 Close 中止
//   - ctx.Err()：caller ctx cancel / deadline 到（典型 context.Canceled 或
//     context.DeadlineExceeded）——audit Round 7 Bug 4 修复后新增四态
//   - 其他业务错：生产者通过 SendError 推送（如 LLM 流式中途出错）
//
// **audit Round 7 Bug 4 修复**：之前 Recv 不接 ctx，第三方 model SDK 实现的
// producer goroutine 不感知 ctx 时（典型场景：批量 proxy / 异步队列）caller
// ctx cancel 完全无效，Recv 永久阻塞。改为强制 ctx 参数让 caller 必显式传 ctx，
// select 加 ctx.Done 分支保证 cancel 即时生效。
//
// 已交付的片段先于错误和取消。第一次 Recv 读到生产方的结论之前 Close，
// 即使生产方已经退出或 ReadAhead 已预读到队尾，流也按消费方提前关闭结算。
// 已通过 Recv 交付的业务错或正常 EOF 不受后续 Close 影响。
//
// **错误排在它之前发出的项后面**：生产方「send → SendError」时，项一定先进了 ch。可消费方
// 若恰在两次 select 之间被抢占，醒来时 ch 与 errCh 同时就绪、select 随机选，先拿到错误就
// 丢了那一项（实测 30 万次 1 次）。所以取到错误时再看一眼 ch：还有项就先交项、错误暂缓，
// 等 ch 里错误之前的项交完再交错误。
func (sr *StreamReader[T]) Recv(ctx context.Context) (T, error) {
	var zero T
	sr.mu.Lock()
	if len(sr.prefetched) != 0 {
		item := sr.prefetched[0]
		sr.prefetched[0] = zero
		sr.prefetched = sr.prefetched[1:]
		if len(sr.prefetched) == 0 {
			sr.prefetched = nil
		}
		sr.mu.Unlock()
		return item, nil
	}
	end := sr.prefetchedEnd
	sr.prefetchedEnd = nil
	sr.mu.Unlock()
	if end != nil {
		return zero, sr.resolveTerminal(end, true)
	}
	item, err, terminal := sr.receive(ctx)
	if terminal {
		err = sr.resolveTerminal(err, true)
	}
	return item, err
}

// ReadAhead 读到 ready 匹配的第一项或流结束，返回已暂存的项数与读错误。已读项和生产方
// 的结局留给后续 Recv；预读本身不触发 ObserveEnd。由同一个消费者与 Recv 串行调用。
func (sr *StreamReader[T]) ReadAhead(ctx context.Context, ready func(T) bool) (int, error) {
	for _, item := range sr.prefetched {
		if ready(item) {
			return len(sr.prefetched), nil
		}
	}
	if sr.prefetchedEnd != nil {
		return len(sr.prefetched), sr.resolveTerminal(sr.prefetchedEnd, false)
	}
	for {
		if err := ctx.Err(); err != nil {
			return len(sr.prefetched), err
		}
		item, err, terminal := sr.receive(ctx)
		if err != nil {
			if terminal {
				err = sr.resolveTerminal(err, false)
				sr.prefetchedEnd = err
			}
			return len(sr.prefetched), err
		}
		sr.prefetched = append(sr.prefetched, item)
		if ready(item) {
			return len(sr.prefetched), nil
		}
	}
}

// ObserveRead 在首次读取前登记原始片段和生产方结局观察者。和 Recv、ReadAhead 串行调用。
// 预读片段只通知一次。观察者须只读，提前 Close 可能与观察回调并发。
func (sr *StreamReader[T]) ObserveRead(observe func(T, error)) {
	if observe != nil {
		sr.readObservers = append(sr.readObservers, observe)
	}
}

func (sr *StreamReader[T]) receive(ctx context.Context) (T, error, bool) {
	item, err, end := sr.nextItem(ctx)
	if err == nil || end {
		for _, observe := range sr.readObservers {
			observe(item, err)
		}
	}
	return item, err, end
}

func (sr *StreamReader[T]) nextItem(ctx context.Context) (T, error, bool) {
	var zero T
	// 先排空 ch 中已有的片段，保持已交付片段优先于取消或后续错误。
	select {
	case item, ok := <-sr.ch:
		if ok {
			return item, nil, false
		}
		return zero, sr.endErr(), true
	default:
	}
	if err := sr.takeHeldErr(); err != nil {
		return zero, err, true
	}
	select {
	case item, ok := <-sr.ch:
		if ok {
			return item, nil, false
		}
		return zero, sr.endErr(), true
	case err := <-sr.errCh:
		item, err := sr.deliverErr(err)
		return item, err, err != nil
	case <-sr.done:
		// 两次 select 之间可能刚好收到片段再被关闭，仍要先交出已到达的项。
		item, err := sr.deliverErr(ErrStreamCanceled)
		return item, err, err != nil
	case <-ctx.Done():
		return zero, ctx.Err(), false
	}
}

// deliverErr 交出刚从 errCh 取到的错误；ch 里还有项（错误之前发出的）时先交项、错误暂缓。
func (sr *StreamReader[T]) deliverErr(err error) (T, error) {
	if err == nil {
		err = io.EOF
	}
	select {
	case item, ok := <-sr.ch:
		if ok {
			sr.holdErr(err)
			return item, nil
		}
	default:
	}
	var zero T
	return zero, err
}

// endErr 是 ch 已关闭时的结论：暂缓的错误 > errCh 里的错误 > io.EOF。
func (sr *StreamReader[T]) endErr() error {
	if err := sr.takeHeldErr(); err != nil {
		return err
	}
	select {
	case err := <-sr.errCh:
		if err == nil {
			err = io.EOF
		}
		return err
	default:
		return io.EOF
	}
}

// ObserveEnd 登记一次结局通知。消费方读到生产方的结局或提前 Close 时同步通知，
// 结局已经可见时立即通知。单次 Recv 的 ctx 到期不会结算整条流。
func (sr *StreamReader[T]) ObserveEnd(observe func(error)) {
	if observe == nil {
		return
	}
	sr.mu.Lock()
	terminal := sr.terminal
	if terminal == nil {
		sr.observers = append(sr.observers, observe)
	}
	sr.mu.Unlock()
	if terminal != nil {
		observe(terminal)
	}
}

// resolveTerminal 为预读、实际读取和关闭统一判定队尾。预读不结算，只有 Recv
// 和 Close 可以确认结果并通知观察者。回调在锁外执行，允许回调中再次关闭流。
func (sr *StreamReader[T]) resolveTerminal(err error, commit bool) error {
	sr.mu.Lock()
	if sr.terminal != nil {
		// 已读出的生产者错误只交付一次。主动关闭则始终是取消，不能因生产者
		// 随后关闭了 ch 而把残缺的输出重新认作完整。
		terminal := sr.terminal
		sr.mu.Unlock()
		if terminal == ErrStreamCanceled {
			return terminal
		}
		return io.EOF
	}
	select {
	case <-sr.done:
		err = ErrStreamCanceled
	default:
	}
	if !commit {
		sr.mu.Unlock()
		return err
	}
	sr.terminal = err
	observers := sr.observers
	sr.observers = nil
	sr.mu.Unlock()
	for _, observe := range observers {
		observe(err)
	}
	return err
}

func (sr *StreamReader[T]) holdErr(err error) {
	sr.mu.Lock()
	sr.heldErr = err
	sr.mu.Unlock()
}

func (sr *StreamReader[T]) takeHeldErr() error {
	sr.mu.Lock()
	defer sr.mu.Unlock()
	err := sr.heldErr
	sr.heldErr = nil
	return err
}

// Close 表示消费者不再需要项。
// 可以安全地并发或多次调用。
//
// 生产者结束流用 [CloseSend]，不用 Close：消费者读完已发出的项之后拿到的是 ErrStreamCanceled
// （流被中止），而不是 io.EOF（流正常结束）。BasicAgent 把前者当成这次模型调用失败。
func (sr *StreamReader[T]) Close() {
	sr.recvOnce.Do(func() {
		close(sr.done)
		if sr.cancel != nil {
			sr.cancel()
		}
	})
	sr.resolveTerminal(ErrStreamCanceled, true)
}

// Done 返回一个 channel，消费者调用 Close() 后该 channel 被关闭。
// 生产者可以监听此 channel 以感知消费者提前退出，避免 goroutine 泄漏。
func (sr *StreamReader[T]) Done() <-chan struct{} {
	return sr.done
}

// CloseSend 在生产者发送所有项时调用。
// 可以安全地并发或多次调用。
func CloseSend[T any](sr *StreamReader[T]) {
	sr.sendOnce.Do(func() {
		close(sr.ch)
	})
}

// SendError 投递业务错给消费者——下次 Recv 返该 err。仅投递一次（多次调用后续
// 静默丢弃，避免 buffer 阻塞）。
//
// 典型用法：LLM 流式生成中途出错（rate limit / network drop）时生产者投递错给
// 消费者；消费者拿到具体 err 而非"似乎正常结束"。
func SendError[T any](sr *StreamReader[T], err error) {
	if err == nil {
		return
	}
	select {
	case sr.errCh <- err:
	default:
		// errCh 已满（已投递过）——静默丢弃
	}
}

// NewSingleChunkReader 将单个值包装为已关闭的 StreamReader。
// 常用于将同步调用结果适配为流式接口（降级包装）。
func NewSingleChunkReader[T any](item T) *StreamReader[T] {
	sr, send := NewStreamReader[T](1)
	send(item)
	CloseSend(sr)
	return sr
}
