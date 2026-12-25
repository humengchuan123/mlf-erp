package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/shopspring/decimal"
)

type fakeCostPeriodRepository struct {
	listCalls  int
	listFilter scope.Filter
	listTenant string
	listYear   int
	listStatus string
	listItems  []*domain.CostPeriod
	listTotal  int
	listErr    error

	getCalls  int
	getFilter scope.Filter
	getTenant string
	getID     string
	getItem   *domain.CostPeriod
	getErr    error

	closeCalls  int
	closeFilter scope.Filter
	closeTenant string
	closeUser   string
	closeYear   int
	closeMonth  int
	closeItem   *domain.CostPeriod
	closeErr    error

	reopenCalls      int
	reopenCtx        context.Context
	reopenFilter     scope.Filter
	reopenTenant     string
	reopenID         string
	reopenUser       string
	reopenReason     string
	reopenApprovalID string
	reopenItem       *domain.CostPeriod
	reopenErr        error
}

func (f *fakeCostPeriodRepository) List(_ context.Context, filter scope.Filter, tenantID string, year int, status string) ([]*domain.CostPeriod, int, error) {
	f.listCalls++
	f.listFilter = filter
	f.listTenant = tenantID
	f.listYear = year
	f.listStatus = status
	return f.listItems, f.listTotal, f.listErr
}

func (f *fakeCostPeriodRepository) Get(_ context.Context, filter scope.Filter, tenantID, id string) (*domain.CostPeriod, error) {
	f.getCalls++
	f.getFilter = filter
	f.getTenant = tenantID
	f.getID = id
	return f.getItem, f.getErr
}

func (f *fakeCostPeriodRepository) Close(_ context.Context, filter scope.Filter, tenantID, userID string, year, month int) (*domain.CostPeriod, error) {
	f.closeCalls++
	f.closeFilter = filter
	f.closeTenant = tenantID
	f.closeUser = userID
	f.closeYear = year
	f.closeMonth = month
	return f.closeItem, f.closeErr
}

func (f *fakeCostPeriodRepository) Reopen(ctx context.Context, filter scope.Filter, tenantID, id, userID, reason, approvalRequestID string) (*domain.CostPeriod, error) {
	f.reopenCalls++
	f.reopenCtx = ctx
	f.reopenFilter = filter
	f.reopenTenant = tenantID
	f.reopenID = id
	f.reopenUser = userID
	f.reopenReason = reason
	f.reopenApprovalID = approvalRequestID
	return f.reopenItem, f.reopenErr
}

func TestCostPeriodServiceCloseValidation(t *testing.T) {
	repo := &fakeCostPeriodRepository{}
	service := NewCostPeriodService(repo)
	service.now = func() time.Time {
		return time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC)
	}

	tests := []struct {
		name  string
		year  int
		month int
	}{
		{name: "year below range", year: 1999, month: 12},
		{name: "year above range", year: 2101, month: 1},
		{name: "month below range", year: 2026, month: 0},
		{name: "month above range", year: 2026, month: 13},
		{name: "future year", year: 2027, month: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := service.Close(costTestContext(), tt.year, tt.month); !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("Close() error = %v, want ErrInvalidInput", err)
			}
		})
	}
	if repo.closeCalls != 0 {
		t.Fatalf("repo.Close() calls = %d, want 0", repo.closeCalls)
	}
}

func TestCostPeriodServiceCloseDelegation(t *testing.T) {
	repo := &fakeCostPeriodRepository{
		closeItem: &domain.CostPeriod{ID: "period-1", Year: 2026, Month: 12},
	}
	service := NewCostPeriodService(repo)
	service.now = func() time.Time {
		return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	}

	item, err := service.Close(costTestContext(), 2026, 12)
	if err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if item == nil || item.ID != "period-1" {
		t.Fatalf("Close() = %#v, want period-1", item)
	}
	if repo.closeCalls != 1 {
		t.Fatalf("repo.Close() calls = %d, want 1", repo.closeCalls)
	}
	if repo.closeTenant != "tenant-1" || repo.closeUser != "user-1" {
		t.Fatalf("Close() actor = %q/%q", repo.closeTenant, repo.closeUser)
	}
	if repo.closeYear != 2026 || repo.closeMonth != 12 {
		t.Fatalf("Close() period = %d/%d", repo.closeYear, repo.closeMonth)
	}
	if repo.closeFilter.TenantID != "tenant-1" || repo.closeFilter.OrgID != "org-1" {
		t.Fatalf("Close() filter = %#v", repo.closeFilter)
	}
}

