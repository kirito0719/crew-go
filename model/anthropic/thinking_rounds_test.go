package anthropic_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/model"
	"crew-go/model/anthropic"
	"crew-go/schema"
)

// 同一 BasicAgent 跨四次 Run 读历史。每次 HTTP 请求的对照来自桩实际发出的块，
// 包括 thinking 文本、每轮独有的签名以及它们在答复中的位置。
func TestBasicAgent_ClaudeFourRoundThinkingReplay(t *testing.T) {
	rounds := []struct{ question, answer, reasoning, signature string }{
		{"从 7 开始加 2", "9", "加法", "sig-1+/="},
		{"把结果乘以 2", "18", "乘法", "sig-2+/="},
		{"再减去 5", "13", "减法", "sig-3+/="},
		{"把结果乘以 3", "39", "", "sig-4+/="},
	}
	for _, tc := range []struct {
		name     string
		disabled bool
	}{
		{"claude-opus-5-5", false},
		{"claude-haiku-5-5", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			responses := make([][]any, len(rounds))
			for i, round := range rounds {
				if i < len(rounds)-1 || !tc.disabled {
					responses[i] = append(responses[i], map[string]any{
						"type": "thinking", "thinking": round.reasoning, "signature": round.signature,
					})
				}
				responses[i] = append(responses[i], map[string]any{"type": "text", "text": round.answer})
			}
			srv, rec := newServer(t, func(w http.ResponseWriter, r *http.Request, n int) {
				switch {
				case r.Method == http.MethodPost && r.URL.Path == "/v1/messages" && n <= len(rounds):
					events := sseFor(responses[n-1], "end_turn")
					events[0] = evMessageStartForModel(tc.name, nil)
					replySSE(w, events...)
				case r.Method == http.MethodPost && r.URL.Path == "/v1/messages/count_tokens" && n == len(rounds)+1:
					replyJSON(w, http.StatusOK, map[string]any{"input_tokens": 42})
				default:
					http.Error(w, "unexpected request", http.StatusBadRequest)
				}
			})
			c := anthropic.NewClient("fixture", tc.name, anthropic.WithBaseURL(srv.URL), anthropic.WithHTTPClient(srv.Client()),
				anthropic.WithThinkingDisplay(anthropic.DisplaySummarized), anthropic.WithPrefixMismatch(anthropic.PrefixMismatchError),
				anthropic.WithEffort(anthropic.EffortHigh), anthropic.WithFallbacks(false))
			store := agent_v2.NewInMemoryHistoryStore()
			key := agent_v2.HistoryKey{Owner: "fixture", ConvID: "four-rounds"}
			agent := agent_v2.NewBasicAgent(agent_v2.WithName("calculator"), agent_v2.WithModel(c),
				agent_v2.WithSystemPrompt("只回答整数"), agent_v2.WithHistory(store, key.Owner))
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			ctx = compose_v2.WithThreadIDCtx(ctx, key.ConvID)
			userTurn := func(text string) map[string]any {
				return map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": text}}}
			}
			var history []any
			for i, round := range rounds {
				var opts []agent_v2.RunOption
				thinking := map[string]any{"type": "adaptive", "display": "summarized",
					"block_binding": map[string]any{"prefix_mismatch_behavior": "error"}}
				if i == len(rounds)-1 {
					patch := map[string]any{"display": "omitted"}
					thinking["display"] = "omitted"
					if tc.disabled {
						// ExtraBody 是 merge patch，切换类型时同时删除 adaptive 专属字段。
						patch = map[string]any{"type": "disabled", "display": nil, "block_binding": nil}
						thinking = map[string]any{"type": "disabled"}
					}
					opts = append(opts, agent_v2.WithRunModelOptions(model.WithExtraBody(map[string]any{"thinking": patch})))
				}
				events, err := agent.Run(ctx, agent_v2.NewRunSession(), schema.UserMessage(round.question), opts...)
				if err != nil {
					t.Fatalf("第 %d 轮: %v", i+1, err)
				}
				reply := agent_v2.FinalMessage(events)
				if reply == nil || reply.Content != round.answer || reply.ReasoningContent != round.reasoning {
					t.Fatalf("第 %d 轮聚合结果错误: %+v", i+1, reply)
				}
				req := rec.at(t, i).body
				if rec.count() != i+1 || req["stream"] != true || req["model"] != tc.name || str(req, "output_config", "effort") != "high" {
					t.Fatalf("第 %d 轮的调用次数、模型、流式或 effort 配置错误", i+1)
				}
				if got, want := canon(t, req["thinking"]), canon(t, thinking); got != want {
					t.Fatalf("第 %d 轮 thinking = %s，期望 %s", i+1, got, want)
				}
				first := rec.at(t, 0).body
				if system := canon(t, req["system"]); !strings.Contains(system, "只回答整数") || system != canon(t, first["system"]) ||
					canon(t, req["tools"]) != canon(t, first["tools"]) {
					t.Fatalf("第 %d 轮签名绑定的 system 或 tools 前缀异常", i+1)
				}
				history = append(history, userTurn(round.question))
				if got, want := canon(t, req["messages"]), canon(t, history); got != want {
					t.Fatalf("第 %d 轮送模历史 = %s，期望 %s", i+1, got, want)
				}
				history = append(history, map[string]any{"role": "assistant", "content": responses[i]})
			}
			// 经计数端点核对已写入历史的第四轮。Opus 的空 thinking 块仍携带签名，
			// Haiku 在关闭 thinking 后只留下答复文本。
			saved, err := agent_v2.LoadAllHistory(ctx, store, key)
			if err != nil {
				t.Fatal(err)
			}
			const probe = "核对历史"
			if _, err := c.CountInputTokens(ctx, append(saved, schema.UserMessage(probe))); err != nil {
				t.Fatal(err)
			}
			if got, want := canon(t, rec.at(t, len(rounds)).body["messages"]), canon(t, append(history, userTurn(probe))); got != want {
				t.Fatalf("第四轮落历史后回放 = %s，期望 %s", got, want)
			}
		})
	}
}

