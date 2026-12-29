package sql

import (
	"bytes"
	"context"
	"crypto/sha256"
	dbsql "database/sql"
	"errors"
	"fmt"
	"strings"

	"crew-go/compose_v2"
)

// WithSQLiteCheckpointChunks 让 SQLite 把至少 128 KiB 的存档分块，只更新变化的块。
// 提交前在同一写事务中核对所有块。旧块比较到主行核验之间没有额外写入时，可复用已比对的相同块。
// 启用前用 [Checkpointer.Setup] 建表。同一张表的读写进程应一起启用，
// 已有整档仍能读取。未启用的读取方遇到分块档会报错。其他方言不能使用此选项。
func WithSQLiteCheckpointChunks() CheckpointerOption {
	return func(c *Checkpointer) { c.chunks = true }
}

// 非 JSON 前缀使只懂整档的读者明确失败，避免被解成缺少字段的空档。
const chunkHeader = "!crew-chunks-v1!"

const chunkThreshold = 128 << 10

func chunkMigrations(table string) []string {
	// 点号隔开保留名称。升级时与建表同事务替换旧触发器，整档覆盖也清除同槽残块。
	// 在主行变更前清理，避免其他 AFTER 触发器跳过回收。子表删除与主行变更都要核验。
	cleanup := fmt.Sprintf(`BEGIN
		DELETE FROM [%[1]s.chunks] WHERE sid=OLD.sid AND ns=OLD.ns;
		SELECT RAISE(ABORT, 'checkpoint cleanup incomplete') WHERE EXISTS
			(SELECT 1 FROM [%[1]s.chunks] WHERE sid=OLD.sid AND ns=OLD.ns);
	END`, table)
	return []string{
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS [%[1]s.chunks] (
			sid TEXT NOT NULL, ns TEXT NOT NULL, pos INTEGER NOT NULL, body BLOB NOT NULL,
			PRIMARY KEY(sid, ns, pos))`, table),
		fmt.Sprintf("DROP TRIGGER IF EXISTS [%s.chunks_delete]", table),
		fmt.Sprintf("DROP TRIGGER IF EXISTS [%s.chunks_inline]", table),
		fmt.Sprintf(`CREATE TRIGGER [%[1]s.chunks_delete] BEFORE DELETE ON %[1]s `, table) + cleanup,
		fmt.Sprintf(`CREATE TRIGGER [%[1]s.chunks_inline] BEFORE UPDATE OF payload ON %[1]s
			WHEN substr(NEW.payload,1,1)<>'!' `, table) + cleanup,
	}
}

// 分界只用于提高复用率，不解析消息类型或改变任何字节。跳过短字段后在下一处
// 引号分割，长字符串改写长度时后续块仍可对齐。没有引号也限制单块大小。
func nextChunk(data []byte) int {
	const minSize, maxSize = 16 << 10, 128 << 10
	end := min(len(data), maxSize)
	if end > minSize {
		if i := bytes.IndexByte(data[minSize:end], '"'); i >= 0 {
			return minSize + i + 1
		}
	}
	return end
}

// body 引用原始序列化字节，equal 记录与槽内原块的逐字节比较结果。
type checkpointBlock struct {
	body  []byte
	equal bool
}

// chunkCheck 只在当前写事务内复用分界和比较结果。
type chunkCheck struct {
	blocks          []checkpointBlock
	expectedChanges int64
}

func (c *Checkpointer) writeChunks(ctx context.Context, tx *dbsql.Tx, sid, ns string, payload []byte, check *chunkCheck) ([]byte, error) {
	if len(payload) < chunkThreshold {
		return payload, nil
	}
	var blocks []checkpointBlock
	for rest := payload; len(rest) > 0; {
		end := nextChunk(rest)
		blocks = append(blocks, checkpointBlock{body: rest[:end]})
		rest = rest[end:]
	}

	// 在锁住槽的事务内先比较再写。若把判等放进 UPSERT 的 WHERE，
	// 零行受影响就无法区分内容没变与数据库跳过了必要的写入。
	q := fmt.Sprintf("SELECT pos,body,total_changes() FROM [%s.chunks] WHERE sid=? AND ns=?", c.table)
	rows, err := tx.QueryContext(ctx, q, sid, ns)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var stale, before int64
	reused := 0
	for rows.Next() {
		var rawPos any
		var body dbsql.RawBytes
		if err := rows.Scan(&rawPos, &body, &before); err != nil {
			return nil, err
		}
		// SQLite 允许非整数占用 INTEGER 列。禁止把文本或 BLOB 位置转换成合法块号。
		pos, ok := rawPos.(int64)
		if !ok || pos < 0 || pos >= int64(len(blocks)) {
			stale++
			continue
		}
		if bytes.Equal(body, blocks[pos].body) {
			blocks[pos].equal = true
			reused++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	q = fmt.Sprintf(`INSERT INTO [%s.chunks](sid,ns,pos,body) VALUES(?,?,?,?)
		ON CONFLICT(sid,ns,pos) DO UPDATE SET body=excluded.body`, c.table)
	stmt, err := tx.PrepareContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()
	for pos, block := range blocks {
		if block.equal {
			continue
		}
		result, err := stmt.ExecContext(ctx, sid, ns, pos, block.body)
		if err == nil {
			err = expectSQLiteChanges(result, 1)
		}
		if err != nil {
			return nil, fmt.Errorf("write checkpoint chunk %d: %w", pos, err)
		}
	}
	if stale > 0 {
		q = fmt.Sprintf("DELETE FROM [%s.chunks] WHERE sid=? AND ns=? AND (typeof(pos)<>'integer' OR pos<0 OR pos>=?)", c.table)
		result, err := tx.ExecContext(ctx, q, sid, ns, len(blocks))
		if err != nil {
			return nil, err
		}
		if err := expectSQLiteChanges(result, stale); err != nil {
			return nil, fmt.Errorf("trim checkpoint chunks: %w", err)
		}
	}
	// 主行必写一次，块的每次必要写入和尾块删除均已独立核对影响行数。
	// 限制动态 SQL 的参数个数。改动多时直接整槽回读。
	check.blocks = blocks
	if updated := len(blocks) - reused; reused > 0 && updated <= 64 {
		check.expectedChanges = before + stale + int64(updated) + 1
	}
	return fmt.Appendf(nil, "%s%x", chunkHeader, sha256.Sum256(payload)), nil
}

// verifyChunkWrite 核对主行和各块。写锁排除了其他连接的写入。若同连接的
// total_changes 增量不同于框架已核对的写入数（如有触发器写入），则回读全部块。
// 计数只用来判断能否复用此前的逐字节比较，所有新写入的字节仍须回读。
func (c *Checkpointer) verifyChunkWrite(ctx context.Context, tx *dbsql.Tx, sid, ns string, args []any, check chunkCheck) error {
	q := fmt.Sprintf(`SELECT total_changes() FROM %s WHERE parent_ns=? AND status=? AND schema_ver=?
		AND graph_id=? AND created_at=? AND payload=? AND sid=? AND ns=?`, c.table)
	var after int64
	if err := tx.QueryRowContext(ctx, q, args...).Scan(&after); err != nil {
		return fmt.Errorf("verify sqlite checkpoint row: %w", err)
	}
	if len(check.blocks) == 0 {
		return c.checkNoChunks(ctx, tx, " WHERE sid=? AND ns=?", sid, ns)
	}
	column := "body"
	var binds []any
	reuse := check.expectedChanges > 0 && after == check.expectedChanges
	if reuse {
		for pos, block := range check.blocks {
			if !block.equal {
				binds = append(binds, pos)
			}
		}
		column = "NULL"
		if len(binds) > 0 {
			column = "CASE WHEN pos IN (" + placeholders(c.dialect, 1, len(binds)) + ") THEN body END"
		}
	}
	// 即使所有块都相同也核对完整的位置序列，不能遗漏多余、缺失或非整数位置。
	q = fmt.Sprintf("SELECT pos,%s FROM [%s.chunks] WHERE sid=? AND ns=? ORDER BY pos", column, c.table)
	rows, err := tx.QueryContext(ctx, q, append(binds, sid, ns)...)
	if err != nil {
		return fmt.Errorf("verify sqlite checkpoint chunks: %w", err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var pos any
		var body dbsql.RawBytes
		if err := rows.Scan(&pos, &body); err != nil {
			return err
		}
		if pos != int64(count) || count >= len(check.blocks) {
			return fmt.Errorf("invalid sqlite checkpoint chunk position %d", count)
		}
		block := check.blocks[count]
		if (!reuse || !block.equal) && !bytes.Equal(body, block.body) {
			return fmt.Errorf("sqlite checkpoint chunk %d changed during write", count)
		}
		count++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if count != len(check.blocks) {
		return errors.New("missing sqlite checkpoint chunks after write")
	}
	return nil
}

// queryChunked 在一条 SELECT 中读主行和所有块，整个结果共用一个 SQLite 快照。
// 入口传入已限定 sid 的主表查询，外层按槽和位置排序，整档与分块档可以混排。
func (c *Checkpointer) queryChunked(ctx context.Context, db checkpointQueryer, prefix, q, sid string, args ...any) ([]compose_v2.NSCheckpoint, error) {
	query := fmt.Sprintf(`SELECT cp.ns, cp.payload, b.pos, b.body FROM (%s) AS cp
		LEFT JOIN [%s.chunks] AS b ON b.sid=? AND b.ns=cp.ns ORDER BY cp.ns, b.pos`, q, c.table)
	rows, err := db.QueryContext(ctx, query, append(args, sid)...)
	if err != nil {
		return nil, fmt.Errorf("query checkpoint chunks: %w", err)
	}
	defer rows.Close()
	result := []compose_v2.NSCheckpoint{}
	var ns, header string
	var data []byte
	var count int
	finish := func() error {
		if strings.HasPrefix(header, "!") {
			if count == 0 || header != fmt.Sprintf("%s%x", chunkHeader, sha256.Sum256(data)) {
				return errors.New("invalid or incomplete checkpoint chunks")
			}
		} else {
			if count != 0 {
				return errors.New("unexpected chunks for inline checkpoint")
			}
			data = []byte(header)
		}
		cp, err := c.decodeCheckpoint(sid, ns, data)
		if err != nil {
			return err
		}
		result = append(result, compose_v2.NSCheckpoint{NS: ns, Checkpoint: cp})
		return nil
	}
	haveRow := false
	for rows.Next() {
		var name, raw string
		var rawPos any
		var body dbsql.RawBytes
		if err := rows.Scan(&name, &raw, &rawPos, &body); err != nil {
			return nil, err
		}
		if !compose_v2.IsNSInSubtree(prefix, name) {
			continue
		}
		if haveRow && ns != name {
			if err := finish(); err != nil {
				return nil, err
			}
			count, data = 0, nil
		}
		ns, header, haveRow = name, raw, true
		if rawPos != nil {
			pos, ok := rawPos.(int64)
			if !ok || pos != int64(count) || len(body) == 0 {
				return nil, errors.New("missing checkpoint chunk")
			}
			data = append(data, body...)
			count++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if haveRow {
		if err := finish(); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// checkNoChunks 在所有行触发器结束后核对回收范围。
func (c *Checkpointer) checkNoChunks(ctx context.Context, db checkpointQueryer, where string, args ...any) error {
	q := fmt.Sprintf("SELECT 1 FROM [%s.chunks]", c.table) + where + " LIMIT 1"
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	if rows.Next() {
		return errors.New("sqlite checkpoint cleanup left matching chunks")
	}
	return rows.Err()
}
