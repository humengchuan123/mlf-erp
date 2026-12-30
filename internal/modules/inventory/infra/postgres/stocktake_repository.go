package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	glpost "github.com/mlf-erp/mlf-erp/internal/modules/gl/infra/postgres"
	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/costperiod"
	"github.com/mlf-erp/mlf-erp/internal/platform/lottrack"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/mlf-erp/mlf-erp/internal/platform/stockalert"
	"github.com/mlf-erp/mlf-erp/internal/platform/stockfreeze"
	"github.com/shopspring/decimal"
)

type StocktakeRepository struct {
	db *pgxpool.Pool
}

func NewStocktakeRepository(db *pgxpool.Pool) *StocktakeRepository {
	return &StocktakeRepository{db: db}
}

const stocktakeSelectSQL = `
	SELECT s.id::text, s.tenant_id::text, s.org_id::text, s.code,
	       s.warehouse_id::text, COALESCE(w.name, ''), s.stocktake_date,
	       s.status, s.remark, s.gain_amount::text, s.loss_amount::text,
	       s.voucher_code, s.created_by::text, s.created_at,
	       s.posted_at, COALESCE(s.posted_by::text, ''),
	       s.cancelled_at, COALESCE(s.cancelled_by::text, '')
	FROM erp.inventory_stocktakes s
	LEFT JOIN erp.warehouses w ON w.tenant_id = s.tenant_id AND w.id = s.warehouse_id`

func scanStocktakeHeader(row pgx.Row) (*domain.Stocktake, error) {
	item := &domain.Stocktake{}
	var gainRaw, lossRaw string
	if err := row.Scan(
		&item.ID, &item.TenantID, &item.OrgID, &item.Code,
		&item.WarehouseID, &item.WarehouseName, &item.StocktakeDate,
		&item.Status, &item.Remark, &gainRaw, &lossRaw,
		&item.VoucherCode, &item.CreatedBy, &item.CreatedAt,
		&item.PostedAt, &item.PostedBy,
		&item.CancelledAt, &item.CancelledBy,
	); err != nil {
		return nil, err
	}
	item.GainAmount = decimal.RequireFromString(gainRaw)
	item.LossAmount = decimal.RequireFromString(lossRaw)
	return item, nil
}

func mapStocktakeDBError(err error) error {
	switch pgConstraintName(err) {
	case "inventory_stocktakes_counting_idx":
		return domain.ErrStocktakeInProgress
	case "inventory_stocktakes_code_key", "inventory_stocktakes_tenant_id_key":
		return domain.ErrConflict
	}
	return mapOpsDBError(err)
}

