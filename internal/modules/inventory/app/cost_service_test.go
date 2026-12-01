package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/mlf-erp/mlf-erp/internal/platform/tenant"
	"github.com/shopspring/decimal"
)

type fakeCostRepository struct {
	createCalls      int
	createFilter     scope.Filter
	createTenantID   string
	createUserID     string
	createAdjustment *domain.CostAdjustment
	createVoucher    string
	createHook       func(*domain.CostAdjustment)
	createErr        error

	getCalls    int
	getFilter   scope.Filter
	getTenantID string
	getID       string
	getResult   *domain.CostAdjustment
	getErr      error

	listCalls    int
	listFilter   scope.Filter
	listTenantID string
	listDateFrom time.Time
	listDateTo   time.Time
	listKeyword  string
	listOffset   int
	listLimit    int
	listResult   []*domain.CostAdjustment
	listTotal    int
	listErr      error

	valuationCalls       int
	valuationFilter      scope.Filter
	valuationTenantID    string
	valuationWarehouseID string
	valuationMaterialID  string
	valuationKeyword     string
	valuationOffset      int
	valuationLimit       int
	valuationResult      []*domain.ValuationRow
	valuationTotal       int
	valuationTotalValue  decimal.Decimal
	valuationErr         error

	cogsCalls       int
	cogsFilter      scope.Filter
	cogsTenantID    string
	cogsDateFrom    time.Time
	cogsDateTo      time.Time
	cogsWarehouseID string
	cogsMaterialID  string
	cogsKeyword     string
	cogsOffset      int
	cogsLimit       int
	cogsResult      []*domain.COGSRow
	cogsTotal       int
	cogsTotalCost   decimal.Decimal
	cogsErr         error

	reconciliationCalls    int
	reconciliationFilter   scope.Filter
	reconciliationTenantID string
	reconciliationAsOf     time.Time
	reconciliationResult   *domain.Reconciliation
	reconciliationErr      error
}

func (f *fakeCostRepository) CreateCostAdjustment(_ context.Context, filter scope.Filter, tenantID, userID string, adjustment *domain.CostAdjustment, voucherCode string) error {
	f.createCalls++
	f.createFilter = filter
	f.createTenantID = tenantID
	f.createUserID = userID
	f.createAdjustment = adjustment
	f.createVoucher = voucherCode
	if f.createHook != nil {
		f.createHook(adjustment)
	}
	return f.createErr
}

func (f *fakeCostRepository) GetCostAdjustment(_ context.Context, filter scope.Filter, tenantID, id string) (*domain.CostAdjustment, error) {
	f.getCalls++
	f.getFilter = filter
	f.getTenantID = tenantID
	f.getID = id
	return f.getResult, f.getErr
}

func (f *fakeCostRepository) ListCostAdjustments(_ context.Context, filter scope.Filter, tenantID string, dateFrom, dateTo time.Time, keyword string, offset, limit int) ([]*domain.CostAdjustment, int, error) {
	f.listCalls++
	f.listFilter = filter
	f.listTenantID = tenantID
	f.listDateFrom = dateFrom
	f.listDateTo = dateTo
	f.listKeyword = keyword
	f.listOffset = offset
	f.listLimit = limit
	return f.listResult, f.listTotal, f.listErr
}

func (f *fakeCostRepository) ListValuation(_ context.Context, filter scope.Filter, tenantID, warehouseID, materialID, keyword string, offset, limit int) ([]*domain.ValuationRow, int, decimal.Decimal, error) {
	f.valuationCalls++
	f.valuationFilter = filter
	f.valuationTenantID = tenantID
	f.valuationWarehouseID = warehouseID
	f.valuationMaterialID = materialID
	f.valuationKeyword = keyword
	f.valuationOffset = offset
	f.valuationLimit = limit
	return f.valuationResult, f.valuationTotal, f.valuationTotalValue, f.valuationErr
}

func (f *fakeCostRepository) ListCOGS(_ context.Context, filter scope.Filter, tenantID string, dateFrom, dateTo time.Time, warehouseID, materialID, keyword string, offset, limit int) ([]*domain.COGSRow, int, decimal.Decimal, error) {
	f.cogsCalls++
	f.cogsFilter = filter
	f.cogsTenantID = tenantID
	f.cogsDateFrom = dateFrom
	f.cogsDateTo = dateTo
	f.cogsWarehouseID = warehouseID
	f.cogsMaterialID = materialID
	f.cogsKeyword = keyword
	f.cogsOffset = offset
	f.cogsLimit = limit
	return f.cogsResult, f.cogsTotal, f.cogsTotalCost, f.cogsErr
}

func (f *fakeCostRepository) Reconciliation(_ context.Context, filter scope.Filter, tenantID string, asOf time.Time) (*domain.Reconciliation, error) {
	f.reconciliationCalls++
	f.reconciliationFilter = filter
	f.reconciliationTenantID = tenantID
	f.reconciliationAsOf = asOf
	return f.reconciliationResult, f.reconciliationErr
}

type fakeCodeSequence struct {
	entities   []string
	tenantIDs  []string
	codes      map[string]string
	failEntity string
	err        error
}

func (f *fakeCodeSequence) Next(_ context.Context, tenantID, entity string) (string, error) {
	f.entities = append(f.entities, entity)
	f.tenantIDs = append(f.tenantIDs, tenantID)
	if f.failEntity == entity && f.err != nil {
		return "", f.err
	}
	return f.codes[entity], nil
}

