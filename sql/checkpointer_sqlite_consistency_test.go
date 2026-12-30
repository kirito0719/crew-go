package sql_test

import (
	dbsql "database/sql"
	"database/sql/driver"
	"strings"
	"testing"

	"crew-go/compose_v2"
	storage "crew-go/sql"
	"modernc.org/sqlite"
)

// 容量提示取不到时仍按实际块拼接。目标槽的损坏不能因此被放过。
func TestSQLiteChunkOptionalSize(t *testing.T) {
	d := &sqlite.Driver{}
	d.MustRegisterScalarFunction("length", 1, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
		return nil, nil
	})
	db := dbsql.OpenDB(chunkTestConnector{d})
	defer db.Close()
	db.SetMaxOpenConns(1)
	cp, ctx := chunkStore(t, db), t.Context()
	first := largeCheckpoint(t, 4)
	if err := cp.SaveNS(ctx, "sid", "", first); err != nil {
		t.Fatal(err)
	}
	assertCheckpoint(t, cp, "sid", "", first)
	chunkExec(t, db, "DELETE FROM [history_cp.chunks] WHERE pos=1")
	if got, err := cp.LoadNS(ctx, "sid", ""); got != nil || err == nil {
		t.Fatal("accepted an incomplete snapshot")
	}
}

func TestSQLiteChunkMissingSizeInSibling(t *testing.T) {
	ctx, db := t.Context(), newSQLiteDB(t)
	// 旧库中异常的可空列。损坏槽的长度总和为 NULL。
	chunkExec(t, db, `CREATE TABLE [history_cp.chunks](sid TEXT NOT NULL,ns TEXT NOT NULL,
		pos INTEGER NOT NULL,body BLOB,PRIMARY KEY(sid,ns,pos))`)
	cp := chunkStore(t, db)
	first := largeCheckpoint(t, 3)
	for _, ns := range []string{"a", "a#2"} {
		if err := cp.SaveNS(ctx, "sid", ns, first); err != nil {
			t.Fatal(err)
		}
	}
	chunkExec(t, db, "UPDATE [history_cp.chunks] SET body=NULL WHERE ns='a#2'")
	original, err := cp.LoadNS(ctx, "sid", "a")
	if err != nil || original == nil {
		t.Fatalf("load target: %v", err)
	}
	cond := compose_v2.CheckpointDeleteCondition{Expected: []compose_v2.NSCheckpoint{{NS: "a", Checkpoint: original}}}
	if n, err := cp.DeleteSubtree(ctx, "sid", "a", cond); err != nil || n != 1 {
		t.Fatalf("delete target: %d %v", n, err)
	}
	if ok, err := cp.ExistsNS(ctx, "sid", "a#2"); err != nil || !ok {
		t.Fatalf("missing sibling: %v", err)
	}
	if all, err := cp.LoadAllInSession(ctx, "sid"); err == nil || all != nil {
		t.Fatal("accepted null bodies")
	}
}

// 同一段 UTF-8 用 TEXT 写入时，驱动可能在读取时还原相同字节，掩盖存储类型和编码变化。
func TestSQLiteChunkBodyStorageClass(t *testing.T) {
	for _, encoding := range []string{"UTF-8", "UTF-16le", "UTF-16be"} {
		t.Run(encoding, func(t *testing.T) {
			ctx, db := t.Context(), newSQLiteDB(t)
			chunkExec(t, db, "PRAGMA encoding='"+encoding+"'")
			cp := chunkStore(t, db)
			first := largeCheckpoint(t, 4)
			if err := cp.SaveNS(ctx, "sid", "", first); err != nil {
				t.Fatal(err)
			}
			var body []byte
			if err := db.QueryRow("SELECT body FROM [history_cp.chunks] WHERE pos=1").Scan(&body); err != nil {
				t.Fatal(err)
			}
			chunkExec(t, db, "CREATE TABLE sample(body TEXT)")
			if _, err := db.Exec("INSERT INTO sample VALUES(?)", string(body)); err != nil {
				t.Fatal(err)
			}
			const replace = "UPDATE [history_cp.chunks] SET body=(SELECT body FROM sample) WHERE pos=1"
			chunkExec(t, db, "CREATE TRIGGER change_type AFTER UPDATE OF payload ON history_cp BEGIN "+replace+"; END")
			if err := cp.SaveNS(ctx, "sid", "", first); err == nil {
				t.Error("accepted text block on save")
			}
			assertCheckpoint(t, cp, "sid", "", first)
			if got, err := cp.ClaimResume(ctx, "sid", "", first, first); got != nil || err == nil {
				t.Fatal("accepted text block on claim")
			}
			assertCheckpoint(t, cp, "sid", "", first)
			chunkExec(t, db, "DROP TRIGGER change_type; "+replace)
			if got, err := cp.LoadNS(ctx, "sid", ""); got != nil || err == nil {
				t.Error("loaded text block")
			}
			if err := cp.SaveNS(ctx, "sid", "", first); err != nil {
				t.Fatal(err)
			}
			var typ string
			if err := db.QueryRow("SELECT typeof(body) FROM [history_cp.chunks] WHERE pos=1").Scan(&typ); err != nil || typ != "blob" {
				t.Fatalf("unrepaired block: %s %v", typ, err)
			}
			assertCheckpoint(t, cp, "sid", "", first)
		})
	}
}

