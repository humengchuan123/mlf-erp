package domain

import (
	"context"
	"errors"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/shopspring/decimal"
)

var (
	ErrStocktakeInvalid    = errors.New("invalid stocktake")
	ErrStocktakeInProgress = errors.New("warehouse already has a counting stocktake")
	ErrStocktakeStale      = errors.New("stocktake snapshot is stale")
	ErrInvalidStatus       = errors.New("invalid status")
)

const (
	StocktakeStatusCounting  = "counting"
	StocktakeStatusPosted    = "posted"
	StocktakeStatusCancelled = "cancelled"
)

type Stocktake struct {
	ID            string           `json:"id"`
	TenantID      string           `json:"tenant_id"`
	OrgID         string           `json:"org_id"`
	Code          string           `json:"code"`
	WarehouseID   string           `json:"warehouse_id"`
	WarehouseName string           `json:"warehouse_name"`
	StocktakeDate time.Time        `json:"stocktake_date"`
	Status        string           `json:"status"`
	Remark        string           `json:"remark"`
	GainAmount    decimal.Decimal  `json:"gain_amount"`
	LossAmount    decimal.Decimal  `json:"loss_amount"`
	VoucherCode   string           `json:"voucher_code"`
	CreatedBy     string           `json:"created_by"`
	CreatedAt     time.Time        `json:"created_at"`
	PostedAt      *time.Time       `json:"posted_at"`
	PostedBy      string           `json:"posted_by"`
	CancelledAt   *time.Time       `json:"cancelled_at"`
	CancelledBy   string           `json:"cancelled_by"`
	LineCount     int              `json:"line_count"`
	Lines         []*StocktakeLine `json:"lines,omitempty"`
}

type StocktakeLine struct {
	ID           string          `json:"id"`
	TenantID     string          `json:"tenant_id"`
	StocktakeID  string          `json:"stocktake_id"`
	LineNo       int             `json:"line_no"`
	MaterialID   string          `json:"material_id"`
	MaterialCode string          `json:"material_code"`
	MaterialName string          `json:"material_name"`
	SystemQty    decimal.Decimal `json:"system_qty"`
	CountedQty   decimal.Decimal `json:"counted_qty"`
	DiffQty      decimal.Decimal `json:"diff_qty"`
	UnitCost     decimal.Decimal `json:"unit_cost"`
	DiffAmount   decimal.Decimal `json:"diff_amount"`
}

type StocktakeInput struct {
	WarehouseID   string
	StocktakeDate time.Time
	Remark        string
}

type PostStocktakeInput struct {
	Lines []StocktakeCountInput
}

type StocktakeCountInput struct {
	MaterialID string
	CountedQty decimal.Decimal
}

type StocktakeRepository interface {
	CreateStocktake(ctx context.Context, filter scope.Filter, tenantID, userID string, stocktake *Stocktake) error
	GetStocktake(ctx context.Context, filter scope.Filter, tenantID, id string) (*Stocktake, error)
	ListStocktakes(
		ctx context.Context,
		filter scope.Filter,
		tenantID, warehouseID, status, keyword string,
		dateFrom, dateTo time.Time,
		offset, limit int,
	) ([]*Stocktake, int, error)
	PostStocktake(
		ctx context.Context,
		filter scope.Filter,
		tenantID, userID, id string,
		counts []StocktakeCountInput,
		voucherCode string,
	) (*Stocktake, error)
	CancelStocktake(ctx context.Context, filter scope.Filter, tenantID, userID, id string) (*Stocktake, error)
}
