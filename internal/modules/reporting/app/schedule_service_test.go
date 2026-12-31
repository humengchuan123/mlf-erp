package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/storage"
)

type fakeScheduleRepo struct {
	schedules []*domain.ReportSchedule
	runs      []*domain.ReportScheduleRun

	listCalls     int
	listTenant    string
	listOwner     string
	listAllOwners bool
	listResult    []*domain.ReportSchedule
	listErr       error

	findCalls  int
	findTenant string
	findID     string
	findResult *domain.ReportSchedule
	findErr    error

	createCalls  int
	createdInput *domain.ReportSchedule
	createResult *domain.ReportSchedule
	createErr    error

	updateCalls  int
	updatedInput *domain.ReportSchedule
	updateResult *domain.ReportSchedule
	updateErr    error

	deleteCalls  int
	deleteTenant string
	deleteID     string
	deleteKeys   []string
	deleteErr    error

	createRunCalls  int
	createdRunInput *domain.ReportScheduleRun
	createRunResult *domain.ReportScheduleRun
	createRunErr    error

	listRunsCalls    int
	listRunsTenant   string
	listRunsSchedule string
	listRunsOffset   int
	listRunsLimit    int
	listRunsResult   []*domain.ReportScheduleRun
	listRunsTotal    int
	listRunsErr      error

	findRunCalls  int
	findRunTenant string
	findRunID     string
	findRunResult *domain.ReportScheduleRun
	findRunErr    error

	enqueueCalls         int
	claimCalls           int
	completeSuccessCalls int
	completeFailureCalls int
	recoverCalls         int
	pruneCalls           int
}

func (f *fakeScheduleRepo) List(_ context.Context, tenantID, ownerID string, allOwners bool) ([]*domain.ReportSchedule, error) {
	f.listCalls++
	f.listTenant, f.listOwner, f.listAllOwners = tenantID, ownerID, allOwners
	if f.listErr != nil {
		return nil, f.listErr
	}
	if f.listResult != nil {
		return f.listResult, nil
	}
	return f.schedules, nil
}

