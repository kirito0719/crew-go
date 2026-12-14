package openai_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/fallback"
	"crew-go/model"
	"crew-go/model/openai"
	"crew-go/schema"
)

func TestChatStreamFailureTailKeepsOriginalErrorAndOnlyTakesUsage(t *testing.T) {
	for _, tc := range []struct{ name, fail, reason string }{
		{"结束原因", sseFrame(finishChunk("content_filter")), "content filter"},
		{"错误字段", sseFrame(`{"error":{"message":"provider failed"}}`), "provider failed"},
		{"错误事件", "event: error\n" + sseFrame(`{"message":"provider failed"}`), "provider failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := sseFrame(contentChunk(t, "前缀")) + sseFrame(`{"model":"snapshot","choices":[],"usage":{"prompt_tokens":1}}`) + tc.fail +
				sseFrame(contentChunk(t, "不应交付")) + sseFrame(`{"error":"late failure"}`) + sseFrame("bad JSON") +
				sseFrame(`{"model":"actual","choices":[],"usage":{"prompt_tokens":31,"completion_tokens":9,"total_tokens":40,"prompt_tokens_details":{"cached_tokens":7},"completion_tokens_details":{"reasoning_tokens":4}}}`) + sseFrame("[DONE]")
			text, err := drainStream(t, t.Context(), newStreamClient(sseServer(t, body)))
			u := model.UsageFromError(err)
			if text != "前缀" || err == nil || !strings.Contains(err.Error(), tc.reason) || u == nil || u.Provider != "qwen" || u.Model != "actual" || u.Usage.InputTokens != 31 || u.Usage.OutputTokens != 9 || u.Usage.TotalTokens != 40 || u.Usage.CachedInputTokens != 7 || u.Usage.ThinkTokens != 4 {
				t.Fatalf("错误后只应采纳回执 text=%q err=%v usage=%+v", text, err, u)
			}
		})
	}
}

func TestChatStreamFailureTailCannotCrossDone(t *testing.T) {
	body := sseFrame(finishChunk("content_filter")) + sseFrame(" [DONE] ") + sseFrame(usageChunk)
	text, err := drainStream(t, t.Context(), newStreamClient(sseServer(t, body)))
	if text != "" || !errors.Is(err, model.ErrContentFiltered) || model.UsageFromError(err) != nil {
		t.Fatalf("错误后不能读取结束标记之后的回执 text=%q err=%v usage=%+v", text, err, model.UsageFromError(err))
	}
}

func TestChatStreamFailureTailCannotHoldRetry(t *testing.T) {
	// 没有用量也没有 [DONE]，关闭连接空闲超时，补读仍须自行收尾。
	server := stallServer(t, 0, sseFrame(finishChunk("content_filter")))
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	text, err := drainStream(t, ctx, newStreamClient(server, openai.WithStreamIdleTimeout(0)))
	if ctx.Err() != nil || text != "" || !errors.Is(err, model.ErrContentFiltered) || model.UsageFromError(err) != nil {
		t.Fatalf("缺少尾帧应在调用方超时前返回原错 ctx=%v text=%q err=%v usage=%+v", ctx.Err(), text, err, model.UsageFromError(err))
	}
}

func TestChatStreamFailedBeforeTailCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	server := stallServer(t, 0, sseFrame(finishChunk("content_filter")))
	client := newStreamClient(server, openai.WithStreamIdleTimeout(0))
	sr, err := client.Stream(ctx, []*schema.Message{schema.UserMessage("hi")})
	if err != nil {
		t.Fatal(err)
	}
	defer sr.Close()
	readCtx, stop := context.WithTimeout(t.Context(), 2*time.Second)
	defer stop()
	// 先确认上游已发失败帧，再取消 HTTP 请求。读取使用另一份仍有效的上下文，
	// 检查失败补读遇到的取消不会代替原始的 provider 错误。
	msg, err := sr.Recv(readCtx)
	if err != nil || msg == nil || msg.Metadata == nil || msg.Metadata.FinishReason != "content_filter" {
		t.Fatalf("失败帧 msg=%v err=%v", msg, err)
	}
	cancel()
	if _, err := sr.Recv(readCtx); !errors.Is(err, model.ErrContentFiltered) || model.UsageFromError(err) != nil {
		t.Fatalf("取消补读后应保留原错误和未知用量，实际 %v", err)
	}
}

