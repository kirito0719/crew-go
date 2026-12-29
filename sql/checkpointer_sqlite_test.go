package sql_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"crew-go/compose_v2"
	storage "crew-go/sql"
)

func TestSQLiteClaimConfirmsPlaceholder(t *testing.T) {
	for _, mode := range []string{"plain", "chunks"} {
		t.Run(mode, func(t *testing.T) {
			ctx, db := t.Context(), newSQLiteDB(t)
			cp := chunkStore(t, db)
			if mode == "plain" {
				cp = storage.NewCheckpointer(db, storage.SQLite{}, storage.WithCheckpointerTable("history_cp"))
			}
			source := largeCheckpoint(t, 3)
			chunkExec(t, db, `CREATE TRIGGER populate AFTER INSERT ON history_cp WHEN NEW.payload='{}'
 BEGIN UPDATE history_cp SET graph_id='other',payload='{"id":"sid","ns":"a","graph_id":"other","epoch":"imported"}'
 WHERE sid=NEW.sid AND ns=NEW.ns; END`)
			if got, err := cp.ClaimResume(ctx, "sid", "a", nil, source); got != nil || !errors.Is(err, compose_v2.ErrCheckpointStale) {
				t.Fatalf("changed placeholder accepted: claimed=%v err=%v", got != nil, err)
			}
			if ok, err := cp.ExistsNS(ctx, "sid", "a"); ok || err != nil {
				t.Fatalf("failed claim left a slot: %v %v", ok, err)
			}
			chunkExec(t, db, "DROP TRIGGER populate")
			got, err := cp.ClaimResume(ctx, "sid", "a", nil, source)
			if err != nil || got == nil || got.Status != compose_v2.CPStatusResuming {
				t.Fatalf("retry: %v", err)
			}
			assertCheckpoint(t, cp, "sid", "a", got)
		})
	}
}

func TestSQLiteCleanupChecksFinalChunks(t *testing.T) {
	for _, mode := range []string{"subtree", "conditional", "whole", "cleanup", "keep", "plain", "plain-inline", "missing-trigger"} {
		t.Run(mode, func(t *testing.T) {
			ctx, db := t.Context(), newSQLiteDB(t)
			store := chunkStore(t, db)
			cp := store
			if strings.HasPrefix(mode, "plain") {
				cp = storage.NewCheckpointer(db, storage.SQLite{}, storage.WithCheckpointerTable("HISTORY_CP"))
			}
			initial := largeCheckpoint(t, 3)
			initial.CreatedAt = 1
			if err := store.SaveNS(ctx, "sid", "a", initial); err != nil {
				t.Fatal(err)
			}
			other := largeCheckpoint(t, 4)
			other.CreatedAt = 2
			if err := store.SaveNS(ctx, "other", "a", other); err != nil {
				t.Fatal(err)
			}
			current, err := store.LoadNS(ctx, "sid", "a")
			if err != nil {
				t.Fatal(err)
			}
			event := "DELETE"
			if mode == "plain-inline" {
				event = "UPDATE OF payload"
			}
			if mode == "missing-trigger" {
				chunkExec(t, db, "DROP TRIGGER [history_cp.chunks_delete]")
			} else {
				chunkExec(t, db, "CREATE TRIGGER reinsert AFTER "+event+` ON history_cp WHEN OLD.sid='sid' BEGIN INSERT INTO [history_cp.chunks] VALUES(OLD.sid,OLD.ns,0,x'01'); END`)
			}
			var n int32
			switch mode {
			case "plain-inline":
				err = cp.SaveNS(ctx, "sid", "a", &compose_v2.Checkpoint{GraphID: initial.GraphID})
			case "whole":
				n, err = cp.DeleteSubtree(ctx, "sid", "")
			case "conditional":
				n, err = cp.DeleteSubtree(ctx, "sid", "a", compose_v2.CheckpointDeleteCondition{Expected: []compose_v2.NSCheckpoint{{NS: "a", Checkpoint: current}}})
			case "cleanup":
				n, err = cp.Cleanup(ctx, 0)
			case "keep":
				n, err = cp.Cleanup(ctx, 1)
			default:
				n, err = cp.DeleteSubtree(ctx, "sid", "a")
			}
			if err == nil || n != 0 {
				t.Fatalf("leftover chunks were not reported: %d %v", n, err)
			}
			assertCheckpoint(t, store, "sid", "a", initial)
			assertCheckpoint(t, store, "other", "a", other)
			if mode == "missing-trigger" {
				if err := store.Setup(ctx); err != nil {
					t.Fatal(err)
				}
			} else {
				chunkExec(t, db, "DROP TRIGGER reinsert")
			}
			if n, err = cp.Cleanup(ctx, 1); err != nil || n != 1 {
				t.Fatalf("retry: %d %v", n, err)
			}
			assertCheckpoint(t, store, "other", "a", other)
			var stale int
			if err := db.QueryRow("SELECT count(*) FROM [history_cp.chunks] WHERE sid='sid'").Scan(&stale); err != nil || stale != 0 {
				t.Fatalf("residual: %d %v", stale, err)
			}
		})
	}
}

