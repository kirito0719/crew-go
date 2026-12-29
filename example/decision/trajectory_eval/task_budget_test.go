package main

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"crew-go/agent_v2"
	"crew-go/budget"
	"crew-go/model"
	"crew-go/schema"
)

type budgetStream struct{ requests int }

func (m *budgetStream) WithTools([]*schema.ToolInfo) (model.ChatModel, error) { return m, nil }
func (m *budgetStream) Generate(context.Context, []*schema.Message, ...model.Option) (*schema.Message, error) {
	return nil, errors.New("unexpected synchronous call")
}
func (m *budgetStream) Stream(_ context.Context, in []*schema.Message, _ ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	if len(in) == 0 || in[len(in)-1].Content != "查询" {
		return nil, errors.New("unexpected task")
	}
	m.requests++
	return schema.NewSingleChunkReader(schema.AssistantMessage("收到")), nil
}

// 在预占或结算前关闭真实数据库。重开时只采用已落盘的账本，已发但未确认的请求仍占一次。
func TestTaskBudgetSQLiteOutage(t *testing.T) {
	for _, phase := range []string{"reserve", "finish"} {
		t.Run(phase, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "ledger.db")
			db, _ := openReplayArchive(t, path)
			if _, err := db.Exec("CREATE TABLE ledger(id INTEGER PRIMARY KEY, data BLOB NOT NULL)"); err != nil {
				t.Fatal(err)
			}
			save := func(s budget.State) error {
				raw, err := json.Marshal(s)
				if err != nil {
					return err
				}
				_, err = db.Exec("INSERT OR REPLACE INTO ledger VALUES (1, ?)", raw)
				return err
			}
			recorder := budget.WithRecorder(func(s budget.State) error {
				if (phase == "reserve") == (s.Pending == 1) {
					if err := db.Close(); err != nil {
						return err
					}
				}
				return save(s)
			})
			ledger := budget.New(budget.Limits{Calls: 1, Enforce: true}, recorder)
			if err := save(ledger.Snapshot()); err != nil {
				t.Fatal(err)
			}
			m := &budgetStream{}
			run := func(l *budget.Task) error {
				a := agent_v2.NewBasicAgent(agent_v2.WithName("quota"), agent_v2.WithModel(m))
				events, err := a.Run(budget.WithTask(t.Context(), l), agent_v2.NewRunSession(), schema.UserMessage("查询"))
				if err == nil && (agent_v2.FinalMessage(events) == nil || agent_v2.FinalMessage(events).Content != "收到") {
					t.Fatal("未交付答复")
				}
				return err
			}
			err := run(ledger)
			if !errors.Is(ledger.Err(), budget.ErrPersistence) {
				t.Fatalf("未记账本故障 %v", ledger.Err())
			}
			if phase == "reserve" {
				if !errors.Is(err, budget.ErrPersistence) || m.requests != 0 {
					t.Fatalf("无预占仍派发 %v %d", err, m.requests)
				}
			} else if err != nil || m.requests != 1 {
				t.Fatalf("丢失已交付答复 %v %d", err, m.requests)
			}
			db, _ = openReplayArchive(t, path)
			var raw []byte
			if err = db.QueryRow("SELECT data FROM ledger WHERE id=1").Scan(&raw); err != nil {
				t.Fatal(err)
			}
			var state budget.State
			if err = json.Unmarshal(raw, &state); err != nil {
				t.Fatal(err)
			}
			recovered, err := budget.Restore(state, budget.WithRecorder(save))
			if err != nil {
				t.Fatal(err)
			}
			err = run(recovered)
			if phase == "reserve" && err != nil || phase == "finish" && !errors.Is(err, budget.ErrExhausted) || m.requests != 1 || recovered.Snapshot().Calls != 1 {
				t.Fatalf("恢复后实际请求 %d，错误 %v，账本 %+v", m.requests, err, recovered.Snapshot())
			}
		})
	}
}