func costTestContext() context.Context {
	ctx := tenant.With(context.Background(), tenant.Info{ID: "tenant-1", OrgID: "org-1"})
	return auth.WithActor(ctx, auth.Actor{
		UserID:    "user-1",
		TenantID:  "tenant-1",
		OrgID:     "org-1",
		DataScope: "all",
	})
}

func costTestDate() time.Time {
	return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
}

func validCostLine() domain.CostAdjustmentLineInput {
	return domain.CostAdjustmentLineInput{
		WarehouseID: "wh-1",
		MaterialID:  "mat-1",
		NewAvgCost:  decimal.RequireFromString("123.456789"),
	}
}

func TestCostServiceCreateValidation(t *testing.T) {
	tests := []struct {
		name    string
		input   domain.CostAdjustmentInput
		wantErr error
	}{
		{
			name: "reason required",
			input: domain.CostAdjustmentInput{
				AdjustmentDate: costTestDate(),
				Reason:         "   ",
				Lines:          []domain.CostAdjustmentLineInput{validCostLine()},
			},
			wantErr: domain.ErrReasonRequired,
		},
		{
			name: "zero date",
			input: domain.CostAdjustmentInput{
				Reason: "fix cost",
				Lines:  []domain.CostAdjustmentLineInput{validCostLine()},
			},
			wantErr: domain.ErrAdjustmentInvalid,
		},
		{
			name: "empty lines",
			input: domain.CostAdjustmentInput{
				AdjustmentDate: costTestDate(),
				Reason:         "fix cost",
			},
			wantErr: domain.ErrAdjustmentInvalid,
		},
		{
			name: "empty warehouse",
			input: domain.CostAdjustmentInput{
				AdjustmentDate: costTestDate(),
				Reason:         "fix cost",
				Lines: []domain.CostAdjustmentLineInput{{
					MaterialID: "mat-1",
					NewAvgCost: decimal.NewFromInt(10),
				}},
			},
			wantErr: domain.ErrLineInvalid,
		},
		{
			name: "empty material",
			input: domain.CostAdjustmentInput{
				AdjustmentDate: costTestDate(),
				Reason:         "fix cost",
				Lines: []domain.CostAdjustmentLineInput{{
					WarehouseID: "wh-1",
					NewAvgCost:  decimal.NewFromInt(10),
				}},
			},
			wantErr: domain.ErrLineInvalid,
		},
		{
			name: "negative new average cost",
			input: domain.CostAdjustmentInput{
				AdjustmentDate: costTestDate(),
				Reason:         "fix cost",
				Lines: []domain.CostAdjustmentLineInput{{
					WarehouseID: "wh-1",
					MaterialID:  "mat-1",
					NewAvgCost:  decimal.NewFromInt(-1),
				}},
			},
			wantErr: domain.ErrLineInvalid,
		},
		{
			name: "new average cost exceeds six decimals",
			input: domain.CostAdjustmentInput{
				AdjustmentDate: costTestDate(),
				Reason:         "fix cost",
				Lines: []domain.CostAdjustmentLineInput{{
					WarehouseID: "wh-1",
					MaterialID:  "mat-1",
					NewAvgCost:  decimal.RequireFromString("1.1234567"),
				}},
			},
			wantErr: domain.ErrLineInvalid,
		},
		{
			name: "duplicate warehouse and material",
			input: domain.CostAdjustmentInput{
				AdjustmentDate: costTestDate(),
				Reason:         "fix cost",
				Lines: []domain.CostAdjustmentLineInput{
					validCostLine(),
					{
						WarehouseID: "wh-1",
						MaterialID:  "mat-1",
						NewAvgCost:  decimal.NewFromInt(99),
					},
				},
			},
			wantErr: domain.ErrDuplicateLine,
		},
		{
			name: "duplicate after whitespace trim",
			input: domain.CostAdjustmentInput{
				AdjustmentDate: costTestDate(),
				Reason:         "fix cost",
				Lines: []domain.CostAdjustmentLineInput{
					{
						WarehouseID: "wh-1",
						MaterialID:  "mat-1",
						NewAvgCost:  decimal.NewFromInt(10),
					},
					{
						WarehouseID: " wh-1",
						MaterialID:  " mat-1 ",
						NewAvgCost:  decimal.NewFromInt(20),
					},
				},
			},
			wantErr: domain.ErrDuplicateLine,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &fakeCostRepository{}
			codes := &fakeCodeSequence{codes: map[string]string{}}
			service := NewCostService(repo, codes)

			adjustment, err := service.Create(costTestContext(), tt.input)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Create() error = %v, want %v", err, tt.wantErr)
			}
			if adjustment != nil {
				t.Fatalf("Create() adjustment = %+v, want nil", adjustment)
			}
			if repo.createCalls != 0 {
				t.Fatalf("CreateCostAdjustment() calls = %d, want 0", repo.createCalls)
			}
			if len(codes.entities) != 0 {
				t.Fatalf("code generator calls = %v, want none", codes.entities)
			}
		})
	}
}