func (r *StocktakeRepository) CreateStocktake(
	ctx context.Context,
	filter scope.Filter,
	tenantID, userID string,
	stocktake *domain.Stocktake,
) error {
	if stocktake == nil || stocktake.WarehouseID == "" {
		return domain.ErrStocktakeInvalid
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin stocktake: %w", err)
	}
	defer tx.Rollback(ctx)

	if err := costperiod.EnsureOpen(ctx, tx, tenantID, stocktake.StocktakeDate); err != nil {
		return err
	}
	orgID, warehouseName, err := loadScopedWarehouse(ctx, tx, filter, tenantID, stocktake.WarehouseID)
	if err != nil {
		return err
	}
	stocktake.OrgID = orgID
	stocktake.WarehouseName = warehouseName

	// Serialize with in-flight inventory writers before snapshotting so no
	// write can commit between the snapshot and the counting header commit.
	if err := stockfreeze.LockWarehouseForStocktake(ctx, tx, tenantID, stocktake.WarehouseID); err != nil {
		return err
	}

	// Insert the counting header before snapshotting. If another stocktake is
	// being posted concurrently, the partial unique index makes this insert wait
	// for that transaction to commit, so the snapshot below sees fresh balances.
	_, err = tx.Exec(ctx, `
		INSERT INTO erp.inventory_stocktakes (
			id, tenant_id, org_id, code, warehouse_id, stocktake_date,
			status, remark, created_by
		) VALUES ($1,$2,$3,$4,$5,$6,'counting',$7,$8)`,
		stocktake.ID, tenantID, stocktake.OrgID, stocktake.Code,
		stocktake.WarehouseID, stocktake.StocktakeDate, stocktake.Remark, userID,
	)
	if err != nil {
		return fmt.Errorf("insert stocktake: %w", mapStocktakeDBError(err))
	}
	if err := tx.QueryRow(ctx, `SELECT created_at FROM erp.inventory_stocktakes WHERE tenant_id = $1 AND id = $2`,
		tenantID, stocktake.ID).Scan(&stocktake.CreatedAt); err != nil {
		return fmt.Errorf("load stocktake created_at: %w", err)
	}

	rows, err := tx.Query(ctx, `
		SELECT b.material_id::text, b.on_hand::text, b.avg_cost::text,
		       COALESCE(m.code, ''), COALESCE(m.name, '')
		FROM erp.inventory_balances b
		LEFT JOIN erp.materials m ON m.tenant_id = b.tenant_id AND m.id = b.material_id
		WHERE b.tenant_id = $1 AND b.warehouse_id = $2
		  AND (b.on_hand > 0 OR b.reserved > 0)
		ORDER BY b.material_id`, tenantID, stocktake.WarehouseID)
	if err != nil {
		return fmt.Errorf("load stocktake snapshot: %w", mapOpsDBError(err))
	}
	type snapshotRow struct {
		materialID, onHandRaw, avgCostRaw, code, name string
	}
	snapshot := make([]snapshotRow, 0)
	for rows.Next() {
		var row snapshotRow
		if err := rows.Scan(&row.materialID, &row.onHandRaw, &row.avgCostRaw, &row.code, &row.name); err != nil {
			rows.Close()
			return fmt.Errorf("scan stocktake snapshot: %w", err)
		}
		snapshot = append(snapshot, row)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterate stocktake snapshot: %w", err)
	}
	rows.Close()
	if len(snapshot) == 0 {
		return domain.ErrStocktakeInvalid
	}

	lines := make([]*domain.StocktakeLine, 0, len(snapshot))
	for i, row := range snapshot {
		onHand := decimal.RequireFromString(row.onHandRaw)
		avgCost := decimal.RequireFromString(row.avgCostRaw)
		line := &domain.StocktakeLine{
			ID:           uuid.NewString(),
			TenantID:     tenantID,
			StocktakeID:  stocktake.ID,
			LineNo:       i + 1,
			MaterialID:   row.materialID,
			MaterialCode: row.code,
			MaterialName: row.name,
			SystemQty:    onHand,
			CountedQty:   onHand,
			DiffQty:      decimal.Zero,
			UnitCost:     avgCost,
			DiffAmount:   decimal.Zero,
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO erp.inventory_stocktake_lines (
				id, tenant_id, stocktake_id, line_no, material_id,
				system_qty, counted_qty, diff_qty, unit_cost, diff_amount
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
			line.ID, tenantID, stocktake.ID, line.LineNo, line.MaterialID,
			line.SystemQty.String(), line.CountedQty.String(), line.DiffQty.String(),
			line.UnitCost.String(), line.DiffAmount.String(),
		); err != nil {
			return fmt.Errorf("insert stocktake line: %w", mapStocktakeDBError(err))
		}
		lines = append(lines, line)
	}
	stocktake.Lines = lines
	stocktake.LineCount = len(lines)

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit stocktake: %w", err)
	}
	return nil
}

