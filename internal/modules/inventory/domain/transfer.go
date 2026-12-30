package domain

import (
	"context"
	"errors"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/shopspring/decimal"
)

var (
	ErrTransferInvalid   = errors.New("invalid inventory transfer")
	ErrCrossOrgTransfer  = errors.New("cross-organization transfer is not allowed")
	ErrInsufficientStock = errors.New("insufficient stock")
)

const TransferStatusPosted = "posted"

type Transfer struct {
	ID                string          `json:"id"`
	TenantID          string          `json:"tenant_id"`
	OrgID             string          `json:"org_id"`
	Code              string          `json:"code"`
	TransferDate      time.Time       `json:"transfer_date"`
	FromWarehouseID   string          `json:"from_warehouse_id"`
	FromWarehouseName string          `json:"from_warehouse_name"`
	ToWarehouseID     string          `json:"to_warehouse_id"`
	ToWarehouseName   string          `json:"to_warehouse_name"`
	Status            string          `json:"status"`
	Reason            string          `json:"reason"`
	Remark            string          `json:"remark"`
	CreatedBy         string          `json:"created_by"`
	CreatedAt         time.Time       `json:"created_at"`
	LineCount         int             `json:"line_count"`
	Lines             []*TransferLine `json:"lines,omitempty"`
}

type TransferLine struct {
	ID           string          `json:"id"`
	TenantID     string          `json:"tenant_id"`
	TransferID   string          `json:"transfer_id"`
	LineNo       int             `json:"line_no"`
	MaterialID   string          `json:"material_id"`
	MaterialCode string          `json:"material_code"`
	MaterialName string          `json:"material_name"`
	Quantity     decimal.Decimal `json:"quantity"`
	UnitCost     decimal.Decimal `json:"unit_cost"`
	Amount       decimal.Decimal `json:"amount"`
	Remark       string          `json:"remark"`
	CreatedAt    time.Time       `json:"created_at"`
}

type TransferInput struct {
	TransferDate    time.Time
	FromWarehouseID string
	ToWarehouseID   string
	Reason          string
	Remark          string
	Lines           []TransferLineInput
}

type TransferLineInput struct {
	MaterialID string
	Quantity   decimal.Decimal
	Remark     string
}

type TransferRepository interface {
	CreateTransfer(ctx context.Context, filter scope.Filter, tenantID, userID string, transfer *Transfer) error
	GetTransfer(ctx context.Context, filter scope.Filter, tenantID, id string) (*Transfer, error)
	ListTransfers(
		ctx context.Context,
		filter scope.Filter,
		tenantID, warehouseID, materialID, keyword string,
		dateFrom, dateTo time.Time,
		offset, limit int,
	) ([]*Transfer, int, error)
}
