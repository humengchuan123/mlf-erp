package postgres

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/shopspring/decimal"
)

type balanceKey struct {
	WarehouseID string
	MaterialID  string
}

type balanceState struct {
	OrgID     string
	OnHand    decimal.Decimal
	Reserved  decimal.Decimal
	Available decimal.Decimal
	AvgCost   decimal.Decimal
	Exists    bool
}

func pgConstraintName(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.ConstraintName
	}
	return ""
}

func mapOpsDBError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			return domain.ErrConflict
		case "23503", "23514", "22P02", "22003", "23502":
			return domain.ErrInvalidInput
		}
	}
	return err
}

func loadScopedWarehouse(
	ctx context.Context,
	tx pgx.Tx,
	filter scope.Filter,
	tenantID, warehouseID string,
) (orgID, name string, err error) {
	args := []any{tenantID, warehouseID}
	where := "w.tenant_id = $1 AND w.id = $2 AND w.status = 'active'"
	where, args = appendOrgScope(where, args, "w", filter)
	err = tx.QueryRow(ctx, `
		SELECT w.org_id::text, w.name
		FROM erp.warehouses w
		WHERE `+where, args...).Scan(&orgID, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", domain.ErrNotFound
	}
	if err != nil {
		return "", "", fmt.Errorf("load warehouse: %w", mapOpsDBError(err))
	}
	return orgID, name, nil
}

func loadActiveMaterial(ctx context.Context, tx pgx.Tx, tenantID, materialID string) (orgID, code, name string, err error) {
	err = tx.QueryRow(ctx, `
		SELECT org_id::text, code, name FROM erp.materials
		WHERE tenant_id = $1 AND id = $2 AND status = 'active'`,
		tenantID, materialID).Scan(&orgID, &code, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", "", domain.ErrNotFound
	}
	if err != nil {
		return "", "", "", fmt.Errorf("load material: %w", mapOpsDBError(err))
	}
	return orgID, code, name, nil
}

type materialTrackingFlags struct {
	BatchManaged  bool
	SerialManaged bool
}

func loadMaterialTrackingFlags(
	ctx context.Context,
	q interface {
		QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	},
	tenantID, materialID string,
) (materialTrackingFlags, error) {
	var flags materialTrackingFlags
	err := q.QueryRow(ctx, `
		SELECT batch_managed, serial_managed
		FROM erp.materials
		WHERE tenant_id = $1 AND id = $2`,
		tenantID, materialID,
	).Scan(&flags.BatchManaged, &flags.SerialManaged)
	if errors.Is(err, pgx.ErrNoRows) {
		return flags, domain.ErrNotFound
	}
	if err != nil {
		return flags, fmt.Errorf("load material tracking: %w", mapOpsDBError(err))
	}
	return flags, nil
}

func lockBalanceRow(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, warehouseID, materialID string,
) (balanceState, bool, error) {
	var onHandRaw, reservedRaw, availableRaw, avgCostRaw, orgID string
	err := tx.QueryRow(ctx, `
		SELECT org_id::text, on_hand::text, reserved::text, available::text, avg_cost::text
		FROM erp.inventory_balances
		WHERE tenant_id = $1 AND warehouse_id = $2 AND material_id = $3
		FOR UPDATE`, tenantID, warehouseID, materialID).Scan(
		&orgID, &onHandRaw, &reservedRaw, &availableRaw, &avgCostRaw,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return balanceState{}, false, nil
	}
	if err != nil {
		return balanceState{}, false, fmt.Errorf("lock inventory balance: %w", err)
	}
	return balanceState{
		OrgID:     orgID,
		OnHand:    decimal.RequireFromString(onHandRaw),
		Reserved:  decimal.RequireFromString(reservedRaw),
		Available: decimal.RequireFromString(availableRaw),
		AvgCost:   decimal.RequireFromString(avgCostRaw),
		Exists:    true,
	}, true, nil
}

func uniqueMaterials(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}
