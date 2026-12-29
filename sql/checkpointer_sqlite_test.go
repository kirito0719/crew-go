package sql_test

import (
	"context"
	dbsql "database/sql"
	"database/sql/driver"
	"errors"
	"maps"
	"strings"
	"testing"
	"time"

	"crew-go/compose_v2"
	storage "crew-go/sql"

	"modernc.org/sqlite"
)

// 用独立驱动模拟增量 BLOB 写未计入 total_changes，避免修改进程共用的 SQLite 函数。
type chunkTestConnector struct{ d *sqlite.Driver }

func (c chunkTestConnector) Connect(context.Context) (driver.Conn, error) {
	return c.d.Open(":memory:")
}

func (c chunkTestConnector) Driver() driver.Driver { return c.d }

func TestSQLiteChunkUncountedWrite(t *testing.T) {
	ctx := t.Context()
	d := &sqlite.Driver{}
	var published int64
	d.MustRegisterScalarFunction("total_changes", 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
		return published, nil
	})
	d.MustRegisterScalarFunction("record_publish", 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
		published++
		return published, nil
	})
	db := dbsql.OpenDB(chunkTestConnector{d})
	defer db.Close()
	db.SetMaxOpenConns(1)
	cp := chunkStore(t, db)
	first := largeCheckpoint(t, 4)
	if err := cp.SaveNS(ctx, "sid", "", first); err != nil {
		t.Fatal(err)
	}
	// 同档重存只需更新主行。保留块的位置和长度，单独验证它的字节有没有被改写。
	chunkExec(t, db, `CREATE TEMP TRIGGER change_body AFTER UPDATE OF payload ON history_cp BEGIN
		UPDATE [history_cp.chunks] SET body=zeroblob(length(body)) WHERE pos=1;
		SELECT record_publish();
	END`)
	if err := cp.SaveNS(ctx, "sid", "", first); err == nil || published != 1 {
		t.Fatalf("uncounted write: published=%d err=%v", published, err)
	}
	assertCheckpoint(t, cp, "sid", "", first)
	chunkExec(t, db, "DROP TRIGGER change_body")
	if err := cp.SaveNS(ctx, "sid", "", first); err != nil {
		t.Fatal(err)
	}
	assertCheckpoint(t, cp, "sid", "", first)
}

// 预分配只影响拼接成本。超过 8 MiB 后仍要读到尾部，并按槽重置拼接状态。
func TestSQLiteChunkReadBeyondCapacityHint(t *testing.T) {
	ctx, db := t.Context(), newSQLiteDB(t)
	cp := chunkStore(t, db)
	node := compose_v2.NodeID(strings.Repeat("x", 8<<20) + "end")
	first := &compose_v2.Checkpoint{NodeVisits: map[compose_v2.NodeID]int{node: 3}}
	if err := cp.SaveNS(ctx, "sid", "a", first); err != nil {
		t.Fatal(err)
	}
	if err := cp.SaveNS(ctx, "sid", "b", &compose_v2.Checkpoint{GraphID: "small"}); err != nil {
		t.Fatal(err)
	}
	all, err := cp.LoadAllInSession(ctx, "sid")
	if err != nil || len(all) != 2 || all[0].NS != "a" || !maps.Equal(all[0].Checkpoint.NodeVisits, first.NodeVisits) ||
		all[1].NS != "b" || all[1].Checkpoint.GraphID != "small" {
		t.Fatalf("mixed slots beyond capacity hint: count=%d err=%v", len(all), err)
	}
}

func TestSQLiteCheckpointRejectsBlobNamespace(t *testing.T) {
	for _, mode := range []string{"plain", "inline", "chunks"} {
		t.Run(mode, func(t *testing.T) {
			ctx, db := t.Context(), newSQLiteDB(t)
			cp := chunkStore(t, db)
			if mode == "plain" {
				cp = storage.NewCheckpointer(db, storage.SQLite{}, storage.WithCheckpointerTable("history_cp"))
			}
			first := &compose_v2.Checkpoint{Status: compose_v2.CPStatusPending, GraphID: "first"}
			if mode == "chunks" {
				first = largeCheckpoint(t, 3)
			}
			for _, ns := range []string{"a", "a#2"} {
				if err := cp.SaveNS(ctx, "sid", ns, first); err != nil {
					t.Fatal(err)
				}
			}
			// SQLite 允许 TEXT 和 BLOB 以相同字节同时占用主键，后者不能合并到前者。
			chunkExec(t, db, `INSERT INTO history_cp
				SELECT sid,CAST(ns AS BLOB),parent_ns,status,schema_ver,graph_id,created_at,payload
				FROM history_cp WHERE ns='a#2'`)
			if got, err := cp.LoadAllInSession(ctx, "sid"); err == nil || got != nil {
				t.Error("listed malformed slot")
			}
			if got, err := cp.ListPending(ctx, "sid"); err == nil || got != nil {
				t.Error("listed malformed pending slot")
			}
			assertCheckpoint(t, cp, "sid", "a#2", first)
			original, err := cp.LoadNS(ctx, "sid", "a")
			if err != nil || original == nil {
				t.Fatalf("load valid slot: %v", err)
			}
			cond := compose_v2.CheckpointDeleteCondition{Expected: []compose_v2.NSCheckpoint{{NS: "a", Checkpoint: original}}}
			if n, err := cp.DeleteSubtree(ctx, "sid", "a", cond); err != nil || n != 1 {
				t.Fatalf("delete valid subtree: %d %v", n, err)
			}
			assertCheckpoint(t, cp, "sid", "a#2", first)
		})
	}
}

