package sql

import (
	"context"
	dbsql "database/sql"
	"fmt"

	"crew-go/compose_v2"
)

// ClaimResume 使用条件写入所在的事务锁保护存档世代和任务租约。
// SQLite 只将本事务新建的槽视为空槽。已存在的存档必须能解码且与目标槽身份一致。
func (c *Checkpointer) ClaimResume(ctx context.Context, sid, ns string, expected, source *compose_v2.Checkpoint) (*compose_v2.Checkpoint, error) {
	if err := c.checkSQLiteKeys(ctx, c.db, sid, ns); err != nil {
		return nil, err
	}
	tx, err := c.db.BeginTx(ctx, &dbsql.TxOptions{Isolation: dbsql.LevelReadCommitted})
	if err != nil {
		return nil, fmt.Errorf("sql checkpoint resume begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // 已提交时回滚不改变结果。
	if token := compose_v2.CheckpointTaskLeaseToken(ctx, c.CheckpointTaskLeases(), sid); token != "" {
		if err := c.checkTaskLease(ctx, tx, sid, token); err != nil {
			return nil, fmt.Errorf("sql checkpoint resume lease: %w", err)
		}
	}
	created, err := c.lockCheckpointRow(ctx, tx, sid, ns)
	if err != nil {
		return nil, fmt.Errorf("sql checkpoint resume lock: %w", err)
	}
	var current *compose_v2.Checkpoint
	if created {
		if err := c.confirmSQLitePlaceholder(ctx, tx, sid, ns); err != nil {
			return nil, err
		}
	} else {
		current, err = c.loadCheckpoint(ctx, tx, sid, ns)
		if err != nil {
			return nil, fmt.Errorf("sql checkpoint resume read: %w", err)
		}
		if current == nil {
			return nil, fmt.Errorf("sql checkpoint resume read: %w", dbsql.ErrNoRows)
		}
		if current.ID == "" {
			current = nil // 其他方言沿用无 sid 的占位档。SQLite 已在解码时拒绝无身份的旧档。
		}
	}
	claimed, err := compose_v2.PrepareResumeCheckpoint(sid, ns, current, expected, source)
	if err != nil {
		return nil, err
	}
	if err := c.checkSQLiteKeys(ctx, tx, claimed.ParentNS, claimed.GraphID); err != nil {
		return nil, err
	}
	payload, err := c.marshalCheckpoint(claimed)
	if err != nil {
		return nil, err
	}
	if err := c.writeCheckpointRow(ctx, tx, sid, ns, claimed, payload); err != nil {
		return nil, fmt.Errorf("sql checkpoint resume write: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("sql checkpoint resume commit: %w", err)
	}
	return claimed, nil
}
