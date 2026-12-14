package agent_v2

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"crew-go/internal/panicerr"
	"crew-go/schema"
	"crew-go/store"
)

const (
	historyWriteReceipt  = "crew_history_write_receipt"
	historyWriteFallback = "crew_history_write_fallback"
)

// ErrHistoryWritePending 表示批次已入待写库。调用方可以恢复对应会话。
var ErrHistoryWritePending = errors.New("history write pending")

// RecoverableHistoryStore 将历史批次保存到待写 Store，再按会话尾游标原子追加。
// 下次读写同一会话时补写。已追加但确认丢失时，使用批次回执识别原记录。
type RecoverableHistoryStore struct {
	history   HistoryTailAppender
	journal   store.Store
	partition string
	clock     atomic.Int64
}

// NewRecoverableHistoryStore 为支持条件追加的历史库启用可恢复写入。
// journal 应跨进程保留数据，且 Search 能看到先前已入队的批次。无法读取前驱时，入队前返回错误。
// partition 标识逻辑历史库，同库客户端须使用同值，不同库须使用不同值。
// 重复包装时，待写库实例可比较且相同、分区相同才会复用原包装器，其他配置会 panic。
func NewRecoverableHistoryStore(history HistoryStore, journal store.Store, partition string) *RecoverableHistoryStore {
	target := HistoryTailAppenderFor(history)
	if target == nil || isFrameworkNil(journal) || partition == "" {
		panic("recoverable history requires an atomic history store, a journal, and a partition")
	}
	partition = identityHash(partition)
	if inner, ok := target.(*RecoverableHistoryStore); ok {
		if inner.matches(journal, partition) {
			return inner
		}
		// 每层 Load 都要剥离私有回执。叠加包装会让外层再也认不出已入库的同一批。
		panic("recoverable history cannot wrap another recovery configuration")
	}
	return &RecoverableHistoryStore{history: target, journal: journal, partition: partition}
}

// 透明装饰器可能隐藏同一配置的内层恢复库。仅为实际底库调用标记交付者，
// 同一会话的内层必须原样传递回执，不能再次入队、恢复或清除私有标注。
type historyDeliveryKey struct{}
type historyDelivery struct {
	owner   *RecoverableHistoryStore
	key     HistoryKey
	plain   bool
	receipt string
	read    bool
}

var errRecoveryConflict = errors.New("history recovery configuration conflict")

func (h *RecoverableHistoryStore) matches(journal store.Store, partition string) bool {
	return h.partition == partition && reflect.ValueOf(journal).Comparable() && h.journal == journal
}

func (h *RecoverableHistoryStore) loadRaw(ctx context.Context, key HistoryKey, q HistoryQuery) (HistoryPage, error) {
	q.delivery = &historyDelivery{owner: h, key: key, read: true}
	return h.history.Load(context.WithValue(ctx, historyDeliveryKey{}, q.delivery), key, q)
}

func deliveryReceipt(msgs []*schema.Message) string {
	if i := lastHistoryRecord(msgs); i >= 0 {
		id, _ := msgs[i].Annotations[historyWriteReceipt].(string)
		return id
	}
	return ""
}

func (h *RecoverableHistoryStore) deliveryContext(ctx context.Context, key HistoryKey, msgs []*schema.Message, plain bool) context.Context {
	d := &historyDelivery{owner: h, key: key, plain: plain, receipt: deliveryReceipt(msgs)}
	return context.WithValue(ctx, historyDeliveryKey{}, d)
}

func (h *RecoverableHistoryStore) writeDelivery(ctx context.Context, key HistoryKey, msgs []*schema.Message) (*historyDelivery, error) {
	d, _ := ctx.Value(historyDeliveryKey{}).(*historyDelivery)
	if d == nil || d.read || d.key != key || d.receipt != deliveryReceipt(msgs) {
		return nil, nil
	}
	if !h.matches(d.owner.journal, d.owner.partition) {
		return nil, errRecoveryConflict
	}
	return d, nil
}

type pendingHistoryWrite struct {
	Messages []*schema.Message `json:"messages"`
	After    *HistoryCursor    `json:"after,omitempty"`
	Boundary int               `json:"boundary"`
	Fallback bool              `json:"fallback,omitempty"`
	// 普通追加只能由本批回执确认。旧待写记录缺少此字段，仅单条无条件提交标记可按尝试身份补认。
	ReceiptOnly bool `json:"receipt_only,omitempty"`
	// 回执只能出现在待写批次发布之后。这个已观察到的历史前缀与条件追加要求的 After 互不替代。
	ReceiptAfter HistoryCursor `json:"receipt_after,omitempty"`
	// 仅首次写入方可复用发布前读到的尾游标发起一次条件追加，恢复方必须重新核对回执。
	tryObservedTail bool
}

