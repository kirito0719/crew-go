package agent_v2

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"crew-go/schema"
	"crew-go/store"
)

type historyRecoveryFault struct {
	HistoryTailAppender
	fail atomic.Bool
}

func (f *historyRecoveryFault) HistoryAppendOwner() HistoryStore { return f }

func (f *historyRecoveryFault) AppendAfter(ctx context.Context, key HistoryKey, after HistoryCursor, msgs []*schema.Message, boundary int) (HistoryCursor, bool, error) {
	if f.fail.Load() {
		return "", false, io.ErrUnexpectedEOF
	}
	return f.HistoryTailAppender.AppendAfter(ctx, key, after, msgs, boundary)
}

func TestHistoryRecoveryOrdersPendingBatchesAcrossClients(t *testing.T) {
	ctx := t.Context()
	key := HistoryKey{Owner: "tenant", ConvID: "clock"}
	base := &historyRecoveryFault{HistoryTailAppender: NewInMemoryHistoryStore()}
	journal := store.NewInMemoryStore()
	base.fail.Store(true)
	want := []string{"question", "first reply", "follow-up"}
	for i, body := range want {
		// 让每个后发客户端的本地时钟都更早，且接手时只能从待写库知道已有前驱。
		writer := NewRecoverableHistoryStore(base, journal, "history")
		writer.clock.Store(time.Now().Add(time.Duration(len(want)-i) * time.Hour).UnixNano())
		err := writer.Append(ctx, key, []*schema.Message{schema.UserMessage(body)})
		if !errors.Is(err, ErrHistoryWritePending) {
			t.Fatalf("batch %d: %v", i, err)
		}
	}
	base.fail.Store(false)
	cold := NewRecoverableHistoryStore(base, journal, "history")
	if err := cold.Append(ctx, key, []*schema.Message{schema.AssistantMessage("answer")}); err != nil {
		t.Fatal(err)
	}
	// 不用包装器读，核对最后一次 Append 返回前确实已经依序补齐了所有前驱。
	want = append(want, "answer")
	page, err := base.Load(ctx, key, HistoryQuery{})
	if err != nil || len(page.Messages) != len(want) {
		t.Fatalf("delivered %d messages, want %d, err=%v", len(page.Messages), len(want), err)
	}
	for i, m := range page.Messages {
		if m.Content != want[i] {
			t.Fatalf("message %d: got %q, want %q", i, m.Content, want[i])
		}
	}
}

func TestHistoryRecoveryWrapOnce(t *testing.T) {
	ctx := t.Context()
	key := HistoryKey{Owner: "tenant", ConvID: "wrap"}
	base, journal := NewInMemoryHistoryStore(), store.NewInMemoryStore()
	inner := NewRecoverableHistoryStore(base, journal, "history")
	outer := NewRecoverableHistoryStore(inner, journal, "history")
	if err := outer.Append(ctx, key, []*schema.Message{schema.UserMessage("only once")}); err != nil {
		t.Fatal(err)
	}
	page, err := outer.Load(ctx, key, HistoryQuery{})
	if err != nil || len(page.Messages) != 1 || page.Messages[0].Content != "only once" || outer != inner {
		t.Fatalf("wrapped store: rows=%d same=%t err=%v", len(page.Messages), outer == inner, err)
	}
	for _, tc := range []struct {
		name      string
		journal   store.Store
		partition string
	}{
		{"journal", store.NewInMemoryStore(), "history"},
		{"partition", journal, "other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("accepted conflicting recovery configuration")
				}
			}()
			NewRecoverableHistoryStore(inner, tc.journal, tc.partition)
		})
	}
}

type historyRecoveryOffline struct {
	HistoryTailAppender
	panicOnRead bool
}

func (s *historyRecoveryOffline) HistoryAppendOwner() HistoryStore { return s }

func (s *historyRecoveryOffline) Load(context.Context, HistoryKey, HistoryQuery) (HistoryPage, error) {
	if s.panicOnRead {
		panic("history offline")
	}
	return HistoryPage{}, io.ErrClosedPipe
}

