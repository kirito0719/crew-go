// Package budget 按逻辑任务累计模型请求，供编排成员、并行分支和重试共享。
package budget

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"crew-go/internal/panicerr"
)

// ErrExhausted 表示任务预算禁止继续请求。可用 errors.Is 判断。
var ErrExhausted error = blocked("task inference budget exhausted")

// ErrPersistence 表示账本写入未确认。继续请求前须核对存储并重新载入。
var ErrPersistence error = blocked("task budget persistence failed")

type blocked string

func (e blocked) Error() string { return string(e) }
func (blocked) NonRetryable()   {}

// IsBlocked 判断是否应停止重试与候选切换。
func IsBlocked(err error) bool { return errors.Is(err, ErrExhausted) || errors.Is(err, ErrPersistence) }

// Limits 是一个任务的准入策略。默认只观察，正数限额才生效。
// Calls 在发出请求前原子占用。Tokens 和 Cost 根据已回报用量限制下一次请求，
// 不预估在途消耗。Deadline 是绝对准入截止时间，不中断已发请求。
// 价格为每个输入、输出 token 的整数单价，与 Cost 使用相同的业务计量单位。
type Limits struct {
	Calls, Tokens, Cost     int64
	InputPrice, OutputPrice int64
	Deadline                time.Time
	Enforce                 bool
}

// State 是可序列化的账本。Calls 包括在途请求，Unknown 表示没有用量回执。
// OverLimit 统计遇到限额的准入次数，观察模式下仍允许这些请求。
type State struct {
	ID                                 string
	Limits                             Limits
	Calls, Pending, Unknown, OverLimit int64
	InputTokens, OutputTokens, Cost    int64
}

// Task 是单个逻辑任务的并发安全账本。每个独立任务使用 New 创建新账本。
type Task struct {
	mu    sync.Mutex
	state State
	save  func(State) error
	err   error
}

// Option 配置任务账本的持久化。
type Option func(*Task)

// WithRecorder 在每次预占及结算时同步保存整份快照。回调在账本锁内串行执行，
// 不能重入账本。调用方负责原子替换、写入超时与单写者隔离。
// 预占失败不发请求。结算失败保留模型答复，可用 Err 查询，后续请求一律阻断。
func WithRecorder(save func(State) error) Option {
	if save == nil {
		panic("budget: nil recorder")
	}
	return func(t *Task) { t.save = save }
}

// Err 返回第一次未确认的持久化错误。
func (t *Task) Err() error { t.mu.Lock(); defer t.mu.Unlock(); return t.err }

func (t *Task) record() {
	if t.save == nil || t.err != nil {
		return
	}
	// 持久化插件不能中断余下的流式结局通知或丢弃已收到的答复。
	defer func() {
		if v := recover(); v != nil {
			t.err = fmt.Errorf("%w: %w", ErrPersistence, panicerr.New(v))
		}
	}()
	if err := t.save(t.state); err != nil {
		t.err = fmt.Errorf("%w: %w", ErrPersistence, err)
		return
	}
	t.err = nil
}

// New 建立独立账本。负数或只设置成本限额但没有价格时 panic。
func New(l Limits, opts ...Option) *Task {
	t, err := Restore(State{ID: rand.Text(), Limits: l}, opts...)
	if err != nil {
		panic(err)
	}
	return t
}

// Restore 从可信的最新快照重建账本。原执行者必须已停止，未结算的请求视为用量未知。
// 不同副本不共享额度。调用方负责持久化和单写者交接。
func Restore(s State, opts ...Option) (*Task, error) {
	l := s.Limits
	if s.ID == "" || min(l.Calls, l.Tokens, l.Cost, l.InputPrice, l.OutputPrice) < 0 || l.Cost > 0 && l.InputPrice == 0 && l.OutputPrice == 0 {
		return nil, errors.New("budget: invalid identity or limits")
	}
	if min(s.Calls, s.Pending, s.Unknown, s.OverLimit, s.InputTokens, s.OutputTokens, s.Cost) < 0 || s.Unknown > s.Calls-s.Pending || s.Cost != price(l, s.InputTokens, s.OutputTokens) {
		return nil, errors.New("budget: inconsistent counters")
	}
	s.Unknown += s.Pending
	s.Pending = 0
	t := &Task{state: s}
	for _, opt := range opts {
		if opt != nil {
			opt(t)
		}
	}
	return t, nil
}

