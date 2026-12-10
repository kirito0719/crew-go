package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/model"
	"crew-go/observability"
	"crew-go/schema"
)

type burstModel int

func (m burstModel) WithTools([]*schema.ToolInfo) (model.ChatModel, error) { return m, nil }

func (burstModel) Generate(context.Context, []*schema.Message, ...model.Option) (*schema.Message, error) {
	return nil, errors.New("expected streamed response")
}

func (m burstModel) Stream(context.Context, []*schema.Message, ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	reader, send := schema.NewStreamReader[*schema.Message](int(m))
	for range int(m) {
		send(schema.AssistantMessage("字"))
	}
	schema.CloseSend(reader)
	return reader, nil
}

func TestPlanWebSSECompletionSurvivesProgressBackpressure(t *testing.T) {
	for _, tc := range []struct {
		status string
		event  string
		pause  bool
	}{
		{status: statusSuccess, event: "final"},
		{status: statusInterrupted, event: "interrupted", pause: true},
	} {
		t.Run(tc.status, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			sess := agent_v2.NewRunSession()
			cp := compose_v2.NewInMemoryCheckpointer()
			ctx = compose_v2.WithCheckpointerCtx(compose_v2.WithSessionIDCtx(ctx, sess.RunID), cp)
			sink := newEventSink()
			obs := observability.New()
			hooks := obs.AgentHooks(&hookAdapter{sink: sink}, &interruptHook{
				requested: func(context.Context) (bool, error) { return tc.pause, nil },
			})
			orch := obs.OrchHooks(&orchAdapter{sink: sink})
			var status, pendingID string
			const chunks = 512

			// 模拟代理暂停读取，整次模型调用期间 SSE writer 不消费队列。
			runOrResume(ctx, burstModel(chunks), &runSlot{sess: sess, cp: cp, mode: "normal"}, "start",
				false, sink, orch, hooks, func(gotStatus, gotID string, _ int) error {
					status, pendingID = gotStatus, gotID
					return nil
				})
			sink.close()
			if status != tc.status || sink.dropCount.Load() == 0 {
				t.Fatalf("模型运行未复现队列背压，status=%q drops=%d", status, sink.dropCount.Load())
			}

			recorder := httptest.NewRecorder()
			writeSSE(ctx, recorder, sink)
			var events []uiEvent
			var chunksSeen int
			for line := range strings.SplitSeq(recorder.Body.String(), "\n") {
				if payload, ok := strings.CutPrefix(line, "data: "); ok {
					var event uiEvent
					if err := json.Unmarshal([]byte(payload), &event); err != nil {
						t.Fatal(err)
					}
					if event.Type == "node_event" && event.Data["type"] == "chunk" {
						chunksSeen++
					}
					events = append(events, event)
				}
			}
			if chunksSeen == 0 || chunksSeen >= chunks {
				t.Fatalf("应只有部分流式增量通过，收到 %d/%d", chunksSeen, chunks)
			}
			if len(events) < 2 {
				t.Fatalf("事件不足，无法得到请求终态: %+v", events)
			}
			result, done := events[len(events)-2], events[len(events)-1]
			if result.Type != tc.event || done.Type != "done" || done.Data["status"] != tc.status || done.Data["session_id"] != sess.RunID {
				t.Fatalf("流末尾缺少有序终态，最后两条为 %q 和 %q，状态为 %v", result.Type, done.Type, done.Data["status"])
			}
			if tc.pause {
				query, _ := result.Data["query"].(map[string]any)
				checkpoint, err := cp.LoadNS(ctx, sess.RunID, "")
				if pendingID == "" || query["interrupt_id"] != pendingID || err != nil || !resumableCheckpoint(checkpoint) {
					t.Fatalf("挂起事件应携带存档对应的待答 ID，query=%v pending=%q checkpointErr=%v", query, pendingID, err)
				}
			} else if result.Data["content"] != strings.Repeat("字", chunks) {
				t.Fatal("最终答复缺少被丢弃的增量")
			}
		})
	}
}

// stalledProxyWriter 用不读取的 net.Pipe 对端模拟初次刷新一直阻塞的代理。
type stalledProxyWriter struct {
	*httptest.ResponseRecorder
	net.Conn
	started chan struct{}
}

func (w *stalledProxyWriter) Write(b []byte) (int, error) { return w.Conn.Write(b) }

func (w *stalledProxyWriter) FlushError() error {
	close(w.started)
	_, err := w.Write([]byte("headers"))
	return err
}

func TestPlanWebRequestTimeoutReleasesBlockedFlush(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		backend, peer := net.Pipe()
		defer backend.Close()
		defer peer.Close()
		writer := &stalledProxyWriter{httptest.NewRecorder(), backend, make(chan struct{})}
		app := &chatServer{model: burstModel(1), obs: observability.New(), sessions: newMemorySessions(time.Minute),
			cp: compose_v2.NewInMemoryCheckpointer(), requestTimeout: 150 * time.Millisecond}
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/chat?q=test", nil)
		done := make(chan struct{})
		go func() {
			defer close(done)
			app.routes().ServeHTTP(writer, req)
		}()
		defer func() {
			_ = peer.Close() // 即使断言失败，也让模拟代理释放写入并等处理协程退出。
			<-done
		}()
		select {
		case <-writer.started:
		case <-time.After(2 * time.Second):
			t.Fatal("未开始刷新 SSE")
		}
		select {
		case <-done:
			if req.Context().Err() != nil {
				t.Fatal("应由服务端请求时限终止写入")
			}
		case <-time.After(sessionFinishTimeout + time.Second):
			t.Fatal("服务端请求时限和结算窗口均已结束，SSE 刷新仍未退出")
		}
	})
}
