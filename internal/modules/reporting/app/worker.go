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
	for _, run := range runs {
		if run == nil {
			continue
		}
		w.executeRun(ctx, run)
	}
	return nil
}

func (w *Worker) executeRun(ctx context.Context, run *domain.ReportScheduleRun) {
	log := w.logger()

	ownerCtx, err := w.deps.Actors.LoadOwnerContext(ctx, run.TenantID, run.OwnerID)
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

	file, err := w.deps.Exporter.Export(ownerCtx, run.ReportKey, run.Format, run.Params)
	if err != nil {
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
		log.Error("report worker export returned no file",
			"run_id", run.ID, "schedule_id", run.ScheduleID)
		w.failRun(ctx, run, "export failed")
		return
	}

	storageKey := fmt.Sprintf("tenant/%s/reports/%s/%s.%s", run.TenantID, run.ScheduleID, run.ID, run.Format)
	if err := w.deps.Storage.Put(ownerCtx, storageKey, bytes.NewReader(file.Body), int64(len(file.Body)), file.ContentType); err != nil {
		log.Error("report worker storage write failed",
			"run_id", run.ID, "schedule_id", run.ScheduleID, "error", err)
		w.failRun(ctx, run, "storage write failed")
		return
	}

	completion := domain.RunCompletion{
		StorageKey:  storageKey,
		Filename:    file.Filename,
		ContentType: file.ContentType,
		SizeBytes:   int64(len(file.Body)),
		RowCount:    file.RowCount,
		FinishedAt:  w.nowUTC(),
	}
	if err := w.deps.Schedules.CompleteRunSuccess(context.WithoutCancel(ownerCtx), run.ID, completion); err != nil {
		log.Error("report worker complete run success failed",
			"run_id", run.ID, "schedule_id", run.ScheduleID, "error", err)
		// The run may have been deleted concurrently (schedule deletion) or the
		// update failed; remove the just-written file so it is not orphaned.
		if delErr := w.deps.Storage.Delete(context.WithoutCancel(ownerCtx), storageKey); delErr != nil {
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
		if err := w.deps.Audit.Record(ownerCtx, input); err != nil {
			log.Error("report worker audit record failed",
				"run_id", run.ID, "schedule_id", run.ScheduleID, "error", err)
		}
	}

	keys, err := w.deps.Schedules.PruneRuns(ownerCtx, run.TenantID, run.ScheduleID, w.cfg.Retention)
	if err != nil {
		log.Error("report worker prune runs failed",
			"run_id", run.ID, "schedule_id", run.ScheduleID, "error", err)
		return
	}
	deleteCtx := context.WithoutCancel(ownerCtx)
	for _, key := range keys {
		if key == "" {
			continue
		}
		if err := w.deps.Storage.Delete(deleteCtx, key); err != nil {
			log.Error("report worker delete pruned export file failed",
				"run_id", run.ID, "schedule_id", run.ScheduleID, "key", key, "error", err)
		}
	}
}

func (w *Worker) failRun(ctx context.Context, run *domain.ReportScheduleRun, message string) {
	log := w.logger()
	log.Warn("report export run failed",
		"run_id", run.ID, "schedule_id", run.ScheduleID, "reason", message)
	// Detach cancellation so a shutdown mid-run still records the terminal state.
	finishCtx := context.WithoutCancel(ctx)
	if err := w.deps.Schedules.CompleteRunFailure(finishCtx, run.ID, message, w.nowUTC()); err != nil {
		log.Error("report worker complete run failure failed",
			"run_id", run.ID, "schedule_id", run.ScheduleID, "reason", message, "error", err)
	}
}
