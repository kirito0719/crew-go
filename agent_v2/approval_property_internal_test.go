package agent_v2

import (
	"testing"

	"crew-go/compose_v2"
	"crew-go/schema"
)

// 逐一翻转任务、实例、工具、声明作用域、指纹和授权档位，检查每种组合。
// 同一张会话表里的不同任务要真正共享底层存储，避免隔离断言因表为空而通过。
func TestApprovalRuleScopeMatrix(t *testing.T) {
	for mask := range 64 {
		checkApprovalScope(t, "owner", "lookup", "read:current", "\x01*", byte(mask))
	}
}

func TestToolHookPhaseBoundaries(t *testing.T) {
	phase := func(name, id string) string {
		return compose_v2.SubCallScope(toolHookCtx(t.Context(), "OnToolStart", name, id, 0))
	}
	if phase("a\x00b", "c") == phase("a", "b\x00c") {
		t.Fatal("工具名和调用 ID 的边界改变后仍指向同一处钩子")
	}
	if phase("entry", "sealed") != "tool_hook\x00OnToolStart\x00entry\x00sealed\x000" {
		t.Fatal("普通工具钩子没有沿用旧档相位")
	}
}

func FuzzApprovalRuleScope(f *testing.F) {
	f.Add("agent", "lookup", "read", "", byte(0))
	f.Add("a\x00b", "c", "", "\x01*", byte(16))
	f.Add("a", "b\x00c", "write:合同", "\x00", byte(48))
	f.Add("", "", "", "\xff", byte(63))
	f.Fuzz(checkApprovalScope)
}

func checkApprovalScope(t *testing.T, owner, name, scope, fp string, mask byte) {
	t.Helper()
	if len(owner)+len(name)+len(scope)+len(fp) > 4096 {
		t.Skip()
	}
	s := NewRunSession()
	other := NewSharedChildSession(s)
	other.RunID += "-second"
	cfg := &Config{approvalOwner: owner, ApprovalScope: func(tc schema.ToolCall) string {
		if tc.Function.Arguments == "{}" {
			return fp
		}
		return fp + "\x00"
	}}
	call := schema.ToolCall{ID: "first", Function: schema.FunctionCall{Name: name, Arguments: "{}"}}
	wide := mask&32 != 0
	publish := prepareApprovalRule(s, cfg, call, scope, wide)
	if isToolApproved(s, cfg, call, scope) {
		t.Fatal("工具派发前规则已经生效")
	}
	publish()
	if !isToolApproved(s, cfg, call, scope) {
		t.Fatal("同一调用未命中刚提交的规则")
	}

	target, targetOwner, targetCall, targetScope := s, owner, call, scope
	targetCall.ID = "next"
	if mask&1 != 0 {
		target = other
	}
	if mask&2 != 0 {
		targetOwner += "\x00"
	}
	if mask&4 != 0 {
		targetCall.Function.Name += "\x00"
	}
	if mask&8 != 0 {
		targetScope += "\x00"
	}
	if mask&16 != 0 {
		targetCall.Function.Arguments = `{"request":2}`
	}
	next := &Config{approvalOwner: targetOwner, ApprovalScope: cfg.ApprovalScope}
	want := mask&15 == 0 && (wide || mask&16 == 0)
	if got := isToolApproved(target, next, targetCall, targetScope); got != want {
		t.Fatalf("组合 %06b 授权结果 %v，期望 %v", mask, got, want)
	}

	// 同一个工具在另一个任务中另获授权。撤销第一个任务时，延迟发布也不能复活旧规则。
	prepareApprovalRule(other, cfg, call, scope, wide)()
	delayed := prepareApprovalRule(s, cfg, call, scope, !wide)
	ClearApprovalRules(s)
	delayed()
	if isToolApproved(s, cfg, call, scope) || !isToolApproved(other, cfg, call, scope) {
		t.Fatal("清除授权后延迟提交生效或清除了其他任务的授权")
	}
}
