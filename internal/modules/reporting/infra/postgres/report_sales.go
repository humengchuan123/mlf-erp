package postgres

import (
	"context"
	"fmt"

	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
)

func (r *ReportRepository) salesSummary(
	ctx context.Context,
	filter scope.Filter,
	tenantID string,
	q domain.Query,
	limit, offset int,
) (*domain.ReportData, error) {
	args := []any{tenantID}

	shipWhere := "s.tenant_id = $1 AND s.status = 'posted'"
	shipWhere, args = appendOrgScope(shipWhere, args, "s", filter)
	shipWhere, args = appendDateLower(shipWhere, args, "s.shipment_date", q.StartDate)
	shipWhere, args = appendDateUpper(shipWhere, args, "s.shipment_date", q.EndDate)
	shipWhere, args = appendEqual(shipWhere, args, "o.customer_id", q.CustomerID)

	returnWhere := "r.tenant_id = $1 AND r.status = 'posted'"
	returnWhere, args = appendOrgScope(returnWhere, args, "r", filter)
	returnWhere, args = appendDateLower(returnWhere, args, "r.return_date", q.StartDate)
	returnWhere, args = appendDateUpper(returnWhere, args, "r.return_date", q.EndDate)
	returnWhere, args = appendEqual(returnWhere, args, "r.customer_id", q.CustomerID)

	cte := fmt.Sprintf(`
WITH shipments AS (
    SELECT to_char(s.shipment_date, 'YYYY-MM') AS month, o.customer_id,
           count(DISTINCT s.id)::int AS shipment_count,
           SUM(l.base_amount) AS shipment_base_net,
           SUM(l.base_tax_amount) AS shipment_base_tax,
           SUM(l.base_gross_amount) AS shipment_base_total
    FROM erp.sales_shipments s
    JOIN erp.sales_orders o ON o.tenant_id = s.tenant_id AND o.id = s.order_id
    JOIN erp.sales_shipment_lines l ON l.tenant_id = s.tenant_id AND l.shipment_id = s.id
    WHERE %s
    GROUP BY 1, 2
), returns AS (
    SELECT to_char(r.return_date, 'YYYY-MM') AS month, r.customer_id,
           count(DISTINCT r.id)::int AS return_count,
           SUM(l.base_amount) AS return_base_net,
           SUM(l.base_tax_amount) AS return_base_tax,
           SUM(l.base_gross_amount) AS return_base_total
    FROM erp.sales_returns r
    JOIN erp.sales_return_lines l ON l.tenant_id = r.tenant_id AND l.return_id = r.id
    WHERE %s
    GROUP BY 1, 2
), keys AS (
    SELECT month, customer_id FROM shipments
    UNION
    SELECT month, customer_id FROM returns
)`, shipWhere, returnWhere)

	fromSQL := `
FROM keys k
JOIN erp.partners p ON p.tenant_id = $1 AND p.id = k.customer_id
LEFT JOIN shipments sh ON sh.month = k.month AND sh.customer_id = k.customer_id
LEFT JOIN returns rt ON rt.month = k.month AND rt.customer_id = k.customer_id`

	rowsQuery := cte + `
SELECT k.month,
       p.code AS customer_code,
       p.name AS customer_name,
       k.customer_id::text AS customer_id,
       COALESCE(sh.shipment_count, 0)::int AS shipment_count,
       round(COALESCE(sh.shipment_base_net, 0), 4)::text AS shipment_base_net,
       round(COALESCE(sh.shipment_base_tax, 0), 4)::text AS shipment_base_tax,
       round(COALESCE(sh.shipment_base_total, 0), 4)::text AS shipment_base_total,
       COALESCE(rt.return_count, 0)::int AS return_count,
       round(COALESCE(rt.return_base_net, 0), 4)::text AS return_base_net,
       round(COALESCE(rt.return_base_tax, 0), 4)::text AS return_base_tax,
       round(COALESCE(rt.return_base_total, 0), 4)::text AS return_base_total,
       round(COALESCE(sh.shipment_base_net, 0) - COALESCE(rt.return_base_net, 0), 4)::text AS net_sales_base` +
		fromSQL + `
ORDER BY k.month ASC, p.code ASC, k.customer_id ASC`

	countQuery := cte + `
SELECT count(*)::int` + fromSQL

	totalsQuery := cte + `
SELECT COALESCE(SUM(COALESCE(sh.shipment_count, 0)), 0)::int AS shipment_count,
       round(COALESCE(SUM(COALESCE(sh.shipment_base_net, 0)), 0), 4)::text AS shipment_base_net,
       round(COALESCE(SUM(COALESCE(sh.shipment_base_tax, 0)), 0), 4)::text AS shipment_base_tax,
       round(COALESCE(SUM(COALESCE(sh.shipment_base_total, 0)), 0), 4)::text AS shipment_base_total,
       COALESCE(SUM(COALESCE(rt.return_count, 0)), 0)::int AS return_count,
       round(COALESCE(SUM(COALESCE(rt.return_base_net, 0)), 0), 4)::text AS return_base_net,
       round(COALESCE(SUM(COALESCE(rt.return_base_tax, 0)), 0), 4)::text AS return_base_tax,
       round(COALESCE(SUM(COALESCE(rt.return_base_total, 0)), 0), 4)::text AS return_base_total,
       round(COALESCE(SUM(COALESCE(sh.shipment_base_net, 0)), 0) - COALESCE(SUM(COALESCE(rt.return_base_net, 0)), 0), 4)::text AS net_sales_base` +
		fromSQL

	data, err := r.runReport(ctx, reportQueries{count: countQuery, totals: totalsQuery, rows: rowsQuery}, args, limit, offset)
	if err != nil {
		return nil, err
	}
	for i := range data.Rows {
		month, _ := data.Rows[i].Values["month"].(string)
		customerID, _ := data.Rows[i].Values["customer_id"].(string)
		start, end, ok := monthRange(month)
		if !ok || customerID == "" {
			continue
		}
		data.Rows[i].Drilldown = &domain.Drilldown{
			ReportKey: "sales-detail",
			Params: map[string]string{
				"start_date":  start,
				"end_date":    end,
				"customer_id": customerID,
			},
		}
	}
	return data, nil
}

