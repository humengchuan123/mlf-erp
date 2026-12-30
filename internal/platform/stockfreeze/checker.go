// Package stockfreeze prevents inventory writes while a warehouse stocktake is counting.
package stockfreeze

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// ErrFrozen is returned when the warehouse currently has a counting stocktake.
var ErrFrozen = errors.New("warehouse is frozen for stocktake")

// Querier is the subset of pgx used by EnsureUnfrozen. Both a pool and a
// transaction satisfy it.
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// EnsureUnfrozen reports ErrFrozen when the warehouse has a stocktake in the
// counting status. Empty identifiers are treated as unfrozen so callers can
// validate input separately.
func EnsureUnfrozen(ctx context.Context, q Querier, tenantID, warehouseID string) error {
	if tenantID == "" || warehouseID == "" {
		return nil
	}
	var frozen bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM erp.inventory_stocktakes
			WHERE tenant_id = $1 AND warehouse_id = $2 AND status = 'counting'
		)`, tenantID, warehouseID).Scan(&frozen); err != nil {
		return err
	}
	if frozen {
		return ErrFrozen
	}
	return nil
}
