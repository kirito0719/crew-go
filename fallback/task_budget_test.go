package fallback_test

import (
	"testing"

	"crew-go/budget"
	"crew-go/fallback"
	"crew-go/model"
	"crew-go/schema"
)

func TestBudgetLookaheadErrorUsage(t *testing.T) {
	primary := &prefixStreamMember{stubModel: stubModel{name: "primary"}, end: model.WithFailureUsage(apiErr(503), &schema.MessageUsage{InputTokens: 7}, "test", "failed"), closed: make(chan struct{})}
	backup := &stubModel{name: "backup"}
	b := budget.New(budget.Limits{Tokens: 8, Enforce: true})
	sr, err := fallback.New([]model.ChatModel{primary, backup}).Stream(budget.WithTask(t.Context(), b), msgs())
	if err != nil {
		t.Fatalf("错误阻止备用候选 %v %+v", err, b.Snapshot())
	}
	defer sr.Close()
	msg, err := sr.Recv(t.Context())
	if err != nil || msg.Content != "backup stream" || backup.callCount() != 1 || b.Snapshot().InputTokens != 7 || b.Snapshot().Calls != 2 {
		t.Fatalf("预读用量 %v %+v", err, b.Snapshot())
	}
}
