package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	systemapp "github.com/mlf-erp/mlf-erp/internal/modules/system/app"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/authmw"
	"github.com/mlf-erp/mlf-erp/internal/platform/storage"
)

// ExportRunner generates an export file using the caller's actor context.
type ExportRunner interface {
	Export(ctx context.Context, key, format string, raw map[string]string) (*ExportFile, error)
}

// OwnerContextLoader resolves the current actor, data-scope and field-access
// context of a schedule/run owner.
type OwnerContextLoader interface {
	LoadOwnerContext(ctx context.Context, tenantID, userID string) (context.Context, error)
}

// AuditRecorder records audit entries for completed exports.
type AuditRecorder interface {
	Record(ctx context.Context, input systemapp.AuditInput) error
}

type WorkerConfig struct {
	Interval   time.Duration
	BatchSize  int
	Retention  int
	StaleAfter time.Duration
}

type WorkerDeps struct {
	Schedules domain.ScheduleRepository
	Exporter  ExportRunner
	Storage   storage.Store
	Actors    OwnerContextLoader
	Audit     AuditRecorder
	Now       func() time.Time
	Log       *slog.Logger
}

// Worker polls due report schedules and pending export runs.
type Worker struct {
	deps WorkerDeps
	cfg  WorkerConfig
}

func NewWorker(deps WorkerDeps, cfg WorkerConfig) *Worker {
	return &Worker{deps: deps, cfg: cfg}
}

func (w *Worker) logger() *slog.Logger {
	if w.deps.Log != nil {
		return w.deps.Log
	}
	return slog.Default()
}

func (w *Worker) nowUTC() time.Time {
	if w.deps.Now != nil {
		return w.deps.Now().UTC()
	}
	return time.Now().UTC()
}

// Run executes one tick immediately and then polls every cfg.Interval until
// ctx is canceled. Tick errors are logged and do not stop the loop.
func (w *Worker) Run(ctx context.Context) error {
	if err := w.Tick(ctx); err != nil && ctx.Err() == nil {
		w.logger().Error("report worker tick failed", "error", err)
	}

	interval := w.cfg.Interval
	if interval <= 0 {
		interval = 30 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := w.Tick(ctx); err != nil && ctx.Err() == nil {
				w.logger().Error("report worker tick failed", "error", err)
			}
		}
	}
}

// Tick recovers stale runs, enqueues due schedules, claims pending runs and
// executes each claimed run. Errors from the scheduling steps are wrapped and
// returned; per-run failures are recorded on the run and do not abort the tick.
func (w *Worker) Tick(ctx context.Context) error {
	now := w.nowUTC()
	log := w.logger()

	if n, err := w.deps.Schedules.RecoverStaleRuns(ctx, now.Add(-w.cfg.StaleAfter), now); err != nil {
		return fmt.Errorf("recover stale runs: %w", err)
	} else if n > 0 {
		log.Info("recovered stale report runs", "count", n)
	}

	if n, err := w.deps.Schedules.EnqueueDueSchedules(ctx, now, w.cfg.BatchSize); err != nil {
		return fmt.Errorf("enqueue due schedules: %w", err)
	} else if n > 0 {
		log.Info("enqueued report schedule runs", "count", n)
	}

	runs, err := w.deps.Schedules.ClaimPendingRuns(ctx, now, w.cfg.BatchSize)
	if err != nil {
		return fmt.Errorf("claim pending runs: %w", err)
	}
	log.Info("claimed report runs", "count", len(runs))
	for _, run := range runs {
		if run == nil {
			continue
		}
		if ctx.Err() != nil {
			// Leave unstarted runs running; stale recovery marks them interrupted.
			log.Info("report worker tick interrupted; leaving remaining claimed runs for stale recovery")
			break
		}
		w.executeRun(ctx, run)
	}
	return nil
}

const postRunTimeout = 30 * time.Second