type historyUnverifiedAppender interface {
	HistoryUnverifiedAppendOwner() HistoryStore
	AppendUnverifiedAfter(context.Context, HistoryKey, HistoryCursor, []*schema.Message) (HistoryCursor, bool, error)
}

func (h *RecoverableHistoryStore) namespace(key HistoryKey) store.Namespace {
	return store.NS("crew-history-writes", h.partition, identityHash(identityString(key.Owner, key.ConvID)))
}

// Append 持久化待写批次后追加历史。失败批次可由后续读写或 Recover 补写。
func (h *RecoverableHistoryStore) Append(ctx context.Context, key HistoryKey, msgs []*schema.Message) error {
	if raw, err := h.writeDelivery(ctx, key, msgs); err != nil {
		return err
	} else if raw != nil {
		return h.history.Append(ctx, key, msgs)
	}
	_, _, err := h.write(ctx, key, pendingHistoryWrite{Messages: msgs, Boundary: -1, ReceiptOnly: true})
	return err
}

// HistoryAppendOwner 返回接管条件追加的包装器。
func (h *RecoverableHistoryStore) HistoryAppendOwner() HistoryStore { return h }

// AppendAfter 按给定尾游标追加，继续保留压缩边界的条件追加语义。
func (h *RecoverableHistoryStore) AppendAfter(ctx context.Context, key HistoryKey, after HistoryCursor, msgs []*schema.Message, boundary int) (HistoryCursor, bool, error) {
	if raw, err := h.writeDelivery(ctx, key, msgs); err != nil {
		return "", false, err
	} else if raw != nil {
		return appendHistoryAt(ctx, h.history, key, after, msgs, boundary, raw.plain)
	}
	return h.write(ctx, key, pendingHistoryWrite{Messages: msgs, After: &after, Boundary: boundary, ReceiptOnly: true})
}

// Load 先处理待写批次，再按查询读取历史库。
func (h *RecoverableHistoryStore) Load(ctx context.Context, key HistoryKey, q HistoryQuery) (HistoryPage, error) {
	if d := q.delivery; d != nil && d.key == key && ctx.Value(historyDeliveryKey{}) == d {
		if !h.matches(d.owner.journal, d.owner.partition) {
			return HistoryPage{}, errRecoveryConflict
		}
		return h.history.Load(ctx, key, q)
	}
	if err := h.Recover(ctx, key); err != nil {
		return HistoryPage{}, err
	}
	page, err := h.loadRaw(ctx, key, q)
	if err != nil {
		return HistoryPage{}, err
	}
	msgs := slices.Clone(page.Messages)
	for i, m := range msgs {
		if m == nil || m.Annotations[historyWriteReceipt] == nil {
			continue
		}
		copy := *m
		copy.Annotations = maps.Clone(m.Annotations)
		delete(copy.Annotations, historyWriteReceipt)
		delete(copy.Annotations, historyWriteFallback)
		if len(copy.Annotations) == 0 {
			copy.Annotations = nil
		}
		msgs[i] = &copy
	}
	page.Messages = msgs
	return page, nil
}

// Recover 补写指定会话中已经持久化的批次。多个调用者可同时重试同一批次。
func (h *RecoverableHistoryStore) Recover(ctx context.Context, key HistoryKey) error {
	ns := h.namespace(key)
	items, err := h.pending(ctx, ns)
	if err != nil {
		return err
	}
	return h.deliverPending(ctx, ns, key, items)
}

func (h *RecoverableHistoryStore) deliverPending(ctx context.Context, ns store.Namespace, key HistoryKey, items []*store.SearchItem) error {
	for _, item := range items {
		batch, err := decodePendingHistory(item)
		if err != nil {
			return err
		}
		if _, _, err := h.deliver(ctx, ns, key, item.Key, batch); err != nil {
			return err
		}
	}
	return nil
}