func (f *fakeScheduleRepo) FindByID(_ context.Context, tenantID, id string) (*domain.ReportSchedule, error) {
	f.findCalls++
	f.findTenant, f.findID = tenantID, id
	if f.findErr != nil {
		return nil, f.findErr
	}
	if f.findResult != nil {
		return f.findResult, nil
	}
	for _, schedule := range f.schedules {
		if schedule != nil && schedule.ID == id && schedule.TenantID == tenantID {
			return schedule, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (f *fakeScheduleRepo) Create(_ context.Context, schedule *domain.ReportSchedule) (*domain.ReportSchedule, error) {
	f.createCalls++
	f.createdInput = schedule
	if f.createErr != nil {
		return nil, f.createErr
	}
	if f.createResult != nil {
		return f.createResult, nil
	}
	return schedule, nil
}

func (f *fakeScheduleRepo) Update(_ context.Context, schedule *domain.ReportSchedule) (*domain.ReportSchedule, error) {
	f.updateCalls++
	f.updatedInput = schedule
	if f.updateErr != nil {
		return nil, f.updateErr
	}
	if f.updateResult != nil {
		return f.updateResult, nil
	}
	return schedule, nil
}

func (f *fakeScheduleRepo) Delete(_ context.Context, tenantID, id string) ([]string, error) {
	f.deleteCalls++
	f.deleteTenant, f.deleteID = tenantID, id
	if f.deleteErr != nil {
		return nil, f.deleteErr
	}
	return f.deleteKeys, nil
}

func (f *fakeScheduleRepo) CreateRun(_ context.Context, run *domain.ReportScheduleRun) (*domain.ReportScheduleRun, error) {
	f.createRunCalls++
	f.createdRunInput = run
	if f.createRunErr != nil {
		return nil, f.createRunErr
	}
	if f.createRunResult != nil {
		return f.createRunResult, nil
	}
	return run, nil
}

func (f *fakeScheduleRepo) ListRuns(_ context.Context, tenantID, scheduleID string, offset, limit int) ([]*domain.ReportScheduleRun, int, error) {
	f.listRunsCalls++
	f.listRunsTenant, f.listRunsSchedule = tenantID, scheduleID
	f.listRunsOffset, f.listRunsLimit = offset, limit
	if f.listRunsErr != nil {
		return nil, 0, f.listRunsErr
	}
	return f.listRunsResult, f.listRunsTotal, nil
}

func (f *fakeScheduleRepo) FindRunByID(_ context.Context, tenantID, runID string) (*domain.ReportScheduleRun, error) {
	f.findRunCalls++
	f.findRunTenant, f.findRunID = tenantID, runID
	if f.findRunErr != nil {
		return nil, f.findRunErr
	}
	if f.findRunResult != nil {
		return f.findRunResult, nil
	}
	for _, run := range f.runs {
		if run != nil && run.ID == runID && run.TenantID == tenantID {
			return run, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (f *fakeScheduleRepo) EnqueueDueSchedules(context.Context, time.Time, int) (int, error) {
	f.enqueueCalls++
	return 0, nil
}

func (f *fakeScheduleRepo) ClaimPendingRuns(context.Context, time.Time, int) ([]*domain.ReportScheduleRun, error) {
	f.claimCalls++
	return nil, nil
}

func (f *fakeScheduleRepo) CompleteRunSuccess(context.Context, string, domain.RunCompletion) error {
	f.completeSuccessCalls++
	return nil
}

func (f *fakeScheduleRepo) CompleteRunFailure(context.Context, string, string, time.Time) error {
	f.completeFailureCalls++
	return nil
}

func (f *fakeScheduleRepo) RecoverStaleRuns(context.Context, time.Time, time.Time) (int, error) {
	f.recoverCalls++
	return 0, nil
}

func (f *fakeScheduleRepo) PruneRuns(context.Context, string, string, int) ([]string, error) {
	f.pruneCalls++
	return nil, nil
}

type fakeScheduleStore struct {
	deleteCalls      int
	deleted          []string
	deleteErrs       map[string]error
	defaultErr       error
	lastDeleteCtxErr error
}

func (f *fakeScheduleStore) Put(context.Context, string, io.Reader, int64, string) error {
	return nil
}

func (f *fakeScheduleStore) Get(context.Context, string) (io.ReadCloser, error) {
	return nil, storage.ErrNotFound
}

func (f *fakeScheduleStore) Delete(ctx context.Context, key string) error {
	f.deleteCalls++
	f.lastDeleteCtxErr = ctx.Err()
	f.deleted = append(f.deleted, key)
	if f.deleteErrs != nil {
		if err, ok := f.deleteErrs[key]; ok && err != nil {
			return err
		}
	}
	return f.defaultErr
}

func opsIntPtr(v int) *int    { return &v }
func opsBoolPtr(v bool) *bool { return &v }

func opsValidScheduleInput() ScheduleInput {
	return ScheduleInput{
		Name:      "Daily Sales",
		ReportKey: "sales-summary",
		Params:    map[string]string{"customer_id": "11111111-2222-3333-4444-555555555555"},
		Format:    "csv",
		Frequency: "daily",
		Hour:      opsIntPtr(9),
		Minute:    opsIntPtr(30),
	}
}

func opsScheduleFixture() *domain.ReportSchedule {
	created := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	last := time.Date(2026, 12, 30, 9, 30, 0, 0, time.UTC)
	next := time.Date(2027, 1, 1, 9, 30, 0, 0, time.UTC)
	return &domain.ReportSchedule{
		ID:        "s1",
		TenantID:  "t1",
		OwnerID:   "u1",
		OwnerName: "Owner",
		Name:      "Daily Sales",
		ReportKey: "sales-summary",
		Params: map[string]string{
			"customer_id": "11111111-2222-3333-4444-555555555555",
			"start_date":  "2026-12-01",
		},
		Format:    "csv",
		Frequency: domain.FrequencyDaily,
		Hour:      9,
		Minute:    30,
		Enabled:   true,
		NextRunAt: &next,
		LastRunAt: &last,
		CreatedAt: created,
		UpdatedAt: created,
	}
}

func TestScheduleServiceCreate(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	upper := "AAAAAAAA-BBBB-CCCC-DDDD-EEEEEEEEEEEE"
	lower := strings.ToLower(upper)
	actor := auth.Actor{UserID: "u1", TenantID: "t1"}
	ctx := opsActorCtx(actor)

	newService := func(repo *fakeScheduleRepo) *ScheduleService {
		service := NewScheduleService(repo, &fakeScheduleStore{}, nil)
		service.now = func() time.Time { return now }
		return service
	}

	t.Run("creates normalized daily schedule", func(t *testing.T) {
		repo := &fakeScheduleRepo{}
		service := newService(repo)
		created, err := service.Create(ctx, ScheduleInput{
			Name:      "  Daily Sales  ",
			ReportKey: " sales-summary ",
			Params: map[string]string{
				"customer_id": " " + upper + " ",
				"start_date":  " 2026-12-01 ",
				"end_date":    " 2026-12-31 ",
			},
			Format:    " CSV ",
			Frequency: "daily",
			Hour:      opsIntPtr(9),
			Minute:    opsIntPtr(30),
		})
		if err != nil {
			t.Fatalf("Create error = %v", err)
		}
		if repo.createCalls != 1 || repo.createdInput == nil {
			t.Fatalf("repo.Create calls=%d input=%v", repo.createCalls, repo.createdInput)
		}
		stored := repo.createdInput
		if _, err := uuid.Parse(stored.ID); err != nil {
			t.Fatalf("schedule ID %q is not a UUID: %v", stored.ID, err)
		}
		if stored.TenantID != "t1" || stored.OwnerID != "u1" {
			t.Fatalf("stored tenant/owner = %q/%q, want t1/u1", stored.TenantID, stored.OwnerID)
		}
		if stored.Name != "Daily Sales" || stored.ReportKey != "sales-summary" {
			t.Fatalf("stored name/report_key = %q/%q", stored.Name, stored.ReportKey)
		}
		wantParams := map[string]string{"customer_id": lower, "start_date": "2026-12-01", "end_date": "2026-12-31"}
		if !reflect.DeepEqual(stored.Params, wantParams) {
			t.Fatalf("stored params = %v, want %v", stored.Params, wantParams)
		}
		if stored.Format != "csv" || stored.Frequency != domain.FrequencyDaily || stored.Hour != 9 || stored.Minute != 30 {
			t.Fatalf("stored format/frequency/time = %q/%q/%d:%d", stored.Format, stored.Frequency, stored.Hour, stored.Minute)
		}
		if stored.DayOfWeek != nil || stored.DayOfMonth != nil {
			t.Fatalf("stored day fields = %v/%v, want nil", stored.DayOfWeek, stored.DayOfMonth)
		}
		if !stored.Enabled {
			t.Fatal("stored enabled = false, want true default")
		}
		wantNext := time.Date(2027, 1, 1, 9, 30, 0, 0, time.UTC)
		if stored.NextRunAt == nil || !stored.NextRunAt.Equal(wantNext) || stored.NextRunAt.Location() != time.UTC {
			t.Fatalf("stored next_run_at = %v, want %v UTC", stored.NextRunAt, wantNext)
		}
		if stored.LastRunAt != nil {
			t.Fatalf("stored last_run_at = %v, want nil", stored.LastRunAt)
		}
		if !stored.CreatedAt.Equal(now) || !stored.UpdatedAt.Equal(now) ||
			stored.CreatedAt.Location() != time.UTC || stored.UpdatedAt.Location() != time.UTC {
			t.Fatalf("stored timestamps = %v/%v, want %v UTC", stored.CreatedAt, stored.UpdatedAt, now)
		}
		if created == nil || created.ID != stored.ID || created.Params == nil {
			t.Fatalf("created = %+v", created)
		}
	})

	t.Run("nil params becomes non-nil empty object", func(t *testing.T) {
		repo := &fakeScheduleRepo{}
		service := newService(repo)
		input := opsValidScheduleInput()
		input.ReportKey = "inventory-balance"
		input.Params = nil
		created, err := service.Create(ctx, input)
		if err != nil {
			t.Fatalf("Create error = %v", err)
		}
		if repo.createdInput.Params == nil || len(repo.createdInput.Params) != 0 {
			t.Fatalf("stored params = %#v, want non-nil empty map", repo.createdInput.Params)
		}
		encoded, err := json.Marshal(created)
		if err != nil {
			t.Fatalf("marshal created schedule: %v", err)
		}
		if !strings.Contains(string(encoded), `"params":{}`) {
			t.Fatalf("created schedule JSON = %s, want empty params object", encoded)
		}
	})

	t.Run("format is trimmed and lowercased", func(t *testing.T) {
		repo := &fakeScheduleRepo{}
		service := newService(repo)
		input := opsValidScheduleInput()
		input.Format = "  XLSX  "
		if _, err := service.Create(ctx, input); err != nil {
			t.Fatalf("Create error = %v", err)
		}
		if repo.createdInput.Format != "xlsx" {
			t.Fatalf("stored format = %q, want xlsx", repo.createdInput.Format)
		}
	})

	t.Run("weekly next run same day future and next week past", func(t *testing.T) {
		repo := &fakeScheduleRepo{}
		service := newService(repo)
		input := opsValidScheduleInput()
		input.Name = "Weekly"
		input.ReportKey = "inventory-balance"
		input.Params = nil
		input.Format = "xlsx"
		input.Frequency = "weekly"
		input.Hour = opsIntPtr(10)
		input.Minute = opsIntPtr(1)
		input.DayOfWeek = opsIntPtr(4)
		created, err := service.Create(ctx, input)
		if err != nil {
			t.Fatalf("Create weekly error = %v", err)
		}
		wantNext := time.Date(2026, 12, 31, 10, 1, 0, 0, time.UTC)
		if created.NextRunAt == nil || !created.NextRunAt.Equal(wantNext) {
			t.Fatalf("weekly next_run_at = %v, want %v", created.NextRunAt, wantNext)
		}
		if created.DayOfWeek == nil || *created.DayOfWeek != 4 || created.DayOfMonth != nil {
			t.Fatalf("weekly day fields = %v/%v", created.DayOfWeek, created.DayOfMonth)
		}

		repo2 := &fakeScheduleRepo{}
		service2 := newService(repo2)
		input2 := opsValidScheduleInput()
		input2.Name = "Weekly Past"
		input2.ReportKey = "inventory-balance"
		input2.Params = nil
		input2.Frequency = "weekly"
		input2.Hour = opsIntPtr(9)
		input2.Minute = opsIntPtr(59)
		input2.DayOfWeek = opsIntPtr(4)
		created2, err := service2.Create(ctx, input2)
		if err != nil {
			t.Fatalf("Create weekly past error = %v", err)
		}
		wantNext2 := time.Date(2027, 1, 7, 9, 59, 0, 0, time.UTC)
		if created2.NextRunAt == nil || !created2.NextRunAt.Equal(wantNext2) {
			t.Fatalf("weekly past next_run_at = %v, want %v", created2.NextRunAt, wantNext2)
		}
	})

	t.Run("monthly next run rolls to next month", func(t *testing.T) {
		repo := &fakeScheduleRepo{}
		service := newService(repo)
		input := opsValidScheduleInput()
		input.Name = "Monthly"
		input.ReportKey = "inventory-balance"
		input.Params = nil
		input.Frequency = "monthly"
		input.Hour = opsIntPtr(10)
		input.Minute = opsIntPtr(0)
		input.DayOfMonth = opsIntPtr(28)
		created, err := service.Create(ctx, input)
		if err != nil {
			t.Fatalf("Create monthly error = %v", err)
		}
		wantNext := time.Date(2027, 1, 28, 10, 0, 0, 0, time.UTC)
		if created.NextRunAt == nil || !created.NextRunAt.Equal(wantNext) {
			t.Fatalf("monthly next_run_at = %v, want %v", created.NextRunAt, wantNext)
		}
		if created.DayOfMonth == nil || *created.DayOfMonth != 28 || created.DayOfWeek != nil {
			t.Fatalf("monthly day fields = %v/%v", created.DayOfWeek, created.DayOfMonth)
		}
	})

	t.Run("disabled schedule has nil next run", func(t *testing.T) {
		repo := &fakeScheduleRepo{}
		service := newService(repo)
		input := opsValidScheduleInput()
		input.Enabled = opsBoolPtr(false)
		created, err := service.Create(ctx, input)
		if err != nil {
			t.Fatalf("Create disabled error = %v", err)
		}
		if created.Enabled || created.NextRunAt != nil {
			t.Fatalf("disabled schedule enabled=%v next_run_at=%v, want false/nil", created.Enabled, created.NextRunAt)
		}
		encoded, err := json.Marshal(created)
		if err != nil {
			t.Fatalf("marshal disabled schedule: %v", err)
		}
		if !strings.Contains(string(encoded), `"next_run_at":null`) {
			t.Fatalf("disabled schedule JSON = %s, want next_run_at null", encoded)
		}
	})

	t.Run("explicit enabled true computes next run", func(t *testing.T) {
		repo := &fakeScheduleRepo{}
		service := newService(repo)
		input := opsValidScheduleInput()
		input.Enabled = opsBoolPtr(true)
		created, err := service.Create(ctx, input)
		if err != nil {
			t.Fatalf("Create enabled error = %v", err)
		}
		if !created.Enabled || created.NextRunAt == nil {
			t.Fatalf("enabled schedule enabled=%v next_run_at=%v", created.Enabled, created.NextRunAt)
		}
	})

	t.Run("timestamps and next run use UTC", func(t *testing.T) {
		zone := time.FixedZone("UTC+8", 8*60*60)
		localNow := time.Date(2027, 1, 1, 1, 30, 0, 0, zone)
		repo := &fakeScheduleRepo{}
		service := NewScheduleService(repo, &fakeScheduleStore{}, nil)
		service.now = func() time.Time { return localNow }
		input := opsValidScheduleInput()
		input.Hour = opsIntPtr(18)
		input.Minute = opsIntPtr(0)
		created, err := service.Create(ctx, input)
		if err != nil {
			t.Fatalf("Create error = %v", err)
		}
		wantNow := time.Date(2026, 12, 31, 17, 30, 0, 0, time.UTC)
		wantNext := time.Date(2026, 12, 31, 18, 0, 0, 0, time.UTC)
		if !created.CreatedAt.Equal(wantNow) || created.CreatedAt.Location() != time.UTC ||
			!created.UpdatedAt.Equal(wantNow) || created.UpdatedAt.Location() != time.UTC {
			t.Fatalf("timestamps = %v/%v, want %v UTC", created.CreatedAt, created.UpdatedAt, wantNow)
		}
		if created.NextRunAt == nil || !created.NextRunAt.Equal(wantNext) || created.NextRunAt.Location() != time.UTC {
			t.Fatalf("next_run_at = %v, want %v UTC", created.NextRunAt, wantNext)
		}
	})

	t.Run("returns repository result with non-nil params", func(t *testing.T) {
		repo := &fakeScheduleRepo{createResult: &domain.ReportSchedule{
			ID: "server-id", TenantID: "t1", OwnerID: "u1", OwnerName: "Alice",
			Name: "Saved", ReportKey: "sales-summary", Params: nil, Format: "csv",
			Frequency: domain.FrequencyDaily, Hour: 9, Minute: 30, Enabled: true,
		}}
		service := newService(repo)
		created, err := service.Create(ctx, opsValidScheduleInput())
		if err != nil {
			t.Fatalf("Create error = %v", err)
		}
		if created.ID != "server-id" || created.OwnerName != "Alice" {
			t.Fatalf("created = %+v, want repository result", created)
		}
		if created.Params == nil {
			t.Fatal("created.Params = nil, want non-nil")
		}
	})
}

func TestScheduleServiceCreateValidation(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	ctx := opsActorCtx(auth.Actor{UserID: "u1", TenantID: "t1"})

	invalidCases := []struct {
		name   string
		mutate func(in *ScheduleInput)
		want   string
	}{
		{"empty name", func(in *ScheduleInput) { in.Name = "" }, "name"},
		{"whitespace name", func(in *ScheduleInput) { in.Name = "   " }, "name"},
		{"name too long", func(in *ScheduleInput) { in.Name = strings.Repeat("名", 101) }, "name"},
		{"unknown report key", func(in *ScheduleInput) { in.ReportKey = "unknown" }, "report_key"},
		{"empty report key", func(in *ScheduleInput) { in.ReportKey = " " }, "report_key"},
		{"unknown param", func(in *ScheduleInput) { in.Params = map[string]string{"unknown": "x"} }, "unknown"},
		{"page param", func(in *ScheduleInput) { in.Params = map[string]string{"page": "2"} }, "page"},
		{"page_size param", func(in *ScheduleInput) { in.Params = map[string]string{"page_size": "20"} }, "page_size"},
		{"invalid param uuid", func(in *ScheduleInput) { in.Params = map[string]string{"customer_id": "bad"} }, "customer_id"},
		{"empty format", func(in *ScheduleInput) { in.Format = " " }, "format"},
		{"invalid format", func(in *ScheduleInput) { in.Format = "pdf" }, "format"},
		{"empty frequency", func(in *ScheduleInput) { in.Frequency = "" }, "frequency"},
		{"invalid frequency", func(in *ScheduleInput) { in.Frequency = "hourly" }, "frequency"},
		{"uppercase frequency rejected", func(in *ScheduleInput) { in.Frequency = "DAILY" }, "frequency"},
		{"nil hour", func(in *ScheduleInput) { in.Hour = nil }, "hour"},
		{"hour negative", func(in *ScheduleInput) { in.Hour = opsIntPtr(-1) }, "hour"},
		{"hour too large", func(in *ScheduleInput) { in.Hour = opsIntPtr(24) }, "hour"},
		{"nil minute", func(in *ScheduleInput) { in.Minute = nil }, "minute"},
		{"minute negative", func(in *ScheduleInput) { in.Minute = opsIntPtr(-1) }, "minute"},
		{"minute too large", func(in *ScheduleInput) { in.Minute = opsIntPtr(60) }, "minute"},
		{"daily with day_of_week", func(in *ScheduleInput) { in.DayOfWeek = opsIntPtr(1) }, "day_of_week"},
		{"daily with day_of_month", func(in *ScheduleInput) { in.DayOfMonth = opsIntPtr(1) }, "day_of_month"},
		{"daily with both day fields", func(in *ScheduleInput) {
			in.DayOfWeek = opsIntPtr(1)
			in.DayOfMonth = opsIntPtr(1)
		}, "day_of_week"},
		{"weekly missing day_of_week", func(in *ScheduleInput) { in.Frequency = "weekly" }, "day_of_week"},
		{"weekly day_of_week zero", func(in *ScheduleInput) {
			in.Frequency = "weekly"
			in.DayOfWeek = opsIntPtr(0)
		}, "day_of_week"},
		{"weekly day_of_week eight", func(in *ScheduleInput) {
			in.Frequency = "weekly"
			in.DayOfWeek = opsIntPtr(8)
		}, "day_of_week"},
		{"weekly with day_of_month", func(in *ScheduleInput) {
			in.Frequency = "weekly"
			in.DayOfWeek = opsIntPtr(1)
			in.DayOfMonth = opsIntPtr(1)
		}, "day_of_month"},
		{"monthly missing day_of_month", func(in *ScheduleInput) { in.Frequency = "monthly" }, "day_of_month"},
		{"monthly day_of_month zero", func(in *ScheduleInput) {
			in.Frequency = "monthly"
			in.DayOfMonth = opsIntPtr(0)
		}, "day_of_month"},
		{"monthly day_of_month twenty nine", func(in *ScheduleInput) {
			in.Frequency = "monthly"
			in.DayOfMonth = opsIntPtr(29)
		}, "day_of_month"},
		{"monthly with day_of_week", func(in *ScheduleInput) {
			in.Frequency = "monthly"
			in.DayOfMonth = opsIntPtr(1)
			in.DayOfWeek = opsIntPtr(1)
		}, "day_of_week"},
		{"disabled still validates weekly day", func(in *ScheduleInput) {
			in.Frequency = "weekly"
			in.Enabled = opsBoolPtr(false)
		}, "day_of_week"},
		{"disabled still validates hour", func(in *ScheduleInput) {
			in.Enabled = opsBoolPtr(false)
			in.Hour = opsIntPtr(24)
		}, "hour"},
		{"blank name beats bad report key", func(in *ScheduleInput) {
			in.Name = " "
			in.ReportKey = "unknown"
		}, "name"},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			input := opsValidScheduleInput()
			tc.mutate(&input)
			repo := &fakeScheduleRepo{}
			service := NewScheduleService(repo, &fakeScheduleStore{}, nil)
			service.now = func() time.Time { return now }
			_, err := service.Create(ctx, input)
			if !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("Create error = %v, want ErrInvalidInput", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Create error = %q, want mention of %q", err.Error(), tc.want)
			}
			if repo.createCalls != 0 {
				t.Fatalf("repo.Create calls = %d, want 0", repo.createCalls)
			}
			if repo.enqueueCalls != 0 || repo.claimCalls != 0 {
				t.Fatalf("unexpected repo calls enqueue=%d claim=%d", repo.enqueueCalls, repo.claimCalls)
			}
		})
	}

	validCases := []struct {
		name        string
		mutate      func(in *ScheduleInput)
		wantEnabled bool
	}{
		{"name 100 runes", func(in *ScheduleInput) { in.Name = strings.Repeat("名", 100) }, true},
		{"hour 0 minute 0", func(in *ScheduleInput) { in.Hour = opsIntPtr(0); in.Minute = opsIntPtr(0) }, true},
		{"hour 23 minute 59", func(in *ScheduleInput) { in.Hour = opsIntPtr(23); in.Minute = opsIntPtr(59) }, true},
		{"weekly day 1", func(in *ScheduleInput) {
			in.Frequency = "weekly"
			in.DayOfWeek = opsIntPtr(1)
		}, true},
		{"weekly day 7", func(in *ScheduleInput) {
			in.Frequency = "weekly"
			in.DayOfWeek = opsIntPtr(7)
		}, true},
		{"monthly day 1", func(in *ScheduleInput) {
			in.Frequency = "monthly"
			in.DayOfMonth = opsIntPtr(1)
		}, true},
		{"monthly day 28", func(in *ScheduleInput) {
			in.Frequency = "monthly"
			in.DayOfMonth = opsIntPtr(28)
		}, true},
		{"disabled valid daily", func(in *ScheduleInput) { in.Enabled = opsBoolPtr(false) }, false},
		{"explicit enabled true", func(in *ScheduleInput) { in.Enabled = opsBoolPtr(true) }, true},
	}
	for _, tc := range validCases {
		t.Run("valid "+tc.name, func(t *testing.T) {
			input := opsValidScheduleInput()
			tc.mutate(&input)
			repo := &fakeScheduleRepo{}
			service := NewScheduleService(repo, &fakeScheduleStore{}, nil)
			service.now = func() time.Time { return now }
			created, err := service.Create(ctx, input)
			if err != nil {
				t.Fatalf("Create error = %v", err)
			}
			if repo.createCalls != 1 {
				t.Fatalf("repo.Create calls = %d, want 1", repo.createCalls)
			}
			if created.Enabled != tc.wantEnabled {
				t.Fatalf("created.Enabled = %v, want %v", created.Enabled, tc.wantEnabled)
			}
			if tc.wantEnabled && created.NextRunAt == nil {
				t.Fatal("created.NextRunAt = nil for enabled schedule")
			}
			if !tc.wantEnabled && created.NextRunAt != nil {
				t.Fatalf("created.NextRunAt = %v for disabled schedule, want nil", created.NextRunAt)
			}
		})
	}
}

func TestScheduleServiceCreatePropagatesRepositoryErrors(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	ctx := opsActorCtx(auth.Actor{UserID: "u1", TenantID: "t1"})

	t.Run("conflict", func(t *testing.T) {
		repo := &fakeScheduleRepo{createErr: fmt.Errorf("%w: duplicate name", domain.ErrConflict)}
		service := NewScheduleService(repo, &fakeScheduleStore{}, nil)
		service.now = func() time.Time { return now }
		if _, err := service.Create(ctx, opsValidScheduleInput()); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("Create error = %v, want ErrConflict", err)
		}
		if repo.createCalls != 1 {
			t.Fatalf("repo.Create calls = %d, want 1", repo.createCalls)
		}
	})

	t.Run("generic error", func(t *testing.T) {
		boom := errors.New("repository failure")
		repo := &fakeScheduleRepo{createErr: boom}
		service := NewScheduleService(repo, &fakeScheduleStore{}, nil)
		service.now = func() time.Time { return now }
		if _, err := service.Create(ctx, opsValidScheduleInput()); !errors.Is(err, boom) {
			t.Fatalf("Create error = %v, want repository failure", err)
		}
	})
}

func TestScheduleServiceListAndGet(t *testing.T) {
	actor := auth.Actor{UserID: "u1", TenantID: "t1"}
	ownerCtx := opsActorCtx(actor)
	adminCtx := opsActorCtx(auth.Actor{UserID: "root", TenantID: "t1", IsSuperAdmin: true})

	t.Run("list passes actor scope and normalizes params", func(t *testing.T) {
		own := &domain.ReportSchedule{ID: "s1", TenantID: "t1", OwnerID: "u1", Params: nil, Enabled: true}
		other := &domain.ReportSchedule{ID: "s2", TenantID: "t1", OwnerID: "u2", Params: map[string]string{"keyword": "x"}, Enabled: true}
		repo := &fakeScheduleRepo{listResult: []*domain.ReportSchedule{own, other}}
		schedules, err := NewScheduleService(repo, &fakeScheduleStore{}, nil).List(ownerCtx)
		if err != nil {
			t.Fatalf("List error = %v", err)
		}
		if repo.listCalls != 1 || repo.listTenant != "t1" || repo.listOwner != "u1" || repo.listAllOwners {
			t.Fatalf("repo.List calls=%d tenant=%q owner=%q allOwners=%v", repo.listCalls, repo.listTenant, repo.listOwner, repo.listAllOwners)
		}
		if len(schedules) != 2 {
			t.Fatalf("List len = %d, want 2", len(schedules))
		}
		if own.Params == nil || len(own.Params) != 0 {
			t.Fatalf("own params = %#v, want non-nil empty map", own.Params)
		}
		if other.Params["keyword"] != "x" {
			t.Fatalf("other params = %v, want keyword preserved", other.Params)
		}
	})

	t.Run("nil list returns non-nil empty slice", func(t *testing.T) {
		repo := &fakeScheduleRepo{}
		schedules, err := NewScheduleService(repo, &fakeScheduleStore{}, nil).List(ownerCtx)
		if err != nil {
			t.Fatalf("List error = %v", err)
		}
		if schedules == nil || len(schedules) != 0 {
			t.Fatalf("List = %#v, want non-nil empty slice", schedules)
		}
	})

	t.Run("superadmin lists all owners", func(t *testing.T) {
		repo := &fakeScheduleRepo{listResult: []*domain.ReportSchedule{
			{ID: "s1", TenantID: "t1", OwnerID: "u2", Enabled: true},
			{ID: "s2", TenantID: "t1", OwnerID: "root", Enabled: true},
		}}
		schedules, err := NewScheduleService(repo, &fakeScheduleStore{}, nil).List(adminCtx)
		if err != nil {
			t.Fatalf("List error = %v", err)
		}
		if repo.listCalls != 1 || repo.listTenant != "t1" || repo.listOwner != "root" || !repo.listAllOwners {
			t.Fatalf("repo.List calls=%d tenant=%q owner=%q allOwners=%v", repo.listCalls, repo.listTenant, repo.listOwner, repo.listAllOwners)
		}
		if len(schedules) != 2 {
			t.Fatalf("List len = %d, want 2", len(schedules))
		}
	})

	t.Run("list error propagated", func(t *testing.T) {
		boom := errors.New("list failure")
		repo := &fakeScheduleRepo{listErr: boom}
		if _, err := NewScheduleService(repo, &fakeScheduleStore{}, nil).List(ownerCtx); !errors.Is(err, boom) {
			t.Fatalf("List error = %v, want list failure", err)
		}
	})

	t.Run("get owner and superadmin", func(t *testing.T) {
		existing := opsScheduleFixture()
		existing.Params = nil
		repo := &fakeScheduleRepo{findResult: existing}
		service := NewScheduleService(repo, &fakeScheduleStore{}, nil)
		got, err := service.Get(ownerCtx, "s1")
		if err != nil {
			t.Fatalf("Get error = %v", err)
		}
		if repo.findCalls != 1 || repo.findTenant != "t1" || repo.findID != "s1" {
			t.Fatalf("FindByID calls=%d tenant=%q id=%q", repo.findCalls, repo.findTenant, repo.findID)
		}
		if got != existing || got.Params == nil || len(got.Params) != 0 {
			t.Fatalf("Get = %+v, want existing with non-nil empty params", got)
		}

		other := opsScheduleFixture()
		other.OwnerID = "u2"
		repo2 := &fakeScheduleRepo{findResult: other}
		got, err = NewScheduleService(repo2, &fakeScheduleStore{}, nil).Get(adminCtx, "s1")
		if err != nil || got != other {
			t.Fatalf("superadmin Get = %+v, err=%v; want other schedule", got, err)
		}
	})

	t.Run("get other owner and missing not found", func(t *testing.T) {
		other := opsScheduleFixture()
		other.OwnerID = "u2"
		repo := &fakeScheduleRepo{findResult: other}
		_, err := NewScheduleService(repo, &fakeScheduleStore{}, nil).Get(ownerCtx, "s1")
		if !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("Get other owner error = %v, want ErrNotFound", err)
		}

		missingRepo := &fakeScheduleRepo{}
		_, err = NewScheduleService(missingRepo, &fakeScheduleStore{}, nil).Get(ownerCtx, "missing")
		if !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("Get missing error = %v, want ErrNotFound", err)
		}
	})

	t.Run("get find error propagated", func(t *testing.T) {
		boom := errors.New("find failure")
		repo := &fakeScheduleRepo{findErr: boom}
		if _, err := NewScheduleService(repo, &fakeScheduleStore{}, nil).Get(ownerCtx, "s1"); !errors.Is(err, boom) {
			t.Fatalf("Get error = %v, want find failure", err)
		}
	})
}

func TestScheduleServiceUpdate(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	upper := "AAAAAAAA-BBBB-CCCC-DDDD-EEEEEEEEEEEE"
	lower := strings.ToLower(upper)
	ownerCtx := opsActorCtx(auth.Actor{UserID: "u1", TenantID: "t1"})
	otherCtx := opsActorCtx(auth.Actor{UserID: "u2", TenantID: "t1"})
	adminCtx := opsActorCtx(auth.Actor{UserID: "root", TenantID: "t1", IsSuperAdmin: true})

	newService := func(repo *fakeScheduleRepo, at time.Time) *ScheduleService {
		service := NewScheduleService(repo, &fakeScheduleStore{}, nil)
		service.now = func() time.Time { return at }
		return service
	}

	t.Run("owner updates all fields preserving identity and recomputing next run", func(t *testing.T) {
		existing := opsScheduleFixture()
		originalNext := *existing.NextRunAt
		originalParams := map[string]string{
			"customer_id": existing.Params["customer_id"],
			"start_date":  existing.Params["start_date"],
		}
		repo := &fakeScheduleRepo{findResult: existing}
		service := newService(repo, now)

		updated, err := service.Update(ownerCtx, "s1", ScheduleInput{
			Name:      " Weekly Sales ",
			ReportKey: " sales-detail ",
			Params: map[string]string{
				"customer_id": " " + upper + " ",
				"doc_type":    " return ",
				"keyword":     "  SO-1  ",
			},
			Format:     " XLSX ",
			Frequency:  "weekly",
			Hour:       opsIntPtr(10),
			Minute:     opsIntPtr(15),
			DayOfWeek:  opsIntPtr(4),
			DayOfMonth: nil,
		})
		if err != nil {
			t.Fatalf("Update error = %v", err)
		}
		if repo.findCalls != 1 || repo.findTenant != "t1" || repo.findID != "s1" {
			t.Fatalf("FindByID calls=%d tenant=%q id=%q", repo.findCalls, repo.findTenant, repo.findID)
		}
		if repo.updateCalls != 1 || repo.updatedInput == nil {
			t.Fatalf("repo.Update calls=%d input=%v", repo.updateCalls, repo.updatedInput)
		}
		stored := repo.updatedInput
		if stored.ID != "s1" || stored.TenantID != "t1" || stored.OwnerID != "u1" || stored.OwnerName != "Owner" {
			t.Fatalf("stored identity = %+v", stored)
		}
		if !stored.CreatedAt.Equal(existing.CreatedAt) || !stored.UpdatedAt.Equal(now) {
			t.Fatalf("stored timestamps = %v/%v", stored.CreatedAt, stored.UpdatedAt)
		}
		if stored.LastRunAt == nil || !stored.LastRunAt.Equal(*existing.LastRunAt) {
			t.Fatalf("stored last_run_at = %v, want %v", stored.LastRunAt, *existing.LastRunAt)
		}
		if stored.Name != "Weekly Sales" || stored.ReportKey != "sales-detail" || stored.Format != "xlsx" {
			t.Fatalf("stored name/report_key/format = %q/%q/%q", stored.Name, stored.ReportKey, stored.Format)
		}
		if stored.Frequency != domain.FrequencyWeekly || stored.Hour != 10 || stored.Minute != 15 {
			t.Fatalf("stored frequency/time = %q/%d:%d", stored.Frequency, stored.Hour, stored.Minute)
		}
		if stored.DayOfWeek == nil || *stored.DayOfWeek != 4 || stored.DayOfMonth != nil {
			t.Fatalf("stored day fields = %v/%v", stored.DayOfWeek, stored.DayOfMonth)
		}
		if !stored.Enabled {
			t.Fatal("stored enabled = false, want true default")
		}
		wantNext := time.Date(2026, 12, 31, 10, 15, 0, 0, time.UTC)
		if stored.NextRunAt == nil || !stored.NextRunAt.Equal(wantNext) {
			t.Fatalf("stored next_run_at = %v, want %v", stored.NextRunAt, wantNext)
		}
		wantParams := map[string]string{"customer_id": lower, "doc_type": "return", "keyword": "SO-1"}
		if !reflect.DeepEqual(stored.Params, wantParams) {
			t.Fatalf("stored params = %v, want %v", stored.Params, wantParams)
		}
		if updated == nil || updated.ID != "s1" || updated.Params == nil {
			t.Fatalf("updated = %+v", updated)
		}
		if existing.Name != "Daily Sales" || existing.ReportKey != "sales-summary" || existing.Frequency != domain.FrequencyDaily ||
			existing.NextRunAt == nil || !existing.NextRunAt.Equal(originalNext) || !reflect.DeepEqual(existing.Params, originalParams) ||
			!existing.UpdatedAt.Equal(existing.CreatedAt) {
			t.Fatalf("existing schedule mutated: %+v", existing)
		}
	})

	t.Run("disable clears next run", func(t *testing.T) {
		existing := opsScheduleFixture()
		repo := &fakeScheduleRepo{findResult: existing}
		service := newService(repo, now)
		input := opsValidScheduleInput()
		input.Enabled = opsBoolPtr(false)
		updated, err := service.Update(ownerCtx, "s1", input)
		if err != nil {
			t.Fatalf("Update error = %v", err)
		}
		if updated.Enabled || updated.NextRunAt != nil {
			t.Fatalf("updated enabled=%v next_run_at=%v, want false/nil", updated.Enabled, updated.NextRunAt)
		}
		if updated.ID != "s1" || updated.OwnerID != "u1" || !updated.CreatedAt.Equal(existing.CreatedAt) || !updated.UpdatedAt.Equal(now) {
			t.Fatalf("updated identity/timestamps = %+v", updated)
		}
		if updated.LastRunAt == nil || !updated.LastRunAt.Equal(*existing.LastRunAt) {
			t.Fatalf("updated last_run_at = %v, want preserved", updated.LastRunAt)
		}
	})

	t.Run("enabled omitted defaults true and recomputes next run", func(t *testing.T) {
		existing := opsScheduleFixture()
		existing.Enabled = false
		existing.NextRunAt = nil
		repo := &fakeScheduleRepo{findResult: existing}
		service := newService(repo, now)
		input := opsValidScheduleInput()
		input.Enabled = nil
		updated, err := service.Update(ownerCtx, "s1", input)
		if err != nil {
			t.Fatalf("Update error = %v", err)
		}
		wantNext := time.Date(2027, 1, 1, 9, 30, 0, 0, time.UTC)
		if !updated.Enabled || updated.NextRunAt == nil || !updated.NextRunAt.Equal(wantNext) {
			t.Fatalf("updated enabled=%v next_run_at=%v, want true/%v", updated.Enabled, updated.NextRunAt, wantNext)
		}
	})

	t.Run("superadmin updates other owner schedule preserving owner", func(t *testing.T) {
		existing := opsScheduleFixture()
		existing.OwnerID = "u2"
		repo := &fakeScheduleRepo{findResult: existing}
		service := newService(repo, now)
		input := opsValidScheduleInput()
		input.Name = "Admin Edit"
		updated, err := service.Update(adminCtx, "s1", input)
		if err != nil {
			t.Fatalf("Update error = %v", err)
		}
		if updated.ID != "s1" || updated.OwnerID != "u2" || updated.TenantID != "t1" {
			t.Fatalf("updated identity = %+v, want owner u2 preserved", updated)
		}
		if !updated.CreatedAt.Equal(existing.CreatedAt) || !updated.UpdatedAt.Equal(now) {
			t.Fatalf("updated timestamps = %v/%v", updated.CreatedAt, updated.UpdatedAt)
		}
		if repo.updateCalls != 1 {
			t.Fatalf("repo.Update calls = %d, want 1", repo.updateCalls)
		}
	})

	t.Run("non-owner and missing schedule return not found before validation", func(t *testing.T) {
		existing := opsScheduleFixture()
		repo := &fakeScheduleRepo{findResult: existing}
		_, err := newService(repo, now).Update(otherCtx, "s1", ScheduleInput{})
		if !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("Update non-owner error = %v, want ErrNotFound", err)
		}
		if repo.updateCalls != 0 || repo.findCalls != 1 {
			t.Fatalf("repo calls find=%d update=%d, want 1/0", repo.findCalls, repo.updateCalls)
		}

		missingRepo := &fakeScheduleRepo{}
		_, err = newService(missingRepo, now).Update(ownerCtx, "missing", opsValidScheduleInput())
		if !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("Update missing error = %v, want ErrNotFound", err)
		}
		if missingRepo.updateCalls != 0 {
			t.Fatalf("repo.Update calls = %d, want 0", missingRepo.updateCalls)
		}

		adminMissing := &fakeScheduleRepo{}
		_, err = newService(adminMissing, now).Update(adminCtx, "missing", opsValidScheduleInput())
		if !errors.Is(err, domain.ErrNotFound) || adminMissing.updateCalls != 0 {
			t.Fatalf("superadmin Update missing error=%v updateCalls=%d, want ErrNotFound/0", err, adminMissing.updateCalls)
		}
	})

	t.Run("find errors propagate", func(t *testing.T) {
		boom := errors.New("find failure")
		repo := &fakeScheduleRepo{findErr: boom}
		if _, err := newService(repo, now).Update(ownerCtx, "s1", opsValidScheduleInput()); !errors.Is(err, boom) {
			t.Fatalf("Update error = %v, want find failure", err)
		}
		if repo.updateCalls != 0 {
			t.Fatalf("repo.Update calls = %d, want 0", repo.updateCalls)
		}
	})

	invalidCases := []struct {
		name   string
		mutate func(in *ScheduleInput)
		want   string
	}{
		{"empty name", func(in *ScheduleInput) { in.Name = " " }, "name"},
		{"unknown report key", func(in *ScheduleInput) { in.ReportKey = "unknown" }, "report_key"},
		{"page param", func(in *ScheduleInput) { in.Params = map[string]string{"page": "2"} }, "page"},
		{"invalid uuid", func(in *ScheduleInput) { in.Params = map[string]string{"customer_id": "bad"} }, "customer_id"},
		{"bad format", func(in *ScheduleInput) { in.Format = "pdf" }, "format"},
		{"bad frequency", func(in *ScheduleInput) { in.Frequency = "hourly" }, "frequency"},
		{"nil hour", func(in *ScheduleInput) { in.Hour = nil }, "hour"},
		{"minute 60", func(in *ScheduleInput) { in.Minute = opsIntPtr(60) }, "minute"},
		{"daily with day_of_week", func(in *ScheduleInput) { in.DayOfWeek = opsIntPtr(1) }, "day_of_week"},
		{"weekly missing day", func(in *ScheduleInput) { in.Frequency = "weekly" }, "day_of_week"},
		{"weekly with day_of_month", func(in *ScheduleInput) {
			in.Frequency = "weekly"
			in.DayOfWeek = opsIntPtr(1)
			in.DayOfMonth = opsIntPtr(1)
		}, "day_of_month"},
		{"monthly missing day", func(in *ScheduleInput) { in.Frequency = "monthly" }, "day_of_month"},
		{"monthly day 29", func(in *ScheduleInput) {
			in.Frequency = "monthly"
			in.DayOfMonth = opsIntPtr(29)
		}, "day_of_month"},
		{"monthly with day_of_week", func(in *ScheduleInput) {
			in.Frequency = "monthly"
			in.DayOfMonth = opsIntPtr(1)
			in.DayOfWeek = opsIntPtr(1)
		}, "day_of_week"},
		{"disabled daily with day_of_month", func(in *ScheduleInput) {
			in.Enabled = opsBoolPtr(false)
			in.DayOfMonth = opsIntPtr(1)
		}, "day_of_month"},
	}
	for _, tc := range invalidCases {
		t.Run("invalid input "+tc.name, func(t *testing.T) {
			input := opsValidScheduleInput()
			tc.mutate(&input)
			existing := opsScheduleFixture()
			repo := &fakeScheduleRepo{findResult: existing}
			_, err := newService(repo, now).Update(ownerCtx, "s1", input)
			if !errors.Is(err, domain.ErrInvalidInput) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Update error = %v, want ErrInvalidInput mentioning %q", err, tc.want)
			}
			if repo.updateCalls != 0 {
				t.Fatalf("repo.Update calls = %d, want 0", repo.updateCalls)
			}
			if existing.Name != "Daily Sales" {
				t.Fatalf("existing mutated on invalid update: %+v", existing)
			}
		})
	}

	t.Run("conflict propagated", func(t *testing.T) {
		existing := opsScheduleFixture()
		repo := &fakeScheduleRepo{findResult: existing, updateErr: fmt.Errorf("%w: duplicate name", domain.ErrConflict)}
		if _, err := newService(repo, now).Update(ownerCtx, "s1", opsValidScheduleInput()); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("Update error = %v, want ErrConflict", err)
		}
		if repo.updateCalls != 1 {
			t.Fatalf("repo.Update calls = %d, want 1", repo.updateCalls)
		}
	})

	t.Run("generic update error propagated", func(t *testing.T) {
		boom := errors.New("update failure")
		repo := &fakeScheduleRepo{findResult: opsScheduleFixture(), updateErr: boom}
		if _, err := newService(repo, now).Update(ownerCtx, "s1", opsValidScheduleInput()); !errors.Is(err, boom) {
			t.Fatalf("Update error = %v, want update failure", err)
		}
	})
}

