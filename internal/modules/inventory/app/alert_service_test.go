package app

import (
	"context"
	"errors"
	"testing"

	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/shopspring/decimal"
)

type stubAlertRepo struct {
	last       *domain.AlertRule
	lastTenant string
	lastUser   string
	rules      []*domain.AlertRule
	alerts     []*domain.StockAlert
	lastActive *bool
	lastStatus string
}

func (r *stubAlertRepo) SaveAlertRule(_ context.Context, _ scope.Filter, tenantID, userID string, rule *domain.AlertRule) error {
	r.last = rule
	r.lastTenant = tenantID
	r.lastUser = userID
	rule.OrgID = "org-1"
	rule.WarehouseName = "Main"
	rule.MaterialCode = "MAT-1"
	rule.MaterialName = "Material"
	rule.CreatedBy = userID
	rule.UpdatedBy = userID
	return nil
}

func (r *stubAlertRepo) ListAlertRules(_ context.Context, _ scope.Filter, _, _, _ string, active *bool, _, _ int) ([]*domain.AlertRule, int, error) {
	r.lastActive = active
	return r.rules, len(r.rules), nil
}

func (r *stubAlertRepo) ListAlerts(_ context.Context, _ scope.Filter, _, status, _, _, _ string, _, _ int) ([]*domain.StockAlert, int, error) {
	r.lastStatus = status
	return r.alerts, len(r.alerts), nil
}

func TestAlertServiceSaveRuleValidation(t *testing.T) {
	repo := &stubAlertRepo{}
	svc := NewAlertService(repo)
	ctx := inventoryOpsTestContext()
	maxLess := decimal.RequireFromString("1")
	maxPrecise := decimal.RequireFromString("10.1234567")

	tests := []struct {
		name    string
		input   domain.AlertRuleInput
		wantErr error
	}{
		{name: "empty warehouse", input: domain.AlertRuleInput{MaterialID: "mat-1", MinQty: decimal.NewFromInt(1)}, wantErr: domain.ErrAlertRuleInvalid},
		{name: "empty material", input: domain.AlertRuleInput{WarehouseID: "wh-1", MinQty: decimal.NewFromInt(1)}, wantErr: domain.ErrAlertRuleInvalid},
		{name: "negative min", input: domain.AlertRuleInput{WarehouseID: "wh-1", MaterialID: "mat-1", MinQty: decimal.NewFromInt(-1)}, wantErr: domain.ErrAlertRuleInvalid},
		{name: "min precision", input: domain.AlertRuleInput{WarehouseID: "wh-1", MaterialID: "mat-1", MinQty: decimal.RequireFromString("1.1234567")}, wantErr: domain.ErrAlertRuleInvalid},
		{name: "max below min", input: domain.AlertRuleInput{WarehouseID: "wh-1", MaterialID: "mat-1", MinQty: decimal.NewFromInt(2), MaxQty: &maxLess}, wantErr: domain.ErrAlertRuleInvalid},
		{name: "max precision", input: domain.AlertRuleInput{WarehouseID: "wh-1", MaterialID: "mat-1", MinQty: decimal.Zero, MaxQty: &maxPrecise}, wantErr: domain.ErrAlertRuleInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := svc.SaveRule(ctx, tt.input); !errors.Is(err, tt.wantErr) {
				t.Fatalf("SaveRule() error = %v, want %v", err, tt.wantErr)
			}
		})
	}
	if repo.last != nil {
		t.Fatal("repo should not be called on validation failures")
	}
}

func TestAlertServiceSaveRuleDefaultsActive(t *testing.T) {
	repo := &stubAlertRepo{}
	svc := NewAlertService(repo)
	max := decimal.RequireFromString("10")
	rule, err := svc.SaveRule(inventoryOpsTestContext(), domain.AlertRuleInput{
		WarehouseID: " wh-1 ",
		MaterialID:  " mat-1 ",
		MinQty:      decimal.RequireFromString("2.5"),
		MaxQty:      &max,
	})
	if err != nil {
		t.Fatalf("SaveRule() error = %v", err)
	}
	if rule.ID == "" || !rule.Active || rule.WarehouseID != "wh-1" || rule.MaterialID != "mat-1" ||
		rule.CreatedBy != "user-1" || rule.UpdatedBy != "user-1" || rule.MinQty.String() != "2.5" ||
		rule.WarehouseName != "Main" {
		t.Fatalf("rule = %+v", rule)
	}
	inactive := false
	rule, err = svc.SaveRule(inventoryOpsTestContext(), domain.AlertRuleInput{
		WarehouseID: "wh-1", MaterialID: "mat-1", MinQty: decimal.Zero, Active: &inactive,
	})
	if err != nil {
		t.Fatalf("SaveRule() inactive error = %v", err)
	}
	if rule.Active {
		t.Fatal("rule should be inactive when requested")
	}
}

func TestAlertServiceListValidation(t *testing.T) {
	repo := &stubAlertRepo{}
	svc := NewAlertService(repo)
	ctx := inventoryOpsTestContext()
	if _, _, err := svc.ListAlerts(ctx, "bogus", "", "", "", 1, 20); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("ListAlerts() status error = %v, want ErrInvalidInput", err)
	}
	if _, _, err := svc.ListAlerts(ctx, "", "bogus", "", "", 1, 20); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("ListAlerts() type error = %v, want ErrInvalidInput", err)
	}
	active := true
	if _, _, err := svc.ListRules(ctx, "", "", &active, 1, 20); err != nil {
		t.Fatalf("ListRules() error = %v", err)
	}
	if repo.lastActive == nil || !*repo.lastActive {
		t.Fatal("ListRules() did not pass active filter")
	}
	if _, _, err := svc.ListAlerts(ctx, "active", "low", "", "", 1, 20); err != nil {
		t.Fatalf("ListAlerts() error = %v", err)
	}
	if repo.lastStatus != "active" {
		t.Fatalf("lastStatus = %q", repo.lastStatus)
	}
}