func TestSQLiteCheckpointStoredGraphKey(t *testing.T) {
	for _, expr := range []string{"x''", "CAST(x'610000D862E0' AS TEXT)"} {
		t.Run(expr, func(t *testing.T) {
			ctx, db := t.Context(), newSQLiteDB(t)
			chunkExec(t, db, "PRAGMA encoding='UTF-16le'")
			cp := chunkStore(t, db)
			first := largeCheckpoint(t, 3)
			if err := cp.SaveNS(ctx, "sid", "", first); err != nil {
				t.Fatal(err)
			}
			chunkExec(t, db, "UPDATE history_cp SET graph_id="+expr)
			other := *first
			other.GraphID = "a\U00010062"
			if err := cp.SaveNS(ctx, "sid", "", &other); err == nil {
				t.Fatal("replaced a slot with a malformed graph key")
			}
			chunkExec(t, db, "UPDATE history_cp SET graph_id='profile'")
			assertCheckpoint(t, cp, "sid", "", first)
		})
	}
}

func TestSQLiteCheckpointMetadataMismatch(t *testing.T) {
	for _, mode := range []string{"plain", "inline", "chunked"} {
		t.Run(mode, func(t *testing.T) {
			ctx, db := t.Context(), newSQLiteDB(t)
			cp := chunkStore(t, db)
			if mode == "plain" {
				cp = storage.NewCheckpointer(db, storage.SQLite{}, storage.WithCheckpointerTable("history_cp"))
			}
			first := largeCheckpoint(t, 3)
			if mode != "chunked" {
				first.Channels = nil
			}
			if err := cp.SaveNS(ctx, "sid", "", first); err != nil {
				t.Fatal(err)
			}
			chunkExec(t, db, "UPDATE history_cp SET graph_id='other'")
			if got, err := cp.LoadNS(ctx, "sid", ""); got != nil || err == nil {
				t.Error("read inconsistent graph identity")
			}
			if got, err := cp.ClaimResume(ctx, "sid", "", first, first); got != nil || err == nil {
				t.Fatal("claimed inconsistent graph identity")
			}
			chunkExec(t, db, "UPDATE history_cp SET graph_id='profile'")
			assertCheckpoint(t, cp, "sid", "", first)
			first.Status = compose_v2.CPStatusFailed
			if err := cp.SaveNS(ctx, "sid", "", first); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("UPDATE history_cp SET status=?", int(compose_v2.CPStatusPending)); err != nil {
				t.Fatal(err)
			}
			if got, err := cp.ListPending(ctx, "sid"); got != nil || err == nil {
				t.Fatal("listed failed checkpoint as pending")
			}
		})
	}
}

// 同一段损坏的 UTF-16 存在多种可读表示，不能只比较转成 Go 字符串后的父路径。
func TestSQLiteCheckpointStoredParent(t *testing.T) {
	for _, tc := range []struct{ encoding, bad string }{
		{"UTF-16le", "610000D862E0"},
		{"UTF-16be", "0061D800E062"},
	} {
		t.Run(tc.encoding, func(t *testing.T) {
			ctx, db := t.Context(), newSQLiteDB(t)
			chunkExec(t, db, "PRAGMA encoding='"+tc.encoding+"'")
			cp := chunkStore(t, db)
			const ns = "a\U00010062/child"
			first := largeCheckpoint(t, 3)
			if err := cp.SaveNS(ctx, "sid", ns, first); err != nil {
				t.Fatal(err)
			}
			assertCheckpoint(t, cp, "sid", ns, first)
			chunkExec(t, db, "UPDATE history_cp SET parent_ns=CAST(x'"+tc.bad+"' AS TEXT)")
			if got, err := cp.LoadNS(ctx, "sid", ns); got != nil || err == nil {
				t.Fatal("accepted a lossy stored parent")
			}
		})
	}
}

