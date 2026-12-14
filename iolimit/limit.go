// Package iolimit 限制单个进程内对同一资源的并发 I/O。
// 每个数据库、网关或上游账号共享一个 Limiter。仅包住实际 I/O，
// 不在父编排、人工审批或等待子任务期间持有名额。
package iolimit

import (
	"container/list"
	"context"
	"errors"
	"sync"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
)

// Limits 配置一个资源的总上限和分组上限。Total 必须为正，两个分组上限为零时不限。
// Owner 来自 compose_v2.WithOwner，Run 取当前 agent_v2.RunSession 的 RunID。
// 没有身份的调用归入对应的空值组，任务按 Owner 与 RunID 联合区分。
type Limits struct {
	Total    int
	PerOwner int
	PerRun   int
}

type key struct{ owner, run string }
type waiter struct {
	key
	ready   chan struct{}
	granted bool
}

// Limiter 在一个锁内同时授予各维名额。按到达顺序让符合条件的请求进入，
// 某个分组满额时，其他组仍可使用空闲名额。用 [New] 创建。
type Limiter struct {
	limits Limits
	mu     sync.Mutex
	active int
	owners map[string]int
	runs   map[key]int
	queue  list.List
}

// New 创建可由多个工具、HTTP 客户端和并行分支共用的限制器。
func New(limits Limits) (*Limiter, error) {
	if limits.Total <= 0 || limits.PerOwner < 0 || limits.PerRun < 0 {
		return nil, errors.New("iolimit: total must be positive and group limits must be nonnegative")
	}
	return &Limiter{limits: limits, owners: make(map[string]int), runs: make(map[key]int)}, nil
}

// Acquire 等待名额，成功时调用方应立即 defer 返回的释放函数。
// 重复释放无害。已获准的 I/O 在实际结束前占用名额，取消 ctx 只会撤销还在等待的申请。
func (l *Limiter) Acquire(ctx context.Context) (release func(), err error) {
	if l == nil || l.limits.Total == 0 {
		return nil, errors.New("iolimit: uninitialized limiter")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	k := key{owner: compose_v2.GetOwner(ctx)}
	if session := agent_v2.GetSession(ctx); session != nil {
		k.run = session.RunID
	}
	l.mu.Lock()
	if l.available(k) {
		l.reserve(k)
		l.mu.Unlock()
	} else {
		w := &waiter{key: k, ready: make(chan struct{})}
		elem := l.queue.PushBack(w)
		l.mu.Unlock()
		select {
		case <-w.ready:
		case <-ctx.Done():
			l.mu.Lock()
			if !w.granted {
				l.queue.Remove(elem)
				l.mu.Unlock()
				return nil, ctx.Err()
			}
			l.mu.Unlock()
		}
	}
	// 出队和取消可以同时发生。已分配但还未交给调用方的名额由这里归还。
	if err := ctx.Err(); err != nil {
		l.release(k)
		return nil, err
	}
	return sync.OnceFunc(func() { l.release(k) }), nil
}

func (l *Limiter) available(k key) bool {
	return l.active < l.limits.Total && (l.limits.PerOwner == 0 || l.owners[k.owner] < l.limits.PerOwner) &&
		(l.limits.PerRun == 0 || l.runs[k] < l.limits.PerRun)
}

func (l *Limiter) reserve(k key) {
	l.active++
	l.owners[k.owner]++
	l.runs[k]++
}

func (l *Limiter) release(k key) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.active--
	if l.owners[k.owner]--; l.owners[k.owner] == 0 {
		delete(l.owners, k.owner)
	}
	if l.runs[k]--; l.runs[k] == 0 {
		delete(l.runs, k)
	}
	// 跳过已满额的组。没有排队者能在持锁期间被新请求抢先。
	for e := l.queue.Front(); e != nil && l.active < l.limits.Total; {
		next := e.Next()
		w := e.Value.(*waiter)
		if l.available(w.key) {
			l.queue.Remove(e)
			l.reserve(w.key)
			w.granted = true
			close(w.ready)
		}
		e = next
	}
}