func TestSQLiteCheckpointTextRoundTrip(t *testing.T) {
	for _, encoding := range []string{"UTF-8", "UTF-16le", "UTF-16be"} {
		t.Run(encoding, func(t *testing.T) {
			ctx, db := t.Context(), newSQLiteDB(t)
			chunkExec(t, db, "PRAGMA encoding='"+encoding+"'")
			store := chunkStore(t, db)
			var enc string
			if err := db.QueryRow("PRAGMA encoding").Scan(&enc); err != nil || enc != encoding {
				t.Fatalf("database encoding: %s %v", enc, err)
			}
			const good = "key\uFFFD"
			initial := largeCheckpoint(t, 3)
			if err := store.SaveNS(ctx, good, good, initial); err != nil {
				t.Fatal(err)
			}
			if ok, err := store.TryAcquireTaskLease(ctx, good, good, time.Minute); !ok || err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{"key\uFFFE", "key\uFFFF", "key\xff"} {
				if encoding == "UTF-8" && key != "key\xff" {
					if err := store.SaveNS(ctx, key, key, initial); err != nil {
						t.Fatal(err)
					}
					assertCheckpoint(t, store, key, key, initial)
					continue
				}
				if got, err := store.LoadNS(ctx, good, key); got != nil || err == nil {
					t.Error("alias read")
				}
				if ok, err := store.ExistsNS(ctx, key, good); ok || err == nil {
					t.Error("alias exists")
				}
				if slots, err := store.LoadAllInSession(ctx, key); slots != nil || err == nil {
					t.Error("alias listed")
				}
				if slots, err := store.ListPending(ctx, key); slots != nil || err == nil {
					t.Error("alias listed pending")
				}
				if got, err := store.ClaimResume(ctx, key, good, nil, initial); got != nil || err == nil {
					t.Error("alias claimed")
				}
				if ok, err := store.TryAcquireTaskLease(ctx, key, good, time.Minute); ok || err == nil {
					t.Error("alias acquired lease")
				}
				if ok, err := store.RenewTaskLease(ctx, good, key, time.Minute); ok || err == nil {
					t.Error("alias renewed lease")
				}
				if err := store.ReleaseTaskLease(ctx, good, key); err == nil {
					t.Error("alias released lease")
				}
				if err := store.SaveNS(ctx, key, good, initial); err == nil {
					t.Error("alias saved")
				}
				if n, err := store.DeleteSubtree(ctx, key, ""); err == nil || n != 0 {
					t.Fatalf("alias deleted: %d %v", n, err)
				}
			}
			assertCheckpoint(t, store, good, good, initial)
			if ok, err := store.RenewTaskLease(ctx, good, good, time.Minute); !ok || err != nil {
				t.Fatalf("lost lease: %v", err)
			}
		})
	}
}

func TestSQLiteCheckpointUTF16Payload(t *testing.T) {
	ctx, db := t.Context(), newSQLiteDB(t)
	chunkExec(t, db, "PRAGMA encoding='UTF-16le'")
	store := chunkStore(t, db)
	const text = "问\\\uFFFE\uFFFF\x00"
	cp := &compose_v2.Checkpoint{Epoch: text, TaskID: text, PendingInterrupts: []*compose_v2.AskQuery{{Question: text}}}
	plain := storage.NewCheckpointer(db, storage.SQLite{}, storage.WithCheckpointerTable("history_cp"))
	for _, writer := range []*storage.Checkpointer{store, plain} {
		if err := writer.SaveNS(ctx, "sid", "a", cp); err != nil {
			t.Fatal(err)
		}
		assertCheckpoint(t, store, "sid", "a", cp)
	}
	cp.GraphID = text
	if err := store.SaveNS(ctx, "sid", "a", cp); err == nil {
		t.Fatal("accepted lossy graph id")
	}
}

