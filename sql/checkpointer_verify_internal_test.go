package sql

import (
	"fmt"
	"strings"
	"testing"

	"crew-go/compose_v2"
)

// BenchmarkCheckpointPublish 预先序列化快照，单独测量已持有写锁时的分块比对、发布与核验。
// 每轮只改变一个等长字段，提交整笔事务和 JSON 序列化的开销由文件基准单独覆盖。
func BenchmarkCheckpointPublish(b *testing.B) {
	for _, size := range []int{3, 24, 96} {
		b.Run(fmt.Sprintf("%dKiB", 64*size), func(b *testing.B) {
			ctx := b.Context()
			db, err := OpenSQLiteForTest()
			if err != nil {
				b.Fatal(err)
			}
			defer db.Close()
			store := NewCheckpointer(db, SQLite{}, WithSQLiteCheckpointChunks())
			if err := store.Setup(ctx); err != nil {
				b.Fatal(err)
			}
			cp := &compose_v2.Checkpoint{ID: "s", NS: "a", GraphID: "g", NodeVisits: map[compose_v2.NodeID]int{}}
			for i := range size {
				cp.NodeVisits[compose_v2.NodeID(strings.Repeat("x", 65536)+fmt.Sprint(i))] = i + 1
			}
			var inputs [2][]byte
			for i := range inputs {
				cp.Epoch = fmt.Sprint(i)
				inputs[i], err = compose_v2.MarshalCheckpoint(cp)
				if err != nil {
					b.Fatal(err)
				}
			}
			if err := store.SaveNS(ctx, "s", "a", cp); err != nil {
				b.Fatal(err)
			}
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				b.Fatal(err)
			}
			defer func() { _ = tx.Rollback() }() // 每轮基准只在临时库事务内写入。
			b.ReportAllocs()
			b.SetBytes(int64(len(inputs[0])))
			i := 0
			for b.Loop() {
				if err := store.writeCheckpointRow(ctx, tx, "s", "a", cp, inputs[i]); err != nil {
					b.Fatal(err)
				}
				i ^= 1
			}
		})
	}
}
