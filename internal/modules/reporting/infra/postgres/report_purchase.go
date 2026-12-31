package postgres

import (
	"context"
	"fmt"

	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
)

func (r *ReportRepository) purchaseSummary(
	ctx context.Context,
	filter scope.Filter,
	tenantID string,
	q domain.Query,
	limit, offset int,
) (*domain.ReportData, error) {
	args := []any{tenantID}

	receiptWhere := "pr.tenant_id = $1 AND pr.status = 'posted'"
	receiptWhere, args = appendOrgScope(receiptWhere, args, "pr", filter)
	receiptWhere, args = appendDateLower(receiptWhere, args, "pr.receipt_date", q.StartDate)
	receiptWhere, args = appendDateUpper(receiptWhere, args, "pr.receipt_date", q.EndDate)
	receiptWhere, args = appendEqual(receiptWhere, args, "po.supplier_id", q.SupplierID)

	returnWhere := "r.tenant_id = $1 AND r.status = 'posted'"
	returnWhere, args = appendOrgScope(returnWhere, args, "r", filter)
	returnWhere, args = appendDateLower(returnWhere, args, "r.return_date", q.StartDate)
	returnWhere, args = appendDateUpper(returnWhere, args, "r.return_date", q.EndDate)
	returnWhere, args = appendEqual(returnWhere, args, "r.supplier_id", q.SupplierID)

	cte := fmt.Sprintf(`
WITH receipts AS (
    SELECT to_char(pr.receipt_date, 'YYYY-MM') AS month, po.supplier_id,
           count(DISTINCT pr.id)::int AS receipt_count,
           SUM(l.base_amount) AS receipt_base_net,
           SUM(l.base_tax_amount) AS receipt_base_tax,
           SUM(l.base_gross_amount) AS receipt_base_total
    FROM erp.purchase_receipts pr
    JOIN erp.purchase_orders po ON po.tenant_id = pr.tenant_id AND po.id = pr.order_id
    JOIN erp.partners p ON p.tenant_id = po.tenant_id AND p.id = po.supplier_id
    JOIN erp.purchase_receipt_lines l ON l.tenant_id = pr.tenant_id AND l.receipt_id = pr.id
    WHERE %s
    GROUP BY 1, 2
), returns AS (
    SELECT to_char(r.return_date, 'YYYY-MM') AS month, r.supplier_id,
           count(DISTINCT r.id)::int AS return_count,
           SUM(l.base_amount) AS return_base_net,
           SUM(l.base_tax_amount) AS return_base_tax,
           SUM(l.base_gross_amount) AS return_base_total
    FROM erp.purchase_returns r
    JOIN erp.purchase_return_lines l ON l.tenant_id = r.tenant_id AND l.return_id = r.id
    JOIN erp.partners p ON p.tenant_id = r.tenant_id AND p.id = r.supplier_id
    WHERE %s
    GROUP BY 1, 2
), keys AS (
    SELECT month, supplier_id FROM receipts
    UNION
    SELECT month, supplier_id FROM returns
)`, receiptWhere, returnWhere)

	fromSQL := `
FROM keys k
JOIN erp.partners p ON p.tenant_id = $1 AND p.id = k.supplier_id
LEFT JOIN receipts rc ON rc.month = k.month AND rc.supplier_id = k.supplier_id
LEFT JOIN returns rt ON rt.month = k.month AND rt.supplier_id = k.supplier_id`

	rowsQuery := cte + `
SELECT k.month,
       p.code AS supplier_code,
       p.name AS supplier_name,
       k.supplier_id::text AS supplier_id,
       COALESCE(rc.receipt_count, 0)::int AS receipt_count,
       round(COALESCE(rc.receipt_base_net, 0), 4)::text AS receipt_base_net,
       round(COALESCE(rc.receipt_base_tax, 0), 4)::text AS receipt_base_tax,
       round(COALESCE(rc.receipt_base_total, 0), 4)::text AS receipt_base_total,
       COALESCE(rt.return_count, 0)::int AS return_count,
       round(COALESCE(rt.return_base_net, 0), 4)::text AS return_base_net,
       round(COALESCE(rt.return_base_tax, 0), 4)::text AS return_base_tax,
       round(COALESCE(rt.return_base_total, 0), 4)::text AS return_base_total,
       round(COALESCE(rc.receipt_base_net, 0) - COALESCE(rt.return_base_net, 0), 4)::text AS net_purchase_base` +
		fromSQL + `
ORDER BY k.month ASC, p.code ASC, k.supplier_id ASC`

	countQuery := cte + `
SELECT count(*)::int` + fromSQL

	totalsQuery := cte + `
SELECT COALESCE(SUM(COALESCE(rc.receipt_count, 0)), 0)::int AS receipt_count,
       round(COALESCE(SUM(COALESCE(rc.receipt_base_net, 0)), 0), 4)::text AS receipt_base_net,
       round(COALESCE(SUM(COALESCE(rc.receipt_base_tax, 0)), 0), 4)::text AS receipt_base_tax,
       round(COALESCE(SUM(COALESCE(rc.receipt_base_total, 0)), 0), 4)::text AS receipt_base_total,
       COALESCE(SUM(COALESCE(rt.return_count, 0)), 0)::int AS return_count,
       round(COALESCE(SUM(COALESCE(rt.return_base_net, 0)), 0), 4)::text AS return_base_net,
       round(COALESCE(SUM(COALESCE(rt.return_base_tax, 0)), 0), 4)::text AS return_base_tax,
       round(COALESCE(SUM(COALESCE(rt.return_base_total, 0)), 0), 4)::text AS return_base_total,
       round(COALESCE(SUM(COALESCE(rc.receipt_base_net, 0)), 0) - COALESCE(SUM(COALESCE(rt.return_base_net, 0)), 0), 4)::text AS net_purchase_base` +
		fromSQL

	data, err := r.runReport(ctx, reportQueries{count: countQuery, totals: totalsQuery, rows: rowsQuery}, args, limit, offset)
	if err != nil {
		return nil, err
	}
	for i := range data.Rows {
		month, _ := data.Rows[i].Values["month"].(string)
		supplierID, _ := data.Rows[i].Values["supplier_id"].(string)
		start, end, ok := monthRange(month)
		if !ok || supplierID == "" {
			continue
		}
		data.Rows[i].Drilldown = &domain.Drilldown{
			ReportKey: "purchase-detail",
			Params: map[string]string{
				"start_date":  start,
				"end_date":    end,
				"supplier_id": supplierID,
			},
		}
	}
	return data, nil
}

