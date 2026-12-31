package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	systemapp "github.com/mlf-erp/mlf-erp/internal/modules/system/app"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/authmw"
	"github.com/mlf-erp/mlf-erp/internal/platform/fieldperm"
	"github.com/mlf-erp/mlf-erp/internal/platform/storage"
	"github.com/mlf-erp/mlf-erp/internal/platform/tenant"
)

// workerTestSchedules implements domain.ScheduleRepository for worker tests.
// Unused methods are promoted from the nil embedded interface; the worker only
// calls the methods defined below.
type workerTestSchedules struct {
	domain.ScheduleRepository

	events []string

	recoverCalls  int
	recoverCutoff time.Time
	recoverNow    time.Time
	recoverN      int
	recoverErr    error

	enqueueCalls int
	enqueueNow   time.Time
	enqueueLimit int
	enqueueN     int
	enqueueErr   error

	claimCalls int
	claimNow   time.Time
	claimLimit int
	claimRuns  []*domain.ReportScheduleRun
	claimErr   error

	completeSuccessCalls      int
	completeSuccessCtx        context.Context
	completeSuccessCtxErr     error
	completeSuccessRunID      string
	completeSuccessCompletion domain.RunCompletion
	completeSuccessErr        error
	onCompleteSuccess         func()

	completeFailureCalls      int
	completeFailureCtx        context.Context
	completeFailureCtxErr     error
	completeFailureRunID      string
	completeFailureMessage    string
	completeFailureFinishedAt time.Time
	completeFailureErr        error

	pruneCalls      int
	pruneCtx        context.Context
	pruneCtxErr     error
	pruneTenant     string
	pruneScheduleID string
	pruneRetention  int
	pruneKeys       []string
	pruneErr        error
}

func (f *workerTestSchedules) event(name string) {
	f.events = append(f.events, name)
}

func (f *workerTestSchedules) RecoverStaleRuns(_ context.Context, cutoff, now time.Time) (int, error) {
	f.recoverCalls++
	f.event("recover")
	f.recoverCutoff, f.recoverNow = cutoff, now
	if f.recoverErr != nil {
		return 0, f.recoverErr
	}
	return f.recoverN, nil
}

func (f *workerTestSchedules) EnqueueDueSchedules(_ context.Context, now time.Time, limit int) (int, error) {
	f.enqueueCalls++
	f.event("enqueue")
	f.enqueueNow, f.enqueueLimit = now, limit
	if f.enqueueErr != nil {
		return 0, f.enqueueErr
	}
	return f.enqueueN, nil
}

func (f *workerTestSchedules) ClaimPendingRuns(_ context.Context, now time.Time, limit int) ([]*domain.ReportScheduleRun, error) {
	f.claimCalls++
	f.event("claim")
	f.claimNow, f.claimLimit = now, limit
	if f.claimErr != nil {
		return nil, f.claimErr
	}
	return f.claimRuns, nil
}

func (f *workerTestSchedules) CompleteRunSuccess(ctx context.Context, runID string, completion domain.RunCompletion) error {
	f.completeSuccessCalls++
	f.completeSuccessCtx = ctx
	f.completeSuccessCtxErr = ctx.Err()
	f.completeSuccessRunID = runID
	f.completeSuccessCompletion = completion
	if f.onCompleteSuccess != nil {
		f.onCompleteSuccess()
	}
	return f.completeSuccessErr
}

func (f *workerTestSchedules) CompleteRunFailure(ctx context.Context, runID, message string, finishedAt time.Time) error {
	f.completeFailureCalls++
	f.completeFailureCtx = ctx
	f.completeFailureCtxErr = ctx.Err()
	f.completeFailureRunID = runID
	f.completeFailureMessage = message
	f.completeFailureFinishedAt = finishedAt
	return f.completeFailureErr
}

func (f *workerTestSchedules) PruneRuns(ctx context.Context, tenantID, scheduleID string, retention int) ([]string, error) {
	f.pruneCalls++
	f.pruneCtx = ctx
	f.pruneCtxErr = ctx.Err()
	f.pruneTenant, f.pruneScheduleID, f.pruneRetention = tenantID, scheduleID, retention
	if f.pruneErr != nil {
		return nil, f.pruneErr
	}
	return f.pruneKeys, nil
}

type fakeOwnerLoader struct {
	calls    int
	tenantID string
	userID   string
	ctx      context.Context
	ctxFn    func(parent context.Context) context.Context
	err      error
	onLoad   func()
}

func (f *fakeOwnerLoader) LoadOwnerContext(ctx context.Context, tenantID, userID string) (context.Context, error) {
	f.calls++
	f.tenantID, f.userID = tenantID, userID
	if f.onLoad != nil {
		f.onLoad()
	}
	if f.err != nil {
		return ctx, f.err
	}
	if f.ctxFn != nil {
		return f.ctxFn(ctx), nil
	}
	if f.ctx != nil {
		return f.ctx, nil
	}
	return ctx, nil
}

type fakeExporter struct {
	calls    int
	ctx      context.Context
	key      string
	format   string
	params   map[string]string
	file     *ExportFile
	err      error
	exportFn func(key, format string) (*ExportFile, error)
}

func (f *fakeExporter) Export(ctx context.Context, key, format string, raw map[string]string) (*ExportFile, error) {
	f.calls++
	f.ctx, f.key, f.format, f.params = ctx, key, format, raw
	if f.exportFn != nil {
		return f.exportFn(key, format)
	}
	if f.err != nil {
		return nil, f.err
	}
	if f.file != nil {
		return f.file, nil
	}
	return workerTestExportFile(), nil
}

type fakeWorkerStore struct {
	putCalls       int
	putCtxErr      error
	putKey         string
	putBody        []byte
	putSize        int64
	putContentType string
	putErr         error
	onPut          func()

	deleteCalls   int
	deleted       []string
	deleteCtxs    []context.Context
	deleteCtxErrs []error
	deleteErrs    map[string]error
	deleteDefault error

	getCalls int
}

func (f *fakeWorkerStore) Put(ctx context.Context, key string, reader io.Reader, size int64, contentType string) error {
	f.putCalls++
	f.putCtxErr = ctx.Err()
	f.putKey = key
	f.putSize = size
	f.putContentType = contentType
	if f.onPut != nil {
		f.onPut()
	}
	body, err := io.ReadAll(reader)
	if err != nil {
		return err
	}
	f.putBody = body
	return f.putErr
}

func (f *fakeWorkerStore) Get(context.Context, string) (io.ReadCloser, error) {
	f.getCalls++
	return nil, storage.ErrNotFound
}

func (f *fakeWorkerStore) Delete(ctx context.Context, key string) error {
	f.deleteCalls++
	f.deleted = append(f.deleted, key)
	f.deleteCtxs = append(f.deleteCtxs, ctx)
	f.deleteCtxErrs = append(f.deleteCtxErrs, ctx.Err())
	if f.deleteErrs != nil {
		if err, ok := f.deleteErrs[key]; ok && err != nil {
			return err
		}
	}
	return f.deleteDefault
}

type fakeWorkerAudit struct {
	calls  int
	ctx    context.Context
	ctxErr error
	input  systemapp.AuditInput
	err    error
}

func (f *fakeWorkerAudit) Record(ctx context.Context, input systemapp.AuditInput) error {
	f.calls++
	f.ctx = ctx
	f.ctxErr = ctx.Err()
	f.input = input
	return f.err
}

func workerTestNow() time.Time {
	return time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
}

func workerTestActor(perms ...string) auth.Actor {
	return auth.Actor{UserID: "u1", TenantID: "t1", Permissions: perms}
}

func workerOwnerContext(actor auth.Actor, access fieldperm.Access) context.Context {
	ctx := auth.WithActor(context.Background(), actor)
	return fieldperm.WithAccess(ctx, access)
}

// workerDerivedOwnerContext mirrors authmw.ResolveActorContext: the returned
// context inherits parent cancellation and carries tenant/actor/field access.
func workerDerivedOwnerContext(parent context.Context, actor auth.Actor, access fieldperm.Access) context.Context {
	ctx := tenant.With(parent, tenant.Info{ID: actor.TenantID, OrgID: actor.OrgID})
	ctx = auth.WithActor(ctx, actor)
	return fieldperm.WithAccess(ctx, access)
}

