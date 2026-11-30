package sql

import (
	"context"
	"crypto/sha256"
	dbsql "database/sql"
	"errors"
	"fmt"
	"strings"
)

func (s *Store) setupTTL(ctx context.Context) error {
	exists, err := s.checkTTLColumn(ctx)
	if err != nil {
		return err
	}
	if !exists {
		_, err := s.db.ExecContext(ctx, "ALTER TABLE "+s.table+" ADD COLUMN expires_at_ms BIGINT NULL")
		if err != nil {
			// 同时迁移的进程可能已建好列，按实际结构确认结果。
			exists, inspectErr := s.checkTTLColumn(ctx)
			if !exists || inspectErr != nil {
				return fmt.Errorf("sql store setup expiry column: %w", errors.Join(err, inspectErr))
			}
		}
	}
	if err := s.ensureTTLStoreIndex(ctx, "_ns_idx", "ns"); err != nil {
		return err
	}
	return s.ensureTTLStoreIndex(ctx, "_ttl_idx", "expires_at_ms")
}

func (s *Store) checkTTLColumn(ctx context.Context) (bool, error) {
	var c storeColumn
	var err error
	switch s.dialect.(type) {
	case Postgres:
		return s.checkPostgresStoreColumn(ctx, "expires_at_ms", "bigint")
	case MySQL:
		var field, nullFlag, key, extra string
		query := fmt.Sprintf("SHOW COLUMNS FROM %s WHERE Field = 'expires_at_ms'", s.table)
		err = s.db.QueryRowContext(ctx, query).Scan(&field, &c.kind, &nullFlag, &key, &c.defaultValue, &extra)
		c.nullable = nullFlag == "YES"
		extra = strings.ToLower(extra)
		// DEFAULT_GENERATED 来自默认表达式，列本身仍然可写。
		c.writable = !strings.Contains(extra, "virtual generated") && !strings.Contains(extra, "stored generated")
		// 旧版本 SHOW COLUMNS 会带 BIGINT 的显示宽度，存储类型相同。
		if strings.HasPrefix(c.kind, "bigint(") && strings.HasSuffix(c.kind, ")") {
			c.kind = "bigint"
		}
	case SQLite:
		const query = `SELECT type, "notnull" = 0, dflt_value, hidden = 0
			FROM pragma_table_xinfo(?) WHERE lower(name) = 'expires_at_ms'`
		err = s.db.QueryRowContext(ctx, query, s.table).Scan(&c.kind, &c.nullable, &c.defaultValue, &c.writable)
	}
	return c.validate("expires_at_ms", "bigint", err)
}

func (s *Store) ensureTTLStoreIndex(ctx context.Context, suffix, column string) error {
	name := s.table + suffix
	if len(name) > 63 {
		// 避免长表名在 PostgreSQL 截断后让两个索引重名，也适配 MySQL 的长度上限。
		digest := sha256.Sum256([]byte(strings.ToLower(s.table)))
		name = fmt.Sprintf("crew_store_%x%s", digest[:8], suffix)
	}
	exists, err := s.ttlIndexExists(ctx, name, column)
	if err != nil || exists {
		return err
	}
	ddl := fmt.Sprintf("CREATE INDEX %s ON %s (%s)", name, s.table, column)
	_, migrationErr := s.db.ExecContext(ctx, ddl)
	exists, err = s.ttlIndexExists(ctx, name, column)
	if err == nil && exists {
		return nil
	}
	return fmt.Errorf("sql store setup index %s on %s: %w", name, s.table,
		errors.Join(migrationErr, err, errors.New("required index is unavailable")))
}

func (s *Store) ttlIndexExists(ctx context.Context, name, column string) (bool, error) {
	var exists bool
	var err error
	switch s.dialect.(type) {
	case Postgres:
		const query = `SELECT EXISTS(SELECT 1 FROM pg_catalog.pg_index i
			JOIN pg_catalog.pg_class c ON c.oid = i.indexrelid
			JOIN pg_catalog.pg_am am ON am.oid = c.relam
			JOIN pg_catalog.pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = i.indkey[0]
			WHERE i.indrelid = pg_catalog.to_regclass($1) AND c.relname = $2 AND a.attname = $3
			AND i.indisvalid AND i.indisready AND i.indpred IS NULL AND am.amname = 'btree')`
		err = s.db.QueryRowContext(ctx, query, s.table, strings.ToLower(name), column).Scan(&exists)
	case SQLite:
		const query = `SELECT EXISTS(SELECT 1 FROM pragma_index_list(?) l JOIN pragma_index_info(l.name) i
			WHERE l.name = ? COLLATE NOCASE AND l.partial = 0 AND i.seqno = 0 AND i.name = ? COLLATE NOCASE)`
		err = s.db.QueryRowContext(ctx, query, s.table, name, column).Scan(&exists)
	case MySQL:
		query := fmt.Sprintf(`SHOW INDEX FROM %s WHERE Key_name = '%s' AND Seq_in_index = 1
			AND Column_name = '%s' AND Sub_part IS NULL AND Index_type = 'BTREE'`, s.table, name, column)
		var rows *dbsql.Rows
		rows, err = s.db.QueryContext(ctx, query)
		if err == nil {
			defer rows.Close()
			exists = rows.Next()
			err = rows.Err()
		}
	}
	if err != nil {
		return false, fmt.Errorf("sql store inspect index: %w", err)
	}
	return exists, nil
}