// 桩发出首个推理增量后等待连接关闭，没有正文、签名或 message_stop 可让读流自然结束。
func TestStream_ClaudeCloseDuringThinking(t *testing.T) {
	disconnected := make(chan struct{})
	release := make(chan struct{})
	srv, rec := newServer(t, func(w http.ResponseWriter, r *http.Request, n int) {
		if r.URL.Path != "/v1/messages" || n != 1 {
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		replySSE(w, evMessageStart(nil), evBlockStart(0, map[string]any{"type": "thinking", "thinking": "", "signature": ""}),
			evDelta(0, map[string]any{"type": "thinking_delta", "thinking": "第一片"}))
		select {
		case <-r.Context().Done():
			close(disconnected)
		case <-release:
		}
	})
	defer close(release)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	stream, err := newClient(srv, anthropic.WithThinkingDisplay(anthropic.DisplaySummarized)).Stream(ctx, []*schema.Message{schema.UserMessage("计算")})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	req := rec.at(t, 0).body
	if req["stream"] != true || str(req, "thinking", "type") != "adaptive" || str(req, "thinking", "display") != "summarized" {
		t.Fatal("关流探针需要请求可见的推理增量")
	}
	fragment, err := stream.Recv(ctx)
	if err != nil || fragment == nil || fragment.ReasoningContent != "第一片" || fragment.Content != "" {
		t.Fatalf("关闭前的推理增量 = %+v，错误 = %v", fragment, err)
	}
	ended := make(chan error, 1)
	stream.ObserveEnd(func(err error) { ended <- err })
	stream.Close()
	select {
	case <-disconnected:
	case <-time.After(2 * time.Second):
		t.Fatal("主动关闭后，HTTP 服务端仍在等待")
	}
	select {
	case err := <-ended:
		if !errors.Is(err, schema.ErrStreamCanceled) || ctx.Err() != nil || rec.count() != 1 {
			t.Fatalf("流终态 = %v，调用方上下文错误 = %v，请求数 = %d", err, ctx.Err(), rec.count())
		}
	default:
		t.Fatal("主动关闭后未收到流终态通知")
	}
}