func (r *StocktakeRepository) GetStocktake(
	ctx context.Context,
	filter scope.Filter,
	tenantID, id string,
) (*domain.Stocktake, error) {
	args := []any{tenantID, id}
	where := "s.tenant_id = $1 AND s.id = $2"
	where, args = appendOrgScope(where, args, "s", filter)
	item, err := scanStocktakeHeader(r.db.QueryRow(ctx, stocktakeSelectSQL+` WHERE `+where, args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get stocktake: %w", mapOpsDBError(err))
	}
	lines, err := r.loadStocktakeLines(ctx, r.db, tenantID, id, false)
	if err != nil {
		return nil, err
	}
	item.Lines = lines
	item.LineCount = len(lines)
	return item, nil
}

type stocktakeQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func (r *StocktakeRepository) loadStocktakeLines(
	ctx context.Context,
	q stocktakeQuerier,
	tenantID, stocktakeID string,
	forUpdate bool,
) ([]*domain.StocktakeLine, error) {
	lockClause := ""
	if forUpdate {
		lockClause = " FOR UPDATE OF l"
	}
	rows, err := q.Query(ctx, `
		SELECT l.id::text, l.tenant_id::text, l.stocktake_id::text, l.line_no,
		       l.material_id::text, COALESCE(m.code, ''), COALESCE(m.name, ''),
		       l.system_qty::text, l.counted_qty::text, l.diff_qty::text,
		       l.unit_cost::text, l.diff_amount::text
		FROM erp.inventory_stocktake_lines l
		LEFT JOIN erp.materials m ON m.tenant_id = l.tenant_id AND m.id = l.material_id
		WHERE l.tenant_id = $1 AND l.stocktake_id = $2
		ORDER BY l.material_id`+lockClause, tenantID, stocktakeID)
	if err != nil {
		return nil, fmt.Errorf("list stocktake lines: %w", mapOpsDBError(err))
	}
	defer rows.Close()

	lines := make([]*domain.StocktakeLine, 0)
	for rows.Next() {
		line := &domain.StocktakeLine{}
		var systemRaw, countedRaw, diffRaw, unitCostRaw, diffAmountRaw string
		if err := rows.Scan(
			&line.ID, &line.TenantID, &line.StocktakeID, &line.LineNo,
			&line.MaterialID, &line.MaterialCode, &line.MaterialName,
			&systemRaw, &countedRaw, &diffRaw, &unitCostRaw, &diffAmountRaw,
		); err != nil {
			return nil, fmt.Errorf("scan stocktake line: %w", err)
		}
		line.SystemQty = decimal.RequireFromString(systemRaw)
		line.CountedQty = decimal.RequireFromString(countedRaw)
		line.DiffQty = decimal.RequireFromString(diffRaw)
		line.UnitCost = decimal.RequireFromString(unitCostRaw)
		line.DiffAmount = decimal.RequireFromString(diffAmountRaw)
		lines = append(lines, line)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate stocktake lines: %w", err)
	}
	return lines, nil
}

func (r *StocktakeRepository) PostStocktake(
	ctx context.Context,
	filter scope.Filter,
	tenantID, userID, id string,
	counts []domain.StocktakeCountInput,
	voucherCode string,
) (*domain.Stocktake, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin post stocktake: %w", err)
	}
	defer tx.Rollback(ctx)

	args := []any{tenantID, id}
	where := "s.tenant_id = $1 AND s.id = $2"
	where, args = appendOrgScope(where, args, "s", filter)
	stocktake, err := scanStocktakeHeader(tx.QueryRow(ctx, stocktakeSelectSQL+` WHERE `+where+` FOR UPDATE OF s`, args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock stocktake: %w", mapOpsDBError(err))
	}
	if stocktake.Status != domain.StocktakeStatusCounting {
		return nil, domain.ErrInvalidStatus
	}
	if err := costperiod.EnsureOpen(ctx, tx, tenantID, stocktake.StocktakeDate); err != nil {
		return nil, err
	}

	lines, err := r.loadStocktakeLines(ctx, tx, tenantID, id, true)
	if err != nil {
		return nil, err
	}
	lineByMaterial := make(map[string]*domain.StocktakeLine, len(lines))
	for _, line := range lines {
		lineByMaterial[line.MaterialID] = line
	}
	countedByMaterial := make(map[string]decimal.Decimal, len(counts))
	for _, item := range counts {
		line, ok := lineByMaterial[item.MaterialID]
		if !ok {
			return nil, domain.ErrStocktakeInvalid
		}
		if _, exists := countedByMaterial[item.MaterialID]; exists {
			return nil, domain.ErrStocktakeInvalid
		}
		if item.CountedQty.IsNegative() || !item.CountedQty.Equal(item.CountedQty.Round(6)) {
			return nil, domain.ErrStocktakeInvalid
		}
		countedByMaterial[item.MaterialID] = item.CountedQty
		line.CountedQty = item.CountedQty
	}

	// lines are ordered by material_id, matching the balance lock order.
	balances := make(map[string]balanceState, len(lines))
	for _, line := range lines {
		state, found, err := lockBalanceRow(ctx, tx, tenantID, stocktake.WarehouseID, line.MaterialID)
		if err != nil {
			return nil, err
		}
		if !found || !state.OnHand.Equal(line.SystemQty) || !state.AvgCost.Equal(line.UnitCost) {
			return nil, domain.ErrStocktakeStale
		}
		balances[line.MaterialID] = state
	}

	// Batch/serial-tracked materials cannot be adjusted through stocktake
	// because aggregate-only adjustments would break batch-balance invariants.
	// Zero-difference lines are allowed.
	for _, line := range lines {
		counted := line.CountedQty
		if override, ok := countedByMaterial[line.MaterialID]; ok {
			counted = override
		}
		if counted.Equal(line.SystemQty) {
			continue
		}
		flags, flagErr := loadMaterialTrackingFlags(ctx, tx, tenantID, line.MaterialID)
		if flagErr != nil {
			return nil, flagErr
		}
		if flags.BatchManaged || flags.SerialManaged {
			return nil, lottrack.ErrTrackedMaterialUnsupported
		}
	}

	gainTotal := decimal.Zero
	lossTotal := decimal.Zero
	changedMaterials := make([]string, 0, len(lines))
	for _, line := range lines {
		counted := line.CountedQty
		if override, ok := countedByMaterial[line.MaterialID]; ok {
			counted = override
		}
		line.CountedQty = counted
		line.DiffQty = counted.Sub(line.SystemQty)
		oldValue := line.SystemQty.Mul(line.UnitCost).Round(4)
		newValue := counted.Mul(line.UnitCost).Round(4)
		line.DiffAmount = newValue.Sub(oldValue)

		switch {
		case line.DiffQty.IsPositive():
			tag, err := tx.Exec(ctx, `
				UPDATE erp.inventory_balances
				SET on_hand = on_hand + $4,
				    available = available + $4,
				    updated_at = now()
				WHERE tenant_id = $1 AND warehouse_id = $2 AND material_id = $3`,
				tenantID, stocktake.WarehouseID, line.MaterialID, line.DiffQty.String(),
			)
			if err != nil {
				return nil, fmt.Errorf("increase stocktake balance: %w", mapOpsDBError(err))
			}
			if tag.RowsAffected() != 1 {
				return nil, domain.ErrStocktakeStale
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO erp.inventory_transactions (
					id, tenant_id, org_id, warehouse_id, material_id, direction, biz_type,
					biz_id, biz_code, quantity, unit_cost, amount, occurred_at, created_by
				) VALUES ($1,$2,$3,$4,$5,'in','stocktake_gain',$6,$7,$8,$9,$10,
				          ($11::date + time '12:00'),$12)`,
				uuid.NewString(), tenantID, stocktake.OrgID, stocktake.WarehouseID, line.MaterialID,
				stocktake.ID, stocktake.Code, line.DiffQty.String(), line.UnitCost.String(),
				line.DiffAmount.String(), stocktake.StocktakeDate, userID,
			); err != nil {
				return nil, fmt.Errorf("insert stocktake gain transaction: %w", mapOpsDBError(err))
			}
			gainTotal = gainTotal.Add(line.DiffAmount)
			changedMaterials = append(changedMaterials, line.MaterialID)
		case line.DiffQty.IsNegative():
			lossQty := line.DiffQty.Abs()
			state := balances[line.MaterialID]
			if state.Available.LessThan(lossQty) || state.OnHand.LessThan(lossQty) {
				return nil, domain.ErrInsufficientStock
			}
			tag, err := tx.Exec(ctx, `
				UPDATE erp.inventory_balances
				SET on_hand = on_hand - $4,
				    available = available - $4,
				    updated_at = now()
				WHERE tenant_id = $1 AND warehouse_id = $2 AND material_id = $3
				  AND on_hand >= $4 AND available >= $4`,
				tenantID, stocktake.WarehouseID, line.MaterialID, lossQty.String(),
			)
			if err != nil {
				return nil, fmt.Errorf("decrease stocktake balance: %w", mapOpsDBError(err))
			}
			if tag.RowsAffected() != 1 {
				return nil, domain.ErrInsufficientStock
			}
			lossAmount := line.DiffAmount.Abs()
			if _, err := tx.Exec(ctx, `
				INSERT INTO erp.inventory_transactions (
					id, tenant_id, org_id, warehouse_id, material_id, direction, biz_type,
					biz_id, biz_code, quantity, unit_cost, amount, occurred_at, created_by
				) VALUES ($1,$2,$3,$4,$5,'out','stocktake_loss',$6,$7,$8,$9,$10,
				          ($11::date + time '12:00'),$12)`,
				uuid.NewString(), tenantID, stocktake.OrgID, stocktake.WarehouseID, line.MaterialID,
				stocktake.ID, stocktake.Code, lossQty.String(), line.UnitCost.String(),
				lossAmount.String(), stocktake.StocktakeDate, userID,
			); err != nil {
				return nil, fmt.Errorf("insert stocktake loss transaction: %w", mapOpsDBError(err))
			}
			lossTotal = lossTotal.Add(lossAmount)
			changedMaterials = append(changedMaterials, line.MaterialID)
		}

		if _, err := tx.Exec(ctx, `
			UPDATE erp.inventory_stocktake_lines
			SET counted_qty = $3, diff_qty = $4, diff_amount = $5
			WHERE tenant_id = $1 AND id = $2`,
			tenantID, line.ID, line.CountedQty.String(), line.DiffQty.String(), line.DiffAmount.String(),
		); err != nil {
			return nil, fmt.Errorf("update stocktake line: %w", mapOpsDBError(err))
		}
	}
	gainTotal = gainTotal.Round(4)
	lossTotal = lossTotal.Round(4)

	if err := tx.QueryRow(ctx, `
		UPDATE erp.inventory_stocktakes
		SET gain_amount = $2, loss_amount = $3,
		    status = 'posted', posted_at = now(), posted_by = $4, voucher_code = ''
		WHERE tenant_id = $1 AND id = $5
		RETURNING posted_at`,
		tenantID, gainTotal.String(), lossTotal.String(), userID, stocktake.ID,
	).Scan(&stocktake.PostedAt); err != nil {
		return nil, fmt.Errorf("mark stocktake posted: %w", mapStocktakeDBError(err))
	}
	stocktake.GainAmount = gainTotal
	stocktake.LossAmount = lossTotal
	stocktake.Status = domain.StocktakeStatusPosted
	stocktake.PostedBy = userID
	stocktake.VoucherCode = ""
	stocktake.Lines = lines
	stocktake.LineCount = len(lines)

	totalAdjustment := gainTotal.Add(lossTotal)
	if totalAdjustment.IsZero() {
		if err := glpost.CheckPeriodOpen(ctx, tx, tenantID, stocktake.StocktakeDate); err != nil {
			return nil, fmt.Errorf("check stocktake accounting period: %w", err)
		}
	} else {
		if err := glpost.PostStocktake(ctx, tx, glpost.StocktakePosting{
			TenantID:    tenantID,
			OrgID:       stocktake.OrgID,
			VoucherCode: voucherCode,
			SourceID:    stocktake.ID,
			SourceCode:  stocktake.Code,
			CreatedBy:   userID,
			VoucherDate: stocktake.StocktakeDate,
			GainAmount:  gainTotal,
			LossAmount:  lossTotal,
		}); err != nil {
			return nil, fmt.Errorf("post stocktake voucher: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE erp.inventory_stocktakes SET voucher_code = $2
			WHERE tenant_id = $1 AND id = $3`,
			tenantID, voucherCode, stocktake.ID,
		); err != nil {
			return nil, fmt.Errorf("update stocktake voucher code: %w", mapStocktakeDBError(err))
		}
		stocktake.VoucherCode = voucherCode
	}

	if len(changedMaterials) > 0 {
		if err := stockalert.Evaluate(ctx, tx, tenantID, stocktake.WarehouseID, changedMaterials); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit stocktake post: %w", err)
	}
	return stocktake, nil
}

func (r *StocktakeRepository) CancelStocktake(
	ctx context.Context,
	filter scope.Filter,
	tenantID, userID, id string,
) (*domain.Stocktake, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin cancel stocktake: %w", err)
	}
	defer tx.Rollback(ctx)

	args := []any{tenantID, id}
	where := "s.tenant_id = $1 AND s.id = $2"
	where, args = appendOrgScope(where, args, "s", filter)
	var status string
	err = tx.QueryRow(ctx, `SELECT s.status FROM erp.inventory_stocktakes s WHERE `+where+` FOR UPDATE OF s`, args...).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock stocktake for cancel: %w", mapOpsDBError(err))
	}
	if status != domain.StocktakeStatusCounting {
		return nil, domain.ErrInvalidStatus
	}
	if _, err := tx.Exec(ctx, `
		UPDATE erp.inventory_stocktakes
		SET status = 'cancelled', cancelled_at = now(), cancelled_by = $3
		WHERE tenant_id = $1 AND id = $2`,
		tenantID, id, userID,
	); err != nil {
		return nil, fmt.Errorf("cancel stocktake: %w", mapStocktakeDBError(err))
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit stocktake cancel: %w", err)
	}
	reloadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return r.GetStocktake(reloadCtx, filter, tenantID, id)
}

