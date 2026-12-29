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
// 启用前用 [Checkpointer.Setup] 建表。同一张表的读写进程应一起启用，
// 已有整档仍能读取。未启用的读取方遇到分块档会报错。其他方言不能使用此选项。
func WithSQLiteCheckpointChunks() CheckpointerOption {
	return func(c *Checkpointer) { c.chunks = true }
}

// 非 JSON 前缀使只懂整档的读者明确失败，避免被解成缺少字段的空档。
const chunkHeader = "!crew-chunks-v1!"

func chunkMigrations(table string) []string {
	// 带点的单个标识符不会与合法的自定义表名冲突。
	// 由主行的删除语句回收。条件删除、批删、Cleanup 和整档覆盖都在原事务内生效，
	// 不依赖连接局部的 foreign_keys 开关。每个槽独占自己的块。
	return []string{
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS [%[1]s.chunks] (
			sid TEXT NOT NULL, ns TEXT NOT NULL, pos INTEGER NOT NULL, body BLOB NOT NULL,
			PRIMARY KEY(sid, ns, pos))`, table),
		fmt.Sprintf(`CREATE TRIGGER IF NOT EXISTS [%[1]s.chunks_delete] AFTER DELETE ON %[1]s
			BEGIN DELETE FROM [%[1]s.chunks] WHERE sid=OLD.sid AND ns=OLD.ns; END`, table),
		fmt.Sprintf(`CREATE TRIGGER IF NOT EXISTS [%[1]s.chunks_inline] AFTER UPDATE OF payload ON %[1]s
			WHEN substr(OLD.payload,1,1)='!' AND substr(NEW.payload,1,1)<>'!'
			BEGIN DELETE FROM [%[1]s.chunks] WHERE sid=OLD.sid AND ns=OLD.ns; END`, table),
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
	if len(payload) < 128<<10 {
		return payload, nil
	}
	q := fmt.Sprintf(`INSERT INTO [%s.chunks](sid,ns,pos,body) VALUES(?,?,?,?)
		ON CONFLICT(sid,ns,pos) DO UPDATE SET body=excluded.body WHERE body<>excluded.body`, c.table)
	stmt, err := tx.PrepareContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()
	pos := 0
	for rest := payload; len(rest) > 0; pos++ {
		n := nextChunk(rest)
		if _, err := stmt.ExecContext(ctx, sid, ns, pos, rest[:n]); err != nil {
			return nil, fmt.Errorf("write checkpoint chunk %d: %w", pos, err)
		}
		rest = rest[n:]
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("DELETE FROM [%s.chunks] WHERE sid=? AND ns=? AND pos>=?", c.table), sid, ns, pos); err != nil {
		return nil, err
	}
	return fmt.Appendf(nil, "%s%x", chunkHeader, sha256.Sum256(payload)), nil
}

// queryChunked 在一条 SELECT 中读主行和所有块，整个结果共用一个 SQLite 快照。
// 入口传入已限定 sid 的主表查询，外层按槽和位置排序，整档与分块档可以混排。
func (c *Checkpointer) queryChunked(ctx context.Context, db checkpointQueryer, q, sid string, args ...any) ([]compose_v2.NSCheckpoint, error) {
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
		cp, err := compose_v2.UnmarshalCheckpoint(data)
		if err != nil {
			return err
		}
		result = append(result, compose_v2.NSCheckpoint{NS: ns, Checkpoint: cp})
		return nil
	}
	haveRow := false
	for rows.Next() {
		var name, raw string
		var pos dbsql.NullInt64
		var body dbsql.RawBytes
		if err := rows.Scan(&name, &raw, &pos, &body); err != nil {
			return nil, err
		}
		if haveRow && ns != name {
			if err := finish(); err != nil {
				return nil, err
			}
			count, data = 0, nil
		}
		ns, header, haveRow = name, raw, true
		if pos.Valid {
			if pos.Int64 != int64(count) || len(body) == 0 {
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