func TestHistoryRecoveryQueuesWhenTailUnavailable(t *testing.T) {
	for _, mode := range []string{"read_error", "panic"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			key := HistoryKey{Owner: "tenant", ConvID: "offline"}
			base, journal := NewInMemoryHistoryStore(), store.NewInMemoryStore()
			origin := NewRecoverableHistoryStore(&historyRecoveryOffline{HistoryTailAppender: base, panicOnRead: mode == "panic"}, journal, "history")
			err := origin.Append(ctx, key, []*schema.Message{schema.UserMessage("offline")})
			if !errors.Is(err, ErrHistoryWritePending) || mode == "read_error" && !errors.Is(err, io.ErrClosedPipe) {
				t.Fatalf("expected staged history with read error, got %v", err)
			}
			before, err := base.Load(ctx, key, HistoryQuery{})
			if err != nil || len(before.Messages) != 0 {
				t.Fatalf("unexpected write without tail: %+v err=%v", before, err)
			}
			cold := NewRecoverableHistoryStore(base, journal, "history")
			all, err := LoadCommittedHistory(ctx, cold, key)
			if err != nil || len(all) != 1 || all[0].Content != "offline" {
				t.Fatalf("cold recovery: %+v err=%v", all, err)
			}
		})
	}
}

type historyRecoveryReads struct {
	HistoryTailAppender
	reads int
}

func (s *historyRecoveryReads) HistoryAppendOwner() HistoryStore { return s }

func (s *historyRecoveryReads) Load(ctx context.Context, key HistoryKey, q HistoryQuery) (HistoryPage, error) {
	s.reads++
	return s.HistoryTailAppender.Load(ctx, key, q)
}

func TestHistoryRecoveryReceiptSearchDoesNotRescanOldDuplicates(t *testing.T) {
	const n = 64
	ctx := t.Context()
	key := HistoryKey{Owner: "tenant", ConvID: "receipt"}
	base := &historyRecoveryReads{HistoryTailAppender: NewInMemoryHistoryStore()}
	journal := store.NewInMemoryStore()
	for i := range n {
		// 每次都用新客户端，不能靠进程内的上次写入缓存避免全表回查。
		writer := NewRecoverableHistoryStore(base, journal, "history")
		msg := schema.UserMessage(fmt.Sprintf("row-%d", i))
		msg.ID = "reused"
		if err := writer.Append(ctx, key, []*schema.Message{msg}); err != nil {
			t.Fatal(err)
		}
	}
	if base.reads > 3*n {
		t.Fatalf("%d history reads for %d sequential appends", base.reads, n)
	}
	all, err := LoadCommittedHistory(ctx, NewRecoverableHistoryStore(base, journal, "history"), key)
	if err != nil || len(all) != n {
		t.Fatalf("rows=%d, err=%v", len(all), err)
	}
	for i, msg := range all {
		if msg.Content != fmt.Sprintf("row-%d", i) || msg.ID != "reused" || msg.Annotations[historyWriteReceipt] != nil {
			t.Fatalf("row %d: %+v", i, msg)
		}
	}
}

func TestHistoryRecoveryKeepsMessagesWhenCompactionTailChanged(t *testing.T) {
	ctx := t.Context()
	key := HistoryKey{Owner: "tenant", ConvID: "compaction"}
	base := NewInMemoryHistoryStore()
	fault := &historyRecoveryFault{HistoryTailAppender: base}
	journal := store.NewInMemoryStore()
	recoverable := NewRecoverableHistoryStore(fault, journal, "history")
	seed, ok, err := base.AppendAfter(ctx, key, "", []*schema.Message{schema.UserMessage("original")}, -1)
	if err != nil || !ok {
		t.Fatalf("seed: %q %v %v", seed, ok, err)
	}
	fault.fail.Store(true)
	coverage := &historyCoverage{store: recoverable, tail: seed, valid: true}
	batch := historyWrite{
		msgs:     []*schema.Message{schema.SystemMessage("stale summary"), schema.AssistantMessage("original reply")},
		coverage: coverage, boundary: 0,
	}
	if err = batch.append(ctx, recoverable, key); !errors.Is(err, ErrHistoryWritePending) {
		t.Fatalf("expected staged batch, got %v", err)
	}
	if err = base.Append(ctx, key, []*schema.Message{schema.UserMessage("concurrent input")}); err != nil {
		t.Fatal(err)
	}
	fault.fail.Store(false)
	page, err := recoverable.Load(ctx, key, HistoryQuery{})
	if err != nil || len(page.Messages) != 3 || len(page.VerifiedBoundaries) != 0 ||
		page.Messages[1].Content != "concurrent input" || page.Messages[2].Content != "original reply" {
		t.Fatalf("stale boundary affected committed messages: %+v err=%v", page, err)
	}
}

