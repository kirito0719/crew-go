//go:build integration

package thinking_smoke_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/example/envloader"
	"crew-go/model"
	"crew-go/model/anthropic"
	"crew-go/schema"
)

type claudeService struct {
	key, name, url string
}

func officialClaude(t *testing.T) claudeService {
	t.Helper()
	envloader.Load()
	key := os.Getenv("ANTHROPIC_API_KEY")
	if key == "" {
		t.Skip("Claude 官方端点缺少 ANTHROPIC_API_KEY")
	}
	name := os.Getenv("ANTHROPIC_SMOKE_MODEL")
	switch name {
	case "":
		name = "claude-haiku-5-5"
	case "claude-haiku-5-5", "claude-opus-5-5":
	default:
		t.Fatalf("A07 未定义模型 %q 的第四轮 thinking 验收条件", name)
	}
	return claudeService{key, name, "https://api.anthropic.com"}
}

func (s claudeService) client(tr http.RoundTripper) *anthropic.Client {
	return anthropic.NewClient(s.key, s.name, anthropic.WithBaseURL(s.url), anthropic.WithHTTPClient(&http.Client{Transport: tr}),
		anthropic.WithThinkingDisplay(anthropic.DisplaySummarized), anthropic.WithEffort(anthropic.EffortHigh),
		anthropic.WithPrefixMismatch(anthropic.PrefixMismatchError), anthropic.WithFallbacks(false), anthropic.WithMaxTokens(2048))
}

type claudeTurn struct {
	Role    string           `json:"role"`
	Content []map[string]any `json:"content"`
}

// 多步整数运算让前三轮有实际推理任务；每个追问都依赖上一轮给出的数字。
var claudeQuestions = []struct{ prompt, answer string }{
	{"计算 137 × 283 + 419 × 53。", "60978"},
	{"把上一轮的结果乘以 17，再减去 283。", "1036343"},
	{"将上一轮的结果除以 7，取整数商加上余数的 31 倍。", "148049"},
	{"把上一轮的结果乘以 43 加上 137，再取除以 9973 的余数。", "3470"},
}

func checkClaudeReplay(t *testing.T, s claudeService, base http.RoundTripper) {
	t.Helper()
	c := s.client(replayTransport{base})
	agent := agent_v2.NewBasicAgent(agent_v2.WithName("calculator"), agent_v2.WithModel(c),
		agent_v2.WithSystemPrompt("请先核算，答复正文只写十进制整数。"), agent_v2.WithHistory(agent_v2.NewInMemoryHistoryStore(), "smoke"))
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	ctx = compose_v2.WithThreadIDCtx(ctx, "claude-four-rounds")

	var history []claudeTurn
	var system, tools json.RawMessage
	var firstModel string
	for i, q := range claudeQuestions {
		final := i == len(claudeQuestions)-1
		disabled := final && s.name == "claude-haiku-5-5"
		want := map[string]any{"type": "adaptive", "display": "summarized", "block_binding": map[string]any{"prefix_mismatch_behavior": "error"}}
		var opts []agent_v2.RunOption
		if final {
			patch := map[string]any{"display": "omitted"}
			want["display"] = "omitted"
			if disabled {
				// merge patch 同时移除只适用于 adaptive 的字段。
				patch = map[string]any{"type": "disabled", "display": nil, "block_binding": nil}
				want = map[string]any{"type": "disabled"}
			}
			opts = append(opts, agent_v2.WithRunModelOptions(model.WithExtraBody(map[string]any{"thinking": patch})))
		}
		history = append(history, claudeTurn{"user", []map[string]any{{"type": "text", "text": q.prompt}}})
		check := func(body io.Reader) error {
			var req struct {
				Model         string
				Stream        bool
				Messages      []claudeTurn
				Thinking      map[string]any
				System, Tools json.RawMessage
				Output        struct{ Effort string } `json:"output_config"`
			}
			if err := json.NewDecoder(body).Decode(&req); err != nil {
				return err
			}
			if req.Model != s.name || !req.Stream || req.Output.Effort != "high" || !reflect.DeepEqual(req.Thinking, want) {
				return fmt.Errorf("unexpected model, stream, effort or thinking configuration in round %d", i+1)
			}
			if i == 0 {
				system, tools = req.System, req.Tools
			}
			if len(system) == 0 || !bytes.Equal(req.System, system) || !bytes.Equal(req.Tools, tools) || !reflect.DeepEqual(req.Messages, history) {
				return fmt.Errorf("signed prefix or replayed messages differ in round %d", i+1)
			}
			return nil
		}
		ev, err := agent.Run(context.WithValue(ctx, replayRoundKey{}, check), agent_v2.NewRunSession(), schema.UserMessage(q.prompt), opts...)
		if err != nil {
			t.Fatalf("第 %d 轮请求失败: %v", i+1, err)
		}
		reply := agent_v2.FinalMessage(ev)
		if reply == nil || strings.TrimSpace(reply.Content) != q.answer || reply.Metadata == nil || reply.Metadata.Model == "" {
			t.Fatalf("第 %d 轮没有返回预期数字及模型标识", i+1)
		}
		if i == 0 {
			firstModel = reply.Metadata.Model
			if firstModel != s.name && !strings.HasPrefix(firstModel, s.name+"-") {
				t.Fatalf("请求 %s，服务返回模型 %s", s.name, firstModel)
			}
		}
		if reply.Metadata.Model != firstModel || len(anthropic.InputTransformations(reply)) > 0 {
			t.Fatalf("第 %d 轮模型切换或服务端改写了输入", i+1)
		}

		var saved struct{ Content []map[string]any }
		raw, _ := reply.Annotations[anthropic.AssistantContentAnnotation].(string)
		if err := json.Unmarshal([]byte(raw), &saved); err != nil {
			t.Fatalf("第 %d 轮缺少可回放的 Claude 内容块", i+1)
		}
		signed := false
		for _, block := range saved.Content {
			switch block["type"] {
			case "thinking":
				sig, _ := block["signature"].(string)
				if sig == "" || disabled || (final && block["thinking"] != "") {
					t.Fatalf("第 %d 轮 thinking 块与签名不符合配置", i+1)
				}
				signed = true
			case "redacted_thinking":
				if disabled {
					t.Fatalf("第 %d 轮关闭 thinking 后仍返回推理块", i+1)
				}
			}
		}
		wantSigned, wantVisible := !disabled, !final
		visible := strings.TrimSpace(reply.ReasoningContent) != ""
		if signed != wantSigned || visible != wantVisible {
			t.Fatalf("第 %d 轮签名=%t、可见推理=%t，期望 %t、%t", i+1, signed, visible, wantSigned, wantVisible)
		}
		history = append(history, claudeTurn{"assistant", saved.Content})
		t.Logf("第 %d 轮 model=%s answer=%s signed=%t", i+1, firstModel, q.answer, signed)
	}
}

func TestSmoke_ClaudeThinkingReplay(t *testing.T) {
	checkClaudeReplay(t, officialClaude(t), http.DefaultTransport)
}

func TestSmoke_ClaudeThinkingClose(t *testing.T) {
	s := officialClaude(t)
	tr := &closeTransport{base: http.DefaultTransport}
	if err := checkThinkingClose(t, s.name, s.client(tr), tr); err != nil {
		t.Fatal(err)
	}
}