func TestCostPeriodServiceCloseRepositoryError(t *testing.T) {
	wantErr := errors.New("boom")
	repo := &fakeCostPeriodRepository{closeErr: wantErr}
	service := NewCostPeriodService(repo)
	service.now = func() time.Time {
		return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	}

	if _, err := service.Close(costTestContext(), 2026, 12); !errors.Is(err, wantErr) {
		t.Fatalf("Close() error = %v, want %v", err, wantErr)
	}
}

func TestCostPeriodServiceReopenValidation(t *testing.T) {
	repo := &fakeCostPeriodRepository{}
	service := NewCostPeriodService(repo)

	tests := []struct {
		name   string
		id     string
		reason string
		want   error
	}{
		{name: "missing id", id: " ", reason: "fix", want: domain.ErrInvalidInput},
		{name: "missing reason", id: "period-1", reason: "", want: domain.ErrReasonRequired},
		{name: "blank reason", id: "period-1", reason: "   ", want: domain.ErrReasonRequired},
		{name: "long reason", id: "period-1", reason: strings.Repeat("x", maxReasonLength+1), want: domain.ErrInvalidInput},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := service.Reopen(costTestContext(), tt.id, tt.reason); !errors.Is(err, tt.want) {
				t.Fatalf("Reopen() error = %v, want %v", err, tt.want)
			}
		})
	}
	if repo.reopenCalls != 0 {
		t.Fatalf("repo.Reopen() calls = %d, want 0", repo.reopenCalls)
	}
}

func TestCostPeriodServiceReopenDelegation(t *testing.T) {
	repo := &fakeCostPeriodRepository{
		reopenItem: &domain.CostPeriod{ID: "period-1", Status: domain.CostPeriodStatusOpen},
	}
	service := NewCostPeriodService(repo)

	item, err := service.Reopen(costTestContext(), " period-1 ", "  fix snapshot  ")
	if err != nil {
		t.Fatalf("Reopen() error = %v", err)
	}
	if item == nil || item.ID != "period-1" {
		t.Fatalf("Reopen() = %#v", item)
	}
	if repo.reopenCalls != 1 {
		t.Fatalf("repo.Reopen() calls = %d, want 1", repo.reopenCalls)
	}
	if repo.reopenID != "period-1" || repo.reopenUser != "user-1" || repo.reopenReason != "fix snapshot" {
		t.Fatalf("Reopen() args = %q/%q/%q", repo.reopenID, repo.reopenUser, repo.reopenReason)
	}
	if repo.reopenApprovalID != "" {
		t.Fatalf("legacy Reopen() approval request ID = %q, want empty", repo.reopenApprovalID)
	}
}

func TestCostPeriodServiceListAndGet(t *testing.T) {
	repo := &fakeCostPeriodRepository{
		listItems: []*domain.CostPeriod{{ID: "period-1"}},
		listTotal: 1,
		getItem:   &domain.CostPeriod{ID: "period-1"},
	}
	service := NewCostPeriodService(repo)

	items, total, err := service.List(costTestContext(), 2026, "closed")
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(items) != 1 || total != 1 {
		t.Fatalf("List() = %d items/%d total", len(items), total)
	}
	if repo.listTenant != "tenant-1" || repo.listYear != 2026 || repo.listStatus != "closed" {
		t.Fatalf("List() args = %q/%d/%q", repo.listTenant, repo.listYear, repo.listStatus)
	}

	item, err := service.Get(costTestContext(), "period-1")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if item == nil || item.ID != "period-1" {
		t.Fatalf("Get() = %#v", item)
	}
	if repo.getTenant != "tenant-1" || repo.getID != "period-1" {
		t.Fatalf("Get() args = %q/%q", repo.getTenant, repo.getID)
	}
}