func TestCostServiceCreateRequiresActor(t *testing.T) {
	tests := []struct {
		name string
		ctx  context.Context
	}{
		{name: "no tenant or actor", ctx: context.Background()},
		{name: "tenant without actor", ctx: tenant.With(context.Background(), tenant.Info{ID: "tenant-1", OrgID: "org-1"})},
		{name: "actor without tenant", ctx: auth.WithActor(context.Background(), auth.Actor{UserID: "user-1", TenantID: "tenant-1", OrgID: "org-1"})},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &fakeCostRepository{}
			codes := &fakeCodeSequence{codes: map[string]string{
				"cost_adjustment": "CA-1",
				"gl_voucher":      "GL-1",
			}}
			service := NewCostService(repo, codes)

			adjustment, err := service.Create(tt.ctx, domain.CostAdjustmentInput{
				AdjustmentDate: costTestDate(),
				Reason:         "fix cost",
				Lines: []domain.CostAdjustmentLineInput{{
					WarehouseID: "wh-1",
					MaterialID:  "mat-1",
					NewAvgCost:  decimal.RequireFromString("1.123456"),
				}},
			})
			if !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("Create() error = %v, want ErrInvalidInput", err)
			}
			if adjustment != nil {
				t.Fatalf("Create() adjustment = %+v, want nil", adjustment)
			}
			if repo.createCalls != 0 {
				t.Fatalf("CreateCostAdjustment() calls = %d, want 0", repo.createCalls)
			}
			if len(codes.entities) != 0 {
				t.Fatalf("code generator calls = %v, want none", codes.entities)
			}
		})
	}
}

func TestCostServiceCreate(t *testing.T) {
	hydratedAt := time.Date(2026, 12, 1, 12, 34, 56, 0, time.UTC)
	repo := &fakeCostRepository{}
	repo.createHook = func(adjustment *domain.CostAdjustment) {
		adjustment.TotalAmount = decimal.RequireFromString("12.5000")
		adjustment.CreatedAt = hydratedAt
		for _, line := range adjustment.Lines {
			line.ID = fmt.Sprintf("line-%d", line.LineNo)
			line.TenantID = "tenant-1"
			line.AdjustmentID = adjustment.ID
			line.OnHand = decimal.NewFromInt(10)
			line.OldAvgCost = decimal.NewFromInt(100)
			line.OldValue = decimal.NewFromInt(1000)
			line.NewValue = decimal.RequireFromString("1006.2500")
			line.Amount = decimal.RequireFromString("6.2500")
			line.CreatedAt = hydratedAt
		}
	}
	codes := &fakeCodeSequence{codes: map[string]string{
		"cost_adjustment": "CA-20261201-0001",
		"gl_voucher":      "GL-20261201-0001",
	}}
	service := NewCostService(repo, codes)
	inputDate := time.Date(2026, 12, 1, 15, 30, 0, 0, time.UTC)
	wantDate := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	input := domain.CostAdjustmentInput{
		AdjustmentDate: inputDate,
		Reason:         "  fix cost  ",
		Lines: []domain.CostAdjustmentLineInput{
			{
				WarehouseID: " wh-1 ",
				MaterialID:  " mat-1 ",
				NewAvgCost:  decimal.RequireFromString("123.456789"),
				Remark:      "  adjust to latest purchase  ",
			},
			{
				WarehouseID: "wh-2",
				MaterialID:  "mat-2",
				NewAvgCost:  decimal.Zero,
			},
		},
	}

	got, err := service.Create(costTestContext(), input)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	adjustment := repo.createAdjustment
	if got != adjustment {
		t.Fatalf("Create() = %+v, want the repository-mutated adjustment %+v", got, adjustment)
	}
	if adjustment == nil {
		t.Fatal("CreateCostAdjustment() adjustment is nil")
	}
	if !adjustment.TotalAmount.Equal(decimal.RequireFromString("12.5000")) {
		t.Fatalf("TotalAmount = %s, want repository mutation 12.5000", adjustment.TotalAmount)
	}
	if !adjustment.CreatedAt.Equal(hydratedAt) {
		t.Fatalf("CreatedAt = %v, want repository hydration %v", adjustment.CreatedAt, hydratedAt)
	}
	if adjustment.LineCount != 2 {
		t.Fatalf("LineCount = %d, want 2", adjustment.LineCount)
	}
	if adjustment.VoucherCode != "GL-20261201-0001" {
		t.Fatalf("VoucherCode = %q, want GL-20261201-0001 to survive Create", adjustment.VoucherCode)
	}
	if adjustment.Lines[0].ID != "line-1" {
		t.Fatalf("first line ID = %q, want repository mutation line-1", adjustment.Lines[0].ID)
	}

	if repo.createCalls != 1 {
		t.Fatalf("CreateCostAdjustment() calls = %d, want 1", repo.createCalls)
	}
	if adjustment.ID == "" {
		t.Fatal("adjustment ID is empty")
	}
	if adjustment.TenantID != "tenant-1" {
		t.Fatalf("TenantID = %q, want tenant-1", adjustment.TenantID)
	}
	if adjustment.OrgID != "org-1" {
		t.Fatalf("OrgID = %q, want org-1", adjustment.OrgID)
	}
	if adjustment.Code != "CA-20261201-0001" {
		t.Fatalf("Code = %q, want CA-20261201-0001", adjustment.Code)
	}
	if !adjustment.AdjustmentDate.Equal(wantDate) {
		t.Fatalf("AdjustmentDate = %v, want %v", adjustment.AdjustmentDate, wantDate)
	}
	if adjustment.Reason != "fix cost" {
		t.Fatalf("Reason = %q, want trimmed reason", adjustment.Reason)
	}
	if adjustment.CreatedBy != "user-1" {
		t.Fatalf("CreatedBy = %q, want user-1", adjustment.CreatedBy)
	}
	if len(adjustment.Lines) != 2 {
		t.Fatalf("Lines = %d, want 2", len(adjustment.Lines))
	}
	for i, line := range adjustment.Lines {
		if line.LineNo != i+1 {
			t.Fatalf("line %d LineNo = %d, want %d", i, line.LineNo, i+1)
		}
		if line.ID != fmt.Sprintf("line-%d", i+1) {
			t.Fatalf("line %d ID = %q, want hydrated line-%d", i, line.ID, i+1)
		}
		if line.TenantID != "tenant-1" || line.AdjustmentID != adjustment.ID {
			t.Fatalf("line %d tenant/adjustment = %q/%q, want tenant-1/%s", i, line.TenantID, line.AdjustmentID, adjustment.ID)
		}
		if !line.OnHand.Equal(decimal.NewFromInt(10)) || !line.OldAvgCost.Equal(decimal.NewFromInt(100)) || !line.OldValue.Equal(decimal.NewFromInt(1000)) {
			t.Fatalf("line %d snapshots not hydrated: %+v", i, line)
		}
		if !line.NewValue.Equal(decimal.RequireFromString("1006.2500")) || !line.Amount.Equal(decimal.RequireFromString("6.2500")) {
			t.Fatalf("line %d values not hydrated: %+v", i, line)
		}
		if !line.CreatedAt.Equal(hydratedAt) {
			t.Fatalf("line %d CreatedAt = %v, want %v", i, line.CreatedAt, hydratedAt)
		}
	}
	first := adjustment.Lines[0]
	if first.WarehouseID != "wh-1" || first.MaterialID != "mat-1" {
		t.Fatalf("first line warehouse/material = %q/%q, want wh-1/mat-1", first.WarehouseID, first.MaterialID)
	}
	if !first.NewAvgCost.Equal(decimal.RequireFromString("123.456789")) {
		t.Fatalf("first line NewAvgCost = %s, want 123.456789", first.NewAvgCost)
	}
	if first.Remark != "adjust to latest purchase" {
		t.Fatalf("first line Remark = %q, want trimmed remark", first.Remark)
	}
	if second := adjustment.Lines[1]; second.WarehouseID != "wh-2" || second.MaterialID != "mat-2" || !second.NewAvgCost.IsZero() {
		t.Fatalf("second line = %+v, want wh-2/mat-2 with zero cost", second)
	}

	if repo.createTenantID != "tenant-1" || repo.createUserID != "user-1" {
		t.Fatalf("CreateCostAdjustment() tenant/user = %q/%q, want tenant-1/user-1", repo.createTenantID, repo.createUserID)
	}
	if repo.createVoucher != "GL-20261201-0001" {
		t.Fatalf("voucher code = %q, want GL-20261201-0001", repo.createVoucher)
	}
	if repo.createFilter.TenantID != "tenant-1" || repo.createFilter.DataScope != "all" || repo.createFilter.UserID != "user-1" {
		t.Fatalf("create filter = %+v, want tenant-1/all/user-1", repo.createFilter)
	}

	if len(codes.entities) != 2 || codes.entities[0] != "cost_adjustment" || codes.entities[1] != "gl_voucher" {
		t.Fatalf("code entities = %v, want [cost_adjustment gl_voucher]", codes.entities)
	}
	for _, tenantID := range codes.tenantIDs {
		if tenantID != "tenant-1" {
			t.Fatalf("code generator tenant = %q, want tenant-1", tenantID)
		}
	}

	if repo.getCalls != 0 {
		t.Fatalf("GetCostAdjustment() calls = %d, want 0", repo.getCalls)
	}
}

