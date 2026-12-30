package postgres

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	glpost "github.com/mlf-erp/mlf-erp/internal/modules/gl/infra/postgres"
	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/costperiod"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/mlf-erp/mlf-erp/internal/platform/stockfreeze"
	"github.com/shopspring/decimal"
)

type CostRepository struct {
	db *pgxpool.Pool
}

func NewCostRepository(db *pgxpool.Pool) *CostRepository {
	return &CostRepository{db: db}
}

// CreateCostAdjustment posts a cost adjustment inside a single transaction and
// hydrates the passed adjustment (header, lines and joined names) in place.
func (r *CostRepository) CreateCostAdjustment(
	ctx context.Context,
	filter scope.Filter,
	tenantID, userID string,
	adjustment *domain.CostAdjustment,
	voucherCode string,
) error {
	if adjustment == nil || len(adjustment.Lines) == 0 {
		return domain.ErrAdjustmentInvalid
	}

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin cost adjustment: %w", err)
	}
	defer tx.Rollback(ctx)

	if err := costperiod.EnsureOpen(ctx, tx, tenantID, adjustment.AdjustmentDate); err != nil {
		return err
	}
	for _, line := range adjustment.Lines {
		if line == nil {
			return domain.ErrAdjustmentInvalid
		}
		if err := stockfreeze.EnsureUnfrozen(ctx, tx, tenantID, line.WarehouseID); err != nil {
			return err
		}
	}

	lines := make([]*domain.CostAdjustmentLine, len(adjustment.Lines))
	for i, line := range adjustment.Lines {
		if line == nil {
			return domain.ErrAdjustmentInvalid
		}
		lines[i] = line
	}
	sort.SliceStable(lines, func(i, j int) bool {
		if lines[i].WarehouseID != lines[j].WarehouseID {
			return lines[i].WarehouseID < lines[j].WarehouseID
		}
		return lines[i].MaterialID < lines[j].MaterialID
	})

	total := decimal.Zero
	orgSet := false
	for _, line := range lines {
		var orgID, warehouseName, materialCode, materialName string
		lookupArgs := []any{tenantID, line.WarehouseID, line.MaterialID}
		lookupWhere := "w.tenant_id = $1 AND w.id = $2"
		lookupWhere, lookupArgs = appendOrgScope(lookupWhere, lookupArgs, "w", filter)
		err := tx.QueryRow(ctx, `
			SELECT w.org_id::text, w.name, m.code, m.name
			FROM erp.warehouses w
			JOIN erp.materials m ON m.tenant_id = w.tenant_id AND m.id = $3
			WHERE `+lookupWhere, lookupArgs...,
		).Scan(&orgID, &warehouseName, &materialCode, &materialName)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("load cost adjustment warehouse/material: %w", mapCostDBError(err))
		}
		if !orgSet {
			adjustment.OrgID = orgID
			orgSet = true
		} else if adjustment.OrgID != orgID {
			return domain.ErrAdjustmentInvalid
		}
		line.WarehouseName = warehouseName
		line.MaterialCode = materialCode
		line.MaterialName = materialName

		var onHandRaw, oldAvgCostRaw string
		err = tx.QueryRow(ctx, `
			SELECT on_hand::text, avg_cost::text
			FROM erp.inventory_balances
			WHERE tenant_id = $1 AND warehouse_id = $2 AND material_id = $3
			FOR UPDATE`,
			tenantID, line.WarehouseID, line.MaterialID,
		).Scan(&onHandRaw, &oldAvgCostRaw)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrAdjustmentInvalid
		}
		if err != nil {
			return fmt.Errorf("lock cost adjustment balance: %w", mapCostDBError(err))
		}

		onHand := decimal.RequireFromString(onHandRaw)
		oldAvgCost := decimal.RequireFromString(oldAvgCostRaw)
		oldValue, newValue, amount, err := domain.ComputeAdjustment(onHand, oldAvgCost, line.NewAvgCost)
		if errors.Is(err, domain.ErrLineInvalid) || errors.Is(err, domain.ErrNoChange) {
			return domain.ErrAdjustmentInvalid
		}
		if err != nil {
			return err
		}
		line.OnHand = onHand
		line.OldAvgCost = oldAvgCost
		line.OldValue = oldValue
		line.NewValue = newValue
		line.Amount = amount
		total = total.Add(amount)
	}
	total = total.Round(4)

	adjustment.TotalAmount = total
	adjustment.LineCount = len(lines)
	adjustment.VoucherCode = ""

	var createdAt time.Time
	err = tx.QueryRow(ctx, `
		INSERT INTO erp.inventory_cost_adjustments (
			id, tenant_id, org_id, code, adjustment_date, reason,
			total_amount, voucher_code, created_by
		) VALUES ($1,$2,$3,$4,$5,$6,$7,'',$8)
		RETURNING created_at`,
		adjustment.ID, tenantID, adjustment.OrgID, adjustment.Code,
		adjustment.AdjustmentDate, adjustment.Reason, total.String(), userID,
	).Scan(&createdAt)
	if err != nil {
		return fmt.Errorf("insert cost adjustment: %w", mapCostDBError(err))
	}
	adjustment.CreatedAt = createdAt

	for _, line := range lines {
		line.ID = uuid.NewString()
		line.TenantID = tenantID
		line.AdjustmentID = adjustment.ID
	}

	for _, line := range lines {
		tag, err := tx.Exec(ctx, `
			UPDATE erp.inventory_balances
			SET avg_cost = $4, updated_at = now()
			WHERE tenant_id = $1 AND warehouse_id = $2 AND material_id = $3`,
			tenantID, line.WarehouseID, line.MaterialID, line.NewAvgCost.String(),
		)
		if err != nil {
			return fmt.Errorf("update cost adjustment balance: %w", mapCostDBError(err))
		}
		if tag.RowsAffected() != 1 {
			return domain.ErrAdjustmentInvalid
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO erp.inventory_transactions (
				id, tenant_id, org_id, warehouse_id, material_id, direction, biz_type,
				biz_id, biz_code, quantity, unit_cost, amount, occurred_at, created_by
			) VALUES (
				$1,$2,$3,$4,$5,'adjust','cost_adjustment',$6,$7,0,$8,$9,
				($10::date + time '12:00'), $11
			)`,
			uuid.NewString(), tenantID, adjustment.OrgID, line.WarehouseID, line.MaterialID,
			adjustment.ID, adjustment.Code, line.NewAvgCost.String(), line.Amount.String(),
			adjustment.AdjustmentDate, userID,
		); err != nil {
			return fmt.Errorf("insert cost adjustment transaction: %w", mapCostDBError(err))
		}

		var lineCreatedAt time.Time
		if err := tx.QueryRow(ctx, `
			INSERT INTO erp.inventory_cost_adjustment_lines (
				id, tenant_id, adjustment_id, line_no, warehouse_id, material_id,
				on_hand, old_avg_cost, new_avg_cost, old_value, new_value, amount, remark
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
			RETURNING created_at`,
			line.ID, tenantID, adjustment.ID, line.LineNo, line.WarehouseID, line.MaterialID,
			line.OnHand.String(), line.OldAvgCost.String(), line.NewAvgCost.String(),
			line.OldValue.String(), line.NewValue.String(), line.Amount.String(), line.Remark,
		).Scan(&lineCreatedAt); err != nil {
			return fmt.Errorf("insert cost adjustment line: %w", mapCostDBError(err))
		}
		line.CreatedAt = lineCreatedAt
	}

	if total.IsZero() {
		if err := glpost.CheckPeriodOpen(ctx, tx, tenantID, adjustment.AdjustmentDate); err != nil {
			return fmt.Errorf("check cost adjustment period: %w", err)
		}
		adjustment.VoucherCode = ""
	} else {
		if err := glpost.PostCostAdjustment(ctx, tx, glpost.CostAdjustmentPosting{
			TenantID:    tenantID,
			OrgID:       adjustment.OrgID,
			VoucherCode: voucherCode,
			SourceID:    adjustment.ID,
			SourceCode:  adjustment.Code,
			CreatedBy:   userID,
			VoucherDate: adjustment.AdjustmentDate,
			Amount:      total,
		}); err != nil {
			return fmt.Errorf("post cost adjustment voucher: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE erp.inventory_cost_adjustments
			SET voucher_code = $2
			WHERE tenant_id = $1 AND id = $3`,
			tenantID, voucherCode, adjustment.ID,
		); err != nil {
			return fmt.Errorf("update cost adjustment voucher code: %w", mapCostDBError(err))
		}
		adjustment.VoucherCode = voucherCode
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit cost adjustment: %w", err)
	}
	return nil
}

