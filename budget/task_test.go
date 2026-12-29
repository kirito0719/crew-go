package budget_test

import (
	"context"
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"crew-go/budget"
)

func TestBudgetAtomicLastCall(t *testing.T) {
	ledger := budget.New(budget.Limits{Calls: 1, Enforce: true})
	ctx := budget.WithTask(t.Context(), ledger)
	start := make(chan struct{})
	var ready, done sync.WaitGroup
	for range 16 {
		ready.Add(1)
		done.Go(func() {
			ready.Done()
			<-start
			a, err := budget.Begin(ctx)
			if errors.Is(err, budget.ErrExhausted) {
				return
			}
			if err != nil {
				t.Error(err)
				return
			}
			a.Finish(2, 3)
			a.Finish(9, 9)
		})
	}
	ready.Wait()
	close(start)
	done.Wait()
	if s := ledger.Snapshot(); s.Calls != 1 || s.OverLimit != 15 || s.Pending != 0 || s.InputTokens != 2 || s.OutputTokens != 3 {
		t.Fatalf("重复放行 %+v", s)
	}
}

func TestBudgetLimits(t *testing.T) {
	for _, l := range []budget.Limits{{Tokens: 5}, {InputPrice: 2, OutputPrice: 3, Cost: 13}, {Deadline: time.Now().Add(-time.Second)}, {Cost: math.MaxInt64, InputPrice: math.MaxInt64}} {
		for _, enforce := range []bool{true, false} {
			l.Enforce = enforce
			b := budget.New(l)
			ctx := budget.WithTask(t.Context(), b)
			if l.Deadline.IsZero() {
				a, err := budget.Begin(ctx)
				if err != nil {
					t.Fatal(err)
				}
				a.Finish(2, 3)
			}
			a, err := budget.Begin(ctx)
			if errors.Is(err, budget.ErrExhausted) != enforce || b.Snapshot().OverLimit != 1 {
				t.Fatalf("准入 %v %+v", err, b.Snapshot())
			}
			a.CancelProbe()
		}
	}
}

func TestBudgetUnknownOnRecovery(t *testing.T) {
	b := budget.New(budget.Limits{Tokens: 20, Enforce: true})
	a, err := budget.Begin(budget.WithTask(t.Context(), b))
	if err != nil {
		t.Fatal(err)
	}
	s := b.Snapshot()
	a.Finish(-1, -1)
	restored, err := budget.Restore(s)
	if err != nil || restored.Snapshot() != b.Snapshot() {
		t.Fatalf("在途恢复 %v %+v", err, s)
	}
	if _, err := budget.Begin(budget.WithTask(t.Context(), restored)); !errors.Is(err, budget.ErrExhausted) {
		t.Fatalf("未知用量未阻止下一次请求 %v", err)
	}
	s.Pending = 2
	if _, err := budget.Restore(s); err == nil {
		t.Fatal("接受在途数大于总数")
	}
	var empty *budget.Task
	if empty.ID() != "" || budget.FromContext(context.Background()) != nil {
		t.Fatal("默认启用")
	}
}

func TestBudgetRecorderFailure(t *testing.T) {
	for _, failAt := range []int{1, 2} {
		failure := errors.New("storage unavailable")
		var saved budget.State
		count := 0
		b := budget.New(budget.Limits{Calls: 1, Enforce: true}, budget.WithRecorder(func(s budget.State) error {
			count++
			if count == failAt {
				return failure
			}
			saved = s
			return nil
		}))
		ctx := budget.WithTask(t.Context(), b)
		a, err := budget.Begin(ctx)
		if failAt == 1 {
			if a != nil || !errors.Is(err, budget.ErrPersistence) || b.Snapshot().Calls != 0 {
				t.Fatalf("预占失败 %v %+v", err, b.Snapshot())
			}
		} else {
			if err != nil || saved.Pending != 1 {
				t.Fatalf("未确认预占 %+v %v", saved, err)
			}
			a.Finish(1, 2)
			restored, err := budget.Restore(saved)
			if err != nil || restored.Snapshot().Unknown != 1 {
				t.Fatalf("恢复在途 %v %+v", err, saved)
			}
			if _, err = budget.Begin(budget.WithTask(t.Context(), restored)); !errors.Is(err, budget.ErrExhausted) {
				t.Fatalf("未确认请求退额 %v", err)
			}
		}
		if _, err := budget.Begin(ctx); !errors.Is(err, budget.ErrPersistence) || !errors.Is(b.Err(), failure) {
			t.Fatalf("继续使用失效账本 %v", err)
		}
	}
}

func TestBudgetCanceledDuringReservation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var saved budget.State
	b := budget.New(budget.Limits{Calls: 1, Enforce: true}, budget.WithRecorder(func(s budget.State) error { saved = s; cancel(); return nil }))
	if _, err := budget.Begin(budget.WithTask(ctx, b)); !errors.Is(err, context.Canceled) || saved.Calls != 0 || saved.Pending != 0 || saved.ID == "" {
		t.Fatalf("未发请求占额 %v %+v", err, saved)
	}
}

func TestBudgetRecorderPanic(t *testing.T) {
	b := budget.New(budget.Limits{}, budget.WithRecorder(func(s budget.State) error {
		if s.Pending == 0 {
			panic("storage panic")
		}
		return nil
	}))
	a, err := budget.Begin(budget.WithTask(t.Context(), b))
	if err != nil {
		t.Fatal(err)
	}
	a.Finish(1, 2)
	if !errors.Is(b.Err(), budget.ErrPersistence) || b.Snapshot().OutputTokens != 2 {
		t.Fatalf("丢失结算 %v %+v", b.Err(), b.Snapshot())
	}
}