func assertWorkerDetachedOwnerContext(t *testing.T, name string, ctx context.Context, callTimeErr error) {
	t.Helper()
	if ctx == nil {
		t.Fatalf("%s context = nil, want detached context", name)
	}
	if callTimeErr != nil {
		t.Fatalf("%s ctx.Err() at call time = %v, want non-canceled detached context", name, callTimeErr)
	}
	if _, ok := ctx.Deadline(); !ok {
		t.Fatalf("%s context has no deadline, want bounded detached context", name)
	}
	actor, ok := auth.ActorFrom(ctx)
	if !ok || actor.UserID != "u1" || actor.TenantID != "t1" {
		t.Fatalf("%s actor = %+v (ok=%v), want u1/t1 preserved", name, actor, ok)
	}
	if access, ok := fieldperm.AccessFrom(ctx); !ok || !access.Super() {
		t.Fatalf("%s field access = %+v (ok=%v), want preserved allow-all fieldperm snapshot", name, access, ok)
	}
	info, ok := tenant.From(ctx)
	if !ok || info.ID != "t1" {
		t.Fatalf("%s tenant = %+v (ok=%v), want t1 preserved", name, info, ok)
	}
}

func workerTestRun() *domain.ReportScheduleRun {
	return &domain.ReportScheduleRun{
		ID:         "run-1",
		TenantID:   "t1",
		ScheduleID: "sched-1",
		OwnerID:    "u1",
		ReportKey:  "sales-summary",
		Format:     "csv",
		Params:     map[string]string{"customer_id": "11111111-2222-3333-4444-555555555555"},
		Trigger:    domain.TriggerManual,
		Status:     domain.RunRunning,
	}
}

func workerTestExportFile() *ExportFile {
	return &ExportFile{
		Filename:    "report-sales-summary-20261231-100000.csv",
		ContentType: ContentTypeCSV,
		Body:        []byte("customer,amount\nACME,1200.0000\n"),
		RowCount:    1,
		Params:      map[string]string{"customer_id": "11111111-2222-3333-4444-555555555555"},
		Format:      "csv",
	}
}

type workerTestEnv struct {
	now       time.Time
	run       *domain.ReportScheduleRun
	ownerCtx  context.Context
	schedules *workerTestSchedules
	exporter  *fakeExporter
	store     *fakeWorkerStore
	loader    *fakeOwnerLoader
	audit     *fakeWorkerAudit
	logs      *bytes.Buffer
	worker    *Worker
}

func newWorkerTestEnv(t *testing.T) *workerTestEnv {
	t.Helper()
	env := &workerTestEnv{
		now:  workerTestNow(),
		run:  workerTestRun(),
		logs: &bytes.Buffer{},
	}
	env.ownerCtx = workerOwnerContext(workerTestActor("report.read", "report.export"), fieldperm.AllowAll())
	env.schedules = &workerTestSchedules{claimRuns: []*domain.ReportScheduleRun{env.run}}
	env.exporter = &fakeExporter{}
	env.store = &fakeWorkerStore{}
	env.loader = &fakeOwnerLoader{ctx: env.ownerCtx}
	env.audit = &fakeWorkerAudit{}
	env.start()
	return env
}

func (e *workerTestEnv) start() *Worker {
	deps := WorkerDeps{
		Schedules: e.schedules,
		Exporter:  e.exporter,
		Storage:   e.store,
		Actors:    e.loader,
		Now:       func() time.Time { return e.now },
		Log:       slog.New(slog.NewTextHandler(e.logs, nil)),
	}
	if e.audit != nil {
		deps.Audit = e.audit
	}
	e.worker = NewWorker(deps, WorkerConfig{
		Interval:   5 * time.Millisecond,
		BatchSize:  4,
		Retention:  6,
		StaleAfter: 15 * time.Minute,
	})
	return e.worker
}

func TestWorkerTickRunsStepsInOrder(t *testing.T) {
	zone := time.FixedZone("UTC+8", 8*60*60)
	env := newWorkerTestEnv(t)
	env.now = time.Date(2027, 1, 1, 0, 30, 0, 0, zone) // 2026-12-31T16:30:00Z
	wantNow := time.Date(2026, 12, 31, 16, 30, 0, 0, time.UTC)
	env.schedules.recoverN = 2
	env.schedules.enqueueN = 1
	env.loader.onLoad = func() { env.schedules.event("load-owner") }

	if err := env.worker.Tick(context.Background()); err != nil {
		t.Fatalf("Tick error = %v", err)
	}
	if env.schedules.recoverCalls != 1 || env.schedules.enqueueCalls != 1 || env.schedules.claimCalls != 1 {
		t.Fatalf("calls recover=%d enqueue=%d claim=%d, want 1/1/1",
			env.schedules.recoverCalls, env.schedules.enqueueCalls, env.schedules.claimCalls)
	}
	wantEvents := []string{"recover", "enqueue", "claim", "load-owner"}
	if !reflect.DeepEqual(env.schedules.events, wantEvents) {
		t.Fatalf("events = %v, want %v", env.schedules.events, wantEvents)
	}
	if env.schedules.recoverNow != wantNow || env.schedules.recoverNow.Location() != time.UTC {
		t.Fatalf("recover now = %v, want %v UTC", env.schedules.recoverNow, wantNow)
	}
	if wantCutoff := wantNow.Add(-15 * time.Minute); !env.schedules.recoverCutoff.Equal(wantCutoff) ||
		env.schedules.recoverCutoff.Location() != time.UTC {
		t.Fatalf("recover cutoff = %v, want %v UTC", env.schedules.recoverCutoff, wantCutoff)
	}
	if env.schedules.enqueueNow != wantNow || env.schedules.enqueueLimit != 4 {
		t.Fatalf("enqueue now/limit = %v/%d, want %v/4", env.schedules.enqueueNow, env.schedules.enqueueLimit, wantNow)
	}
	if env.schedules.claimNow != wantNow || env.schedules.claimLimit != 4 {
		t.Fatalf("claim now/limit = %v/%d, want %v/4", env.schedules.claimNow, env.schedules.claimLimit, wantNow)
	}
	if logs := env.logs.String(); !strings.Contains(logs, "claimed report runs") || !strings.Contains(logs, "count=1") {
		t.Fatalf("logs = %q, want claimed report runs count=1", logs)
	}
}

func TestWorkerTickWithNoClaimedRunsDoesNotExecute(t *testing.T) {
	env := newWorkerTestEnv(t)
	env.schedules.claimRuns = nil
	if err := env.worker.Tick(context.Background()); err != nil {
		t.Fatalf("Tick error = %v", err)
	}
	if env.loader.calls != 0 || env.exporter.calls != 0 || env.store.putCalls != 0 ||
		env.schedules.completeSuccessCalls != 0 || env.schedules.completeFailureCalls != 0 ||
		env.schedules.pruneCalls != 0 || env.audit.calls != 0 {
		t.Fatalf("unexpected execution calls loader=%d exporter=%d put=%d success=%d failure=%d prune=%d audit=%d",
			env.loader.calls, env.exporter.calls, env.store.putCalls,
			env.schedules.completeSuccessCalls, env.schedules.completeFailureCalls,
			env.schedules.pruneCalls, env.audit.calls)
	}
}

