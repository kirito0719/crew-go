package sql_test

import (
	"context"
	dbsql "database/sql"
	"errors"
	"testing"
	"time"

	"crew-go/compose_v2"
	storage "crew-go/sql"
)

func chunkExec(t *testing.T, db *dbsql.DB, q string) {
	t.Helper()
	if _, err := db.ExecContext(t.Context(), q); err != nil {
		t.Fatal(err)
	}
}

func TestChunkCommitRejectsSkippedWrite(t *testing.T) {
	for _, tc := range []struct{ name, event string }{
		{"publish", "UPDATE OF payload ON history_cp"},
		{"claim", "UPDATE OF payload ON history_cp"},
		{"insert", "INSERT ON [history_cp.chunks]"},
		{"replace", "UPDATE OF body ON [history_cp.chunks]"},
		{"tail", "DELETE ON [history_cp.chunks]"},
		{"inline", "DELETE ON [history_cp.chunks]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, db := t.Context(), newSQLiteDB(t)
			cp := chunkStore(t, db)
			initial, next := largeCheckpoint(t, 4), largeCheckpoint(t, 6)
			if tc.name == "tail" {
				initial, next = next, initial
			}
			if tc.name == "inline" {
				next = &compose_v2.Checkpoint{GraphID: initial.GraphID}
			}
			if err := cp.SaveNS(ctx, "sid", "", initial); err != nil {
				t.Fatal(err)
			}
			chunkExec(t, db, "CREATE TRIGGER skip BEFORE "+tc.event+" BEGIN SELECT RAISE(IGNORE); END")
			var err error
			if tc.name == "claim" {
				var got *compose_v2.Checkpoint
				got, err = cp.ClaimResume(ctx, "sid", "", initial, initial)
				if got != nil {
					t.Error("returned an uncommitted claim")
				}
			} else {
				err = cp.SaveNS(ctx, "sid", "", next)
			}
			if err == nil {
				t.Error("silently skipped mutation reported success")
			}
			assertCheckpoint(t, cp, "sid", "", initial)
			chunkExec(t, db, "DROP TRIGGER skip")
			if err := cp.SaveNS(ctx, "sid", "", next); err != nil {
				t.Fatal(err)
			}
			assertCheckpoint(t, cp, "sid", "", next)
		})
	}
}

func TestChunkCommitRejectsSkippedDelete(t *testing.T) {
	for _, tc := range []struct {
		name, table, action string
		plain, cleanup      bool
	}{
		{"chunk", "[history_cp.chunks]", "IGNORE", false, false},
		{"main", "history_cp", "IGNORE", false, false},
		{"cleanup", "[history_cp.chunks]", "IGNORE", false, true},
		{"cleanup-main", "history_cp", "IGNORE", false, true},
		{"plain", "[history_cp.chunks]", "FAIL,'partial'", true, false},
		{"plain-cleanup", "[history_cp.chunks]", "FAIL,'partial'", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, db := t.Context(), newSQLiteDB(t)
			cp := chunkStore(t, db)
			initial := largeCheckpoint(t, 3)
			if err := cp.SaveNS(ctx, "sid", "", initial); err != nil {
				t.Fatal(err)
			}
			writer := cp
			if tc.plain {
				writer = storage.NewCheckpointer(db, storage.SQLite{}, storage.WithCheckpointerTable("history_cp"))
			}
			chunkExec(t, db, "CREATE TRIGGER skip BEFORE DELETE ON "+tc.table+" WHEN OLD.sid='sid' BEGIN SELECT RAISE("+tc.action+"); END")
			var n int32
			var err error
			if tc.cleanup {
				n, err = writer.Cleanup(ctx, 0)
			} else {
				n, err = writer.DeleteSubtree(ctx, "sid", "")
			}
			if err == nil || n != 0 {
				t.Errorf("delete returned n=%d err=%v", n, err)
			}
			assertCheckpoint(t, cp, "sid", "", initial)
			chunkExec(t, db, "DROP TRIGGER skip")
			if n, err := writer.Cleanup(ctx, 0); err != nil || n != 1 {
				t.Fatalf("retry: %d %v", n, err)
			}
		})
	}
}

func TestChunkCommitInlineReplacesOrphans(t *testing.T) {
	ctx, db := t.Context(), newSQLiteDB(t)
	cp := chunkStore(t, db)
	if err := cp.SaveNS(ctx, "sid", "", largeCheckpoint(t, 3)); err != nil {
		t.Fatal(err)
	}
	chunkExec(t, db, "DROP TABLE history_cp")
	cp = chunkStore(t, db)
	small := &compose_v2.Checkpoint{CreatedAt: 17}
	if err := cp.SaveNS(ctx, "sid", "", small); err != nil {
		t.Fatal(err)
	}
	assertCheckpoint(t, cp, "sid", "", small)
}

