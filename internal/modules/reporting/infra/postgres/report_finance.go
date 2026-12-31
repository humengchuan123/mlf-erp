package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/shopspring/decimal"
)

func (r *ReportRepository) invoiceAging(
	ctx context.Context,
	filter scope.Filter,
	tenantID, invoiceType string,
	q domain.Query,
	limit, offset int,
) (*domain.ReportData, error) {
	asOf := asOfDate(q.AsOf)
	args := []any{tenantID, invoiceType, asOf}
	where := "i.tenant_id = $1 AND i.invoice_type = $2 AND i.status IN ('open', 'partially_paid')" +
		" AND i.invoice_date <= $3::date" +
		" AND (i.base_total_amount - i.base_paid_amount - i.base_credited_amount + i.base_revalued_amount) > 0"
	where, args = appendOrgScope(where, args, "i", filter)
	where, args = appendEqual(where, args, "i.partner_id", q.PartnerID)

	cte := fmt.Sprintf(`
WITH filtered AS (
    SELECT i.partner_id,
           (i.base_total_amount - i.base_paid_amount - i.base_credited_amount + i.base_revalued_amount) AS outstanding,
           ($3::date - i.due_date) AS overdue_days
    FROM erp.finance_invoices i
    WHERE %s
), agg AS (
    SELECT partner_id, count(*)::int AS invoice_count,
           COALESCE(SUM(CASE WHEN overdue_days <= 0 THEN outstanding ELSE 0 END), 0) AS current,
           COALESCE(SUM(CASE WHEN overdue_days BETWEEN 1 AND 30 THEN outstanding ELSE 0 END), 0) AS days_1_30,
           COALESCE(SUM(CASE WHEN overdue_days BETWEEN 31 AND 60 THEN outstanding ELSE 0 END), 0) AS days_31_60,
           COALESCE(SUM(CASE WHEN overdue_days BETWEEN 61 AND 90 THEN outstanding ELSE 0 END), 0) AS days_61_90,
           COALESCE(SUM(CASE WHEN overdue_days > 90 THEN outstanding ELSE 0 END), 0) AS days_90_plus
    FROM filtered
    GROUP BY partner_id
)`, where)

	fromSQL := `
FROM agg a
LEFT JOIN erp.partners p ON p.tenant_id = $1 AND p.id = a.partner_id`

	rowsQuery := cte + `
SELECT COALESCE(p.code, '') AS partner_code,
       COALESCE(p.name, '') AS partner_name,
       a.invoice_count,
       round(a.current, 4)::text AS current,
       round(a.days_1_30, 4)::text AS days_1_30,
       round(a.days_31_60, 4)::text AS days_31_60,
       round(a.days_61_90, 4)::text AS days_61_90,
       round(a.days_90_plus, 4)::text AS days_90_plus,
       round(a.current + a.days_1_30 + a.days_31_60 + a.days_61_90 + a.days_90_plus, 4)::text AS total_outstanding` +
		fromSQL + `
ORDER BY COALESCE(p.code, '') ASC, a.partner_id ASC`

	countQuery := cte + `
SELECT count(*)::int` + fromSQL

	totalsQuery := cte + `
SELECT COALESCE(SUM(a.invoice_count), 0)::int AS invoice_count,
       round(COALESCE(SUM(a.current), 0), 4)::text AS current,
       round(COALESCE(SUM(a.days_1_30), 0), 4)::text AS days_1_30,
       round(COALESCE(SUM(a.days_31_60), 0), 4)::text AS days_31_60,
       round(COALESCE(SUM(a.days_61_90), 0), 4)::text AS days_61_90,
       round(COALESCE(SUM(a.days_90_plus), 0), 4)::text AS days_90_plus,
       round(COALESCE(SUM(a.current + a.days_1_30 + a.days_31_60 + a.days_61_90 + a.days_90_plus), 0), 4)::text AS total_outstanding` +
		fromSQL

	return r.runReport(ctx, reportQueries{count: countQuery, totals: totalsQuery, rows: rowsQuery}, args, limit, offset)
}

var reconciliationKeys = [3]string{"ap", "ar", "inventory"}

type glAccountMapping struct {
	accountCode string
	accountName string
}

