package openai_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/hook"
	"crew-go/model/openai"
	specModel "crew-go/modules/model"
	"crew-go/schema"
	"crew-go/tool"
)

// 首轮只发送工具增量，随后一直等到请求被取消。Close 对应生产端的响应体清理。
type waitForStreamCancelBody struct {
	*strings.Reader
	closed chan struct{}
	ctx    context.Context
}

func (b *waitForStreamCancelBody) Read(p []byte) (int, error) {
	if b.Len() > 0 {
		return b.Reader.Read(p)
	}
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}

func (b *waitForStreamCancelBody) Close() error {
	close(b.closed)
	return nil
}

type closeAfterToolDeltaReader struct {
	specModel.MessageStreamReader
	closed chan struct{}
	n      int
}

func (r *closeAfterToolDeltaReader) Recv(ctx context.Context) (*schema.Message, error) {
	r.n++
	if r.n == 2 {
		if err := r.MessageStreamReader.Close(); err != nil {
			return nil, err
		}
		// 明确让流生产者先退出，再由消费者读取结论，避免依赖 goroutine 调度时机。
		select {
		case <-r.closed:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return r.MessageStreamReader.Recv(ctx)
}

type closeAfterToolDeltaHook struct {
	hook.NoOpHooks
	first chan struct{}
}

func (h *closeAfterToolDeltaHook) OnModelEndStream(ctx context.Context, _ *hook.AgentInfo, sr specModel.MessageStreamReader) (context.Context, specModel.MessageStreamReader, error) {
	if h.first == nil {
		return ctx, sr, nil
	}
	ch := h.first
	h.first = nil
	return ctx, &closeAfterToolDeltaReader{MessageStreamReader: sr, closed: ch}, nil
}

func TestChatStreamClosedBeforeFinishCannotDispatchTool(t *testing.T) {
	t.Run("首轮中止", func(t *testing.T) { checkToolStreamEnd(t, true) })
	t.Run("正常收尾", func(t *testing.T) { checkToolStreamEnd(t, false) })
}

func checkToolStreamEnd(t *testing.T, interrupted bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	var first chan struct{}
	if interrupted {
		first = make(chan struct{})
	}
	var requests, writes atomic.Int32
	var sawReceipt atomic.Bool
	good := sseFrame(contentChunk(t, "ok")) + sseFrame(finishChunk("stop")) + sseFrame("[DONE]")
	transport := responsesTransport(func(r *http.Request) (*http.Response, error) {
		if requests.Add(1) > 1 {
			var request struct {
				Messages []struct {
					Role    string `json:"role"`
					CallID  string `json:"tool_call_id"`
					Content any    `json:"content"`
				} `json:"messages"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				return nil, err
			}
			for _, msg := range request.Messages {
				if msg.Role == "tool" && msg.CallID == "first" && msg.Content == "receipt" {
					sawReceipt.Store(true)
				}
			}
			return responsesOK(good), nil
		}
		chunk := sseFrame(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"first","type":"function","function":{"name":"write","arguments":"{}"}}]}}]}`)
		if !interrupted {
			return responsesOK(chunk + sseFrame(finishChunk("tool_calls")) + sseFrame("[DONE]")), nil
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: &waitForStreamCancelBody{strings.NewReader(chunk), first, r.Context()}}, nil
	})
	llm := openai.NewClient("not-used", "m", openai.WithSystem("qwen"), openai.WithHTTPClient(&http.Client{Transport: transport}))
	tk := tool.NewToolkit()
	tk.Register(tool.NewFuncTool("write", "记录", nil, func(context.Context, map[string]any) (*tool.Result, error) {
		writes.Add(1)
		return tool.Success("receipt"), nil
	}))
	a := agent_v2.NewBasicAgent(agent_v2.WithName("test"), agent_v2.WithModel(llm), agent_v2.WithHooks(&closeAfterToolDeltaHook{first: first}), agent_v2.WithToolkit(tk), agent_v2.WithMaxRounds(2))
	ev, err := a.Run(ctx, agent_v2.NewRunSession(), schema.UserMessage("hi"))
	if !interrupted {
		final := agent_v2.FinalMessage(ev)
		if err != nil || writes.Load() != 1 || requests.Load() != 2 || !sawReceipt.Load() || final == nil || final.Content != "ok" {
			t.Fatalf("正常收尾 writes=%d requests=%d receipt=%v err=%v final=%v", writes.Load(), requests.Load(), sawReceipt.Load(), err, final)
		}
		return
	}
	if writes.Load() != 0 || requests.Load() != 1 || !errors.Is(err, schema.ErrStreamCanceled) {
		t.Fatalf("首轮关流后 writes=%d requests=%d err=%v final=%v", writes.Load(), requests.Load(), err, agent_v2.FinalMessage(ev))
	}
}
