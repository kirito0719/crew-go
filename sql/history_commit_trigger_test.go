package sql_test

import (
	"context"
	"testing"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/schema"
	"crew-go/store"
)

func TestHistoryCommitTriggeredRows(t *testing.T) {
	for _, layers := range []int{0, 1, 2} {
		base, db := newSQLiteHistory(t)
		key := agent_v2.HistoryKey{Owner: "tenant", ConvID: "conv"}
		ctx := compose_v2.WithThreadIDCtx(t.Context(), key.ConvID)
		if _, err := db.ExecContext(ctx, `CREATE TRIGGER history_followup AFTER INSERT ON crew_history
WHEN NEW.msg_id LIKE 'crew-history-commit:%' BEGIN
INSERT INTO crew_history(owner,conv_id,payload,msg_id,task,agent)
  VALUES (NEW.owner, NEW.conv_id, '{"role":"assistant","content":"trigger reply"}', 'reply', '', '');
END`); err != nil {
			t.Fatal(err)
		}
		var hs agent_v2.HistoryStore = base
		journal := store.NewInMemoryStore()
		if layers > 0 {
			hs = agent_v2.NewRecoverableHistoryStore(base, journal, "history")
		}
		if layers > 1 {
			hs = agent_v2.NewRecoverableHistoryStore(&triggerHistoryWrapper{agent_v2.HistoryTailAppenderFor(hs)}, journal, "history")
		}
		ctx = agent_v2.WithHistoryCtx(ctx, hs, key.Owner)
		leaf := triggerHistoryGraph(t, "worker", func(ctx context.Context, in *schema.Message) (*schema.Message, error) {
			return schema.AssistantMessage("accepted output"), nil
		})
		host := triggerHistoryGraph(t, "host", func(ctx context.Context, in *schema.Message) (*schema.Message, error) {
			ev, err := agent_v2.RunSubAgent(ctx, "worker", leaf, in, agent_v2.WithRerunnable())
			return agent_v2.FinalMessage(ev), err
		})
		events, runErr := host.Run(ctx, agent_v2.NewRunSession(), schema.UserMessage("proceed"))
		committed, err := agent_v2.LoadCommittedHistory(ctx, hs, key)
		if err != nil {
			t.Fatal(err)
		}
		if runErr != nil || agent_v2.FinalMessage(events) == nil {
			t.Fatalf("layers=%d err=%v", layers, runErr)
		}
		seen, triggered := false, false
		for _, msg := range committed {
			if msg.Content == "trigger reply" {
				triggered = true
			}
			if msg.Content == "accepted output" {
				seen = true
			}
		}
		if !seen || !triggered {
			t.Errorf("layers=%d child=%t trigger=%t", layers, seen, triggered)
		}
	}
}
func triggerHistoryGraph(t *testing.T, name string, body func(ctx context.Context, in *schema.Message) (*schema.Message, error)) *agent_v2.GraphAgent {
	t.Helper()
	inCh := compose_v2.LastValue[*schema.Message]("__ga_in_" + name + "__")
	outCh := compose_v2.LastValue[*schema.Message]("__ga_out_" + name + "__")

	bld := compose_v2.NewBuilder().WithName("g_" + name)
	compose_v2.WithChannel(bld, inCh)
	compose_v2.WithChannel(bld, outCh)
	bld.AddNode("work", func(ctx context.Context, chs compose_v2.Channels) ([]compose_v2.ChannelWrite, error) {
		in, _ := compose_v2.Get(chs, inCh)
		out, err := body(ctx, in)
		if err != nil {
			return nil, err
		}
		return []compose_v2.ChannelWrite{compose_v2.Write(outCh, out)}, nil
	})
	bld.AddEdge(compose_v2.StartNode, "work")
	bld.AddEdge("work", compose_v2.EndNode)
	g, err := bld.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	return agent_v2.NewGraphAgent(g,
		agent_v2.WithGraphAgentName(name),
		agent_v2.WithGraphInputWriter(func(in *schema.Message) []compose_v2.ChannelWrite {
			return []compose_v2.ChannelWrite{compose_v2.Write(inCh, in)}
		}),
		agent_v2.WithGraphOutputReader(func(chs compose_v2.Channels) *schema.Message {
			out, _ := compose_v2.Get(chs, outCh)
			return out
		}),
	)
}

type triggerHistoryWrapper struct{ agent_v2.HistoryTailAppender }

func (h *triggerHistoryWrapper) HistoryAppendOwner() agent_v2.HistoryStore { return h }