func TestWorkerTickReturnsStepErrors(t *testing.T) {
	t.Run("recover stale runs", func(t *testing.T) {
		env := newWorkerTestEnv(t)
		boom := errors.New("recover failed")
		env.schedules.recoverErr = boom
		err := env.worker.Tick(context.Background())
		if !errors.Is(err, boom) || !strings.Contains(err.Error(), "recover stale runs") {
			t.Fatalf("Tick error = %v, want wrapped recover stale runs", err)
		}
		if env.schedules.enqueueCalls != 0 || env.schedules.claimCalls != 0 || env.loader.calls != 0 {
			t.Fatalf("calls after recover error enqueue=%d claim=%d loader=%d, want 0/0/0",
				env.schedules.enqueueCalls, env.schedules.claimCalls, env.loader.calls)
		}
	})

	t.Run("enqueue due schedules", func(t *testing.T) {
		env := newWorkerTestEnv(t)
		boom := errors.New("enqueue failed")
		env.schedules.enqueueErr = boom
		err := env.worker.Tick(context.Background())
		if !errors.Is(err, boom) || !strings.Contains(err.Error(), "enqueue due schedules") {
			t.Fatalf("Tick error = %v, want wrapped enqueue due schedules", err)
		}
		if env.schedules.recoverCalls != 1 || env.schedules.claimCalls != 0 || env.loader.calls != 0 {
			t.Fatalf("calls after enqueue error recover=%d claim=%d loader=%d, want 1/0/0",
				env.schedules.recoverCalls, env.schedules.claimCalls, env.loader.calls)
		}
	})

	t.Run("claim pending runs", func(t *testing.T) {
		env := newWorkerTestEnv(t)
		boom := errors.New("claim failed")
		env.schedules.claimErr = boom
		err := env.worker.Tick(context.Background())
		if !errors.Is(err, boom) || !strings.Contains(err.Error(), "claim pending runs") {
			t.Fatalf("Tick error = %v, want wrapped claim pending runs", err)
		}
		if env.schedules.recoverCalls != 1 || env.schedules.enqueueCalls != 1 || env.loader.calls != 0 {
			t.Fatalf("calls after claim error recover=%d enqueue=%d loader=%d, want 1/1/0",
				env.schedules.recoverCalls, env.schedules.enqueueCalls, env.loader.calls)
		}
	})
}

func TestWorkerTickContinuesAfterRunFailure(t *testing.T) {
	env := newWorkerTestEnv(t)
	run1 := workerTestRun()
	run2 := workerTestRun()
	run2.ID = "run-2"
	run1.ReportKey = "removed-report"
	env.schedules.claimRuns = []*domain.ReportScheduleRun{run1, run2}
	file := workerTestExportFile()
	env.exporter.exportFn = func(key, _ string) (*ExportFile, error) {
		if key == "removed-report" {
			return nil, domain.ErrReportNotFound
		}
		return file, nil
	}

	if err := env.worker.Tick(context.Background()); err != nil {
		t.Fatalf("Tick error = %v", err)
	}
	if env.exporter.calls != 2 {
		t.Fatalf("exporter calls = %d, want 2", env.exporter.calls)
	}
	if env.schedules.completeFailureCalls != 1 || env.schedules.completeFailureRunID != "run-1" ||
		env.schedules.completeFailureMessage != "report not found" {
		t.Fatalf("failure run=%q message=%q calls=%d, want run-1/report not found/1",
			env.schedules.completeFailureRunID, env.schedules.completeFailureMessage, env.schedules.completeFailureCalls)
	}
	if env.schedules.completeSuccessCalls != 1 || env.schedules.completeSuccessRunID != "run-2" {
		t.Fatalf("success run=%q calls=%d, want run-2/1",
			env.schedules.completeSuccessRunID, env.schedules.completeSuccessCalls)
	}
	if env.store.putCalls != 1 || env.store.putKey != "tenant/t1/reports/sched-1/run-2.csv" {
		t.Fatalf("store put calls=%d key=%q, want 1/run-2 key", env.store.putCalls, env.store.putKey)
	}
	if env.audit.calls != 1 || env.schedules.pruneCalls != 1 {
		t.Fatalf("audit calls=%d prune calls=%d, want 1/1", env.audit.calls, env.schedules.pruneCalls)
	}
}

func TestWorkerExecuteRunSuccess(t *testing.T) {
	zone := time.FixedZone("UTC+8", 8*60*60)
	env := newWorkerTestEnv(t)
	env.now = time.Date(2027, 1, 1, 6, 0, 0, 0, zone) // 2026-12-31T22:00:00Z
	wantNow := time.Date(2026, 12, 31, 22, 0, 0, 0, time.UTC)
	file := workerTestExportFile()
	env.exporter.file = file

	if err := env.worker.Tick(context.Background()); err != nil {
		t.Fatalf("Tick error = %v", err)
	}

	if env.loader.calls != 1 || env.loader.tenantID != "t1" || env.loader.userID != "u1" {
		t.Fatalf("loader calls=%d tenant=%q user=%q, want 1/t1/u1",
			env.loader.calls, env.loader.tenantID, env.loader.userID)
	}

	if env.exporter.calls != 1 || env.exporter.key != "sales-summary" || env.exporter.format != "csv" {
		t.Fatalf("exporter calls=%d key=%q format=%q, want 1/sales-summary/csv",
			env.exporter.calls, env.exporter.key, env.exporter.format)
	}
	if !reflect.DeepEqual(env.exporter.params, env.run.Params) {
		t.Fatalf("exporter params = %v, want %v", env.exporter.params, env.run.Params)
	}
	if actor, ok := auth.ActorFrom(env.exporter.ctx); !ok || actor.UserID != "u1" || actor.TenantID != "t1" {
		t.Fatalf("exporter ctx actor = %+v (ok=%v), want u1/t1 from owner loader", actor, ok)
	}
	if access, ok := fieldperm.AccessFrom(env.exporter.ctx); !ok || !access.Super() {
		t.Fatalf("exporter ctx field access = %+v (ok=%v), want loader's allow-all access", access, ok)
	}

	wantKey := "tenant/t1/reports/sched-1/run-1.csv"
	if env.store.putCalls != 1 || env.store.putKey != wantKey {
		t.Fatalf("store put calls=%d key=%q, want 1/%q", env.store.putCalls, env.store.putKey, wantKey)
	}
	if !bytes.Equal(env.store.putBody, file.Body) {
		t.Fatalf("store put body = %q, want %q", env.store.putBody, file.Body)
	}
	if env.store.putSize != int64(len(file.Body)) || env.store.putContentType != file.ContentType || env.store.putCtxErr != nil {
		t.Fatalf("store put size=%d contentType=%q ctxErr=%v, want %d/%q/nil",
			env.store.putSize, env.store.putContentType, env.store.putCtxErr, len(file.Body), file.ContentType)
	}
	if env.store.deleteCalls != 0 {
		t.Fatalf("store delete calls = %d, want 0 on success", env.store.deleteCalls)
	}

	if env.schedules.completeSuccessCalls != 1 || env.schedules.completeFailureCalls != 0 {
		t.Fatalf("complete success/failure calls = %d/%d, want 1/0",
			env.schedules.completeSuccessCalls, env.schedules.completeFailureCalls)
	}
	completion := env.schedules.completeSuccessCompletion
	if env.schedules.completeSuccessRunID != "run-1" {
		t.Fatalf("complete success runID = %q, want run-1", env.schedules.completeSuccessRunID)
	}
	if completion.StorageKey != wantKey || completion.Filename != file.Filename ||
		completion.ContentType != file.ContentType || completion.SizeBytes != int64(len(file.Body)) ||
		completion.RowCount != file.RowCount {
		t.Fatalf("completion = %+v, want key/filename/contentType/size/rowCount from export", completion)
	}
	if completion.FinishedAt.Location() != time.UTC || !completion.FinishedAt.Equal(wantNow) {
		t.Fatalf("completion finished_at = %v, want %v UTC", completion.FinishedAt, wantNow)
	}
	if actor, ok := auth.ActorFrom(env.schedules.completeSuccessCtx); !ok || actor.UserID != "u1" {
		t.Fatalf("complete success ctx actor = %+v (ok=%v), want owner actor preserved", actor, ok)
	}

	if env.audit.calls != 1 {
		t.Fatalf("audit calls = %d, want 1", env.audit.calls)
	}
	if actor, ok := auth.ActorFrom(env.audit.ctx); !ok || actor.UserID != "u1" {
		t.Fatalf("audit ctx actor = %+v (ok=%v), want owner actor", actor, ok)
	}
	input := env.audit.input
	if input.Action != "report.export" || input.ResourceType != "report" || input.ResourceID != "sales-summary" {
		t.Fatalf("audit action/type/id = %q/%q/%q, want report.export/report/sales-summary",
			input.Action, input.ResourceType, input.ResourceID)
	}
	after, ok := input.After.(map[string]any)
	if !ok {
		t.Fatalf("audit after = %T, want map[string]any", input.After)
	}
	wantAfter := map[string]any{
		"report_key":  "sales-summary",
		"format":      "csv",
		"params":      file.Params,
		"row_count":   1,
		"schedule_id": "sched-1",
		"run_id":      "run-1",
		"trigger":     "manual",
	}
	if !reflect.DeepEqual(after, wantAfter) {
		t.Fatalf("audit after = %#v, want %#v", after, wantAfter)
	}
	encodedAfter, err := json.Marshal(input.After)
	if err != nil {
		t.Fatalf("marshal audit after: %v", err)
	}
	if strings.Contains(string(encodedAfter), "ACME") || strings.Contains(string(encodedAfter), "1200.0000") {
		t.Fatalf("audit after leaked exported row data: %s", encodedAfter)
	}

	if env.schedules.pruneCalls != 1 || env.schedules.pruneTenant != "t1" ||
		env.schedules.pruneScheduleID != "sched-1" || env.schedules.pruneRetention != 6 {
		t.Fatalf("prune calls=%d tenant=%q schedule=%q retention=%d, want 1/t1/sched-1/6",
			env.schedules.pruneCalls, env.schedules.pruneTenant, env.schedules.pruneScheduleID, env.schedules.pruneRetention)
	}
}

