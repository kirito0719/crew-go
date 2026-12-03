package anthropic_test

import (
	"errors"
	"math"
	"net/http"
	"testing"

	"crew-go/model"
	"crew-go/schema"
)

// 两条公开入口都区分没有回执与明确报告零；拒答也保留同一份计量结果。
func TestUsageReceiptPresence(t *testing.T) {
	for _, tc := range []struct {
		name        string
		usage       any
		wantReceipt bool
	}{
		{"omitted", nil, false},
		{"null", nil, false},
		{"empty", map[string]any{}, false},
		{"metadata_only", map[string]any{"service_tier": "standard"}, false},
		{"zero", map[string]any{"input_tokens": 0, "output_tokens": 0}, true},
	} {
		for _, mode := range []string{"generate", "stream"} {
			for _, stop := range []string{"end_turn", "refusal"} {
				t.Run(tc.name+"/"+mode+"/"+stop, func(t *testing.T) {
					srv, _ := newServer(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
						msg := message([]any{map[string]any{"type": "text", "text": "ok"}}, stop, nil)
						if tc.name == "omitted" {
							delete(msg, "usage")
						} else {
							msg["usage"] = tc.usage
						}
						if mode == "generate" {
							replyJSON(w, http.StatusOK, msg)
							return
						}
						msg["content"] = []any{}
						msg["stop_reason"] = nil
						replySSE(w, sse{"message_start", map[string]any{"type": "message_start", "message": msg}},
							evBlockStart(0, map[string]any{"type": "text", "text": ""}),
							evDelta(0, map[string]any{"type": "text_delta", "text": "ok"}), evBlockStop(0),
							evMessageDelta(stop, nil), evMessageStop())
					})
					msg, err := runProviderTurn(t, srv, mode == "stream")
					var usage *schema.MessageUsage
					if stop == "refusal" {
						if !errors.Is(err, model.ErrContentFiltered) {
							t.Fatalf("expected refusal, got %v", err)
						}
						if failed := model.UsageFromError(err); failed != nil {
							usage = &failed.Usage
						}
					} else {
						if err != nil || msg == nil || msg.Content != "ok" || msg.Metadata == nil {
							t.Fatalf("message=%+v err=%v", msg, err)
						}
						usage = msg.Metadata.Usage
					}
					if (usage != nil) != tc.wantReceipt || usage != nil && *usage != (schema.MessageUsage{}) {
						t.Fatalf("usage=%+v wantReceipt=%v", usage, tc.wantReceipt)
					}
				})
			}
		}
	}
}

func TestStreamUsageReceiptPartialDeltas(t *testing.T) {
	for _, stop := range []string{"end_turn", "refusal"} {
		t.Run(stop, func(t *testing.T) {
			srv, _ := newServer(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
				start := evMessageStart(nil)
				delete(start.data.(map[string]any)["message"].(map[string]any), "usage")
				replySSE(w, start, evBlockStart(0, map[string]any{"type": "text", "text": ""}),
					evDelta(0, map[string]any{"type": "text_delta", "text": "ok"}), evBlockStop(0),
					evMessageDelta("", map[string]any{"input_tokens": 10, "cache_read_input_tokens": 4, "output_tokens": 7, "output_tokens_details": map[string]any{"thinking_tokens": 2}}),
					evMessageDelta("", map[string]any{"output_tokens": 9}),
					evMessageDelta(stop, map[string]any{"cache_creation_input_tokens": 3}), evMessageStop())
			})
			m, err := runProviderTurn(t, srv, true)
			want := schema.MessageUsage{InputTokens: 17, CachedInputTokens: 4, CacheCreationInputTokens: 3, OutputTokens: 9, ThinkTokens: 2, TotalTokens: 26}
			if stop == "refusal" {
				failed := model.UsageFromError(err)
				if !errors.Is(err, model.ErrContentFiltered) || failed == nil || failed.Usage != want {
					t.Fatalf("error=%v receipt=%+v want=%+v", err, failed, want)
				}
				return
			}
			if err != nil || m == nil || m.Metadata == nil {
				t.Fatalf("message=%+v err=%v", m, err)
			}
			if m.Metadata.Usage == nil || *m.Metadata.Usage != want {
				t.Fatalf("usage=%+v want=%+v", m.Metadata.Usage, want)
			}
		})
	}
}

func TestStreamFailedReceiptUsesLatestExplicitZero(t *testing.T) {
	srv, _ := newServer(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		replySSE(w, evMessageStart(map[string]any{"input_tokens": 12, "cache_read_input_tokens": 5, "output_tokens": 8}),
			evMessageDelta("", map[string]any{"cache_read_input_tokens": 0, "output_tokens": 0}))
	})
	_, err := runProviderTurn(t, srv, true)
	var apiErr *model.APIError
	u := model.UsageFromError(err)
	if !errors.As(err, &apiErr) || u == nil || u.Usage != (schema.MessageUsage{InputTokens: 12, TotalTokens: 12}) {
		t.Fatalf("truncated stream: error=%v receipt=%+v", err, u)
	}
}

func TestUsageSaturatesLargeTotals(t *testing.T) {
	srv, _ := newServer(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		replyJSON(w, http.StatusOK, message([]any{map[string]any{"type": "text", "text": "ok"}}, "end_turn", map[string]any{
			"input_tokens": int64(math.MaxInt64), "cache_read_input_tokens": 2, "output_tokens": 3,
		}))
	})
	msg, err := runProviderTurn(t, srv, false)
	if err != nil || msg == nil || msg.Metadata == nil {
		t.Fatalf("message=%v err=%v", msg, err)
	}
	want := schema.MessageUsage{InputTokens: math.MaxInt32, CachedInputTokens: 2, OutputTokens: 3, TotalTokens: math.MaxInt32}
	if u := msg.Metadata.Usage; u == nil || *u != want {
		t.Fatalf("usage=%+v want=%+v", u, want)
	}
}
