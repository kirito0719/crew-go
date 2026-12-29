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

type leaseSwitchKey struct{}
type leaseSwitch struct {
	compose_v2.Checkpointer
	peer compose_v2.Checkpointer
}

func (s leaseSwitch) ResolveCheckpointPartition(ctx context.Context) (compose_v2.Checkpointer, error) {
	if ctx.Value(leaseSwitchKey{}) != nil {
		return s.peer, nil
	}
	return s.Checkpointer, nil
}

func replaceLease(t *testing.T, db *dbsql.DB, table, sid string, cp *storage.Checkpointer) {
	t.Helper()
	if _, err := db.Exec("UPDATE "+table+"_task_lease SET expires_at=0 WHERE sid=?", sid); err != nil {
		t.Fatal(err)
	}
	if ok, err := cp.TryAcquireTaskLease(t.Context(), sid, "replacement", time.Minute); err != nil || !ok {
		t.Fatalf("takeover: %v %v", ok, err)
	}
	if err := cp.SaveNS(t.Context(), sid, "new", &compose_v2.Checkpoint{CreatedAt: 71}); err != nil {
		t.Fatal(err)
	}
}

func TestGraphLeaseAfterStartHook(t *testing.T) {
	for _, mode := range []string{"original", "alias", "valid"} {
		t.Run(mode, func(t *testing.T) {
			db := newSQLiteDB(t)
			store := chunkStore(t, db)
			alias := storage.NewCheckpointer(db, storage.SQLite{}, storage.WithCheckpointerTable("HISTORY_CP"), storage.WithSQLiteCheckpointChunks())
			const sid = "hook-owner"
			var calls int
			graph := leaseTestGraph(t, "verify-hook", func(ctx context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
				calls++
				return nil, nil
			})
			hooks := leaseGraphStart{start: func(ctx context.Context) (context.Context, error) {
				if mode != "valid" {
					replaceLease(t, db, "history_cp", sid, store)
				}
				if mode == "original" {
					return ctx, nil
				}
				return context.WithValue(ctx, leaseSwitchKey{}, true), nil
			}}
			ctx := compose_v2.WithCheckpointerCtx(t.Context(), leaseSwitch{store, alias})
			err := compose_v2.Run(compose_v2.WithOrchHooks(ctx, hooks), graph, compose_v2.NewChannelManager(), compose_v2.WithSessionID(sid))
			if mode == "valid" {
				if err != nil || calls != 1 {
					t.Fatalf("valid lease: calls=%d err=%v", calls, err)
				}
				return
			}
			if !errors.Is(err, compose_v2.ErrTaskLeaseLost) || calls != 0 {
				t.Fatalf("after takeover: calls=%d err=%v", calls, err)
			}
			assertCheckpoint(t, store, sid, "new", &compose_v2.Checkpoint{CreatedAt: 71})
		})
	}
}

