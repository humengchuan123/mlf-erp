package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/storage"
)

type ScheduleInput struct {
	Name       string
	ReportKey  string
	Params     map[string]string
	Format     string
	Frequency  string
	Hour       *int
	Minute     *int
	DayOfWeek  *int
	DayOfMonth *int
	Enabled    *bool
}

type ScheduleService struct {
	repo  domain.ScheduleRepository
	store storage.Store
	now   func() time.Time
	log   *slog.Logger
}

func NewScheduleService(repo domain.ScheduleRepository, store storage.Store, log *slog.Logger) *ScheduleService {
	if log == nil {
		log = slog.Default()
	}
	return &ScheduleService{repo: repo, store: store, now: time.Now, log: log}
}

func (s *ScheduleService) currentTime() time.Time {
	if s.now == nil {
		return time.Now()
	}
	return s.now()
}

func (s *ScheduleService) logger() *slog.Logger {
	if s.log != nil {
		return s.log
	}
	return slog.Default()
}

// normalizeScheduleInput validates input against def and builds the schedule
// fields, preserving identity/audit fields from existing on update (existing
// is nil on create). The existing value is never mutated.
func normalizeScheduleInput(def domain.ReportDefinition, input ScheduleInput, now time.Time, existing *domain.ReportSchedule) (*domain.ReportSchedule, error) {
	now = now.UTC()

	name, err := validateOpsName(input.Name)
	if err != nil {
		return nil, err
	}
	reportKey := def.Key
	if reportKey == "" {
		reportKey = strings.TrimSpace(input.ReportKey)
	}
	params, err := validateStoredParams(def, input.Params, now)
	if err != nil {
		return nil, err
	}

	format := strings.ToLower(strings.TrimSpace(input.Format))
	if format != "csv" && format != "xlsx" {
		return nil, invalidInput("format")
	}

	frequency := domain.ScheduleFrequency(input.Frequency)
	switch frequency {
	case domain.FrequencyDaily, domain.FrequencyWeekly, domain.FrequencyMonthly:
	default:
		return nil, invalidInput("frequency")
	}

	if input.Hour == nil || *input.Hour < 0 || *input.Hour > 23 {
		return nil, invalidInput("hour")
	}
	if input.Minute == nil || *input.Minute < 0 || *input.Minute > 59 {
		return nil, invalidInput("minute")
	}

	var dayOfWeek, dayOfMonth *int
	switch frequency {
	case domain.FrequencyDaily:
		if input.DayOfWeek != nil {
			return nil, invalidInput("day_of_week")
		}
		if input.DayOfMonth != nil {
			return nil, invalidInput("day_of_month")
		}
	case domain.FrequencyWeekly:
		if input.DayOfWeek == nil || *input.DayOfWeek < 1 || *input.DayOfWeek > 7 {
			return nil, invalidInput("day_of_week")
		}
		if input.DayOfMonth != nil {
			return nil, invalidInput("day_of_month")
		}
		value := *input.DayOfWeek
		dayOfWeek = &value
	case domain.FrequencyMonthly:
		if input.DayOfMonth == nil || *input.DayOfMonth < 1 || *input.DayOfMonth > 28 {
			return nil, invalidInput("day_of_month")
		}
		if input.DayOfWeek != nil {
			return nil, invalidInput("day_of_week")
		}
		value := *input.DayOfMonth
		dayOfMonth = &value
	}

	enabled := true
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	hour, minute := *input.Hour, *input.Minute

	var nextRunAt *time.Time
	if enabled {
		next, err := domain.NextRun(frequency, hour, minute, dayOfWeek, dayOfMonth, now)
		if err != nil {
			if errors.Is(err, domain.ErrInvalidInput) {
				return nil, err
			}
			return nil, fmt.Errorf("%w: %v", domain.ErrInvalidInput, err)
		}
		nextUTC := next.UTC()
		nextRunAt = &nextUTC
	}

	schedule := &domain.ReportSchedule{}
	if existing != nil {
		*schedule = *existing
	}
	schedule.Name = name
	schedule.ReportKey = reportKey
	schedule.Params = params
	schedule.Format = format
	schedule.Frequency = frequency
	schedule.Hour = hour
	schedule.Minute = minute
	schedule.DayOfWeek = dayOfWeek
	schedule.DayOfMonth = dayOfMonth
	schedule.Enabled = enabled
	schedule.NextRunAt = nextRunAt
	if existing == nil {
		schedule.CreatedAt = now
		schedule.UpdatedAt = now
		schedule.LastRunAt = nil
	} else {
		schedule.UpdatedAt = now
	}
	return schedule, nil
}

