package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mlf-erp/mlf-erp/internal/modules/purchase/domain"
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

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func nullableDate(value *time.Time) any {
	if value == nil || value.IsZero() {
		return nil
	}
	return *value
}

func nullableTime(value sql.NullTime) *time.Time {
	if !value.Valid {
		return nil
	}
	result := value.Time
	return &result
}

// mergeBatchDate fills a missing date from incoming and rejects two different
// non-nil dates. Calendar-day comparison ignores timezone/time-of-day noise.
func mergeBatchDate(existing, incoming *time.Time) (*time.Time, bool) {
	if incoming == nil || incoming.IsZero() {
		return existing, true
	}
	if existing == nil || existing.IsZero() {
		return incoming, true
	}
	if existing.Format("2006-01-02") != incoming.Format("2006-01-02") {
		return existing, false
	}
	return existing, true
}
