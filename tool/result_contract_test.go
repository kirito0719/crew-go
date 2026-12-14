package tool_test

import (
	"context"
	"errors"
	"io"
	"testing"

	"crew-go/tool"
)

func TestToolkitResultAcrossCallAndStreamFallback(t *testing.T) {
	tk := tool.NewToolkit()
	original := &tool.Result{Output: "declined", Metadata: map[string]any{tool.ReturnDirectMetaKey: true}}
	tk.Register(tool.NewFuncTool("pay", "pay", nil, func(context.Context, map[string]any) (*tool.Result, error) { return original, nil }))
	check := func(r *tool.Result, err error) {
		t.Helper()
		if err != nil || r == nil || r.Success || r.Error == nil || r.Error.Code != tool.ErrCodeInternal || r.Error.Message != "declined" || r.Metadata[tool.ReturnDirectMetaKey] != true || original.Error != nil {
			t.Fatalf("invalid receipt: %+v err=%v original=%+v", r, err, original)
		}
	}
	check(tk.Call(t.Context(), "pay", nil))
	sr, err := tk.StreamCall(t.Context(), "pay", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sr.Close()
	check(sr.Recv(t.Context()))
	if _, err = sr.Recv(t.Context()); !errors.Is(err, io.EOF) {
		t.Fatalf("expected one chunk: %v", err)
	}
	if got, err := tool.NormalizeResult(original, context.Canceled); got != original || !errors.Is(err, context.Canceled) {
		t.Fatalf("lost cancellation: %v", err)
	}
}
