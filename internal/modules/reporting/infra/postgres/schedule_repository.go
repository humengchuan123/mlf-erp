package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
)

type ScheduleRepository struct {
	db *pgxpool.Pool
}

var _ domain.ScheduleRepository = (*ScheduleRepository)(nil)

func NewScheduleRepository(db *pgxpool.Pool) *ScheduleRepository {
	return &ScheduleRepository{db: db}
}

const scheduleSelectSQL = `
SELECT s.id::text, s.tenant_id::text, s.owner_id::text, s.name, s.report_key,
       s.params::text, s.format, s.frequency, s.hour, s.minute,
       s.day_of_week, s.day_of_month, s.enabled, s.next_run_at, s.last_run_at,
       s.created_at, s.updated_at, COALESCE(u.display_name, '') AS owner_name
FROM erp.report_schedules s
LEFT JOIN erp.users u ON u.tenant_id = s.tenant_id AND u.id = s.owner_id`

func scanSchedule(row rowScanner) (*domain.ReportSchedule, error) {
	var schedule domain.ReportSchedule
	var paramsRaw, frequency string
	if err := row.Scan(
		&schedule.ID,
		&schedule.TenantID,
		&schedule.OwnerID,
		&schedule.Name,
		&schedule.ReportKey,
		&paramsRaw,
		&schedule.Format,
		&frequency,
		&schedule.Hour,
		&schedule.Minute,
		&schedule.DayOfWeek,
		&schedule.DayOfMonth,
		&schedule.Enabled,
		&schedule.NextRunAt,
		&schedule.LastRunAt,
		&schedule.CreatedAt,
		&schedule.UpdatedAt,
		&schedule.OwnerName,
	); err != nil {
		return nil, err
	}
	params, err := decodeParams(paramsRaw)
	if err != nil {
		return nil, err
	}
	schedule.Params = params
	schedule.Frequency = domain.ScheduleFrequency(frequency)
	schedule.NextRunAt = normalizeUTCTimePtr(schedule.NextRunAt)
	schedule.LastRunAt = normalizeUTCTimePtr(schedule.LastRunAt)
	schedule.CreatedAt = normalizeUTCTime(schedule.CreatedAt)
	schedule.UpdatedAt = normalizeUTCTime(schedule.UpdatedAt)
	return &schedule, nil
}

const runSelectSQL = `
SELECT r.id::text, r.tenant_id::text, r.schedule_id::text, r.owner_id::text,
       r.report_key, r.format, r.params::text, r.trigger, r.status,
       r.scheduled_for, r.started_at, r.finished_at, r.row_count, r.size_bytes,
       r.filename, r.content_type, r.error_message, COALESCE(r.storage_key, ''),
       r.created_at
FROM erp.report_schedule_runs r`

func scanRun(row rowScanner) (*domain.ReportScheduleRun, error) {
	var run domain.ReportScheduleRun
	var paramsRaw, trigger, status string
	if err := row.Scan(
		&run.ID,
		&run.TenantID,
		&run.ScheduleID,
		&run.OwnerID,
		&run.ReportKey,
		&run.Format,
		&paramsRaw,
		&trigger,
		&status,
		&run.ScheduledFor,
		&run.StartedAt,
		&run.FinishedAt,
		&run.RowCount,
		&run.SizeBytes,
		&run.Filename,
		&run.ContentType,
		&run.ErrorMessage,
		&run.StorageKey,
		&run.CreatedAt,
	); err != nil {
		return nil, err
	}
	params, err := decodeParams(paramsRaw)
	if err != nil {
		return nil, err
	}
	run.Params = params
	run.Trigger = domain.RunTrigger(trigger)
	run.Status = domain.RunStatus(status)
	run.ScheduledFor = normalizeUTCTimePtr(run.ScheduledFor)
	run.StartedAt = normalizeUTCTimePtr(run.StartedAt)
	run.FinishedAt = normalizeUTCTimePtr(run.FinishedAt)
	run.CreatedAt = normalizeUTCTime(run.CreatedAt)
	return &run, nil
}

