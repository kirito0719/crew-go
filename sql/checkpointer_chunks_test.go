package sql_test

import (
	"bytes"
	dbsql "database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crew-go/compose_v2"
	"crew-go/compose_v2/checkpointer_conformance"
	"crew-go/schema"
	storage "crew-go/sql"
)

func chunkStore(t *testing.T, db *dbsql.DB) *storage.Checkpointer {
	t.Helper()
	cp := storage.NewCheckpointer(db, storage.SQLite{}, storage.WithCheckpointerTable("history_cp"), storage.WithSQLiteCheckpointChunks())
	if err := cp.Setup(t.Context()); err != nil {
		t.Fatal(err)
	}
	return cp
}

func TestCheckpointChunksConformance(t *testing.T) {
	checkpointer_conformance.RunCheckpointerTests(t, func() compose_v2.Checkpointer { return chunkStore(t, newSQLiteDB(t)) })
}

func largeCheckpoint(t *testing.T, step int) *compose_v2.Checkpoint {
	t.Helper()
	var msgs []*schema.Message
	for i := 0; i < step; i++ {
		msgs = append(msgs, schema.UserMessage(strings.Repeat("中\"\\", 13000)+string(rune('a'+i))))
	}
	cp := historySnapshot(t, "sid", step, msgs)
	cp.PendingInterrupts = []*compose_v2.AskQuery{{Question: "confirm", InterruptID: "q"}}
	return cp
}

func assertCheckpoint(t *testing.T, store *storage.Checkpointer, sid, ns string, want *compose_v2.Checkpoint) {
	t.Helper()
	got, err := store.LoadNS(t.Context(), sid, ns)
	if err != nil {
		t.Fatal(err)
	}
	expected := *want
	expected.ID, expected.NS, expected.ParentNS = sid, ns, compose_v2.ParentNS(ns)
	a, err := compose_v2.MarshalCheckpoint(&expected)
	if err != nil {
		t.Fatal(err)
	}
	b, err := compose_v2.MarshalCheckpoint(got)
	if err != nil || !bytes.Equal(a, b) {
		t.Fatalf("checkpoint mismatch at %s/%s: %v", sid, ns, err)
	}
}

func TestCheckpointChunksRollbackAndVisibility(t *testing.T) {
	ctx := t.Context()
	db, err := dbsql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "history.db")+"?_pragma=busy_timeout(3000)&_txlock=immediate")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(q string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	exec("PRAGMA journal_mode=WAL")
	store := chunkStore(t, db)
	first, next := largeCheckpoint(t, 3), largeCheckpoint(t, 5)
	if err := store.SaveNS(ctx, "sid", "", first); err != nil {
		t.Fatal(err)
	}
	// 主行更新前确认新块已经写入，回滚还须恢复被替换的旧块。
	exec(`CREATE TRIGGER fail_publish BEFORE UPDATE OF payload ON history_cp
		WHEN (SELECT sum(length(body)) FROM [history_cp.chunks])>400000
		BEGIN SELECT RAISE(ABORT,'stop publish'); END`)
	if err := store.SaveNS(ctx, "sid", "", next); err == nil || !strings.Contains(err.Error(), "stop publish") {
		t.Fatalf("publish: %v", err)
	}
	exec("DROP TRIGGER fail_publish")
	assertCheckpoint(t, store, "sid", "", first)

	// 一个连接已经开始删块，另一个连接只能看到提交前的完整版本。
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }() // 断言中途失败时释放写锁。
	if _, err := tx.ExecContext(ctx, "DELETE FROM [history_cp.chunks] WHERE pos=0"); err != nil {
		t.Fatal(err)
	}
	assertCheckpoint(t, store, "sid", "", first)
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	exec(`CREATE TRIGGER fail_cleanup AFTER DELETE ON [history_cp.chunks]
		BEGIN SELECT RAISE(FAIL,'stop cleanup'); END`)
	if _, err := store.DeleteSubtree(ctx, "sid", ""); err == nil || !strings.Contains(err.Error(), "stop cleanup") {
		t.Fatalf("cleanup: %v", err)
	}
	assertCheckpoint(t, store, "sid", "", first)
	if _, err := store.Cleanup(ctx, 0); err == nil || !strings.Contains(err.Error(), "stop cleanup") {
		t.Fatalf("cleanup all: %v", err)
	}
	exec("DROP TRIGGER fail_cleanup")
	assertCheckpoint(t, store, "sid", "", first)

	if err := store.SaveNS(ctx, "sid", "", next); err != nil {
		t.Fatal(err)
	}
	assertCheckpoint(t, store, "sid", "", next)
	if err := store.SaveNS(ctx, "sid", "", first); err != nil {
		t.Fatal(err)
	}
	assertCheckpoint(t, store, "sid", "", first)
}

