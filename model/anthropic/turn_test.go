package anthropic_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"crew-go/model"
	"crew-go/schema"
)

// 两条协议入口都只把可见文本和可派发工具当作截断前的产出，纯思考仍记失败用量。
func TestMaxTokensRequiresUsableOutput(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, tc := range []struct {
			name   string
			blocks []any
			stop   string
			fail   bool
		}{
			{"thinking", []any{map[string]any{"type": "thinking", "thinking": "思路", "signature": "sig"}}, "max_tokens", true},
			{"empty", []any{}, "max_tokens", true},
			{"partial", []any{map[string]any{"type": "text", "text": "部分答案"}}, "max_tokens", false},
			{"normal-empty", []any{}, "end_turn", false},
		} {
			t.Run(map[bool]string{false: "generate", true: "stream"}[stream]+"/"+tc.name, func(t *testing.T) {
				srv, _ := newServer(t, func(w http.ResponseWriter, r *http.Request, n int) {
					if stream {
						replySSE(w, sseFor(tc.blocks, tc.stop)...)
						return
					}
					replyJSON(w, http.StatusOK, message(tc.blocks, tc.stop, nil))
				})
				m, err := runProviderTurn(t, srv, stream)
				if tc.fail {
					u := model.UsageFromError(err)
					if err == nil || !strings.Contains(err.Error(), "max_tokens") || u == nil || u.Usage.OutputTokens != 5 {
						t.Fatalf("期望截断错误和 5 个输出 token，得到 err=%v usage=%+v", err, u)
					}
				} else if err != nil || m == nil || (tc.name == "partial" && m.Content != "部分答案") {
					t.Fatalf("有效输出 message=%+v err=%v", m, err)
				}
			})
		}
	}
}

// 合法的无参对象与畸形参数经 provider 后仍可区分，避免把畸形输入执行为无参调用。
func TestToolCallKeepsMalformedArguments(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, tc := range []struct {
			name  string
			input any
			want  string
		}{
			{"empty-object", map[string]any{}, "{}"},
			{"null", nil, "null"},
			{"array", []any{"x"}, `["x"]`},
		} {
			t.Run(map[bool]string{false: "generate", true: "stream"}[stream]+"/"+tc.name, func(t *testing.T) {
				content := []any{map[string]any{"type": "tool_use", "id": "id", "name": "f", "input": tc.input}}
				srv, _ := newServer(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
					if stream {
						replySSE(w, sseFor(content, "tool_use")...)
						return
					}
					replyJSON(w, 200, message(content, "tool_use", nil))
				})
				m, err := runProviderTurn(t, srv, stream)
				if err != nil {
					t.Fatal(err)
				}
				calls := schema.GetToolCalls(m)
				if len(calls) != 1 || calls[0].Function.Arguments != tc.want {
					t.Fatalf("工具输入 = %+v，期望 %s", calls, tc.want)
				}
			})
		}
	}
}

func runProviderTurn(t *testing.T, srv *httptest.Server, stream bool) (*schema.Message, error) {
	t.Helper()
	c := newClient(srv)
	in := []*schema.Message{schema.UserMessage("继续")}
	if !stream {
		return c.Generate(context.Background(), in)
	}
	reader, err := c.Stream(context.Background(), in)
	if err != nil {
		return nil, err
	}
	chunks, err := collect(t, reader)
	if !errors.Is(err, io.EOF) {
		return nil, err
	}
	return aggregate(chunks), nil
}

func TestRequestFinishesOnEffectiveUserTurn(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   []*schema.Message
		n    int
		text string
	}{
		{"user", []*schema.Message{schema.UserMessage("问题")}, 1, "问题"},
		{"system", []*schema.Message{schema.SystemMessage("指示")}, 1, ""},
		{"assistant", []*schema.Message{schema.UserMessage("问题"), schema.AssistantMessage("上轮答复"), schema.UserMessage("")}, 3, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, rec := newServer(t, textReply)
			_, err := newClient(srv).Generate(context.Background(), tc.in)
			if err != nil {
				t.Fatal(err)
			}
			body := rec.at(t, 0).body
			msgs, _ := at(body, "messages").([]any)
			if len(msgs) != tc.n || str(body, "messages", tc.n-1, "role") != "user" {
				t.Fatalf("实际请求 messages=%v", msgs)
			}
			got := str(body, "messages", tc.n-1, "content", 0, "text")
			if got == "" || tc.text != "" && got != tc.text {
				t.Fatalf("有效末轮文本=%q", got)
			}
		})
	}
}

// 外部存储 URI 需要调用方先读取，Claude PDF 只接受可访问的 HTTP 地址。
func TestPDFRejectsStorageURI(t *testing.T) {
	srv, rec := newServer(t, textReply)
	for _, tc := range []struct {
		url  string
		fail bool
	}{
		{"gs://bucket/a.pdf", true}, {"https://files.example/a.pdf", false},
	} {
		m := &schema.Message{Role: schema.RoleUser, ContentBlocks: []*schema.ContentBlock{{Type: "file", MediaType: "application/pdf", File: &schema.FileContentBlock{File: &schema.FileData{URL: tc.url}}}}}
		_, err := newClient(srv).Generate(context.Background(), []*schema.Message{m})
		if (err != nil) != tc.fail {
			t.Errorf("url=%s err=%v", tc.url, err)
		}
	}
	if got := str(rec.at(t, 0).body, "messages", 0, "content", 0, "source", "url"); got != "https://files.example/a.pdf" {
		t.Fatalf("首个实际发送的 PDF=%q", got)
	}
}