func (h *RecoverableHistoryStore) pending(ctx context.Context, ns store.Namespace) ([]*store.SearchItem, error) {
	for limit := 100; ; limit *= 2 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		page, err := h.journal.Search(ctx, ns, store.WithLimit(limit))
		if err != nil {
			return nil, fmt.Errorf("list pending history: %w", err)
		}
		if len(page) < limit {
			page = slices.DeleteFunc(slices.Clone(page), func(item *store.SearchItem) bool {
				return item == nil || !slices.Equal(item.Namespace, ns)
			})
			slices.SortFunc(page, func(a, b *store.SearchItem) int {
				// 旧的非序号回执排在新批次之前。同序号只可能来自并发发布，用完整键打破平局。
				return cmp.Or(cmp.Compare(historyWriteOrder(a.Key), historyWriteOrder(b.Key)), strings.Compare(a.Key, b.Key))
			})
			return page, nil
		}
		if limit > math.MaxInt/2 {
			return nil, errors.New("pending history exceeds search capacity")
		}
	}
}

func decodePendingHistory(item *store.SearchItem) (pendingHistoryWrite, error) {
	var batch pendingHistoryWrite
	wire, ok := item.Value.(string)
	if !ok {
		return batch, errors.New("pending history has an invalid payload")
	}
	decoder := json.NewDecoder(strings.NewReader(wire))
	decoder.UseNumber()
	if err := decoder.Decode(&batch); err != nil {
		return batch, fmt.Errorf("decode pending history: %w", err)
	}
	if batch.Boundary < -1 || batch.Boundary >= len(batch.Messages) || !slices.ContainsFunc(batch.Messages, func(m *schema.Message) bool {
		return m != nil && m.Annotations[historyWriteReceipt] == item.Key
	}) {
		return batch, errors.New("pending history has an invalid receipt")
	}
	return batch, nil
}

func (h *RecoverableHistoryStore) write(ctx context.Context, key HistoryKey, batch pendingHistoryWrite) (HistoryCursor, bool, error) {
	msgs, after, boundary := batch.Messages, batch.After, batch.Boundary
	if key.Owner == "" || key.ConvID == "" {
		return "", false, errors.New("history key is incomplete")
	}
	if boundary < -1 || boundary >= len(msgs) {
		return "", false, fmt.Errorf("invalid history boundary %d", boundary)
	}
	if !slices.ContainsFunc(msgs, func(m *schema.Message) bool { return m != nil }) {
		if err := h.Recover(ctx, key); err != nil {
			return "", false, err
		}
		if after != nil {
			return h.history.AppendAfter(h.deliveryContext(ctx, key, msgs, false), key, *after, msgs, boundary)
		}
		return "", true, h.history.Append(h.deliveryContext(ctx, key, msgs, true), key, msgs)
	}
	ns := h.namespace(key)
	if batch.ReceiptOnly {
		var err error
		batch.ReceiptAfter, batch.tryObservedTail, err = h.receiptPrefix(ctx, key)
		if err != nil {
			return "", false, err
		}
	}
	// 在发布前记录已可见的前驱。即使本批入队后进程崩溃，接手者按同一逻辑顺序处理。
	previous, err := h.pending(ctx, ns)
	if err != nil {
		return "", false, err
	}
	id, err := h.nextID(previous)
	if err != nil {
		return "", false, err
	}
	batch.Messages = make([]*schema.Message, len(msgs))
	for i, m := range msgs {
		if m != nil {
			copy := *m
			copy.Annotations = maps.Clone(m.Annotations)
			if copy.Annotations == nil {
				copy.Annotations = make(map[string]any, 1)
			}
			copy.Annotations[historyWriteReceipt] = id
			delete(copy.Annotations, historyWriteFallback)
			batch.Messages[i] = &copy
		}
	}
	wire, err := json.Marshal(batch)
	if err != nil {
		return "", false, fmt.Errorf("encode pending history: %w", err)
	}
	if err := h.journal.Put(ctx, ns, id, string(wire)); err != nil {
		return "", false, fmt.Errorf("save pending history: %w", err)
	}
	if err := h.deliverPending(ctx, ns, key, previous); err != nil {
		return "", false, fmt.Errorf("%w: %w", ErrHistoryWritePending, err)
	}
	batch.tryObservedTail = batch.tryObservedTail && len(previous) == 0 && batch.After == nil
	tail, ok, err := h.deliver(ctx, ns, key, id, batch)
	if err != nil {
		return "", false, fmt.Errorf("%w: %w", ErrHistoryWritePending, err)
	}
	return tail, ok, nil
}