func TestNestedLeaseChecksEveryHolder(t *testing.T) {
	for _, mode := range []string{"borrow-child", "borrow-root", "second-pool", "local", "valid"} {
		t.Run(mode, func(t *testing.T) {
			path := t.TempDir() + "/leases.db"
			db := openBackgroundSQLite(t, path)
			defer db.Close()
			a := chunkStore(t, db)
			b := storage.NewCheckpointer(db, storage.SQLite{}, storage.WithCheckpointerTable("child"))
			if err := b.Setup(t.Context()); err != nil {
				t.Fatal(err)
			}
			const sid = "same-task"
			outer, owner, err := compose_v2.BeginTaskActivity(compose_v2.WithCheckpointerCtx(t.Context(), a), sid, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer owner.Release()
			inner, borrower, err := compose_v2.BeginTaskActivity(compose_v2.WithCheckpointerCtx(outer, b), sid, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer borrower.Release()
			var target compose_v2.Checkpointer = b
			switch mode {
			case "borrow-root":
				target = a
				replaceLease(t, db, "child", sid, b)
			case "valid":
			default:
				replaceLease(t, db, "history_cp", sid, a)
				if mode == "second-pool" {
					peer := openBackgroundSQLite(t, path)
					defer peer.Close()
					target = storage.NewCheckpointer(peer, storage.SQLite{}, storage.WithCheckpointerTable("child"))
				}
				if mode == "local" {
					target = compose_v2.NewInMemoryCheckpointer()
				}
			}
			var calls int
			graph := leaseTestGraph(t, "nested", func(ctx context.Context, _ compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
				calls++
				return nil, nil
			})
			err = compose_v2.Run(compose_v2.WithCheckpointerCtx(inner, target), graph, compose_v2.NewChannelManager(), compose_v2.WithSessionID(sid))
			if mode == "valid" {
				if err != nil || calls != 1 {
					t.Fatalf("valid: calls=%d err=%v", calls, err)
				}
				return
			}
			if !errors.Is(err, compose_v2.ErrTaskLeaseLost) || calls != 0 {
				t.Fatalf("missing outer verification: calls=%d err=%v", calls, err)
			}
			if mode == "borrow-root" {
				assertCheckpoint(t, b, sid, "new", &compose_v2.Checkpoint{CreatedAt: 71})
			} else {
				assertCheckpoint(t, a, sid, "new", &compose_v2.Checkpoint{CreatedAt: 71})
			}
		})
	}
}

type leaseNodeStart struct {
	compose_v2.NoOpOrchestrationHooks
	takeover func()
}

func (h leaseNodeStart) OnNodeStart(ctx context.Context, _ compose_v2.NodeID, _ compose_v2.Channels) (context.Context, error) {
	h.takeover()
	return ctx, nil
}

func TestGraphLeaseAfterNodeHook(t *testing.T) {
	db := newSQLiteDB(t)
	store := chunkStore(t, db)
	const sid = "node-hook"
	hooks := leaseNodeStart{takeover: func() { replaceLease(t, db, "history_cp", sid, store) }}
	calls := 0
	g := leaseTestGraph(t, "lease-node", func(context.Context, compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		calls++
		return nil, nil
	})
	err := compose_v2.Run(compose_v2.WithOrchHooks(compose_v2.WithCheckpointerCtx(t.Context(), store), hooks), g, compose_v2.NewChannelManager(), compose_v2.WithSessionID(sid))
	if !errors.Is(err, compose_v2.ErrTaskLeaseLost) || calls != 0 {
		t.Fatalf("after node hook: calls=%d err=%v", calls, err)
	}
	assertCheckpoint(t, store, sid, "new", &compose_v2.Checkpoint{CreatedAt: 71})
}

type explicitLeaseLoss struct{ compose_v2.TaskLeaseStore }

func (l explicitLeaseLoss) RenewTaskLease(context.Context, string, string, time.Duration) (bool, error) {
	return false, errors.Join(compose_v2.ErrTaskLeaseLost, context.DeadlineExceeded)
}

type leaseLossStore struct{ *storage.Checkpointer }

func (s leaseLossStore) CheckpointTaskLeases() compose_v2.TaskLeaseStore {
	return explicitLeaseLoss{s.Checkpointer.CheckpointTaskLeases()}
}

func TestGraphLeaseLossPreservesCause(t *testing.T) {
	store := leaseLossStore{chunkStore(t, newSQLiteDB(t))}
	hooks := leaseGraphStart{start: func(ctx context.Context) (context.Context, error) { return ctx, nil }}
	calls := 0
	g := leaseTestGraph(t, "cause", func(context.Context, compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		calls++
		return nil, nil
	})
	err := compose_v2.Run(compose_v2.WithOrchHooks(compose_v2.WithCheckpointerCtx(t.Context(), store), hooks), g, compose_v2.NewChannelManager(), compose_v2.WithSessionID("cause"))
	if !errors.Is(err, compose_v2.ErrTaskLeaseLost) || !errors.Is(err, context.DeadlineExceeded) || calls != 0 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
}