func (r *ScheduleRepository) List(ctx context.Context, tenantID, ownerID string, allOwners bool) ([]*domain.ReportSchedule, error) {
	rows, err := r.db.Query(ctx, scheduleSelectSQL+`
WHERE s.tenant_id = $1 AND ($2::boolean OR s.owner_id = $3)
ORDER BY s.created_at DESC, s.id DESC`, tenantID, allOwners, ownerID)
	if err != nil {
		return nil, fmt.Errorf("list report schedules: %w", err)
	}
	defer rows.Close()

	schedules := make([]*domain.ReportSchedule, 0)
	for rows.Next() {
		schedule, err := scanSchedule(rows)
		if err != nil {
			return nil, fmt.Errorf("scan report schedule: %w", err)
		}
		schedules = append(schedules, schedule)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate report schedules: %w", err)
	}
	return schedules, nil
}

func (r *ScheduleRepository) FindByID(ctx context.Context, tenantID, id string) (*domain.ReportSchedule, error) {
	schedule, err := scanSchedule(r.db.QueryRow(ctx, scheduleSelectSQL+" WHERE s.tenant_id = $1 AND s.id = $2", tenantID, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find report schedule: %w", err)
	}
	return schedule, nil
}

func (r *ScheduleRepository) Create(ctx context.Context, schedule *domain.ReportSchedule) (*domain.ReportSchedule, error) {
	paramsRaw, err := encodeParams(schedule.Params)
	if err != nil {
		return nil, err
	}
	_, err = r.db.Exec(ctx, `
INSERT INTO erp.report_schedules (
    id, tenant_id, owner_id, name, report_key, params, format, frequency,
    hour, minute, day_of_week, day_of_month, enabled, next_run_at, last_run_at,
    created_at, updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6::jsonb, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17
)`,
		schedule.ID, schedule.TenantID, schedule.OwnerID, schedule.Name, schedule.ReportKey,
		paramsRaw, schedule.Format, string(schedule.Frequency), schedule.Hour, schedule.Minute,
		schedule.DayOfWeek, schedule.DayOfMonth, schedule.Enabled, schedule.NextRunAt, schedule.LastRunAt,
		schedule.CreatedAt, schedule.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("create report schedule: %w", mapUniqueViolation(err, "duplicate name"))
	}
	return r.FindByID(ctx, schedule.TenantID, schedule.ID)
}

func (r *ScheduleRepository) Update(ctx context.Context, schedule *domain.ReportSchedule) (*domain.ReportSchedule, error) {
	paramsRaw, err := encodeParams(schedule.Params)
	if err != nil {
		return nil, err
	}
	tag, err := r.db.Exec(ctx, `
UPDATE erp.report_schedules
SET name = $3, report_key = $4, params = $5::jsonb, format = $6, frequency = $7,
    hour = $8, minute = $9, day_of_week = $10, day_of_month = $11, enabled = $12,
    next_run_at = $13, updated_at = $14
WHERE tenant_id = $1 AND id = $2`,
		schedule.TenantID, schedule.ID, schedule.Name, schedule.ReportKey, paramsRaw,
		schedule.Format, string(schedule.Frequency), schedule.Hour, schedule.Minute,
		schedule.DayOfWeek, schedule.DayOfMonth, schedule.Enabled, schedule.NextRunAt, schedule.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("update report schedule: %w", mapUniqueViolation(err, "duplicate name"))
	}
	if tag.RowsAffected() == 0 {
		return nil, domain.ErrNotFound
	}
	return r.FindByID(ctx, schedule.TenantID, schedule.ID)
}

// scanStorageKeys collects non-empty storage keys from a single-column key
// query and closes rows.
func scanStorageKeys(rows pgx.Rows) ([]string, error) {
	defer rows.Close()
	keys := make([]string, 0)
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		if key != "" {
			keys = append(keys, key)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return keys, nil
}

func (r *ScheduleRepository) Delete(ctx context.Context, tenantID, id string) ([]string, error) {
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("begin delete report schedule: %w", err)
	}
	defer tx.Rollback(ctx)

	// Lock the schedule row first, then all of its runs, so concurrent
	// enqueue, claim and completion updates serialize with deletion. Locking
	// every run (not only rows that already have a storage_key) makes an
	// in-flight CompleteRunSuccess wait and exposes its new storage key,
	// preventing an orphaned file after the schedule cascade commits.
	var locked int
	err = tx.QueryRow(ctx, `
SELECT 1 FROM erp.report_schedules WHERE tenant_id = $1 AND id = $2 FOR UPDATE`, tenantID, id).Scan(&locked)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock report schedule: %w", err)
	}

	rows, err := tx.Query(ctx, `
SELECT COALESCE(storage_key, '')
FROM erp.report_schedule_runs
WHERE tenant_id = $1 AND schedule_id = $2
FOR UPDATE`, tenantID, id)
	if err != nil {
		return nil, fmt.Errorf("lock report schedule run storage keys: %w", err)
	}
	keys, err := scanStorageKeys(rows)
	if err != nil {
		return nil, fmt.Errorf("scan report schedule run storage keys: %w", err)
	}

	tag, err := tx.Exec(ctx, `DELETE FROM erp.report_schedules WHERE tenant_id = $1 AND id = $2`, tenantID, id)
	if err != nil {
		return nil, fmt.Errorf("delete report schedule: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, domain.ErrNotFound
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit delete report schedule: %w", err)
	}
	return keys, nil
}

func (r *ScheduleRepository) CreateRun(ctx context.Context, run *domain.ReportScheduleRun) (*domain.ReportScheduleRun, error) {
	params := normalizeParams(run.Params)
	paramsRaw, err := encodeParams(params)
	if err != nil {
		return nil, err
	}
	_, err = r.db.Exec(ctx, `
INSERT INTO erp.report_schedule_runs (
    id, tenant_id, schedule_id, owner_id, report_key, format, params, trigger,
    scheduled_for, status, created_at
) VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8, $9, $10, $11)`,
		run.ID, run.TenantID, run.ScheduleID, run.OwnerID, run.ReportKey, run.Format,
		paramsRaw, string(run.Trigger), run.ScheduledFor, string(run.Status), run.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("create report schedule run: %w", mapUniqueViolation(err, "duplicate scheduled run"))
	}
	copyRun := &domain.ReportScheduleRun{
		ID:           run.ID,
		TenantID:     run.TenantID,
		ScheduleID:   run.ScheduleID,
		OwnerID:      run.OwnerID,
		ReportKey:    run.ReportKey,
		Format:       run.Format,
		Params:       params,
		Trigger:      run.Trigger,
		Status:       run.Status,
		ScheduledFor: run.ScheduledFor,
		CreatedAt:    run.CreatedAt,
	}
	return copyRun, nil
}

func (r *ScheduleRepository) ListRuns(ctx context.Context, tenantID, scheduleID string, offset, limit int) ([]*domain.ReportScheduleRun, int, error) {
	// Count and page share one read-only snapshot so totals stay consistent
	// with the returned items while workers update runs.
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, 0, fmt.Errorf("begin list report schedule runs: %w", err)
	}
	defer tx.Rollback(ctx)

	var total int
	if err := tx.QueryRow(ctx, `
SELECT count(*)::int
FROM erp.report_schedule_runs
WHERE tenant_id = $1 AND schedule_id = $2`, tenantID, scheduleID).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count report schedule runs: %w", err)
	}

	rows, err := tx.Query(ctx, runSelectSQL+`
WHERE r.tenant_id = $1 AND r.schedule_id = $2
ORDER BY r.created_at DESC, r.id DESC
LIMIT $3 OFFSET $4`, tenantID, scheduleID, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list report schedule runs: %w", err)
	}

	runs := make([]*domain.ReportScheduleRun, 0)
	for rows.Next() {
		run, err := scanRun(rows)
		if err != nil {
			rows.Close()
			return nil, 0, fmt.Errorf("scan report schedule run: %w", err)
		}
		runs = append(runs, run)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, 0, fmt.Errorf("iterate report schedule runs: %w", err)
	}
	rows.Close()

	if err := tx.Commit(ctx); err != nil {
		return nil, 0, fmt.Errorf("commit list report schedule runs: %w", err)
	}
	return runs, total, nil
}