func (s *ScheduleService) ownedSchedule(ctx context.Context, id string) (auth.Actor, *domain.ReportSchedule, error) {
	actor, err := actorOrInvalid(ctx)
	if err != nil {
		return auth.Actor{}, nil, err
	}
	schedule, err := s.repo.FindByID(ctx, actor.TenantID, id)
	if err != nil {
		return auth.Actor{}, nil, err
	}
	if schedule == nil {
		return auth.Actor{}, nil, domain.ErrNotFound
	}
	if !actor.IsSuperAdmin && schedule.OwnerID != actor.UserID {
		return auth.Actor{}, nil, domain.ErrNotFound
	}
	return actor, schedule, nil
}

func (s *ScheduleService) List(ctx context.Context) ([]*domain.ReportSchedule, error) {
	actor, err := actorOrInvalid(ctx)
	if err != nil {
		return nil, err
	}
	schedules, err := s.repo.List(ctx, actor.TenantID, actor.UserID, actor.IsSuperAdmin)
	if err != nil {
		return nil, err
	}
	if schedules == nil {
		schedules = make([]*domain.ReportSchedule, 0)
	}
	for _, schedule := range schedules {
		if schedule == nil {
			continue
		}
		if schedule.Params == nil {
			schedule.Params = map[string]string{}
		}
	}
	return schedules, nil
}

func (s *ScheduleService) Get(ctx context.Context, id string) (*domain.ReportSchedule, error) {
	_, schedule, err := s.ownedSchedule(ctx, id)
	if err != nil {
		return nil, err
	}
	if schedule.Params == nil {
		schedule.Params = map[string]string{}
	}
	return schedule, nil
}

