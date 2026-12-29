package sql

import (
	"context"
	dbsql "database/sql"
	"fmt"

	"crew-go/compose_v2"
)

// ListPending 实现 compose_v2.Checkpointer.ListPending.
//
// 返 sessionID 下 Status=CPStatusPending 的全部 cp. 跨 sid 隔离严格 (audit
// iter-3 H4 cross-sid isolation 协议 — 业务 PG 漏 WHERE sid=? 时 SaaS 数据
// 泄露).
func (c *Checkpointer) ListPending(ctx context.Context, sessionID string) ([]compose_v2.NSCheckpoint, error) {
	if err := c.checkSQLiteKeys(ctx, c.db, sessionID); err != nil {
		return nil, err
	}
	ph := c.dialect.Placeholder
	q := fmt.Sprintf(
		`SELECT ns, payload FROM %s WHERE sid = %s AND status = %s ORDER BY ns`,
		c.table, ph(1), ph(2),
	)
	return c.queryNSCheckpoints(ctx, c.db, "", q, sessionID, int(compose_v2.CPStatusPending))
}

// LoadAllInSession 实现 compose_v2.Checkpointer.LoadAllInSession.
func (c *Checkpointer) LoadAllInSession(ctx context.Context, sessionID string) ([]compose_v2.NSCheckpoint, error) {
	if err := c.checkSQLiteKeys(ctx, c.db, sessionID); err != nil {
		return nil, err
	}
	ns := compose_v2.CheckpointSubtreeRoot(ctx, c, sessionID)
	ph := c.dialect.Placeholder
	q := fmt.Sprintf(
		`SELECT ns, payload FROM %s WHERE sid = %s ORDER BY ns`,
		c.table, ph(1),
	)
	return c.queryNSCheckpoints(ctx, c.db, ns, q, sessionID)
}

// Cleanup 实现 compose_v2.Checkpointer.Cleanup.
//
// 按会话内最大的 CreatedAt 降序、会话 ID 升序保留前 keepLastN 个会话，
// 删除其余会话并返回删除的主行数。keepLastN 非正时清空全部会话。
// SQLite 在同一事务内核对保留键能否无损往返、主行和分块是否已回收，失败时回滚并返回 0。
// 保留集合需扫描全表，保留的会话数还受数据库绑定参数上限约束。
func (c *Checkpointer) Cleanup(ctx context.Context, keepLastN int32) (int32, error) {
	if _, sqlite := c.dialect.(SQLite); !sqlite {
		return c.cleanup(ctx, c.db, keepLastN)
	}
	// SQLite 触发器的 FAIL 可保留本条语句已经完成的删除。显式回滚才能同时保住主行和所有块。
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("sql cp cleanup begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // 提交后回滚不再生效。
	n, err := c.cleanup(ctx, tx, keepLastN)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("sql cp cleanup commit: %w", err)
	}
	return n, nil
}