func (r *StocktakeRepository) ListStocktakes(
	ctx context.Context,
	filter scope.Filter,
	tenantID, warehouseID, status, keyword string,
	dateFrom, dateTo time.Time,
	offset, limit int,
) ([]*domain.Stocktake, int, error) {
	args := []any{tenantID}
	where := "s.tenant_id = $1"
	if warehouseID != "" {
		args = append(args, warehouseID)
		where += fmt.Sprintf(" AND s.warehouse_id = $%d", len(args))
	}
	if status != "" {
		args = append(args, status)
		where += fmt.Sprintf(" AND s.status = $%d", len(args))
	}
	if keyword != "" {
		args = append(args, "%"+keyword+"%")
		idx := len(args)
		where += fmt.Sprintf(` AND (s.code ILIKE $%d OR s.remark ILIKE $%d
			OR EXISTS (SELECT 1 FROM erp.warehouses kw WHERE kw.tenant_id = s.tenant_id
			           AND kw.id = s.warehouse_id AND kw.name ILIKE $%d))`, idx, idx, idx)
	}
	if !dateFrom.IsZero() {
		args = append(args, dateFrom)
		where += fmt.Sprintf(" AND s.stocktake_date >= $%d::date", len(args))
	}
	if !dateTo.IsZero() {
		args = append(args, dateTo)
		where += fmt.Sprintf(" AND s.stocktake_date <= $%d::date", len(args))
	}
	where, args = appendOrgScope(where, args, "s", filter)

	var total int
	if err := r.db.QueryRow(ctx, `SELECT count(*) FROM erp.inventory_stocktakes s WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count stocktakes: %w", err)
	}

	query := stocktakeSelectSQL + ` WHERE ` + where +
		fmt.Sprintf(` ORDER BY s.stocktake_date DESC, s.created_at DESC, s.code DESC LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2)
	dataArgs := append(append([]any{}, args...), limit, offset)
	rows, err := r.db.Query(ctx, query, dataArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list stocktakes: %w", mapOpsDBError(err))
	}
	defer rows.Close()

	items := make([]*domain.Stocktake, 0)
	for rows.Next() {
		item, err := scanStocktakeHeader(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("scan stocktake: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate stocktakes: %w", err)
	}
	for _, item := range items {
		var count int
		if err := r.db.QueryRow(ctx, `
			SELECT count(*) FROM erp.inventory_stocktake_lines
			WHERE tenant_id = $1 AND stocktake_id = $2`, tenantID, item.ID).Scan(&count); err != nil {
			return nil, 0, fmt.Errorf("count stocktake lines: %w", err)
		}
		item.LineCount = count
	}
	return items, total, nil
}