func TestCostServiceCreateEnforcesAdjustmentDateNotFuture(t *testing.T) {
	fixedNow := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	today := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	tomorrow := today.AddDate(0, 0, 1)
	past := today.AddDate(0, 0, -1)

	newService := func(repo *fakeCostRepository, codes *fakeCodeSequence) *CostService {
		service := NewCostService(repo, codes)
		service.now = func() time.Time { return fixedNow }
		return service
	}

	t.Run("future date rejected", func(t *testing.T) {
		repo := &fakeCostRepository{}
		codes := &fakeCodeSequence{codes: map[string]string{
			"cost_adjustment": "CA-1",
			"gl_voucher":      "GL-1",
		}}
		service := newService(repo, codes)

		adjustment, err := service.Create(costTestContext(), domain.CostAdjustmentInput{
			AdjustmentDate: tomorrow.Add(15 * time.Hour),
			Reason:         "fix cost",
			Lines:          []domain.CostAdjustmentLineInput{validCostLine()},
		})
		if !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("Create() error = %v, want ErrInvalidInput", err)
		}
		if adjustment != nil {
			t.Fatalf("Create() adjustment = %+v, want nil", adjustment)
		}
		if repo.createCalls != 0 {
			t.Fatalf("CreateCostAdjustment() calls = %d, want 0", repo.createCalls)
		}
		if len(codes.entities) != 0 {
			t.Fatalf("code generator calls = %v, want none", codes.entities)
		}
	})

	tests := []struct {
		name      string
		inputDate time.Time
		wantDate  time.Time
	}{
		{name: "today accepted", inputDate: today.Add(15 * time.Hour), wantDate: today},
		{name: "past accepted", inputDate: past.Add(9 * time.Hour), wantDate: past},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &fakeCostRepository{}
			codes := &fakeCodeSequence{codes: map[string]string{
				"cost_adjustment": "CA-1",
				"gl_voucher":      "GL-1",
			}}
			service := newService(repo, codes)

			adjustment, err := service.Create(costTestContext(), domain.CostAdjustmentInput{
				AdjustmentDate: tt.inputDate,
				Reason:         "fix cost",
				Lines:          []domain.CostAdjustmentLineInput{validCostLine()},
			})
			if err != nil {
				t.Fatalf("Create() error = %v", err)
			}
			if adjustment == nil || repo.createAdjustment == nil {
				t.Fatal("Create() adjustment is nil")
			}
			if repo.createCalls != 1 {
				t.Fatalf("CreateCostAdjustment() calls = %d, want 1", repo.createCalls)
			}
			if !adjustment.AdjustmentDate.Equal(tt.wantDate) {
				t.Fatalf("AdjustmentDate = %v, want %v", adjustment.AdjustmentDate, tt.wantDate)
			}
			if len(codes.entities) != 2 {
				t.Fatalf("code generator calls = %v, want 2", codes.entities)
			}
		})
	}
}