func TestChatStreamFailedUsageBothWireFormats(t *testing.T) {
	llm := func(body string) model.ChatModel {
		transport := responsesTransport(func(*http.Request) (*http.Response, error) {
			return responsesOK(body), nil
		})
		return openai.NewClient("not-used", "m", openai.WithSystem("qwen"), openai.WithHTTPClient(&http.Client{Transport: transport}))
	}
	for _, reason := range []string{"aborted", "content_filter"} {
		for _, split := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/split=%t", reason, split), func(t *testing.T) {
				// 同一个结束原因，唯一变量为 3 输入、2 输出的用量随结束帧发送，还是独立发送。
				body := sseFrame(fmt.Sprintf(`{"choices":[{"delta":{},"finish_reason":%q}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`, reason))
				if split {
					body = sseFrame(finishChunk(reason)) + sseFrame(usageChunk)
				}
				bad := llm(body + sseFrame("[DONE]"))
				good := llm(sseFrame(contentChunk(t, "ok")) + sseFrame(finishChunk("stop")) + sseFrame(usageChunk) + sseFrame("[DONE]"))
				_, err := drainStream(t, t.Context(), bad)
				usage := model.UsageFromError(err)
				if err == nil || usage == nil || usage.Usage.InputTokens != 3 || usage.Usage.OutputTokens != 2 || usage.Usage.TotalTokens != 5 {
					t.Errorf("失败流缺少完整用量回执 err=%v usage=%+v", err, usage)
				}
				h := &failureUsageHook{}
				agent := agent_v2.NewBasicAgent(agent_v2.WithName("probe"), agent_v2.WithModel(fallback.New([]model.ChatModel{bad, good})), agent_v2.WithHooks(h))
				events, err := agent.Run(t.Context(), agent_v2.NewRunSession(), schema.UserMessage("hi"))
				var ans string
				if fm := agent_v2.FinalMessage(events); fm != nil {
					ans = fm.Content
				}
				if h.failed != 3 {
					t.Errorf("失败尝试的输入 token 计数为 %d，预期 3", h.failed)
				}
				if reason == "aborted" {
					if err != nil || ans != "ok" || h.success != 3 {
						t.Errorf("aborted 切换后 answer=%q err=%v success=%d", ans, err, h.success)
					}
				} else if !errors.Is(err, model.ErrContentFiltered) || h.success != 0 {
					t.Errorf("content_filter 应保留原错误且不能切换候选 err=%v success=%d", err, h.success)
				}
			})
		}
	}
}

func TestChatFailureTail_ShortFailover(t *testing.T) {
	for _, tail := range []string{"data: [DONE]\n\n", ""} {
		first := newStreamClient(stallServer(t, 0, sseFrame(finishChunk("aborted"))+tail), openai.WithStreamIdleTimeout(0))
		second := newStreamClient(sseServer(t, sseFrame(contentChunk(t, "ok"))+sseFrame(finishChunk("stop"))))
		fb := fallback.New([]model.ChatModel{first, second})
		ctx, cancel := context.WithTimeout(t.Context(), 180*time.Millisecond)
		start := time.Now()
		sr, err := fb.Stream(ctx, []*schema.Message{schema.UserMessage("go")})
		if err != nil {
			t.Errorf("tail=%q elapsed=%v err=%v", tail, time.Since(start), err)
		} else {
			got, err := drain(t, sr)
			if err != nil || got != "ok" {
				t.Errorf("tail=%q elapsed=%v text=%q err=%v", tail, time.Since(start), got, err)
			}
			sr.Close()
		}
		cancel()
	}
}

func TestChatFailureTail_MultiUsage(t *testing.T) {
	for _, prefix := range []string{finishChunk("content_filter"), `{"choices":[{"delta":{},"finish_reason":"content_filter"}],"usage":{}}`, `{"choices":[{"delta":{},"finish_reason":"content_filter"}],"usage":{"prompt_tokens":3}}`, finishChunk("content_filter") + "\n\ndata: " + `{"choices":[],"usage":{}}`} {
		u := sseFrame(prefix) + sseFrame(usageChunk) + sseFrame("[DONE]")
		_, err := drainStream(t, t.Context(), newStreamClient(sseServer(t, u)))
		got := model.UsageFromError(err)
		if got == nil || got.Usage.TotalTokens != 5 {
			t.Errorf("prefix=%s, usage=%+v err=%v", prefix, got, err)
		}
	}
}

type failureTailWaitBody struct {
	*strings.Reader
	closed chan struct{}
	once   sync.Once
}

func (b *failureTailWaitBody) Read(p []byte) (int, error) {
	if b.Len() != 0 {
		return b.Reader.Read(p)
	}
	<-b.closed
	return 0, io.EOF
}

func (b *failureTailWaitBody) Close() error { b.once.Do(func() { close(b.closed) }); return nil }

func TestChatFailureTail_CloseOnlyTransport(t *testing.T) {
	body := &failureTailWaitBody{Reader: strings.NewReader(sseFrame(finishChunk("content_filter"))), closed: make(chan struct{})}
	defer body.Close()
	tr := responsesTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: body}, nil
	})
	c := openai.NewClient("k", "m", openai.WithStreamIdleTimeout(0), openai.WithHTTPClient(&http.Client{Transport: tr}))
	sr, err := c.Stream(t.Context(), []*schema.Message{schema.UserMessage("hi")})
	if err != nil {
		t.Fatal(err)
	}
	defer sr.Close()
	if _, err = sr.Recv(t.Context()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, err = sr.Recv(ctx)
	if !errors.Is(err, model.ErrContentFiltered) {
		t.Errorf("grace not honored, got %v", err)
	}
	body.Close()
}