func TestChunkCommitIgnoresCorruptSiblingOnly(t *testing.T) {
	for _, mode := range []string{"conditional", "graph", "descendant"} {
		t.Run(mode, func(t *testing.T) {
			ctx, db := t.Context(), newSQLiteDB(t)
			cp := chunkStore(t, db)
			corrupt := "a#2"
			if mode == "descendant" {
				corrupt = "a/b"
			}
			if err := cp.SaveNS(ctx, "sid", corrupt, largeCheckpoint(t, 3)); err != nil {
				t.Fatal(err)
			}
			chunkExec(t, db, "DELETE FROM [history_cp.chunks] WHERE pos=0")
			if all, err := cp.LoadAllInSession(ctx, "sid"); err == nil || all != nil {
				t.Fatal("full read accepted corrupt slot")
			}
			if mode == "conditional" {
				if err := cp.SaveNS(ctx, "sid", "a", largeCheckpoint(t, 3)); err != nil {
					t.Fatal(err)
				}
				before, err := cp.LoadNS(ctx, "sid", "a")
				if err != nil {
					t.Fatal(err)
				}
				cond := compose_v2.CheckpointDeleteCondition{Expected: []compose_v2.NSCheckpoint{{NS: "a", Checkpoint: before}}}
				if n, err := cp.DeleteSubtree(ctx, "sid", "a", cond); err != nil || n != 1 {
					t.Fatalf("delete: %d %v", n, err)
				}
			} else {
				calls := 0
				g := leaseTestGraph(t, "sibling", func(context.Context, compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
					calls++
					return nil, nil
				})
				err := compose_v2.Run(compose_v2.WithCheckpointerCtx(ctx, cp), g, compose_v2.NewChannelManager(), compose_v2.WithSessionID("sid"), compose_v2.WithRunNS("a"))
				if mode == "descendant" {
					if err == nil || calls != 0 {
						t.Fatalf("corrupt descendant: %v calls=%d", err, calls)
					}
				} else if err != nil || calls != 1 {
					t.Fatalf("unrelated corruption: %v calls=%d", err, calls)
				}
			}
			if ok, err := cp.ExistsNS(ctx, "sid", corrupt); err != nil || !ok {
				t.Fatalf("missing damaged slot: %v", err)
			}
		})
	}
}

func TestSQLiteLeaseUpdateMustTakeEffect(t *testing.T) {
	ctx, db := t.Context(), newSQLiteDB(t)
	cp := chunkStore(t, db)
	chunkExec(t, db, "CREATE TRIGGER skip BEFORE UPDATE OF expires_at ON history_cp_task_lease BEGIN SELECT RAISE(IGNORE); END")
	if ok, err := cp.TryAcquireTaskLease(ctx, "sid", "first", time.Minute); ok || err == nil {
		t.Errorf("skipped acquisition: %v %v", ok, err)
	}
	chunkExec(t, db, "DROP TRIGGER skip")
	if ok, err := cp.TryAcquireTaskLease(ctx, "sid", "second", time.Minute); !ok || err != nil {
		t.Fatalf("acquire: %v %v", ok, err)
	}
	chunkExec(t, db, "CREATE TRIGGER skip BEFORE UPDATE OF expires_at ON history_cp_task_lease BEGIN SELECT RAISE(IGNORE); END")
	if ok, err := cp.RenewTaskLease(ctx, "sid", "second", time.Minute); ok || err == nil || errors.Is(err, compose_v2.ErrTaskLeaseLost) {
		t.Errorf("skipped renewal: %v %v", ok, err)
	}
}

type denyCheckpointListing struct {
	*storage.Checkpointer
	calls int
}

var errListDenied = errors.New("listing denied")

func (c *denyCheckpointListing) LoadAllInSession(context.Context, string) ([]compose_v2.NSCheckpoint, error) {
	c.calls++
	return nil, errListDenied
}

func TestSubtreeUsesWrapperAuthorization(t *testing.T) {
	store := &denyCheckpointListing{Checkpointer: chunkStore(t, newSQLiteDB(t))}
	calls := 0
	g := leaseTestGraph(t, "wrapper", func(context.Context, compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		calls++
		return nil, nil
	})
	err := compose_v2.Run(compose_v2.WithCheckpointerCtx(t.Context(), store), g, compose_v2.NewChannelManager(), compose_v2.WithSessionID("sid"), compose_v2.WithRunNS("a"))
	if !errors.Is(err, errListDenied) || store.calls == 0 || calls != 0 {
		t.Fatalf("listing=%d runs=%d err=%v", store.calls, calls, err)
	}
}

