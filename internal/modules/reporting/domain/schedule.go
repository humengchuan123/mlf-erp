package domain

import (
	"context"
	"fmt"
	"time"
)

type ScheduleFrequency string

const (
	FrequencyDaily   ScheduleFrequency = "daily"
	FrequencyWeekly  ScheduleFrequency = "weekly"
	FrequencyMonthly ScheduleFrequency = "monthly"
)

type RunTrigger string

const (
	TriggerScheduled RunTrigger = "scheduled"
	TriggerManual    RunTrigger = "manual"
)

type RunStatus string

const (
	RunPending   RunStatus = "pending"
	RunRunning   RunStatus = "running"
	RunSucceeded RunStatus = "succeeded"
	RunFailed    RunStatus = "failed"
)

// ReportSchedule is a fixed-frequency export schedule evaluated in UTC.
type ReportSchedule struct {
	ID         string            `json:"id"`
	TenantID   string            `json:"-"`
	OwnerID    string            `json:"owner_id"`
	OwnerName  string            `json:"owner_name"`
	Name       string            `json:"name"`
	ReportKey  string            `json:"report_key"`
	Params     map[string]string `json:"params"`
	Format     string            `json:"format"`
	Frequency  ScheduleFrequency `json:"frequency"`
	Hour       int               `json:"hour"`
	Minute     int               `json:"minute"`
	DayOfWeek  *int              `json:"day_of_week"`
	DayOfMonth *int              `json:"day_of_month"`
	Enabled    bool              `json:"enabled"`
	NextRunAt  *time.Time        `json:"next_run_at"`
	LastRunAt  *time.Time        `json:"last_run_at"`
	CreatedAt  time.Time         `json:"created_at"`
	UpdatedAt  time.Time         `json:"updated_at"`
}

// ReportScheduleRun is one scheduled or manually triggered export run.
// StorageKey is an internal object key and is never serialized.
type ReportScheduleRun struct {
	ID           string            `json:"id"`
	TenantID     string            `json:"-"`
	ScheduleID   string            `json:"schedule_id"`
	OwnerID      string            `json:"owner_id"`
	ReportKey    string            `json:"report_key"`
	Format       string            `json:"format"`
	Params       map[string]string `json:"params"`
	Trigger      RunTrigger        `json:"trigger"`
	Status       RunStatus         `json:"status"`
	ScheduledFor *time.Time        `json:"scheduled_for"`
	StartedAt    *time.Time        `json:"started_at"`
	FinishedAt   *time.Time        `json:"finished_at"`
	RowCount     *int              `json:"row_count"`
	SizeBytes    *int64            `json:"size_bytes"`
	Filename     *string           `json:"filename"`
	ContentType  *string           `json:"content_type"`
	ErrorMessage *string           `json:"error_message"`
	StorageKey   string            `json:"-"`
	CreatedAt    time.Time         `json:"created_at"`
}

// RunCompletion carries the stored file metadata recorded when a run succeeds.
type RunCompletion struct {
	StorageKey  string
	Filename    string
	ContentType string
	SizeBytes   int64
	RowCount    int
	FinishedAt  time.Time
}