type historyProofDeclined struct{ *InMemoryHistoryStore }

func (s *historyProofDeclined) HistoryAppendOwner() HistoryStore           { return s }
func (s *historyProofDeclined) HistoryUnverifiedAppendOwner() HistoryStore { return s }

func (s *historyProofDeclined) AppendAfter(context.Context, HistoryKey, HistoryCursor, []*schema.Message, int) (HistoryCursor, bool, error) {
	return "", false, nil
}

func (s *historyProofDeclined) AppendUnverifiedAfter(ctx context.Context, key HistoryKey, tail HistoryCursor, msgs []*schema.Message) (HistoryCursor, bool, error) {
	return s.InMemoryHistoryStore.AppendAfter(ctx, key, tail, msgs, -1)
}

func TestHistoryRecoveryKeepsMessagesWhenBackendDeclinesProof(t *testing.T) {
	ctx := t.Context()
	key := HistoryKey{Owner: "tenant", ConvID: "proof-declined"}
	base := &historyProofDeclined{NewInMemoryHistoryStore()}
	hs := NewRecoverableHistoryStore(base, store.NewInMemoryStore(), "history")
	coverage := &historyCoverage{store: hs, valid: true}
	batch := historyWrite{
		msgs:     []*schema.Message{schema.SystemMessage("candidate summary"), schema.AssistantMessage("concrete reply")},
		coverage: coverage, boundary: 0,
	}
	if err := batch.append(ctx, hs, key); err != nil {
		t.Fatal(err)
	}
	page, err := hs.Load(ctx, key, HistoryQuery{})
	if err != nil || coverage.valid || len(page.Messages) != 1 || page.Messages[0].Content != "concrete reply" ||
		len(page.VerifiedBoundaries) != 0 {
		t.Fatalf("declined proof changed the ordinary append: %+v err=%v", page, err)
	}
}

type stagedHistoryJournal struct {
	store.Store
	staged  chan struct{}
	release chan struct{}
}

