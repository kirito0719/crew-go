package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/model"
	"crew-go/schema"
	crewsql "crew-go/sql"
	_ "modernc.org/sqlite" // 注册本地文件库驱动。
)

// 新执行器的模型只应收到一次诊断请求，保存真正送模的证据正文以便逐字节核对。
type replayDiagnosisModel struct {
	retrievalModel
	inputs []string
}

func (m *replayDiagnosisModel) Generate(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	if len(msgs) != 2 || msgs[0].Content != rcaPrompt || msgs[1].Role != schema.RoleUser {
		return nil, errors.New("unexpected model request after resume")
	}
	m.inputs = append(m.inputs, msgs[1].Content)
	return m.retrievalModel.Generate(ctx, msgs, opts...)
}

func openReplayArchive(t *testing.T, path string) (*sql.DB, *crewsql.Checkpointer) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_txlock=immediate")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	cp := crewsql.NewCheckpointer(db, crewsql.SQLite{})
	if err := cp.Setup(t.Context()); err != nil {
		t.Fatal(err)
	}
	return db, cp
}

func TestCodeModeSQLiteResumeAfterCollect(t *testing.T) {
	for _, c := range retrievalCases() {
		for _, mode := range []string{"cell", "direct"} {
			t.Run(c.name+"/"+mode, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), comparisonTimeout)
				defer cancel()
				path := filepath.Join(t.TempDir(), "evidence.db")
				db, cp := openReplayArchive(t, path)
				first := newEvidenceAccess(c)
				firstTrial := &incidentTrial{fixture: c.incident}
				ag := first.graph(t, c, mode, firstTrial, &retrievalModel{})
				session := agent_v2.NewRunSession()
				_, err := ag.Run(compose_v2.WithCheckpointerCtx(ctx, cp), session, schema.UserMessage(rcaPrompt), agent_v2.WithRunInterruptAfter("collect"))
				intr, ok := compose_v2.IsInterrupt(err)
				if !ok {
					t.Fatalf("未在取证后挂起: %v", err)
				}
				qs := intr.AllQueries()
				if len(qs) != 1 || qs[0].Breakpoint == nil || !slices.Equal(qs[0].Breakpoint.After, []compose_v2.NodeID{"collect"}) {
					t.Fatalf("断点位置不符: %+v", qs)
				}
				dispatches := 2
				if mode == "cell" {
					dispatches = 1
				}
				if !firstTrial.listed || first.stats.Dispatches != dispatches || first.stats.Checks != 2 || first.stats.DiagnosisBytes != 0 {
					t.Fatalf("挂起前的取证/诊断次数错误: %+v", first.stats)
				}
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}

				// 重新打开同一文件。除运行 ID 外，不给新图传递旧执行器的结果或读账。
				_, reopened := openReplayArchive(t, path)
				archive, err := reopened.LoadNS(ctx, session.RunID, "")
				if err != nil || archive == nil {
					t.Fatalf("重新打开的库缺少存档: %v", err)
				}
				if len(archive.CurrentFrontier) != 1 || archive.CurrentFrontier[0].NodeID != "diagnose" {
					t.Fatalf("待执行节点: %+v", archive.CurrentFrontier)
				}
				var persisted string
				if err := json.Unmarshal(archive.Channels["records"].Data, &persisted); err != nil {
					t.Fatal(err)
				}
				if persisted != expectedDiagnosisInput(c) {
					t.Fatalf("已提交证据与来源不符: %s", persisted)
				}

				second := newEvidenceAccess(c)
				clear(second.data) // 模拟恢复前上游原始记录全部下线；重新取证将得到不同结果。
				secondTrial := &incidentTrial{fixture: c.incident}
				diagnosis := &replayDiagnosisModel{}
				rebuilt := second.graph(t, c, mode, secondTrial, diagnosis)
				events, err := rebuilt.Resume(compose_v2.WithCheckpointerCtx(ctx, reopened), session.RunID)
				if err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(diagnosis.inputs, []string{persisted}) {
					t.Fatalf("诊断实际输入: %q，存档: %q", diagnosis.inputs, persisted)
				}
				if secondTrial.listed || second.stats.GenerationCalls != 0 || second.stats.CellRuns != 0 || second.stats.Dispatches != 0 || second.stats.Checks != 0 || len(second.lookups) != 0 {
					t.Fatalf("续跑重复取证: listed=%t stats=%+v lookups=%v", secondTrial.listed, second.stats, second.lookups)
				}
				// 用原执行器真实读账和新执行器最终答复共同判分，覆盖缺失和撤权来源。
				if err := first.verify(c, agent_v2.FinalMessage(events)); err != nil {
					t.Fatal(err)
				}
				if present, err := reopened.ExistsNS(ctx, session.RunID, ""); err != nil || present {
					t.Fatalf("成功后存档仍存在: %v, %v", present, err)
				}
			})
		}
	}
}