// receiptPrefix 只用发布之前读到的稳定尾游标缩小回查范围。不用入库后的尾部推测下界：
// 同一批次在 Put 返回前就可能被其他客户端成功补写，甚至已有更新的历史。
func (h *RecoverableHistoryStore) receiptPrefix(ctx context.Context, key HistoryKey) (HistoryCursor, bool, error) {
	// 这次读取只是优化，不能耗尽入队时间。后端暂时不可用时仍先入队，恢复时按完整历史核对。
	timeout := 100 * time.Millisecond
	if deadline, ok := ctx.Deadline(); ok {
		timeout = min(timeout, time.Until(deadline)/4)
	}
	probe, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	page, err := h.loadTail(probe, key)
	if errors.Is(err, errRecoveryConflict) {
		return "", false, err
	}
	if err != nil {
		return "", false, nil
	}
	return page.Start, true, nil
}

func (h *RecoverableHistoryStore) loadTail(ctx context.Context, key HistoryKey) (page HistoryPage, err error) {
	// 预读期间即使底库 panic，也要让待写库有机会接住这批历史。
	defer func() {
		if r := recover(); r != nil {
			panicErr := panicerr.New(r)
			panicerr.Log(ctx, slog.LevelWarn, "agent_v2: 读取会话历史尾部时后端 panic", panicErr)
			err = fmt.Errorf("load history tail: %w", panicErr)
		}
	}()
	page, err = h.loadRaw(ctx, key, HistoryQuery{Limit: 1})
	if err != nil {
		return HistoryPage{}, fmt.Errorf("load history tail: %w", err)
	}
	if len(page.Messages) > 1 || (len(page.Messages) == 0) != (page.Start == "") || page.More && page.Start == "" {
		return HistoryPage{}, errHistoryCursorStuck
	}
	return page, nil
}

