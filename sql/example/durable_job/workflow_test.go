package main

import (
	"context"
	dbsql "database/sql"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"crew-go/compose_v2"
)

type earlyCallbackService struct {
	buildService
	notify func(ctx context.Context, id string) error
}

func (s earlyCallbackService) submit(ctx context.Context, id, input string) (string, error) {
	handle, err := s.buildService.submit(ctx, id, input)
	if err != nil {
		return "", err
	}
	return handle, s.notify(ctx, id)
}

func TestDurableJob_RecoverAfterSubmitBeforeHandleWrite(t *testing.T) {
	a, b, provider := fixture(t)
	ctx := t.Context()
	if err := a.create(ctx, "first", "request", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	handle, err := provider.submit(ctx, "first", "request")
	if err != nil {
		t.Fatal(err)
	}
	j, err := a.load(ctx, "first")
	if err != nil || j.handle != "" {
		t.Fatalf("fixture already saved the handle: %+v, %v", j, err)
	}
	if err := a.db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := b.reconcile(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := provider.complete(ctx, "first", "artifact-first"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if status := sendCallback(ctx, b, "first"); status != http.StatusAccepted {
			t.Fatalf("callback status %d", status)
		}
	}
	assertJob(t, b, "first", handle, completed, "artifact-first")
	assertBuildCount(t, provider.db, 1)
}

func TestDurableJob_CallbackBeforeCheckpointWakesOriginalTask(t *testing.T) {
	a, b, provider := fixture(t)
	ctx := t.Context()
	if err := a.create(ctx, "early", "request", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	early := 0
	a.service = earlyCallbackService{provider, func(nodeCtx context.Context, id string) error {
		if cp, err := b.cp.LoadNS(ctx, sidPrefix+id, ""); err != nil || cp != nil {
			t.Errorf("callback should precede checkpoint: cp=%v err=%v", cp, err)
		}
		if err := provider.complete(nodeCtx, id, "early-artifact"); err != nil {
			return err
		}
		early = sendCallback(ctx, b, id) // 模拟独立 HTTP 请求，不沿用图的租约。
		return nil
	}}
	if err := a.drive(ctx, "early"); err != nil {
		t.Fatal(err)
	}
	if early != http.StatusAccepted {
		t.Fatalf("early callback status %d", early)
	}
	assertJob(t, b, "early", "", completed, "early-artifact")
	assertBuildCount(t, provider.db, 1)
}

func TestDurableJob_CompletionTimeoutCancelHaveOneOutcome(t *testing.T) {
	a, b, provider := fixture(t)
	ctx := t.Context()
	// 将仲裁时刻放在首次派发之后，alpha 到期时与完成和取消竞争。
	arbitrationTime := time.Now().Add(time.Minute)
	for _, id := range []string{"alpha", "beta"} {
		deadline := arbitrationTime.Add(time.Hour)
		if id == "alpha" {
			deadline = arbitrationTime
		}
		if err := a.create(ctx, id, "request-"+id, deadline); err != nil {
			t.Fatal(err)
		}
		if err := a.drive(ctx, id); err != nil {
			t.Fatal(err)
		}
		if err := provider.complete(ctx, id, "artifact-"+id); err != nil {
			t.Fatal(err)
		}
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		<-start
		if status := sendCallback(ctx, a, "alpha"); status != http.StatusAccepted {
			t.Errorf("callback status %d", status)
		}
	})
	wg.Go(func() {
		<-start
		if err := b.choose(ctx, "alpha", cancelled, nil); err != nil {
			t.Error(err)
		}
	})
	wg.Go(func() {
		<-start
		if err := b.choose(ctx, "alpha", timedOut, nil); err != nil {
			t.Error(err)
		}
	})
	close(start)
	wg.Wait()
	if err := b.reconcile(ctx, arbitrationTime); err != nil {
		t.Fatal(err)
	}
	winner, err := b.load(ctx, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	switch winner.decision {
	case completed:
		assertJob(t, b, "alpha", winner.handle, completed, "artifact-alpha")
	case cancelled, timedOut:
		assertJob(t, b, "alpha", winner.handle, winner.decision, "")
	default:
		t.Fatalf("invalid outcome %+v", winner)
	}
	if status := sendCallback(ctx, b, "beta"); status != http.StatusAccepted {
		t.Fatalf("callback status %d", status)
	}
	assertJob(t, b, "beta", "", completed, "artifact-beta")
	if status := sendCallback(ctx, a, "alpha"); status != http.StatusAccepted {
		t.Fatalf("duplicate callback status %d", status)
	}
	if err := a.choose(ctx, "alpha", cancelled, nil); err != nil {
		t.Fatal(err)
	}
	assertJob(t, b, "alpha", winner.handle, winner.decision, winner.result)
	assertBuildCount(t, provider.db, 2)
}

func TestDurableJob_ScanRecoversMissedNotificationBeforeTimeout(t *testing.T) {
	a, b, provider := fixture(t)
	ctx := t.Context()
	now := time.Now()
	if err := a.create(ctx, "missed", "request", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := a.drive(ctx, "missed"); err != nil {
		t.Fatal(err)
	}
	if err := provider.complete(ctx, "missed", "recovered-artifact"); err != nil {
		t.Fatal(err)
	}
	if err := b.reconcile(ctx, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	assertJob(t, b, "missed", "", completed, "recovered-artifact")
	assertBuildCount(t, provider.db, 1)
}

func TestDurableJob_ExpiredIntentDoesNotSubmit(t *testing.T) {
	a, b, provider := fixture(t)
	ctx := t.Context()
	now := time.Now()
	if err := a.create(ctx, "expired", "request", now); err != nil {
		t.Fatal(err)
	}
	if err := b.reconcile(ctx, now); err != nil {
		t.Fatal(err)
	}
	j, err := b.load(ctx, "expired")
	if err != nil || !j.delivered || j.decision != timedOut || j.handle != "" {
		t.Fatalf("expired intent should terminate without a handle: %+v %v", j, err)
	}
	assertBuildCount(t, provider.db, 0)
}

func TestDurableJob_LateNotificationAfterCancellationAcknowledged(t *testing.T) {
	a, b, provider := fixture(t)
	ctx := t.Context()
	if err := a.create(ctx, "cancel", "request", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := a.drive(ctx, "cancel"); err != nil {
		t.Fatal(err)
	}
	if err := b.choose(ctx, "cancel", cancelled, nil); err != nil {
		t.Fatal(err)
	}
	if err := b.drive(ctx, "cancel"); err != nil {
		t.Fatal(err)
	}
	assertJob(t, b, "cancel", "", cancelled, "")
	remote, err := provider.lookup(ctx, "cancel")
	if err != nil || remote == nil || remote.completed {
		t.Fatalf("fixture should leave a cancelled remote job: %+v %v", remote, err)
	}
	if status := sendCallback(ctx, a, "cancel"); status != http.StatusAccepted {
		t.Fatalf("late callback status %d", status)
	}
	assertJob(t, a, "cancel", remote.handle, cancelled, "")
	assertBuildCount(t, provider.db, 1)
}

func fixture(t *testing.T) (*runner, *runner, buildService) {
	t.Helper()
	return fixtureAt(t, t.TempDir())
}

func fixtureAt(t *testing.T, dir string) (*runner, *runner, buildService) {
	t.Helper()
	open := func(name string) *dbsql.DB {
		db, err := openDatabase(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() }) // A 可能已经主动断开。
		return db
	}
	provider, err := newBuildService(t.Context(), open("builds.db"))
	if err != nil {
		t.Fatal(err)
	}
	a, err := newRunner(t.Context(), open("workflow.db"), provider)
	if err != nil {
		t.Fatal(err)
	}
	b, err := newRunner(t.Context(), open("workflow.db"), provider)
	if err != nil {
		t.Fatal(err)
	}
	return a, b, provider
}

func assertJob(t *testing.T, r *runner, id, handle, decision, result string) {
	t.Helper()
	j, err := r.load(t.Context(), id)
	if err != nil || !j.delivered || j.decision != decision || j.result != result || j.handle == "" || (handle != "" && j.handle != handle) {
		t.Fatalf("unexpected delivered job %+v, err=%v", j, err)
	}
	all, err := r.cp.LoadAllInSession(compose_v2.WithCheckpointerCtx(t.Context(), r.cp), sidPrefix+id)
	if err != nil || len(all) != 0 {
		t.Fatalf("job %q left %d checkpoints: %v", id, len(all), err)
	}
}

func assertBuildCount(t *testing.T, db *dbsql.DB, want int) {
	t.Helper()
	var n int
	if err := db.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM builds").Scan(&n); err != nil || n != want {
		t.Fatalf("external system created %d builds, want %d: %v", n, want, err)
	}
}

// 外部已完成并发出通知，句柄写入前应用退出。即使外部随后回收作业，已保存的结果也足以交付。
func TestDurableJob_RecordedCompletionSurvivesProviderRetention(t *testing.T) {
	a, b, provider := fixture(t)
	ctx := t.Context()
	if err := a.create(ctx, "retired", "request", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	handle, err := provider.submit(ctx, "retired", "request")
	if err != nil {
		t.Fatal(err)
	}
	if err := provider.complete(ctx, "retired", "artifact"); err != nil {
		t.Fatal(err)
	}
	intent, err := a.load(ctx, "retired")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.reconcileDecision(ctx, intent, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.db.ExecContext(ctx, "DELETE FROM builds WHERE id='retired'"); err != nil {
		t.Fatal(err)
	}
	if err := b.reconcile(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	assertBuildCount(t, provider.db, 0)
	j, err := b.load(ctx, "retired")
	if err != nil || j.handle != handle || !j.delivered || j.result != "artifact" || j.decision != completed {
		t.Fatalf("已提交的产物未交付: %+v, %v", j, err)
	}
}

func TestDurableJob_ExpiredAtInitialDispatch(t *testing.T) {
	a, _, provider := fixture(t)
	ctx := t.Context()
	if err := a.create(ctx, "expired-at-start", "request", time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := a.drive(ctx, "expired-at-start"); err != nil {
		t.Fatal(err)
	}
	assertBuildCount(t, provider.db, 0)
	j, err := a.load(ctx, "expired-at-start")
	if err != nil || !j.delivered || j.decision != timedOut {
		t.Fatalf("到期任务未正确结算: %+v, %v", j, err)
	}
}

// 旧版可能先持久化完成结果、后写句柄。外部服务已不可用时，两个宿主仍可交付同一份回执。
func TestDurableJob_LegacyReceiptWithoutHandle(t *testing.T) {
	a, b, provider := fixture(t)
	ctx := t.Context()
	if err := a.create(ctx, "legacy", "request", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.ExecContext(ctx, "UPDATE job_wait SET decision='completed', result='artifact' WHERE id='legacy'"); err != nil {
		t.Fatal(err)
	}
	if err := provider.db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, host := range []*runner{b, a} {
		if status := sendCallback(ctx, host, "legacy"); status != http.StatusAccepted {
			t.Fatalf("完成回执重放状态 %d", status)
		}
		j, err := host.load(ctx, "legacy")
		if err != nil || !j.delivered || j.handle != "" || j.result != "artifact" || j.decision != completed {
			t.Fatalf("旧回执未交付：%+v, %v", j, err)
		}
	}
}

type pausedLookup struct {
	buildService
	started chan struct{}
	resume  chan struct{}
	once    sync.Once
}

func (s *pausedLookup) lookup(ctx context.Context, id string) (*externalJob, error) {
	remote, err := s.buildService.lookup(ctx, id)
	s.once.Do(func() {
		close(s.started)
		select {
		case <-s.resume:
		case <-ctx.Done():
		}
	})
	return remote, err
}

// 在下游查到“尚无作业”与首次派发之间，让另一执行者提交取消。
func TestDurableJob_CancellationDuringLookup(t *testing.T) {
	a, b, provider := fixture(t)
	obs := observeOrder(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	if err := a.create(ctx, "stop", "release", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	gate := &pausedLookup{buildService: provider, started: make(chan struct{}), resume: make(chan struct{})}
	a.service = gate
	done := make(chan error, 1)
	go func() { done <- a.drive(ctx, "stop") }()
	select {
	case <-gate.started:
	case err := <-done:
		t.Fatalf("执行者提前退出: %v", err)
	case <-ctx.Done():
		<-done
		t.Fatal(ctx.Err())
	}
	cancelErr := b.choose(ctx, "stop", cancelled, nil)
	close(gate.resume)
	driveErr := <-done
	if cancelErr != nil || driveErr != nil {
		t.Fatalf("cancel=%v drive=%v", cancelErr, driveErr)
	}
	j, err := b.load(ctx, "stop")
	if err != nil || j.decision != cancelled || !j.delivered || j.handle != "" {
		t.Fatalf("取消工单状态错误: %+v %v", j, err)
	}
	assertBuildCount(t, provider.db, 0)
	obs.trial.State = "terminal"
}

func TestDurableJob_DriveCommitsCompletedReceipt(t *testing.T) {
	a, b, provider := fixture(t)
	ctx := t.Context()
	if err := a.create(ctx, "finished", "release", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	handle, err := provider.submit(ctx, "finished", "release")
	if err != nil {
		t.Fatal(err)
	}
	if err := provider.complete(ctx, "finished", "artifact"); err != nil {
		t.Fatal(err)
	}
	if err := a.drive(ctx, "finished"); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.db.ExecContext(ctx, "DELETE FROM builds WHERE id = 'finished'"); err != nil {
		t.Fatal(err)
	}
	if err := b.reconcile(ctx, time.Now().Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	assertJob(t, b, "finished", handle, completed, "artifact")
}

func TestDurableJob_RejectForeignReceipt(t *testing.T) {
	a, b, provider := fixture(t)
	ctx := t.Context()
	if err := a.create(ctx, "shared", "current", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.submit(ctx, "shared", "foreign"); err != nil {
		t.Fatal(err)
	}
	if err := b.drive(ctx, "shared"); err == nil {
		t.Fatal("不应认领其他请求的在途工单")
	}
	if err := provider.complete(ctx, "shared", "wrong-artifact"); err != nil {
		t.Fatal(err)
	}
	if status := sendCallback(ctx, b, "shared"); status != http.StatusServiceUnavailable {
		t.Fatalf("冲突回执应保留待对账状态，实际 HTTP %d", status)
	}
	if err := b.reconcile(ctx, time.Now()); err == nil {
		t.Fatal("不应交付其他请求的产物")
	}
	j, err := b.load(ctx, "shared")
	if err != nil || j.delivered || j.handle != "" || j.decision != "" {
		t.Fatalf("误用了其他请求的回执: %+v %v", j, err)
	}
	if err := b.choose(ctx, "shared", cancelled, nil); err != nil {
		t.Fatal(err)
	}
	if err := b.drive(ctx, "shared"); err == nil {
		t.Fatal("不应采用不属于本请求的句柄去取消作业")
	}
	assertBuildCount(t, provider.db, 1)
}

func TestDurableJob_ReceiptBoundDuringCallbackLookup(t *testing.T) {
	a, b, provider := fixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	if err := a.create(ctx, "reused", "release", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.submit(ctx, "reused", "release"); err != nil {
		t.Fatal(err)
	}
	if err := provider.complete(ctx, "reused", "stale"); err != nil {
		t.Fatal(err)
	}
	gate := &pausedLookup{buildService: provider, started: make(chan struct{}), resume: make(chan struct{})}
	a.service = gate
	done := make(chan int, 1)
	go func() { done <- sendCallback(ctx, a, "reused") }()
	select {
	case <-gate.started:
	case status := <-done:
		t.Fatalf("回调提前结束: %d", status)
	case <-ctx.Done():
		<-done
		t.Fatal(ctx.Err())
	}
	// 旧回执在途时，模拟下游回收旧作业并复用同一键；第二个宿主从实际查询绑定新句柄。
	var replacement string
	_, bindErr := provider.db.ExecContext(ctx, "DELETE FROM builds WHERE id = 'reused'")
	if bindErr == nil {
		replacement, bindErr = provider.submit(ctx, "reused", "release")
	}
	if bindErr == nil {
		bindErr = b.reconcile(ctx, time.Now())
	}
	close(gate.resume)
	status := <-done
	if bindErr != nil || status != http.StatusServiceUnavailable {
		t.Fatalf("认领新作业 %v，迟到回调 HTTP %d", bindErr, status)
	}
	j, err := b.load(ctx, "reused")
	if err != nil || j.handle != replacement || j.result != "" || j.decision != "" || j.delivered {
		t.Fatalf("过期回执改变工单: %+v %v", j, err)
	}
	if err := provider.complete(ctx, "reused", "new-artifact"); err != nil {
		t.Fatal(err)
	}
	if err := b.reconcile(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	assertJob(t, b, "reused", replacement, completed, "new-artifact")
}

// delayedSubmission 保存已离开宿主的请求，模拟调用方超时后下游才处理该请求。
type delayedSubmission struct {
	buildService
	id, input string
}

func (s *delayedSubmission) submit(_ context.Context, id, input string) (string, error) {
	s.id, s.input = id, input
	return "", context.DeadlineExceeded
}

func TestDurableJob_StopsLateSubmissionAfterTakeover(t *testing.T) {
	for _, outcome := range []string{cancelled, timedOut} {
		t.Run(outcome, func(t *testing.T) {
			a, b, provider := fixture(t)
			ctx := t.Context()
			deadline := time.Now().Add(time.Hour)
			if err := a.create(ctx, "delayed", "release", deadline); err != nil {
				t.Fatal(err)
			}
			transport := &delayedSubmission{buildService: provider}
			a.service = transport
			if err := a.drive(ctx, "delayed"); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("应在下游受理前丢失应答，实际 %v", err)
			}
			if transport.id != "delayed" || transport.input != "release" {
				t.Fatalf("错误的在途请求 id=%q input=%q", transport.id, transport.input)
			}
			if err := a.db.Close(); err != nil {
				t.Fatal(err)
			}
			if outcome == cancelled {
				if err := b.choose(ctx, "delayed", cancelled, nil); err != nil {
					t.Fatal(err)
				}
			}
			if err := b.reconcile(ctx, deadline); err != nil {
				t.Fatal(err)
			}
			j, err := b.load(ctx, "delayed")
			if err != nil || !j.delivered || j.decision != outcome || j.handle != "" {
				t.Fatalf("接管者未交付原意图的终态：%+v %v", j, err)
			}
			if h, err := provider.submit(ctx, transport.id, transport.input); err == nil {
				t.Fatalf("已结束的任务在下游创建了迟到作业 %q", h)
			}
			assertBuildCount(t, provider.db, 0)
			if h, err := provider.submit(ctx, "sibling", transport.input); err != nil || h == "" {
				t.Fatalf("相同输入的另一任务应正常提交：%q %v", h, err)
			}
			assertBuildCount(t, provider.db, 1)
		})
	}
}

func TestDurableJob_CancellationChecksCurrentProviderReceipt(t *testing.T) {
	_, _, provider := fixture(t)
	ctx := t.Context()
	handle, err := provider.submit(ctx, "active", "release")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ input, handle string }{{"foreign", ""}, {"release", "old-handle"}} {
		if err := provider.cancel(ctx, "active", tc.input, tc.handle); err == nil {
			t.Fatalf("不应采用输入 %q 或句柄 %q 去取消其他作业", tc.input, tc.handle)
		}
	}
	var state string
	if err := provider.db.QueryRowContext(ctx, "SELECT state FROM builds WHERE id = 'active'").Scan(&state); err != nil || state != "queued" {
		t.Fatalf("现有作业遭到取消：state=%q err=%v", state, err)
	}
	if err := provider.cancel(ctx, "active", "release", handle); err != nil {
		t.Fatal(err)
	}
	if err := provider.db.QueryRowContext(ctx, "SELECT state FROM builds WHERE id = 'active'").Scan(&state); err != nil || state != cancelled {
		t.Fatalf("原始回执应取消作业：state=%q err=%v", state, err)
	}
}

// 模拟下游按首次成功入队计一单位，耗尽时拒绝新键，旧键重放免费。
func TestSimulationPersistedBuildQuota(t *testing.T) {
	a, b, provider := fixture(t)
	ctx := t.Context()
	installBuildQuota(t, provider.db)
	for _, id := range []string{"first", "next"} {
		if err := a.create(ctx, id, id, time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	handle, err := provider.submit(ctx, "first", "first")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.db.Close(); err != nil {
		t.Fatal(err)
	}
	replay, err := provider.submit(ctx, "first", "first")
	if err != nil || replay != handle {
		t.Fatalf("quota blocked replay: %q %v", replay, err)
	}
	if err := b.drive(ctx, "first"); err != nil {
		t.Fatal(err)
	}
	if err := provider.complete(ctx, "first", "artifact"); err != nil {
		t.Fatal(err)
	}
	if status := sendCallback(ctx, b, "first"); status != http.StatusAccepted {
		t.Fatalf("callback: %d", status)
	}
	assertJob(t, b, "first", handle, completed, "artifact")
	for range 2 {
		if err := b.drive(ctx, "next"); err == nil || !strings.Contains(err.Error(), "CHECK constraint failed") {
			t.Fatalf("expected quota rejection: %v", err)
		}
		j, err := b.load(ctx, "next")
		if err != nil || j.handle != "" || j.delivered {
			t.Fatalf("exhausted job changed: %+v %v", j, err)
		}
	}
	assertBuildCount(t, provider.db, 1)
	var units int
	if err := provider.db.QueryRowContext(ctx, "SELECT units FROM quota").Scan(&units); err != nil || units != 0 {
		t.Fatalf("remaining units: %d %v", units, err)
	}
	if _, err := provider.db.ExecContext(ctx, "UPDATE quota SET units=1"); err != nil {
		t.Fatal(err)
	}
	if err := b.drive(ctx, "next"); err != nil {
		t.Fatal(err)
	}
	assertBuildCount(t, provider.db, 2)
}

func installBuildQuota(t *testing.T, db *dbsql.DB) {
	t.Helper()
	_, err := db.ExecContext(t.Context(), `CREATE TABLE quota (units INTEGER NOT NULL CHECK(units>=0));
 INSERT INTO quota VALUES(1);
 CREATE TRIGGER charge_build AFTER INSERT ON builds BEGIN
 UPDATE quota SET units=units-1;
 END;`)
	if err != nil {
		t.Fatal(err)
	}
}

// 两个执行器分别持有独立的下游连接，均到达入队点后才同时放行。
type synchronizedSubmit struct {
	buildService
	ready   chan<- string
	release <-chan struct{}
}

func (s synchronizedSubmit) submit(ctx context.Context, id, input string) (string, error) {
	select {
	case s.ready <- id:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	select {
	case <-s.release:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	return s.buildService.submit(ctx, id, input)
}

func TestConcurrentLastBuildQuota(t *testing.T) {
	dir := t.TempDir()
	a, b, provider := fixtureAt(t, dir)
	peer, err := openDatabase(filepath.Join(dir, "builds.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.Close() }) // 临时数据库随测试清理。
	installBuildQuota(t, provider.db)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	ready := make(chan string, 2)
	release := make(chan struct{})
	a.service = synchronizedSubmit{provider, ready, release}
	b.service = synchronizedSubmit{buildService{peer}, ready, release}
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	type outcome struct {
		id  string
		err error
	}
	done := make(chan outcome, 2)
	for id, r := range map[string]*runner{"alpha": a, "beta": b} {
		if err := r.create(ctx, id, id, time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		wg.Go(func() { done <- outcome{id, r.drive(ctx, id)} })
	}
	waiting := map[string]bool{}
	for range 2 {
		select {
		case id := <-ready:
			waiting[id] = true
		case <-ctx.Done():
			t.Fatal("两张工单未同时到达下游入队点")
		}
	}
	if !waiting["alpha"] || !waiting["beta"] {
		t.Fatalf("入队点工单错误: %v", waiting)
	}
	close(release)
	var winner, loser string
	for range 2 {
		r := <-done
		switch {
		case r.err == nil:
			winner = r.id
		case strings.Contains(r.err.Error(), "CHECK constraint failed"):
			loser = r.id
		default:
			t.Fatalf("工单 %s 意外失败: %v", r.id, r.err)
		}
	}
	if winner == "" || loser == "" {
		t.Fatalf("预期恰好一个成功、一个额度拒绝: %q %q", winner, loser)
	}
	lost, err := a.load(ctx, loser)
	if err != nil || lost.handle != "" || lost.delivered {
		t.Fatalf("拒绝的工单: %+v %v", lost, err)
	}
	receipt, err := provider.lookup(ctx, loser)
	if err != nil || receipt != nil {
		t.Fatalf("拒绝后留下回执: %+v %v", receipt, err)
	}
	won, err := b.load(ctx, winner)
	if err != nil || won.handle == "" {
		t.Fatalf("成功的工单: %+v %v", won, err)
	}
	handle, err := provider.submit(ctx, winner, winner)
	if err != nil || handle != won.handle {
		t.Fatalf("重放未返回原句柄: %q %v", handle, err)
	}
	assertBuildCount(t, peer, 1)
	var units int
	if err := peer.QueryRowContext(ctx, "SELECT units FROM quota").Scan(&units); err != nil || units != 0 {
		t.Fatalf("重放后余额: %d %v", units, err)
	}
}
