package sql

import (
	"bytes"
	"context"
	"crypto/sha256"
	dbsql "database/sql"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"

	"crew-go/compose_v2"
)

// WithSQLiteCheckpointChunks 让 SQLite 把至少 128 KiB 的存档分块，只更新变化的块。
// 主行写入后在同一事务内重新核对每一块的实际内容，包括未改写的块。
// GOMAXPROCS 大于 1 时，分块档在写块期间并行计算整档摘要。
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

// stageChunks 只读本次序列化缓冲区。较大的快照可在比对和写块期间算整档摘要，
// 数据库操作仍在调用方串行执行。包括错误和 panic 在内，退出前必须等摘要完成。
func (c *Checkpointer) stageChunks(ctx context.Context, tx *dbsql.Tx, sid, ns string, payload []byte) ([]byte, [][]byte, error) {
	if len(payload) < chunkThreshold {
		return payload, nil, nil
	}
	var digest [sha256.Size]byte
	var hashing sync.WaitGroup
	if runtime.GOMAXPROCS(0) > 1 {
		hashing.Go(func() { digest = sha256.Sum256(payload) })
		defer hashing.Wait()
	} else {
		digest = sha256.Sum256(payload)
	}
	var blocks [][]byte
	for rest := payload; len(rest) > 0; {
		end := nextChunk(rest)
		blocks = append(blocks, rest[:end])
		rest = rest[end:]
	}
	if err := c.writeChunks(ctx, tx, sid, ns, blocks); err != nil {
		return nil, nil, err
	}
	hashing.Wait()
	return fmt.Appendf(nil, "%s%x", chunkHeader, digest), blocks, nil
}

// 直接把 TEXT 扫描为 RawBytes 会转回 UTF-8，可能掩盖实际存储字节的变化。
// 非 BLOB 一律视同缺块，写前可以补写，写后核验与读档时均拒绝。
const sqliteBlockBody = "CASE WHEN typeof(b.body)='blob' THEN b.body END"

func (c *Checkpointer) writeChunks(ctx context.Context, tx *dbsql.Tx, sid, ns string, blocks [][]byte) error {
	// 在锁住槽的事务内先比较再写。若把判等放进 UPSERT 的 WHERE，
	// 零行受影响就无法区分内容没变与数据库跳过了必要的写入。
	q := fmt.Sprintf("SELECT pos,"+sqliteBlockBody+" FROM [%s.chunks] AS b WHERE sid=? AND ns=?", c.table)
	rows, err := tx.QueryContext(ctx, q, sid, ns)
	if err != nil {
		return err
	}
	defer rows.Close()
	var stale int64
	equal := make([]bool, len(blocks))
	var rawPos any
	var body dbsql.RawBytes
	for rows.Next() {
		if err := rows.Scan(&rawPos, &body); err != nil {
			return err
		}
		// SQLite 允许非整数占用 INTEGER 列。禁止把文本或 BLOB 位置转换成合法块号。
		pos, ok := rawPos.(int64)
		if !ok || pos < 0 || pos >= int64(len(blocks)) {
			stale++
			continue
		}
		equal[pos] = bytes.Equal(body, blocks[pos])
	}
	if err := rows.Err(); err != nil {
		return err
	}
	q = fmt.Sprintf(`INSERT INTO [%s.chunks](sid,ns,pos,body) VALUES(?,?,?,?)
		ON CONFLICT(sid,ns,pos) DO UPDATE SET body=excluded.body`, c.table)
	stmt, err := tx.PrepareContext(ctx, q)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for pos, block := range blocks {
		if equal[pos] {
			continue
		}
		result, err := stmt.ExecContext(ctx, sid, ns, pos, block)
		if err == nil {
			err = expectSQLiteChanges(result, 1)
		}
		if err != nil {
			return fmt.Errorf("write checkpoint chunk %d: %w", pos, err)
		}
	}
	if stale > 0 {
		q = fmt.Sprintf("DELETE FROM [%s.chunks] WHERE sid=? AND ns=? AND (typeof(pos)<>'integer' OR pos<0 OR pos>=?)", c.table)
		result, err := tx.ExecContext(ctx, q, sid, ns, len(blocks))
		if err != nil {
			return err
		}
		if err := expectSQLiteChanges(result, stale); err != nil {
			return fmt.Errorf("trim checkpoint chunks: %w", err)
		}
	}
	return nil
}