func TestCostPeriodServiceListValidation(t *testing.T) {
	repo := &fakeCostPeriodRepository{}
	service := NewCostPeriodService(repo)

	tests := []struct {
		name   string
		year   int
		status string
	}{
		{name: "year below range", year: 1999},
		{name: "year above range", year: 2101},
		{name: "invalid status", year: 2026, status: "pending"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, _, err := service.List(costTestContext(), tt.year, tt.status); !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("List() error = %v, want ErrInvalidInput", err)
			}
		})
	}
	if repo.listCalls != 0 {
		t.Fatalf("repo.List() calls = %d, want 0", repo.listCalls)
	}

	if _, err := service.Get(costTestContext(), " "); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("Get() error = %v, want ErrInvalidInput", err)
	}
}

func TestCostPeriodServiceRequiresTenantAndActor(t *testing.T) {
	repo := &fakeCostPeriodRepository{}
	service := NewCostPeriodService(repo)
	ctx := context.Background()

	if _, _, err := service.List(ctx, 0, ""); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("List() error = %v, want ErrInvalidInput", err)
	}
	if _, err := service.Get(ctx, "period-1"); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("Get() error = %v, want ErrInvalidInput", err)
	}
	if _, err := service.Close(ctx, 2026, 1); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("Close() error = %v, want ErrInvalidInput", err)
	}
	if _, err := service.Reopen(ctx, "period-1", "fix"); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("Reopen() error = %v, want ErrInvalidInput", err)
	}
	if repo.listCalls != 0 || repo.getCalls != 0 || repo.closeCalls != 0 || repo.reopenCalls != 0 {
		t.Fatalf("repository called without tenant/actor")
	}
}

func TestPeriodTotals(t *testing.T) {
	lines := []*domain.CostPeriodLine{
		{
			OpeningValue:    decimal.RequireFromString("100.1234"),
			InboundValue:    decimal.RequireFromString("20.5000"),
			OutboundValue:   decimal.RequireFromString("10.2500"),
			AdjustmentValue: decimal.RequireFromString("1.5000"),
			ClosingValue:    decimal.RequireFromString("111.8734"),
			COGSAmount:      decimal.RequireFromString("7.2500"),
		},
		nil,
		{
			OpeningValue:    decimal.RequireFromString("0.0001"),
			InboundValue:    decimal.RequireFromString("3.0000"),
			OutboundValue:   decimal.RequireFromString("1.0000"),
			AdjustmentValue: decimal.RequireFromString("-0.5000"),
			ClosingValue:    decimal.RequireFromString("1.5001"),
			COGSAmount:      decimal.RequireFromString("0.2500"),
		},
	}

	opening, inbound, outbound, adjustment, closing, cogs := domain.PeriodTotals(lines)
	for name, got := range map[string]decimal.Decimal{
		"opening":    opening,
		"inbound":    inbound,
		"outbound":   outbound,
		"adjustment": adjustment,
		"closing":    closing,
		"cogs":       cogs,
	} {
		var want decimal.Decimal
		switch name {
		case "opening":
			want = decimal.RequireFromString("100.1235")
		case "inbound":
			want = decimal.RequireFromString("23.5000")
		case "outbound":
			want = decimal.RequireFromString("11.2500")
		case "adjustment":
			want = decimal.RequireFromString("1.0000")
		case "closing":
			want = decimal.RequireFromString("113.3735")
		case "cogs":
			want = decimal.RequireFromString("7.5000")
		}
		if !got.Equal(want) {
			t.Fatalf("PeriodTotals() %s = %s, want %s", name, got, want)
		}
	}
}
