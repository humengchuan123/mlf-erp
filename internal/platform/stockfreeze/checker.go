// Package stockfreeze prevents inventory writes while a warehouse stocktake is counting.
package stockfreeze

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ErrFrozen is returned when the warehouse currently has a counting stocktake.
var ErrFrozen = errors.New("warehouse is frozen for stocktake")

func canonicalUUID(value string) string {
	parsed, err := uuid.Parse(value)
	if err != nil {
		return value
	}
	return parsed.String()
}

func warehouseLockKey(tenantID, warehouseID string) string {
	return "stockfreeze:" + canonicalUUID(tenantID) + ":" + canonicalUUID(warehouseID)
}

func validIDs(tenantID, warehouseID string) bool {
	if tenantID == "" || warehouseID == "" {
		return false
	}
	if _, err := uuid.Parse(tenantID); err != nil {
		return false
	}
	if _, err := uuid.Parse(warehouseID); err != nil {
		return false
	}
	return true
}

// LockWarehouseForStocktake takes an exclusive transaction-scoped advisory lock
// for the warehouse so stocktake snapshot creation serializes with in-flight
// inventory writers, which acquire the matching shared lock in EnsureUnfrozen.
// It must be called with a transaction; the lock is released at commit or
// rollback.
func LockWarehouseForStocktake(ctx context.Context, tx pgx.Tx, tenantID, warehouseID string) error {
	if !validIDs(tenantID, warehouseID) {
		return nil
	}
	var locked int
	if err := tx.QueryRow(ctx, `
		SELECT 1 FROM (SELECT pg_advisory_xact_lock(hashtextextended($1, 0))) AS lock`,
		warehouseLockKey(tenantID, warehouseID)).Scan(&locked); err != nil {
		return fmt.Errorf("lock warehouse for stocktake: %w", err)
	}
	return nil
}

// EnsureUnfrozen reports ErrFrozen when the warehouse has a stocktake in the
// counting status. While the caller's transaction is open it holds a shared
// warehouse advisory lock so a concurrent stocktake creation waits for the
// in-flight inventory write instead of racing its snapshot. It must be called
// with a transaction; the lock is released at commit or rollback.
func EnsureUnfrozen(ctx context.Context, tx pgx.Tx, tenantID, warehouseID string) error {
	if tenantID == "" || warehouseID == "" {
		return nil
	}
	// Malformed identifiers are validated later by the business layer; skip the
	// SQL cast here so they surface as domain validation errors, not 500s.
	if !validIDs(tenantID, warehouseID) {
		return nil
	}
	var locked int
	if err := tx.QueryRow(ctx, `
		SELECT 1 FROM (SELECT pg_advisory_xact_lock_shared(hashtextextended($1, 0))) AS lock`,
		warehouseLockKey(tenantID, warehouseID)).Scan(&locked); err != nil {
		return fmt.Errorf("lock warehouse freeze check: %w", err)
	}
	var frozen bool
	if err := tx.QueryRow(ctx, `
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
