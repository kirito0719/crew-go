package main

import (
	"context"
	dbsql "database/sql"
	"errors"
	"net/http"
	"testing"
	"time"

	"crew-go/agent_v2"
	"crew-go/compose_v2"
	"crew-go/internal/evalreport"
	"crew-go/internal/evaltest"
	"crew-go/model"
	"crew-go/schema"
	"crew-go/tool"
)

// orderModel 把用户的构建请求交给工具，下一轮直接返回工具实际产出的结果。
type orderModel struct{}

func (m orderModel) WithTools([]*schema.ToolInfo) (model.ChatModel, error) { return m, nil }
func (m orderModel) Stream(context.Context, []*schema.Message, ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, model.ErrStreamUnsupported
}
func (m orderModel) Generate(_ context.Context, msgs []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	last := msgs[len(msgs)-1]
	if last.Role == schema.RoleTool {
		return schema.AssistantMessage(last.Content), nil
	}
	if last.Content != "build release" {
		return nil, errors.New("unexpected build request")
	}
	return schema.AssistantToolCallMessage([]schema.ToolCall{{ID: "build", Type: "function",
		Function: schema.FunctionCall{Name: "queue_build", Arguments: `{"target":"release"}`}}}), nil
}

// orderObservation 随真实审批和下游验证更新，失败提前退出时仍留下观测行。
type orderObservation struct {
	awaitingReconciliation bool
	trial                  evalreport.Trial
	started                time.Time
}

func observeOrder(t *testing.T) *orderObservation {
	o := &orderObservation{started: time.Now(), trial: evalreport.Trial{Group: "durable_job/sqlite/mock", Case: t.Name(), State: "censored", Usage: evalreport.Usage{Complete: true, CacheKnown: true}}}
	t.Cleanup(func() {
		ms := float64(time.Since(o.started)) / float64(time.Millisecond)
		if o.awaitingReconciliation {
			ms = max(ms, 10000)
		}
		o.trial.ElapsedMS = &ms
		o.trial.Trace = !t.Failed()
		o.trial.Success = o.trial.Trace && o.trial.State == "terminal"
		evaltest.Log(t, o.trial)
	})
	return o
}

func approveOrder(t *testing.T, obs *orderObservation, r *runner, answer string, canWrite bool) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ctx = compose_v2.WithCheckpointerCtx(ctx, r.cp)
	sess := agent_v2.NewRunSession()
	kit := tool.NewToolkit()
	calls := 0
	authorized := true
	revoked := errors.New("permission revoked")
	kit.Register(tool.NewFuncTool("queue_build", "提交构建工单", map[string]any{"type": "object",
		"properties": map[string]any{"target": map[string]any{"type": "string"}}, "required": []string{"target"}},
		func(ctx context.Context, args map[string]any) (*tool.Result, error) {
			calls++
			if args["target"] != "release" {
				return nil, errors.New("unexpected build target")
			}
			if !authorized {
				return nil, revoked
			}
			if err := r.create(ctx, sess.RunID, "release", time.Now().Add(time.Hour)); err != nil {
				return nil, err
			}
			return tool.Success(sess.RunID), nil
		}))
	buildAgent := func(mode agent_v2.ApprovalMode) *agent_v2.BasicAgent {
		return agent_v2.NewBasicAgent(agent_v2.WithName("orders"), agent_v2.WithToolkit(kit),
			agent_v2.WithModel(orderModel{}), agent_v2.WithApprovalMode(mode))
	}
	_, err := buildAgent(agent_v2.ApprovalAsk).Run(ctx, sess, schema.UserMessage("build release"))
	wait := time.Now()
	interrupt, ok := compose_v2.IsInterrupt(err)
	if ok {
		obs.trial.Questions = len(interrupt.AllQueries())
		obs.trial.Pending = obs.trial.Questions
		obs.trial.State = "pending"
	}
	if !ok || len(interrupt.AllQueries()) != 1 || interrupt.Query.ToolName != "queue_build" || calls != 0 {
		t.Fatalf("未在真实的工具审批点暂停: %v, calls=%d", err, calls)
	}
	authorized = canWrite
	ms := float64(time.Since(wait)) / float64(time.Millisecond)
	obs.trial.WaitMS = &ms
	obs.trial.Pending = 0
	obs.trial.State = "censored"
	_, err = buildAgent(agent_v2.ApprovalAuto).Resume(ctx, sess.RunID, agent_v2.WithResumeSession(sess),
		agent_v2.WithResumeUserInputs(map[string]*schema.Message{interrupt.Query.InterruptID: schema.UserMessage(answer)}))
	if !canWrite && answer == agent_v2.ApprovalOptionApprove {
		if !errors.Is(err, revoked) {
			t.Fatalf("撤权应阻止实际写入: %v", err)
		}
	} else if err != nil {
		t.Fatal(err)
	}
	wantCalls := 1
	if answer == agent_v2.ApprovalOptionDeny {
		wantCalls = 0
	}
	if calls != wantCalls {
		t.Fatalf("审批后实际调用 %d 次，期望 %d 次", calls, wantCalls)
	}
	return sess.RunID
}

// receiptFaults 让第一次真实提交成功后丢失应答，再由测试独立控制写权限与回执查询。
type receiptFaults struct {
	buildService
	submits           int
	readErr, writeErr error
	lostReply         error
}