func TestCostServiceCreateCodeGeneratorError(t *testing.T) {
	boom := errors.New("code generator failed")
	tests := []struct {
		name       string
		failEntity string
		wantCalls  []string
	}{
		{name: "adjustment code", failEntity: "cost_adjustment", wantCalls: []string{"cost_adjustment"}},
		{name: "voucher code", failEntity: "gl_voucher", wantCalls: []string{"cost_adjustment", "gl_voucher"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &fakeCostRepository{}
			codes := &fakeCodeSequence{
				codes:      map[string]string{"cost_adjustment": "CA-1", "gl_voucher": "GL-1"},
				failEntity: tt.failEntity,
				err:        boom,
			}
			service := NewCostService(repo, codes)

			adjustment, err := service.Create(costTestContext(), domain.CostAdjustmentInput{
				AdjustmentDate: costTestDate(),
				Reason:         "fix cost",
				Lines:          []domain.CostAdjustmentLineInput{validCostLine()},
			})
			if !errors.Is(err, boom) {
				t.Fatalf("Create() error = %v, want %v", err, boom)
			}
			if adjustment != nil {
				t.Fatalf("Create() adjustment = %+v, want nil", adjustment)
			}
			if repo.createCalls != 0 {
				t.Fatalf("CreateCostAdjustment() calls = %d, want 0", repo.createCalls)
			}
			if len(codes.entities) != len(tt.wantCalls) {
				t.Fatalf("code entities = %v, want %v", codes.entities, tt.wantCalls)
			}
			for i, entity := range tt.wantCalls {
				if codes.entities[i] != entity {
					t.Fatalf("code entities = %v, want %v", codes.entities, tt.wantCalls)
				}
			}
		})
	}
}

func TestCostServiceCreateRepositoryError(t *testing.T) {
	boom := errors.New("repository failed")
	repo := &fakeCostRepository{createErr: boom}
	codes := &fakeCodeSequence{codes: map[string]string{
		"cost_adjustment": "CA-1",
		"gl_voucher":      "GL-1",
	}}
	service := NewCostService(repo, codes)

	adjustment, err := service.Create(costTestContext(), domain.CostAdjustmentInput{
		AdjustmentDate: costTestDate(),
		Reason:         "fix cost",
		Lines:          []domain.CostAdjustmentLineInput{validCostLine()},
	})
	if !errors.Is(err, boom) {
		t.Fatalf("Create() error = %v, want %v", err, boom)
	}
	if adjustment != nil {
		t.Fatalf("Create() adjustment = %+v, want nil", adjustment)
	}
	if repo.getCalls != 0 {
		t.Fatalf("GetCostAdjustment() calls = %d, want 0", repo.getCalls)
	}
}

func TestCostServiceCreatePayloadBounds(t *testing.T) {
	tooManyLines := make([]domain.CostAdjustmentLineInput, 101)
	for i := range tooManyLines {
		tooManyLines[i] = domain.CostAdjustmentLineInput{
			WarehouseID: fmt.Sprintf("wh-%d", i),
			MaterialID:  "mat-1",
			NewAvgCost:  decimal.NewFromInt(10),
		}
	}

	tests := []struct {
		name  string
		input domain.CostAdjustmentInput
	}{
		{
			name: "reason exceeds 500 characters",
			input: domain.CostAdjustmentInput{
				AdjustmentDate: costTestDate(),
				Reason:         strings.Repeat("a", 501),
				Lines:          []domain.CostAdjustmentLineInput{validCostLine()},
			},
		},
		{
			name: "more than 100 lines",
			input: domain.CostAdjustmentInput{
				AdjustmentDate: costTestDate(),
				Reason:         "fix cost",
				Lines:          tooManyLines,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &fakeCostRepository{}
			codes := &fakeCodeSequence{codes: map[string]string{}}
			service := NewCostService(repo, codes)

			adjustment, err := service.Create(costTestContext(), tt.input)
			if !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("Create() error = %v, want ErrInvalidInput", err)
			}
			if adjustment != nil {
				t.Fatalf("Create() adjustment = %+v, want nil", adjustment)
			}
			if repo.createCalls != 0 {
				t.Fatalf("CreateCostAdjustment() calls = %d, want 0", repo.createCalls)
			}
			if len(codes.entities) != 0 {
				t.Fatalf("code generator calls = %v, want none", codes.entities)
			}
		})
	}
}

