package domain

import (
	"context"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/shopspring/decimal"
)

type BatchBalance struct {
	BatchID        string
	TenantID       string
	MaterialID     string
	MaterialCode   string
	MaterialName   string
	BatchNo        string
	ProductionDate *time.Time
	ExpiryDate     *time.Time
	Status         string
	WarehouseID    string
	WarehouseName  string
	OnHand         decimal.Decimal
	Expired        bool
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type SerialRecord struct {
	ID            string
	TenantID      string
	MaterialID    string
	MaterialCode  string
	MaterialName  string
	BatchID       *string
	BatchNo       *string
	SerialNo      string
	Status        string
	WarehouseID   *string
	WarehouseName string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

type TraceBatchInfo struct {
	BatchID        string
	MaterialID     string
	MaterialCode   string
	MaterialName   string
	BatchNo        string
	ProductionDate *time.Time
	ExpiryDate     *time.Time
	Status         string
	CreatedAt      time.Time
}

type TraceSerialInfo struct {
	ID            string
	MaterialID    string
	MaterialCode  string
	MaterialName  string
	BatchID       *string
	BatchNo       *string
	SerialNo      string
	Status        string
	WarehouseID   *string
	WarehouseName string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

type TraceMovement struct {
	Source         string
	EventType      string
	Direction      string
	WarehouseID    string
	WarehouseName  string
	Quantity       decimal.Decimal
	BatchID        *string
	BatchNo        *string
	ExpiryDate     *time.Time
	SerialNo       string
	BizID          string
	BizCode        string
	BizDate        time.Time
	LineID         string
	OriginalLineID string
	OccurredAt     time.Time
}

type Traceability struct {
	Batch     *TraceBatchInfo
	Serial    *TraceSerialInfo
	Movements []*TraceMovement
}

type BatchQuery struct {
	MaterialID   string
	WarehouseID  string
	Keyword      string
	Expired      *bool
	ExpiryBefore *time.Time
	Offset       int
	Limit        int
}

type SerialQuery struct {
	MaterialID  string
	WarehouseID string
	BatchID     string
	Status      string
	Keyword     string
	Offset      int
	Limit       int
}

type BatchRepository interface {
	ListBatches(
		ctx context.Context,
		filter scope.Filter,
		tenantID string,
		query BatchQuery,
	) ([]*BatchBalance, int, error)
	ListSerials(
		ctx context.Context,
		filter scope.Filter,
		tenantID string,
		query SerialQuery,
	) ([]*SerialRecord, int, error)
	TraceBatch(
		ctx context.Context,
		filter scope.Filter,
		tenantID, batchID string,
	) (*Traceability, error)
	TraceSerial(
		ctx context.Context,
		filter scope.Filter,
		tenantID, serialNo, materialID string,
	) (*Traceability, error)
}