// 最后一批的触发器可能写回首批已清理的槽。按删除次序记录首行，避免依赖扫描顺序。
func TestSQLiteCheckpointCleanupAcrossBatches(t *testing.T) {
	for _, kind := range []string{"chunk", "main"} {
		t.Run(kind, func(t *testing.T) {
			ctx, db := t.Context(), newSQLiteDB(t)
			cp := chunkStore(t, db)
			chunkExec(t, db, `WITH RECURSIVE slots(i) AS (VALUES(0) UNION ALL SELECT i+1 FROM slots WHERE i<500)
 INSERT INTO history_cp(sid,ns,payload) SELECT 'sid','a/'||i,json_object('id','sid','ns','a/'||i) FROM slots`)
			sibling := largeCheckpoint(t, 3)
			if err := cp.SaveNS(ctx, "sid", "a#2", sibling); err != nil {
				t.Fatal(err)
			}
			rewrite := `INSERT INTO [history_cp.chunks] SELECT 'sid',ns,0,x'01' FROM seen WHERE rowid=1 AND (SELECT count(*) FROM seen)=501;`
			if kind == "main" {
				rewrite = `INSERT INTO history_cp(sid,ns,payload) SELECT 'sid',ns,json_object('id','sid','ns',ns) FROM seen WHERE rowid=1 AND (SELECT count(*) FROM seen)=501;`
			}
			chunkExec(t, db, `CREATE TABLE seen(ns TEXT); CREATE TRIGGER last_batch AFTER DELETE ON history_cp BEGIN
 INSERT INTO seen VALUES(OLD.ns); `+rewrite+" END")
			var cond []compose_v2.CheckpointDeleteCondition
			if kind == "main" {
				all, err := cp.LoadAllInSession(ctx, "sid")
				if err != nil {
					t.Fatal(err)
				}
				var expected []compose_v2.NSCheckpoint
				for _, s := range all {
					if s.NS != "a#2" {
						expected = append(expected, s)
					}
				}
				cond = []compose_v2.CheckpointDeleteCondition{{Expected: expected}}
			}
			if n, err := cp.DeleteSubtree(ctx, "sid", "a", cond...); err == nil || n != 0 {
				t.Fatalf("accepted late write: %d %v", n, err)
			}
			chunkExec(t, db, "DROP TRIGGER last_batch")
			if n, err := cp.DeleteSubtree(ctx, "sid", "a", cond...); err != nil || n != 501 {
				t.Fatalf("retry: %d %v", n, err)
			}
			assertCheckpoint(t, cp, "sid", "a#2", sibling)
		})
	}
}

// 位置和长度均不变时，只有检查正文才能发现前面已经比较过的块被改写。
func TestSQLiteChunkRecheckAfterTrigger(t *testing.T) {
	for _, mode := range []string{"same", "changed", "replace", "claim", "audit"} {
		t.Run(mode, func(t *testing.T) {
			ctx, db := t.Context(), newSQLiteDB(t)
			cp := chunkStore(t, db)
			first := largeCheckpoint(t, 4)
			if err := cp.SaveNS(ctx, "sid", "", first); err != nil {
				t.Fatal(err)
			}
			next := *first
			if mode != "same" {
				next.Epoch = "save-0005"
			}
			action := "UPDATE [history_cp.chunks] SET body=zeroblob(length(body)) WHERE pos=1;"
			if mode == "replace" {
				action = "INSERT OR REPLACE INTO [history_cp.chunks] SELECT sid,ns,pos,zeroblob(length(body)) FROM [history_cp.chunks] WHERE pos=1;"
			}
			if mode == "audit" {
				action = "INSERT INTO log VALUES(1);"
			}
			chunkExec(t, db, "CREATE TABLE log(i INTEGER); CREATE TRIGGER extra AFTER UPDATE OF payload ON history_cp BEGIN "+action+" END")
			if mode == "audit" {
				if err := cp.SaveNS(ctx, "sid", "", &next); err != nil {
					t.Fatal(err)
				}
				assertCheckpoint(t, cp, "sid", "", &next)
				return
			}
			if mode == "claim" {
				if got, err := cp.ClaimResume(ctx, "sid", "", first, first); got != nil || err == nil {
					t.Fatal("claim accepted altered reused block")
				}
			} else if err := cp.SaveNS(ctx, "sid", "", &next); err == nil {
				t.Fatal("saved an altered reused block")
			}
			assertCheckpoint(t, cp, "sid", "", first)
		})
	}
}

// 正数保留策略在主表为空时没有保留集合，也必须检查旧库中的孤块。
func TestSQLiteCleanupEmptyTableChecksOrphans(t *testing.T) {
	ctx, db := t.Context(), newSQLiteDB(t)
	cp := chunkStore(t, db)
	plain := storage.NewCheckpointer(db, storage.SQLite{}, storage.WithCheckpointerTable("HISTORY_CP"))
	chunkExec(t, db, "INSERT INTO [history_cp.chunks] VALUES('missing','a',0,x'01')")
	for _, writer := range []*storage.Checkpointer{cp, plain} {
		if n, err := writer.Cleanup(ctx, 1); err == nil || n != 0 {
			t.Errorf("accepted orphan: %d %v", n, err)
		}
	}
	chunkExec(t, db, "DELETE FROM [history_cp.chunks]")
	if n, err := cp.Cleanup(ctx, 1); err != nil || n != 0 {
		t.Fatalf("empty retry: %d %v", n, err)
	}
}
