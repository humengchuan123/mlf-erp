package postgres

import (
	"context"
	"fmt"

	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
)

func (r *ReportRepository) inventoryBalance(
	ctx context.Context,
	filter scope.Filter,
	tenantID string,
	q domain.Query,
	limit, offset int,
) (*domain.ReportData, error) {
	args := []any{tenantID}
	where := "b.tenant_id = $1"
	where, args = appendOrgScope(where, args, "b", filter)
	where, args = appendEqual(where, args, "b.warehouse_id", q.WarehouseID)
	where, args = appendEqual(where, args, "b.material_id", q.MaterialID)
	where, args = appendKeyword(where, args, q.Keyword, "w.code", "w.name", "m.code", "m.name")

	fromSQL := `
FROM erp.inventory_balances b
JOIN erp.warehouses w ON w.tenant_id = b.tenant_id AND w.id = b.warehouse_id
JOIN erp.materials m ON m.tenant_id = b.tenant_id AND m.id = b.material_id
WHERE ` + where

	rowsQuery := `
SELECT w.code AS warehouse_code,
       w.name AS warehouse_name,
       m.code AS material_code,
       m.name AS material_name,
       b.warehouse_id::text AS warehouse_id,
       b.material_id::text AS material_id,
       round(b.on_hand, 6)::text AS on_hand,
       round(b.reserved, 6)::text AS reserved,
       round(b.available, 6)::text AS available,
       round(b.avg_cost, 6)::text AS avg_cost,
       round(b.on_hand * b.avg_cost, 4)::text AS inventory_value` + fromSQL + `
ORDER BY w.code ASC, m.code ASC, b.warehouse_id ASC, b.material_id ASC`

	countQuery := `SELECT count(*)::int` + fromSQL

	totalsQuery := `
SELECT round(COALESCE(SUM(b.on_hand), 0), 6)::text AS on_hand,
       round(COALESCE(SUM(b.reserved), 0), 6)::text AS reserved,
       round(COALESCE(SUM(b.available), 0), 6)::text AS available,
       round(COALESCE(SUM(round(b.on_hand * b.avg_cost, 4)), 0), 4)::text AS inventory_value` + fromSQL

	data, err := r.runReport(ctx, reportQueries{count: countQuery, totals: totalsQuery, rows: rowsQuery}, args, limit, offset)
	if err != nil {
		return nil, err
	}
	for i := range data.Rows {
		warehouseID, _ := data.Rows[i].Values["warehouse_id"].(string)
		materialID, _ := data.Rows[i].Values["material_id"].(string)
		if warehouseID == "" || materialID == "" {
			continue
		}
		data.Rows[i].Drilldown = &domain.Drilldown{
			ReportKey: "inventory-transactions",
			Params: map[string]string{
				"warehouse_id": warehouseID,
				"material_id":  materialID,
			},
		}
	}
	return data, nil
}