func (r *ReportRepository) reconciliation(
	ctx context.Context,
	filter scope.Filter,
	tenantID string,
	q domain.Query,
	limit, offset int,
) (*domain.ReportData, error) {
	asOf := asOfDate(q.AsOf)
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return nil, fmt.Errorf("begin reconciliation transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	mappings, err := loadReconciliationMappings(ctx, tx, tenantID)
	if err != nil {
		return nil, err
	}

	rows := make([]domain.ReportRow, 0, len(reconciliationKeys))
	for _, accountKey := range reconciliationKeys {
		mapping := mappings[accountKey]
		glRaw := "0"
		if mapping.accountCode != "" {
			glRaw, err = reconciliationGLAmount(ctx, tx, filter, tenantID, asOf, accountKey, mapping.accountCode)
			if err != nil {
				return nil, err
			}
		}
		var subRaw string
		if accountKey == "inventory" {
			subRaw, err = reconciliationInventoryAmount(ctx, tx, filter, tenantID)
		} else {
			subRaw, err = reconciliationSubledgerAmount(ctx, tx, filter, tenantID, accountKey, asOf)
		}
		if err != nil {
			return nil, err
		}
		row, err := buildReconciliationRow(accountKey, mapping, subRaw, glRaw, asOf)
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}

	return &domain.ReportData{
		Rows:   sliceRows(rows, limit, offset),
		Total:  len(rows),
		Totals: map[string]any{},
	}, nil
}

func loadReconciliationMappings(ctx context.Context, tx pgx.Tx, tenantID string) (map[string]glAccountMapping, error) {
	rows, err := tx.Query(ctx, `
SELECT m.key, m.account_code, COALESCE(a.name, '') AS account_name
FROM erp.gl_account_mappings m
LEFT JOIN erp.gl_accounts a ON a.tenant_id = m.tenant_id AND a.code = m.account_code
WHERE m.tenant_id = $1 AND m.key IN ('ar', 'ap', 'inventory')`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("load reconciliation account mappings: %w", err)
	}
	defer rows.Close()

	mappings := make(map[string]glAccountMapping, len(reconciliationKeys))
	for rows.Next() {
		var key string
		var mapping glAccountMapping
		if err := rows.Scan(&key, &mapping.accountCode, &mapping.accountName); err != nil {
			return nil, fmt.Errorf("scan reconciliation account mapping: %w", err)
		}
		mappings[key] = mapping
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate reconciliation account mappings: %w", err)
	}
	return mappings, nil
}

func reconciliationGLAmount(
	ctx context.Context,
	tx pgx.Tx,
	filter scope.Filter,
	tenantID, asOf, accountKey, accountCode string,
) (string, error) {
	args := []any{tenantID, asOf, accountKey, accountCode}
	glWhere := "a.tenant_id = $1 AND a.code = $4 AND v.status IN ('posted', 'reversed')" +
		" AND ($3 = 'inventory' OR v.voucher_date <= $2::date)"
	glWhere, args = appendOrgScope(glWhere, args, "v", filter)

	var raw string
	if err := tx.QueryRow(ctx, `
SELECT COALESCE((
    SELECT SUM(CASE WHEN $3 = 'ap' THEN l.credit - l.debit ELSE l.debit - l.credit END)
    FROM erp.gl_accounts a
    JOIN erp.gl_voucher_lines l ON l.tenant_id = a.tenant_id AND l.account_id = a.id
    JOIN erp.gl_vouchers v ON v.tenant_id = l.tenant_id AND v.id = l.voucher_id
    WHERE `+glWhere+`
), 0)::text`, args...).Scan(&raw); err != nil {
		return "", fmt.Errorf("query reconciliation GL amount for %s: %w", accountKey, err)
	}
	return raw, nil
}

func reconciliationSubledgerAmount(
	ctx context.Context,
	tx pgx.Tx,
	filter scope.Filter,
	tenantID, accountKey, asOf string,
) (string, error) {
	invoiceType := "receivable"
	creditType := "sales_return"
	paymentType := "receipt"
	if accountKey == "ap" {
		invoiceType = "payable"
		creditType = "purchase_return"
		paymentType = "payment"
	}

	args := []any{tenantID, asOf, invoiceType, creditType, paymentType}
	invoiceWhere := "i.tenant_id = $1 AND i.invoice_type = $3 AND i.invoice_date <= $2::date"
	invoiceWhere, args = appendOrgScope(invoiceWhere, args, "i", filter)
	creditWhere := "c.tenant_id = $1 AND c.credit_type = $4 AND c.note_date <= $2::date"
	creditWhere, args = appendOrgScope(creditWhere, args, "c", filter)
	refundWhere := "rf.tenant_id = $1 AND rf.status = 'posted' AND rf.refund_date <= $2::date AND c.credit_type = $4"
	refundWhere, args = appendOrgScope(refundWhere, args, "rf", filter)
	paymentWhere := "p.tenant_id = $1 AND p.payment_type = $5 AND p.payment_date <= $2::date"
	paymentWhere, args = appendOrgScope(paymentWhere, args, "p", filter)

	query := fmt.Sprintf(`
SELECT (
    COALESCE((SELECT SUM(i.base_total_amount) FROM erp.finance_invoices i
              WHERE %s), 0)
    - COALESCE((SELECT SUM(c.base_amount) FROM erp.finance_credit_notes c
              WHERE %s), 0)
    + COALESCE((SELECT SUM(rf.base_amount) FROM erp.finance_credit_note_refunds rf
              JOIN erp.finance_credit_notes c ON c.tenant_id = rf.tenant_id AND c.id = rf.credit_note_id
              WHERE %s), 0)
    - COALESCE((SELECT SUM(p.base_amount) FROM erp.finance_payments p
              WHERE %s), 0)
)::text`, invoiceWhere, creditWhere, refundWhere, paymentWhere)

	var raw string
	if err := tx.QueryRow(ctx, query, args...).Scan(&raw); err != nil {
		return "", fmt.Errorf("query %s subledger amount: %w", accountKey, err)
	}
	return raw, nil
}

func reconciliationInventoryAmount(
	ctx context.Context,
	tx pgx.Tx,
	filter scope.Filter,
	tenantID string,
) (string, error) {
	args := []any{tenantID}
	where := "ib.tenant_id = $1"
	where, args = appendOrgScope(where, args, "ib", filter)

	var raw string
	if err := tx.QueryRow(ctx, `
SELECT round(COALESCE(SUM(round(ib.on_hand * ib.avg_cost, 4)), 0), 4)::text
FROM erp.inventory_balances ib
WHERE `+where, args...).Scan(&raw); err != nil {
		return "", fmt.Errorf("query inventory subledger amount: %w", err)
	}
	return raw, nil
}

func buildReconciliationRow(
	accountKey string,
	mapping glAccountMapping,
	subRaw, glRaw, asOf string,
) (domain.ReportRow, error) {
	sub, err := parseDecimal(subRaw)
	if err != nil {
		return domain.ReportRow{}, err
	}
	gl, err := parseDecimal(glRaw)
	if err != nil {
		return domain.ReportRow{}, err
	}
	diff := sub.Sub(gl)
	return domain.ReportRow{
		Values: map[string]any{
			"account":          accountKey,
			"account_code":     mapping.accountCode,
			"account_name":     mapping.accountName,
			"subledger_amount": sub.StringFixed(4),
			"gl_amount":        gl.StringFixed(4),
			"difference":       diff.StringFixed(4),
			"status":           domain.ReconciliationStatus(diff),
		},
		Drilldown: reconciliationDrilldown(accountKey, asOf),
	}, nil
}

func reconciliationDrilldown(accountKey, asOf string) *domain.Drilldown {
	switch accountKey {
	case "ar":
		return &domain.Drilldown{ReportKey: "ar-aging", Params: map[string]string{"as_of": asOf}}
	case "ap":
		return &domain.Drilldown{ReportKey: "ap-aging", Params: map[string]string{"as_of": asOf}}
	case "inventory":
		return &domain.Drilldown{ReportKey: "inventory-balance", Params: map[string]string{}}
	default:
		return nil
	}
}

func parseDecimal(raw string) (decimal.Decimal, error) {
	value, err := decimal.NewFromString(raw)
	if err != nil {
		return decimal.Zero, fmt.Errorf("parse decimal %q: %w", raw, err)
	}
	return value, nil
}