func TestWorkerExecuteRunXLSXScheduled(t *testing.T) {
	env := newWorkerTestEnv(t)
	env.run.Trigger = domain.TriggerScheduled
	env.run.Format = "xlsx"
	file := workerTestExportFile()
	file.Format = "xlsx"
	file.Filename = "report-sales-summary-20261231-100000.xlsx"
	file.ContentType = ContentTypeXLSX
	file.Body = []byte("xlsx-bytes")
	env.exporter.file = file

	if err := env.worker.Tick(context.Background()); err != nil {
		t.Fatalf("Tick error = %v", err)
	}
	wantKey := "tenant/t1/reports/sched-1/run-1.xlsx"
	if env.store.putCalls != 1 || env.store.putKey != wantKey {
		t.Fatalf("store put calls=%d key=%q, want 1/%q", env.store.putCalls, env.store.putKey, wantKey)
	}
	if env.store.putContentType != ContentTypeXLSX {
		t.Fatalf("store put contentType = %q, want %q", env.store.putContentType, ContentTypeXLSX)
	}
	if env.schedules.completeSuccessCalls != 1 {
		t.Fatalf("complete success calls = %d, want 1", env.schedules.completeSuccessCalls)
	}
	completion := env.schedules.completeSuccessCompletion
	if completion.StorageKey != wantKey || completion.ContentType != ContentTypeXLSX || completion.SizeBytes != int64(len(file.Body)) {
		t.Fatalf("completion = %+v", completion)
	}
	if env.audit.calls != 1 {
		t.Fatalf("audit calls = %d, want 1", env.audit.calls)
	}
	after, ok := env.audit.input.After.(map[string]any)
	if !ok {
		t.Fatalf("audit after = %T, want map[string]any", env.audit.input.After)
	}
	if after["format"] != "xlsx" || after["trigger"] != "scheduled" || after["row_count"] != 1 {
		t.Fatalf("audit after = %#v, want format xlsx trigger scheduled row_count 1", after)
	}
}

func TestWorkerExecuteRunExportErrorMapping(t *testing.T) {
	secretErr := errors.New("pg error: relation secret_rows inaccessible")
	cases := []struct {
		name        string
		exportErr   error
		wantMessage string
		wantLogged  string
	}{
		{name: "report not found", exportErr: domain.ErrReportNotFound, wantMessage: "report not found"},
		{name: "wrapped report not found", exportErr: fmt.Errorf("lookup: %w", domain.ErrReportNotFound), wantMessage: "report not found"},
		{name: "invalid input", exportErr: domain.ErrInvalidInput, wantMessage: "invalid report params"},
		{name: "wrapped invalid input", exportErr: fmt.Errorf("%w: customer_id", domain.ErrInvalidInput), wantMessage: "invalid report params"},
		{name: "export too large", exportErr: domain.ErrExportTooLarge, wantMessage: "report export exceeds 50000 rows"},
		{name: "wrapped export too large", exportErr: fmt.Errorf("rows: %w", domain.ErrExportTooLarge), wantMessage: "report export exceeds 50000 rows"},
		{name: "unknown error redacted", exportErr: secretErr, wantMessage: "export failed", wantLogged: "secret_rows"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			zone := time.FixedZone("UTC+8", 8*60*60)
			env := newWorkerTestEnv(t)
			env.now = time.Date(2027, 1, 1, 6, 0, 0, 0, zone) // 2026-12-31T22:00:00Z
			wantNow := time.Date(2026, 12, 31, 22, 0, 0, 0, time.UTC)
			env.exporter.err = tc.exportErr

			if err := env.worker.Tick(context.Background()); err != nil {
				t.Fatalf("Tick error = %v, want nil", err)
			}
			if env.schedules.completeFailureCalls != 1 || env.schedules.completeFailureRunID != "run-1" {
				t.Fatalf("complete failure calls=%d runID=%q, want 1/run-1",
					env.schedules.completeFailureCalls, env.schedules.completeFailureRunID)
			}
			if env.schedules.completeFailureMessage != tc.wantMessage {
				t.Fatalf("failure message = %q, want %q", env.schedules.completeFailureMessage, tc.wantMessage)
			}
			if strings.Contains(env.schedules.completeFailureMessage, "secret_rows") {
				t.Fatalf("failure message leaked internal error: %q", env.schedules.completeFailureMessage)
			}
			if env.schedules.completeFailureFinishedAt.Location() != time.UTC ||
				!env.schedules.completeFailureFinishedAt.Equal(wantNow) {
				t.Fatalf("failure finished_at = %v, want %v UTC", env.schedules.completeFailureFinishedAt, wantNow)
			}
			if env.schedules.completeSuccessCalls != 0 || env.store.putCalls != 0 || env.store.deleteCalls != 0 ||
				env.audit.calls != 0 || env.schedules.pruneCalls != 0 {
				t.Fatalf("unexpected calls success=%d put=%d delete=%d audit=%d prune=%d, want all 0",
					env.schedules.completeSuccessCalls, env.store.putCalls, env.store.deleteCalls,
					env.audit.calls, env.schedules.pruneCalls)
			}
			if tc.wantLogged != "" && !strings.Contains(env.logs.String(), tc.wantLogged) {
				t.Fatalf("logs = %q, want generic error detail %q logged", env.logs.String(), tc.wantLogged)
			}
		})
	}
}

