package sql_test

import (
	"bytes"
	dbsql "database/sql"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"crew-go/compose_v2"
	"crew-go/schema"
	storage "crew-go/sql"

	_ "modernc.org/sqlite"
)

// BenchmarkCheckpointHistory 用相同的同步快照序列测量文件 SQLite。每轮重建数据库，
// 关闭自动归并，按保存期间 WAL 的增长量统计写入。冷读每次使用全新的连接。
func BenchmarkCheckpointHistory(b *testing.B) {
	for _, shape := range []string{"append", "edit", "fork", "parallel"} {
		for _, mode := range []string{"full", "chunks"} {
			b.Run(shape+"/"+mode, func(b *testing.B) {
				for range b.N {
					profileHistory(b, shape, mode == "chunks")
				}
			})
		}
	}
}

// BenchmarkCheckpointLoad 在固定连接上测分块装配、校验和解码的总开销。
// 文件库新连接的端到端延迟由 BenchmarkCheckpointHistory 单独测量。
func BenchmarkCheckpointLoad(b *testing.B) {
	for _, size := range []int{3, 24, 96} {
		b.Run(fmt.Sprintf("%dKiB", 64*size), func(b *testing.B) {
			ctx := b.Context()
			db, err := storage.OpenSQLiteForTest()
			if err != nil {
				b.Fatal(err)
			}
			defer db.Close()
			cp := storage.NewCheckpointer(db, storage.SQLite{}, storage.WithSQLiteCheckpointChunks())
			if err := cp.Setup(ctx); err != nil {
				b.Fatal(err)
			}
			messages := make([]*schema.Message, size)
			for i := range messages {
				messages[i] = schema.UserMessage(fmt.Sprintf("%d-%s", i, strings.Repeat("x", 65536)))
			}
			want := historySnapshot(b, "s", size, messages)
			if err := cp.SaveNS(ctx, "s", "", want); err != nil {
				b.Fatal(err)
			}
			expected, err := compose_v2.MarshalCheckpoint(want)
			if err != nil {
				b.Fatal(err)
			}
			b.SetBytes(int64(len(expected)))
			b.ReportAllocs()
			var got *compose_v2.Checkpoint
			for b.Loop() {
				got, err = cp.LoadNS(ctx, "s", "")
				if err != nil {
					b.Fatal(err)
				}
			}
			actual, err := compose_v2.MarshalCheckpoint(got)
			if err != nil || !bytes.Equal(actual, expected) {
				b.Fatalf("reloaded snapshot differs: %v", err)
			}
		})
	}
}

func historySnapshot(t testing.TB, sid string, step int, messages []*schema.Message) *compose_v2.Checkpoint {
	t.Helper()
	compose_v2.RegisterValueType[[]*schema.Message]("[]*schema.Message")
	cm := compose_v2.NewChannelManager()
	ch := compose_v2.LastValue[[]*schema.Message]("history")
	if err := compose_v2.RegisterChannel(cm, ch); err != nil {
		t.Fatal(err)
	}
	if err := cm.ApplyAll([]compose_v2.ChannelWrite{compose_v2.Write(ch, messages)}); err != nil {
		t.Fatal(err)
	}
	cp, err := cm.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	cp.ID, cp.TaskID, cp.GraphID, cp.Epoch = sid, sid, "profile", fmt.Sprintf("save-%04d", step)
	cp.Status = compose_v2.CPStatusPending
	return cp
}