func (r *ReportRepository) salesDetail(
	ctx context.Context,
	filter scope.Filter,
	tenantID string,
	q domain.Query,
	limit, offset int,
) (*domain.ReportData, error) {
	args := []any{tenantID}

	shipWhere := "s.tenant_id = $1 AND s.status = 'posted'"
	shipWhere, args = appendOrgScope(shipWhere, args, "s", filter)
	shipWhere, args = appendDateLower(shipWhere, args, "s.shipment_date", q.StartDate)
	shipWhere, args = appendDateUpper(shipWhere, args, "s.shipment_date", q.EndDate)
	shipWhere, args = appendEqual(shipWhere, args, "o.customer_id", q.CustomerID)
	shipWhere, args = appendEqual(shipWhere, args, "s.warehouse_id", q.WarehouseID)
	shipWhere, args = appendEqual(shipWhere, args, "l.material_id", q.MaterialID)
	shipWhere, args = appendKeyword(shipWhere, args, q.Keyword,
		"s.code", "o.code", "p.name", "m.code", "m.name")

	returnWhere := "r.tenant_id = $1 AND r.status = 'posted'"
	returnWhere, args = appendOrgScope(returnWhere, args, "r", filter)
	returnWhere, args = appendDateLower(returnWhere, args, "r.return_date", q.StartDate)
	returnWhere, args = appendDateUpper(returnWhere, args, "r.return_date", q.EndDate)
	returnWhere, args = appendEqual(returnWhere, args, "r.customer_id", q.CustomerID)
	returnWhere, args = appendEqual(returnWhere, args, "r.warehouse_id", q.WarehouseID)
	returnWhere, args = appendEqual(returnWhere, args, "l.material_id", q.MaterialID)
	returnWhere, args = appendKeyword(returnWhere, args, q.Keyword,
		"r.code", "r.order_code", "p.name", "m.code", "m.name")

	shipSelect := `
SELECT to_char(s.shipment_date, 'YYYY-MM-DD') AS date,
       'shipment'::text AS doc_type,
       s.code AS doc_code,
       o.code AS order_code,
       p.code AS customer_code,
       p.name AS customer_name,
       w.code AS warehouse_code,
       w.name AS warehouse_name,
       m.code AS material_code,
       m.name AS material_name,
       o.customer_id::text AS customer_id,
       s.warehouse_id::text AS warehouse_id,
       l.material_id::text AS material_id,
       l.id::text AS line_id,
       l.quantity AS quantity,
       l.unit_price AS unit_price,
       l.base_amount AS base_net,
       l.base_tax_amount AS base_tax,
       l.base_gross_amount AS base_gross,
       l.unit_cost AS unit_cost,
       l.cost_amount AS cost_amount
FROM erp.sales_shipments s
JOIN erp.sales_orders o ON o.tenant_id = s.tenant_id AND o.id = s.order_id
JOIN erp.sales_shipment_lines l ON l.tenant_id = s.tenant_id AND l.shipment_id = s.id
JOIN erp.partners p ON p.tenant_id = s.tenant_id AND p.id = o.customer_id
JOIN erp.warehouses w ON w.tenant_id = s.tenant_id AND w.id = s.warehouse_id
JOIN erp.materials m ON m.tenant_id = s.tenant_id AND m.id = l.material_id
WHERE ` + shipWhere

	returnSelect := `
SELECT to_char(r.return_date, 'YYYY-MM-DD') AS date,
       'return'::text AS doc_type,
       r.code AS doc_code,
       r.order_code AS order_code,
       p.code AS customer_code,
       p.name AS customer_name,
       w.code AS warehouse_code,
       w.name AS warehouse_name,
       m.code AS material_code,
       m.name AS material_name,
       r.customer_id::text AS customer_id,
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
FROM erp.sales_returns r
JOIN erp.sales_return_lines l ON l.tenant_id = r.tenant_id AND l.return_id = r.id
JOIN erp.partners p ON p.tenant_id = r.tenant_id AND p.id = r.customer_id
JOIN erp.warehouses w ON w.tenant_id = r.tenant_id AND w.id = r.warehouse_id
JOIN erp.materials m ON m.tenant_id = r.tenant_id AND m.id = l.material_id
WHERE ` + returnWhere

	cte := "WITH filtered AS (" + shipSelect + " UNION ALL " + returnSelect + ")"
	queries, args := detailReportQueries(cte, args, q.DocType, "customer_code, customer_name")
	return r.runReport(ctx, queries, args, limit, offset)
}

