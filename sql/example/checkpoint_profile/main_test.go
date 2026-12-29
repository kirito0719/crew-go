package main

import (
	dbsql "database/sql"
	"path/filepath"
	"strings"
	"testing"

	"crew-go/compose_v2"
	storage "crew-go/sql"
)

func TestSyncChunkedResume(t *testing.T) {
	db, err := dbsql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "agent.db")+"?_txlock=immediate")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ctx := compose_v2.WithDurabilityCtx(t.Context(), compose_v2.DurabilitySync)
	cp := storage.NewCheckpointer(db, storage.SQLite{}, storage.WithSQLiteCheckpointChunks())
	if err := cp.Setup(ctx); err != nil {
		t.Fatal(err)
	}
	// 记录真实分块写入，避免仅凭最后一份快照推断中间轮次是否走了增量路径。
	if _, err := db.Exec(`CREATE TABLE writes(n INTEGER);
		CREATE TRIGGER count_chunks AFTER INSERT ON [crew_checkpoint.chunks]
		BEGIN INSERT INTO writes VALUES(1); END`); err != nil {
		t.Fatal(err)
	}
	m := &samples{}
	payloads := []string{strings.Repeat("a", 70000), strings.Repeat("b", 70000), strings.Repeat("c", 70000)}
	if err := runSample(ctx, measuredCheckpointer{cp, m}, nil, payloads, false); err != nil {
		t.Fatal(err)
	}
	var writes, left int
	if err := db.QueryRow("SELECT (SELECT count(*) FROM writes),(SELECT count(*) FROM [crew_checkpoint.chunks])+(SELECT count(*) FROM crew_checkpoint)").Scan(&writes, &left); err != nil {
		t.Fatal(err)
	}
	if len(m.saveMS) < 3 || writes < 2 || left != 0 {
		t.Fatalf("saves=%d inserts=%d remaining=%d", len(m.saveMS), writes, left)
	}
}