func (r *ReportRepository) purchaseDetail(
	ctx context.Context,
	filter scope.Filter,
	tenantID string,
	q domain.Query,
	limit, offset int,
) (*domain.ReportData, error) {
	args := []any{tenantID}

	receiptWhere := "pr.tenant_id = $1 AND pr.status = 'posted'"
	receiptWhere, args = appendOrgScope(receiptWhere, args, "pr", filter)
	receiptWhere, args = appendDateLower(receiptWhere, args, "pr.receipt_date", q.StartDate)
	receiptWhere, args = appendDateUpper(receiptWhere, args, "pr.receipt_date", q.EndDate)
	receiptWhere, args = appendEqual(receiptWhere, args, "po.supplier_id", q.SupplierID)
	receiptWhere, args = appendEqual(receiptWhere, args, "pr.warehouse_id", q.WarehouseID)
	receiptWhere, args = appendEqual(receiptWhere, args, "l.material_id", q.MaterialID)
	receiptWhere, args = appendKeyword(receiptWhere, args, q.Keyword,
		"pr.code", "po.code", "p.name", "m.code", "m.name")

	returnWhere := "r.tenant_id = $1 AND r.status = 'posted'"
	returnWhere, args = appendOrgScope(returnWhere, args, "r", filter)
	returnWhere, args = appendDateLower(returnWhere, args, "r.return_date", q.StartDate)
	returnWhere, args = appendDateUpper(returnWhere, args, "r.return_date", q.EndDate)
	returnWhere, args = appendEqual(returnWhere, args, "r.supplier_id", q.SupplierID)
	returnWhere, args = appendEqual(returnWhere, args, "r.warehouse_id", q.WarehouseID)
	returnWhere, args = appendEqual(returnWhere, args, "l.material_id", q.MaterialID)
	returnWhere, args = appendKeyword(returnWhere, args, q.Keyword,
		"r.code", "r.order_code", "p.name", "m.code", "m.name")

	receiptSelect := `
SELECT to_char(pr.receipt_date, 'YYYY-MM-DD') AS date,
       'receipt'::text AS doc_type,
       pr.code AS doc_code,
       po.code AS order_code,
       p.code AS supplier_code,
       p.name AS supplier_name,
       w.code AS warehouse_code,
       w.name AS warehouse_name,
       m.code AS material_code,
       m.name AS material_name,
       po.supplier_id::text AS supplier_id,
       pr.warehouse_id::text AS warehouse_id,
       l.material_id::text AS material_id,
       l.id::text AS line_id,
       l.quantity AS quantity,
       l.unit_price AS unit_price,
       l.base_amount AS base_net,
       l.base_tax_amount AS base_tax,
       l.base_gross_amount AS base_gross,
       round(l.base_amount / NULLIF(l.quantity, 0), 6) AS unit_cost,
       l.base_amount AS cost_amount
FROM erp.purchase_receipts pr
JOIN erp.purchase_orders po ON po.tenant_id = pr.tenant_id AND po.id = pr.order_id
JOIN erp.purchase_receipt_lines l ON l.tenant_id = pr.tenant_id AND l.receipt_id = pr.id
JOIN erp.partners p ON p.tenant_id = po.tenant_id AND p.id = po.supplier_id
JOIN erp.warehouses w ON w.tenant_id = pr.tenant_id AND w.id = pr.warehouse_id
JOIN erp.materials m ON m.tenant_id = l.tenant_id AND m.id = l.material_id
WHERE ` + receiptWhere

	returnSelect := `
SELECT to_char(r.return_date, 'YYYY-MM-DD') AS date,
       'return'::text AS doc_type,
       r.code AS doc_code,
       r.order_code AS order_code,
       p.code AS supplier_code,
       p.name AS supplier_name,
       w.code AS warehouse_code,
       w.name AS warehouse_name,
       m.code AS material_code,
       m.name AS material_name,
       r.supplier_id::text AS supplier_id,
       r.warehouse_id::text AS warehouse_id,
       l.material_id::text AS material_id,
       l.id::text AS line_id,
       l.quantity AS quantity,
       l.unit_price AS unit_price,
       l.base_amount AS base_net,
       l.base_tax_amount AS base_tax,
       l.base_gross_amount AS base_gross,
       l.unit_cost AS unit_cost,
       l.cost_amount AS cost_amount
FROM erp.purchase_returns r
JOIN erp.purchase_return_lines l ON l.tenant_id = r.tenant_id AND l.return_id = r.id
JOIN erp.partners p ON p.tenant_id = r.tenant_id AND p.id = r.supplier_id
JOIN erp.warehouses w ON w.tenant_id = r.tenant_id AND w.id = r.warehouse_id
JOIN erp.materials m ON m.tenant_id = r.tenant_id AND m.id = l.material_id
WHERE ` + returnWhere

	cte := "WITH filtered AS (" + receiptSelect + " UNION ALL " + returnSelect + ")"
	queries, args := detailReportQueries(cte, args, q.DocType, "supplier_code, supplier_name")
	return r.runReport(ctx, queries, args, limit, offset)
}
