package domain

import (
	"context"
	"errors"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/shopspring/decimal"
)

var (
	ErrPeriodClosed              = errors.New("cost period is closed")
	ErrCostPeriodApprovalPending = errors.New("cost period reopen has a pending approval request")
)

const (
	CostPeriodStatusOpen   = "open"
	CostPeriodStatusClosed = "closed"
)

// CostPeriod is a tenant-wide monthly inventory cost snapshot header.
type CostPeriod struct {
	ID                  string            `json:"id"`
	TenantID            string            `json:"tenant_id"`
	Year                int               `json:"year"`
	Month               int               `json:"month"`
	PeriodStart         time.Time         `json:"period_start"`
	PeriodEnd           time.Time         `json:"period_end"`
	Status              string            `json:"status"`
	OpeningValue        decimal.Decimal   `json:"opening_value"`
	InboundValue        decimal.Decimal   `json:"inbound_value"`
	OutboundValue       decimal.Decimal   `json:"outbound_value"`
	AdjustmentValue     decimal.Decimal   `json:"adjustment_value"`
	ClosingValue        decimal.Decimal   `json:"closing_value"`
	COGSAmount          decimal.Decimal   `json:"cogs_amount"`
	GLInventoryValue    decimal.Decimal   `json:"gl_inventory_value"`
	GLCogsAmount        decimal.Decimal   `json:"gl_cogs_amount"`
	InventoryDifference decimal.Decimal   `json:"inventory_difference"`
	COGSDifference      decimal.Decimal   `json:"cogs_difference"`
	VarianceAmount      decimal.Decimal   `json:"variance_amount"`
	VarianceVoucherCode string            `json:"variance_voucher_code"`
	ReversalVoucherCode string            `json:"reversal_voucher_code"`
	ClosedAt            *time.Time        `json:"closed_at"`
	ClosedBy            string            `json:"closed_by"`
	ReopenedAt          *time.Time        `json:"reopened_at"`
	ReopenedBy          string            `json:"reopened_by"`
	ReopenReason        string            `json:"reopen_reason"`
	CreatedAt           time.Time         `json:"created_at"`
	UpdatedAt           time.Time         `json:"updated_at"`
	Lines               []*CostPeriodLine `json:"lines"`
}

// CostPeriodLine is one warehouse/material snapshot row of a cost period.
type CostPeriodLine struct {
	ID              string          `json:"id"`
	TenantID        string          `json:"tenant_id"`
	PeriodID        string          `json:"period_id"`
	WarehouseID     string          `json:"warehouse_id"`
	WarehouseName   string          `json:"warehouse_name"`
	MaterialID      string          `json:"material_id"`
	MaterialCode    string          `json:"material_code"`
	MaterialName    string          `json:"material_name"`
	OpeningQty      decimal.Decimal `json:"opening_qty"`
	OpeningValue    decimal.Decimal `json:"opening_value"`
	InboundQty      decimal.Decimal `json:"inbound_qty"`
	InboundValue    decimal.Decimal `json:"inbound_value"`
	OutboundQty     decimal.Decimal `json:"outbound_qty"`
	OutboundValue   decimal.Decimal `json:"outbound_value"`
	AdjustmentValue decimal.Decimal `json:"adjustment_value"`
	ClosingQty      decimal.Decimal `json:"closing_qty"`
	ClosingValue    decimal.Decimal `json:"closing_value"`
	COGSAmount      decimal.Decimal `json:"cogs_amount"`
	CreatedAt       time.Time       `json:"created_at"`
}

// CostPeriodRepository persists tenant-wide monthly cost snapshots.
type CostPeriodRepository interface {
	List(ctx context.Context, filter scope.Filter, tenantID string, year int, status string) ([]*CostPeriod, int, error)
	Get(ctx context.Context, filter scope.Filter, tenantID, id string) (*CostPeriod, error)
	Close(ctx context.Context, filter scope.Filter, tenantID, userID string, year, month int) (*CostPeriod, error)
	Reopen(ctx context.Context, filter scope.Filter, tenantID, id, userID, reason, approvalRequestID string) (*CostPeriod, error)
}

// PeriodTotals sums header values from snapshot lines. The snapshot is
// tenant-wide, so organization data scope is intentionally not applied.
func PeriodTotals(lines []*CostPeriodLine) (opening, inbound, outbound, adjustment, closing, cogs decimal.Decimal) {
	opening = decimal.Zero
	inbound = decimal.Zero
	outbound = decimal.Zero
	adjustment = decimal.Zero
	closing = decimal.Zero
	cogs = decimal.Zero
	for _, line := range lines {
		if line == nil {
			continue
		}
		opening = opening.Add(line.OpeningValue)
		inbound = inbound.Add(line.InboundValue)
		outbound = outbound.Add(line.OutboundValue)
		adjustment = adjustment.Add(line.AdjustmentValue)
		closing = closing.Add(line.ClosingValue)
		cogs = cogs.Add(line.COGSAmount)
	}
	return opening.Round(4), inbound.Round(4), outbound.Round(4), adjustment.Round(4), closing.Round(4), cogs.Round(4)
}
