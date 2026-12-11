package sql_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/schema"
)

// 模拟只导出审计身份与角色到独立库，并按整个会话最后活动日期清理源库。
func TestSimulationRedactedHistoryExportAndRetention(t *testing.T) {
	src, db := newSQLiteHistory(t)
	dst, _ := newSQLiteHistory(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	type conversation struct {
		key  agent_v2.HistoryKey
		age  time.Duration
		size int
	}
	const day = 24 * time.Hour
	old := agent_v2.HistoryKey{Owner: "team-a", ConvID: "shared"}
	boundary := agent_v2.HistoryKey{Owner: "team-a", ConvID: "recent"}
	other := agent_v2.HistoryKey{Owner: "team-b", ConvID: "shared"}
	rows := []conversation{{old, 31 * day, 23}, {boundary, 30 * day, 1}, {other, 90 * day, 1000}}
	for _, c := range rows {
		msgs := make([]*schema.Message, 0, c.size)
		for i := range c.size {
			m := schema.UserMessage("private-" + c.key.Owner)
			m.ID = fmt.Sprintf("%s-%04d", c.key.Owner, i)
			m.ReasoningContent = "private-thinking"
			m.Annotations = map[string]any{"email": "synthetic@example.invalid"}
			msgs = append(msgs, m)
		}
		if err := src.Append(ctx, c.key, msgs); err != nil {
			t.Fatal(err)
		}
	}
	var id, parent, unused int
	var plan string
	if err := db.QueryRowContext(ctx, `EXPLAIN QUERY PLAN SELECT id,payload FROM crew_history
  WHERE owner=? AND conv_id=? AND id<? ORDER BY id DESC LIMIT 8`, old.Owner, old.ConvID, 100).Scan(&id, &parent, &unused, &plan); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan, "SEARCH") || !strings.Contains(plan, "owner_conv_idx") {
		t.Fatalf("unexpected page query plan: %s", plan)
	}
	var pages [][]*schema.Message
	q := agent_v2.HistoryQuery{Limit: 7}
	for {
		p, err := src.Load(ctx, old, q)
		if err != nil {
			t.Fatal(err)
		}
		var sanitized []*schema.Message
		for _, m := range p.Messages {
			sanitized = append(sanitized, &schema.Message{ID: m.ID, Role: m.Role})
		}
		pages = append(pages, sanitized)
		if !p.More {
			break
		}
		q.Before = p.Start
	}
	for i := len(pages) - 1; i >= 0; i-- {
		if err := dst.Append(ctx, old, pages[i]); err != nil {
			t.Fatal(err)
		}
	}
	got, err := agent_v2.LoadAllHistory(ctx, dst, old)
	if err != nil || len(pages) != 4 || len(got) != 23 {
		t.Fatalf("restored %d messages in %d pages: %v", len(got), len(pages), err)
	}
	for i, m := range got {
		if m.ID != fmt.Sprintf("team-a-%04d", i) || m.Role != schema.RoleUser || m.Content != "" || m.ReasoningContent != "" || len(m.Annotations) != 0 {
			t.Fatalf("unexpected restored row %d", i)
		}
	}
	raw, err := json.Marshal(got)
	if err != nil || strings.Contains(string(raw), "private") || strings.Contains(string(raw), "@") {
		t.Fatalf("unexpected export content or encoding error: %v", err)
	}
	for _, c := range rows {
		if c.key.Owner != old.Owner || !now.Add(-c.age).Before(now.Add(-30*day)) {
			continue
		}
		res, err := db.ExecContext(ctx, "DELETE FROM crew_history WHERE owner=? AND conv_id=?", c.key.Owner, c.key.ConvID)
		if err != nil {
			t.Fatal(err)
		}
		n, err := res.RowsAffected()
		if err != nil || n != 23 {
			t.Fatalf("cleaned %d: %v", n, err)
		}
	}
	for _, c := range rows {
		entries, err := agent_v2.LoadAllHistory(ctx, src, c.key)
		want := c.size
		if c.key == old {
			want = 0
		}
		if err != nil || len(entries) != want {
			t.Fatalf("%+v retained %d want %d: %v", c.key, len(entries), want, err)
		}
		if c.key != old {
			otherRows, err := agent_v2.LoadAllHistory(ctx, dst, c.key)
			if err != nil || len(otherRows) != 0 {
				t.Fatalf("unselected export %v: %d %v", c.key, len(otherRows), err)
			}
		}
	}
}
