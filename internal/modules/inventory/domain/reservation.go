package domain

import (
	"context"
	"errors"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/shopspring/decimal"
)

var (
	ErrReservationInvalid = errors.New("invalid reservation")
	ErrReservationExists  = errors.New("order already has an active reservation")
)

const (
	ReservationStatusActive   = "active"
	ReservationStatusConsumed = "consumed"
	ReservationStatusReleased = "released"
)

type Reservation struct {
	ID            string             `json:"id"`
	TenantID      string             `json:"tenant_id"`
	OrgID         string             `json:"org_id"`
	Code          string             `json:"code"`
	OrderID       string             `json:"order_id"`
	OrderCode     string             `json:"order_code"`
	WarehouseID   string             `json:"warehouse_id"`
	WarehouseName string             `json:"warehouse_name"`
	Status        string             `json:"status"`
	CreatedBy     string             `json:"created_by"`
	CreatedAt     time.Time          `json:"created_at"`
	ReleasedAt    *time.Time         `json:"released_at"`
	ReleasedBy    string             `json:"released_by"`
	LineCount     int                `json:"line_count"`
	Lines         []*ReservationLine `json:"lines,omitempty"`
}

type ReservationLine struct {
	ID            string          `json:"id"`
	TenantID      string          `json:"tenant_id"`
	ReservationID string          `json:"reservation_id"`
	OrderLineID   string          `json:"order_line_id"`
	MaterialID    string          `json:"material_id"`
	MaterialCode  string          `json:"material_code"`
	MaterialName  string          `json:"material_name"`
	Quantity      decimal.Decimal `json:"quantity"`
	RemainingQty  decimal.Decimal `json:"remaining_qty"`
	ConsumedQty   decimal.Decimal `json:"consumed_qty"`
	ReleasedQty   decimal.Decimal `json:"released_qty"`
}

type ReservationRepository interface {
	CreateReservation(ctx context.Context, filter scope.Filter, tenantID, userID string, reservation *Reservation) error
	GetReservation(ctx context.Context, filter scope.Filter, tenantID, id string) (*Reservation, error)
	ListReservations(
		ctx context.Context,
		filter scope.Filter,
		tenantID, orderID, status, warehouseID, keyword string,
		offset, limit int,
	) ([]*Reservation, int, error)
	ReleaseReservation(ctx context.Context, filter scope.Filter, tenantID, userID, id string) (*Reservation, error)
}