func (c *Checkpointer) cleanup(ctx context.Context, db checkpointQueryer, keepLastN int32) (int32, error) {
	ph := c.dialect.Placeholder

	if keepLastN <= 0 {
		// 删全部
		result, err := c.deleteCheckpointRows(ctx, db, "")
		if err != nil {
			return 0, fmt.Errorf("sql cp Cleanup all: %w", err)
		}
		n, _ := result.RowsAffected()
		return int32(n), nil
	}

	// 保留最新 keepLastN 个 sid (按 MAX(created_at) DESC)
	// SQL: DELETE WHERE sid NOT IN (SELECT sid FROM table GROUP BY sid ORDER BY MAX(created_at) DESC LIMIT N)
	//
	// MySQL 5.7 不支持子查询 LIMIT in DELETE — 用 IN 临时表 workaround.
	// PG 直接支持子查询 LIMIT in DELETE.
	//
	// PoC 简化: 先 SELECT 拿保留 sid 列表, 再 DELETE WHERE sid NOT IN (列表) —
	// 两步 SQL, 跨 backend 兼容性最好.
	columns := "sid"
	_, sqlite := c.dialect.(SQLite)
	if sqlite {
		columns += ", " + sqliteKeyColumns("sid")
	}
	q := fmt.Sprintf(
		// 二级 sid ASC: created_at 撞值时 (同 sid 下多 ns 并发写常见, 纳秒时间戳在
		// darwin 上实测只有微秒粒度) 保哪个 sid 不能由 DB 心情决定 —— 显式 tie-break
		// 保跨 backend 确定性.
		`SELECT %s FROM %s GROUP BY sid ORDER BY MAX(created_at) DESC, sid ASC LIMIT %s`,
		columns, c.table, ph(1),
	)
	rows, err := db.QueryContext(ctx, q, keepLastN)
	if err != nil {
		return 0, fmt.Errorf("sql cp Cleanup select keep: %w", err)
	}
	defer rows.Close()

	keepSids := []string{}
	for rows.Next() {
		var sid string
		var key sqliteStoredKey
		fields := []any{&sid}
		if sqlite {
			fields = append(fields, &key.encoding, &key.raw)
		}
		if err := rows.Scan(fields...); err != nil {
			return 0, fmt.Errorf("sql cp Cleanup scan: %w", err)
		}
		if sqlite && !key.matches(sid) {
			return 0, fmt.Errorf("invalid sqlite checkpoint session encoding")
		}
		keepSids = append(keepSids, sid)
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("sql cp Cleanup rows: %w", err)
	}

	// 主表没有会话时也要检查分块表。旧库的孤块不能被当成回收成功。
	if len(keepSids) == 0 {
		return 0, c.checkCleanupChunks(ctx, db, "")
	}

	// DELETE WHERE sid NOT IN (keepSids...)
	args := make([]any, len(keepSids))
	for i, sid := range keepSids {
		args[i] = sid
	}
	where := fmt.Sprintf(
		` WHERE sid NOT IN (%s)`,
		placeholders(c.dialect, 1, len(keepSids)),
	)
	result, err := c.deleteCheckpointRows(ctx, db, where, args...)
	if err != nil {
		return 0, fmt.Errorf("sql cp Cleanup delete: %w", err)
	}
	n, _ := result.RowsAffected()
	return int32(n), nil
}

// deleteCheckpointRows 在主表的 AFTER 触发器全部执行后，复核相同范围的分块。
// 租约删除只操作租约表，不进入存档回收。
func (c *Checkpointer) deleteCheckpointRows(ctx context.Context, db checkpointQueryer, where string, args ...any) (dbsql.Result, error) {
	result, err := c.deleteRows(ctx, db, c.table+where, args...)
	if err != nil {
		return nil, err
	}
	if err := c.checkCleanupChunks(ctx, db, where, args...); err != nil {
		return nil, err
	}
	return result, nil
}

func (c *Checkpointer) checkCleanupChunks(ctx context.Context, db checkpointQueryer, where string, args ...any) error {
	if _, sqlite := c.dialect.(SQLite); !sqlite {
		return nil
	}
	present, err := c.hasChunkTable(ctx, db)
	if err != nil || !present {
		return err
	}
	return c.checkNoChunks(ctx, db, where, args...)
}

// deleteRows 在 SQLite 写事务内用相同谓词确认没有被静默跳过的主行。
// 即使本句柄未启用分块，已有的表触发器也可能在删除时回收分块。
func (c *Checkpointer) deleteRows(ctx context.Context, db checkpointQueryer, target string, args ...any) (dbsql.Result, error) {
	result, err := db.ExecContext(ctx, "DELETE FROM "+target, args...)
	if err != nil {
		return nil, err
	}
	if _, sqlite := c.dialect.(SQLite); !sqlite {
		return result, nil
	}
	rows, err := db.QueryContext(ctx, "SELECT 1 FROM "+target+" LIMIT 1", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if rows.Next() {
		return nil, fmt.Errorf("sqlite checkpoint delete left matching rows")
	}
	return result, rows.Err()
}
