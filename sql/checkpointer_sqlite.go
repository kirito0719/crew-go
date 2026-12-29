package sql

import (
	"bytes"
	"context"
	dbsql "database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"crew-go/compose_v2"
)

// 列表和保留集合要把数据库键转回 Go 字符串。SQLite 可把不同的 UTF-16
// 序列转成同一串 UTF-8，BLOB 键也能被 Scan 成同名字符串。保留原字节和
// 数据库中字符 A 的编码，校验转码无损后才允许合并或重新绑定这个键。
func sqliteKeyColumns(column string) string {
	return fmt.Sprintf(`CASE WHEN typeof(%[1]s)='text' THEN CAST('A' AS BLOB) END AS key_enc,
		CAST(%[1]s AS BLOB) AS key_raw`, column)
}

type sqliteStoredKey struct {
	encoding, raw dbsql.RawBytes
}

func (k sqliteStoredKey) matches(value string) bool {
	if !utf8.ValidString(value) {
		return false
	}
	var order binary.ByteOrder
	switch string(k.encoding) {
	case "A":
		return string(k.raw) == value
	case "A\x00":
		order = binary.LittleEndian
	case "\x00A":
		order = binary.BigEndian
	default:
		return false
	}
	units := utf16.Encode([]rune(value))
	if len(k.raw) != 2*len(units) {
		return false
	}
	for i, unit := range units {
		// 这两个非字符即使读取时保真，作为参数重新绑定到 UTF-16 库也可能丢失。
		if unit == 0xfffe || unit == 0xffff || order.Uint16(k.raw[2*i:]) != unit {
			return false
		}
	}
	return true
}

// SQLite 在 UTF-16 库中可能把 U+FFFE 和 U+FFFF 转成 U+FFFD。只对这些罕见
// 输入实测绑定往返，UTF-8 库仍可逐字节寻址。读、删、租约也要在绑定前检查。
func (c *Checkpointer) checkSQLiteKeys(ctx context.Context, db checkpointReader, values ...string) error {
	if _, ok := c.dialect.(SQLite); !ok {
		return nil
	}
	for _, v := range values {
		if !utf8.ValidString(v) {
			return errors.New("invalid utf-8 in sqlite checkpoint key")
		}
		if !strings.Contains(v, "\uFFFE") && !strings.Contains(v, "\uFFFF") {
			continue
		}
		ok, err := sqlitePreservesNoncharacters(ctx, db)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("sqlite database encoding cannot preserve checkpoint key")
		}
	}
	return nil
}

func sqlitePreservesNoncharacters(ctx context.Context, db checkpointReader) (bool, error) {
	const probe = "\uFFFE\uFFFF"
	var got string
	if err := db.QueryRowContext(ctx, "SELECT ?", probe).Scan(&got); err != nil {
		return false, fmt.Errorf("check sqlite checkpoint encoding: %w", err)
	}
	return got == probe, nil
}

// 仅在 SQLite 的 TEXT 转码会丢失非字符时才转义，UTF-8 库和分块 BLOB 保留原字节。
func sqliteCheckpointText(ctx context.Context, tx *dbsql.Tx, data []byte) ([]byte, error) {
	if !bytes.Contains(data, []byte("\uFFFE")) && !bytes.Contains(data, []byte("\uFFFF")) {
		return data, nil
	}
	ok, err := sqlitePreservesNoncharacters(ctx, tx)
	if err != nil || ok {
		return data, err
	}
	data = bytes.ReplaceAll(data, []byte("\uFFFE"), []byte(`\ufffe`))
	return bytes.ReplaceAll(data, []byte("\uFFFF"), []byte(`\uffff`)), nil
}

// SQLite 触发器可在占位行插入后填入另一份存档。影响行数只能证明插入发生过。
func (c *Checkpointer) confirmSQLitePlaceholder(ctx context.Context, tx *dbsql.Tx, sid, ns string) error {
	q := fmt.Sprintf(`SELECT 1 FROM %s WHERE sid=? AND ns=? AND parent_ns='' AND status=0
		AND schema_ver=0 AND graph_id='' AND created_at=0 AND payload='{}'`, c.table)
	var one int
	err := tx.QueryRowContext(ctx, q, sid, ns).Scan(&one)
	if errors.Is(err, dbsql.ErrNoRows) {
		return fmt.Errorf("sqlite checkpoint placeholder changed: %w", compose_v2.ErrCheckpointStale)
	}
	if err != nil {
		return fmt.Errorf("verify sqlite checkpoint placeholder: %w", err)
	}
	present, err := c.hasChunkTable(ctx, tx)
	if err != nil {
		return err
	}
	if present {
		return c.checkNoChunks(ctx, tx, " WHERE sid=? AND ns=?", sid, ns)
	}
	return nil
}

// 未启用分块的句柄可能操作已经升级的表。用事务内的真实表结构判断，不在句柄中缓存。
func (c *Checkpointer) hasChunkTable(ctx context.Context, db checkpointQueryer) (bool, error) {
	if c.chunks {
		return true, nil
	}
	rows, err := db.QueryContext(ctx, "SELECT 1 FROM sqlite_master WHERE type='table' AND name=? COLLATE NOCASE", c.table+".chunks")
	if err != nil {
		return false, fmt.Errorf("check sqlite chunk table: %w", err)
	}
	defer rows.Close()
	found := rows.Next()
	return found, rows.Err()
}

// 最后一批的触发器也能写回早先删除的槽。只查剩下的键，不加载或解码兄弟正文。
func (c *Checkpointer) checkSQLiteSubtreeDeleted(ctx context.Context, tx *dbsql.Tx, sid, prefix string) error {
	present, err := c.hasChunkTable(ctx, tx)
	if err != nil {
		return err
	}
	q := fmt.Sprintf("SELECT ns FROM %s WHERE sid=?", c.table)
	args := []any{sid}
	if present {
		q += fmt.Sprintf(" UNION ALL SELECT DISTINCT ns FROM [%s.chunks] WHERE sid=?", c.table)
		args = append(args, sid)
	}
	rows, err := tx.QueryContext(ctx, q, args...)
	if err != nil {
		return fmt.Errorf("verify sqlite checkpoint subtree: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		if compose_v2.IsNSInSubtree(prefix, name) {
			return errors.New("sqlite checkpoint subtree cleanup incomplete")
		}
	}
	return rows.Err()
}