func (s *receiptFaults) submit(ctx context.Context, id, input string) (string, error) {
	s.submits++
	if s.writeErr != nil {
		return "", s.writeErr
	}
	h, err := s.buildService.submit(ctx, id, input)
	if err == nil && s.submits == 1 && s.lostReply != nil {
		return "", s.lostReply
	}
	return h, err
}

func (s *receiptFaults) lookup(ctx context.Context, id string) (*externalJob, error) {
	if s.readErr != nil {
		return nil, s.readErr
	}
	return s.buildService.lookup(ctx, id)
}

func TestApprovedOrderTakeoverAfterLostReceipt(t *testing.T) {
	a, b, provider := fixture(t)
	ctx := t.Context()
	obs := observeOrder(t)
	id := approveOrder(t, obs, a, agent_v2.ApprovalOptionApprove, true)
	service := &receiptFaults{buildService: provider, lostReply: errors.New("reply lost")}
	a.service, b.service = service, service
	if err := a.drive(ctx, id); !errors.Is(err, service.lostReply) {
		t.Fatalf("首次提交应丢失应答: %v", err)
	}
	remote, err := provider.lookup(ctx, id)
	if err != nil || remote == nil || remote.handle == "" {
		t.Fatalf("下游没有原工单: %+v %v", remote, err)
	}
	if err := a.db.Close(); err != nil {
		t.Fatal(err)
	}
	service.writeErr = errors.New("permission revoked")
	service.readErr = errors.New("receipts offline")
	if err := b.reconcile(ctx, time.Now()); !errors.Is(err, service.readErr) {
		t.Fatalf("无法核对回执时应保留错误: %v", err)
	}
	j, err := b.load(ctx, id)
	if err != nil || j.handle != "" || j.delivered || j.decision != "" || service.submits != 1 {
		t.Fatalf("待对账工单被更改: %+v submits=%d err=%v", j, service.submits, err)
	}
	service.readErr = nil
	if err := b.reconcile(ctx, time.Now()); err != nil {
		t.Fatalf("接管者应凭已有回执恢复: %v（共提交 %d 次）", err, service.submits)
	}
	j, err = b.load(ctx, id)
	if err != nil || j.handle != remote.handle || j.delivered || j.decision != "" {
		t.Fatalf("未恢复原在途工单: %+v %v", j, err)
	}
	if err := provider.complete(ctx, id, "release-artifact"); err != nil {
		t.Fatal(err)
	}
	// 完成通知缺失，只靠扫描找回结果。稍后重复到达的通知仍应确认原工单。
	if err := b.reconcile(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	assertJob(t, b, id, remote.handle, completed, "release-artifact")
	for range 2 {
		if status := sendCallback(ctx, b, id); status != http.StatusAccepted {
			t.Fatalf("重复回调状态 %d", status)
		}
	}
	assertJob(t, b, id, remote.handle, completed, "release-artifact")
	assertBuildCount(t, provider.db, 1)
	obs.trial.State = "terminal"
	if service.submits != 1 {
		t.Fatalf("下游收到了 %d 次提交", service.submits)
	}
}

func TestOrderDenyAndRevocationBeforeWrite(t *testing.T) {
	for _, tc := range []struct {
		name, answer string
		canWrite     bool
	}{
		{"deny_after_policy_change", agent_v2.ApprovalOptionDeny, true},
		{"revoked_while_pending", agent_v2.ApprovalOptionApprove, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b, provider := fixture(t)
			obs := observeOrder(t)
			id := approveOrder(t, obs, a, tc.answer, tc.canWrite)
			if _, err := b.load(t.Context(), id); !errors.Is(err, dbsql.ErrNoRows) {
				t.Fatalf("不应排入待办工单: %v", err)
			}
			if err := b.reconcile(t.Context(), time.Now()); err != nil {
				t.Fatal(err)
			}
			assertBuildCount(t, provider.db, 0)
			obs.trial.State = "terminal"
		})
	}
}

// 工具获批并排入意图后，下游在首次提交时按当前写权限裁决。
func TestOrderRevokedAfterQueueBeforeExternalSubmit(t *testing.T) {
	a, b, provider := fixture(t)
	ctx := t.Context()
	obs := observeOrder(t)
	id := approveOrder(t, obs, a, agent_v2.ApprovalOptionApprove, true)
	j, err := b.load(ctx, id)
	if err != nil || j.input != "release" || j.handle != "" {
		t.Fatalf("已获批的意图没有正确入队: %+v %v", j, err)
	}
	service := &receiptFaults{buildService: provider, writeErr: errors.New("permission revoked")}
	b.service = service
	for range 2 {
		if err := b.reconcile(ctx, time.Now()); !errors.Is(err, service.writeErr) {
			t.Fatalf("下游应拒绝新提交: %v", err)
		}
		assertBuildCount(t, provider.db, 0)
	}
	j, err = b.load(ctx, id)
	if err != nil || j.handle != "" || j.delivered || j.decision != "" || service.submits != 2 {
		t.Fatalf("拒绝提交后状态错误: %+v 请求数 %d，错误 %v", j, service.submits, err)
	}
	obs.awaitingReconciliation = true
}
