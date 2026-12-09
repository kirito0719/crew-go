//go:build integration

package thinking_smoke_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// 用 Messages SSE 分开发送推理文本、签名和正文，覆盖 SDK 的真实聚合路径。
func claudeEvent(w http.ResponseWriter, event, fields string, args ...any) {
	fmt.Fprintf(w, "event: %s\ndata: {\"type\":%q%s}\n\n", event, event, fmt.Sprintf(fields, args...))
}

func startClaudeResponse(w http.ResponseWriter, model string) {
	w.Header().Set("Content-Type", "text/event-stream")
	claudeEvent(w, "message_start", `,"message":{"type":"message","role":"assistant","id":"msg","model":%q,"content":[],"usage":{"input_tokens":10,"output_tokens":1}}`, model)
}

func TestAdv_ClaudeThinkingReplayFixture(t *testing.T) {
	for _, name := range []string{"claude-haiku-5-5", "claude-opus-5-5"} {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := int(calls.Add(1))
				var req struct {
					Messages []claudeTurn
					Thinking struct{ Type, Display string }
				}
				if r.Method != http.MethodPost || r.URL.Path != "/v1/messages" || n > len(claudeQuestions) ||
					json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) != 2*n-1 {
					http.Error(w, "unexpected request", http.StatusBadRequest)
					return
				}
				expectType, expectDisplay := "adaptive", "summarized"
				if n == 4 {
					expectDisplay = "omitted"
					if name == "claude-haiku-5-5" {
						expectType, expectDisplay = "disabled", ""
					}
				}
				if req.Thinking.Type != expectType || req.Thinking.Display != expectDisplay {
					http.Error(w, "unexpected thinking configuration", http.StatusBadRequest)
					return
				}
				for i := 1; i < len(req.Messages); i += 2 {
					blocks := req.Messages[i].Content
					if len(blocks) != 2 || blocks[0]["signature"] != fmt.Sprintf("sig-%d+/=", (i+1)/2) {
						http.Error(w, "previous signature changed", http.StatusBadRequest)
						return
					}
				}
				startClaudeResponse(w, name)
				textIndex := 0
				if n < 4 || name == "claude-opus-5-5" {
					claudeEvent(w, "content_block_start", `,"index":0,"content_block":{"type":"thinking","thinking":"","signature":""}`)
					if n < 4 {
						claudeEvent(w, "content_block_delta", `,"index":0,"delta":{"type":"thinking_delta","thinking":"fixture"}`)
					}
					claudeEvent(w, "content_block_delta", `,"index":0,"delta":{"type":"signature_delta","signature":"sig-%d+/="}`, n)
					claudeEvent(w, "content_block_stop", `,"index":0`)
					textIndex++
				}
				claudeEvent(w, "content_block_start", `,"index":%d,"content_block":{"type":"text","text":""}`, textIndex)
				claudeEvent(w, "content_block_delta", `,"index":%d,"delta":{"type":"text_delta","text":%q}`, textIndex, claudeQuestions[n-1].answer)
				claudeEvent(w, "content_block_stop", `,"index":%d`, textIndex)
				claudeEvent(w, "message_delta", `,"delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}`)
				claudeEvent(w, "message_stop", "")
			}))
			defer server.Close()
			checkClaudeReplay(t, claudeService{"fixture", name, server.URL}, server.Client().Transport)
			if calls.Load() != 4 {
				t.Fatalf("实际请求数 = %d", calls.Load())
			}
		})
	}
}

func TestAdv_ClaudeThinkingCloseFixture(t *testing.T) {
	const name = "claude-haiku-5-5"
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		startClaudeResponse(w, name)
		claudeEvent(w, "content_block_start", `,"index":0,"content_block":{"type":"thinking","thinking":"","signature":""}`)
		claudeEvent(w, "content_block_delta", `,"index":0,"delta":{"type":"thinking_delta","thinking":"fixture"}`)
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("刷新首个推理片段: %v", err)
			return
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer server.Close()
	defer close(release)
	tr := &closeTransport{base: server.Client().Transport}
	s := claudeService{"fixture", name, server.URL}
	if err := checkThinkingClose(t, name, s.client(tr), tr); err != nil {
		t.Fatal(err)
	}
}