func profileHistory(b *testing.B, shape string, chunks bool) {
	ctx := b.Context()
	path := filepath.Join(b.TempDir(), "profile.db")
	dsn := "file:" + path + "?_pragma=busy_timeout(10000)&_pragma=wal_autocheckpoint(0)&_txlock=immediate"
	open := func() *dbsql.DB {
		db, err := dbsql.Open("sqlite", dsn)
		if err != nil {
			b.Fatal(err)
		}
		return db
	}
	db := open()
	defer db.Close()
	if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		b.Fatal(err)
	}
	var options []storage.CheckpointerOption
	if chunks {
		options = append(options, storage.WithSQLiteCheckpointChunks())
	}
	store := storage.NewCheckpointer(db, storage.SQLite{}, options...)
	if err := store.Setup(ctx); err != nil {
		b.Fatal(err)
	}
	var streams [][]*compose_v2.Checkpoint
	var serialized int
	for _, sid := range []string{"run-a", "run-b"} {
		var messages []*schema.Message
		var seq []*compose_v2.Checkpoint
		for i := 1; i <= 24; i++ {
			id := "shared"
			if i > 12 {
				id = sid
			}
			messages = append(messages, schema.UserMessage(fmt.Sprintf("%s-%d-%s", id, i, strings.Repeat("x", 65536))))
			if shape == "edit" && i > 1 {
				messages[0] = schema.UserMessage(strings.Repeat("y", 65536+i))
			}
			if sid == "run-b" && i < 12 {
				continue
			}
			cp := historySnapshot(b, sid, i, messages)
			raw, err := compose_v2.MarshalCheckpoint(cp)
			if err != nil {
				b.Fatal(err)
			}
			serialized += len(raw)
			seq = append(seq, cp)
		}
		streams = append(streams, seq)
		if shape != "fork" && shape != "parallel" {
			break
		}
	}
	wal := func() int64 {
		info, err := os.Stat(path + "-wal")
		if err != nil {
			b.Fatal(err)
		}
		return info.Size()
	}
	base := wal()
	var saves, loads []float64
	var mu sync.Mutex
	elapsed := func(start time.Time) float64 { return float64(time.Since(start)) / float64(time.Millisecond) }
	write := func(seq []*compose_v2.Checkpoint) {
		for _, cp := range seq {
			start := time.Now()
			if err := store.SaveNS(ctx, cp.ID, "", cp); err != nil {
				b.Error(err)
				return
			}
			ms := elapsed(start)
			mu.Lock()
			saves = append(saves, ms)
			mu.Unlock()
		}
	}
	if shape == "parallel" {
		write(streams[0][:12])
		var wg sync.WaitGroup
		wg.Go(func() { write(streams[0][12:]) })
		wg.Go(func() { write(streams[1]) })
		wg.Wait()
	} else {
		for _, seq := range streams {
			write(seq)
		}
	}
	b.ReportMetric(float64(wal()-base), "wal-B")
	b.ReportMetric(float64(serialized), "json-B")
	for i := range 20 {
		seq := streams[i%len(streams)]
		want := seq[len(seq)-1]
		cold := open()
		reader := storage.NewCheckpointer(cold, storage.SQLite{}, options...)
		start := time.Now()
		cp, err := reader.LoadNS(ctx, want.ID, "")
		loads = append(loads, elapsed(start))
		if closeErr := cold.Close(); closeErr != nil {
			b.Fatal(closeErr)
		}
		if err != nil {
			b.Fatal(err)
		}
		actual, err := compose_v2.MarshalCheckpoint(cp)
		if err != nil {
			b.Fatal(err)
		}
		expected, err := compose_v2.MarshalCheckpoint(want)
		if err != nil || !bytes.Equal(actual, expected) {
			b.Fatalf("cold read differs for %s: %v", want.ID, err)
		}
	}
	p95 := func(v []float64) float64 { slices.Sort(v); return v[int(math.Ceil(float64(len(v))*0.95))-1] }
	if b.Failed() {
		return
	}
	b.ReportMetric(p95(saves), "save-p95-ms")
	b.ReportMetric(p95(loads), "cold-p95-ms")
	if n, err := store.Cleanup(ctx, 0); err != nil || int(n) != len(streams) {
		b.Fatalf("cleanup: %d %v", n, err)
	}
	var residual int
	q := "SELECT coalesce(sum(length(payload)),0) FROM crew_checkpoint"
	if chunks {
		q = "SELECT (" + q + ") + coalesce(sum(length(body)),0) FROM [crew_checkpoint.chunks]"
	}
	if err := db.QueryRow(q).Scan(&residual); err != nil {
		b.Fatal(err)
	}
	if residual != 0 {
		b.Fatalf("cleanup left %d bytes", residual)
	}
	b.ReportMetric(float64(residual), "residual-B")
}
