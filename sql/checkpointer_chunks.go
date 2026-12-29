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
// 提交前在同一事务中回读核对，包含未变化的块。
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

func (c *Checkpointer) writeChunks(ctx context.Context, tx *dbsql.Tx, sid, ns string, payload []byte) ([]byte, error) {
	if len(payload) < chunkThreshold {
		return payload, nil
	}
	var blocks [][]byte
	for rest := payload; len(rest) > 0; {
		end := nextChunk(rest)
		blocks = append(blocks, rest[:end])
		rest = rest[end:]
	}

	// 在锁住槽的事务内先比较再写。若把判等放进 UPSERT 的 WHERE，
	// 零行受影响就无法区分内容没变与数据库跳过了必要的写入。
	q := fmt.Sprintf("SELECT pos,body FROM [%s.chunks] WHERE sid=? AND ns=?", c.table)
	rows, err := tx.QueryContext(ctx, q, sid, ns)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var stale int64
	for rows.Next() {
		var rawPos any
		var body dbsql.RawBytes
		if err := rows.Scan(&rawPos, &body); err != nil {
			return nil, err
		}
		// SQLite 允许非整数占用 INTEGER 列。禁止把文本或 BLOB 位置转换成合法块号。
		pos, ok := rawPos.(int64)
		if !ok || pos < 0 || pos >= int64(len(blocks)) {
			stale++
			continue
		}
		if bytes.Equal(body, blocks[pos]) {
			blocks[pos] = nil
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
	for pos, body := range blocks {
		if body == nil {
			continue
		}
		result, err := stmt.ExecContext(ctx, sid, ns, pos, body)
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
	return fmt.Appendf(nil, "%s%x", chunkHeader, sha256.Sum256(payload)), nil
}

// verifyChunkWrite 在主行的触发器也已执行后核对最终结果。影响行数无法发现
// 写入后又被改写的内容。复用主行 UPDATE 的绑定值，按块比较，避免再拼一份大快照。
func (c *Checkpointer) verifyChunkWrite(ctx context.Context, tx *dbsql.Tx, args []any, data []byte) error {
	q := fmt.Sprintf(`SELECT b.pos,b.body FROM %s AS cp
		LEFT JOIN [%[1]s.chunks] AS b ON b.sid=cp.sid AND b.ns=cp.ns
		WHERE cp.parent_ns=? AND cp.status=? AND cp.schema_ver=? AND cp.graph_id=?
		  AND cp.created_at=? AND cp.payload=? AND cp.sid=? AND cp.ns=? ORDER BY b.pos`, c.table)
	rows, err := tx.QueryContext(ctx, q, args...)
	if err != nil {
		return fmt.Errorf("verify sqlite checkpoint: %w", err)
	}
	defer rows.Close()
	inline := len(data) < chunkThreshold
	var count int64
	for rows.Next() {
		var pos any
		var body dbsql.RawBytes
		if err := rows.Scan(&pos, &body); err != nil {
			return err
		}
		if inline {
			if pos != nil {
				return errors.New("unexpected chunks after inline checkpoint write")
			}
			data = nil
		} else {
			n := nextChunk(data)
			if pos != count || n == 0 || !bytes.Equal(body, data[:n]) {
				return fmt.Errorf("sqlite checkpoint chunk %d changed during write", count)
			}
			data = data[n:]
		}
		count++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if count == 0 || len(data) != 0 {
		return errors.New("sqlite checkpoint missing or changed during write")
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
