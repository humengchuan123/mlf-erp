package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	approvaldomain "github.com/mlf-erp/mlf-erp/internal/modules/approval/domain"
	gldomain "github.com/mlf-erp/mlf-erp/internal/modules/gl/domain"
	glpost "github.com/mlf-erp/mlf-erp/internal/modules/gl/infra/postgres"
	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/approvalintent"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/shopspring/decimal"
)

type CodeGenerator interface {
	Next(ctx context.Context, tenantID, entity string) (string, error)
}

// CostPeriodRepository builds and reads tenant-wide monthly cost snapshots.
// Cost periods are tenant-wide; organization data scope is not applied here and
// access is controlled by the inventory.cost.read / inventory.cost.close
// permissions.
type CostPeriodRepository struct {
	db    *pgxpool.Pool
	codes CodeGenerator
}

func NewCostPeriodRepository(db *pgxpool.Pool, codes CodeGenerator) *CostPeriodRepository {
	return &CostPeriodRepository{db: db, codes: codes}
}

type costPeriodQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

const costPeriodSelect = `
	SELECT id::text, tenant_id::text, year, month, period_start, period_end, status,
	       opening_value::text, inbound_value::text, outbound_value::text,
	       adjustment_value::text, closing_value::text, cogs_amount::text,
	       gl_inventory_value::text, gl_cogs_amount::text,
	       inventory_difference::text, cogs_difference::text,
	       variance_amount::text, variance_voucher_code, reversal_voucher_code,
	       closed_at, COALESCE(closed_by::text, ''),
	       reopened_at, COALESCE(reopened_by::text, ''),
	       reopen_reason, created_at, updated_at
	FROM erp.inventory_cost_periods`