func TestSQLiteCheckpointCleanupRejectsBlobSession(t *testing.T) {
	ctx, db := t.Context(), newSQLiteDB(t)
	cp := chunkStore(t, db)
	first := largeCheckpoint(t, 3)
	if err := cp.SaveNS(ctx, "sid", "", first); err != nil {
		t.Fatal(err)
	}
	chunkExec(t, db, `INSERT INTO history_cp
		SELECT CAST(sid AS BLOB),ns,parent_ns,status,schema_ver,graph_id,created_at+1,payload FROM history_cp`)
	if n, err := cp.Cleanup(ctx, 1); err == nil || n != 0 {
		t.Errorf("deleted a retained slot: %d %v", n, err)
	}
	assertCheckpoint(t, cp, "sid", "", first)
	if n, err := cp.Cleanup(ctx, 0); err != nil || n != 2 {
		t.Fatalf("clear both rows: %d %v", n, err)
	}
}

func TestSQLiteCheckpointRejectsLossyStoredKeys(t *testing.T) {
	for _, encoding := range []string{"UTF-16le", "UTF-16be"} {
		for _, tc := range []struct{ key, le, be string }{
			{"a\U00010062", "610000D862E0", "0061D800E062"},
			{"a\uFFFD", "6100FEFF", "0061FFFE"},
			{"a\uFFFD", "6100FFFF", "0061FFFF"},
		} {
			t.Run(encoding+"/"+tc.le, func(t *testing.T) {
				ctx, db := t.Context(), newSQLiteDB(t)
				chunkExec(t, db, "PRAGMA encoding='"+encoding+"'")
				cp := chunkStore(t, db)
				// 覆盖读取时折叠的代理对，以及回绑时才转成替换字符的非字符。
				key, bad := tc.key, tc.le
				if encoding == "UTF-16be" {
					bad = tc.be
				}
				first := &compose_v2.Checkpoint{GraphID: "first", Status: compose_v2.CPStatusPending}
				if err := cp.SaveNS(ctx, key, key, first); err != nil {
					t.Fatal(err)
				}
				chunkExec(t, db, `INSERT INTO history_cp
				SELECT sid,CAST(x'`+bad+`' AS TEXT),parent_ns,status,schema_ver,graph_id,created_at,payload FROM history_cp`)
				if got, err := cp.LoadAllInSession(ctx, key); err == nil || got != nil {
					t.Error("merged a lossy namespace")
				}
				chunkExec(t, db, `DELETE FROM history_cp WHERE CAST(ns AS BLOB)=x'`+bad+`';
				INSERT INTO history_cp SELECT CAST(x'`+bad+`' AS TEXT),ns,parent_ns,status,schema_ver,graph_id,created_at+1,payload FROM history_cp`)
				if n, err := cp.Cleanup(ctx, 1); err == nil || n != 0 {
					t.Errorf("misidentified retained session: %d %v", n, err)
				}
				chunkExec(t, db, `DELETE FROM history_cp WHERE CAST(sid AS BLOB)=x'`+bad+`'`)
				if n, err := cp.Cleanup(ctx, 1); err != nil || n != 0 {
					t.Fatalf("valid retained session: %d %v", n, err)
				}
				if slots, err := cp.ListPending(ctx, key); err != nil || len(slots) != 1 || slots[0].NS != key {
					t.Fatalf("valid namespace: %v %v", slots, err)
				}
			})
		}
	}
}

func TestSQLitePlainCheckpointConfirmsPublish(t *testing.T) {
	ctx, db := t.Context(), newSQLiteDB(t)
	cp := storage.NewCheckpointer(db, storage.SQLite{}, storage.WithCheckpointerTable("history_cp"))
	if err := cp.Setup(ctx); err != nil {
		t.Fatal(err)
	}
	first := largeCheckpoint(t, 3)
	if err := cp.SaveNS(ctx, "sid", "", first); err != nil {
		t.Fatal(err)
	}
	chunkExec(t, db, `CREATE TRIGGER change_row AFTER UPDATE OF payload ON history_cp BEGIN
		UPDATE history_cp SET payload='{}' WHERE rowid=NEW.rowid;
	END`)
	if err := cp.SaveNS(ctx, "sid", "", first); err == nil {
		t.Fatal("saved changed inline payload")
	}
	assertCheckpoint(t, cp, "sid", "", first)
	if got, err := cp.ClaimResume(ctx, "sid", "", first, first); err == nil || got != nil {
		t.Fatal("claimed changed inline payload")
	}
	assertCheckpoint(t, cp, "sid", "", first)
}

func TestSQLiteExistingCheckpointDoesNotInsert(t *testing.T) {
	ctx, db := t.Context(), newSQLiteDB(t)
	cp := chunkStore(t, db)
	first := largeCheckpoint(t, 3)
	if err := cp.SaveNS(ctx, "sid", "", first); err != nil {
		t.Fatal(err)
	}
	other := *first
	other.GraphID = "other"
	chunkExec(t, db, `CREATE TRIGGER before_slot BEFORE INSERT ON history_cp BEGIN
		DELETE FROM history_cp WHERE sid=NEW.sid AND ns=NEW.ns;
	END`)
	if err := cp.SaveNS(ctx, "sid", "", &other); !errors.Is(err, compose_v2.ErrGraphIDConflict) {
		t.Errorf("graph conflict lost: %v", err)
	}
	if got, err := cp.ClaimResume(ctx, "sid", "", nil, &other); !errors.Is(err, compose_v2.ErrCheckpointStale) || got != nil {
		t.Errorf("existing checkpoint claimed as new: %v", err)
	}
	assertCheckpoint(t, cp, "sid", "", first)
	if err := cp.SaveNS(ctx, "sid", "new", &other); err != nil {
		t.Fatal(err)
	}
	assertCheckpoint(t, cp, "sid", "new", &other)
}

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