func TestScheduleServiceDelete(t *testing.T) {
	ownerCtx := opsActorCtx(auth.Actor{UserID: "u1", TenantID: "t1"})
	otherCtx := opsActorCtx(auth.Actor{UserID: "u2", TenantID: "t1"})
	adminCtx := opsActorCtx(auth.Actor{UserID: "root", TenantID: "t1", IsSuperAdmin: true})

	t.Run("owner deletes schedule and removes files", func(t *testing.T) {
		existing := opsScheduleFixture()
		repo := &fakeScheduleRepo{findResult: existing, deleteKeys: []string{"k1", "k2"}}
		store := &fakeScheduleStore{}
		if err := NewScheduleService(repo, store, nil).Delete(ownerCtx, "s1"); err != nil {
			t.Fatalf("Delete error = %v", err)
		}
		if repo.findCalls != 1 || repo.findTenant != "t1" || repo.findID != "s1" {
			t.Fatalf("FindByID calls=%d tenant=%q id=%q", repo.findCalls, repo.findTenant, repo.findID)
		}
		if repo.deleteCalls != 1 || repo.deleteTenant != "t1" || repo.deleteID != "s1" {
			t.Fatalf("repo.Delete calls=%d tenant=%q id=%q", repo.deleteCalls, repo.deleteTenant, repo.deleteID)
		}
		if store.deleteCalls != 2 || !reflect.DeepEqual(store.deleted, []string{"k1", "k2"}) {
			t.Fatalf("store deleted = %v (calls=%d), want [k1 k2]", store.deleted, store.deleteCalls)
		}
	})

	t.Run("skips blank keys and continues after delete errors", func(t *testing.T) {
		existing := opsScheduleFixture()
		repo := &fakeScheduleRepo{findResult: existing, deleteKeys: []string{"k1", "", "  ", "k2", "k3"}}
		store := &fakeScheduleStore{deleteErrs: map[string]error{
			"k1": errors.New("disk failure"),
			"k2": errors.New("file locked"),
		}}
		var logs bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logs, nil))
		if err := NewScheduleService(repo, store, logger).Delete(ownerCtx, "s1"); err != nil {
			t.Fatalf("Delete error = %v, want nil despite store errors", err)
		}
		if !reflect.DeepEqual(store.deleted, []string{"k1", "k2", "k3"}) {
			t.Fatalf("store deleted = %v, want [k1 k2 k3]", store.deleted)
		}
		if !strings.Contains(logs.String(), "k1") || !strings.Contains(logs.String(), "k2") {
			t.Fatalf("delete failure logs = %q, want mentions of k1 and k2", logs.String())
		}
	})

	t.Run("nil logger and nil store are safe", func(t *testing.T) {
		repo := &fakeScheduleRepo{findResult: opsScheduleFixture(), deleteKeys: []string{"k1"}}
		store := &fakeScheduleStore{defaultErr: errors.New("disk failure")}
		if err := NewScheduleService(repo, store, nil).Delete(ownerCtx, "s1"); err != nil {
			t.Fatalf("Delete error = %v, want nil", err)
		}
		if store.deleteCalls != 1 {
			t.Fatalf("store delete calls = %d, want 1", store.deleteCalls)
		}
		repo2 := &fakeScheduleRepo{findResult: opsScheduleFixture(), deleteKeys: []string{"k1"}}
		if err := NewScheduleService(repo2, nil, nil).Delete(ownerCtx, "s1"); err != nil {
			t.Fatalf("Delete with nil store error = %v, want nil", err)
		}
	})

	t.Run("file cleanup ignores canceled request context", func(t *testing.T) {
		repo := &fakeScheduleRepo{findResult: opsScheduleFixture(), deleteKeys: []string{"k1", "k2"}}
		store := &fakeScheduleStore{}
		ctx, cancel := context.WithCancel(ownerCtx)
		cancel()
		if err := NewScheduleService(repo, store, nil).Delete(ctx, "s1"); err != nil {
			t.Fatalf("Delete error = %v", err)
		}
		if store.deleteCalls != 2 || !reflect.DeepEqual(store.deleted, []string{"k1", "k2"}) {
			t.Fatalf("store deleted = %v (calls=%d), want [k1 k2]", store.deleted, store.deleteCalls)
		}
		if store.lastDeleteCtxErr != nil {
			t.Fatalf("store.Delete ctx.Err() = %v, want nil detached context", store.lastDeleteCtxErr)
		}
	})

	t.Run("superadmin deletes other owner schedule", func(t *testing.T) {
		existing := opsScheduleFixture()
		existing.OwnerID = "u2"
		repo := &fakeScheduleRepo{findResult: existing, deleteKeys: []string{"k1"}}
		store := &fakeScheduleStore{}
		if err := NewScheduleService(repo, store, nil).Delete(adminCtx, "s1"); err != nil {
			t.Fatalf("Delete error = %v", err)
		}
		if repo.deleteCalls != 1 || store.deleteCalls != 1 {
			t.Fatalf("repo delete calls=%d store delete calls=%d, want 1/1", repo.deleteCalls, store.deleteCalls)
		}
	})

	t.Run("non-owner cannot delete", func(t *testing.T) {
		existing := opsScheduleFixture()
		repo := &fakeScheduleRepo{findResult: existing, deleteKeys: []string{"k1"}}
		store := &fakeScheduleStore{}
		err := NewScheduleService(repo, store, nil).Delete(otherCtx, "s1")
		if !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("Delete error = %v, want ErrNotFound", err)
		}
		if repo.deleteCalls != 0 || store.deleteCalls != 0 {
			t.Fatalf("repo delete calls=%d store delete calls=%d, want 0/0", repo.deleteCalls, store.deleteCalls)
		}
	})

	t.Run("missing schedule returns not found", func(t *testing.T) {
		repo := &fakeScheduleRepo{}
		store := &fakeScheduleStore{}
		err := NewScheduleService(repo, store, nil).Delete(ownerCtx, "missing")
		if !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("Delete error = %v, want ErrNotFound", err)
		}
		if repo.deleteCalls != 0 || store.deleteCalls != 0 {
			t.Fatalf("repo delete calls=%d store delete calls=%d, want 0/0", repo.deleteCalls, store.deleteCalls)
		}
	})

	t.Run("repo delete errors propagate without file cleanup", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			err  error
		}{
			{"not found", fmt.Errorf("%w: gone", domain.ErrNotFound)},
			{"generic", errors.New("delete failure")},
		} {
			t.Run(tc.name, func(t *testing.T) {
				repo := &fakeScheduleRepo{findResult: opsScheduleFixture(), deleteErr: tc.err, deleteKeys: []string{"k1"}}
				store := &fakeScheduleStore{}
				err := NewScheduleService(repo, store, nil).Delete(ownerCtx, "s1")
				if !errors.Is(err, tc.err) {
					t.Fatalf("Delete error = %v, want %v", err, tc.err)
				}
				if store.deleteCalls != 0 {
					t.Fatalf("store delete calls = %d, want 0", store.deleteCalls)
				}
			})
		}
	})

	t.Run("find errors propagate", func(t *testing.T) {
		boom := errors.New("find failure")
		repo := &fakeScheduleRepo{findErr: boom}
		store := &fakeScheduleStore{}
		if err := NewScheduleService(repo, store, nil).Delete(ownerCtx, "s1"); !errors.Is(err, boom) {
			t.Fatalf("Delete error = %v, want find failure", err)
		}
		if repo.deleteCalls != 0 || store.deleteCalls != 0 {
			t.Fatalf("repo delete calls=%d store delete calls=%d, want 0/0", repo.deleteCalls, store.deleteCalls)
		}
	})
}