// NextRun returns the next UTC occurrence strictly after now for the given
// schedule. Returned times always have zero seconds and nanoseconds. Weekdays
// use ISO numbering (1=Monday..7=Sunday); dayOfMonth is limited to 1..28.
func NextRun(frequency ScheduleFrequency, hour, minute int, dayOfWeek, dayOfMonth *int, now time.Time) (time.Time, error) {
	if hour < 0 || hour > 23 {
		return time.Time{}, fmt.Errorf("%w: hour", ErrInvalidInput)
	}
	if minute < 0 || minute > 59 {
		return time.Time{}, fmt.Errorf("%w: minute", ErrInvalidInput)
	}
	switch frequency {
	case FrequencyDaily:
		if dayOfWeek != nil || dayOfMonth != nil {
			return time.Time{}, fmt.Errorf("%w: day fields not allowed for daily frequency", ErrInvalidInput)
		}
	case FrequencyWeekly:
		if dayOfWeek == nil || *dayOfWeek < 1 || *dayOfWeek > 7 {
			return time.Time{}, fmt.Errorf("%w: day_of_week", ErrInvalidInput)
		}
		if dayOfMonth != nil {
			return time.Time{}, fmt.Errorf("%w: day_of_month not allowed for weekly frequency", ErrInvalidInput)
		}
	case FrequencyMonthly:
		if dayOfMonth == nil || *dayOfMonth < 1 || *dayOfMonth > 28 {
			return time.Time{}, fmt.Errorf("%w: day_of_month", ErrInvalidInput)
		}
		if dayOfWeek != nil {
			return time.Time{}, fmt.Errorf("%w: day_of_week not allowed for monthly frequency", ErrInvalidInput)
		}
	default:
		return time.Time{}, fmt.Errorf("%w: frequency", ErrInvalidInput)
	}

	now = now.UTC()
	switch frequency {
	case FrequencyDaily:
		candidate := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, time.UTC)
		if !candidate.After(now) {
			candidate = time.Date(now.Year(), now.Month(), now.Day()+1, hour, minute, 0, 0, time.UTC)
		}
		return candidate, nil
	case FrequencyWeekly:
		daysAhead := *dayOfWeek - isoWeekday(now)
		if daysAhead < 0 {
			daysAhead += 7
		}
		candidate := time.Date(now.Year(), now.Month(), now.Day()+daysAhead, hour, minute, 0, 0, time.UTC)
		if !candidate.After(now) {
			candidate = candidate.AddDate(0, 0, 7)
		}
		return candidate, nil
	case FrequencyMonthly:
		candidate := time.Date(now.Year(), now.Month(), *dayOfMonth, hour, minute, 0, 0, time.UTC)
		if !candidate.After(now) {
			candidate = time.Date(now.Year(), now.Month()+1, *dayOfMonth, hour, minute, 0, 0, time.UTC)
		}
		return candidate, nil
	}
	return time.Time{}, fmt.Errorf("%w: frequency", ErrInvalidInput)
}

// isoWeekday returns the ISO weekday for t: 1=Monday..7=Sunday.
func isoWeekday(t time.Time) int {
	weekday := int(t.Weekday())
	if weekday == 0 {
		return 7
	}
	return weekday
}

type ScheduleRepository interface {
	List(ctx context.Context, tenantID, ownerID string, allOwners bool) ([]*ReportSchedule, error)
	FindByID(ctx context.Context, tenantID, id string) (*ReportSchedule, error)
	Create(ctx context.Context, schedule *ReportSchedule) (*ReportSchedule, error)
	Update(ctx context.Context, schedule *ReportSchedule) (*ReportSchedule, error)
	Delete(ctx context.Context, tenantID, id string) ([]string, error) // returns storage keys of deleted runs
	CreateRun(ctx context.Context, run *ReportScheduleRun) (*ReportScheduleRun, error)
	ListRuns(ctx context.Context, tenantID, scheduleID string, offset, limit int) ([]*ReportScheduleRun, int, error)
	FindRunByID(ctx context.Context, tenantID, runID string) (*ReportScheduleRun, error)
	EnqueueDueSchedules(ctx context.Context, now time.Time, limit int) (int, error)
	ClaimPendingRuns(ctx context.Context, now time.Time, limit int) ([]*ReportScheduleRun, error)
	CompleteRunSuccess(ctx context.Context, runID string, completion RunCompletion) error
	CompleteRunFailure(ctx context.Context, runID, message string, finishedAt time.Time) error
	RecoverStaleRuns(ctx context.Context, cutoff, now time.Time) (int, error)
	PruneRuns(ctx context.Context, tenantID, scheduleID string, retention int) ([]string, error)
}