func (r *ReportRepository) salesGrossProfit(
	ctx context.Context,
	filter scope.Filter,
	tenantID string,
	q domain.Query,
	limit, offset int,
) (*domain.ReportData, error) {
	args := []any{tenantID}

	shipWhere := "s.tenant_id = $1 AND s.status = 'posted'"
	shipWhere, args = appendOrgScope(shipWhere, args, "s", filter)
	shipWhere, args = appendDateLower(shipWhere, args, "s.shipment_date", q.StartDate)
	shipWhere, args = appendDateUpper(shipWhere, args, "s.shipment_date", q.EndDate)
	shipWhere, args = appendEqual(shipWhere, args, "o.customer_id", q.CustomerID)
	shipWhere, args = appendEqual(shipWhere, args, "l.material_id", q.MaterialID)

	returnWhere := "r.tenant_id = $1 AND r.status = 'posted'"
	returnWhere, args = appendOrgScope(returnWhere, args, "r", filter)
	returnWhere, args = appendDateLower(returnWhere, args, "r.return_date", q.StartDate)
	returnWhere, args = appendDateUpper(returnWhere, args, "r.return_date", q.EndDate)
	returnWhere, args = appendEqual(returnWhere, args, "r.customer_id", q.CustomerID)
	returnWhere, args = appendEqual(returnWhere, args, "l.material_id", q.MaterialID)

	cte := fmt.Sprintf(`
WITH shipments AS (
    SELECT to_char(s.shipment_date, 'YYYY-MM') AS month, o.customer_id, l.material_id,
           SUM(l.base_amount) AS revenue,
           SUM(l.cost_amount) AS cost
    FROM erp.sales_shipments s
    JOIN erp.sales_orders o ON o.tenant_id = s.tenant_id AND o.id = s.order_id
    JOIN erp.sales_shipment_lines l ON l.tenant_id = s.tenant_id AND l.shipment_id = s.id
    WHERE %s
    GROUP BY 1, 2, 3
), returns AS (
    SELECT to_char(r.return_date, 'YYYY-MM') AS month, r.customer_id, l.material_id,
           SUM(l.base_amount) AS revenue,
           SUM(l.cost_amount) AS cost
    FROM erp.sales_returns r
    JOIN erp.sales_return_lines l ON l.tenant_id = r.tenant_id AND l.return_id = r.id
    WHERE %s
    GROUP BY 1, 2, 3
), amounts AS (
    SELECT k.month, k.customer_id, k.material_id,
           COALESCE(sh.revenue, 0) - COALESCE(rt.revenue, 0) AS net_revenue,
           COALESCE(sh.cost, 0) - COALESCE(rt.cost, 0) AS cost
    FROM (
        SELECT month, customer_id, material_id FROM shipments
        UNION
        SELECT month, customer_id, material_id FROM returns
    ) k
    LEFT JOIN shipments sh ON sh.month = k.month AND sh.customer_id = k.customer_id AND sh.material_id = k.material_id
    LEFT JOIN returns rt ON rt.month = k.month AND rt.customer_id = k.customer_id AND rt.material_id = k.material_id
), combined AS (
    SELECT a.month, a.customer_id, a.material_id, a.net_revenue, a.cost,
           a.net_revenue - a.cost AS gross
    FROM amounts a
)`, shipWhere, returnWhere)

	fromSQL := `
FROM combined c
JOIN erp.partners p ON p.tenant_id = $1 AND p.id = c.customer_id
JOIN erp.materials m ON m.tenant_id = $1 AND m.id = c.material_id`

	rowsQuery := cte + `
SELECT c.month,
       p.code AS customer_code,
       p.name AS customer_name,
       m.code AS material_code,
       m.name AS material_name,
       c.customer_id::text AS customer_id,
       c.material_id::text AS material_id,
       round(c.net_revenue, 4)::text AS net_revenue_base,
       round(c.cost, 4)::text AS cost_base,
       round(c.gross, 4)::text AS gross_profit_base,
       CASE WHEN c.net_revenue = 0 THEN '0.00'
            ELSE round(c.gross / c.net_revenue * 100, 2)::text END AS gross_margin_pct` +
		fromSQL + `
ORDER BY c.month ASC, p.code ASC, m.code ASC, c.customer_id ASC, c.material_id ASC`

	countQuery := cte + `
SELECT count(*)::int` + fromSQL

	totalsQuery := cte + `
SELECT round(COALESCE(SUM(c.net_revenue), 0), 4)::text AS net_revenue_base,
       round(COALESCE(SUM(c.cost), 0), 4)::text AS cost_base,
       round(COALESCE(SUM(c.net_revenue), 0) - COALESCE(SUM(c.cost), 0), 4)::text AS gross_profit_base,
       CASE WHEN COALESCE(SUM(c.net_revenue), 0) = 0 THEN '0.00'
            ELSE round((COALESCE(SUM(c.net_revenue), 0) - COALESCE(SUM(c.cost), 0)) / COALESCE(SUM(c.net_revenue), 0) * 100, 2)::text
       END AS gross_margin_pct` +
		fromSQL

	data, err := r.runReport(ctx, reportQueries{count: countQuery, totals: totalsQuery, rows: rowsQuery}, args, limit, offset)
	if err != nil {
		return nil, err
	}
	for i := range data.Rows {
		month, _ := data.Rows[i].Values["month"].(string)
		customerID, _ := data.Rows[i].Values["customer_id"].(string)
		materialID, _ := data.Rows[i].Values["material_id"].(string)
		start, end, ok := monthRange(month)
		if !ok || customerID == "" || materialID == "" {
			continue
		}
		data.Rows[i].Drilldown = &domain.Drilldown{
			ReportKey: "sales-detail",
			Params: map[string]string{
				"start_date":  start,
				"end_date":    end,
				"customer_id": customerID,
				"material_id": materialID,
			},
		}
	}
	return data, nil
}