func (r *ReportRepository) inventoryTransactions(
	ctx context.Context,
	filter scope.Filter,
	tenantID string,
	q domain.Query,
	limit, offset int,
) (*domain.ReportData, error) {
	args := []any{tenantID}
	where := "t.tenant_id = $1"
	where, args = appendOrgScope(where, args, "t", filter)
	where, args = appendDateLower(where, args, "t.occurred_at::date", q.StartDate)
	where, args = appendDateUpper(where, args, "t.occurred_at::date", q.EndDate)
	where, args = appendEqual(where, args, "t.warehouse_id", q.WarehouseID)
	where, args = appendEqual(where, args, "t.material_id", q.MaterialID)
	where, args = appendEqual(where, args, "t.biz_type", q.BizType)
	where, args = appendEqual(where, args, "t.direction", q.Direction)
	where, args = appendKeyword(where, args, q.Keyword, "t.biz_code", "w.code", "w.name", "m.code", "m.name")

	fromSQL := `
FROM erp.inventory_transactions t
JOIN erp.warehouses w ON w.tenant_id = t.tenant_id AND w.id = t.warehouse_id
JOIN erp.materials m ON m.tenant_id = t.tenant_id AND m.id = t.material_id
WHERE ` + where

	rowsQuery := `
SELECT to_char(t.occurred_at, 'YYYY-MM-DD') AS date,
       t.biz_type,
       t.biz_code,
       t.direction,
       w.code AS warehouse_code,
       w.name AS warehouse_name,
       m.code AS material_code,
       m.name AS material_name,
       round(t.quantity, 6)::text AS quantity,
       round(t.unit_cost, 6)::text AS unit_cost,
       round(t.amount, 4)::text AS amount` + fromSQL + `
ORDER BY t.occurred_at DESC, t.id DESC`

	countQuery := `SELECT count(*)::int` + fromSQL

	totalsQuery := `
SELECT round(COALESCE(SUM(t.quantity), 0), 6)::text AS quantity,
       round(COALESCE(SUM(t.amount), 0), 4)::text AS amount` + fromSQL

	return r.runReport(ctx, reportQueries{count: countQuery, totals: totalsQuery, rows: rowsQuery}, args, limit, offset)
}