func historyWriteOrder(id string) int64 {
	prefix, _, ok := strings.Cut(id, "-")
	if !ok || len(prefix) != 20 {
		return 0
	}
	n, err := strconv.ParseInt(prefix, 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func (h *RecoverableHistoryStore) nextID(previous []*store.SearchItem) (string, error) {
	// 序号只需大于本客户端和待写队列中已观察到的序号。已确认且出队的批次已经在历史前缀内。
	var observed int64
	if len(previous) > 0 {
		observed = historyWriteOrder(previous[len(previous)-1].Key)
	}
	for {
		last := h.clock.Load()
		latest := max(observed, last)
		if latest == math.MaxInt64 {
			return "", errors.New("pending history sequence exhausted")
		}
		if h.clock.CompareAndSwap(last, latest+1) {
			return fmt.Sprintf("%020d-%s", latest+1, newUUID()), nil
		}
	}
}

func (h *RecoverableHistoryStore) deliver(ctx context.Context, ns store.Namespace, key HistoryKey, id string, batch pendingHistoryWrite) (HistoryCursor, bool, error) {
	result, accepted, err := h.appendOnce(ctx, key, id, batch)
	if err != nil {
		return "", false, err
	}
	if err := h.journal.Delete(ctx, ns, id); err != nil {
		return "", false, fmt.Errorf("confirm pending history: %w", err)
	}
	return result, accepted, nil
}

func (h *RecoverableHistoryStore) appendOnce(ctx context.Context, key HistoryKey, id string, batch pendingHistoryWrite) (HistoryCursor, bool, error) {
	var previous *HistoryCursor
	var previousMatched bool
	for {
		if err := ctx.Err(); err != nil {
			return "", false, err
		}
		at := batch.ReceiptAfter
		if !batch.tryObservedTail || previous != nil {
			tail, err := h.loadTail(ctx, key)
			if err != nil {
				return "", false, err
			}
			at = tail.Start
			if at != "" && at != batch.ReceiptAfter {
				end, matched, err := h.receiptTail(ctx, key, id, batch, tail)
				if err != nil {
					return "", false, err
				}
				if end != "" {
					return end, matched, nil
				}
			}
		}
		matched := batch.After == nil || *batch.After == at
		if !matched && !batch.Fallback {
			return "", false, nil
		}
		if previous != nil && *previous == at {
			if batch.Fallback && matched && previousMatched {
				// 历史库拒绝生成覆盖证明。原尾游标仍在，同一待写批只追加正文。
				matched = false
			} else if batch.After != nil && !batch.Fallback {
				return "", false, nil
			} else {
				return "", false, errors.New("history append did not advance the matched tail")
			}
		}
		msgs, boundary := batch.Messages, batch.Boundary
		if !matched {
			msgs, boundary = historyFallbackMessages(batch.Messages, batch.Boundary), -1
			if len(msgs) == 0 {
				return at, false, nil
			}
			for i, m := range msgs {
				if m != nil {
					copy := *m
					copy.Annotations = maps.Clone(m.Annotations)
					copy.Annotations[historyWriteFallback] = true
					msgs[i] = &copy
				}
			}
		}
		plain := batch.After == nil || !matched
		end, ok, err := appendHistoryAt(h.deliveryContext(ctx, key, msgs, plain), h.history, key, at, msgs, boundary, plain)
		if err != nil {
			return "", false, fmt.Errorf("append pending history: %w", err)
		}
		if ok {
			return end, matched, nil
		}
		previous = &at
		previousMatched = matched
	}
}

// 普通提交只校验追加前的尾游标。SQL 触发器可以产生后续行，不能要求它满足
// 为压缩边界设计的连续位置证明。显式的 AppendAfter 始终使用严格语义。
func appendHistoryAt(ctx context.Context, history HistoryTailAppender, key HistoryKey, tail HistoryCursor, msgs []*schema.Message, boundary int, plain bool) (HistoryCursor, bool, error) {
	if store, ok := history.(historyUnverifiedAppender); ok && plain && boundary < 0 {
		owner := store.HistoryUnverifiedAppendOwner()
		if owner != nil && reflect.ValueOf(owner).Comparable() && owner == history {
			return store.AppendUnverifiedAfter(ctx, key, tail, msgs)
		}
	}
	return history.AppendAfter(ctx, key, tail, msgs, boundary)
}

func historyFallbackMessages(msgs []*schema.Message, boundary int) []*schema.Message {
	result := slices.Clone(msgs)
	if boundary >= 0 {
		result = slices.Delete(result, boundary, boundary+1)
	}
	return result
}

func lastHistoryRecord(msgs []*schema.Message) int {
	i := len(msgs) - 1
	for i >= 0 && msgs[i] == nil {
		i--
	}
	return i
}

// receiptTail 找已写批次最后一条真实记录的位置。尾部有 nil 元素时，以原批次长度定位剩余行。
func (h *RecoverableHistoryStore) receiptTail(ctx context.Context, key HistoryKey, id string, batch pendingHistoryWrite, page HistoryPage) (HistoryCursor, bool, error) {
	base := batch.Messages
	fallback := base
	if batch.Fallback && batch.Boundary >= 0 {
		fallback = historyFallbackMessages(base, batch.Boundary)
	}
	last, fallbackLast := lastHistoryRecord(base), lastHistoryRecord(fallback)
	commitMarker := !batch.ReceiptOnly && batch.After == nil && len(base) == 1
	q := HistoryQuery{Limit: 1, After: batch.ReceiptAfter}
	if fallbackLast >= 0 && base[last].ID == fallback[fallbackLast].ID {
		q.MessageID = base[last].ID
	}
	for {
		if err := ctx.Err(); err != nil {
			return "", false, err
		}
		for _, m := range page.Messages {
			if m != nil && (m.Annotations[historyWriteReceipt] == id || commitMarker && sameHistoryCommitRecord(m, base[last])) {
				matched := m.Annotations[historyWriteFallback] != true
				trailing := len(base) - 1 - last
				if !matched {
					trailing = len(fallback) - 1 - fallbackLast
				}
				end, err := h.advanceReceipt(ctx, key, page.Start, trailing)
				return end, matched, err
			}
		}
		if !page.More {
			return "", false, nil
		}
		if page.Start == "" || page.Start == q.Before {
			return "", false, errHistoryCursorStuck
		}
		q.Before = page.Start
		var err error
		page, err = h.loadRaw(ctx, key, q)
		if err != nil {
			return "", false, fmt.Errorf("find history receipt: %w", err)
		}
	}
}

func (h *RecoverableHistoryStore) advanceReceipt(ctx context.Context, key HistoryKey, witness HistoryCursor, trailing int) (HistoryCursor, error) {
	if trailing == 0 {
		return witness, nil
	}
	q := HistoryQuery{After: witness, Limit: 1}
	nearest := make([]HistoryCursor, trailing)
	total := 0
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		page, err := h.loadRaw(ctx, key, q)
		if err != nil {
			return "", fmt.Errorf("find trailing history records: %w", err)
		}
		if len(page.Messages) == 0 || page.Start == "" || page.Start == q.Before {
			return "", errHistoryCursorStuck
		}
		nearest[total%trailing] = page.Start
		total++
		if !page.More {
			if total < trailing {
				return "", errors.New("incomplete history receipt")
			}
			return nearest[total%trailing], nil
		}
		q.Before = page.Start
	}
}
