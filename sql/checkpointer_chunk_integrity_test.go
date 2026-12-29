package sql_test

import (
	dbsql "database/sql"
	"errors"
	"path/filepath"
	"testing"

	"crew-go/compose_v2"
	storage "crew-go/sql"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// 主行与块一起放错位置时，正文摘要仍然正确。所有读取路径都要核对槽身份。
func TestSQLiteCheckpointMisplacedSnapshot(t *testing.T) {
	for _, mode := range []string{"plain", "inline", "chunks"} {
		for _, key := range []string{"sid", "ns"} {
			t.Run(mode+"/"+key, func(t *testing.T) {
				ctx, db := t.Context(), newSQLiteDB(t)
				cp := chunkStore(t, db)
				initial := largeCheckpoint(t, 3)
				if mode != "chunks" {
					initial.Channels = nil
				}
				if mode == "plain" {
					cp = storage.NewCheckpointer(db, storage.SQLite{}, storage.WithCheckpointerTable("history_cp"))
				}
				if err := cp.SaveNS(ctx, "sid", "a", initial); err != nil {
					t.Fatal(err)
				}
				before, err := cp.LoadNS(ctx, "sid", "a")
				if err != nil || before == nil {
					t.Fatalf("load original: %v", err)
				}
				sid, ns := "sid", "a"
				if key == "sid" {
					sid = "SID"
				} else {
					ns = "a#2"
				}
				move := func(sid, ns string) {
					t.Helper()
					for _, table := range []string{"history_cp", "[history_cp.chunks]"} {
						if _, err := db.ExecContext(ctx, "UPDATE "+table+" SET sid=?,ns=?", sid, ns); err != nil {
							t.Fatal(err)
						}
					}
				}
				move(sid, ns)
				if got, err := cp.LoadNS(ctx, sid, ns); err == nil || got != nil {
					t.Error("loaded misplaced snapshot")
				}
				if got, err := cp.ListPending(ctx, sid); err == nil || got != nil {
					t.Error("listed misplaced pending snapshot")
				}
				if got, err := cp.LoadAllInSession(ctx, sid); err == nil || got != nil {
					t.Error("listed misplaced snapshot")
				}
				cond := compose_v2.CheckpointDeleteCondition{Expected: []compose_v2.NSCheckpoint{{NS: ns, Checkpoint: before}}}
				if n, err := cp.DeleteSubtree(ctx, sid, ns, cond); err == nil || n != 0 {
					t.Fatalf("deleted misplaced snapshot: %d %v", n, err)
				}
				if got, err := cp.ClaimResume(ctx, sid, ns, before, before); err == nil || got != nil {
					t.Error("claimed misplaced snapshot")
				}
				move("sid", "a")
				assertCheckpoint(t, cp, "sid", "a", initial)
			})
		}
	}
}

func TestSQLiteCheckpointExistingEmptyObjectIsNotNew(t *testing.T) {
	ctx, db := t.Context(), newSQLiteDB(t)
	cp := chunkStore(t, db)
	chunkExec(t, db, "PRAGMA count_changes=ON")
	source := largeCheckpoint(t, 3)
	chunkExec(t, db, "INSERT INTO history_cp(sid,ns,payload) VALUES('sid','a','{}')")
	if got, err := cp.ClaimResume(ctx, "sid", "a", nil, source); err == nil || got != nil {
		t.Fatal("replaced existing empty object")
	}
	var payload string
	if err := db.QueryRow("SELECT payload FROM history_cp WHERE sid='sid' AND ns='a'").Scan(&payload); err != nil || payload != "{}" {
		t.Fatalf("existing slot changed: %v", err)
	}
	got, err := cp.ClaimResume(ctx, "sid", "b", nil, source)
	if err != nil || got == nil || got.Status != compose_v2.CPStatusResuming {
		t.Fatalf("claim empty slot: %v", err)
	}
	assertCheckpoint(t, cp, "sid", "b", got)
	if again, err := cp.ClaimResume(ctx, "sid", "b", nil, source); err == nil || again != nil {
		t.Fatal("second claim succeeded")
	}
	assertCheckpoint(t, cp, "sid", "b", got)
}

func TestSQLiteCheckpointIdentityEncoding(t *testing.T) {
	ctx, db := t.Context(), newSQLiteDB(t)
	cp := chunkStore(t, db)
	const valid = "中\x00\uFFFD"
	const invalid = "bad\xff"
	initial := largeCheckpoint(t, 3)
	initial.GraphID = valid
	if err := cp.SaveNS(ctx, valid, valid, initial); err != nil {
		t.Fatal(err)
	}
	assertCheckpoint(t, cp, valid, valid, initial)
	for _, field := range []string{"sid", "ns", "parent", "graph", "task", "epoch"} {
		t.Run(field, func(t *testing.T) {
			sid, ns := "sid", field
			next := *initial
			switch field {
			case "sid":
				sid = invalid
			case "ns":
				ns = invalid
			case "parent":
				next.ParentNS = invalid
			case "graph":
				next.GraphID = invalid
			case "task":
				next.TaskID = invalid
			case "epoch":
				next.Epoch = invalid
			}
			if err := cp.SaveNS(ctx, sid, ns, &next); err == nil {
				t.Fatal("saved invalid identity")
			}
			// 领取会重新生成世代和跨槽的父路径，只核对最终要落库的字段。
			if field != "parent" && field != "epoch" {
				if got, err := cp.ClaimResume(ctx, sid, ns, nil, &next); err == nil || got != nil {
					t.Error("claimed invalid identity")
				}
			}
			// 非法键会在寻址前被拒绝，不能用查询失败证明占位行不存在。
			badKey := field == "sid" || field == "ns"
			if ok, err := cp.ExistsNS(ctx, sid, ns); ok || (err != nil) != badKey {
				t.Fatalf("lookup: %v %v", ok, err)
			}
			var residual int
			if err := db.QueryRow(`SELECT (SELECT count(*) FROM history_cp WHERE sid<>? OR ns<>?)
				+ (SELECT count(*) FROM [history_cp.chunks] WHERE sid<>? OR ns<>?)`, valid, valid, valid, valid).Scan(&residual); err != nil || residual != 0 {
				t.Fatalf("retained invalid slot: %d %v", residual, err)
			}
		})
	}
	assertCheckpoint(t, cp, valid, valid, initial)
}

func TestSQLiteCheckpointConditionalDeleteDoesNotUpdateSiblings(t *testing.T) {
	ctx, db := t.Context(), newSQLiteDB(t)
	cp := chunkStore(t, db)
	old := largeCheckpoint(t, 3)
	for _, ns := range []string{"a#2", "a@1", "a/b"} {
		if err := cp.SaveNS(ctx, "sid", ns, old); err != nil {
			t.Fatal(err)
		}
	}
	chunkExec(t, db, `CREATE TABLE updates(ns TEXT);
		CREATE TRIGGER audit_status AFTER UPDATE OF status ON history_cp
		BEGIN INSERT INTO updates VALUES(new.ns); END`)
	target, err := cp.LoadNS(ctx, "sid", "a/b")
	if err != nil {
		t.Fatal(err)
	}
	cond := compose_v2.CheckpointDeleteCondition{Expected: []compose_v2.NSCheckpoint{{NS: "a/b", Checkpoint: target}}}
	if n, err := cp.DeleteSubtree(ctx, "sid", "a", cond); err != nil || n != 1 {
		t.Fatalf("delete: %d %v", n, err)
	}
	if n, err := cp.DeleteSubtree(ctx, "sid", "a", compose_v2.CheckpointDeleteCondition{}); err != nil || n != 0 {
		t.Fatalf("empty delete: %d %v", n, err)
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM updates").Scan(&n); err != nil || n != 0 {
		t.Errorf("unexpected status updates: %d %v", n, err)
	}
	assertCheckpoint(t, cp, "sid", "a#2", old)
	assertCheckpoint(t, cp, "sid", "a@1", old)
}

func TestSQLiteCheckpointConditionalDeleteTakesWriteLock(t *testing.T) {
	// 使用默认延迟事务。空子树没有需要删除的行，只有核对前的锁定语句会争写锁。
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "slots.db")
	db, err := dbsql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cp := chunkStore(t, db)
	peer := openBackgroundSQLite(t, path)
	defer peer.Close()
	writer, err := peer.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writer.Rollback() }() // 测试失败时也释放写锁。
	cond := compose_v2.CheckpointDeleteCondition{}
	var busy *sqlite.Error
	if n, err := cp.DeleteSubtree(ctx, "sid", "a", cond); n != 0 || !errors.As(err, &busy) || busy.Code() != sqlite3.SQLITE_BUSY {
		t.Fatalf("expected busy writer: %d %v", n, err)
	}
	if err := writer.Rollback(); err != nil {
		t.Fatal(err)
	}
	if n, err := cp.DeleteSubtree(ctx, "sid", "a", cond); err != nil || n != 0 {
		t.Fatalf("retry: %d %v", n, err)
	}
}

