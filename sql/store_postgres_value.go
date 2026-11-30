package sql

import (
	"strings"
)

// postgresRawColumn 保存带 NUL 值的原始 JSON 文本；value 同时保留可在库内筛选的 JSONB。
const postgresRawColumn = "value_raw"

func (s *Store) postgresValues() bool {
	switch s.dialect.(type) {
	case Postgres, *Postgres:
		return true
	default:
		return false
	}
}

func (s *Store) readValueSQL() string {
	if s.postgresValues() {
		return "COALESCE(value_raw, value::text)"
	}
	return "value"
}

// PostgreSQL 的 JSONB 字符串不接受 NUL。只在需要时转义整棵 JSON 的字符串和值键，
// 保留对象、数组与数字的类型，原生存在性、相等与数值算子继续生效。
var pgValueEscape = strings.NewReplacer("~", "~~", "\x00", "~0")

type pgValueProjection struct {
	changed bool
	nul     bool
}

func (p *pgValueProjection) string(s string) string {
	if !strings.ContainsAny(s, "~\x00") {
		return s
	}
	p.changed = true
	p.nul = p.nul || strings.IndexByte(s, 0) >= 0
	return pgValueEscape.Replace(s)
}

func (p *pgValueProjection) encode(v any) any {
	switch val := v.(type) {
	case string:
		return p.string(val)
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = p.encode(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, item := range val {
			out[p.string(k)] = p.encode(item)
		}
		return out
	default:
		return v
	}
}
