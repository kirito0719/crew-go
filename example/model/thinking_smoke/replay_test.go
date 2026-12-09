//go:build integration

package thinking_smoke_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/example/envloader"
	"crew-go/example/internal/testllm"
	"crew-go/model"
	"crew-go/model/deepseek"
	"crew-go/model/qwen"
	"crew-go/schema"
)

var questions = []struct{ prompt, answer string }{
	{"从 7 开始，加 2。只回答十进制整数。", "9"},
	{"把刚得到的结果乘以 2。只回答十进制整数。", "18"},
	{"从上一轮的结果减去 5。只回答十进制整数。", "13"},
	{"把上一轮的结果乘以 3。只回答十进制整数。", "39"},
}

type wireMessage struct {
	Role      string `json:"role"`
	Content   string `json:"content"`
	Reasoning string `json:"reasoning_content"`
}

type replayRound struct {
	history []wireMessage
	enabled bool
}

type replayRoundKey struct{}

type replayTransport struct {
	base http.RoundTripper
}

func (tr replayTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	check, ok := req.Context().Value(replayRoundKey{}).(func(io.Reader) error)
	if !ok || req.GetBody == nil {
		if req.Body != nil {
			_ = req.Body.Close() // 原请求没有转发，结束请求体生命周期。
		}
		return nil, fmt.Errorf("missing replay round or request body")
	}
	body, err := req.GetBody()
	if err == nil {
		err = check(body)
		_ = body.Close() // 这里只读内存副本。
	}
	if err != nil {
		_ = req.Body.Close() // 校验失败，原请求不会交给下游。
		return nil, err
	}
	return tr.base.RoundTrip(req)
}

func (round replayRound) check(body io.Reader, provider string) error {
	var req struct {
		Messages     []wireMessage `json:"messages"`
		QwenThinking *bool         `json:"enable_thinking"`
		Thinking     struct {
			Type string `json:"type"`
		} `json:"thinking"`
		Stream bool `json:"stream"`
	}
	if err := json.NewDecoder(body).Decode(&req); err != nil {
		return fmt.Errorf("decode model request: %w", err)
	}
	messages := slices.DeleteFunc(req.Messages, func(m wireMessage) bool { return m.Role == "system" })
	if !req.Stream || !slices.Equal(messages, round.history) {
		return fmt.Errorf("outgoing stream or replayed conversation differs from the completed rounds")
	}
	if provider == "deepseek" {
		want := "disabled"
		if round.enabled {
			want = "enabled"
		}
		if req.Thinking.Type != want {
			return fmt.Errorf("expected thinking.type=%s", want)
		}
	} else if req.QwenThinking == nil || *req.QwenThinking != round.enabled {
		return fmt.Errorf("expected enable_thinking=%t", round.enabled)
	}
	return nil
}

// 每轮从真实终答构造对照，下一次 HTTP 请求逐条核对正文和 reasoning_content。
func checkReplay(t *testing.T, provider string, base http.RoundTripper) {
	t.Helper()
	m := testllm.NewWithHTTPClient(provider, 0, &http.Client{Transport: replayTransport{base}})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	ctx = compose_v2.WithThreadIDCtx(ctx, "thinking-smoke")
	agent := agent_v2.NewBasicAgent(agent_v2.WithName("calculator"), agent_v2.WithModel(m),
		agent_v2.WithHistory(agent_v2.NewInMemoryHistoryStore(), "smoke"))
	var history []wireMessage
	var previousModel string
	for i, q := range questions {
		enabled := i < len(questions)-1
		history = append(history, wireMessage{Role: "user", Content: q.prompt})
		round := replayRound{history: slices.Clone(history), enabled: enabled}
		runCtx := context.WithValue(ctx, replayRoundKey{}, func(body io.Reader) error { return round.check(body, provider) })
		events, err := agent.Run(runCtx, agent_v2.NewRunSession(), schema.UserMessage(q.prompt),
			agent_v2.WithRunModelOptions(thinkingOption(provider, enabled), model.WithMaxTokens(2048)))
		if err != nil {
			t.Fatalf("第 %d 轮请求失败: %v", i+1, err)
		}
		reply := agent_v2.FinalMessage(events)
		if reply == nil {
			t.Fatalf("第 %d 轮未交付终答", i+1)
		}
		hasReasoning := strings.TrimSpace(reply.ReasoningContent) != ""
		if strings.TrimSpace(reply.Content) != q.answer || hasReasoning != enabled {
			t.Fatalf("第 %d 轮应答 %s、thinking=%t，实际答复 %q、返回推理内容=%t", i+1, q.answer, enabled, reply.Content, hasReasoning)
		}
		history = append(history, wireMessage{Role: "assistant", Content: reply.Content, Reasoning: reply.ReasoningContent})
		modelName := ""
		if reply.Metadata != nil {
			modelName = reply.Metadata.Model
		}
		if modelName != "" {
			if previousModel != "" && modelName != previousModel {
				t.Fatalf("第 %d 轮服务模型从 %q 切换至 %q", i+1, previousModel, modelName)
			}
			previousModel = modelName
		}
		t.Logf("第 %d 轮 model=%q thinking=%t answer=%s", i+1, modelName, enabled, q.answer)
	}
}

