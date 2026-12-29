package decision_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"crew-go/budget"
	"crew-go/decision"
	"crew-go/decision/jev"
)

func TestTaskBudgetDecisionRetry(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if _, err := w.Write([]byte(sampleResponse)); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	c := jev.NewClient("test-key", decision.WithBaseURL(srv.URL), fastRetry())
	b := budget.New(budget.Limits{Calls: 2, Enforce: true})
	ctx := budget.WithTask(t.Context(), b)
	if _, err := c.Decide(ctx, sampleRequest()); err != nil {
		t.Fatal(err)
	}
	_, err := c.Decide(ctx, sampleRequest())
	s := b.Snapshot()
	if !errors.Is(err, budget.ErrExhausted) || hits.Load() != 2 || s.Calls != 2 || s.Unknown != 1 || s.InputTokens != 392 || s.OutputTokens != 65 {
		t.Fatalf("判定请求 %d，账本 %+v，错误 %v", hits.Load(), s, err)
	}
}