func (r *CostRepository) GetCostAdjustment(
	ctx context.Context,
	filter scope.Filter,
	tenantID, id string,
) (*domain.CostAdjustment, error) {
	args := []any{tenantID, id}
	where := "a.tenant_id = $1 AND a.id = $2"
	where, args = appendOrgScope(where, args, "a", filter)

	var item domain.CostAdjustment
	var totalRaw string
	err := r.db.QueryRow(ctx, `
		SELECT a.id::text, a.tenant_id::text, a.org_id::text, a.code,
		       a.adjustment_date, a.reason, a.total_amount::text, a.voucher_code,
		       a.created_by::text, a.created_at
		FROM erp.inventory_cost_adjustments a
		WHERE `+where, args...).Scan(
		&item.ID, &item.TenantID, &item.OrgID, &item.Code,
		&item.AdjustmentDate, &item.Reason, &totalRaw, &item.VoucherCode,
		&item.CreatedBy, &item.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get cost adjustment: %w", mapCostDBError(err))
	}
	item.TotalAmount = decimal.RequireFromString(totalRaw)

	lines, err := r.loadCostAdjustmentLines(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	item.Lines = lines
	item.LineCount = len(lines)
	return &item, nil
}

func (r *CostRepository) loadCostAdjustmentLines(
	ctx context.Context,
	tenantID, adjustmentID string,
) ([]*domain.CostAdjustmentLine, error) {
	rows, err := r.db.Query(ctx, `
		SELECT l.id::text, l.tenant_id::text, l.adjustment_id::text, l.line_no,
		       l.warehouse_id::text, COALESCE(w.name, ''), l.material_id::text, COALESCE(m.code, ''), COALESCE(m.name, ''),
		       l.on_hand::text, l.old_avg_cost::text, l.new_avg_cost::text,
		       l.old_value::text, l.new_value::text, l.amount::text, l.remark, l.created_at
		FROM erp.inventory_cost_adjustment_lines l
		LEFT JOIN erp.warehouses w ON w.tenant_id = l.tenant_id AND w.id = l.warehouse_id
		LEFT JOIN erp.materials m ON m.tenant_id = l.tenant_id AND m.id = l.material_id
		WHERE l.tenant_id = $1 AND l.adjustment_id = $2
		ORDER BY l.line_no`, tenantID, adjustmentID)
	if err != nil {
		return nil, fmt.Errorf("list cost adjustment lines: %w", mapCostDBError(err))
	}
	defer rows.Close()

	lines := make([]*domain.CostAdjustmentLine, 0)
	for rows.Next() {
		item := &domain.CostAdjustmentLine{}
		var onHand, oldAvgCost, newAvgCost, oldValue, newValue, amount string
		if err := rows.Scan(
			&item.ID, &item.TenantID, &item.AdjustmentID, &item.LineNo,
			&item.WarehouseID, &item.WarehouseName, &item.MaterialID, &item.MaterialCode, &item.MaterialName,
			&onHand, &oldAvgCost, &newAvgCost, &oldValue, &newValue, &amount,
			&item.Remark, &item.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan cost adjustment line: %w", err)
		}
		item.OnHand = decimal.RequireFromString(onHand)
		item.OldAvgCost = decimal.RequireFromString(oldAvgCost)
		item.NewAvgCost = decimal.RequireFromString(newAvgCost)
		item.OldValue = decimal.RequireFromString(oldValue)
		item.NewValue = decimal.RequireFromString(newValue)
		item.Amount = decimal.RequireFromString(amount)
		lines = append(lines, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate cost adjustment lines: %w", err)
	}
	return lines, nil
}

func (r *CostRepository) ListCostAdjustments(
	ctx context.Context,
	filter scope.Filter,
	tenantID string,
	dateFrom, dateTo time.Time,
	keyword string,
	offset, limit int,
) ([]*domain.CostAdjustment, int, error) {
	args := []any{tenantID}
	where := "a.tenant_id = $1"
	if !dateFrom.IsZero() {
		args = append(args, dateFrom)
		where += fmt.Sprintf(" AND a.adjustment_date >= $%d::date", len(args))
	}
	if !dateTo.IsZero() {
		args = append(args, dateTo)
		where += fmt.Sprintf(" AND a.adjustment_date <= $%d::date", len(args))
	}
	if keyword != "" {
		args = append(args, "%"+keyword+"%")
		where += fmt.Sprintf(" AND (a.code ILIKE $%d OR a.reason ILIKE $%d)", len(args), len(args))
	}
	where, args = appendOrgScope(where, args, "a", filter)

	var total int
	if err := r.db.QueryRow(ctx, `
		SELECT count(*) FROM erp.inventory_cost_adjustments a
		WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count cost adjustments: %w", err)
	}

	query := `
		SELECT a.id::text, a.tenant_id::text, a.org_id::text, a.code,
		       a.adjustment_date, a.reason, a.total_amount::text, a.voucher_code,
		       a.created_by::text, a.created_at,
		       (SELECT count(*) FROM erp.inventory_cost_adjustment_lines l
		        WHERE l.tenant_id = a.tenant_id AND l.adjustment_id = a.id)
		FROM erp.inventory_cost_adjustments a
		WHERE ` + where +
		fmt.Sprintf(` ORDER BY a.adjustment_date DESC, a.code DESC, a.created_at DESC LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2)
	dataArgs := append(append([]any{}, args...), limit, offset)

	rows, err := r.db.Query(ctx, query, dataArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list cost adjustments: %w", err)
	}
	defer rows.Close()

	items := make([]*domain.CostAdjustment, 0)
	for rows.Next() {
		item := &domain.CostAdjustment{}
		var totalRaw string
		if err := rows.Scan(
			&item.ID, &item.TenantID, &item.OrgID, &item.Code,
			&item.AdjustmentDate, &item.Reason, &totalRaw, &item.VoucherCode,
			&item.CreatedBy, &item.CreatedAt, &item.LineCount,
		); err != nil {
			return nil, 0, fmt.Errorf("scan cost adjustment: %w", err)
		}
		item.TotalAmount = decimal.RequireFromString(totalRaw)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate cost adjustments: %w", err)
	}
	return items, total, nil
}

const valuationFromSQL = `
	FROM erp.inventory_balances b
	LEFT JOIN erp.warehouses w ON w.tenant_id = b.tenant_id AND w.id = b.warehouse_id
	LEFT JOIN erp.materials m ON m.tenant_id = b.tenant_id AND m.id = b.material_id`

func (r *CostRepository) ListValuation(
	ctx context.Context,
	filter scope.Filter,
	tenantID, warehouseID, materialID, keyword string,
	offset, limit int,
) ([]*domain.ValuationRow, int, decimal.Decimal, error) {
	args := []any{tenantID}
	where := "b.tenant_id = $1"
	where, args = appendInventoryFilters(where, args, "b", filter, warehouseID, materialID, keyword)

	var total int
	if err := r.db.QueryRow(ctx, `SELECT count(*)`+valuationFromSQL+` WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, decimal.Zero, fmt.Errorf("count inventory valuation: %w", err)
	}

	var totalValueRaw string
	if err := r.db.QueryRow(ctx,
		`SELECT COALESCE(SUM(round(b.on_hand * b.avg_cost, 4)), 0)::text`+valuationFromSQL+` WHERE `+where,
		args...,
	).Scan(&totalValueRaw); err != nil {
		return nil, 0, decimal.Zero, fmt.Errorf("sum inventory valuation: %w", err)
	}
	totalValue := decimal.RequireFromString(totalValueRaw)

	query := `
		SELECT b.tenant_id::text, b.org_id::text, b.warehouse_id::text, COALESCE(w.name, ''),
		       b.material_id::text, COALESCE(m.code, ''), COALESCE(m.name, ''), b.on_hand::text, b.avg_cost::text,
		       round(b.on_hand * b.avg_cost, 4)::text, b.updated_at` + valuationFromSQL + `
		WHERE ` + where +
		fmt.Sprintf(` ORDER BY w.code, m.code LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2)
	dataArgs := append(append([]any{}, args...), limit, offset)

	rows, err := r.db.Query(ctx, query, dataArgs...)
	if err != nil {
		return nil, 0, decimal.Zero, fmt.Errorf("list inventory valuation: %w", err)
	}
	defer rows.Close()

	items := make([]*domain.ValuationRow, 0)
	for rows.Next() {
		item := &domain.ValuationRow{}
		var onHand, avgCost, value string
		if err := rows.Scan(
			&item.TenantID, &item.OrgID, &item.WarehouseID, &item.WarehouseName,
			&item.MaterialID, &item.MaterialCode, &item.MaterialName,
			&onHand, &avgCost, &value, &item.UpdatedAt,
		); err != nil {
			return nil, 0, decimal.Zero, fmt.Errorf("scan inventory valuation: %w", err)
		}
		item.OnHand = decimal.RequireFromString(onHand)
		item.AvgCost = decimal.RequireFromString(avgCost)
		item.Value = decimal.RequireFromString(value)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, decimal.Zero, fmt.Errorf("iterate inventory valuation: %w", err)
	}
	return items, total, totalValue, nil
}

const cogsFromSQL = `
	FROM erp.sales_shipment_lines l
	JOIN erp.sales_shipments s ON s.tenant_id = l.tenant_id AND s.id = l.shipment_id
	JOIN erp.sales_orders o ON o.tenant_id = s.tenant_id AND o.id = s.order_id
	JOIN erp.sales_order_lines ol ON ol.tenant_id = l.tenant_id AND ol.id = l.order_line_id
	LEFT JOIN erp.warehouses w ON w.tenant_id = s.tenant_id AND w.id = s.warehouse_id
	LEFT JOIN erp.materials m ON m.tenant_id = l.tenant_id AND m.id = l.material_id`

func (r *CostRepository) ListCOGS(
	ctx context.Context,
	filter scope.Filter,
	tenantID string,
	dateFrom, dateTo time.Time,
	warehouseID, materialID, keyword string,
	offset, limit int,
) ([]*domain.COGSRow, int, decimal.Decimal, error) {
	args := []any{tenantID}
	where := "s.tenant_id = $1"
	if !dateFrom.IsZero() {
		args = append(args, dateFrom)
		where += fmt.Sprintf(" AND s.shipment_date >= $%d::date", len(args))
	}
	if !dateTo.IsZero() {
		args = append(args, dateTo)
		where += fmt.Sprintf(" AND s.shipment_date <= $%d::date", len(args))
	}
	if warehouseID != "" {
		args = append(args, warehouseID)
		where += fmt.Sprintf(" AND s.warehouse_id = $%d", len(args))
	}
	if materialID != "" {
		args = append(args, materialID)
		where += fmt.Sprintf(" AND l.material_id = $%d", len(args))
	}
	if keyword != "" {
		args = append(args, "%"+keyword+"%")
		where += fmt.Sprintf(
			" AND (s.code ILIKE $%d OR w.code ILIKE $%d OR w.name ILIKE $%d OR m.code ILIKE $%d OR m.name ILIKE $%d)",
			len(args), len(args), len(args), len(args), len(args),
		)
	}
	where, args = appendOrgScope(where, args, "s", filter)

	var total int
	if err := r.db.QueryRow(ctx, `SELECT count(*)`+cogsFromSQL+` WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, decimal.Zero, fmt.Errorf("count inventory cogs: %w", err)
	}

	var totalCostRaw string
	if err := r.db.QueryRow(ctx,
		`SELECT COALESCE(SUM(l.cost_amount), 0)::text`+cogsFromSQL+` WHERE `+where,
		args...,
	).Scan(&totalCostRaw); err != nil {
		return nil, 0, decimal.Zero, fmt.Errorf("sum inventory cogs: %w", err)
	}
	totalCost := decimal.RequireFromString(totalCostRaw)

	query := `
		SELECT s.id::text, s.code, s.shipment_date,
		       s.warehouse_id::text, COALESCE(w.name, ''),
		       l.material_id::text, COALESCE(m.code, ''), COALESCE(m.name, ''),
		       l.quantity::text, l.unit_cost::text, l.cost_amount::text,
		       o.id::text, o.code` + cogsFromSQL + `
		WHERE ` + where +
		fmt.Sprintf(` ORDER BY s.shipment_date DESC, s.code, ol.line_no LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2)
	dataArgs := append(append([]any{}, args...), limit, offset)

	rows, err := r.db.Query(ctx, query, dataArgs...)
	if err != nil {
		return nil, 0, decimal.Zero, fmt.Errorf("list inventory cogs: %w", err)
	}
	defer rows.Close()

	items := make([]*domain.COGSRow, 0)
	for rows.Next() {
		item := &domain.COGSRow{}
		var quantity, unitCost, costAmount string
		if err := rows.Scan(
			&item.ShipmentID, &item.ShipmentCode, &item.ShipmentDate,
			&item.WarehouseID, &item.WarehouseName,
			&item.MaterialID, &item.MaterialCode, &item.MaterialName,
			&quantity, &unitCost, &costAmount,
			&item.OrderID, &item.OrderCode,
		); err != nil {
			return nil, 0, decimal.Zero, fmt.Errorf("scan inventory cogs: %w", err)
		}
		item.Quantity = decimal.RequireFromString(quantity)
		item.UnitCost = decimal.RequireFromString(unitCost)
		item.CostAmount = decimal.RequireFromString(costAmount)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, decimal.Zero, fmt.Errorf("iterate inventory cogs: %w", err)
	}
	return items, total, totalCost, nil
}

func (r *CostRepository) Reconciliation(
	ctx context.Context,
	filter scope.Filter,
	tenantID string,
	asOf time.Time,
) (*domain.Reconciliation, error) {
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return nil, fmt.Errorf("begin reconciliation: %w", err)
	}
	defer tx.Rollback(ctx)

	inventoryValues := make(map[string]decimal.Decimal)
	orgNames := make(map[string]string)

	inventoryArgs := []any{tenantID}
	inventoryWhere := "b.tenant_id = $1"
	inventoryWhere, inventoryArgs = appendOrgScope(inventoryWhere, inventoryArgs, "b", filter)
	inventoryRows, err := tx.Query(ctx, `
		SELECT b.org_id::text, o.name,
		       COALESCE(SUM(round(b.on_hand * b.avg_cost, 4)), 0)::text
		FROM erp.inventory_balances b
		JOIN erp.organizations o ON o.tenant_id = b.tenant_id AND o.id = b.org_id
		WHERE `+inventoryWhere+`
		GROUP BY b.org_id, o.name`, inventoryArgs...)
	if err != nil {
		return nil, fmt.Errorf("reconcile inventory by organization: %w", err)
	}
	defer inventoryRows.Close()

	for inventoryRows.Next() {
		var orgID, name, valueRaw string
		if err := inventoryRows.Scan(&orgID, &name, &valueRaw); err != nil {
			return nil, fmt.Errorf("scan inventory reconciliation: %w", err)
		}
		inventoryValues[orgID] = decimal.RequireFromString(valueRaw)
		orgNames[orgID] = name
	}
	if err := inventoryRows.Err(); err != nil {
		inventoryRows.Close()
		return nil, fmt.Errorf("iterate inventory reconciliation: %w", err)
	}
	inventoryRows.Close()

	// Compare the current posted ledger, including future-dated vouchers, with
	// the current inventory balances. asOf is only the report timestamp and is
	// not a voucher-date cutoff.
	glValues := make(map[string]decimal.Decimal)
	glArgs := []any{tenantID}
	glWhere := "v.tenant_id = $1 AND v.status IN ('posted', 'reversed')"
	glWhere, glArgs = appendOrgScope(glWhere, glArgs, "v", filter)
	glRows, err := tx.Query(ctx, `
		SELECT v.org_id::text, COALESCE(o.name, ''),
		       COALESCE(SUM(l.debit - l.credit), 0)::text
		FROM erp.gl_vouchers v
		JOIN erp.gl_voucher_lines l ON l.tenant_id = v.tenant_id AND l.voucher_id = v.id
		JOIN erp.gl_account_mappings gm ON gm.tenant_id = v.tenant_id AND gm.key = 'inventory'
		JOIN erp.gl_accounts a ON a.tenant_id = v.tenant_id AND a.code = gm.account_code
		LEFT JOIN erp.organizations o ON o.tenant_id = v.tenant_id AND o.id = v.org_id
		WHERE `+glWhere+` AND l.account_id = a.id
		GROUP BY v.org_id, o.name`, glArgs...)
	if err != nil {
		return nil, fmt.Errorf("reconcile GL by organization: %w", err)
	}
	defer glRows.Close()

	for glRows.Next() {
		var orgID, name, valueRaw string
		if err := glRows.Scan(&orgID, &name, &valueRaw); err != nil {
			return nil, fmt.Errorf("scan GL reconciliation: %w", err)
		}
		glValues[orgID] = decimal.RequireFromString(valueRaw)
		if _, exists := orgNames[orgID]; !exists {
			orgNames[orgID] = name
		}
	}
	if err := glRows.Err(); err != nil {
		glRows.Close()
		return nil, fmt.Errorf("iterate GL reconciliation: %w", err)
	}
	glRows.Close()

	negativeArgs := []any{tenantID}
	negativeWhere := "b.tenant_id = $1 AND (b.on_hand < 0 OR b.reserved < 0 OR b.available < 0 OR b.avg_cost < 0)"
	negativeWhere, negativeArgs = appendOrgScope(negativeWhere, negativeArgs, "b", filter)
	var negativeBalances int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM erp.inventory_balances b
		WHERE `+negativeWhere, negativeArgs...).Scan(&negativeBalances); err != nil {
		return nil, fmt.Errorf("count negative inventory balances: %w", err)
	}

	dataScope := filter.DataScope
	if dataScope == "" {
		dataScope = "self"
	}
	result := buildReconciliation(asOf, inventoryValues, glValues, orgNames, negativeBalances)
	result.Scope = dataScope

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit reconciliation: %w", err)
	}
	return result, nil
}

func buildReconciliation(
	asOf time.Time,
	inventory map[string]decimal.Decimal,
	gl map[string]decimal.Decimal,
	orgNames map[string]string,
	negativeBalances int,
) *domain.Reconciliation {
	orgIDs := make(map[string]struct{}, len(inventory)+len(gl))
	for orgID := range inventory {
		orgIDs[orgID] = struct{}{}
	}
	for orgID := range gl {
		orgIDs[orgID] = struct{}{}
	}

	ids := make([]string, 0, len(orgIDs))
	for orgID := range orgIDs {
		ids = append(ids, orgID)
	}
	sort.Slice(ids, func(i, j int) bool {
		if orgNames[ids[i]] != orgNames[ids[j]] {
			return orgNames[ids[i]] < orgNames[ids[j]]
		}
		return ids[i] < ids[j]
	})

	items := make([]*domain.OrganizationReconciliation, 0, len(ids))
	totalInventory := decimal.Zero
	totalGL := decimal.Zero
	allOrgsBalanced := true
	for _, orgID := range ids {
		inventoryValue := inventory[orgID]
		glBalance := gl[orgID]
		difference := inventoryValue.Sub(glBalance).Round(4)
		orgBalanced := difference.Abs().LessThanOrEqual(reconciliationTolerance)
		if !orgBalanced {
			allOrgsBalanced = false
		}
		items = append(items, &domain.OrganizationReconciliation{
			OrgID:          orgID,
			OrgName:        orgNames[orgID],
			InventoryValue: inventoryValue,
			GLBalance:      glBalance,
			Difference:     difference,
			Balanced:       orgBalanced,
		})
		totalInventory = totalInventory.Add(inventoryValue)
		totalGL = totalGL.Add(glBalance)
	}

	totalInventory = totalInventory.Round(4)
	totalGL = totalGL.Round(4)
	difference := totalInventory.Sub(totalGL).Round(4)
	return &domain.Reconciliation{
		AsOf:             asOf,
		InventoryValue:   totalInventory,
		GLBalance:        totalGL,
		Difference:       difference,
		Tolerance:        reconciliationTolerance,
		Balanced:         allOrgsBalanced && difference.Abs().LessThanOrEqual(reconciliationTolerance) && negativeBalances == 0,
		NegativeBalances: negativeBalances,
		Items:            items,
	}
}

var reconciliationTolerance = decimal.RequireFromString("0.01")

// appendOrgScope filters rows by the caller's data scope using org_id only.
func appendOrgScope(where string, args []any, alias string, filter scope.Filter) (string, []any) {
	if filter.DataScope == "all" {
		return where, args
	}
	if filter.DataScope == "" {
		filter.DataScope = "self"
	}

	switch filter.DataScope {
	case "self":
		if filter.OrgID == "" {
			return where + " AND 1 = 0", args
		}
		args = append(args, filter.OrgID)
		where += fmt.Sprintf(" AND %s.org_id = $%d", alias, len(args))
	case "dept", "company":
		path := filter.OrgPath
		if filter.DataScope == "company" {
			path = filter.CompanyPath
		}
		if path == "" {
			return where + " AND 1 = 0", args
		}
		args = append(args, path)
		where += fmt.Sprintf(
			" AND EXISTS (SELECT 1 FROM erp.organizations so WHERE so.tenant_id = %s.tenant_id AND so.id = %s.org_id AND (so.path = $%d OR so.path LIKE $%d || '/%%'))",
			alias, alias, len(args), len(args),
		)
	default:
		return where + " AND 1 = 0", args
	}
	return where, args
}

func mapCostDBError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			switch pgErr.ConstraintName {
			case "inventory_cost_adjustments_code_key", "inventory_cost_adjustments_tenant_id_key":
				return domain.ErrConflict
			default:
				return domain.ErrAdjustmentInvalid
			}
		case "23503", "23514", "22P02", "22003", "23502":
			return domain.ErrAdjustmentInvalid
		}
	}
	return err
}