func (s *ScheduleService) Create(ctx context.Context, input ScheduleInput) (*domain.ReportSchedule, error) {
	actor, err := actorOrInvalid(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := validateOpsName(input.Name); err != nil {
		return nil, err
	}
	def, _, err := lookupReportDefinition(input.ReportKey)
	if err != nil {
		return nil, err
	}
	now := s.currentTime().UTC()
	schedule, err := normalizeScheduleInput(def, input, now, nil)
	if err != nil {
		return nil, err
	}
	schedule.ID = uuid.NewString()
	schedule.TenantID = actor.TenantID
	schedule.OwnerID = actor.UserID
	schedule.CreatedAt = now
	schedule.UpdatedAt = now
	schedule.LastRunAt = nil
	if schedule.Params == nil {
		schedule.Params = map[string]string{}
	}
	created, err := s.repo.Create(ctx, schedule)
	if err != nil {
		return nil, err
	}
	if created == nil {
		created = schedule
	}
	if created.Params == nil {
		created.Params = schedule.Params
	}
	return created, nil
}

func (s *ScheduleService) Update(ctx context.Context, id string, input ScheduleInput) (*domain.ReportSchedule, error) {
	actor, existing, err := s.ownedSchedule(ctx, id)
	if err != nil {
		return nil, err
	}
	if _, err := validateOpsName(input.Name); err != nil {
		return nil, err
	}
	def, _, err := lookupReportDefinition(input.ReportKey)
	if err != nil {
		return nil, err
	}
	now := s.currentTime().UTC()
	schedule, err := normalizeScheduleInput(def, input, now, existing)
	if err != nil {
		return nil, err
	}
	schedule.ID = existing.ID
	if schedule.ID == "" {
		schedule.ID = id
	}
	schedule.TenantID = existing.TenantID
	if schedule.TenantID == "" {
		schedule.TenantID = actor.TenantID
	}
	schedule.OwnerID = existing.OwnerID
	schedule.CreatedAt = existing.CreatedAt
	schedule.LastRunAt = existing.LastRunAt
	schedule.UpdatedAt = now
	if schedule.Params == nil {
		schedule.Params = map[string]string{}
	}
	updated, err := s.repo.Update(ctx, schedule)
	if err != nil {
		return nil, err
	}
	if updated == nil {
		updated = schedule
	}
	if updated.Params == nil {
		updated.Params = schedule.Params
	}
	return updated, nil
}

func (s *ScheduleService) Delete(ctx context.Context, id string) error {
	actor, schedule, err := s.ownedSchedule(ctx, id)
	if err != nil {
		return err
	}
	deleteID := schedule.ID
	if deleteID == "" {
		deleteID = id
	}
	keys, err := s.repo.Delete(ctx, actor.TenantID, deleteID)
	if err != nil {
		return err
	}
	if s.store == nil {
		return nil
	}
	deleteCtx := context.WithoutCancel(ctx)
	log := s.logger()
	for _, key := range keys {
		if strings.TrimSpace(key) == "" {
			continue
		}
		if err := s.store.Delete(deleteCtx, key); err != nil {
			log.Warn("failed to delete report export file", "key", key, "error", err)
		}
	}
	return nil
}

func (s *ScheduleService) RunNow(ctx context.Context, id string) (*domain.ReportScheduleRun, error) {
	actor, schedule, err := s.ownedSchedule(ctx, id)
	if err != nil {
		return nil, err
	}
	now := s.currentTime().UTC()
	params := make(map[string]string, len(schedule.Params))
	for key, value := range schedule.Params {
		params[key] = value
	}
	scheduleID := schedule.ID
	if scheduleID == "" {
		scheduleID = id
	}
	run := &domain.ReportScheduleRun{
		ID:         uuid.NewString(),
		TenantID:   actor.TenantID,
		ScheduleID: scheduleID,
		OwnerID:    schedule.OwnerID,
		ReportKey:  schedule.ReportKey,
		Format:     schedule.Format,
		Params:     params,
		Trigger:    domain.TriggerManual,
		Status:     domain.RunPending,
		CreatedAt:  now,
	}
	created, err := s.repo.CreateRun(ctx, run)
	if err != nil {
		return nil, err
	}
	if created == nil {
		created = run
	}
	if created.Params == nil {
		created.Params = params
	}
	return created, nil
}

func (s *ScheduleService) Runs(ctx context.Context, scheduleID string, page, pageSize int) ([]*domain.ReportScheduleRun, int, error) {
	actor, schedule, err := s.ownedSchedule(ctx, scheduleID)
	if err != nil {
		return nil, 0, err
	}
	if page < 1 {
		return nil, 0, invalidInput("page")
	}
	if pageSize < 1 || pageSize > maxPageSize {
		return nil, 0, invalidInput("page_size")
	}
	if page > 1 && page-1 > math.MaxInt/pageSize {
		return nil, 0, invalidInput("page")
	}
	id := schedule.ID
	if id == "" {
		id = scheduleID
	}
	offset := (page - 1) * pageSize
	runs, total, err := s.repo.ListRuns(ctx, actor.TenantID, id, offset, pageSize)
	if err != nil {
		return nil, 0, err
	}
	if runs == nil {
		runs = make([]*domain.ReportScheduleRun, 0)
	}
	for _, run := range runs {
		if run == nil {
			continue
		}
		if run.Params == nil {
			run.Params = map[string]string{}
		}
	}
	return runs, total, nil
}

func (s *ScheduleService) RunForDownload(ctx context.Context, runID string) (*domain.ReportScheduleRun, error) {
	actor, err := actorOrInvalid(ctx)
	if err != nil {
		return nil, err
	}
	run, err := s.repo.FindRunByID(ctx, actor.TenantID, runID)
	if err != nil {
		return nil, err
	}
	if run == nil {
		return nil, domain.ErrNotFound
	}
	if !actor.IsSuperAdmin && run.OwnerID != actor.UserID {
		return nil, domain.ErrNotFound
	}
	if run.Status != domain.RunSucceeded || strings.TrimSpace(run.StorageKey) == "" {
		return nil, domain.ErrNotFound
	}
	if run.Params == nil {
		run.Params = map[string]string{}
	}
	return run, nil
}