// detachedPostContext returns a bounded context that keeps the values (actor,
// tenant, field access) of ctx but is not canceled when the worker shuts down.
func detachedPostContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), postRunTimeout)
}

// runPostCommit invokes one terminal worker operation with a fresh detached,
// bounded context so a slow or stalled operation cannot consume the timeout
// budget of subsequent cleanup, audit or retention operations.
func runPostCommit(ctx context.Context, fn func(context.Context) error) error {
	postCtx, cancel := detachedPostContext(ctx)
	defer cancel()
	return fn(postCtx)
}

// isWorkerCancellation reports whether the parent context is canceled or err
// is a context cancellation/deadline error.
func isWorkerCancellation(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func (w *Worker) logInterrupted(run *domain.ReportScheduleRun, stage string) {
	w.logger().Warn("report export run interrupted; leaving run running for stale recovery",
		"run_id", run.ID, "schedule_id", run.ScheduleID, "stage", stage)
}

func (w *Worker) executeRun(ctx context.Context, run *domain.ReportScheduleRun) {
	log := w.logger()

	// During worker shutdown a claimed run is left running so stale recovery
	// can mark it interrupted; it must not be failed as an owner/export error.
	if ctx.Err() != nil {
		w.logInterrupted(run, "start")
		return
	}

	ownerCtx, err := w.deps.Actors.LoadOwnerContext(ctx, run.TenantID, run.OwnerID)
	if isWorkerCancellation(ctx, err) {
		w.logInterrupted(run, "owner load")
		return
	}
	if err != nil {
		if errors.Is(err, authmw.ErrActorUnavailable) {
			w.failRun(ctx, run, "owner unavailable or inactive")
			return
		}
		log.Error("report worker owner permission load failed",
			"run_id", run.ID, "schedule_id", run.ScheduleID, "error", err)
		w.failRun(ctx, run, "owner permission load failed")
		return
	}
	if ownerCtx == nil {
		ownerCtx = ctx
	}

	actor, ok := auth.ActorFrom(ownerCtx)
	if !ok || (!actor.IsSuperAdmin && (!actor.HasPermission("report.read") || !actor.HasPermission("report.export"))) {
		w.failRun(ctx, run, "owner lacks report permission")
		return
	}
	if ctx.Err() != nil {
		w.logInterrupted(run, "export")
		return
	}

	file, err := w.deps.Exporter.Export(ownerCtx, run.ReportKey, run.Format, run.Params)
	if err != nil {
		if isWorkerCancellation(ctx, err) {
			w.logInterrupted(run, "export")
			return
		}
		message := "export failed"
		switch {
		case errors.Is(err, domain.ErrReportNotFound):
			message = "report not found"
		case errors.Is(err, domain.ErrInvalidInput):
			message = "invalid report params"
		case errors.Is(err, domain.ErrExportTooLarge):
			message = fmt.Sprintf("report export exceeds %d rows", domain.ExportRowLimit)
		default:
			log.Error("report worker export failed",
				"run_id", run.ID, "schedule_id", run.ScheduleID, "error", err)
		}
		w.failRun(ctx, run, message)
		return
	}
	if file == nil {
		if ctx.Err() != nil {
			w.logInterrupted(run, "export")
			return
		}
		log.Error("report worker export returned no file",
			"run_id", run.ID, "schedule_id", run.ScheduleID)
		w.failRun(ctx, run, "export failed")
		return
	}

	storageKey := fmt.Sprintf("tenant/%s/reports/%s/%s.%s", run.TenantID, run.ScheduleID, run.ID, run.Format)
	if err := w.deps.Storage.Put(ownerCtx, storageKey, bytes.NewReader(file.Body), int64(len(file.Body)), file.ContentType); err != nil {
		if isWorkerCancellation(ctx, err) {
			w.logInterrupted(run, "storage write")
			return
		}
		log.Error("report worker storage write failed",
			"run_id", run.ID, "schedule_id", run.ScheduleID, "error", err)
		w.failRun(ctx, run, "storage write failed")
		return
	}

	// The export file has been stored. Each terminal operation gets its own
	// fresh detached bounded context so shutdown cannot cancel it and a slow
	// operation cannot consume the timeout budget of the ones that follow.
	completion := domain.RunCompletion{
		StorageKey:  storageKey,
		Filename:    file.Filename,
		ContentType: file.ContentType,
		SizeBytes:   int64(len(file.Body)),
		RowCount:    file.RowCount,
		FinishedAt:  w.nowUTC(),
	}
	if err := runPostCommit(ownerCtx, func(postCtx context.Context) error {
		return w.deps.Schedules.CompleteRunSuccess(postCtx, run.ID, completion)
	}); err != nil {
		log.Error("report worker complete run success failed",
			"run_id", run.ID, "schedule_id", run.ScheduleID, "error", err)
		// The run may have been deleted concurrently (schedule deletion) or the
		// update failed; remove the just-written file so it is not orphaned.
		if delErr := runPostCommit(ownerCtx, func(postCtx context.Context) error {
			return w.deps.Storage.Delete(postCtx, storageKey)
		}); delErr != nil {
			log.Error("report worker cleanup of orphaned export file failed",
				"run_id", run.ID, "schedule_id", run.ScheduleID, "key", storageKey, "error", delErr)
		}
		return
	}
	log.Info("report export run succeeded",
		"run_id", run.ID, "schedule_id", run.ScheduleID, "format", file.Format, "row_count", file.RowCount)

	if w.deps.Audit != nil {
		input := systemapp.AuditInput{
			Action:       "report.export",
			ResourceType: "report",
			ResourceID:   run.ReportKey,
			After: map[string]any{
				"report_key":  run.ReportKey,
				"format":      file.Format,
				"params":      file.Params,
				"row_count":   file.RowCount,
				"schedule_id": run.ScheduleID,
				"run_id":      run.ID,
				"trigger":     string(run.Trigger),
			},
		}
		if err := runPostCommit(ownerCtx, func(postCtx context.Context) error {
			return w.deps.Audit.Record(postCtx, input)
		}); err != nil {
			log.Error("report worker audit record failed",
				"run_id", run.ID, "schedule_id", run.ScheduleID, "error", err)
		}
	}

	var keys []string
	if err := runPostCommit(ownerCtx, func(postCtx context.Context) error {
		var pruneErr error
		keys, pruneErr = w.deps.Schedules.PruneRuns(postCtx, run.TenantID, run.ScheduleID, w.cfg.Retention)
		return pruneErr
	}); err != nil {
		log.Error("report worker prune runs failed",
			"run_id", run.ID, "schedule_id", run.ScheduleID, "error", err)
		return
	}
	for _, key := range keys {
		if key == "" {
			continue
		}
		if err := runPostCommit(ownerCtx, func(postCtx context.Context) error {
			return w.deps.Storage.Delete(postCtx, key)
		}); err != nil {
			log.Error("report worker delete pruned export file failed",
				"run_id", run.ID, "schedule_id", run.ScheduleID, "key", key, "error", err)
		}
	}
}

func (w *Worker) failRun(ctx context.Context, run *domain.ReportScheduleRun, message string) {
	log := w.logger()
	log.Warn("report export run failed",
		"run_id", run.ID, "schedule_id", run.ScheduleID, "reason", message)
	// Detach cancellation so a shutdown in the terminal update window still
	// records the failure with its own bounded timeout.
	if err := runPostCommit(ctx, func(postCtx context.Context) error {
		return w.deps.Schedules.CompleteRunFailure(postCtx, run.ID, message, w.nowUTC())
	}); err != nil {
		log.Error("report worker complete run failure failed",
			"run_id", run.ID, "schedule_id", run.ScheduleID, "reason", message, "error", err)
	}
}