func TestSQLiteCheckpointNullableSibling(t *testing.T) {
	for _, field := range []string{"graph_id", "payload"} {
		t.Run(field, func(t *testing.T) {
			ctx, db := t.Context(), newSQLiteDB(t)
			chunkExec(t, db, `CREATE TABLE history_cp(
				sid TEXT, ns TEXT, parent_ns TEXT, status INTEGER, schema_ver INTEGER,
				graph_id TEXT, created_at INTEGER, payload TEXT, PRIMARY KEY(sid,ns))`)
			cp := chunkStore(t, db)
			first := largeCheckpoint(t, 3)
			if err := cp.SaveNS(ctx, "sid", "a#2", first); err != nil {
				t.Fatal(err)
			}
			chunkExec(t, db, "UPDATE history_cp SET "+field+"=NULL")
			if n, err := cp.DeleteSubtree(ctx, "sid", "a", compose_v2.CheckpointDeleteCondition{}); err != nil || n != 0 {
				t.Fatalf("corrupt sibling blocked empty subtree: %d %v", n, err)
			}
			if got, err := cp.LoadAllInSession(ctx, "sid"); got != nil || err == nil {
				t.Fatal("accepted null checkpoint column")
			}
		})
	}
}

func TestSQLiteCheckpointNullBlockPosition(t *testing.T) {
	ctx, db := t.Context(), newSQLiteDB(t)
	chunkExec(t, db, `CREATE TABLE [history_cp.chunks](sid TEXT NOT NULL,ns TEXT NOT NULL,
		pos INTEGER,body BLOB NOT NULL,PRIMARY KEY(sid,ns,pos))`)
	cp := chunkStore(t, db)
	for _, first := range []*compose_v2.Checkpoint{{GraphID: "profile"}, largeCheckpoint(t, 4)} {
		if err := cp.SaveNS(ctx, "sid", "", first); err != nil {
			t.Fatal(err)
		}
		chunkExec(t, db, "INSERT INTO [history_cp.chunks] VALUES('sid','',NULL,x'01')")
		if got, err := cp.LoadNS(ctx, "sid", ""); got != nil || err == nil {
			t.Error("treated a block with no position as an empty join")
		}
		if err := cp.SaveNS(ctx, "sid", "", first); err != nil {
			t.Fatal(err)
		}
		assertCheckpoint(t, cp, "sid", "", first)
	}
}

func TestSQLiteCheckpointNonTextPayload(t *testing.T) {
	ctx, db := t.Context(), newSQLiteDB(t)
	cp := chunkStore(t, db)
	// 只改变主行类型。正常的整档回收触发器会把 BLOB 指针当作整档并清空分块。
	chunkExec(t, db, "DROP TRIGGER [history_cp.chunks_inline]")
	for _, first := range []*compose_v2.Checkpoint{{GraphID: "profile"}, largeCheckpoint(t, 4)} {
		if err := cp.SaveNS(ctx, "sid", "", first); err != nil {
			t.Fatal(err)
		}
		chunkExec(t, db, "UPDATE history_cp SET payload=CAST(payload AS BLOB)")
		if got, err := cp.LoadNS(ctx, "sid", ""); got != nil || err == nil {
			t.Error("loaded non-text payload")
		}
		chunkExec(t, db, "UPDATE history_cp SET payload=CAST(payload AS TEXT)")
		assertCheckpoint(t, cp, "sid", "", first)
	}
}