func TestScheduleServiceRunNow(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	ownerCtx := opsActorCtx(auth.Actor{UserID: "u1", TenantID: "t1"})
	otherCtx := opsActorCtx(auth.Actor{UserID: "u2", TenantID: "t1"})
	adminCtx := opsActorCtx(auth.Actor{UserID: "root", TenantID: "t1", IsSuperAdmin: true})

	t.Run("creates manual pending snapshot without updating schedule", func(t *testing.T) {
		existing := opsScheduleFixture()
		originalNext := *existing.NextRunAt
		originalLast := *existing.LastRunAt
		originalUpdated := existing.UpdatedAt
		originalParams := map[string]string{
			"customer_id": existing.Params["customer_id"],
			"start_date":  existing.Params["start_date"],
		}
		repo := &fakeScheduleRepo{findResult: existing}
		service := NewScheduleService(repo, &fakeScheduleStore{}, nil)
		service.now = func() time.Time { return now }

		run, err := service.RunNow(ownerCtx, "s1")
		if err != nil {
			t.Fatalf("RunNow error = %v", err)
		}
		if repo.findCalls != 1 || repo.findTenant != "t1" || repo.findID != "s1" {
			t.Fatalf("FindByID calls=%d tenant=%q id=%q", repo.findCalls, repo.findTenant, repo.findID)
		}
		if repo.createRunCalls != 1 || repo.createdRunInput == nil {
			t.Fatalf("repo.CreateRun calls=%d input=%v", repo.createRunCalls, repo.createdRunInput)
		}
		if repo.updateCalls != 0 {
			t.Fatalf("repo.Update calls = %d, want 0", repo.updateCalls)
		}
		stored := repo.createdRunInput
		if _, err := uuid.Parse(stored.ID); err != nil {
			t.Fatalf("run ID %q is not a UUID: %v", stored.ID, err)
		}
		if stored.TenantID != "t1" || stored.ScheduleID != "s1" || stored.OwnerID != "u1" {
			t.Fatalf("stored tenant/schedule/owner = %q/%q/%q", stored.TenantID, stored.ScheduleID, stored.OwnerID)
		}
		if stored.ReportKey != "sales-summary" || stored.Format != "csv" {
			t.Fatalf("stored report/format = %q/%q", stored.ReportKey, stored.Format)
		}
		if !reflect.DeepEqual(stored.Params, originalParams) {
			t.Fatalf("stored params = %v, want %v", stored.Params, originalParams)
		}
		if stored.Trigger != domain.TriggerManual || stored.Status != domain.RunPending {
			t.Fatalf("stored trigger/status = %q/%q, want manual/pending", stored.Trigger, stored.Status)
		}
		if stored.ScheduledFor != nil || stored.StartedAt != nil || stored.FinishedAt != nil ||
			stored.RowCount != nil || stored.SizeBytes != nil || stored.Filename != nil ||
			stored.ContentType != nil || stored.ErrorMessage != nil || stored.StorageKey != "" {
			t.Fatalf("stored run has unexpected result fields: %+v", stored)
		}
		if !stored.CreatedAt.Equal(now) || stored.CreatedAt.Location() != time.UTC {
			t.Fatalf("stored created_at = %v, want %v UTC", stored.CreatedAt, now)
		}
		if run == nil || run.ID != stored.ID || run.Trigger != domain.TriggerManual || run.Status != domain.RunPending {
			t.Fatalf("RunNow result = %+v", run)
		}
		if existing.NextRunAt == nil || !existing.NextRunAt.Equal(originalNext) ||
			existing.LastRunAt == nil || !existing.LastRunAt.Equal(originalLast) ||
			!existing.UpdatedAt.Equal(originalUpdated) || !existing.Enabled {
			t.Fatalf("schedule changed by RunNow: %+v", existing)
		}
		existing.Params["customer_id"] = "MUTATED"
		if run.Params["customer_id"] != originalParams["customer_id"] {
			t.Fatalf("run params aliased schedule params: %v", run.Params)
		}
	})

	t.Run("disabled schedule can run now", func(t *testing.T) {
		existing := opsScheduleFixture()
		existing.Enabled = false
		existing.NextRunAt = nil
		repo := &fakeScheduleRepo{findResult: existing}
		service := NewScheduleService(repo, &fakeScheduleStore{}, nil)
		service.now = func() time.Time { return now }
		run, err := service.RunNow(ownerCtx, "s1")
		if err != nil {
			t.Fatalf("RunNow error = %v", err)
		}
		if run.Status != domain.RunPending || run.Trigger != domain.TriggerManual {
			t.Fatalf("run status/trigger = %q/%q", run.Status, run.Trigger)
		}
		if repo.updateCalls != 0 {
			t.Fatalf("repo.Update calls = %d, want 0", repo.updateCalls)
		}
		if repo.createdRunInput == nil || repo.createdRunInput.ScheduledFor != nil {
			t.Fatalf("created run = %+v, want scheduled_for nil", repo.createdRunInput)
		}
		if existing.Enabled || existing.NextRunAt != nil {
			t.Fatalf("disabled schedule changed by RunNow: %+v", existing)
		}
	})

	t.Run("nil params snapshot becomes non-nil empty object", func(t *testing.T) {
		existing := opsScheduleFixture()
		existing.Params = nil
		repo := &fakeScheduleRepo{findResult: existing}
		service := NewScheduleService(repo, &fakeScheduleStore{}, nil)
		service.now = func() time.Time { return now }
		run, err := service.RunNow(ownerCtx, "s1")
		if err != nil {
			t.Fatalf("RunNow error = %v", err)
		}
		if run.Params == nil || len(run.Params) != 0 {
			t.Fatalf("run params = %#v, want non-nil empty map", run.Params)
		}
		encoded, err := json.Marshal(run)
		if err != nil {
			t.Fatalf("marshal run: %v", err)
		}
		if !strings.Contains(string(encoded), `"params":{}`) || !strings.Contains(string(encoded), `"scheduled_for":null`) {
			t.Fatalf("run JSON = %s", encoded)
		}
		if strings.Contains(string(encoded), "storage_key") {
			t.Fatalf("run JSON leaked storage_key: %s", encoded)
		}
	})

	t.Run("superadmin runs other owner schedule with schedule owner snapshot", func(t *testing.T) {
		existing := opsScheduleFixture()
		existing.OwnerID = "u2"
		repo := &fakeScheduleRepo{findResult: existing}
		service := NewScheduleService(repo, &fakeScheduleStore{}, nil)
		service.now = func() time.Time { return now }
		run, err := service.RunNow(adminCtx, "s1")
		if err != nil {
			t.Fatalf("RunNow error = %v", err)
		}
		if run.OwnerID != "u2" || run.TenantID != "t1" || run.ScheduleID != "s1" {
			t.Fatalf("run tenant/schedule/owner = %q/%q/%q, want t1/s1/u2", run.TenantID, run.ScheduleID, run.OwnerID)
		}
		if repo.createRunCalls != 1 || repo.updateCalls != 0 {
			t.Fatalf("repo calls createRun=%d update=%d, want 1/0", repo.createRunCalls, repo.updateCalls)
		}
	})

	t.Run("non-owner and missing schedule return not found", func(t *testing.T) {
		existing := opsScheduleFixture()
		repo := &fakeScheduleRepo{findResult: existing}
		_, err := NewScheduleService(repo, &fakeScheduleStore{}, nil).RunNow(otherCtx, "s1")
		if !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("RunNow error = %v, want ErrNotFound", err)
		}
		if repo.createRunCalls != 0 {
			t.Fatalf("repo.CreateRun calls = %d, want 0", repo.createRunCalls)
		}

		missingRepo := &fakeScheduleRepo{}
		_, err = NewScheduleService(missingRepo, &fakeScheduleStore{}, nil).RunNow(ownerCtx, "missing")
		if !errors.Is(err, domain.ErrNotFound) || missingRepo.createRunCalls != 0 {
			t.Fatalf("RunNow missing error=%v createRunCalls=%d, want ErrNotFound/0", err, missingRepo.createRunCalls)
		}
	})

	t.Run("find errors propagate", func(t *testing.T) {
		boom := errors.New("find failure")
		repo := &fakeScheduleRepo{findErr: boom}
		if _, err := NewScheduleService(repo, &fakeScheduleStore{}, nil).RunNow(ownerCtx, "s1"); !errors.Is(err, boom) {
			t.Fatalf("RunNow error = %v, want find failure", err)
		}
		if repo.createRunCalls != 0 {
			t.Fatalf("repo.CreateRun calls = %d, want 0", repo.createRunCalls)
		}
	})

	t.Run("CreateRun errors propagate", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			err  error
		}{
			{"conflict", fmt.Errorf("%w: duplicate run", domain.ErrConflict)},
			{"generic", errors.New("create run failure")},
		} {
			t.Run(tc.name, func(t *testing.T) {
				repo := &fakeScheduleRepo{findResult: opsScheduleFixture(), createRunErr: tc.err}
				if _, err := NewScheduleService(repo, &fakeScheduleStore{}, nil).RunNow(ownerCtx, "s1"); !errors.Is(err, tc.err) {
					t.Fatalf("RunNow error = %v, want %v", err, tc.err)
				}
				if repo.createRunCalls != 1 {
					t.Fatalf("repo.CreateRun calls = %d, want 1", repo.createRunCalls)
				}
			})
		}
	})
}

