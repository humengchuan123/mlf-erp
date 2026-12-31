package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
)

type DashboardRepository struct {
	db *pgxpool.Pool
}

var _ domain.DashboardRepository = (*DashboardRepository)(nil)

func NewDashboardRepository(db *pgxpool.Pool) *DashboardRepository {
	return &DashboardRepository{db: db}
}

// dashboardPeriod returns the UTC date bounds for the dashboard snapshot:
// the inclusive month start, the exclusive next-month start and today.
func dashboardPeriod(now time.Time) (monthStart, nextMonth, today string) {
	utc := now.UTC()
	start := time.Date(utc.Year(), utc.Month(), 1, 0, 0, 0, 0, time.UTC)
	return start.Format("2006-01-02"), start.AddDate(0, 1, 0).Format("2006-01-02"), utc.Format("2006-01-02")
}

func (r *DashboardRepository) DashboardMetrics(
	ctx context.Context,
	filter scope.Filter,
	tenantID string,
	query domain.DashboardQuery,
	now time.Time,
) (*domain.DashboardMetrics, error) {
	monthStart, nextMonth, today := dashboardPeriod(now)

	// All sections share one read-only REPEATABLE READ snapshot so the
	// dashboard cards cannot disagree with each other mid-posting.
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return nil, fmt.Errorf("begin dashboard transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	metrics := &domain.DashboardMetrics{}

	if query.SalesOrders {
		args := []any{tenantID, monthStart, nextMonth}
		where := "o.tenant_id = $1 AND o.status <> 'cancelled' AND o.order_date >= $2::date AND o.order_date < $3::date"
		where, args = appendOrgScope(where, args, "o", filter)
		if err := tx.QueryRow(ctx, `
SELECT count(*)::int, round(COALESCE(SUM(o.base_total_amount), 0), 4)::text
FROM erp.sales_orders o
WHERE `+where, args...).Scan(&metrics.SalesOrderCount, &metrics.SalesOrderBaseTotal); err != nil {
			return nil, fmt.Errorf("query dashboard sales orders: %w", err)
		}
	}

	if query.PurchaseOrders {
		args := []any{tenantID, monthStart, nextMonth}
		where := "o.tenant_id = $1 AND o.status <> 'cancelled' AND o.order_date >= $2::date AND o.order_date < $3::date"
		where, args = appendOrgScope(where, args, "o", filter)
		if err := tx.QueryRow(ctx, `
SELECT count(*)::int, round(COALESCE(SUM(o.base_total_amount), 0), 4)::text
FROM erp.purchase_orders o
WHERE `+where, args...).Scan(&metrics.PurchaseOrderCount, &metrics.PurchaseOrderBaseTotal); err != nil {
			return nil, fmt.Errorf("query dashboard purchase orders: %w", err)
		}
	}

	if query.Inventory {
		args := []any{tenantID}
		where := "ib.tenant_id = $1"
		where, args = appendOrgScope(where, args, "ib", filter)
		if err := tx.QueryRow(ctx, `
SELECT (count(DISTINCT ib.material_id) FILTER (WHERE ib.on_hand > 0))::int,
       round(COALESCE(SUM(round(ib.on_hand * ib.avg_cost, 4)), 0), 4)::text
FROM erp.inventory_balances ib
WHERE `+where, args...).Scan(&metrics.InventoryMaterialCount, &metrics.InventoryTotalValue); err != nil {
			return nil, fmt.Errorf("query dashboard inventory: %w", err)
		}
	}

	if query.InventoryAlerts {
		args := []any{tenantID}
		where := "a.tenant_id = $1 AND a.status = 'active'"
		// Stock alerts inherit organization scope from their rule, matching
		// inventory's alert listing queries.
		where, args = appendOrgScope(where, args, "r", filter)
		if err := tx.QueryRow(ctx, `
SELECT count(*)::int
FROM erp.inventory_stock_alerts a
JOIN erp.inventory_alert_rules r ON r.tenant_id = a.tenant_id AND r.id = a.rule_id
WHERE `+where, args...).Scan(&metrics.AlertOpenCount); err != nil {
			return nil, fmt.Errorf("query dashboard inventory alerts: %w", err)
		}
	}

	if query.Invoices {
		args := []any{tenantID, today}
		where := "i.tenant_id = $1 AND i.status IN ('open', 'partially_paid') AND i.invoice_date <= $2::date" +
			" AND (i.base_total_amount - i.base_paid_amount - i.base_credited_amount + i.base_revalued_amount) > 0"
		where, args = appendOrgScope(where, args, "i", filter)
		const outstanding = "(i.base_total_amount - i.base_paid_amount - i.base_credited_amount + i.base_revalued_amount)"
		if err := tx.QueryRow(ctx, `
SELECT round(COALESCE(SUM(CASE WHEN i.invoice_type = 'receivable' THEN `+outstanding+` ELSE 0 END), 0), 4)::text,
       round(COALESCE(SUM(CASE WHEN i.invoice_type = 'payable' THEN `+outstanding+` ELSE 0 END), 0), 4)::text
FROM erp.finance_invoices i
WHERE `+where, args...).Scan(&metrics.AROutstanding, &metrics.APOutstanding); err != nil {
			return nil, fmt.Errorf("query dashboard invoices: %w", err)
		}
	}

	if query.Payments {
		args := []any{tenantID, monthStart, nextMonth}
		where := "p.tenant_id = $1 AND p.payment_date >= $2::date AND p.payment_date < $3::date" +
			" AND p.payment_type IN ('receipt', 'payment')"
		where, args = appendOrgScope(where, args, "p", filter)
		if err := tx.QueryRow(ctx, `
SELECT (count(*) FILTER (WHERE p.payment_type = 'receipt'))::int,
       round(COALESCE(SUM(CASE WHEN p.payment_type = 'receipt' THEN p.base_amount ELSE 0 END), 0), 4)::text,
       (count(*) FILTER (WHERE p.payment_type = 'payment'))::int,
       round(COALESCE(SUM(CASE WHEN p.payment_type = 'payment' THEN p.base_amount ELSE 0 END), 0), 4)::text
FROM erp.finance_payments p
WHERE `+where, args...).Scan(
			&metrics.ReceiptCount,
			&metrics.ReceiptsBase,
			&metrics.PaymentCount,
			&metrics.PaymentsBase,
		); err != nil {
			return nil, fmt.Errorf("query dashboard payments: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit dashboard transaction: %w", err)
	}
	return metrics, nil
}