func TestWorkerExecuteRunOwnerAndPermissionFailures(t *testing.T) {
	cases := []struct {
		name       string
		prepare    func(env *workerTestEnv)
		wantMsg    string
		wantLogged string
	}{
		{
			name: "owner unavailable",
			prepare: func(env *workerTestEnv) {
				env.loader.err = fmt.Errorf("%w: user u1 is inactive", authmw.ErrActorUnavailable)
			},
			wantMsg: "owner unavailable or inactive",
		},
		{
			name: "owner loader other error",
			prepare: func(env *workerTestEnv) {
				env.loader.err = errors.New("roles query failed")
			},
			wantMsg:    "owner permission load failed",
			wantLogged: "roles query failed",
		},
		{
			name: "returned context missing actor",
			prepare: func(env *workerTestEnv) {
				env.loader.ctx = context.Background()
			},
			wantMsg: "owner lacks report permission",
		},
		{
			name: "revoked report.read permission",
			prepare: func(env *workerTestEnv) {
				env.loader.ctx = workerOwnerContext(workerTestActor("report.export"), fieldperm.AllowAll())
			},
			wantMsg: "owner lacks report permission",
		},
		{
			name: "revoked report.export permission",
			prepare: func(env *workerTestEnv) {
				env.loader.ctx = workerOwnerContext(workerTestActor("report.read"), fieldperm.AllowAll())
			},
			wantMsg: "owner lacks report permission",
		},
		{
			name: "no report permissions",
			prepare: func(env *workerTestEnv) {
				env.loader.ctx = workerOwnerContext(workerTestActor(), fieldperm.AllowAll())
			},
			wantMsg: "owner lacks report permission",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newWorkerTestEnv(t)
			tc.prepare(env)
			if err := env.worker.Tick(context.Background()); err != nil {
				t.Fatalf("Tick error = %v, want nil", err)
			}
			if env.exporter.calls != 0 {
				t.Fatalf("exporter calls = %d, want 0", env.exporter.calls)
			}
			if env.schedules.completeFailureCalls != 1 || env.schedules.completeFailureRunID != "run-1" {
				t.Fatalf("complete failure calls=%d runID=%q, want 1/run-1",
					env.schedules.completeFailureCalls, env.schedules.completeFailureRunID)
			}
			if env.schedules.completeFailureMessage != tc.wantMsg {
				t.Fatalf("failure message = %q, want %q", env.schedules.completeFailureMessage, tc.wantMsg)
			}
			if env.schedules.completeSuccessCalls != 0 || env.store.putCalls != 0 || env.audit.calls != 0 || env.schedules.pruneCalls != 0 {
				t.Fatalf("unexpected calls success=%d put=%d audit=%d prune=%d, want all 0",
					env.schedules.completeSuccessCalls, env.store.putCalls, env.audit.calls, env.schedules.pruneCalls)
			}
			if tc.wantLogged != "" && !strings.Contains(env.logs.String(), tc.wantLogged) {
				t.Fatalf("logs = %q, want %q logged", env.logs.String(), tc.wantLogged)
			}
		})
	}

	t.Run("superadmin without explicit permission codes is allowed", func(t *testing.T) {
		env := newWorkerTestEnv(t)
		admin := auth.Actor{UserID: "root", TenantID: "t1", IsSuperAdmin: true}
		env.loader.ctx = workerOwnerContext(admin, fieldperm.AllowAll())
		if err := env.worker.Tick(context.Background()); err != nil {
			t.Fatalf("Tick error = %v", err)
		}
		if env.exporter.calls != 1 || env.schedules.completeSuccessCalls != 1 || env.schedules.completeFailureCalls != 0 {
			t.Fatalf("exporter=%d success=%d failure=%d, want 1/1/0",
				env.exporter.calls, env.schedules.completeSuccessCalls, env.schedules.completeFailureCalls)
		}
		if actor, ok := auth.ActorFrom(env.exporter.ctx); !ok || !actor.IsSuperAdmin {
			t.Fatalf("exporter ctx actor = %+v (ok=%v), want superadmin", actor, ok)
		}
	})
}

func TestWorkerExecuteRunStorageWriteFailure(t *testing.T) {
	env := newWorkerTestEnv(t)
	env.store.putErr = errors.New("disk full: /var/lib/reports")
	if err := env.worker.Tick(context.Background()); err != nil {
		t.Fatalf("Tick error = %v, want nil", err)
	}
	if env.store.putCalls != 1 {
		t.Fatalf("store put calls = %d, want 1", env.store.putCalls)
	}
	if env.store.deleteCalls != 0 {
		t.Fatalf("store delete calls = %d, want 0", env.store.deleteCalls)
	}
	if env.schedules.completeFailureCalls != 1 || env.schedules.completeFailureMessage != "storage write failed" {
		t.Fatalf("complete failure calls=%d message=%q, want 1/storage write failed",
			env.schedules.completeFailureCalls, env.schedules.completeFailureMessage)
	}
	if env.schedules.completeFailureFinishedAt.Location() != time.UTC ||
		!env.schedules.completeFailureFinishedAt.Equal(workerTestNow()) {
		t.Fatalf("failure finished_at = %v, want %v UTC", env.schedules.completeFailureFinishedAt, workerTestNow())
	}
	if env.schedules.completeSuccessCalls != 0 || env.audit.calls != 0 || env.schedules.pruneCalls != 0 {
		t.Fatalf("unexpected calls success=%d audit=%d prune=%d, want all 0",
			env.schedules.completeSuccessCalls, env.audit.calls, env.schedules.pruneCalls)
	}
	if !strings.Contains(env.logs.String(), "disk full") {
		t.Fatalf("logs = %q, want storage error logged", env.logs.String())
	}
}

func TestWorkerExecuteRunCompleteSuccessFailureCleansUpFile(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantLog    string
		cleanupErr error
	}{
		{name: "generic error", err: errors.New("database unavailable"), wantLog: "database unavailable"},
		{name: "run deleted concurrently", err: fmt.Errorf("%w: run removed", domain.ErrNotFound), wantLog: "run removed"},
		{name: "cleanup delete failure is logged", err: fmt.Errorf("%w: run removed", domain.ErrNotFound), wantLog: "run removed", cleanupErr: errors.New("cleanup disk failure")},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newWorkerTestEnv(t)
			env.schedules.completeSuccessErr = tc.err
			env.store.deleteDefault = tc.cleanupErr
			wantKey := "tenant/t1/reports/sched-1/run-1.csv"
			file := workerTestExportFile()
			env.exporter.file = file

			if err := env.worker.Tick(context.Background()); err != nil {
				t.Fatalf("Tick error = %v, want nil", err)
			}
			if env.store.putCalls != 1 || env.store.putKey != wantKey {
				t.Fatalf("store put calls=%d key=%q, want 1/%q", env.store.putCalls, env.store.putKey, wantKey)
			}
			if env.schedules.completeSuccessCalls != 1 {
				t.Fatalf("complete success calls = %d, want 1", env.schedules.completeSuccessCalls)
			}
			if env.schedules.completeFailureCalls != 0 {
				t.Fatalf("complete failure calls = %d, want 0 (do not mark failed when success update fails)", env.schedules.completeFailureCalls)
			}
			if env.audit.calls != 0 || env.schedules.pruneCalls != 0 {
				t.Fatalf("audit calls=%d prune calls=%d, want 0/0 after completion failure", env.audit.calls, env.schedules.pruneCalls)
			}
			if env.store.deleteCalls != 1 || len(env.store.deleted) != 1 || env.store.deleted[0] != wantKey {
				t.Fatalf("store deleted = %v (calls=%d), want [%s]", env.store.deleted, env.store.deleteCalls, wantKey)
			}
			if env.store.deleteCtxErrs[0] != nil {
				t.Fatalf("cleanup delete ctx.Err() = %v, want nil", env.store.deleteCtxErrs[0])
			}
			if !strings.Contains(env.logs.String(), tc.wantLog) {
				t.Fatalf("logs = %q, want %q logged", env.logs.String(), tc.wantLog)
			}
			if tc.cleanupErr != nil && !strings.Contains(env.logs.String(), tc.cleanupErr.Error()) {
				t.Fatalf("logs = %q, want cleanup error %q logged", env.logs.String(), tc.cleanupErr.Error())
			}
		})
	}
}

func TestWorkerExecuteRunAuditFailureDoesNotFailRun(t *testing.T) {
	env := newWorkerTestEnv(t)
	env.audit.err = errors.New("audit store down")
	env.schedules.pruneKeys = []string{"old-key"}
	file := workerTestExportFile()
	env.exporter.file = file

	if err := env.worker.Tick(context.Background()); err != nil {
		t.Fatalf("Tick error = %v, want nil", err)
	}
	if env.schedules.completeSuccessCalls != 1 || env.schedules.completeFailureCalls != 0 {
		t.Fatalf("complete success/failure calls = %d/%d, want 1/0",
			env.schedules.completeSuccessCalls, env.schedules.completeFailureCalls)
	}
	if env.audit.calls != 1 {
		t.Fatalf("audit calls = %d, want 1", env.audit.calls)
	}
	if env.schedules.pruneCalls != 1 {
		t.Fatalf("prune calls = %d, want 1 after audit failure", env.schedules.pruneCalls)
	}
	if env.store.deleteCalls != 1 || env.store.deleted[0] != "old-key" {
		t.Fatalf("store deleted = %v, want [old-key]", env.store.deleted)
	}
	if !strings.Contains(env.logs.String(), "audit store down") {
		t.Fatalf("logs = %q, want audit failure logged", env.logs.String())
	}
}

func TestWorkerExecuteRunNilAuditRecorderIsSkipped(t *testing.T) {
	env := newWorkerTestEnv(t)
	env.audit = nil
	env.start()
	if err := env.worker.Tick(context.Background()); err != nil {
		t.Fatalf("Tick error = %v", err)
	}
	if env.schedules.completeSuccessCalls != 1 || env.schedules.completeFailureCalls != 0 {
		t.Fatalf("complete success/failure calls = %d/%d, want 1/0",
			env.schedules.completeSuccessCalls, env.schedules.completeFailureCalls)
	}
	if env.schedules.pruneCalls != 1 {
		t.Fatalf("prune calls = %d, want 1", env.schedules.pruneCalls)
	}
}

