package llmtrace

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"crew-go/hook"
	"crew-go/model"
	"crew-go/schema"
)

type modelStub struct {
	model.ChatModel
	msg    *schema.Message
	stream *schema.StreamReader[*schema.Message]
	err    error
}

func (s modelStub) Generate(context.Context, []*schema.Message, ...model.Option) (*schema.Message, error) {
	return s.msg, s.err
}

func (s modelStub) Stream(context.Context, []*schema.Message, ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	return s.stream, s.err
}

func TestGenerateUsageWithAndWithoutAgentHooks(t *testing.T) {
	ctx := context.Background()
	msg := schema.AssistantMessage("ok")
	msg.Metadata = &schema.MessageMetadata{Usage: &schema.MessageUsage{InputTokens: 3, OutputTokens: 2, TotalTokens: 5}}
	tr := &Tracer{}
	m := &tracked{"fixture", modelStub{msg: msg}, tr}
	if _, err := m.Generate(ctx, nil); err != nil {
		t.Fatal(err)
	}
	h := tr.Hooks()
	callCtx, err := h.OnModelStart(ctx, nil, &schema.ModelInput{})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := m.Generate(callCtx, nil)
	if err != nil {
		t.Fatal(err)
	}
	out := &schema.ModelOutput{Message: resp, Usage: resp.Metadata.Usage}
	if _, err := h.OnModelEnd(callCtx, nil, out); err != nil {
		t.Fatal(err)
	}
	out.Extra = map[string]any{hook.ModelResponseReusedKey: true}
	if _, err := h.OnModelEnd(callCtx, nil, out); err != nil {
		t.Fatal(err)
	}
	if tr.receipts != 2 || tr.inTok != 6 || tr.outTok != 4 || tr.totalTok != 10 || tr.served["fixture"] != 2 {
		t.Fatal(tr.Report())
	}
}

func TestStreamTerminalAccounting(t *testing.T) {
	tr := &Tracer{}
	ctx := context.Background()
	usage := &schema.MessageUsage{InputTokens: 9, OutputTokens: 1, TotalTokens: 10}
	cause := errors.New("provider stopped")
	for _, success := range []bool{true, false} {
		raw, send := schema.NewStreamReader[*schema.Message](1)
		m := &tracked{"fixture", modelStub{stream: raw}, tr}
		sr, err := m.Stream(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if success && (tr.served["fixture"] != 0 || !strings.Contains(tr.Report(), "未采集到用量回执")) {
			t.Fatal(tr.Report())
		}
		send(schema.AssistantMessage("partial"))
		if !success {
			schema.SendError(raw, model.WithFailureUsage(cause, usage, "fixture", "fixture"))
		}
		schema.CloseSend(raw)
		if _, err := sr.Recv(ctx); err != nil {
			t.Fatal(err)
		}
		_, err = sr.Recv(ctx)
		if success && err != io.EOF || !success && !errors.Is(err, cause) {
			t.Fatalf("success=%v err=%v", success, err)
		}
		sr.Close()
	}
	if tr.served["fixture"] != 1 || tr.failed["fixture"] != 1 || tr.receipts != 1 || tr.totalTok != 10 {
		t.Fatal(tr.Report())
	}
}

func TestAgentFailureReceiptCountedOnce(t *testing.T) {
	tr := &Tracer{}
	h := tr.Hooks()
	ctx, err := h.OnModelStart(context.Background(), nil, &schema.ModelInput{})
	if err != nil {
		t.Fatal(err)
	}
	cause := errors.New("fixture failure")
	m := &tracked{"fixture", modelStub{err: model.WithFailureUsage(cause, &schema.MessageUsage{TotalTokens: 7}, "", "")}, tr}
	_, err = m.Generate(ctx, nil)
	// fallback 和调用方可以先后报告同一次尝试。
	err = model.ReportFailedUsage(ctx, err)
	err = model.ReportFailedUsage(ctx, err)
	if !errors.Is(err, cause) || tr.receipts != 1 || tr.totalTok != 7 || tr.failed["fixture"] != 1 {
		t.Fatalf("err=%v %s", err, tr.Report())
	}
}