func TestChunkCommitCleanupBeforeAfterTriggers(t *testing.T) {
	for _, event := range []string{"DELETE", "UPDATE OF payload"} {
		t.Run(event, func(t *testing.T) {
			ctx, db := t.Context(), newSQLiteDB(t)
			cp := chunkStore(t, db)
			if err := cp.SaveNS(ctx, "sid", "", largeCheckpoint(t, 3)); err != nil {
				t.Fatal(err)
			}
			chunkExec(t, db, "CREATE TRIGGER skip AFTER "+event+" ON history_cp BEGIN SELECT RAISE(IGNORE); END")
			if event == "DELETE" {
				if n, err := cp.DeleteSubtree(ctx, "sid", ""); err != nil || n != 1 {
					t.Fatalf("delete: %d %v", n, err)
				}
			} else {
				small := &compose_v2.Checkpoint{CreatedAt: 17}
				if err := cp.SaveNS(ctx, "sid", "", small); err != nil {
					t.Fatal(err)
				}
				assertCheckpoint(t, cp, "sid", "", small)
			}
			var n int
			if err := db.QueryRow("SELECT count(*) FROM [history_cp.chunks]").Scan(&n); err != nil || n != 0 {
				t.Fatalf("remaining chunks: %d %v", n, err)
			}
		})
	}
}

func TestChunkCommitMalformedPositionIsScoped(t *testing.T) {
	ctx, db := t.Context(), newSQLiteDB(t)
	store := chunkStore(t, db)
	if err := store.SaveNS(ctx, "sid", "a#2", largeCheckpoint(t, 3)); err != nil {
		t.Fatal(err)
	}
	chunkExec(t, db, "UPDATE [history_cp.chunks] SET pos='bad' WHERE pos=0")
	cond := compose_v2.CheckpointDeleteCondition{}
	if _, err := store.DeleteSubtree(ctx, "sid", "a", cond); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoadAllInSession(ctx, "sid"); err == nil {
		t.Fatal("full read accepted invalid position")
	}
}

func TestChunkCommitRepairsInvalidBlockKeys(t *testing.T) {
	ctx, db := t.Context(), newSQLiteDB(t)
	cp := chunkStore(t, db)
	first := largeCheckpoint(t, 3)
	if err := cp.SaveNS(ctx, "sid", "", first); err != nil {
		t.Fatal(err)
	}
	// SQLite 可把 BLOB 和相同字面量的整数同时放入复合主键。
	chunkExec(t, db, "INSERT INTO [history_cp.chunks] SELECT sid,ns,x'30',body FROM [history_cp.chunks] WHERE pos=0")
	if _, err := cp.LoadNS(ctx, "sid", ""); err == nil {
		t.Fatal("duplicate block position")
	}
	if err := cp.SaveNS(ctx, "sid", "", first); err != nil {
		t.Fatal(err)
	}
	assertCheckpoint(t, cp, "sid", "", first)
}

func TestSQLiteLeaseReleaseChecksOwnershipAndResult(t *testing.T) {
	ctx, db := t.Context(), newSQLiteDB(t)
	cp := chunkStore(t, db)
	peer := storage.NewCheckpointer(db, &storage.SQLite{}, storage.WithCheckpointerTable("HISTORY_CP"), storage.WithSQLiteCheckpointChunks())
	if !compose_v2.SameCheckpointPartition(cp, peer) {
		t.Fatal("same backend with different dialect representation")
	}
	if ok, err := cp.TryAcquireTaskLease(ctx, "sid", "owner", time.Minute); !ok || err != nil {
		t.Fatal(err)
	}
	chunkExec(t, db, "CREATE TRIGGER skip BEFORE DELETE ON history_cp_task_lease BEGIN SELECT RAISE(IGNORE); END")
	if err := peer.ReleaseTaskLease(ctx, "sid", "other"); err != nil {
		t.Fatal(err)
	}
	if err := peer.ReleaseTaskLease(ctx, "sid", "owner"); err == nil {
		t.Error("reported success after skipped release")
	}
	chunkExec(t, db, "DROP TRIGGER skip")
	if err := peer.ReleaseTaskLease(ctx, "sid", "owner"); err != nil {
		t.Fatal(err)
	}
	if ok, err := cp.TryAcquireTaskLease(ctx, "sid", "successor", time.Minute); !ok || err != nil {
		t.Fatalf("new owner: %v %v", ok, err)
	}
}
