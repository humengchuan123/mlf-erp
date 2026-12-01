package domain

import (
	"context"
	"errors"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/shopspring/decimal"
)

var (
	ErrNotFound          = errors.New("not found")
	ErrInvalidInput      = errors.New("invalid input")
	ErrConflict          = errors.New("conflict")
	ErrReasonRequired    = errors.New("adjustment reason is required")
	ErrAdjustmentInvalid = errors.New("invalid cost adjustment")
	ErrDuplicateLine     = errors.New("duplicate cost adjustment line")
	ErrLineInvalid       = errors.New("invalid cost adjustment line")
	ErrNoChange          = errors.New("cost adjustment line has no value change")
)

type CostAdjustment struct {
	ID             string                `json:"id"`
	TenantID       string                `json:"tenant_id"`
	OrgID          string                `json:"org_id"`
	Code           string                `json:"code"`
	AdjustmentDate time.Time             `json:"adjustment_date"`
	Reason         string                `json:"reason"`
	TotalAmount    decimal.Decimal       `json:"total_amount"`
	VoucherCode    string                `json:"voucher_code"`
	CreatedBy      string                `json:"created_by"`
	CreatedAt      time.Time             `json:"created_at"`
	LineCount      int                   `json:"line_count"`
	Lines          []*CostAdjustmentLine `json:"lines,omitempty"`
}

type CostAdjustmentLine struct {
	ID            string          `json:"id"`
	TenantID      string          `json:"tenant_id"`
	AdjustmentID  string          `json:"adjustment_id"`
	LineNo        int             `json:"line_no"`
	WarehouseID   string          `json:"warehouse_id"`
	WarehouseName string          `json:"warehouse_name"`
	MaterialID    string          `json:"material_id"`
	MaterialCode  string          `json:"material_code"`
	MaterialName  string          `json:"material_name"`
	OnHand        decimal.Decimal `json:"on_hand"`
	OldAvgCost    decimal.Decimal `json:"old_avg_cost"`
	NewAvgCost    decimal.Decimal `json:"new_avg_cost"`
	OldValue      decimal.Decimal `json:"old_value"`
	NewValue      decimal.Decimal `json:"new_value"`
	Amount        decimal.Decimal `json:"amount"`
	Remark        string          `json:"remark"`
	CreatedAt     time.Time       `json:"created_at"`
}

type CostAdjustmentInput struct {
	AdjustmentDate time.Time
	Reason         string
	Lines          []CostAdjustmentLineInput
}

type CostAdjustmentLineInput struct {
	WarehouseID string
	MaterialID  string
	NewAvgCost  decimal.Decimal
	Remark      string
}

type ValuationRow struct {
	TenantID      string          `json:"tenant_id"`
	OrgID         string          `json:"org_id"`
	WarehouseID   string          `json:"warehouse_id"`
	WarehouseName string          `json:"warehouse_name"`
	MaterialID    string          `json:"material_id"`
	MaterialCode  string          `json:"material_code"`
	MaterialName  string          `json:"material_name"`
	OnHand        decimal.Decimal `json:"on_hand"`
	AvgCost       decimal.Decimal `json:"avg_cost"`
	Value         decimal.Decimal `json:"value"`
	UpdatedAt     time.Time       `json:"updated_at"`
}

type COGSRow struct {
	ShipmentID    string          `json:"shipment_id"`
	ShipmentCode  string          `json:"shipment_code"`
	ShipmentDate  time.Time       `json:"shipment_date"`
	WarehouseID   string          `json:"warehouse_id"`
	WarehouseName string          `json:"warehouse_name"`
	MaterialID    string          `json:"material_id"`
	MaterialCode  string          `json:"material_code"`
	MaterialName  string          `json:"material_name"`
	Quantity      decimal.Decimal `json:"quantity"`
	UnitCost      decimal.Decimal `json:"unit_cost"`
	CostAmount    decimal.Decimal `json:"cost_amount"`
	OrderID       string          `json:"order_id"`
	OrderCode     string          `json:"order_code"`
}

type OrganizationReconciliation struct {
	OrgID          string          `json:"org_id"`
	OrgName        string          `json:"org_name"`
	InventoryValue decimal.Decimal `json:"inventory_value"`
	GLBalance      decimal.Decimal `json:"gl_balance"`
	Difference     decimal.Decimal `json:"difference"`
	Balanced       bool            `json:"balanced"`
}

type Reconciliation struct {
	AsOf             time.Time                     `json:"as_of"`
	Scope            string                        `json:"scope"`
	InventoryValue   decimal.Decimal               `json:"inventory_value"`
	GLBalance        decimal.Decimal               `json:"gl_balance"`
	Difference       decimal.Decimal               `json:"difference"`
	Tolerance        decimal.Decimal               `json:"tolerance"`
	Balanced         bool                          `json:"balanced"`
	NegativeBalances int                           `json:"negative_balances"`
	Items            []*OrganizationReconciliation `json:"items"`
}

type CostRepository interface {
	// CreateCostAdjustment persists and posts the adjustment. The repository MUST
	// hydrate the passed adjustment in place before returning: TotalAmount and
	// CreatedAt on the header; ID, TenantID, AdjustmentID, OnHand, OldAvgCost,
	// OldValue, NewValue, Amount, and CreatedAt on every line; and joined
	// warehouse/material names and codes. It may clear VoucherCode when the net
	// total is zero.
	CreateCostAdjustment(ctx context.Context, filter scope.Filter, tenantID, userID string, adjustment *CostAdjustment, voucherCode string) error
	GetCostAdjustment(ctx context.Context, filter scope.Filter, tenantID, id string) (*CostAdjustment, error)
	ListCostAdjustments(ctx context.Context, filter scope.Filter, tenantID string, dateFrom, dateTo time.Time, keyword string, offset, limit int) ([]*CostAdjustment, int, error)
	ListValuation(ctx context.Context, filter scope.Filter, tenantID, warehouseID, materialID, keyword string, offset, limit int) ([]*ValuationRow, int, decimal.Decimal, error)
	ListCOGS(ctx context.Context, filter scope.Filter, tenantID string, dateFrom, dateTo time.Time, warehouseID, materialID, keyword string, offset, limit int) ([]*COGSRow, int, decimal.Decimal, error)
	Reconciliation(ctx context.Context, filter scope.Filter, tenantID string, asOf time.Time) (*Reconciliation, error)
}

// ComputeAdjustment validates and computes the value change for one line.
func ComputeAdjustment(onHand, oldAvgCost, newAvgCost decimal.Decimal) (oldValue, newValue, amount decimal.Decimal, err error) {
	if !onHand.IsPositive() || oldAvgCost.IsNegative() || newAvgCost.IsNegative() || !newAvgCost.Equal(newAvgCost.Round(6)) {
		return decimal.Zero, decimal.Zero, decimal.Zero, ErrLineInvalid
	}
	oldValue = onHand.Mul(oldAvgCost).Round(4)
	newValue = onHand.Mul(newAvgCost).Round(4)
	amount = newValue.Sub(oldValue).Round(4)
	if amount.IsZero() {
		return decimal.Zero, decimal.Zero, decimal.Zero, ErrNoChange
	}
	return oldValue, newValue, amount, nil
}