func TestScheduleServiceRuns(t *testing.T) {
	ownerCtx := opsActorCtx(auth.Actor{UserID: "u1", TenantID: "t1"})
	otherCtx := opsActorCtx(auth.Actor{UserID: "u2", TenantID: "t1"})
	adminCtx := opsActorCtx(auth.Actor{UserID: "root", TenantID: "t1", IsSuperAdmin: true})

	t.Run("paginates with actor scope and normalizes params", func(t *testing.T) {
		repo := &fakeScheduleRepo{
			findResult: opsScheduleFixture(),
			listRunsResult: []*domain.ReportScheduleRun{
				{ID: "r1", Params: nil, Status: domain.RunSucceeded},
				{ID: "r2", Params: map[string]string{"keyword": "x"}, Status: domain.RunFailed},
			},
			listRunsTotal: 42,
		}
		runs, total, err := NewScheduleService(repo, &fakeScheduleStore{}, nil).Runs(ownerCtx, "s1", 2, 20)
		if err != nil {
			t.Fatalf("Runs error = %v", err)
		}
		if repo.findCalls != 1 || repo.findTenant != "t1" || repo.findID != "s1" {
			t.Fatalf("FindByID calls=%d tenant=%q id=%q", repo.findCalls, repo.findTenant, repo.findID)
		}
		if repo.listRunsCalls != 1 || repo.listRunsTenant != "t1" || repo.listRunsSchedule != "s1" ||
			repo.listRunsOffset != 20 || repo.listRunsLimit != 20 {
			t.Fatalf("ListRuns calls=%d tenant=%q schedule=%q offset=%d limit=%d", repo.listRunsCalls, repo.listRunsTenant, repo.listRunsSchedule, repo.listRunsOffset, repo.listRunsLimit)
		}
		if total != 42 || len(runs) != 2 {
			t.Fatalf("Runs total=%d len=%d, want 42/2", total, len(runs))
		}
		if runs[0].Params == nil || len(runs[0].Params) != 0 {
			t.Fatalf("runs[0].Params = %#v, want non-nil empty map", runs[0].Params)
		}
		if runs[1].Params["keyword"] != "x" {
			t.Fatalf("runs[1].Params = %v, want keyword preserved", runs[1].Params)
		}
	})

	t.Run("pagination boundaries and nil result", func(t *testing.T) {
		cases := []struct {
			name              string
			page, pageSize    int
			wantOffset, limit int
		}{
			{"first page size 1", 1, 1, 0, 1},
			{"max page size", 3, 200, 400, 200},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				repo := &fakeScheduleRepo{findResult: opsScheduleFixture(), listRunsTotal: 7}
				runs, total, err := NewScheduleService(repo, &fakeScheduleStore{}, nil).Runs(ownerCtx, "s1", tc.page, tc.pageSize)
				if err != nil {
					t.Fatalf("Runs error = %v", err)
				}
				if repo.listRunsOffset != tc.wantOffset || repo.listRunsLimit != tc.limit {
					t.Fatalf("ListRuns offset=%d limit=%d, want %d/%d", repo.listRunsOffset, repo.listRunsLimit, tc.wantOffset, tc.limit)
				}
				if runs == nil || len(runs) != 0 {
					t.Fatalf("Runs = %#v, want non-nil empty slice", runs)
				}
				if total != 7 {
					t.Fatalf("Runs total = %d, want 7", total)
				}
			})
		}
	})

	t.Run("superadmin lists runs for other owner schedule", func(t *testing.T) {
		existing := opsScheduleFixture()
		existing.OwnerID = "u2"
		repo := &fakeScheduleRepo{findResult: existing}
		if _, _, err := NewScheduleService(repo, &fakeScheduleStore{}, nil).Runs(adminCtx, "s1", 1, 20); err != nil {
			t.Fatalf("Runs error = %v", err)
		}
		if repo.listRunsCalls != 1 || repo.listRunsTenant != "t1" || repo.listRunsSchedule != "s1" || repo.listRunsOffset != 0 || repo.listRunsLimit != 20 {
			t.Fatalf("ListRuns calls=%d tenant=%q schedule=%q offset=%d limit=%d", repo.listRunsCalls, repo.listRunsTenant, repo.listRunsSchedule, repo.listRunsOffset, repo.listRunsLimit)
		}
	})

	t.Run("invalid pagination rejected after ownership check", func(t *testing.T) {
		cases := []struct {
			name     string
			page     int
			pageSize int
			want     string
		}{
			{"page zero", 0, 20, "page"},
			{"page negative", -1, 20, "page"},
			{"page size zero", 1, 0, "page_size"},
			{"page size negative", 1, -5, "page_size"},
			{"page size over max", 1, 201, "page_size"},
			{"offset overflow", math.MaxInt, 200, "page"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				repo := &fakeScheduleRepo{findResult: opsScheduleFixture()}
				_, _, err := NewScheduleService(repo, &fakeScheduleStore{}, nil).Runs(ownerCtx, "s1", tc.page, tc.pageSize)
				if !errors.Is(err, domain.ErrInvalidInput) {
					t.Fatalf("Runs error = %v, want ErrInvalidInput", err)
				}
				if !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("Runs error = %q, want mention of %q", err.Error(), tc.want)
				}
				if repo.findCalls != 1 || repo.findTenant != "t1" || repo.findID != "s1" || repo.listRunsCalls != 0 {
					t.Fatalf("repo calls find=%d tenant=%q id=%q listRuns=%d, want 1/t1/s1/0", repo.findCalls, repo.findTenant, repo.findID, repo.listRunsCalls)
				}
			})
		}
	})

	t.Run("non-owner and missing schedule return not found regardless of pagination", func(t *testing.T) {
		existing := opsScheduleFixture()
		for _, pagination := range []struct {
			name     string
			page     int
			pageSize int
		}{
			{"valid pagination", 1, 20},
			{"invalid pagination", 0, 0},
			{"page too large", 1, 201},
		} {
			t.Run("non-owner "+pagination.name, func(t *testing.T) {
				repo := &fakeScheduleRepo{findResult: existing}
				_, _, err := NewScheduleService(repo, &fakeScheduleStore{}, nil).Runs(otherCtx, "s1", pagination.page, pagination.pageSize)
				if !errors.Is(err, domain.ErrNotFound) {
					t.Fatalf("Runs error = %v, want ErrNotFound", err)
				}
				if repo.findCalls != 1 || repo.listRunsCalls != 0 {
					t.Fatalf("repo calls find=%d listRuns=%d, want 1/0", repo.findCalls, repo.listRunsCalls)
				}
			})
		}

		missingRepo := &fakeScheduleRepo{}
		_, _, err := NewScheduleService(missingRepo, &fakeScheduleStore{}, nil).Runs(ownerCtx, "missing", 0, 0)
		if !errors.Is(err, domain.ErrNotFound) || missingRepo.listRunsCalls != 0 {
			t.Fatalf("Runs missing error=%v listRunsCalls=%d, want ErrNotFound/0", err, missingRepo.listRunsCalls)
		}
	})

	t.Run("find and list errors propagate", func(t *testing.T) {
		findBoom := errors.New("find failure")
		repo := &fakeScheduleRepo{findErr: findBoom}
		if _, _, err := NewScheduleService(repo, &fakeScheduleStore{}, nil).Runs(ownerCtx, "s1", 1, 20); !errors.Is(err, findBoom) {
			t.Fatalf("Runs find error = %v, want find failure", err)
		}
		if repo.listRunsCalls != 0 {
			t.Fatalf("repo.ListRuns calls = %d, want 0", repo.listRunsCalls)
		}

		listBoom := errors.New("list runs failure")
		repo2 := &fakeScheduleRepo{findResult: opsScheduleFixture(), listRunsErr: listBoom}
		if _, _, err := NewScheduleService(repo2, &fakeScheduleStore{}, nil).Runs(ownerCtx, "s1", 1, 20); !errors.Is(err, listBoom) {
			t.Fatalf("Runs list error = %v, want list runs failure", err)
		}
	})
}