func TestCostServiceReadsRequireTenant(t *testing.T) {
	repo := &fakeCostRepository{}
	service := NewCostService(repo, &fakeCodeSequence{})
	ctx := context.Background()

	tests := []struct {
		name string
		call func() error
	}{
		{
			name: "get",
			call: func() error {
				_, err := service.Get(ctx, "adj-1")
				return err
			},
		},
		{
			name: "list",
			call: func() error {
				_, _, err := service.List(ctx, time.Time{}, time.Time{}, "", 1, 20)
				return err
			},
		},
		{
			name: "valuation",
			call: func() error {
				_, _, _, err := service.Valuation(ctx, "", "", "", 1, 20)
				return err
			},
		},
		{
			name: "cogs",
			call: func() error {
				_, _, _, err := service.COGS(ctx, time.Time{}, time.Time{}, "", "", "", 1, 20)
				return err
			},
		},
		{
			name: "reconciliation",
			call: func() error {
				_, err := service.Reconciliation(ctx)
				return err
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(); !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("call error = %v, want ErrInvalidInput", err)
			}
		})
	}

	if repo.getCalls != 0 || repo.listCalls != 0 || repo.valuationCalls != 0 || repo.cogsCalls != 0 || repo.reconciliationCalls != 0 {
		t.Fatalf("repository called without tenant: get=%d list=%d valuation=%d cogs=%d reconciliation=%d",
			repo.getCalls, repo.listCalls, repo.valuationCalls, repo.cogsCalls, repo.reconciliationCalls)
	}
}

func TestCostServiceGet(t *testing.T) {
	t.Run("empty id", func(t *testing.T) {
		repo := &fakeCostRepository{}
		service := NewCostService(repo, &fakeCodeSequence{})

		for _, id := range []string{"", "   "} {
			adjustment, err := service.Get(costTestContext(), id)
			if !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("Get(%q) error = %v, want ErrInvalidInput", id, err)
			}
			if adjustment != nil {
				t.Fatalf("Get(%q) = %+v, want nil", id, adjustment)
			}
		}
		if repo.getCalls != 0 {
			t.Fatalf("GetCostAdjustment() calls = %d, want 0", repo.getCalls)
		}
	})

	t.Run("delegates", func(t *testing.T) {
		detail := &domain.CostAdjustment{ID: "adj-1"}
		repo := &fakeCostRepository{getResult: detail}
		service := NewCostService(repo, &fakeCodeSequence{})

		got, err := service.Get(costTestContext(), "adj-1")
		if err != nil {
			t.Fatalf("Get() error = %v", err)
		}
		if got != detail {
			t.Fatalf("Get() = %+v, want %+v", got, detail)
		}
		if repo.getID != "adj-1" || repo.getTenantID != "tenant-1" {
			t.Fatalf("GetCostAdjustment() id/tenant = %q/%q, want adj-1/tenant-1", repo.getID, repo.getTenantID)
		}
		if repo.getFilter.TenantID != "tenant-1" || repo.getFilter.DataScope != "all" {
			t.Fatalf("get filter = %+v, want tenant-1/all", repo.getFilter)
		}
	})

	t.Run("repository error", func(t *testing.T) {
		boom := errors.New("lookup failed")
		repo := &fakeCostRepository{getErr: boom}
		service := NewCostService(repo, &fakeCodeSequence{})

		adjustment, err := service.Get(costTestContext(), "adj-1")
		if !errors.Is(err, boom) {
			t.Fatalf("Get() error = %v, want %v", err, boom)
		}
		if adjustment != nil {
			t.Fatalf("Get() = %+v, want nil", adjustment)
		}
	})
}

func TestCostServiceList(t *testing.T) {
	dateFrom := costTestDate()
	dateTo := dateFrom.AddDate(0, 0, 7)
	tests := []struct {
		name       string
		page       int
		pageSize   int
		wantOffset int
		wantLimit  int
	}{
		{name: "defaults", page: 0, pageSize: 0, wantOffset: 0, wantLimit: 20},
		{name: "second page", page: 2, pageSize: 50, wantOffset: 50, wantLimit: 50},
		{name: "negative page and capped size", page: -1, pageSize: 500, wantOffset: 0, wantLimit: 200},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := []*domain.CostAdjustment{{ID: "adj-1"}}
			repo := &fakeCostRepository{listResult: result, listTotal: 1}
			service := NewCostService(repo, &fakeCodeSequence{})

			got, total, err := service.List(costTestContext(), dateFrom, dateTo, "CA-001", tt.page, tt.pageSize)
			if err != nil {
				t.Fatalf("List() error = %v", err)
			}
			if len(got) != 1 || got[0].ID != "adj-1" || total != 1 {
				t.Fatalf("List() = %v, %d, want one row and total 1", got, total)
			}
			if repo.listOffset != tt.wantOffset || repo.listLimit != tt.wantLimit {
				t.Fatalf("ListCostAdjustments() offset/limit = %d/%d, want %d/%d", repo.listOffset, repo.listLimit, tt.wantOffset, tt.wantLimit)
			}
			if !repo.listDateFrom.Equal(dateFrom) || !repo.listDateTo.Equal(dateTo) || repo.listKeyword != "CA-001" {
				t.Fatalf("ListCostAdjustments() dates/keyword = %v/%v/%q, want %v/%v/CA-001", repo.listDateFrom, repo.listDateTo, repo.listKeyword, dateFrom, dateTo)
			}
			if repo.listTenantID != "tenant-1" || repo.listFilter.TenantID != "tenant-1" || repo.listFilter.DataScope != "all" {
				t.Fatalf("ListCostAdjustments() tenant/filter = %q/%+v, want tenant-1/all", repo.listTenantID, repo.listFilter)
			}
		})
	}
}

