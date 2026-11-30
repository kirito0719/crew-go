//go:build integration

package sql_test

import (
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	crewsql "crew-go/sql"
	"crew-go/store"
)

func checkPostgresStoreNUL(t *testing.T, db *sql.DB) {
	ctx := t.Context()
	table := newSQLTestTable()
	dropSQLTestTablesOnCleanup(t, db, table)
	// 模拟升级前已有数据，字面量 ~0 与 NUL 必须一直可区分。
	_, err := db.ExecContext(ctx, "CREATE TABLE "+table+" (ns TEXT COLLATE \"C\", data_key TEXT COLLATE \"C\", value JSONB, created_at TIMESTAMPTZ, updated_at TIMESTAMPTZ, PRIMARY KEY (ns,data_key))")
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(ctx, "INSERT INTO "+table+" VALUES ('scope','legacy',$1::jsonb,now(),now())", `{"k~":"~0","s":"literal","n":1}`)
	if err != nil {
		t.Fatal(err)
	}
	st := crewsql.NewStore(db, crewsql.Postgres{}, crewsql.WithStoreTable(table))
	if err := st.Setup(ctx); err != nil {
		t.Fatal(err)
	}
	ns := store.NS("scope")
	obj := map[string]any{
		"k~": "~0", "s": "\x00", "n": 2, "nul\x00": 3,
		"nested": []any{map[string]any{"a\x00": "~\x00"}, `\u0000`},
		"array":  []string{"~0", "\x00"}, "object": map[string]string{"~": "~\x00"},
	}
	if err := st.Put(ctx, ns, "encoded", obj); err != nil {
		t.Fatal(err)
	}
	original, err := store.NormalizeValue(obj)
	if err != nil {
		t.Fatal(err)
	}
	item, err := st.Get(ctx, ns, "encoded")
	if err != nil || item == nil || !store.ValueEqual(original, item.Value) {
		t.Fatalf("含 NUL 的值往返失败：%v，%v", item, err)
	}
	for _, tc := range []struct {
		filter map[string]any
		offset int
		limit  int
		want   []string
	}{
		{map[string]any{"s": "\x00"}, 0, 10, []string{"encoded"}},
		{map[string]any{"s": map[string]any{"$ne": "\x00"}}, 0, 10, []string{"legacy"}},
		{map[string]any{"k~": "~0"}, 0, 1, []string{"encoded"}},
		{map[string]any{"k~": "~0"}, 1, 1, []string{"legacy"}},
		{map[string]any{"k~": "\x00"}, 0, 10, nil},
		{map[string]any{"nul\x00": map[string]any{"$gte": 3}}, 0, 10, []string{"encoded"}},
		{map[string]any{"nested": map[string]any{"$eq": obj["nested"]}}, 0, 10, []string{"encoded"}},
		{map[string]any{"array": map[string]any{"$eq": []string{"~0", "\x00"}}}, 0, 10, []string{"encoded"}},
		{map[string]any{"object": map[string]any{"$eq": map[string]string{"~": "~\x00"}}}, 0, 10, []string{"encoded"}},
		{map[string]any{"object": map[string]any{"$eq": json.RawMessage(`{"~":"~\u0000"}`)}}, 0, 10, []string{"encoded"}},
	} {
		rows, err := st.Search(ctx, ns, store.WithFilter(tc.filter), store.WithLimit(tc.limit), store.WithOffset(tc.offset))
		if err != nil {
			t.Fatal(err)
		}
		var keys []string
		for _, row := range rows {
			keys = append(keys, row.Key)
			if row.Key == "encoded" && !store.ValueEqual(row.Value, original) {
				t.Fatalf("Search 返回转义后的值：%+v", row)
			}
		}
		if !slices.Equal(keys, tc.want) {
			t.Fatalf("过滤 %q，偏移 %d，实际 %v，期望 %v", tc.filter, tc.offset, keys, tc.want)
		}
	}
	ttl, err := crewsql.NewTTLStore(db, crewsql.Postgres{}, crewsql.WithStoreTable(table))
	if err != nil {
		t.Fatal(err)
	}
	if err := ttl.Setup(ctx); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"普通覆盖", "TTL\x00", "最后覆盖"} {
		if err := ttl.Put(ctx, ns, "encoded", value, store.WithTTL(time.Hour)); err != nil {
			t.Fatal(err)
		}
		got, err := ttl.Get(ctx, ns, "encoded")
		if err != nil || got == nil || got.Value != value {
			t.Fatalf("TTL 替换没有更新正文：%v，%v", got, err)
		}
	}
}

func checkPostgresRawColumnContract(t *testing.T, db *sql.DB) {
	ctx := t.Context()
	var version int
	if err := db.QueryRowContext(ctx, "SHOW server_version_num").Scan(&version); err != nil {
		t.Fatal(err)
	}
	for name, ddl := range map[string]string{
		"业务默认值": "TEXT DEFAULT '{}'",
		"禁止空值":  "TEXT NOT NULL DEFAULT '{}'",
		"错误类型":  "BYTEA",
		"生成列":   "TEXT GENERATED ALWAYS AS ('{}'::text) STORED",
	} {
		t.Run(name, func(t *testing.T) {
			if name == "生成列" && version < 120000 {
				t.Skip("PostgreSQL 12 起支持生成列")
			}
			table := newSQLTestTable()
			dropSQLTestTablesOnCleanup(t, db, table)
			_, err := db.ExecContext(ctx, "CREATE TABLE "+table+" (ns TEXT, data_key TEXT, value JSONB, value_raw "+ddl+", created_at TIMESTAMPTZ, updated_at TIMESTAMPTZ, PRIMARY KEY (ns,data_key))")
			if err != nil {
				t.Fatal(err)
			}
			st := crewsql.NewStore(db, crewsql.Postgres{}, crewsql.WithStoreTable(table))
			if err := st.Setup(ctx); err == nil || !strings.Contains(err.Error(), "value_raw") {
				t.Fatalf("不兼容的 value_raw 应在升级时报告，实际 %v", err)
			}
		})
	}
}