// 带签名的响应必须能在下一次请求中还原产生该签名时的完整前缀，含适配器补的 user 轮。
func TestSyntheticUserReplaysWithSignedAnswer(t *testing.T) {
	for _, stream := range []bool{false, true} {
		srv, rec := newServer(t, func(w http.ResponseWriter, r *http.Request, n int) {
			blocks := []any{map[string]any{"type": "thinking", "thinking": "思路", "signature": "签名"}, map[string]any{"type": "text", "text": "答复"}}
			if stream && n == 1 {
				replySSE(w, sseFor(blocks, "end_turn")...)
				return
			}
			replyJSON(w, 200, message(blocks, "end_turn", nil))
		})
		history := []*schema.Message{schema.SystemMessage("指示")}
		client := newClient(srv)
		var answer *schema.Message
		if stream {
			reader, err := client.Stream(context.Background(), history)
			if err != nil {
				t.Fatal(err)
			}
			chunks, err := collect(t, reader)
			if !errors.Is(err, io.EOF) {
				t.Fatal(err)
			}
			answer = aggregate(chunks)
		} else {
			var err error
			answer, err = client.Generate(context.Background(), history)
			if err != nil {
				t.Fatal(err)
			}
		}
		history = append(history, answer, schema.UserMessage("追问"))
		if _, err := client.Generate(context.Background(), history); err != nil {
			t.Fatal(err)
		}
		first := canon(t, at(rec.at(t, 0).body, "messages", 0))
		next := canon(t, at(rec.at(t, 1).body, "messages", 0))
		if next != first || str(rec.at(t, 1).body, "messages", 1, "content", 0, "signature") != "签名" {
			t.Fatalf("原请求前缀 %s，再次发送为 %s", first, next)
		}
	}
}

// 签名快照比对与普通历史都取同一份可见文本，平面和块式表示来回转换不会挪动签名块。
func TestAssistantTextBlocksOnWire(t *testing.T) {
	c, rec := replayServer(t)
	msg, err := c.Generate(t.Context(), []*schema.Message{schema.UserMessage("查 x")})
	if err != nil {
		t.Fatal(err)
	}
	text := &schema.TextContentBlock{Text: msg.Content}
	msg.Content = ""
	msg.ContentBlocks = append(msg.ContentBlocks, &schema.ContentBlock{Type: "text", Text: text})
	nextTurn(t, c, msg)
	if got := sentAssistant(t, rec, 1); got != canon(t, firstTurn) {
		t.Fatalf("同文本表示切换后签名快照改变：%s", got)
	}
	text.Text = "改过的块文本"
	nextTurn(t, c, msg)
	if got := sentAssistant(t, rec, 2); strings.Count(got, "改过的块文本") != 1 {
		t.Fatalf("改写的回放文本：%s", got)
	}
	msg.Annotations = nil
	nextTurn(t, c, msg)
	if got := sentAssistant(t, rec, 3); strings.Count(got, "改过的块文本") != 1 {
		t.Fatalf("无快照的块文本：%s", got)
	}
	msg.Content = "平面正文"
	nextTurn(t, c, msg)
	if got := sentAssistant(t, rec, 4); strings.Count(got, msg.Content) != 1 || strings.Contains(got, text.Text) {
		t.Fatalf("双表示的文本：%s", got)
	}
}

// 存档上异常的合成提示标记不应把任意字符串作为 user 消息重新送模。
func TestSyntheticUserIgnoresUnexpectedAnnotationValue(t *testing.T) {
	srv, rec := newServer(t, textReply)
	previous := schema.AssistantMessage("答复")
	previous.Annotations = map[string]any{"anthropic.synthetic_user": "外部填入的正文"}
	_, err := newClient(srv).Generate(t.Context(), []*schema.Message{schema.UserMessage("问题"), previous, schema.UserMessage("继续")})
	if err != nil {
		t.Fatal(err)
	}
	wire := canon(t, at(rec.at(t, 0).body, "messages"))
	if strings.Contains(wire, "外部填入的正文") {
		t.Fatalf("标记影响了 user 消息正文：%s", wire)
	}
}

// user 中显式标为其他类型的块保持本包的无效输入错误，不能把其 Text 字段转成用户正文。
func TestUserNonTextBlockIsNotSentAsText(t *testing.T) {
	srv, rec := newServer(t, textReply)
	m := schema.UserMessage("问题")
	m.ContentBlocks = []*schema.ContentBlock{{Type: "thinking", Text: &schema.TextContentBlock{Text: "内部字段"}}}
	_, err := newClient(srv).Generate(t.Context(), []*schema.Message{m})
	if err == nil || rec.count() != 0 {
		t.Fatalf("未知 user 块应在发出请求前报错，err=%v requests=%d", err, rec.count())
	}
}