func TestCostServiceValuation(t *testing.T) {
	tests := []struct {
		name       string
		page       int
		pageSize   int
		wantOffset int
		wantLimit  int
	}{
		{name: "defaults", page: 0, pageSize: 0, wantOffset: 0, wantLimit: 20},
		{name: "paged", page: 3, pageSize: 10, wantOffset: 20, wantLimit: 10},
		{name: "capped", page: 1, pageSize: 1000, wantOffset: 0, wantLimit: 200},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := []*domain.ValuationRow{{MaterialID: "mat-1"}}
			totalValue := decimal.RequireFromString("1234.5678")
			repo := &fakeCostRepository{valuationResult: result, valuationTotal: 1, valuationTotalValue: totalValue}
			service := NewCostService(repo, &fakeCodeSequence{})

			got, total, value, err := service.Valuation(costTestContext(), "wh-1", "mat-1", "steel", tt.page, tt.pageSize)
			if err != nil {
				t.Fatalf("Valuation() error = %v", err)
			}
			if len(got) != 1 || total != 1 || !value.Equal(totalValue) {
				t.Fatalf("Valuation() = %v, %d, %s, want one row, total 1, value %s", got, total, value, totalValue)
			}
			if repo.valuationOffset != tt.wantOffset || repo.valuationLimit != tt.wantLimit {
				t.Fatalf("ListValuation() offset/limit = %d/%d, want %d/%d", repo.valuationOffset, repo.valuationLimit, tt.wantOffset, tt.wantLimit)
			}
			if repo.valuationWarehouseID != "wh-1" || repo.valuationMaterialID != "mat-1" || repo.valuationKeyword != "steel" {
				t.Fatalf("ListValuation() filters = %q/%q/%q, want wh-1/mat-1/steel", repo.valuationWarehouseID, repo.valuationMaterialID, repo.valuationKeyword)
			}
			if repo.valuationTenantID != "tenant-1" || repo.valuationFilter.TenantID != "tenant-1" || repo.valuationFilter.DataScope != "all" {
				t.Fatalf("ListValuation() tenant/filter = %q/%+v, want tenant-1/all", repo.valuationTenantID, repo.valuationFilter)
			}
		})
	}
}

func TestCostServiceCOGS(t *testing.T) {
	dateFrom := costTestDate()
	dateTo := dateFrom.AddDate(0, 0, 7)
	tests := []struct {
		name       string
		page       int
		pageSize   int
		wantOffset int
		wantLimit  int
	}{
		{name: "defaults", page: 0, pageSize: 0, wantOffset: 0, wantLimit: 20},
		{name: "paged", page: 2, pageSize: 25, wantOffset: 25, wantLimit: 25},
		{name: "capped", page: 1, pageSize: 1000, wantOffset: 0, wantLimit: 200},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := []*domain.COGSRow{{ShipmentID: "shp-1"}}
			totalCost := decimal.RequireFromString("987.6543")
			repo := &fakeCostRepository{cogsResult: result, cogsTotal: 1, cogsTotalCost: totalCost}
			service := NewCostService(repo, &fakeCodeSequence{})

			got, total, cost, err := service.COGS(costTestContext(), dateFrom, dateTo, "wh-1", "mat-1", "SO-001", tt.page, tt.pageSize)
			if err != nil {
				t.Fatalf("COGS() error = %v", err)
			}
			if len(got) != 1 || total != 1 || !cost.Equal(totalCost) {
				t.Fatalf("COGS() = %v, %d, %s, want one row, total 1, cost %s", got, total, cost, totalCost)
			}
			if repo.cogsOffset != tt.wantOffset || repo.cogsLimit != tt.wantLimit {
				t.Fatalf("ListCOGS() offset/limit = %d/%d, want %d/%d", repo.cogsOffset, repo.cogsLimit, tt.wantOffset, tt.wantLimit)
			}
			if !repo.cogsDateFrom.Equal(dateFrom) || !repo.cogsDateTo.Equal(dateTo) {
				t.Fatalf("ListCOGS() dates = %v/%v, want %v/%v", repo.cogsDateFrom, repo.cogsDateTo, dateFrom, dateTo)
			}
			if repo.cogsWarehouseID != "wh-1" || repo.cogsMaterialID != "mat-1" || repo.cogsKeyword != "SO-001" {
				t.Fatalf("ListCOGS() filters = %q/%q/%q, want wh-1/mat-1/SO-001", repo.cogsWarehouseID, repo.cogsMaterialID, repo.cogsKeyword)
			}
			if repo.cogsTenantID != "tenant-1" || repo.cogsFilter.TenantID != "tenant-1" || repo.cogsFilter.DataScope != "all" {
				t.Fatalf("ListCOGS() tenant/filter = %q/%+v, want tenant-1/all", repo.cogsTenantID, repo.cogsFilter)
			}
		})
	}
}