// SQLite 允许 REAL 与 INTEGER 的相等比较。自管表如果改变了实际存储类型，
// 写入也必须拒绝，不能发布一份连当前读者都无法接受的档。
func TestSQLiteCheckpointNumericStorage(t *testing.T) {
	for _, field := range []string{"status", "schema_ver", "created_at"} {
		t.Run(field, func(t *testing.T) {
			ctx, db := t.Context(), newSQLiteDB(t)
			const schema = `CREATE TABLE history_cp(sid TEXT,ns TEXT,parent_ns TEXT,status INTEGER,
				schema_ver INTEGER,graph_id TEXT,created_at INTEGER,payload TEXT,PRIMARY KEY(sid,ns))`
			chunkExec(t, db, strings.Replace(schema, field+" INTEGER", field+" REAL", 1))
			cp := chunkStore(t, db)
			first := largeCheckpoint(t, 4)
			if err := cp.SaveNS(ctx, "sid", "", first); err == nil {
				got, loadErr := cp.LoadNS(ctx, "sid", "")
				t.Fatalf("saved non-integer %s: readable=%t err=%v", field, got != nil, loadErr)
			}
			if ok, err := cp.ExistsNS(ctx, "sid", ""); ok || err != nil {
				t.Fatalf("retained failed save: %v", err)
			}
			if got, err := cp.ClaimResume(ctx, "sid", "", nil, first); err == nil || got != nil {
				t.Fatal("claimed a slot with invalid numeric storage")
			}
			var blocks int
			if err := db.QueryRow("SELECT count(*) FROM [history_cp.chunks]").Scan(&blocks); err != nil || blocks != 0 {
				t.Fatalf("retained %d blocks: %v", blocks, err)
			}
		})
	}
}

func TestSQLiteCheckpointBinaryVerification(t *testing.T) {
	ctx, db := t.Context(), newSQLiteDB(t)
	chunkExec(t, db, `CREATE TABLE history_cp(sid TEXT,ns TEXT,parent_ns TEXT,status INTEGER,
		schema_ver INTEGER,graph_id TEXT COLLATE NOCASE,created_at INTEGER,payload TEXT,PRIMARY KEY(sid,ns))`)
	cp := chunkStore(t, db)
	first := largeCheckpoint(t, 4)
	if err := cp.SaveNS(ctx, "sid", "", first); err != nil {
		t.Fatal(err)
	}
	chunkExec(t, db, `CREATE TRIGGER alter_case AFTER UPDATE OF payload ON history_cp BEGIN
		UPDATE history_cp SET graph_id=upper(graph_id) WHERE rowid=NEW.rowid;
	END`)
	if err := cp.SaveNS(ctx, "sid", "", first); err == nil {
		t.Fatal("accepted graph ID with different case")
	}
	assertCheckpoint(t, cp, "sid", "", first)
}

func TestSQLiteCheckpointExactLookup(t *testing.T) {
	ctx, db := t.Context(), newSQLiteDB(t)
	chunkExec(t, db, `CREATE TABLE history_cp(sid TEXT,ns TEXT COLLATE NOCASE,parent_ns TEXT,status INTEGER,
		schema_ver INTEGER,graph_id TEXT,created_at INTEGER,payload TEXT,PRIMARY KEY(sid,ns))`)
	chunked := chunkStore(t, db)
	plain := storage.NewCheckpointer(db, storage.SQLite{}, storage.WithCheckpointerTable("history_cp"))
	first := &compose_v2.Checkpoint{GraphID: "g"}
	if err := plain.SaveNS(ctx, "sid", "A", first); err != nil {
		t.Fatal(err)
	}
	for _, cp := range []*storage.Checkpointer{plain, chunked} {
		if got, err := cp.LoadNS(ctx, "sid", "a"); got != nil || err != nil {
			t.Errorf("wrong namespace matched: got=%v err=%v", got != nil, err)
		}
		if ok, err := cp.ExistsNS(ctx, "sid", "a"); ok || err != nil {
			t.Errorf("wrong namespace exists: %t %v", ok, err)
		}
		assertCheckpoint(t, cp, "sid", "A", first)
	}
}

// 驱动可对声明为时间的列自动转换。存档仍按 SQLite 实际存储的纳秒整数核对。
func TestSQLiteCheckpointTimestampProjection(t *testing.T) {
	ctx := t.Context()
	db, err := dbsql.Open("sqlite", "file::memory:?_inttotime=1")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	chunkExec(t, db, `CREATE TABLE history_cp(sid TEXT,ns TEXT,parent_ns TEXT,status INTEGER,
		schema_ver INTEGER,graph_id TEXT,created_at TIMESTAMP,payload TEXT,PRIMARY KEY(sid,ns))`)
	cp := chunkStore(t, db)
	first := largeCheckpoint(t, 4)
	first.CreatedAt = 12345
	if err := cp.SaveNS(ctx, "sid", "a", first); err != nil {
		t.Fatal(err)
	}
	assertCheckpoint(t, cp, "sid", "a", first)
}
