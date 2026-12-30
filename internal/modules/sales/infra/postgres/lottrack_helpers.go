package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mlf-erp/mlf-erp/internal/modules/sales/domain"
)

type materialTracking struct {
	BatchManaged  bool
	SerialManaged bool
	ShelfLifeDays int
}

func loadMaterialTracking(
	ctx context.Context,
	q querier,
	tenantID string,
	materialIDs []string,
) (map[string]materialTracking, error) {
	tracking := make(map[string]materialTracking, len(materialIDs))
	for _, materialID := range materialIDs {
		if _, exists := tracking[materialID]; exists {
			continue
		}
		var item materialTracking
		err := q.QueryRow(ctx, `
			SELECT batch_managed, serial_managed, shelf_life_days
			FROM erp.materials
			WHERE tenant_id = $1 AND id = $2`,
			tenantID, materialID,
		).Scan(&item.BatchManaged, &item.SerialManaged, &item.ShelfLifeDays)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrInvalidInput
		}
		if err != nil {
			return nil, fmt.Errorf("load material tracking: %w", err)
		}
		tracking[materialID] = item
	}
	return tracking, nil
}

func nullableTime(value sql.NullTime) *time.Time {
	if !value.Valid {
		return nil
	}
	result := value.Time
	return &result
}

func nullableLotDate(value *time.Time) any {
	if value == nil || value.IsZero() {
		return nil
	}
	return *value
}

// isExpiredOn reports whether expiryDate is strictly before the given
// YYYY-MM-DD shipment date. A nil expiry date never expires.
func isExpiredOn(expiryDate *time.Time, shipmentDate string) bool {
	if expiryDate == nil || expiryDate.IsZero() {
		return false
	}
	return expiryDate.Format("2006-01-02") < shipmentDate
}
