package postgres

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/costperiod"
	"github.com/mlf-erp/mlf-erp/internal/platform/lottrack"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/mlf-erp/mlf-erp/internal/platform/stockalert"
	"github.com/mlf-erp/mlf-erp/internal/platform/stockfreeze"
	"github.com/shopspring/decimal"
)

type TransferRepository struct {
	db *pgxpool.Pool
}

func NewTransferRepository(db *pgxpool.Pool) *TransferRepository {
	return &TransferRepository{db: db}
}

func (r *TransferRepository) CreateTransfer(
	ctx context.Context,
	filter scope.Filter,
	tenantID, userID string,
	transfer *domain.Transfer,
) error {
	if transfer == nil || len(transfer.Lines) == 0 {
		return domain.ErrTransferInvalid
	}

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transfer: %w", err)
	}
	defer tx.Rollback(ctx)

	if err := costperiod.EnsureOpen(ctx, tx, tenantID, transfer.TransferDate); err != nil {
		return err
	}

	fromOrg, fromName, err := loadScopedWarehouse(ctx, tx, filter, tenantID, transfer.FromWarehouseID)
	if err != nil {
		return err
	}
	toOrg, toName, err := loadScopedWarehouse(ctx, tx, filter, tenantID, transfer.ToWarehouseID)
	if err != nil {
		return err
	}
	if fromOrg != toOrg {
		return domain.ErrCrossOrgTransfer
	}
	transfer.OrgID = fromOrg
	transfer.FromWarehouseName = fromName
	transfer.ToWarehouseName = toName

	if err := stockfreeze.EnsureUnfrozen(ctx, tx, tenantID, transfer.FromWarehouseID); err != nil {
		return err
	}
	if err := stockfreeze.EnsureUnfrozen(ctx, tx, tenantID, transfer.ToWarehouseID); err != nil {
		return err
	}

	lines := make([]*domain.TransferLine, len(transfer.Lines))
	for i, line := range transfer.Lines {
		if line == nil {
			return domain.ErrTransferInvalid
		}
		lines[i] = line
	}
	sort.SliceStable(lines, func(i, j int) bool {
		return lines[i].MaterialID < lines[j].MaterialID
	})

	keySet := make(map[balanceKey]struct{}, len(lines)*2)
	for _, line := range lines {
		materialOrg, code, name, err := loadActiveMaterial(ctx, tx, tenantID, line.MaterialID)
		if err != nil {
			return err
		}
		if materialOrg != fromOrg {
			return domain.ErrNotFound
		}
		flags, err := loadMaterialTrackingFlags(ctx, tx, tenantID, line.MaterialID)
		if err != nil {
			return err
		}
		if flags.BatchManaged || flags.SerialManaged {
			return lottrack.ErrTrackedMaterialUnsupported
		}
		line.MaterialCode = code
		line.MaterialName = name
		keySet[balanceKey{WarehouseID: transfer.FromWarehouseID, MaterialID: line.MaterialID}] = struct{}{}
		keySet[balanceKey{WarehouseID: transfer.ToWarehouseID, MaterialID: line.MaterialID}] = struct{}{}
	}

	keys := make([]balanceKey, 0, len(keySet))
	for key := range keySet {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].WarehouseID != keys[j].WarehouseID {
			return keys[i].WarehouseID < keys[j].WarehouseID
		}
		return keys[i].MaterialID < keys[j].MaterialID
	})

	states := make(map[balanceKey]balanceState, len(keys))
	for _, key := range keys {
		state, found, err := lockBalanceRow(ctx, tx, tenantID, key.WarehouseID, key.MaterialID)
		if err != nil {
			return err
		}
		if !found {
			if key.WarehouseID == transfer.ToWarehouseID {
				if _, err := tx.Exec(ctx, `
					INSERT INTO erp.inventory_balances (
						tenant_id, org_id, warehouse_id, material_id,
						on_hand, reserved, available, avg_cost, updated_at
					) VALUES ($1,$2,$3,$4,0,0,0,0,now())
					ON CONFLICT (tenant_id, warehouse_id, material_id) DO NOTHING`,
					tenantID, toOrg, transfer.ToWarehouseID, key.MaterialID); err != nil {
					return fmt.Errorf("create destination balance: %w", mapOpsDBError(err))
				}
				state, found, err = lockBalanceRow(ctx, tx, tenantID, key.WarehouseID, key.MaterialID)
				if err != nil {
					return err
				}
				if !found {
					return fmt.Errorf("lock destination balance: missing after insert")
				}
			} else {
				return domain.ErrInsufficientStock
			}
		}
		states[key] = state
	}

	type transferMove struct {
		line       *domain.TransferLine
		fromKey    balanceKey
		toKey      balanceKey
		destAvg    decimal.Decimal
		destExists bool
	}
	moves := make([]transferMove, 0, len(lines))
	for _, line := range lines {
		fromKey := balanceKey{WarehouseID: transfer.FromWarehouseID, MaterialID: line.MaterialID}
		toKey := balanceKey{WarehouseID: transfer.ToWarehouseID, MaterialID: line.MaterialID}
		src := states[fromKey]
		if !src.Exists || src.OnHand.LessThan(line.Quantity) || src.Available.LessThan(line.Quantity) {
			return domain.ErrInsufficientStock
		}
		unitCost := src.AvgCost
		amount := line.Quantity.Mul(unitCost).Round(4)
		line.UnitCost = unitCost
		line.Amount = amount

		src.OnHand = src.OnHand.Sub(line.Quantity)
		src.Available = src.Available.Sub(line.Quantity)
		states[fromKey] = src

		dst := states[toKey]
		newOnHand := dst.OnHand.Add(line.Quantity)
		newAvg := dst.OnHand.Mul(dst.AvgCost).Add(line.Quantity.Mul(unitCost)).Div(newOnHand).Round(6)
		dst.OnHand = newOnHand
		dst.Available = dst.Available.Add(line.Quantity)
		dst.AvgCost = newAvg
		states[toKey] = dst
		moves = append(moves, transferMove{line: line, fromKey: fromKey, toKey: toKey, destAvg: newAvg, destExists: true})
	}

	if err := tx.QueryRow(ctx, `
		INSERT INTO erp.inventory_transfers (
			id, tenant_id, org_id, code, transfer_date,
			from_warehouse_id, to_warehouse_id, status, reason, remark, created_by
		) VALUES ($1,$2,$3,$4,$5,$6,$7,'posted',$8,$9,$10)
		RETURNING created_at`,
		transfer.ID, tenantID, transfer.OrgID, transfer.Code, transfer.TransferDate,
		transfer.FromWarehouseID, transfer.ToWarehouseID, transfer.Reason, transfer.Remark, userID,
	).Scan(&transfer.CreatedAt); err != nil {
		return fmt.Errorf("insert transfer: %w", mapTransferDBError(err))
	}

	for _, move := range moves {
		line := move.line
		line.ID = uuid.NewString()
		line.TenantID = tenantID
		line.TransferID = transfer.ID
		if err := tx.QueryRow(ctx, `
			INSERT INTO erp.inventory_transfer_lines (
				id, tenant_id, transfer_id, line_no, material_id,
				quantity, unit_cost, amount, remark
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
			RETURNING created_at`,
			line.ID, tenantID, transfer.ID, line.LineNo, line.MaterialID,
			line.Quantity.String(), line.UnitCost.String(), line.Amount.String(), line.Remark,
		).Scan(&line.CreatedAt); err != nil {
			return fmt.Errorf("insert transfer line: %w", mapTransferDBError(err))
		}
	}

	for _, move := range moves {
		line := move.line
		tag, err := tx.Exec(ctx, `
			UPDATE erp.inventory_balances
			SET on_hand = on_hand - $4,
			    available = available - $4,
			    updated_at = now()
			WHERE tenant_id = $1 AND warehouse_id = $2 AND material_id = $3
			  AND on_hand >= $4 AND available >= $4`,
			tenantID, transfer.FromWarehouseID, line.MaterialID, line.Quantity.String(),
		)
		if err != nil {
			return fmt.Errorf("deduct transfer source balance: %w", mapOpsDBError(err))
		}
		if tag.RowsAffected() != 1 {
			return domain.ErrInsufficientStock
		}

		dst := states[move.toKey]
		_, err = tx.Exec(ctx, `
			UPDATE erp.inventory_balances
			SET on_hand = $4,
			    available = $5,
			    avg_cost = $6,
			    updated_at = now()
			WHERE tenant_id = $1 AND warehouse_id = $2 AND material_id = $3`,
			tenantID, transfer.ToWarehouseID, line.MaterialID,
			dst.OnHand.String(), dst.Available.String(), move.destAvg.String(),
		)
		if err != nil {
			return fmt.Errorf("update transfer destination balance: %w", mapOpsDBError(err))
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO erp.inventory_transactions (
				id, tenant_id, org_id, warehouse_id, material_id, direction, biz_type,
				biz_id, biz_code, quantity, unit_cost, amount, occurred_at, created_by
			) VALUES
				($1,$2,$3,$4,$5,'out','inventory_transfer',$6,$7,$8,$9,$10,($11::date + time '12:00'),$12),
				($13,$2,$3,$14,$5,'in','inventory_transfer',$6,$7,$8,$9,$10,($11::date + time '12:00'),$12)`,
			uuid.NewString(), tenantID, transfer.OrgID, transfer.FromWarehouseID, line.MaterialID,
			transfer.ID, transfer.Code, line.Quantity.String(), line.UnitCost.String(), line.Amount.String(),
			transfer.TransferDate, userID,
			uuid.NewString(), transfer.ToWarehouseID,
		); err != nil {
			return fmt.Errorf("insert transfer transactions: %w", mapOpsDBError(err))
		}
	}

	materialIDs := make([]string, 0, len(lines))
	for _, line := range lines {
		materialIDs = append(materialIDs, line.MaterialID)
	}
	materialIDs = uniqueMaterials(materialIDs)
	if err := stockalert.Evaluate(ctx, tx, tenantID, transfer.FromWarehouseID, materialIDs); err != nil {
		return err
	}
	if err := stockalert.Evaluate(ctx, tx, tenantID, transfer.ToWarehouseID, materialIDs); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transfer: %w", err)
	}
	return nil
}

func mapTransferDBError(err error) error {
	switch pgConstraintName(err) {
	case "inventory_transfers_code_key", "inventory_transfers_tenant_id_key",
		"inventory_transfer_lines_line_key", "inventory_transfer_lines_material_key":
		return domain.ErrConflict
	}
	return mapOpsDBError(err)
}

func (r *TransferRepository) GetTransfer(
	ctx context.Context,
	filter scope.Filter,
	tenantID, id string,
) (*domain.Transfer, error) {
	args := []any{tenantID, id}
	where := "t.tenant_id = $1 AND t.id = $2"
	where, args = appendOrgScope(where, args, "t", filter)

	var item domain.Transfer
	err := r.db.QueryRow(ctx, `
		SELECT t.id::text, t.tenant_id::text, t.org_id::text, t.code, t.transfer_date,
		       t.from_warehouse_id::text, COALESCE(fw.name, ''),
		       t.to_warehouse_id::text, COALESCE(tw.name, ''),
		       t.status, t.reason, t.remark, t.created_by::text, t.created_at
		FROM erp.inventory_transfers t
		LEFT JOIN erp.warehouses fw ON fw.tenant_id = t.tenant_id AND fw.id = t.from_warehouse_id
		LEFT JOIN erp.warehouses tw ON tw.tenant_id = t.tenant_id AND tw.id = t.to_warehouse_id
		WHERE `+where, args...).Scan(
		&item.ID, &item.TenantID, &item.OrgID, &item.Code, &item.TransferDate,
		&item.FromWarehouseID, &item.FromWarehouseName,
		&item.ToWarehouseID, &item.ToWarehouseName,
		&item.Status, &item.Reason, &item.Remark, &item.CreatedBy, &item.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get transfer: %w", mapOpsDBError(err))
	}
	lines, err := r.loadTransferLines(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	item.Lines = lines
	item.LineCount = len(lines)
	return &item, nil
}

func (r *TransferRepository) loadTransferLines(ctx context.Context, tenantID, transferID string) ([]*domain.TransferLine, error) {
	rows, err := r.db.Query(ctx, `
		SELECT l.id::text, l.tenant_id::text, l.transfer_id::text, l.line_no,
		       l.material_id::text, COALESCE(m.code, ''), COALESCE(m.name, ''),
		       l.quantity::text, l.unit_cost::text, l.amount::text, l.remark, l.created_at
		FROM erp.inventory_transfer_lines l
		LEFT JOIN erp.materials m ON m.tenant_id = l.tenant_id AND m.id = l.material_id
		WHERE l.tenant_id = $1 AND l.transfer_id = $2
		ORDER BY l.line_no`, tenantID, transferID)
	if err != nil {
		return nil, fmt.Errorf("list transfer lines: %w", mapOpsDBError(err))
	}
	defer rows.Close()

	lines := make([]*domain.TransferLine, 0)
	for rows.Next() {
		item := &domain.TransferLine{}
		var quantity, unitCost, amount string
		if err := rows.Scan(
			&item.ID, &item.TenantID, &item.TransferID, &item.LineNo,
			&item.MaterialID, &item.MaterialCode, &item.MaterialName,
			&quantity, &unitCost, &amount, &item.Remark, &item.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan transfer line: %w", err)
		}
		item.Quantity = decimal.RequireFromString(quantity)
		item.UnitCost = decimal.RequireFromString(unitCost)
		item.Amount = decimal.RequireFromString(amount)
		lines = append(lines, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate transfer lines: %w", err)
	}
	return lines, nil
}

func (r *TransferRepository) ListTransfers(
	ctx context.Context,
	filter scope.Filter,
	tenantID, warehouseID, materialID, keyword string,
	dateFrom, dateTo time.Time,
	offset, limit int,
) ([]*domain.Transfer, int, error) {
	args := []any{tenantID}
	where := "t.tenant_id = $1"
	if warehouseID != "" {
		args = append(args, warehouseID)
		idx := len(args)
		where += fmt.Sprintf(" AND (t.from_warehouse_id = $%d OR t.to_warehouse_id = $%d)", idx, idx)
	}
	if materialID != "" {
		args = append(args, materialID)
		idx := len(args)
		where += fmt.Sprintf(` AND EXISTS (
			SELECT 1 FROM erp.inventory_transfer_lines l
			WHERE l.tenant_id = t.tenant_id AND l.transfer_id = t.id AND l.material_id = $%d)`, idx)
	}
	if keyword != "" {
		args = append(args, "%"+keyword+"%")
		idx := len(args)
		where += fmt.Sprintf(` AND (t.code ILIKE $%d OR t.reason ILIKE $%d OR t.remark ILIKE $%d
			OR EXISTS (SELECT 1 FROM erp.warehouses kw WHERE kw.tenant_id = t.tenant_id
			           AND kw.id IN (t.from_warehouse_id, t.to_warehouse_id) AND kw.name ILIKE $%d))`, idx, idx, idx, idx)
	}
	if !dateFrom.IsZero() {
		args = append(args, dateFrom)
		where += fmt.Sprintf(" AND t.transfer_date >= $%d::date", len(args))
	}
	if !dateTo.IsZero() {
		args = append(args, dateTo)
		where += fmt.Sprintf(" AND t.transfer_date <= $%d::date", len(args))
	}
	where, args = appendOrgScope(where, args, "t", filter)

	var total int
	if err := r.db.QueryRow(ctx, `SELECT count(*) FROM erp.inventory_transfers t WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count transfers: %w", err)
	}

	query := `
		SELECT t.id::text, t.tenant_id::text, t.org_id::text, t.code, t.transfer_date,
		       t.from_warehouse_id::text, COALESCE(fw.name, ''),
		       t.to_warehouse_id::text, COALESCE(tw.name, ''),
		       t.status, t.reason, t.remark, t.created_by::text, t.created_at,
		       (SELECT count(*) FROM erp.inventory_transfer_lines l
		        WHERE l.tenant_id = t.tenant_id AND l.transfer_id = t.id)
		FROM erp.inventory_transfers t
		LEFT JOIN erp.warehouses fw ON fw.tenant_id = t.tenant_id AND fw.id = t.from_warehouse_id
		LEFT JOIN erp.warehouses tw ON tw.tenant_id = t.tenant_id AND tw.id = t.to_warehouse_id
		WHERE ` + where +
		fmt.Sprintf(` ORDER BY t.transfer_date DESC, t.created_at DESC, t.code DESC LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2)
	dataArgs := append(append([]any{}, args...), limit, offset)

	rows, err := r.db.Query(ctx, query, dataArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list transfers: %w", mapOpsDBError(err))
	}
	defer rows.Close()

	items := make([]*domain.Transfer, 0)
	for rows.Next() {
		item := &domain.Transfer{}
		if err := rows.Scan(
			&item.ID, &item.TenantID, &item.OrgID, &item.Code, &item.TransferDate,
			&item.FromWarehouseID, &item.FromWarehouseName,
			&item.ToWarehouseID, &item.ToWarehouseName,
			&item.Status, &item.Reason, &item.Remark, &item.CreatedBy, &item.CreatedAt,
			&item.LineCount,
		); err != nil {
			return nil, 0, fmt.Errorf("scan transfer: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate transfers: %w", err)
	}
	return items, total, nil
}
