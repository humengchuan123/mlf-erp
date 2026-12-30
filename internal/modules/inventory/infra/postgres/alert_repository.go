package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/mlf-erp/mlf-erp/internal/platform/stockalert"
	"github.com/shopspring/decimal"
)

type AlertRepository struct {
	db *pgxpool.Pool
}

func NewAlertRepository(db *pgxpool.Pool) *AlertRepository {
	return &AlertRepository{db: db}
}

func (r *AlertRepository) SaveAlertRule(
	ctx context.Context,
	filter scope.Filter,
	tenantID, userID string,
	rule *domain.AlertRule,
) error {
	if rule == nil || rule.WarehouseID == "" || rule.MaterialID == "" {
		return domain.ErrAlertRuleInvalid
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin save alert rule: %w", err)
	}
	defer tx.Rollback(ctx)

	if err := stockalert.LockMaterial(ctx, tx, tenantID, rule.WarehouseID, rule.MaterialID); err != nil {
		return err
	}

	orgID, warehouseName, err := loadScopedWarehouse(ctx, tx, filter, tenantID, rule.WarehouseID)
	if err != nil {
		return err
	}
	materialOrg, materialCode, materialName, err := loadActiveMaterial(ctx, tx, tenantID, rule.MaterialID)
	if err != nil {
		return err
	}
	if materialOrg != orgID {
		return domain.ErrNotFound
	}
	rule.OrgID = orgID
	rule.WarehouseName = warehouseName
	rule.MaterialCode = materialCode
	rule.MaterialName = materialName

	var maxArg any
	if rule.MaxQty != nil {
		maxArg = rule.MaxQty.String()
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO erp.inventory_alert_rules (
			id, tenant_id, org_id, warehouse_id, material_id,
			min_qty, max_qty, active, created_by, updated_by
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$9)
		ON CONFLICT (tenant_id, warehouse_id, material_id) DO UPDATE
		SET min_qty = EXCLUDED.min_qty,
		    max_qty = EXCLUDED.max_qty,
		    active = EXCLUDED.active,
		    updated_by = EXCLUDED.updated_by,
		    updated_at = now()
		RETURNING id::text, org_id::text, created_by::text, updated_by::text, created_at, updated_at`,
		rule.ID, tenantID, orgID, rule.WarehouseID, rule.MaterialID,
		rule.MinQty.String(), maxArg, rule.Active, userID,
	).Scan(&rule.ID, &rule.OrgID, &rule.CreatedBy, &rule.UpdatedBy, &rule.CreatedAt, &rule.UpdatedAt)
	if err != nil {
		return fmt.Errorf("upsert alert rule: %w", mapOpsDBError(err))
	}
	if err := stockalert.Evaluate(ctx, tx, tenantID, rule.WarehouseID, []string{rule.MaterialID}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit alert rule: %w", err)
	}
	return nil
}

func (r *AlertRepository) ListAlertRules(
	ctx context.Context,
	filter scope.Filter,
	tenantID, warehouseID, materialID string,
	active *bool,
	offset, limit int,
) ([]*domain.AlertRule, int, error) {
	args := []any{tenantID}
	where := "r.tenant_id = $1"
	if warehouseID != "" {
		args = append(args, warehouseID)
		where += fmt.Sprintf(" AND r.warehouse_id = $%d", len(args))
	}
	if materialID != "" {
		args = append(args, materialID)
		where += fmt.Sprintf(" AND r.material_id = $%d", len(args))
	}
	if active != nil {
		args = append(args, *active)
		where += fmt.Sprintf(" AND r.active = $%d", len(args))
	}
	where, args = appendOrgScope(where, args, "r", filter)

	var total int
	if err := r.db.QueryRow(ctx, `SELECT count(*) FROM erp.inventory_alert_rules r WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count alert rules: %w", err)
	}
	query := `
		SELECT r.id::text, r.tenant_id::text, r.org_id::text, r.warehouse_id::text,
		       COALESCE(w.name, ''), r.material_id::text, COALESCE(m.code, ''), COALESCE(m.name, ''),
		       r.min_qty::text, r.max_qty::text, r.active,
		       r.created_by::text, r.updated_by::text, r.created_at, r.updated_at
		FROM erp.inventory_alert_rules r
		LEFT JOIN erp.warehouses w ON w.tenant_id = r.tenant_id AND w.id = r.warehouse_id
		LEFT JOIN erp.materials m ON m.tenant_id = r.tenant_id AND m.id = r.material_id
		WHERE ` + where +
		fmt.Sprintf(` ORDER BY w.code, m.code, r.id LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2)
	dataArgs := append(append([]any{}, args...), limit, offset)
	rows, err := r.db.Query(ctx, query, dataArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list alert rules: %w", mapOpsDBError(err))
	}
	defer rows.Close()

	items := make([]*domain.AlertRule, 0)
	for rows.Next() {
		item := &domain.AlertRule{}
		var minRaw string
		var maxRaw *string
		if err := rows.Scan(
			&item.ID, &item.TenantID, &item.OrgID, &item.WarehouseID,
			&item.WarehouseName, &item.MaterialID, &item.MaterialCode, &item.MaterialName,
			&minRaw, &maxRaw, &item.Active,
			&item.CreatedBy, &item.UpdatedBy, &item.CreatedAt, &item.UpdatedAt,
		); err != nil {
			return nil, 0, fmt.Errorf("scan alert rule: %w", err)
		}
		item.MinQty = decimal.RequireFromString(minRaw)
		if maxRaw != nil {
			parsed := decimal.RequireFromString(*maxRaw)
			item.MaxQty = &parsed
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate alert rules: %w", err)
	}
	return items, total, nil
}

func (r *AlertRepository) ListAlerts(
	ctx context.Context,
	filter scope.Filter,
	tenantID, status, alertType, warehouseID, materialID string,
	offset, limit int,
) ([]*domain.StockAlert, int, error) {
	args := []any{tenantID}
	where := "a.tenant_id = $1"
	if status != "" {
		args = append(args, status)
		where += fmt.Sprintf(" AND a.status = $%d", len(args))
	}
	if alertType != "" {
		args = append(args, alertType)
		where += fmt.Sprintf(" AND a.alert_type = $%d", len(args))
	}
	if warehouseID != "" {
		args = append(args, warehouseID)
		where += fmt.Sprintf(" AND a.warehouse_id = $%d", len(args))
	}
	if materialID != "" {
		args = append(args, materialID)
		where += fmt.Sprintf(" AND a.material_id = $%d", len(args))
	}
	where, args = appendOrgScope(where, args, "r", filter)

	var total int
	if err := r.db.QueryRow(ctx, `
		SELECT count(*)
		FROM erp.inventory_stock_alerts a
		JOIN erp.inventory_alert_rules r ON r.tenant_id = a.tenant_id AND r.id = a.rule_id
		WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count stock alerts: %w", err)
	}
	query := `
		SELECT a.id::text, a.tenant_id::text, a.rule_id::text, a.warehouse_id::text,
		       COALESCE(w.name, ''), a.material_id::text, COALESCE(m.code, ''), COALESCE(m.name, ''),
		       a.alert_type, a.status, a.available_qty::text,
		       r.min_qty::text, r.max_qty::text,
		       a.triggered_at, a.resolved_at, a.updated_at
		FROM erp.inventory_stock_alerts a
		JOIN erp.inventory_alert_rules r ON r.tenant_id = a.tenant_id AND r.id = a.rule_id
		LEFT JOIN erp.warehouses w ON w.tenant_id = a.tenant_id AND w.id = a.warehouse_id
		LEFT JOIN erp.materials m ON m.tenant_id = a.tenant_id AND m.id = a.material_id
		WHERE ` + where +
		fmt.Sprintf(` ORDER BY (a.status = 'active') DESC, a.triggered_at DESC, a.id DESC LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2)
	dataArgs := append(append([]any{}, args...), limit, offset)
	rows, err := r.db.Query(ctx, query, dataArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list stock alerts: %w", mapOpsDBError(err))
	}
	defer rows.Close()

	items := make([]*domain.StockAlert, 0)
	for rows.Next() {
		item := &domain.StockAlert{}
		var availableRaw, minRaw string
		var maxRaw *string
		if err := rows.Scan(
			&item.ID, &item.TenantID, &item.RuleID, &item.WarehouseID,
			&item.WarehouseName, &item.MaterialID, &item.MaterialCode, &item.MaterialName,
			&item.AlertType, &item.Status, &availableRaw,
			&minRaw, &maxRaw,
			&item.TriggeredAt, &item.ResolvedAt, &item.UpdatedAt,
		); err != nil {
			return nil, 0, fmt.Errorf("scan stock alert: %w", err)
		}
		item.AvailableQty = decimal.RequireFromString(availableRaw)
		item.MinQty = decimal.RequireFromString(minRaw)
		if maxRaw != nil {
			parsed := decimal.RequireFromString(*maxRaw)
			item.MaxQty = &parsed
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate stock alerts: %w", err)
	}
	return items, total, nil
}