func thinkingOption(provider string, enabled bool) model.Option {
	if provider == "deepseek" {
		return deepseek.WithThinkingOption(enabled)
	}
	return qwen.WithEnableThinkingOption(enabled)
}

func thinkingProvider(t *testing.T) string {
	t.Helper()
	envloader.Load()
	if strings.TrimSpace(os.Getenv("CREW_TEST_PROVIDER")) == "openai" {
		t.Skip("本用例验证 Qwen 和 DeepSeek 的 thinking 开关")
	}
	return testllm.Provider(t)
}

// TestSmoke_ThinkingReplay 验证所选服务的 Qwen 或 DeepSeek 接口。OnePaaS 使用网关上的 Qwen。
func TestSmoke_ThinkingReplay(t *testing.T) {
	provider := thinkingProvider(t)
	t.Logf("服务 %s", provider)
	checkReplay(t, provider, http.DefaultTransport)
}

func TestAdv_ThinkingReplayFixture(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(calls.Add(1)) - 1
		if i >= len(questions) || r.URL.Path != "/v1/chat/completions" {
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if i < len(questions)-1 {
			fmt.Fprintf(w, `data: {"choices":[{"delta":{"reasoning_content":"trace-%d"}}]}`+"\n\n", i)
		}
		fmt.Fprintf(w, `data: {"model":"fixture","choices":[{"delta":{"content":"%s"},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n", questions[i].answer)
	}))
	defer server.Close()
	t.Setenv("PAAS_API_KEY", "fixture")
	t.Setenv("PAAS_BASE_URL", server.URL+"/v1")
	t.Setenv("PAAS_MODEL", "fixture")
	checkReplay(t, "onepaas", server.Client().Transport)
	if got := int(calls.Load()); got != len(questions) {
		t.Fatalf("requests=%d", got)
	}
}

// 检查反例只改一个字段，防止仅靠最终算术结果把丢失推理历史或忽略开关误判为通过。
func TestAdv_ThinkingReplayRejectsWrongWire(t *testing.T) {
	round := replayRound{history: []wireMessage{{Role: "assistant", Content: "18", Reasoning: "prior"}}, enabled: false}
	for _, tc := range []struct {
		provider, extra, reason string
		valid                   bool
	}{
		{"onepaas", `"enable_thinking":false`, "prior", true},
		{"onepaas", `"enable_thinking":false`, "", false},
		{"onepaas", `"enable_thinking":true`, "prior", false},
		{"deepseek", `"thinking":{"type":"disabled"}`, "prior", true},
		{"deepseek", `"enable_thinking":false`, "prior", false},
	} {
		body := fmt.Sprintf(`{"stream":true,%s,"messages":[{"role":"assistant","content":"18","reasoning_content":%q}]}`, tc.extra, tc.reason)
		if err := round.check(strings.NewReader(body), tc.provider); (err == nil) != tc.valid {
			t.Errorf("%s valid=%t err=%v", tc.provider, tc.valid, err)
		}
	}
}