func TestScheduleServiceRunForDownload(t *testing.T) {
	ownerCtx := opsActorCtx(auth.Actor{UserID: "u1", TenantID: "t1"})
	otherCtx := opsActorCtx(auth.Actor{UserID: "u2", TenantID: "t1"})
	adminCtx := opsActorCtx(auth.Actor{UserID: "root", TenantID: "t1", IsSuperAdmin: true})

	succeededRun := func(ownerID string) *domain.ReportScheduleRun {
		return &domain.ReportScheduleRun{
			ID: "r1", TenantID: "t1", ScheduleID: "s1", OwnerID: ownerID,
			ReportKey: "sales-summary", Format: "csv", Params: nil,
			Trigger: domain.TriggerManual, Status: domain.RunSucceeded,
			StorageKey: "tenant/t1/reports/s1/r1.csv",
		}
	}

	t.Run("owner loads succeeded run with storage key", func(t *testing.T) {
		run := succeededRun("u1")
		repo := &fakeScheduleRepo{findRunResult: run}
		got, err := NewScheduleService(repo, &fakeScheduleStore{}, nil).RunForDownload(ownerCtx, "r1")
		if err != nil {
			t.Fatalf("RunForDownload error = %v", err)
		}
		if repo.findRunCalls != 1 || repo.findRunTenant != "t1" || repo.findRunID != "r1" {
			t.Fatalf("FindRunByID calls=%d tenant=%q id=%q", repo.findRunCalls, repo.findRunTenant, repo.findRunID)
		}
		if got != run || got.Params == nil || len(got.Params) != 0 {
			t.Fatalf("RunForDownload = %+v, want run with non-nil empty params", got)
		}
	})

	t.Run("superadmin downloads other owner run", func(t *testing.T) {
		run := succeededRun("u2")
		repo := &fakeScheduleRepo{findRunResult: run}
		got, err := NewScheduleService(repo, &fakeScheduleStore{}, nil).RunForDownload(adminCtx, "r1")
		if err != nil {
			t.Fatalf("RunForDownload error = %v", err)
		}
		if got != run {
			t.Fatalf("RunForDownload = %+v, want other owner run", got)
		}
	})

	t.Run("non-owner gets not found", func(t *testing.T) {
		repo := &fakeScheduleRepo{findRunResult: succeededRun("u1")}
		_, err := NewScheduleService(repo, &fakeScheduleStore{}, nil).RunForDownload(otherCtx, "r1")
		if !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("RunForDownload error = %v, want ErrNotFound", err)
		}
	})

	t.Run("requires succeeded status and non-empty storage key", func(t *testing.T) {
		cases := []struct {
			name    string
			status  domain.RunStatus
			key     string
			wantErr bool
		}{
			{"pending", domain.RunPending, "k", true},
			{"running", domain.RunRunning, "k", true},
			{"failed", domain.RunFailed, "k", true},
			{"succeeded empty key", domain.RunSucceeded, "", true},
			{"succeeded blank key", domain.RunSucceeded, "   ", true},
			{"succeeded valid key", domain.RunSucceeded, "k", false},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				run := succeededRun("u1")
				run.Status = tc.status
				run.StorageKey = tc.key
				repo := &fakeScheduleRepo{findRunResult: run}
				got, err := NewScheduleService(repo, &fakeScheduleStore{}, nil).RunForDownload(ownerCtx, "r1")
				if tc.wantErr {
					if !errors.Is(err, domain.ErrNotFound) {
						t.Fatalf("RunForDownload error = %v, want ErrNotFound", err)
					}
					if got != nil {
						t.Fatalf("RunForDownload run = %+v, want nil", got)
					}
					return
				}
				if err != nil || got != run {
					t.Fatalf("RunForDownload = %+v, err=%v; want run", got, err)
				}
			})
		}
	})

	t.Run("missing and cross-tenant runs not found", func(t *testing.T) {
		repo := &fakeScheduleRepo{}
		if _, err := NewScheduleService(repo, &fakeScheduleStore{}, nil).RunForDownload(ownerCtx, "missing"); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("RunForDownload missing error = %v, want ErrNotFound", err)
		}
		crossTenant := succeededRun("u1")
		crossTenant.TenantID = "t2"
		repo2 := &fakeScheduleRepo{runs: []*domain.ReportScheduleRun{crossTenant}}
		if _, err := NewScheduleService(repo2, &fakeScheduleStore{}, nil).RunForDownload(ownerCtx, "r1"); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("RunForDownload cross tenant error = %v, want ErrNotFound", err)
		}
		if repo2.findRunTenant != "t1" {
			t.Fatalf("FindRunByID tenant = %q, want t1", repo2.findRunTenant)
		}
	})

	t.Run("repository errors propagate", func(t *testing.T) {
		boom := errors.New("find run failure")
		repo := &fakeScheduleRepo{findRunErr: boom}
		if _, err := NewScheduleService(repo, &fakeScheduleStore{}, nil).RunForDownload(ownerCtx, "r1"); !errors.Is(err, boom) {
			t.Fatalf("RunForDownload error = %v, want find run failure", err)
		}
	})
}