// Snapshot 返回当前快照。在任务暂停后保存，续跑时使用同一账本或最新快照。
func (t *Task) Snapshot() State { t.mu.Lock(); defer t.mu.Unlock(); return t.state }

type taskKey struct{}

func (taskKey) ExecutionState() {}

// WithTask 将预算绑定到执行树。Resume 时必须重新传入，DetachTask 隔离独立任务。
func WithTask(ctx context.Context, t *Task) context.Context {
	if t == nil || t.state.ID == "" {
		panic("budget: uninitialized task")
	}
	return context.WithValue(ctx, taskKey{}, t)
}

// FromContext 取得当前预算，未绑定时返回 nil。
func FromContext(ctx context.Context) *Task {
	if ctx == nil {
		return nil
	}
	t, _ := ctx.Value(taskKey{}).(*Task)
	return t
}

// ID 返回账本身份，用于绑定存档。未启用预算时返回空串。
func (t *Task) ID() string {
	if t == nil {
		return ""
	}
	return t.state.ID
}

func add(x, y int64) int64 {
	if y > math.MaxInt64-x {
		return math.MaxInt64
	}
	return x + y
}
func mul(x, y int64) int64 {
	if x != 0 && y > math.MaxInt64/x {
		return math.MaxInt64
	}
	return x * y
}
func price(l Limits, in, out int64) int64 { return add(mul(in, l.InputPrice), mul(out, l.OutputPrice)) }

func (s State) limit() string {
	l := s.Limits
	switch {
	case !l.Deadline.IsZero() && !time.Now().Before(l.Deadline):
		return "deadline"
	case l.Calls > 0 && s.Calls >= l.Calls:
		return "calls"
	case (l.Tokens > 0 || l.Cost > 0) && s.Unknown > 0:
		return "unknown usage"
	case l.Tokens > 0 && add(s.InputTokens, s.OutputTokens) >= l.Tokens:
		return "tokens"
	case l.Cost > 0 && s.Cost >= l.Cost:
		return "cost"
	}
	return ""
}

// Attempt 对应一次实际尝试。多条收尾路径只结算一次。
type Attempt struct {
	once sync.Once
	task *Task
	over bool
}

// Begin 在请求前占用一个名额。未启用预算时返回 nil，所有收尾方法都接受 nil。
func Begin(ctx context.Context) (*Attempt, error) {
	t := FromContext(ctx)
	if t == nil {
		return nil, nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.err != nil {
		return nil, t.err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s := &t.state
	reason := s.limit()
	if reason != "" {
		s.OverLimit = add(s.OverLimit, 1)
		if s.Limits.Enforce {
			return nil, fmt.Errorf("%w: %s", ErrExhausted, reason)
		}
	}
	if s.Calls == math.MaxInt64 {
		return nil, ErrExhausted
	}
	s.Calls++
	s.Pending++
	t.record()
	if t.err != nil {
		s.Pending--
		s.Calls--
		return nil, t.err
	}
	// 预占写入可能阻塞。尚未发请求时取消，先把释放后的快照写回。
	if err := ctx.Err(); err != nil {
		s.Calls--
		s.Pending--
		if reason != "" {
			s.OverLimit--
		}
		t.record()
		return nil, errors.Join(err, t.err)
	}
	return &Attempt{task: t, over: reason != ""}, nil
}

// CancelProbe 仅退回明确未发请求的能力探测。超时、失败、取消均不能据此退额。
func (a *Attempt) CancelProbe() { a.finish(0, 0, true) }

// Finish 结算最终累计用量。任一项为负时标为未知，失败请求同样占用次数。
func (a *Attempt) Finish(input, output int64) { a.finish(input, output, false) }
func (a *Attempt) finish(in, out int64, unused bool) {
	if a == nil {
		return
	}
	a.once.Do(func() {
		t := a.task
		t.mu.Lock()
		defer t.mu.Unlock()
		s := &t.state
		s.Pending--
		defer t.record()
		if unused {
			if a.over {
				s.OverLimit--
			}
			s.Calls--
			return
		}
		if in < 0 || out < 0 {
			s.Unknown++
			return
		}
		s.InputTokens = add(s.InputTokens, in)
		s.OutputTokens = add(s.OutputTokens, out)
		s.Cost = price(s.Limits, s.InputTokens, s.OutputTokens)
	})
}