func TestWorkerExecuteRunPruneFailureDoesNotFailRun(t *testing.T) {
	env := newWorkerTestEnv(t)
	env.schedules.pruneErr = errors.New("prune query failed")
	if err := env.worker.Tick(context.Background()); err != nil {
		t.Fatalf("Tick error = %v, want nil", err)
	}
	if env.schedules.completeSuccessCalls != 1 || env.schedules.completeFailureCalls != 0 {
		t.Fatalf("complete success/failure calls = %d/%d, want 1/0",
			env.schedules.completeSuccessCalls, env.schedules.completeFailureCalls)
	}
	if env.audit.calls != 1 || env.schedules.pruneCalls != 1 {
		t.Fatalf("audit calls=%d prune calls=%d, want 1/1", env.audit.calls, env.schedules.pruneCalls)
	}
	if env.store.deleteCalls != 0 {
		t.Fatalf("store delete calls = %d, want 0", env.store.deleteCalls)
	}
	if !strings.Contains(env.logs.String(), "prune query failed") {
		t.Fatalf("logs = %q, want prune failure logged", env.logs.String())
	}
}

func TestWorkerExecuteRunPruneDeletesReturnedFiles(t *testing.T) {
	env := newWorkerTestEnv(t)
	env.schedules.pruneKeys = []string{"", "old-1", "old-2", "old-3"}
	env.store.deleteErrs = map[string]error{"old-1": errors.New("delete old-1 failed")}
	if err := env.worker.Tick(context.Background()); err != nil {
		t.Fatalf("Tick error = %v, want nil", err)
	}
	if env.schedules.completeSuccessCalls != 1 || env.schedules.completeFailureCalls != 0 {
		t.Fatalf("complete success/failure calls = %d/%d, want 1/0",
			env.schedules.completeSuccessCalls, env.schedules.completeFailureCalls)
	}
	wantDeleted := []string{"old-1", "old-2", "old-3"}
	if !reflect.DeepEqual(env.store.deleted, wantDeleted) {
		t.Fatalf("store deleted = %v, want %v", env.store.deleted, wantDeleted)
	}
	for i, ctxErr := range env.store.deleteCtxErrs {
		if ctxErr != nil {
			t.Fatalf("delete #%d ctx.Err() = %v, want nil", i, ctxErr)
		}
	}
	if !strings.Contains(env.logs.String(), "old-1") {
		t.Fatalf("logs = %q, want failed delete key old-1 logged", env.logs.String())
	}
}

func TestWorkerExecuteRunLogsCompletionFailure(t *testing.T) {
	env := newWorkerTestEnv(t)
	env.schedules.completeFailureErr = errors.New("failure update failed")
	env.exporter.err = domain.ErrReportNotFound
	if err := env.worker.Tick(context.Background()); err != nil {
		t.Fatalf("Tick error = %v, want nil", err)
	}
	if env.schedules.completeFailureCalls != 1 {
		t.Fatalf("complete failure calls = %d, want 1", env.schedules.completeFailureCalls)
	}
	if !strings.Contains(env.logs.String(), "failure update failed") {
		t.Fatalf("logs = %q, want completion failure logged", env.logs.String())
	}
}

// runCancelSchedules is a minimal thread-safe ScheduleRepository for Run loop
// tests. It fails the first recover call to exercise tick error logging, then
// signals the claimed channel once a subsequent tick reaches ClaimPendingRuns.
type runCancelSchedules struct {
	domain.ScheduleRepository
	recoverCalls atomic.Int32
	enqueueCalls atomic.Int32
	claimed      chan struct{}
	claimOnce    sync.Once
}

func (f *runCancelSchedules) RecoverStaleRuns(context.Context, time.Time, time.Time) (int, error) {
	if f.recoverCalls.Add(1) == 1 {
		return 0, errors.New("first tick recover failure")
	}
	return 0, nil
}

func (f *runCancelSchedules) EnqueueDueSchedules(context.Context, time.Time, int) (int, error) {
	f.enqueueCalls.Add(1)
	return 0, nil
}

func (f *runCancelSchedules) ClaimPendingRuns(context.Context, time.Time, int) ([]*domain.ReportScheduleRun, error) {
	if f.enqueueCalls.Load() >= 1 {
		f.claimOnce.Do(func() { close(f.claimed) })
	}
	return nil, nil
}