func (r *CostPeriodRepository) List(
	ctx context.Context,
	_ scope.Filter,
	tenantID string,
	year int,
	status string,
) ([]*domain.CostPeriod, int, error) {
	args := []any{tenantID}
	where := "tenant_id = $1"
	if year != 0 {
		args = append(args, year)
		where += fmt.Sprintf(" AND year = $%d", len(args))
	}
	if status != "" {
		args = append(args, status)
		where += fmt.Sprintf(" AND status = $%d", len(args))
	}

	rows, err := r.db.Query(ctx, costPeriodSelect+`
		WHERE `+where+`
		ORDER BY year DESC, month DESC`, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list inventory cost periods: %w", err)
	}
	defer rows.Close()

	items := make([]*domain.CostPeriod, 0)
	for rows.Next() {
		item, err := scanCostPeriod(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("scan inventory cost period: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate inventory cost periods: %w", err)
	}
	return items, len(items), nil
}

func (r *CostPeriodRepository) Get(
	ctx context.Context,
	_ scope.Filter,
	tenantID, id string,
) (*domain.CostPeriod, error) {
	return loadCostPeriodDetail(ctx, r.db, tenantID, id)
}

// Close snapshots one month in a single transaction. Re-closing an already
// closed period is idempotent and returns the stored snapshot unchanged.
func (r *CostPeriodRepository) Close(
	ctx context.Context,
	filter scope.Filter,
	tenantID, userID string,
	year, month int,
) (*domain.CostPeriod, error) {
	if tenantID == "" || userID == "" {
		return nil, domain.ErrInvalidInput
	}
	if year < 2000 || year > 2100 || month < 1 || month > 12 {
		return nil, domain.ErrInvalidInput
	}

	periodStart := time.Date(year, time.Month(month), 1, 0, 0, 0, 0, time.UTC)
	periodEnd := time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC)

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin inventory cost period close: %w", err)
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `
		INSERT INTO erp.inventory_cost_periods (
			id, tenant_id, year, month, period_start, period_end
		) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (tenant_id, year, month) DO NOTHING`,
		uuid.NewString(), tenantID, year, month, periodStart, periodEnd,
	); err != nil {
		return nil, fmt.Errorf("insert inventory cost period: %w", err)
	}

	var periodID, status string
	err = tx.QueryRow(ctx, `
		SELECT id::text, status
		FROM erp.inventory_cost_periods
		WHERE tenant_id = $1 AND year = $2 AND month = $3
		FOR UPDATE`, tenantID, year, month).Scan(&periodID, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock inventory cost period: %w", err)
	}

	if status == domain.CostPeriodStatusClosed {
		item, err := loadCostPeriodDetail(ctx, tx, tenantID, periodID)
		if err != nil {
			return nil, err
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, fmt.Errorf("commit idempotent inventory cost period close: %w", err)
		}
		return item, nil
	}
	if status != domain.CostPeriodStatusOpen {
		return nil, domain.ErrConflict
	}

	if err := glpost.CheckPeriodOpen(ctx, tx, tenantID, periodEnd); err != nil {
		if errors.Is(err, gldomain.ErrPeriodClosed) {
			return nil, domain.ErrPeriodClosed
		}
		return nil, fmt.Errorf("check accounting period for inventory cost close: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		DELETE FROM erp.inventory_cost_period_lines
		WHERE tenant_id = $1 AND period_id = $2`, tenantID, periodID); err != nil {
		return nil, fmt.Errorf("delete inventory cost period lines: %w", err)
	}

	lines, err := buildCostPeriodLines(ctx, tx, tenantID, periodID, periodStart, periodEnd)
	if err != nil {
		return nil, err
	}

	for _, line := range lines {
		if _, err := tx.Exec(ctx, `
			INSERT INTO erp.inventory_cost_period_lines (
				id, tenant_id, period_id, warehouse_id, material_id,
				opening_qty, opening_value, inbound_qty, inbound_value,
				outbound_qty, outbound_value, adjustment_value,
				closing_qty, closing_value, cogs_amount
			) VALUES (
				$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15
			)`,
			line.ID, tenantID, periodID, line.WarehouseID, line.MaterialID,
			line.OpeningQty.String(), line.OpeningValue.String(),
			line.InboundQty.String(), line.InboundValue.String(),
			line.OutboundQty.String(), line.OutboundValue.String(),
			line.AdjustmentValue.String(),
			line.ClosingQty.String(), line.ClosingValue.String(), line.COGSAmount.String(),
		); err != nil {
			return nil, fmt.Errorf("insert inventory cost period line: %w", err)
		}
	}

	opening, inbound, outbound, adjustment, closing, cogs := domain.PeriodTotals(lines)

	var glInventoryRaw, glCogsRaw string
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(SUM(l.debit - l.credit), 0)::text
		FROM erp.gl_vouchers v
		JOIN erp.gl_voucher_lines l ON l.tenant_id = v.tenant_id AND l.voucher_id = v.id
		JOIN erp.gl_account_mappings gm ON gm.tenant_id = v.tenant_id AND gm.key = 'inventory'
		JOIN erp.gl_accounts a ON a.tenant_id = v.tenant_id AND a.code = gm.account_code
		WHERE v.tenant_id = $1
		  AND v.status IN ('posted', 'reversed')
		  AND v.voucher_date <= $2::date
		  AND l.account_id = a.id`,
		tenantID, periodEnd,
	).Scan(&glInventoryRaw); err != nil {
		return nil, fmt.Errorf("sum GL inventory balance for cost period: %w", err)
	}

	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(SUM(l.debit - l.credit), 0)::text
		FROM erp.gl_vouchers v
		JOIN erp.gl_voucher_lines l ON l.tenant_id = v.tenant_id AND l.voucher_id = v.id
		JOIN erp.gl_account_mappings gm ON gm.tenant_id = v.tenant_id AND gm.key = 'cogs'
		JOIN erp.gl_accounts a ON a.tenant_id = v.tenant_id AND a.code = gm.account_code
		WHERE v.tenant_id = $1
		  AND v.status IN ('posted', 'reversed')
		  AND v.voucher_date >= $2::date
		  AND v.voucher_date <= $3::date
		  AND v.voucher_type NOT IN ('period_close', 'period_close_reversal', 'year_close')
		  AND l.account_id = a.id`,
		tenantID, periodStart, periodEnd,
	).Scan(&glCogsRaw); err != nil {
		return nil, fmt.Errorf("sum GL cogs for cost period: %w", err)
	}

	glInventory := decimal.RequireFromString(glInventoryRaw).Round(4)
	glCogs := decimal.RequireFromString(glCogsRaw).Round(4)
	inventoryDifference := closing.Sub(glInventory).Round(4)
	cogsDifference := cogs.Sub(glCogs).Round(4)

	varianceAmount := decimal.Zero
	varianceVoucherCode := ""
	if inventoryDifference.Abs().GreaterThan(costPeriodVarianceTolerance) {
		orgID, err := costPeriodVoucherOrgID(ctx, tx, tenantID, filter.OrgID)
		if err != nil {
			return nil, err
		}
		voucherCode, err := r.nextGLVoucherCode(ctx, tenantID)
		if err != nil {
			return nil, fmt.Errorf("generate inventory cost period variance voucher code: %w", err)
		}
		if err := glpost.PostCostPeriodVariance(ctx, tx, glpost.CostPeriodVariancePosting{
			TenantID:    tenantID,
			OrgID:       orgID,
			VoucherCode: voucherCode,
			SourceID:    uuid.NewString(),
			SourceCode:  fmt.Sprintf("CP-%04d-%02d", year, month),
			CreatedBy:   userID,
			VoucherDate: periodEnd,
			Amount:      inventoryDifference,
		}); err != nil {
			if errors.Is(err, gldomain.ErrPeriodClosed) {
				return nil, domain.ErrPeriodClosed
			}
			return nil, fmt.Errorf("post inventory cost period variance: %w", err)
		}
		varianceAmount = inventoryDifference
		varianceVoucherCode = voucherCode
	}

	if _, err := tx.Exec(ctx, `
		UPDATE erp.inventory_cost_periods
		SET opening_value = $3, inbound_value = $4, outbound_value = $5,
		    adjustment_value = $6, closing_value = $7, cogs_amount = $8,
		    gl_inventory_value = $9, gl_cogs_amount = $10,
		    inventory_difference = $11, cogs_difference = $12,
		    variance_amount = $13, variance_voucher_code = $14,
		    reversal_voucher_code = '',
		    status = 'closed', closed_at = now(), closed_by = $15,
		    updated_at = now()
		WHERE tenant_id = $1 AND id = $2`,
		tenantID, periodID,
		opening.String(), inbound.String(), outbound.String(),
		adjustment.String(), closing.String(), cogs.String(),
		glInventory.String(), glCogs.String(),
		inventoryDifference.String(), cogsDifference.String(),
		varianceAmount.String(), varianceVoucherCode, userID,
	); err != nil {
		return nil, fmt.Errorf("update inventory cost period close: %w", err)
	}

	item, err := loadCostPeriodDetail(ctx, tx, tenantID, periodID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit inventory cost period close: %w", err)
	}
	return item, nil
}

func (r *CostPeriodRepository) Reopen(
	ctx context.Context,
	filter scope.Filter,
	tenantID, id, userID, reason, approvalRequestID string,
) (*domain.CostPeriod, error) {
	reason = strings.TrimSpace(reason)
	if tenantID == "" || userID == "" {
		return nil, domain.ErrInvalidInput
	}
	if reason == "" {
		return nil, domain.ErrReasonRequired
	}

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin inventory cost period reopen: %w", err)
	}
	defer tx.Rollback(ctx)

	if approvalRequestID != "" {
		if err := approvalintent.LockPending(ctx, tx, tenantID, approvalRequestID, string(approvaldomain.DocumentCostPeriodReopen), id); err != nil {
			return nil, err
		}
	} else {
		pending, err := approvalintent.HasPending(ctx, tx, tenantID, string(approvaldomain.DocumentCostPeriodReopen), id, "")
		if err != nil {
			return nil, err
		}
		if pending {
			return nil, domain.ErrCostPeriodApprovalPending
		}
	}

	var status string
	var year, month int
	var varianceAmountRaw, varianceVoucherCode, reversalVoucherCode string
	err = tx.QueryRow(ctx, `
		SELECT status, year, month, variance_amount::text,
		       variance_voucher_code, reversal_voucher_code
		FROM erp.inventory_cost_periods
		WHERE tenant_id = $1 AND id = $2
		FOR UPDATE`, tenantID, id).Scan(
		&status, &year, &month, &varianceAmountRaw,
		&varianceVoucherCode, &reversalVoucherCode,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock inventory cost period reopen: %w", err)
	}
	if status != domain.CostPeriodStatusClosed {
		return nil, domain.ErrConflict
	}

	if varianceVoucherCode != "" && reversalVoucherCode == "" {
		orgID, err := costPeriodVoucherOrgID(ctx, tx, tenantID, filter.OrgID)
		if err != nil {
			return nil, err
		}
		voucherCode, err := r.nextGLVoucherCode(ctx, tenantID)
		if err != nil {
			return nil, fmt.Errorf("generate inventory cost period variance reversal voucher code: %w", err)
		}
		periodEnd := time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC)
		if err := glpost.PostCostPeriodVariance(ctx, tx, glpost.CostPeriodVariancePosting{
			TenantID:    tenantID,
			OrgID:       orgID,
			VoucherCode: voucherCode,
			SourceID:    uuid.NewString(),
			SourceCode:  fmt.Sprintf("CP-%04d-%02d-R", year, month),
			CreatedBy:   userID,
			VoucherDate: periodEnd,
			Amount:      decimal.RequireFromString(varianceAmountRaw),
			Reversal:    true,
		}); err != nil {
			if errors.Is(err, gldomain.ErrPeriodClosed) {
				return nil, domain.ErrPeriodClosed
			}
			return nil, fmt.Errorf("post inventory cost period variance reversal: %w", err)
		}
		reversalVoucherCode = voucherCode
	}

	if _, err := tx.Exec(ctx, `
		UPDATE erp.inventory_cost_periods
		SET status = 'open', reopened_at = now(), reopened_by = $3,
		    reopen_reason = $4, reversal_voucher_code = $5, updated_at = now()
		WHERE tenant_id = $1 AND id = $2`,
		tenantID, id, userID, reason, reversalVoucherCode,
	); err != nil {
		return nil, fmt.Errorf("update inventory cost period reopen: %w", err)
	}

	if approvalRequestID != "" {
		if err := approvalintent.MarkExecuted(ctx, tx, tenantID, approvalRequestID, userID); err != nil {
			return nil, err
		}
	}

	item, err := loadCostPeriodDetail(ctx, tx, tenantID, id)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit inventory cost period reopen: %w", err)
	}
	return item, nil
}

var costPeriodVarianceTolerance = decimal.RequireFromString("0.01")

func (r *CostPeriodRepository) nextGLVoucherCode(ctx context.Context, tenantID string) (string, error) {
	if r.codes == nil {
		return "", domain.ErrInvalidInput
	}
	return r.codes.Next(ctx, tenantID, "gl_voucher")
}

// costPeriodVoucherOrgID keeps the variance voucher in the actor's
// organization when available. Cost periods are tenant-wide, so an actor
// without an organization falls back to the tenant's root organization.
func costPeriodVoucherOrgID(ctx context.Context, tx pgx.Tx, tenantID, preferred string) (string, error) {
	if preferred != "" {
		return preferred, nil
	}
	var orgID string
	err := tx.QueryRow(ctx, `
		SELECT id::text
		FROM erp.organizations
		WHERE tenant_id = $1
		ORDER BY (parent_id IS NULL) DESC, path, id
		LIMIT 1`, tenantID).Scan(&orgID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", domain.ErrInvalidInput
	}
	if err != nil {
		return "", fmt.Errorf("load organization for inventory cost period variance: %w", err)
	}
	return orgID, nil
}

func buildCostPeriodLines(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, periodID string,
	periodStart, periodEnd time.Time,
) ([]*domain.CostPeriodLine, error) {
	rows, err := tx.Query(ctx, `
		WITH opening AS (
			SELECT t.warehouse_id, t.material_id,
			       SUM(CASE
			           WHEN t.direction = 'in' THEN t.quantity
			           WHEN t.direction = 'out' THEN -t.quantity
			           ELSE 0
			       END) AS opening_qty,
			       SUM(CASE
			           WHEN t.direction = 'in' THEN t.amount
			           WHEN t.direction = 'out' THEN -t.amount
			           WHEN t.direction = 'adjust' THEN t.amount
			           ELSE 0
			       END) AS opening_value
			FROM erp.inventory_transactions t
			WHERE t.tenant_id = $1 AND t.occurred_at < $2::date
			GROUP BY t.warehouse_id, t.material_id
		), movement AS (
			SELECT t.warehouse_id, t.material_id,
			       SUM(CASE WHEN t.direction = 'in' THEN t.quantity ELSE 0 END) AS inbound_qty,
			       SUM(CASE WHEN t.direction = 'in' THEN t.amount ELSE 0 END) AS inbound_value,
			       SUM(CASE WHEN t.direction = 'out' THEN t.quantity ELSE 0 END) AS outbound_qty,
			       SUM(CASE WHEN t.direction = 'out' THEN t.amount ELSE 0 END) AS outbound_value,
			       SUM(CASE WHEN t.direction = 'adjust' THEN t.amount ELSE 0 END) AS adjustment_value,
			       SUM(CASE
			           WHEN t.direction = 'out' AND t.biz_type = 'sales_shipment' THEN t.amount
			           WHEN t.direction = 'in' AND t.biz_type = 'sales_return' THEN -t.amount
			           ELSE 0
			       END) AS cogs_amount
			FROM erp.inventory_transactions t
			WHERE t.tenant_id = $1
			  AND t.occurred_at >= $2::date
			  AND t.occurred_at < ($3::date + 1)
			GROUP BY t.warehouse_id, t.material_id
		)
		SELECT x.warehouse_id::text, x.material_id::text,
		       x.opening_qty::text, x.opening_value::text,
		       x.inbound_qty::text, x.inbound_value::text,
		       x.outbound_qty::text, x.outbound_value::text,
		       x.adjustment_value::text,
		       (x.opening_qty + x.inbound_qty - x.outbound_qty)::text,
		       (x.opening_value + x.inbound_value - x.outbound_value + x.adjustment_value)::text,
		       x.cogs_amount::text
		FROM (
			SELECT COALESCE(o.warehouse_id, m.warehouse_id) AS warehouse_id,
			       COALESCE(o.material_id, m.material_id) AS material_id,
			       COALESCE(o.opening_qty, 0) AS opening_qty,
			       COALESCE(o.opening_value, 0) AS opening_value,
			       COALESCE(m.inbound_qty, 0) AS inbound_qty,
			       COALESCE(m.inbound_value, 0) AS inbound_value,
			       COALESCE(m.outbound_qty, 0) AS outbound_qty,
			       COALESCE(m.outbound_value, 0) AS outbound_value,
			       COALESCE(m.adjustment_value, 0) AS adjustment_value,
			       COALESCE(m.cogs_amount, 0) AS cogs_amount
			FROM opening o
			FULL OUTER JOIN movement m
			  ON m.warehouse_id = o.warehouse_id AND m.material_id = o.material_id
		) x
		WHERE x.opening_qty <> 0 OR x.opening_value <> 0
		   OR x.inbound_qty <> 0 OR x.inbound_value <> 0
		   OR x.outbound_qty <> 0 OR x.outbound_value <> 0
		   OR x.adjustment_value <> 0 OR x.cogs_amount <> 0
		ORDER BY x.warehouse_id, x.material_id`,
		tenantID, periodStart, periodEnd)
	if err != nil {
		return nil, fmt.Errorf("aggregate inventory cost period lines: %w", err)
	}

	lines := make([]*domain.CostPeriodLine, 0)
	for rows.Next() {
		line := &domain.CostPeriodLine{
			ID:       uuid.NewString(),
			TenantID: tenantID,
			PeriodID: periodID,
		}
		var openingQty, openingValue, inboundQty, inboundValue string
		var outboundQty, outboundValue, adjustmentValue string
		var closingQty, closingValue, cogsAmount string
		if err := rows.Scan(
			&line.WarehouseID, &line.MaterialID,
			&openingQty, &openingValue,
			&inboundQty, &inboundValue,
			&outboundQty, &outboundValue,
			&adjustmentValue,
			&closingQty, &closingValue,
			&cogsAmount,
		); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan inventory cost period line: %w", err)
		}
		line.OpeningQty = decimal.RequireFromString(openingQty)
		line.OpeningValue = decimal.RequireFromString(openingValue)
		line.InboundQty = decimal.RequireFromString(inboundQty)
		line.InboundValue = decimal.RequireFromString(inboundValue)
		line.OutboundQty = decimal.RequireFromString(outboundQty)
		line.OutboundValue = decimal.RequireFromString(outboundValue)
		line.AdjustmentValue = decimal.RequireFromString(adjustmentValue)
		line.ClosingQty = decimal.RequireFromString(closingQty)
		line.ClosingValue = decimal.RequireFromString(closingValue)
		line.COGSAmount = decimal.RequireFromString(cogsAmount)
		lines = append(lines, line)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("iterate inventory cost period lines: %w", err)
	}
	rows.Close()
	return lines, nil
}

func loadCostPeriodDetail(ctx context.Context, q costPeriodQuerier, tenantID, id string) (*domain.CostPeriod, error) {
	item, err := scanCostPeriod(q.QueryRow(ctx, costPeriodSelect+`
		WHERE tenant_id = $1 AND id = $2`, tenantID, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get inventory cost period: %w", err)
	}

	lines, err := loadCostPeriodLines(ctx, q, tenantID, id)
	if err != nil {
		return nil, err
	}
	item.Lines = lines
	return item, nil
}

func loadCostPeriodLines(ctx context.Context, q costPeriodQuerier, tenantID, periodID string) ([]*domain.CostPeriodLine, error) {
	rows, err := q.Query(ctx, `
		SELECT l.id::text, l.tenant_id::text, l.period_id::text,
		       l.warehouse_id::text, COALESCE(w.name, ''),
		       l.material_id::text, COALESCE(m.code, ''), COALESCE(m.name, ''),
		       l.opening_qty::text, l.opening_value::text,
		       l.inbound_qty::text, l.inbound_value::text,
		       l.outbound_qty::text, l.outbound_value::text,
		       l.adjustment_value::text, l.closing_qty::text, l.closing_value::text,
		       l.cogs_amount::text, l.created_at
		FROM erp.inventory_cost_period_lines l
		LEFT JOIN erp.warehouses w ON w.tenant_id = l.tenant_id AND w.id = l.warehouse_id
		LEFT JOIN erp.materials m ON m.tenant_id = l.tenant_id AND m.id = l.material_id
		WHERE l.tenant_id = $1 AND l.period_id = $2
		ORDER BY COALESCE(w.code, ''), COALESCE(m.code, ''), l.warehouse_id, l.material_id`,
		tenantID, periodID)
	if err != nil {
		return nil, fmt.Errorf("list inventory cost period lines: %w", err)
	}
	defer rows.Close()

	lines := make([]*domain.CostPeriodLine, 0)
	for rows.Next() {
		line := &domain.CostPeriodLine{}
		var openingQty, openingValue, inboundQty, inboundValue string
		var outboundQty, outboundValue, adjustmentValue string
		var closingQty, closingValue, cogsAmount string
		if err := rows.Scan(
			&line.ID, &line.TenantID, &line.PeriodID,
			&line.WarehouseID, &line.WarehouseName,
			&line.MaterialID, &line.MaterialCode, &line.MaterialName,
			&openingQty, &openingValue,
			&inboundQty, &inboundValue,
			&outboundQty, &outboundValue,
			&adjustmentValue, &closingQty, &closingValue,
			&cogsAmount, &line.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan inventory cost period line: %w", err)
		}
		line.OpeningQty = decimal.RequireFromString(openingQty)
		line.OpeningValue = decimal.RequireFromString(openingValue)
		line.InboundQty = decimal.RequireFromString(inboundQty)
		line.InboundValue = decimal.RequireFromString(inboundValue)
		line.OutboundQty = decimal.RequireFromString(outboundQty)
		line.OutboundValue = decimal.RequireFromString(outboundValue)
		line.AdjustmentValue = decimal.RequireFromString(adjustmentValue)
		line.ClosingQty = decimal.RequireFromString(closingQty)
		line.ClosingValue = decimal.RequireFromString(closingValue)
		line.COGSAmount = decimal.RequireFromString(cogsAmount)
		lines = append(lines, line)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate inventory cost period lines: %w", err)
	}
	return lines, nil
}

type costPeriodScanner interface {
	Scan(dest ...any) error
}

func scanCostPeriod(row costPeriodScanner) (*domain.CostPeriod, error) {
	item := &domain.CostPeriod{}
	var opening, inbound, outbound, adjustment, closing, cogs string
	var glInventory, glCogs, inventoryDifference, cogsDifference string
	var varianceAmount string
	var closedAt, reopenedAt *time.Time
	if err := row.Scan(
		&item.ID, &item.TenantID, &item.Year, &item.Month,
		&item.PeriodStart, &item.PeriodEnd, &item.Status,
		&opening, &inbound, &outbound, &adjustment, &closing, &cogs,
		&glInventory, &glCogs, &inventoryDifference, &cogsDifference,
		&varianceAmount, &item.VarianceVoucherCode, &item.ReversalVoucherCode,
		&closedAt, &item.ClosedBy, &reopenedAt, &item.ReopenedBy,
		&item.ReopenReason, &item.CreatedAt, &item.UpdatedAt,
	); err != nil {
		return nil, err
	}
	item.OpeningValue = decimal.RequireFromString(opening)
	item.InboundValue = decimal.RequireFromString(inbound)
	item.OutboundValue = decimal.RequireFromString(outbound)
	item.AdjustmentValue = decimal.RequireFromString(adjustment)
	item.ClosingValue = decimal.RequireFromString(closing)
	item.COGSAmount = decimal.RequireFromString(cogs)
	item.GLInventoryValue = decimal.RequireFromString(glInventory)
	item.GLCogsAmount = decimal.RequireFromString(glCogs)
	item.InventoryDifference = decimal.RequireFromString(inventoryDifference)
	item.COGSDifference = decimal.RequireFromString(cogsDifference)
	item.VarianceAmount = decimal.RequireFromString(varianceAmount)
	item.ClosedAt = closedAt
	item.ReopenedAt = reopenedAt
	item.Lines = make([]*domain.CostPeriodLine, 0)
	return item, nil
}