func (s *stagedHistoryJournal) Put(ctx context.Context, ns store.Namespace, key string, value any, opts ...store.PutOption) error {
	if err := s.Store.Put(ctx, ns, key, value, opts...); err != nil {
		return err
	}
	close(s.staged)
	select {
	case <-s.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestHistoryRecoveryConcurrentOwnersAfterColdDelivery(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	key := HistoryKey{Owner: "tenant", ConvID: "handover"}
	base, journal := NewInMemoryHistoryStore(), store.NewInMemoryStore()
	message := func(body string) *schema.Message {
		m := schema.UserMessage(body)
		m.ID = "same"
		return m
	}
	if err := base.Append(ctx, key, []*schema.Message{message("prefix")}); err != nil {
		cancel()
		t.Fatal(err)
	}
	// 先后入队的两个原写入方都停在 Put 返回之前。由第三个客户端冷恢复，并追加同 ID 的新内容。
	result := make(chan error, 2)
	var writers sync.WaitGroup
	defer func() {
		cancel()
		writers.Wait()
	}()
	release := make(chan struct{})
	for i, body := range []string{"first", "second"} {
		j := &stagedHistoryJournal{Store: journal, staged: make(chan struct{}), release: release}
		hs := NewRecoverableHistoryStore(base, j, "history")
		if i == 0 {
			hs.clock.Store(time.Now().Add(time.Hour).UnixNano())
		}
		writers.Go(func() {
			result <- hs.Append(ctx, key, []*schema.Message{message(body)})
		})
		select {
		case <-j.staged:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	cold := NewRecoverableHistoryStore(base, journal, "history")
	if err := cold.Append(ctx, key, []*schema.Message{message("third")}); err != nil {
		t.Fatal(err)
	}
	close(release)
	for range 2 {
		if err := <-result; err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"prefix", "first", "second", "third"}
	page, err := base.Load(ctx, key, HistoryQuery{})
	if err != nil || len(page.Messages) != len(want) {
		t.Fatalf("rows=%d err=%v", len(page.Messages), err)
	}
	for i, m := range page.Messages {
		if m.Content != want[i] || m.ID != "same" {
			t.Fatalf("row %d: %+v", i, m)
		}
	}
	if left, err := journal.Search(ctx, cold.namespace(key)); err != nil || len(left) != 0 {
		t.Fatalf("pending=%d err=%v", len(left), err)
	}
}

func TestHistoryRecoveryReturnsBatchCursorAfterPeerAppends(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	key := HistoryKey{Owner: "tenant", ConvID: "cursor"}
	base, journal := NewInMemoryHistoryStore(), store.NewInMemoryStore()
	barrier := &stagedHistoryJournal{Store: journal, staged: make(chan struct{}), release: make(chan struct{})}
	first := NewRecoverableHistoryStore(base, barrier, "history")
	peer := NewRecoverableHistoryStore(base, journal, "history")
	type outcome struct {
		cursor HistoryCursor
		ok     bool
		err    error
	}
	result := make(chan outcome, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		cursor, ok, err := first.AppendAfter(ctx, key, "", []*schema.Message{schema.UserMessage("first"), nil}, -1)
		result <- outcome{cursor: cursor, ok: ok, err: err}
	}()
	defer func() {
		cancel()
		<-done
	}()
	select {
	case <-barrier.staged:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := peer.Recover(ctx, key); err != nil {
		t.Fatal(err)
	}
	page, err := base.Load(ctx, key, HistoryQuery{Limit: 1})
	if err != nil || page.Start == "" {
		t.Fatalf("missing committed tail: %+v err=%v", page, err)
	}
	if err := peer.Append(ctx, key, []*schema.Message{schema.UserMessage("next")}); err != nil {
		t.Fatal(err)
	}
	close(barrier.release)
	got := <-result
	if got.err != nil || !got.ok || got.cursor != page.Start {
		t.Fatalf("expected the original batch cursor %q, got %+v", page.Start, got)
	}
	all, err := base.Load(ctx, key, HistoryQuery{})
	if err != nil || len(all.Messages) != 3 || all.Messages[1] != nil ||
		all.Messages[0].Content != "first" || all.Messages[2].Content != "next" {
		t.Fatalf("peer recovery duplicated or reordered history: %+v err=%v", all, err)
	}
}

func TestHistoryRecoveryRetainsBatchEndingInPreviousCommitMarker(t *testing.T) {
	ctx := t.Context()
	key := HistoryKey{Owner: "tenant", ConvID: "audit-copy"}
	attempt := historyAttemptPrefix("task") + "attempt"
	marker := schema.SystemMessage("")
	marker.ID = historyCommitID(attempt)
	marker.Annotations = map[string]any{historyCommitAnnotation: attempt, HistoryTaskAnnotation: "task"}
	hs := NewRecoverableHistoryStore(NewInMemoryHistoryStore(), store.NewInMemoryStore(), "history")

	if err := hs.Append(ctx, key, []*schema.Message{marker}); err != nil {
		t.Fatal(err)
	}
	first, err := hs.Load(ctx, key, HistoryQuery{})
	if err != nil || len(first.Messages) != 1 {
		t.Fatalf("seed: %+v, %v", first, err)
	}
	marker = first.Messages[0]
	messages := []*schema.Message{schema.UserMessage("审计原文"), marker}
	if _, accepted, err := hs.AppendAfter(ctx, key, "", messages, -1); err != nil || accepted {
		t.Fatalf("过期游标应当拒绝整批追加，accepted=%v err=%v", accepted, err)
	}
	tail, accepted, err := hs.AppendAfter(ctx, key, first.Start, messages, -1)
	if err != nil || !accepted || tail == first.Start {
		t.Fatalf("正确游标应当追加整批并推进，tail=%q accepted=%v err=%v", tail, accepted, err)
	}
	if err := hs.Append(ctx, key, []*schema.Message{marker}); err != nil {
		t.Fatal(err)
	}
	all, err := hs.Load(ctx, key, HistoryQuery{})
	if err != nil || len(all.Messages) != 4 || all.Messages[1].Content != "审计原文" || all.Messages[2].ID != marker.ID || all.Messages[3].ID != marker.ID {
		t.Fatalf("普通写入必须保留所有重复记录，结果 %+v, %v", all, err)
	}
}

func TestHistoryRecoveryCoalescesStagedCommitMarkersByAttempt(t *testing.T) {
	ctx := t.Context()
	key := HistoryKey{Owner: "tenant", ConvID: "commit"}
	base := NewInMemoryHistoryStore()
	fault := &historyRecoveryFault{HistoryTailAppender: base}
	journal := store.NewInMemoryStore()
	hs := NewRecoverableHistoryStore(fault, journal, "history")
	task := "task"
	attempt := historyAttemptPrefix(task) + "attempt"
	marker := schema.SystemMessage("")
	marker.ID = historyCommitID(attempt)
	marker.Annotations = map[string]any{historyCommitAnnotation: attempt, HistoryTaskAnnotation: task}
	other := *marker
	other.Role = schema.RoleUser
	if err := base.Append(ctx, key, []*schema.Message{&other}); err != nil {
		t.Fatal(err)
	}
	fault.fail.Store(true)
	for range 2 {
		err := appendHistoryCommit(ctx, historyCommitTarget{key: key, store: hs}, marker, task)
		if !errors.Is(err, ErrHistoryWritePending) {
			t.Fatalf("用户行不能证明尝试已提交，应当保留待写证明，得到 %v", err)
		}
	}
	items, err := journal.Search(ctx, hs.namespace(key))
	if err != nil || len(items) != 2 {
		t.Fatalf("应有两个独立待写批次，实际 %d，错误 %v", len(items), err)
	}
	cold := NewRecoverableHistoryStore(base, journal, "history")
	all, err := cold.Load(ctx, key, HistoryQuery{})
	if err != nil || len(all.Messages) != 2 || all.Messages[0].Role != schema.RoleUser || !sameHistoryCommitRecord(all.Messages[1], marker) {
		t.Fatalf("冷恢复应为同一尝试只写一条系统证明，实际 %+v，错误 %v", all, err)
	}
}

func TestHistoryRecoveryLegacyOrdinaryRowWithCommitAnnotations(t *testing.T) {
	const task = "task"
	for _, tc := range []struct {
		name, attempt, id string
	}{
		{"wrong_id", historyAttemptPrefix(task) + "attempt", "imported"},
		{"wrong_task", historyAttemptPrefix("other") + "attempt", historyCommitID(historyAttemptPrefix("other") + "attempt")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			key := HistoryKey{Owner: "tenant", ConvID: "legacy"}
			base, journal := NewInMemoryHistoryStore(), store.NewInMemoryStore()
			hs := NewRecoverableHistoryStore(base, journal, "history")
			msg := schema.SystemMessage("普通审计记录")
			msg.ID = tc.id
			msg.Annotations = map[string]any{historyCommitAnnotation: tc.attempt, HistoryTaskAnnotation: task}
			if err := base.Append(ctx, key, []*schema.Message{msg}); err != nil {
				t.Fatal(err)
			}
			const receipt = "legacy-receipt"
			msg.Annotations[historyWriteReceipt] = receipt
			wire, err := json.Marshal(map[string]any{"messages": []*schema.Message{msg}, "boundary": -1})
			if err != nil {
				t.Fatal(err)
			}
			if err := journal.Put(ctx, hs.namespace(key), receipt, string(wire)); err != nil {
				t.Fatal(err)
			}
			all, err := hs.Load(ctx, key, HistoryQuery{})
			if err != nil || len(all.Messages) != 2 || all.Messages[1].Content != msg.Content {
				t.Fatalf("旧待写批次不能用普通记录充当提交证明，得到 %+v，错误 %v", all, err)
			}
		})
	}
}

func TestHistoryRecovery_WrappedPassThrough(t *testing.T) {
	key := HistoryKey{Owner: "t", ConvID: "c"}
	base, journal := NewInMemoryHistoryStore(), store.NewInMemoryStore()
	inner := NewRecoverableHistoryStore(base, journal, "history")
	middle := &historyRecoveryReads{HistoryTailAppender: inner}
	outer := NewRecoverableHistoryStore(middle, journal, "history")
	if err := outer.Append(t.Context(), key, []*schema.Message{schema.UserMessage("only once")}); err != nil {
		t.Fatal(err)
	}
	rows, err := base.Load(t.Context(), key, HistoryQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if err := outer.Recover(t.Context(), key); err != nil {
		t.Fatal(err)
	}
	public, err := outer.Load(t.Context(), key, HistoryQuery{})
	if err != nil || len(public.Messages) != 1 || public.Messages[0].Annotations[historyWriteReceipt] != nil {
		t.Fatalf("leaked or duplicated receipt: %v %v", public.Messages, err)
	}
	if len(rows.Messages) != 1 {
		t.Errorf("found %d physical rows for one append", len(rows.Messages))
	}
}

type concurrentCommitReads struct {
	HistoryTailAppender
	both  sync.WaitGroup
	count atomic.Int32
}

func (b *concurrentCommitReads) HistoryAppendOwner() HistoryStore { return b }

func (b *concurrentCommitReads) Load(ctx context.Context, key HistoryKey, q HistoryQuery) (HistoryPage, error) {
	page, err := b.HistoryTailAppender.Load(ctx, key, q)
	if q.Task != "" && q.MessageID != "" && b.count.Add(1) <= 2 {
		b.both.Done()
		b.both.Wait()
	}
	return page, err
}

func TestHistoryRecovery_Commit(t *testing.T) {
	for _, recoverable := range []bool{false, true} {
		key := HistoryKey{Owner: "t", ConvID: "c"}
		base, journal := NewInMemoryHistoryStore(), store.NewInMemoryStore()
		barrier := &concurrentCommitReads{HistoryTailAppender: base}
		barrier.both.Add(2)
		attempt := historyAttemptPrefix("T") + "a"
		marker := schema.SystemMessage("")
		marker.ID = historyCommitID(attempt)
		marker.Annotations = map[string]any{historyCommitAnnotation: attempt, HistoryTaskAnnotation: "T"}
		errs := make(chan error, 2)
		for range 2 {
			var hs HistoryStore = barrier
			if recoverable {
				hs = NewRecoverableHistoryStore(hs, journal, "history")
			}
			go func() {
				errs <- appendHistoryCommit(t.Context(), historyCommitTarget{key: key, store: hs}, marker, "T")
			}()
		}
		for range 2 {
			if err := <-errs; err != nil {
				t.Fatal(err)
			}
		}
		page, err := base.Load(t.Context(), key, HistoryQuery{})
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Messages) != 1 {
			t.Errorf("recoverable=%t: %d commit markers", recoverable, len(page.Messages))
		}
	}
}

func TestHistoryRecovery_WrappedCAS(t *testing.T) {
	key := HistoryKey{Owner: "t", ConvID: "c"}
	base, journal := NewInMemoryHistoryStore(), store.NewInMemoryStore()
	inner := NewRecoverableHistoryStore(base, journal, "history")
	middle := &historyRecoveryReads{HistoryTailAppender: inner}
	outer := NewRecoverableHistoryStore(middle, journal, "history")
	at, ok, err := outer.AppendAfter(t.Context(), key, "", []*schema.Message{schema.UserMessage("only once")}, 0)
	rows, loadErr := base.Load(t.Context(), key, HistoryQuery{})
	if loadErr != nil {
		t.Fatal(loadErr)
	}
	if err != nil || !ok || at == "" || len(rows.Messages) != 1 || rows.VerifiedBoundaries[0] != at {
		t.Errorf("returned %q ok=%t err=%v, actual rows=%d proof=%v", at, ok, err, len(rows.Messages), rows.VerifiedBoundaries)
	}
}

type historyAuxiliaryReader struct {
	HistoryTailAppender
	aux   HistoryStore
	other HistoryKey
}

func (h *historyAuxiliaryReader) HistoryAppendOwner() HistoryStore { return h }

func (h *historyAuxiliaryReader) Load(ctx context.Context, key HistoryKey, q HistoryQuery) (HistoryPage, error) {
	page, err := h.aux.Load(ctx, h.other, HistoryQuery{})
	if err != nil {
		return HistoryPage{}, err
	}
	if len(page.Messages) != 1 || page.Messages[0].Content != "auxiliary" {
		panic("missed auxiliary")
	}
	return h.HistoryTailAppender.Load(ctx, key, q)
}

func TestHistoryRecovery_AuxiliaryQuery(t *testing.T) {
	key := HistoryKey{"tenant", "conv"}
	for _, other := range []HistoryKey{{"tenant", "other"}, key} {
		j := store.NewInMemoryStore()
		aux := NewRecoverableHistoryStore(NewInMemoryHistoryStore(), j, "auxiliary")
		if err := aux.Append(t.Context(), other, []*schema.Message{schema.UserMessage("auxiliary")}); err != nil {
			t.Fatal(err)
		}
		main := NewInMemoryHistoryStore()
		hs := NewRecoverableHistoryStore(&historyAuxiliaryReader{main, aux, other}, j, "main")
		if _, err := hs.Load(t.Context(), key, HistoryQuery{}); err != nil {
			t.Errorf("different history partitions; key=%v auxkey=%v err=%v", key, other, err)
		}
	}
}