func TestCheckpointChunksClaimIsolationAndCleanup(t *testing.T) {
	ctx, db := t.Context(), newSQLiteDB(t)
	store := chunkStore(t, db)
	plain := storage.NewCheckpointer(db, storage.SQLite{}, storage.WithCheckpointerTable("history_cp"))
	small := &compose_v2.Checkpoint{GraphID: "profile", Status: compose_v2.CPStatusPending}
	if err := plain.SaveNS(ctx, "sid", "a", small); err != nil {
		t.Fatal(err)
	}
	assertCheckpoint(t, store, "sid", "a", small)
	cp := largeCheckpoint(t, 4)
	if err := store.SaveBatch(ctx, "sid", map[string]*compose_v2.Checkpoint{"a": cp, "a/b": cp, "a#2": cp, "b": small}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveNS(ctx, "SID", "a", cp); err != nil {
		t.Fatal(err)
	}
	if _, err := plain.LoadNS(ctx, "sid", "a"); err == nil {
		t.Fatal("plain reader accepted chunks")
	}
	peer := chunkStore(t, db)
	conflict := *cp
	conflict.GraphID = "other"
	if err := peer.SaveNS(ctx, "sid", "a", &conflict); !errors.Is(err, compose_v2.ErrGraphIDConflict) {
		t.Fatalf("graph conflict: %v", err)
	}
	slots, err := peer.ListPending(ctx, "sid")
	if err != nil || len(slots) != 4 || slots[0].NS != "a" || slots[2].NS != "a/b" || slots[3].NS != "b" {
		t.Fatalf("pending: %d %v", len(slots), err)
	}
	expected := slots[0].Checkpoint
	claim, err := peer.ClaimResume(ctx, "sid", "a", expected, expected)
	if err != nil || claim.Status != compose_v2.CPStatusResuming || claim.Epoch == expected.Epoch {
		t.Fatalf("claim: %v", err)
	}
	assertCheckpoint(t, store, "sid", "a", claim)
	cond := compose_v2.CheckpointDeleteCondition{Expected: []compose_v2.NSCheckpoint{slots[0], slots[2]}}
	if n, err := store.DeleteSubtree(ctx, "sid", "a", cond); !errors.Is(err, compose_v2.ErrCheckpointStale) || n != 0 {
		t.Fatalf("stale delete: %d %v", n, err)
	}
	cond.Expected[0].Checkpoint = claim
	if n, err := store.DeleteSubtree(ctx, "sid", "a", cond); err != nil || n != 2 {
		t.Fatalf("delete: %d %v", n, err)
	}
	assertCheckpoint(t, store, "sid", "a#2", cp)
	assertCheckpoint(t, store, "SID", "a", cp)
	if err := plain.SaveNS(ctx, "sid", "a#2", small); err != nil {
		t.Fatal(err)
	}
	assertCheckpoint(t, store, "sid", "a#2", small)
	var n int
	if err := db.QueryRow("SELECT count(*) FROM [history_cp.chunks] WHERE sid='sid'").Scan(&n); err != nil || n != 0 {
		t.Fatalf("stale chunks: %d %v", n, err)
	}
	if count, err := store.Cleanup(ctx, 0); err != nil || count != 3 {
		t.Fatalf("cleanup: %d %v", count, err)
	}
	if err := db.QueryRow("SELECT count(*) FROM [history_cp.chunks]").Scan(&n); err != nil || n != 0 {
		t.Fatalf("orphan chunks: %d %v", n, err)
	}
}

func TestCheckpointChunksRejectCorruption(t *testing.T) {
	ctx, db := t.Context(), newSQLiteDB(t)
	store := chunkStore(t, db)
	cp := largeCheckpoint(t, 4)
	for _, q := range []string{
		"DELETE FROM [history_cp.chunks] WHERE pos=1",
		"DELETE FROM [history_cp.chunks]",
		"UPDATE [history_cp.chunks] SET body=replace(body,'confirm','another') WHERE pos=(SELECT max(pos) FROM [history_cp.chunks])",
	} {
		if err := store.SaveNS(ctx, "sid", "", cp); err != nil {
			t.Fatal(err)
		}
		assertCheckpoint(t, store, "sid", "", cp)
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
		if got, err := store.LoadNS(ctx, "sid", ""); err == nil || got != nil {
			t.Fatalf("load accepted %s", q)
		}
		if slots, err := store.LoadAllInSession(ctx, "sid"); err == nil || slots != nil {
			t.Fatalf("list accepted %s", q)
		}
		if _, err := store.ClaimResume(ctx, "sid", "", cp, cp); err == nil {
			t.Fatalf("claim accepted %s", q)
		}
	}
}

func TestCheckpointChunksDoNotOwnOtherTables(t *testing.T) {
	ctx, db := t.Context(), newSQLiteDB(t)
	other := storage.NewCheckpointer(db, storage.SQLite{}, storage.WithCheckpointerTable("history_cp_chunk"))
	if err := other.Setup(ctx); err != nil {
		t.Fatal(err)
	}
	small := &compose_v2.Checkpoint{GraphID: "separate"}
	if err := other.SaveNS(ctx, "sid", "a", small); err != nil {
		t.Fatal(err)
	}
	store := chunkStore(t, db)
	if err := store.SaveNS(ctx, "sid", "a", small); err != nil {
		t.Fatal(err)
	}
	if n, err := store.DeleteSubtree(ctx, "sid", "a"); err != nil || n != 1 {
		t.Fatalf("delete: %d %v", n, err)
	}
	assertCheckpoint(t, other, "sid", "a", small)
	if err := store.SaveNS(ctx, "sid", "a", largeCheckpoint(t, 3)); err != nil {
		t.Fatal(err)
	}
	if n, err := store.Cleanup(ctx, 0); err != nil || n != 1 {
		t.Fatalf("cleanup: %d %v", n, err)
	}
	assertCheckpoint(t, other, "sid", "a", small)
}

func TestCheckpointChunksSameLeaseAcrossFormats(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		t.Run(map[bool]string{false: "plain-to-chunks", true: "chunks-to-plain"}[reverse], func(t *testing.T) {
			ctx, db := t.Context(), newSQLiteDB(t)
			chunks := chunkStore(t, db)
			plain := storage.NewCheckpointer(db, storage.SQLite{}, storage.WithCheckpointerTable("HISTORY_CP"))
			owner, peer := plain, chunks
			if reverse {
				owner, peer = peer, owner
			}
			const sid = "format-lease"
			old, activity, err := compose_v2.BeginTaskActivity(compose_v2.WithCheckpointerCtx(ctx, owner), sid, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer activity.Release()
			if _, err := db.Exec("UPDATE history_cp_task_lease SET expires_at=0 WHERE sid=?", sid); err != nil {
				t.Fatal(err)
			}
			if ok, err := peer.TryAcquireTaskLease(ctx, sid, "next-owner", time.Minute); err != nil || !ok {
				t.Fatalf("takeover: %v %v", ok, err)
			}
			cp := largeCheckpoint(t, 3)
			cp.ID, cp.TaskID = sid, sid
			if err := peer.SaveNS(ctx, sid, "", cp); err != nil {
				t.Fatal(err)
			}
			if err := peer.SaveNS(old, sid, "", &compose_v2.Checkpoint{}); !errors.Is(err, compose_v2.ErrTaskLeaseLost) {
				t.Errorf("expired save: %v", err)
			}
			if _, err := peer.ClaimResume(old, sid, "", cp, cp); !errors.Is(err, compose_v2.ErrTaskLeaseLost) {
				t.Errorf("expired claim: %v", err)
			}
			if _, err := peer.DeleteSubtree(old, sid, ""); !errors.Is(err, compose_v2.ErrTaskLeaseLost) {
				t.Errorf("expired delete: %v", err)
			}
			assertCheckpoint(t, chunks, sid, "", cp)
			if !compose_v2.SameCheckpointPartition(owner, peer) {
				t.Fatal("formats split one partition")
			}
			_, nested, err := compose_v2.BeginTaskActivity(compose_v2.WithCheckpointerCtx(old, peer), sid, nil)
			if nested != nil {
				nested.Release()
				t.Fatal("expired owner acquired nested activity")
			}
			if !errors.Is(err, compose_v2.ErrTaskLeaseLost) {
				t.Fatalf("nested lease: %v", err)
			}
		})
	}
}

func TestCheckpointChunksReuseUnchangedBodies(t *testing.T) {
	ctx, db := t.Context(), newSQLiteDB(t)
	store := chunkStore(t, db)
	first := largeCheckpoint(t, 4)
	if err := store.SaveNS(ctx, "sid", "", first); err != nil {
		t.Fatal(err)
	}
	// 直接记录数据库实际更新次数，避免只验证逻辑快照却漏掉全块重写。
	if _, err := db.Exec(`CREATE TABLE changes_seen(pos INTEGER);
		CREATE TRIGGER observe_updates AFTER UPDATE ON [history_cp.chunks]
		BEGIN INSERT INTO changes_seen VALUES(NEW.pos); END`); err != nil {
		t.Fatal(err)
	}
	count := func() int {
		t.Helper()
		var n int
		if err := db.QueryRow("SELECT count(*) FROM changes_seen").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if err := store.SaveNS(ctx, "sid", "", first); err != nil {
		t.Fatal(err)
	}
	if count() != 0 {
		t.Fatal("identical snapshot rewrote chunks")
	}
	next := *first
	next.Epoch = "save-0005"
	if err := store.SaveNS(ctx, "sid", "", &next); err != nil {
		t.Fatal(err)
	}
	if count() != 1 {
		t.Fatalf("epoch update rewrote %d chunks", count())
	}
	assertCheckpoint(t, store, "sid", "", &next)
}