func TestWorkerRunLogsTickErrorsAndReturnsNilOnCancel(t *testing.T) {
	schedules := &runCancelSchedules{claimed: make(chan struct{})}
	var logs bytes.Buffer
	worker := NewWorker(WorkerDeps{
		Schedules: schedules,
		Exporter:  &fakeExporter{},
		Storage:   &fakeWorkerStore{},
		Actors:    &fakeOwnerLoader{},
		Now:       time.Now,
		Log:       slog.New(slog.NewTextHandler(&logs, nil)),
	}, WorkerConfig{
		Interval:   5 * time.Millisecond,
		BatchSize:  3,
		Retention:  5,
		StaleAfter: time.Minute,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()

	select {
	case <-schedules.claimed:
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not keep ticking after the first tick error")
	}
	if got := schedules.enqueueCalls.Load(); got < 1 {
		t.Fatalf("enqueue calls = %d, want >= 1", got)
	}
	if got := schedules.recoverCalls.Load(); got < 2 {
		t.Fatalf("recover calls = %d, want >= 2", got)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run error = %v, want nil on context cancel", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not return promptly after context cancel")
	}

	if !strings.Contains(logs.String(), "first tick recover failure") {
		t.Fatalf("logs = %q, want tick error logged", logs.String())
	}
	recoverCallsAfterStop := schedules.recoverCalls.Load()
	time.Sleep(25 * time.Millisecond)
	if got := schedules.recoverCalls.Load(); got != recoverCallsAfterStop {
		t.Fatalf("recover calls after Run returned = %d, want %d (loop must stop)", got, recoverCallsAfterStop)
	}
}

func TestWorkerRunWithCanceledContextReturnsPromptly(t *testing.T) {
	schedules := &runCancelSchedules{claimed: make(chan struct{})}
	worker := NewWorker(WorkerDeps{
		Schedules: schedules,
		Exporter:  &fakeExporter{},
		Storage:   &fakeWorkerStore{},
		Actors:    &fakeOwnerLoader{},
		Now:       time.Now,
		Log:       slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, WorkerConfig{
		Interval:   time.Hour,
		BatchSize:  3,
		Retention:  5,
		StaleAfter: time.Minute,
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run error = %v, want nil", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return promptly for canceled context")
	}
}

func TestWorkerNilLoggerIsSafe(t *testing.T) {
	schedules := &workerTestSchedules{recoverN: 1, claimRuns: nil}
	worker := NewWorker(WorkerDeps{
		Schedules: schedules,
		Exporter:  &fakeExporter{},
		Storage:   &fakeWorkerStore{},
		Actors:    &fakeOwnerLoader{},
		Now:       func() time.Time { return workerTestNow() },
		Log:       nil,
	}, WorkerConfig{
		Interval:   time.Millisecond,
		BatchSize:  3,
		Retention:  5,
		StaleAfter: time.Minute,
	})
	if err := worker.Tick(context.Background()); err != nil {
		t.Fatalf("Tick error = %v", err)
	}
	if schedules.recoverCalls != 1 {
		t.Fatalf("recover calls = %d, want 1", schedules.recoverCalls)
	}
}

func TestWorkerExecuteRunCancellationLeavesRunRunning(t *testing.T) {
	actor := workerTestActor("report.read", "report.export")
	cases := []struct {
		name         string
		setup        func(env *workerTestEnv) (context.Context, context.CancelFunc)
		wantLoader   int
		wantExporter int
		wantPut      int
	}{
		{
			name: "parent context canceled before executeRun",
			setup: func(env *workerTestEnv) (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				return ctx, cancel
			},
		},
		{
			name: "during owner load with cancellation error",
			setup: func(env *workerTestEnv) (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(context.Background())
				env.loader.onLoad = cancel
				env.loader.err = fmt.Errorf("load owner: %w", context.Canceled)
				return ctx, cancel
			},
			wantLoader: 1,
		},
		{
			name: "during owner load with canceled parent and successful load",
			setup: func(env *workerTestEnv) (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(context.Background())
				env.loader.onLoad = cancel
				env.loader.ctx = workerOwnerContext(actor, fieldperm.AllowAll())
				return ctx, cancel
			},
			wantLoader: 1,
		},
		{
			name: "during export with cancellation error",
			setup: func(env *workerTestEnv) (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(context.Background())
				env.exporter.exportFn = func(key, format string) (*ExportFile, error) {
					cancel()
					return nil, fmt.Errorf("export %s: %w", key, context.Canceled)
				}
				return ctx, cancel
			},
			wantLoader: 1, wantExporter: 1,
		},
		{
			name: "during export with canceled parent and non-cancellation error",
			setup: func(env *workerTestEnv) (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(context.Background())
				env.exporter.exportFn = func(key, format string) (*ExportFile, error) {
					cancel()
					return nil, errors.New("driver aborted")
				}
				return ctx, cancel
			},
			wantLoader: 1, wantExporter: 1,
		},
		{
			name: "during export with deadline exceeded error",
			setup: func(env *workerTestEnv) (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(context.Background())
				env.exporter.err = fmt.Errorf("query: %w", context.DeadlineExceeded)
				return ctx, cancel
			},
			wantLoader: 1, wantExporter: 1,
		},
		{
			name: "during storage put with cancellation error",
			setup: func(env *workerTestEnv) (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(context.Background())
				env.store.onPut = cancel
				env.store.putErr = fmt.Errorf("write: %w", context.Canceled)
				return ctx, cancel
			},
			wantLoader: 1, wantExporter: 1, wantPut: 1,
		},
		{
			name: "during storage put with canceled parent and non-cancellation error",
			setup: func(env *workerTestEnv) (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(context.Background())
				env.store.onPut = cancel
				env.store.putErr = errors.New("disk full")
				return ctx, cancel
			},
			wantLoader: 1, wantExporter: 1, wantPut: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newWorkerTestEnv(t)
			ctx, cancel := tc.setup(env)
			defer cancel()
			env.worker.executeRun(ctx, env.run)

			if env.loader.calls != tc.wantLoader || env.exporter.calls != tc.wantExporter || env.store.putCalls != tc.wantPut {
				t.Fatalf("calls loader=%d exporter=%d put=%d, want %d/%d/%d",
					env.loader.calls, env.exporter.calls, env.store.putCalls,
					tc.wantLoader, tc.wantExporter, tc.wantPut)
			}
			if env.schedules.completeFailureCalls != 0 {
				t.Fatalf("CompleteRunFailure calls = %d (message %q), want 0 on shutdown cancellation",
					env.schedules.completeFailureCalls, env.schedules.completeFailureMessage)
			}
			if env.schedules.completeSuccessCalls != 0 {
				t.Fatalf("CompleteRunSuccess calls = %d, want 0 on shutdown cancellation", env.schedules.completeSuccessCalls)
			}
			if env.store.deleteCalls != 0 || env.audit.calls != 0 || env.schedules.pruneCalls != 0 {
				t.Fatalf("delete=%d audit=%d prune=%d, want 0/0/0",
					env.store.deleteCalls, env.audit.calls, env.schedules.pruneCalls)
			}
			if env.run.Status != domain.RunRunning {
				t.Fatalf("run status = %q, want running for stale recovery", env.run.Status)
			}
			logs := env.logs.String()
			if !strings.Contains(logs, "interrupted") {
				t.Fatalf("logs = %q, want interruption log", logs)
			}
			for _, misleading := range []string{
				"owner unavailable or inactive",
				"owner permission load failed",
				"owner lacks report permission",
				"report not found",
				"invalid report params",
				"export failed",
				"storage write failed",
				"report export run failed",
			} {
				if strings.Contains(logs, misleading) {
					t.Fatalf("logs = %q, must not contain misleading failure %q", logs, misleading)
				}
			}
		})
	}
}

func TestWorkerTickStopsMidBatchWhenContextCanceled(t *testing.T) {
	env := newWorkerTestEnv(t)
	run1 := workerTestRun()
	run2 := workerTestRun()
	run2.ID = "run-2"
	run1.ReportKey = "report-one"
	env.schedules.claimRuns = []*domain.ReportScheduleRun{run1, run2}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	env.exporter.exportFn = func(key, format string) (*ExportFile, error) {
		if key == "report-one" {
			cancel()
			return nil, context.Canceled
		}
		return workerTestExportFile(), nil
	}

	if err := env.worker.Tick(ctx); err != nil {
		t.Fatalf("Tick error = %v, want nil", err)
	}
	if env.loader.calls != 1 || env.exporter.calls != 1 {
		t.Fatalf("loader calls=%d exporter calls=%d, want 1/1 (second claimed run must stay untouched)",
			env.loader.calls, env.exporter.calls)
	}
	if env.schedules.completeSuccessCalls != 0 || env.schedules.completeFailureCalls != 0 {
		t.Fatalf("complete success/failure calls = %d/%d, want 0/0",
			env.schedules.completeSuccessCalls, env.schedules.completeFailureCalls)
	}
	if env.store.putCalls != 0 || env.audit.calls != 0 || env.schedules.pruneCalls != 0 {
		t.Fatalf("put=%d audit=%d prune=%d, want 0/0/0", env.store.putCalls, env.audit.calls, env.schedules.pruneCalls)
	}
	if run1.Status != domain.RunRunning || run2.Status != domain.RunRunning {
		t.Fatalf("run statuses = %q/%q, want both running for stale recovery", run1.Status, run2.Status)
	}
}

func TestWorkerTickWithAlreadyCanceledContextSkipsClaimedRuns(t *testing.T) {
	env := newWorkerTestEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := env.worker.Tick(ctx); err != nil {
		t.Fatalf("Tick error = %v, want nil", err)
	}
	if env.loader.calls != 0 || env.exporter.calls != 0 || env.store.putCalls != 0 {
		t.Fatalf("loader=%d exporter=%d put=%d, want 0/0/0", env.loader.calls, env.exporter.calls, env.store.putCalls)
	}
	if env.schedules.completeSuccessCalls != 0 || env.schedules.completeFailureCalls != 0 {
		t.Fatalf("complete success/failure calls = %d/%d, want 0/0",
			env.schedules.completeSuccessCalls, env.schedules.completeFailureCalls)
	}
	if !strings.Contains(env.logs.String(), "interrupted") {
		t.Fatalf("logs = %q, want tick interruption log", env.logs.String())
	}
}

func TestWorkerExecuteRunSuccessUsesDetachedContextAfterCancel(t *testing.T) {
	actor := workerTestActor("report.read", "report.export")
	access := fieldperm.AllowAll()

	newEnv := func(t *testing.T) (*workerTestEnv, context.Context, context.CancelFunc) {
		t.Helper()
		env := newWorkerTestEnv(t)
		ctx, cancel := context.WithCancel(context.Background())
		env.loader.ctx = nil
		env.loader.ctxFn = func(parent context.Context) context.Context {
			return workerDerivedOwnerContext(parent, actor, access)
		}
		env.schedules.pruneKeys = []string{"", "pruned-1", "pruned-2"}
		return env, ctx, cancel
	}
	assertDetachedSuccess := func(t *testing.T, env *workerTestEnv, ctx context.Context) {
		t.Helper()
		if ctx.Err() == nil {
			t.Fatal("test setup: parent context was not canceled")
		}
		if env.schedules.completeSuccessCalls != 1 || env.schedules.completeFailureCalls != 0 {
			t.Fatalf("complete success/failure calls = %d/%d, want 1/0",
				env.schedules.completeSuccessCalls, env.schedules.completeFailureCalls)
		}
		if env.schedules.completeSuccessRunID != "run-1" {
			t.Fatalf("complete success runID = %q, want run-1", env.schedules.completeSuccessRunID)
		}
		assertWorkerDetachedOwnerContext(t, "CompleteRunSuccess", env.schedules.completeSuccessCtx, env.schedules.completeSuccessCtxErr)
		if env.audit.calls != 1 || env.audit.input.Action != "report.export" {
			t.Fatalf("audit calls=%d action=%q, want 1/report.export", env.audit.calls, env.audit.input.Action)
		}
		assertWorkerDetachedOwnerContext(t, "Audit.Record", env.audit.ctx, env.audit.ctxErr)
		if env.schedules.pruneCalls != 1 {
			t.Fatalf("prune calls = %d, want 1", env.schedules.pruneCalls)
		}
		assertWorkerDetachedOwnerContext(t, "PruneRuns", env.schedules.pruneCtx, env.schedules.pruneCtxErr)
		wantDeleted := []string{"pruned-1", "pruned-2"}
		if !reflect.DeepEqual(env.store.deleted, wantDeleted) {
			t.Fatalf("store deleted = %v, want %v", env.store.deleted, wantDeleted)
		}
		for i, deleteCtx := range env.store.deleteCtxs {
			assertWorkerDetachedOwnerContext(t, fmt.Sprintf("Storage.Delete[%d]", i), deleteCtx, env.store.deleteCtxErrs[i])
		}
	}

	t.Run("exporter cancels parent and returns success", func(t *testing.T) {
		env, ctx, cancel := newEnv(t)
		defer cancel()
		env.exporter.exportFn = func(key, format string) (*ExportFile, error) {
			cancel()
			return workerTestExportFile(), nil
		}
		if err := env.worker.Tick(ctx); err != nil {
			t.Fatalf("Tick error = %v, want nil", err)
		}
		assertDetachedSuccess(t, env, ctx)
	})

	t.Run("parent canceled during CompleteRunSuccess", func(t *testing.T) {
		env, ctx, cancel := newEnv(t)
		defer cancel()
		env.schedules.onCompleteSuccess = cancel
		if err := env.worker.Tick(ctx); err != nil {
			t.Fatalf("Tick error = %v, want nil", err)
		}
		assertDetachedSuccess(t, env, ctx)
	})

	t.Run("parent canceled during storage put before completion", func(t *testing.T) {
		env, ctx, cancel := newEnv(t)
		defer cancel()
		env.store.onPut = cancel
		if err := env.worker.Tick(ctx); err != nil {
			t.Fatalf("Tick error = %v, want nil", err)
		}
		assertDetachedSuccess(t, env, ctx)
	})

	t.Run("audit failure with canceled parent still completes prune", func(t *testing.T) {
		env, ctx, cancel := newEnv(t)
		defer cancel()
		env.audit.err = errors.New("audit down")
		env.exporter.exportFn = func(key, format string) (*ExportFile, error) {
			cancel()
			return workerTestExportFile(), nil
		}
		if err := env.worker.Tick(ctx); err != nil {
			t.Fatalf("Tick error = %v, want nil", err)
		}
		assertDetachedSuccess(t, env, ctx)
		if !strings.Contains(env.logs.String(), "audit down") {
			t.Fatalf("logs = %q, want audit failure logged", env.logs.String())
		}
	})

	t.Run("prune failure with canceled parent only logs", func(t *testing.T) {
		env, ctx, cancel := newEnv(t)
		defer cancel()
		env.schedules.pruneErr = errors.New("prune down")
		env.exporter.exportFn = func(key, format string) (*ExportFile, error) {
			cancel()
			return workerTestExportFile(), nil
		}
		if err := env.worker.Tick(ctx); err != nil {
			t.Fatalf("Tick error = %v, want nil", err)
		}
		if ctx.Err() == nil {
			t.Fatal("test setup: parent context was not canceled")
		}
		if env.schedules.completeSuccessCalls != 1 || env.schedules.completeFailureCalls != 0 {
			t.Fatalf("complete success/failure calls = %d/%d, want 1/0",
				env.schedules.completeSuccessCalls, env.schedules.completeFailureCalls)
		}
		assertWorkerDetachedOwnerContext(t, "CompleteRunSuccess", env.schedules.completeSuccessCtx, env.schedules.completeSuccessCtxErr)
		if env.audit.calls != 1 {
			t.Fatalf("audit calls = %d, want 1", env.audit.calls)
		}
		assertWorkerDetachedOwnerContext(t, "Audit.Record", env.audit.ctx, env.audit.ctxErr)
		if env.schedules.pruneCalls != 1 {
			t.Fatalf("prune calls = %d, want 1", env.schedules.pruneCalls)
		}
		assertWorkerDetachedOwnerContext(t, "PruneRuns", env.schedules.pruneCtx, env.schedules.pruneCtxErr)
		if env.store.deleteCalls != 0 {
			t.Fatalf("store delete calls = %d, want 0", env.store.deleteCalls)
		}
		if !strings.Contains(env.logs.String(), "prune down") {
			t.Fatalf("logs = %q, want prune failure logged", env.logs.String())
		}
	})
}

func TestWorkerCompleteRunSuccessFailureCleanupUsesDetachedContext(t *testing.T) {
	actor := workerTestActor("report.read", "report.export")
	access := fieldperm.AllowAll()
	env := newWorkerTestEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	env.loader.ctx = nil
	env.loader.ctxFn = func(parent context.Context) context.Context {
		return workerDerivedOwnerContext(parent, actor, access)
	}
	env.exporter.exportFn = func(key, format string) (*ExportFile, error) {
		cancel()
		return workerTestExportFile(), nil
	}
	env.schedules.completeSuccessErr = fmt.Errorf("%w: run removed", domain.ErrNotFound)

	if err := env.worker.Tick(ctx); err != nil {
		t.Fatalf("Tick error = %v, want nil", err)
	}
	if ctx.Err() == nil {
		t.Fatal("test setup: parent context was not canceled")
	}
	if env.schedules.completeSuccessCalls != 1 || env.schedules.completeFailureCalls != 0 {
		t.Fatalf("complete success/failure calls = %d/%d, want 1/0",
			env.schedules.completeSuccessCalls, env.schedules.completeFailureCalls)
	}
	assertWorkerDetachedOwnerContext(t, "CompleteRunSuccess", env.schedules.completeSuccessCtx, env.schedules.completeSuccessCtxErr)
	if env.audit.calls != 0 || env.schedules.pruneCalls != 0 {
		t.Fatalf("audit calls=%d prune calls=%d, want 0/0 after completion failure",
			env.audit.calls, env.schedules.pruneCalls)
	}
	wantKey := "tenant/t1/reports/sched-1/run-1.csv"
	if env.store.deleteCalls != 1 || !reflect.DeepEqual(env.store.deleted, []string{wantKey}) {
		t.Fatalf("store deleted = %v (calls=%d), want [%s]", env.store.deleted, env.store.deleteCalls, wantKey)
	}
	assertWorkerDetachedOwnerContext(t, "cleanup Storage.Delete", env.store.deleteCtxs[0], env.store.deleteCtxErrs[0])
}

func TestWorkerFailRunUsesDetachedContext(t *testing.T) {
	env := newWorkerTestEnv(t)
	actor := workerTestActor("report.read", "report.export")
	ctx, cancel := context.WithCancel(context.Background())
	ctx = workerDerivedOwnerContext(ctx, actor, fieldperm.AllowAll())
	cancel()

	env.worker.failRun(ctx, env.run, "owner lacks report permission")

	if env.schedules.completeFailureCalls != 1 || env.schedules.completeFailureRunID != "run-1" ||
		env.schedules.completeFailureMessage != "owner lacks report permission" {
		t.Fatalf("complete failure calls=%d run=%q message=%q, want 1/run-1/owner lacks report permission",
			env.schedules.completeFailureCalls, env.schedules.completeFailureRunID, env.schedules.completeFailureMessage)
	}
	if env.schedules.completeFailureFinishedAt.Location() != time.UTC ||
		!env.schedules.completeFailureFinishedAt.Equal(workerTestNow()) {
		t.Fatalf("failure finished_at = %v, want %v UTC", env.schedules.completeFailureFinishedAt, workerTestNow())
	}
	assertWorkerDetachedOwnerContext(t, "CompleteRunFailure", env.schedules.completeFailureCtx, env.schedules.completeFailureCtxErr)
}