func TestCostServiceReconciliation(t *testing.T) {
	result := &domain.Reconciliation{
		InventoryValue: decimal.RequireFromString("100.0000"),
		GLBalance:      decimal.RequireFromString("100.0000"),
		Balanced:       true,
	}
	repo := &fakeCostRepository{reconciliationResult: result}
	service := NewCostService(repo, &fakeCodeSequence{})

	before := time.Now()
	got, err := service.Reconciliation(costTestContext())
	after := time.Now()
	if err != nil {
		t.Fatalf("Reconciliation() error = %v", err)
	}
	if got != result {
		t.Fatalf("Reconciliation() = %+v, want %+v", got, result)
	}
	if repo.reconciliationCalls != 1 {
		t.Fatalf("Reconciliation() repo calls = %d, want 1", repo.reconciliationCalls)
	}
	if repo.reconciliationTenantID != "tenant-1" || repo.reconciliationFilter.TenantID != "tenant-1" || repo.reconciliationFilter.DataScope != "all" {
		t.Fatalf("Reconciliation() tenant/filter = %q/%+v, want tenant-1/all", repo.reconciliationTenantID, repo.reconciliationFilter)
	}
	if repo.reconciliationAsOf.Before(before) || repo.reconciliationAsOf.After(after) {
		t.Fatalf("Reconciliation() asOf = %v, want between %v and %v", repo.reconciliationAsOf, before, after)
	}
}

func TestCostServiceReconciliationError(t *testing.T) {
	boom := errors.New("reconciliation failed")
	repo := &fakeCostRepository{reconciliationErr: boom}
	service := NewCostService(repo, &fakeCodeSequence{})

	result, err := service.Reconciliation(costTestContext())
	if !errors.Is(err, boom) {
		t.Fatalf("Reconciliation() error = %v, want %v", err, boom)
	}
	if result != nil {
		t.Fatalf("Reconciliation() = %+v, want nil", result)
	}
}

func TestCostServiceRejectsInvertedDateRanges(t *testing.T) {
	dateFrom := costTestDate().AddDate(0, 0, 1)
	dateTo := costTestDate()
	repo := &fakeCostRepository{}
	service := NewCostService(repo, &fakeCodeSequence{})

	if _, _, err := service.List(costTestContext(), dateFrom, dateTo, "", 1, 20); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("List() error = %v, want ErrInvalidInput", err)
	}
	if _, _, _, err := service.COGS(costTestContext(), dateFrom, dateTo, "", "", "", 1, 20); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("COGS() error = %v, want ErrInvalidInput", err)
	}
	if repo.listCalls != 0 || repo.cogsCalls != 0 {
		t.Fatalf("repository called with inverted dates: list=%d cogs=%d", repo.listCalls, repo.cogsCalls)
	}
}

func TestCostServiceQueryRepositoryErrors(t *testing.T) {
	boom := errors.New("query failed")
	dateFrom := costTestDate()
	dateTo := dateFrom.AddDate(0, 0, 1)

	t.Run("list", func(t *testing.T) {
		repo := &fakeCostRepository{listErr: boom}
		service := NewCostService(repo, &fakeCodeSequence{})

		rows, total, err := service.List(costTestContext(), dateFrom, dateTo, "", 1, 20)
		if !errors.Is(err, boom) {
			t.Fatalf("List() error = %v, want %v", err, boom)
		}
		if rows != nil || total != 0 {
			t.Fatalf("List() = %v, %d, want nil, 0", rows, total)
		}
		if repo.listCalls != 1 {
			t.Fatalf("ListCostAdjustments() calls = %d, want 1", repo.listCalls)
		}
	})

	t.Run("valuation", func(t *testing.T) {
		repo := &fakeCostRepository{valuationErr: boom}
		service := NewCostService(repo, &fakeCodeSequence{})

		rows, total, totalValue, err := service.Valuation(costTestContext(), "", "", "", 1, 20)
		if !errors.Is(err, boom) {
			t.Fatalf("Valuation() error = %v, want %v", err, boom)
		}
		if rows != nil || total != 0 || !totalValue.IsZero() {
			t.Fatalf("Valuation() = %v, %d, %s, want nil, 0, 0", rows, total, totalValue)
		}
		if repo.valuationCalls != 1 {
			t.Fatalf("ListValuation() calls = %d, want 1", repo.valuationCalls)
		}
	})

	t.Run("cogs", func(t *testing.T) {
		repo := &fakeCostRepository{cogsErr: boom}
		service := NewCostService(repo, &fakeCodeSequence{})

		rows, total, totalCost, err := service.COGS(costTestContext(), dateFrom, dateTo, "", "", "", 1, 20)
		if !errors.Is(err, boom) {
			t.Fatalf("COGS() error = %v, want %v", err, boom)
		}
		if rows != nil || total != 0 || !totalCost.IsZero() {
			t.Fatalf("COGS() = %v, %d, %s, want nil, 0, 0", rows, total, totalCost)
		}
		if repo.cogsCalls != 1 {
			t.Fatalf("ListCOGS() calls = %d, want 1", repo.cogsCalls)
		}
	})
}