func TestChunkCommitChecksFinalSnapshot(t *testing.T) {
	for _, tc := range []struct{ name, event, action string }{
		{"body", "UPDATE OF body ON [history_cp.chunks]", "UPDATE [history_cp.chunks] SET body=substr(NEW.body,1,10) WHERE sid=NEW.sid AND ns=NEW.ns AND pos=NEW.pos"},
		{"claim", "UPDATE OF payload ON history_cp", "DELETE FROM [history_cp.chunks] WHERE pos=0"},
		{"unchanged", "UPDATE OF payload ON history_cp", "DELETE FROM [history_cp.chunks] WHERE pos=1"},
		{"metadata", "UPDATE OF payload ON history_cp", "UPDATE history_cp SET status=0 WHERE sid=NEW.sid AND ns=NEW.ns"},
		{"inline", "UPDATE OF payload ON history_cp", "INSERT INTO [history_cp.chunks] VALUES(NEW.sid,NEW.ns,0,x'01')"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, db := t.Context(), newSQLiteDB(t)
			cp := chunkStore(t, db)
			old, next := largeCheckpoint(t, 3), largeCheckpoint(t, 5)
			if tc.name == "unchanged" {
				next = old
			}
			if tc.name == "inline" {
				next = &compose_v2.Checkpoint{GraphID: old.GraphID}
			}
			if err := cp.SaveNS(ctx, "sid", "", old); err != nil {
				t.Fatal(err)
			}
			chunkExec(t, db, "CREATE TRIGGER change_after_write AFTER "+tc.event+" BEGIN "+tc.action+"; END")
			if tc.name == "claim" {
				if claimed, err := cp.ClaimResume(ctx, "sid", "", old, old); err == nil || claimed != nil {
					t.Error("returned an invalid claim")
				}
			} else if err := cp.SaveNS(ctx, "sid", "", next); err == nil {
				t.Error("reported success after trigger changed snapshot")
			}
			assertCheckpoint(t, cp, "sid", "", old)
			chunkExec(t, db, "DROP TRIGGER change_after_write")
			if tc.name == "claim" {
				claimed, err := cp.ClaimResume(ctx, "sid", "", old, old)
				if err != nil || claimed == nil {
					t.Fatalf("retry: %v", err)
				}
				next = claimed
			} else if err := cp.SaveNS(ctx, "sid", "", next); err != nil {
				t.Fatal(err)
			}
			assertCheckpoint(t, cp, "sid", "", next)
		})
	}
}