func (r *ReportRepository) inventoryAging(
	ctx context.Context,
	filter scope.Filter,
	tenantID string,
	q domain.Query,
	limit, offset int,
) (*domain.ReportData, error) {
	asOf := asOfDate(q.AsOf)
	args := []any{tenantID, asOf}

	batchWhere := "bb.tenant_id = $1 AND m.batch_managed = true AND bb.on_hand > 0"
	batchWhere, args = appendOrgScope(batchWhere, args, "bb", filter)
	batchWhere, args = appendEqual(batchWhere, args, "bb.warehouse_id", q.WarehouseID)
	batchWhere, args = appendEqual(batchWhere, args, "bb.material_id", q.MaterialID)
	batchWhere, args = appendKeyword(batchWhere, args, q.Keyword, "w.code", "w.name", "m.code", "m.name")

	fallbackWhere := "ib.tenant_id = $1 AND ib.on_hand > 0"
	fallbackWhere, args = appendOrgScope(fallbackWhere, args, "ib", filter)
	fallbackWhere, args = appendEqual(fallbackWhere, args, "ib.warehouse_id", q.WarehouseID)
	fallbackWhere, args = appendEqual(fallbackWhere, args, "ib.material_id", q.MaterialID)
	fallbackWhere, args = appendKeyword(fallbackWhere, args, q.Keyword, "w.code", "w.name", "m.code", "m.name")
	fallbackWhere += `
   AND (m.batch_managed = false OR NOT EXISTS (
       SELECT 1 FROM erp.inventory_batch_balances bb
       WHERE bb.tenant_id = ib.tenant_id AND bb.warehouse_id = ib.warehouse_id
         AND bb.material_id = ib.material_id AND bb.on_hand > 0))`

	cte := fmt.Sprintf(`
WITH batch_base AS (
    SELECT bb.warehouse_id, bb.material_id, b.id AS batch_id, b.batch_no,
           b.created_at::date AS receipt_date, bb.on_hand, ib.avg_cost,
           round(ib.on_hand * ib.avg_cost, 4) AS balance_value,
           round(bb.on_hand * ib.avg_cost, 4) AS row_value,
           ROW_NUMBER() OVER (PARTITION BY bb.warehouse_id, bb.material_id ORDER BY b.created_at, b.id) AS rn,
           COUNT(*) OVER (PARTITION BY bb.warehouse_id, bb.material_id) AS cnt,
           COALESCE(SUM(round(bb.on_hand * ib.avg_cost, 4)) OVER (
               PARTITION BY bb.warehouse_id, bb.material_id ORDER BY b.created_at, b.id
               ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING), 0) AS prev_value,
           w.code AS warehouse_code, w.name AS warehouse_name,
           m.code AS material_code, m.name AS material_name
    FROM erp.inventory_batch_balances bb
    JOIN erp.inventory_batches b ON b.tenant_id = bb.tenant_id AND b.id = bb.batch_id
    JOIN erp.inventory_balances ib ON ib.tenant_id = bb.tenant_id
         AND ib.warehouse_id = bb.warehouse_id AND ib.material_id = bb.material_id
    JOIN erp.warehouses w ON w.tenant_id = bb.tenant_id AND w.id = bb.warehouse_id
    JOIN erp.materials m ON m.tenant_id = bb.tenant_id AND m.id = bb.material_id
    WHERE %s
), batch_rows AS (
    SELECT warehouse_id, material_id, warehouse_code, warehouse_name, material_code, material_name,
           batch_no, batch_id, receipt_date, on_hand, avg_cost,
           CASE WHEN rn = cnt THEN balance_value - prev_value ELSE row_value END AS inventory_value
    FROM batch_base
), fallback_rows AS (
    SELECT ib.warehouse_id, ib.material_id, w.code AS warehouse_code, w.name AS warehouse_name,
           m.code AS material_code, m.name AS material_name,
           ''::text AS batch_no, NULL::uuid AS batch_id,
           COALESCE((SELECT MAX(t.occurred_at) FROM erp.inventory_transactions t
                     WHERE t.tenant_id = ib.tenant_id AND t.warehouse_id = ib.warehouse_id
                       AND t.material_id = ib.material_id AND t.direction = 'in'), ib.updated_at)::date AS receipt_date,
           ib.on_hand, ib.avg_cost, round(ib.on_hand * ib.avg_cost, 4) AS inventory_value
    FROM erp.inventory_balances ib
    JOIN erp.warehouses w ON w.tenant_id = ib.tenant_id AND w.id = ib.warehouse_id
    JOIN erp.materials m ON m.tenant_id = ib.tenant_id AND m.id = ib.material_id
    WHERE %s
), aging AS (
    SELECT u.*, GREATEST(0, ($2::date - u.receipt_date))::int AS age_days
    FROM (SELECT * FROM batch_rows UNION ALL SELECT * FROM fallback_rows) u
)`, batchWhere, fallbackWhere)

	rowsQuery := cte + `
SELECT warehouse_code,
       warehouse_name,
       material_code,
       material_name,
       batch_no,
       to_char(receipt_date, 'YYYY-MM-DD') AS receipt_date,
       age_days,
       CASE WHEN age_days <= 30 THEN '0-30'
            WHEN age_days <= 60 THEN '31-60'
            WHEN age_days <= 90 THEN '61-90'
            ELSE '90+' END AS bucket,
       round(on_hand, 6)::text AS on_hand,
       round(avg_cost, 6)::text AS avg_cost,
       round(inventory_value, 4)::text AS inventory_value,
       warehouse_id::text AS warehouse_id,
       material_id::text AS material_id
FROM aging
ORDER BY warehouse_code ASC, material_code ASC, batch_no ASC, receipt_date ASC, batch_id ASC NULLS LAST`

	countQuery := cte + `
SELECT count(*)::int
FROM aging`

	totalsQuery := cte + `
SELECT round(COALESCE(SUM(on_hand), 0), 6)::text AS on_hand,
       round(COALESCE(SUM(inventory_value), 0), 4)::text AS inventory_value
FROM aging`

	data, err := r.runReport(ctx, reportQueries{count: countQuery, totals: totalsQuery, rows: rowsQuery}, args, limit, offset)
	if err != nil {
		return nil, err
	}
	for i := range data.Rows {
		warehouseID, _ := data.Rows[i].Values["warehouse_id"].(string)
		materialID, _ := data.Rows[i].Values["material_id"].(string)
		if warehouseID == "" || materialID == "" {
			continue
		}
		data.Rows[i].Drilldown = &domain.Drilldown{
			ReportKey: "inventory-transactions",
			Params: map[string]string{
				"warehouse_id": warehouseID,
				"material_id":  materialID,
			},
		}
	}
	return data, nil
}