// verifySQLiteWrite 在主行和触发器执行完后复查主行和所有块。同一连接的增量 BLOB 写
// 可能不计入 total_changes()，写前的逐字节比较只能用于跳过不必要的更新。
func (c *Checkpointer) verifySQLiteWrite(ctx context.Context, tx *dbsql.Tx, sid, ns string, args []any, blocks [][]byte) error {
	// 自管表的列亲和性和排序规则可能使不同的类型或字节比较相等。
	// 提交条件必须满足读取时的类型要求，文本按原字节比较。
	q := fmt.Sprintf(`SELECT 1 FROM %s WHERE parent_ns=? COLLATE BINARY AND status=? AND schema_ver=?
		AND graph_id=? COLLATE BINARY AND created_at=? AND payload=? COLLATE BINARY
		AND sid=? COLLATE BINARY AND ns=? COLLATE BINARY
		AND typeof(sid)='text' AND typeof(ns)='text' AND typeof(parent_ns)='text'
		AND typeof(graph_id)='text' AND typeof(payload)='text' AND typeof(status)='integer'
		AND typeof(schema_ver)='integer' AND typeof(created_at)='integer'`, c.table)
	var one int
	if err := tx.QueryRowContext(ctx, q, args...).Scan(&one); err != nil {
		return fmt.Errorf("verify sqlite checkpoint row: %w", err)
	}
	if len(blocks) == 0 {
		present, err := c.hasChunkTable(ctx, tx)
		if err != nil || !present {
			return err
		}
		return c.checkNoChunks(ctx, tx, " WHERE sid=? AND ns=?", sid, ns)
	}
	q = fmt.Sprintf("SELECT pos,"+sqliteBlockBody+" FROM [%s.chunks] AS b WHERE sid=? AND ns=? ORDER BY pos", c.table)
	rows, err := tx.QueryContext(ctx, q, sid, ns)
	if err != nil {
		return fmt.Errorf("verify sqlite checkpoint chunks: %w", err)
	}
	defer rows.Close()
	count := 0
	var pos any
	var body dbsql.RawBytes
	for rows.Next() {
		if err := rows.Scan(&pos, &body); err != nil {
			return err
		}
		if pos != int64(count) || count >= len(blocks) {
			return fmt.Errorf("invalid sqlite checkpoint chunk position %d", count)
		}
		if !bytes.Equal(body, blocks[count]) {
			return fmt.Errorf("sqlite checkpoint chunk %d changed during write", count)
		}
		count++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if count != len(blocks) {
		return errors.New("missing sqlite checkpoint chunks after write")
	}
	return nil
}

// sqliteCheckpointMeta 的整数列保留驱动的存储类型。先过滤无关兄弟，
// 再比对主行元数据与正文，避免错误领取或把已完成的档列为待答。
type sqliteCheckpointMeta struct {
	graph, parent            dbsql.NullString
	status, version, created any
}

func (m sqliteCheckpointMeta) matches(cp *compose_v2.Checkpoint) bool {
	return m.graph.String == cp.GraphID && m.parent.String == cp.ParentNS && m.status == int64(cp.Status) &&
		m.version == int64(cp.SchemaVer) && m.created == cp.CreatedAt
}

// querySQLiteCheckpoints 在一条 SELECT 中读主行和所有块，整个结果共用一个 SQLite 快照。
// 未启用分块的表也走相同的槽身份和元数据核验。
func (c *Checkpointer) querySQLiteCheckpoints(ctx context.Context, db checkpointQueryer, prefix, q, sid string, args ...any) ([]compose_v2.NSCheckpoint, error) {
	if c.chunks {
		// 仅在首块估算本槽总长。容量提示不参与完整性判断。
		// LEFT JOIN 没命中才表示无块。旧表里已存在但位置为空的块必须报错。
		q = fmt.Sprintf(`SELECT cp.*, CASE WHEN b.sid IS NOT NULL THEN coalesce(b.pos,-1) END, %s,
			CASE WHEN b.pos=0 THEN (SELECT sum(length(s.body)) FROM [%s.chunks] AS s
				WHERE s.sid=b.sid AND s.ns=b.ns) END
			FROM (%s) AS cp LEFT JOIN [%s.chunks] AS b ON b.sid=? AND b.ns=cp.ns
			ORDER BY cp.ns, b.pos`, sqliteBlockBody, c.table, q, c.table)
		args = append(args, sid)
	}
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("query sqlite checkpoints: %w", err)
	}
	defer rows.Close()
	result := []compose_v2.NSCheckpoint{}
	var ns, header string
	var meta sqliteCheckpointMeta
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
		if !meta.matches(cp) {
			return errors.New("sqlite checkpoint metadata does not match payload")
		}
		result = append(result, compose_v2.NSCheckpoint{NS: ns, Checkpoint: cp})
		return nil
	}
	haveRow := false
	var name, raw dbsql.NullString
	var current sqliteCheckpointMeta
	var key, graphKey, parentKey sqliteStoredKey
	var rawPos, hint any
	var body dbsql.RawBytes
	fields := []any{&name, &raw, &current.graph, &current.parent, &current.status, &current.version, &current.created,
		&key.encoding, &key.raw, &graphKey.encoding, &graphKey.raw, &parentKey.encoding, &parentKey.raw}
	if c.chunks {
		fields = append(fields, &rawPos, &body, &hint)
	}
	for rows.Next() {
		if err := rows.Scan(fields...); err != nil {
			return nil, err
		}
		if !compose_v2.IsNSInSubtree(prefix, name.String) {
			continue
		}
		if !raw.Valid {
			return nil, errors.New("invalid sqlite checkpoint payload type")
		}
		if !key.matches(name.String) || !graphKey.matches(current.graph.String) || !parentKey.matches(current.parent.String) {
			return nil, errors.New("invalid sqlite checkpoint key encoding")
		}
		if haveRow && ns != name.String {
			if err := finish(); err != nil {
				return nil, err
			}
			count, data = 0, nil
		}
		ns, header, meta, haveRow = name.String, raw.String, current, true
		if rawPos != nil {
			pos, ok := rawPos.(int64)
			if !ok || pos != int64(count) || len(body) == 0 {
				return nil, errors.New("missing checkpoint chunk")
			}
			if size, ok := hint.(int64); count == 0 && ok && size > 0 {
				data = make([]byte, 0, min(size, 8<<20))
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