func (r *ScheduleRepository) FindRunByID(ctx context.Context, tenantID, runID string) (*domain.ReportScheduleRun, error) {
	run, err := scanRun(r.db.QueryRow(ctx, runSelectSQL+" WHERE r.tenant_id = $1 AND r.id = $2", tenantID, runID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find report schedule run: %w", err)
	}
	return run, nil
}

type dueSchedule struct {
	id         string
	tenantID   string
	ownerID    string
	reportKey  string
	format     string
	paramsRaw  string
	frequency  string
	hour       int
	minute     int
	dayOfWeek  *int
	dayOfMonth *int
	nextRunAt  time.Time
}

func (r *ScheduleRepository) EnqueueDueSchedules(ctx context.Context, now time.Time, limit int) (int, error) {
	now = now.UTC()
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return 0, fmt.Errorf("begin enqueue due schedules: %w", err)
	}
	defer tx.Rollback(ctx)

	rows, err := tx.Query(ctx, `
SELECT id::text, tenant_id::text, owner_id::text, report_key, format, params::text,
       frequency, hour, minute, day_of_week, day_of_month, next_run_at
FROM erp.report_schedules
WHERE enabled = true AND next_run_at IS NOT NULL AND next_run_at <= $1
ORDER BY next_run_at ASC, id ASC
LIMIT $2
FOR UPDATE SKIP LOCKED`, now, limit)
	if err != nil {
		return 0, fmt.Errorf("lock due report schedules: %w", err)
	}

	due := make([]dueSchedule, 0)
	for rows.Next() {
		var item dueSchedule
		if err := rows.Scan(
			&item.id,
			&item.tenantID,
			&item.ownerID,
			&item.reportKey,
			&item.format,
			&item.paramsRaw,
			&item.frequency,
			&item.hour,
			&item.minute,
			&item.dayOfWeek,
			&item.dayOfMonth,
			&item.nextRunAt,
		); err != nil {
			rows.Close()
			return 0, fmt.Errorf("scan due report schedule: %w", err)
		}
		due = append(due, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, fmt.Errorf("iterate due report schedules: %w", err)
	}
	rows.Close()

	inserted := 0
	for _, item := range due {
		nextRunAt, err := domain.NextRun(
			domain.ScheduleFrequency(item.frequency),
			item.hour,
			item.minute,
			item.dayOfWeek,
			item.dayOfMonth,
			now,
		)
		if err != nil {
			return 0, fmt.Errorf("compute next run for schedule %s: %w", item.id, err)
		}

		tag, err := tx.Exec(ctx, `
INSERT INTO erp.report_schedule_runs (
    id, tenant_id, schedule_id, owner_id, report_key, format, params, trigger,
    scheduled_for, status, created_at
) VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8, $9, $10, $11)
ON CONFLICT (schedule_id, scheduled_for) WHERE trigger = 'scheduled' DO NOTHING`,
			uuid.NewString(), item.tenantID, item.id, item.ownerID, item.reportKey, item.format,
			item.paramsRaw, string(domain.TriggerScheduled), item.nextRunAt, string(domain.RunPending), now)
		if err != nil {
			return 0, fmt.Errorf("enqueue scheduled run for schedule %s: %w", item.id, err)
		}
		inserted += int(tag.RowsAffected())

		if _, err := tx.Exec(ctx, `
UPDATE erp.report_schedules
SET next_run_at = $3, last_run_at = $4, updated_at = $4
WHERE tenant_id = $1 AND id = $2`, item.tenantID, item.id, nextRunAt, now); err != nil {
			return 0, fmt.Errorf("advance report schedule %s: %w", item.id, err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit enqueue due schedules: %w", err)
	}
	return inserted, nil
}

func (r *ScheduleRepository) ClaimPendingRuns(ctx context.Context, now time.Time, limit int) ([]*domain.ReportScheduleRun, error) {
	now = now.UTC()
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("begin claim pending report runs: %w", err)
	}
	defer tx.Rollback(ctx)

	rows, err := tx.Query(ctx, runSelectSQL+`
WHERE r.status = 'pending'
ORDER BY r.created_at ASC, r.id ASC
LIMIT $1
FOR UPDATE SKIP LOCKED`, limit)
	if err != nil {
		return nil, fmt.Errorf("lock pending report runs: %w", err)
	}

	pending := make([]*domain.ReportScheduleRun, 0)
	for rows.Next() {
		run, err := scanRun(rows)
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan pending report run: %w", err)
		}
		pending = append(pending, run)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("iterate pending report runs: %w", err)
	}
	rows.Close()

	claimed := make([]*domain.ReportScheduleRun, 0, len(pending))
	for _, run := range pending {
		tag, err := tx.Exec(ctx, `
UPDATE erp.report_schedule_runs
SET status = 'running', started_at = $3
WHERE id = $1 AND tenant_id = $2 AND status = 'pending'`, run.ID, run.TenantID, now)
		if err != nil {
			return nil, fmt.Errorf("mark report run %s running: %w", run.ID, err)
		}
		if tag.RowsAffected() == 0 {
			continue
		}
		startedAt := now
		run.Status = domain.RunRunning
		run.StartedAt = &startedAt
		claimed = append(claimed, run)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit claim pending report runs: %w", err)
	}
	return claimed, nil
}

func (r *ScheduleRepository) CompleteRunSuccess(ctx context.Context, runID string, completion domain.RunCompletion) error {
	tag, err := r.db.Exec(ctx, `
UPDATE erp.report_schedule_runs
SET status = 'succeeded', storage_key = $2, filename = $3, content_type = $4,
    size_bytes = $5, row_count = $6, error_message = NULL, finished_at = $7
WHERE id = $1 AND status = 'running'`,
		runID, completion.StorageKey, completion.Filename, completion.ContentType,
		completion.SizeBytes, completion.RowCount, completion.FinishedAt)
	if err != nil {
		return fmt.Errorf("complete report run %s: %w", runID, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: run %s is not running", domain.ErrNotFound, runID)
	}
	return nil
}

func (r *ScheduleRepository) CompleteRunFailure(ctx context.Context, runID, message string, finishedAt time.Time) error {
	tag, err := r.db.Exec(ctx, `
UPDATE erp.report_schedule_runs
SET status = 'failed', error_message = $2, finished_at = $3
WHERE id = $1 AND status = 'running'`, runID, message, finishedAt)
	if err != nil {
		return fmt.Errorf("fail report run %s: %w", runID, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: run %s is not running", domain.ErrNotFound, runID)
	}
	return nil
}

func (r *ScheduleRepository) RecoverStaleRuns(ctx context.Context, cutoff, now time.Time) (int, error) {
	tag, err := r.db.Exec(ctx, `
UPDATE erp.report_schedule_runs
SET status = 'failed', error_message = 'worker interrupted', finished_at = $2
WHERE status = 'running' AND started_at IS NOT NULL AND started_at < $1`, cutoff, now)
	if err != nil {
		return 0, fmt.Errorf("recover stale report runs: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

func (r *ScheduleRepository) PruneRuns(ctx context.Context, tenantID, scheduleID string, retention int) ([]string, error) {
	rows, err := r.db.Query(ctx, `
WITH ranked AS (
    SELECT id, storage_key,
           row_number() OVER (ORDER BY created_at DESC, id DESC) AS rn
    FROM erp.report_schedule_runs
    WHERE tenant_id = $1 AND schedule_id = $2
)
DELETE FROM erp.report_schedule_runs r
USING ranked k
WHERE r.id = k.id AND k.rn > $3 AND r.status IN ('succeeded', 'failed')
RETURNING COALESCE(r.storage_key, '')`, tenantID, scheduleID, retention)
	if err != nil {
		return nil, fmt.Errorf("prune report schedule runs: %w", err)
	}
	keys, err := scanStorageKeys(rows)
	if err != nil {
		return nil, fmt.Errorf("scan pruned report run storage keys: %w", err)
	}
	return keys, nil
}