func TestScheduleServiceRequiresActor(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	invalidContexts := []struct {
		name string
		ctx  context.Context
	}{
		{"missing actor", context.Background()},
		{"missing tenant", opsActorCtx(auth.Actor{UserID: "u1"})},
		{"missing user", opsActorCtx(auth.Actor{TenantID: "t1"})},
		{"blank tenant", opsActorCtx(auth.Actor{UserID: "u1", TenantID: "  "})},
		{"blank user", opsActorCtx(auth.Actor{UserID: "\t", TenantID: "t1"})},
	}
	for _, tc := range invalidContexts {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeScheduleRepo{findResult: opsScheduleFixture()}
			store := &fakeScheduleStore{}
			service := NewScheduleService(repo, store, nil)
			service.now = func() time.Time { return now }

			check := func(operation string, err error) {
				t.Helper()
				if !errors.Is(err, domain.ErrInvalidInput) {
					t.Fatalf("%s error = %v, want ErrInvalidInput", operation, err)
				}
			}

			_, err := service.List(tc.ctx)
			check("List", err)
			_, err = service.Get(tc.ctx, "s1")
			check("Get", err)
			_, err = service.Create(tc.ctx, opsValidScheduleInput())
			check("Create", err)
			_, err = service.Update(tc.ctx, "s1", opsValidScheduleInput())
			check("Update", err)
			check("Delete", service.Delete(tc.ctx, "s1"))
			_, err = service.RunNow(tc.ctx, "s1")
			check("RunNow", err)
			_, _, err = service.Runs(tc.ctx, "s1", 1, 20)
			check("Runs", err)
			_, err = service.RunForDownload(tc.ctx, "r1")
			check("RunForDownload", err)

			if repo.listCalls != 0 || repo.findCalls != 0 || repo.createCalls != 0 || repo.updateCalls != 0 ||
				repo.deleteCalls != 0 || repo.createRunCalls != 0 || repo.listRunsCalls != 0 || repo.findRunCalls != 0 {
				t.Fatalf("repo called for invalid actor: list=%d find=%d create=%d update=%d delete=%d createRun=%d listRuns=%d findRun=%d",
					repo.listCalls, repo.findCalls, repo.createCalls, repo.updateCalls,
					repo.deleteCalls, repo.createRunCalls, repo.listRunsCalls, repo.findRunCalls)
			}
			if store.deleteCalls != 0 {
				t.Fatalf("store.Delete calls = %d, want 0", store.deleteCalls)
			}
		})
	}
}
