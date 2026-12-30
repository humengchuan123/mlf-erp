package app

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
)

type BatchService struct {
	repo domain.BatchRepository
}

func NewBatchService(repo domain.BatchRepository) *BatchService {
	return &BatchService{repo: repo}
}

func (s *BatchService) ListBatches(
	ctx context.Context,
	materialID, warehouseID, keyword string,
	expired *bool,
	expiryBefore *time.Time,
	page, pageSize int,
) ([]*domain.BatchBalance, int, error) {
	materialID = strings.TrimSpace(materialID)
	warehouseID = strings.TrimSpace(warehouseID)
	if materialID != "" {
		if _, err := uuid.Parse(materialID); err != nil {
			return nil, 0, domain.ErrInvalidInput
		}
	}
	if warehouseID != "" {
		if _, err := uuid.Parse(warehouseID); err != nil {
			return nil, 0, domain.ErrInvalidInput
		}
	}
	tenantID := tenantIDFrom(ctx)
	page, pageSize = normalizePage(page, pageSize)
	return s.repo.ListBatches(ctx, scope.FromActor(ctx, tenantID), tenantID, domain.BatchQuery{
		MaterialID:   materialID,
		WarehouseID:  warehouseID,
		Keyword:      strings.TrimSpace(keyword),
		Expired:      expired,
		ExpiryBefore: expiryBefore,
		Offset:       (page - 1) * pageSize,
		Limit:        pageSize,
	})
}

func (s *BatchService) ListSerials(
	ctx context.Context,
	materialID, warehouseID, batchID, status, keyword string,
	page, pageSize int,
) ([]*domain.SerialRecord, int, error) {
	materialID = strings.TrimSpace(materialID)
	warehouseID = strings.TrimSpace(warehouseID)
	batchID = strings.TrimSpace(batchID)
	status = strings.TrimSpace(status)
	for _, value := range []string{materialID, warehouseID, batchID} {
		if value == "" {
			continue
		}
		if _, err := uuid.Parse(value); err != nil {
			return nil, 0, domain.ErrInvalidInput
		}
	}
	switch status {
	case "", "in_stock", "shipped", "returned_to_supplier":
	default:
		return nil, 0, domain.ErrInvalidInput
	}
	tenantID := tenantIDFrom(ctx)
	page, pageSize = normalizePage(page, pageSize)
	return s.repo.ListSerials(ctx, scope.FromActor(ctx, tenantID), tenantID, domain.SerialQuery{
		MaterialID:  materialID,
		WarehouseID: warehouseID,
		BatchID:     batchID,
		Status:      status,
		Keyword:     strings.TrimSpace(keyword),
		Offset:      (page - 1) * pageSize,
		Limit:       pageSize,
	})
}

func (s *BatchService) Traceability(ctx context.Context, batchID, serialNo, materialID string) (*domain.Traceability, error) {
	batchID = strings.TrimSpace(batchID)
	serialNo = strings.TrimSpace(serialNo)
	materialID = strings.TrimSpace(materialID)
	if (batchID == "" && serialNo == "") || (batchID != "" && serialNo != "") {
		return nil, domain.ErrInvalidInput
	}
	if materialID != "" {
		if _, err := uuid.Parse(materialID); err != nil {
			return nil, domain.ErrInvalidInput
		}
	}
	tenantID := tenantIDFrom(ctx)
	filter := scope.FromActor(ctx, tenantID)
	if batchID != "" {
		if _, err := uuid.Parse(batchID); err != nil {
			return nil, domain.ErrInvalidInput
		}
		return s.repo.TraceBatch(ctx, filter, tenantID, batchID)
	}
	return s.repo.TraceSerial(ctx, filter, tenantID, serialNo, materialID)
}
