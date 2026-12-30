package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/mlf-erp/mlf-erp/internal/platform/stockalert"
	"github.com/mlf-erp/mlf-erp/internal/platform/stockfreeze"
	"github.com/shopspring/decimal"
)

type ReservationRepository struct {
	db *pgxpool.Pool
}

func NewReservationRepository(db *pgxpool.Pool) *ReservationRepository {
	return &ReservationRepository{db: db}
}

const reservationSelectSQL = `
	SELECT r.id::text, r.tenant_id::text, r.org_id::text, r.code,
	       r.order_id::text, r.order_code, r.warehouse_id::text,
	       COALESCE(w.name, ''), r.status, r.created_by::text, r.created_at,
	       r.released_at, COALESCE(r.released_by::text, '')
	FROM erp.inventory_reservations r
	LEFT JOIN erp.warehouses w ON w.tenant_id = r.tenant_id AND w.id = r.warehouse_id`

func scanReservationHeader(row pgx.Row) (*domain.Reservation, error) {
	item := &domain.Reservation{}
	if err := row.Scan(
		&item.ID, &item.TenantID, &item.OrgID, &item.Code,
		&item.OrderID, &item.OrderCode, &item.WarehouseID,
		&item.WarehouseName, &item.Status, &item.CreatedBy, &item.CreatedAt,
		&item.ReleasedAt, &item.ReleasedBy,
	); err != nil {
		return nil, err
	}
	return item, nil
}

func mapReservationDBError(err error) error {
	switch pgConstraintName(err) {
	case "inventory_reservations_active_idx":
		return domain.ErrReservationExists
	case "inventory_reservations_code_key", "inventory_reservations_tenant_id_key":
		return domain.ErrConflict
	}
	return mapOpsDBError(err)
}

func (r *ReservationRepository) CreateReservation(
	ctx context.Context,
	filter scope.Filter,
	tenantID, userID string,
	reservation *domain.Reservation,
) error {
	if reservation == nil || reservation.OrderID == "" {
		return domain.ErrReservationInvalid
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin reservation: %w", err)
	}
	defer tx.Rollback(ctx)

	args := []any{tenantID, reservation.OrderID}
	where := "o.tenant_id = $1 AND o.id = $2"
	where, args = appendOrgScope(where, args, "o", filter)

	var orderCode, orgID, warehouseID, warehouseName, status string
	err = tx.QueryRow(ctx, `
		SELECT o.code, o.org_id::text, o.warehouse_id::text, COALESCE(w.name, ''), o.status
		FROM erp.sales_orders o
		LEFT JOIN erp.warehouses w ON w.tenant_id = o.tenant_id AND w.id = o.warehouse_id
		WHERE `+where+` FOR UPDATE OF o`, args...,
	).Scan(&orderCode, &orgID, &warehouseID, &warehouseName, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lock reservation order: %w", mapOpsDBError(err))
	}
	if status != "approved" && status != "partially_shipped" {
		return domain.ErrReservationInvalid
	}

	var activeExists bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM erp.inventory_reservations
			WHERE tenant_id = $1 AND order_id = $2 AND status = 'active'
		)`, tenantID, reservation.OrderID).Scan(&activeExists); err != nil {
		return fmt.Errorf("check active reservation: %w", err)
	}
	if activeExists {
		return domain.ErrReservationExists
	}

	rows, err := tx.Query(ctx, `
		SELECT l.id::text, l.material_id::text, COALESCE(m.code, ''), COALESCE(m.name, ''),
		       (l.quantity - l.shipped_qty)::text
		FROM erp.sales_order_lines l
		LEFT JOIN erp.materials m ON m.tenant_id = l.tenant_id AND m.id = l.material_id
		WHERE l.tenant_id = $1 AND l.order_id = $2
		ORDER BY l.material_id, l.line_no
		FOR UPDATE OF l`, tenantID, reservation.OrderID)
	if err != nil {
		return fmt.Errorf("load reservation order lines: %w", mapOpsDBError(err))
	}
	type orderLineRow struct {
		id, materialID, materialCode, materialName string
		remaining                                  decimal.Decimal
	}
	orderLines := make([]orderLineRow, 0)
	for rows.Next() {
		var row orderLineRow
		var remainingRaw string
		if err := rows.Scan(&row.id, &row.materialID, &row.materialCode, &row.materialName, &remainingRaw); err != nil {
			rows.Close()
			return fmt.Errorf("scan reservation order line: %w", err)
		}
		row.remaining = decimal.RequireFromString(remainingRaw)
		if row.remaining.IsPositive() {
			orderLines = append(orderLines, row)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterate reservation order lines: %w", err)
	}
	rows.Close()
	if len(orderLines) == 0 {
		return domain.ErrReservationInvalid
	}

	if err := stockfreeze.EnsureUnfrozen(ctx, tx, tenantID, warehouseID); err != nil {
		return err
	}

	demand := make(map[string]decimal.Decimal, len(orderLines))
	materialIDs := make([]string, 0, len(orderLines))
	for _, row := range orderLines {
		if _, exists := demand[row.materialID]; !exists {
			materialIDs = append(materialIDs, row.materialID)
		}
		demand[row.materialID] = demand[row.materialID].Add(row.remaining)
	}
	materialIDs = uniqueMaterials(materialIDs)

	for _, materialID := range materialIDs {
		state, found, err := lockBalanceRow(ctx, tx, tenantID, warehouseID, materialID)
		if err != nil {
			return err
		}
		qty := demand[materialID]
		if !found || state.Available.LessThan(qty) {
			return domain.ErrInsufficientStock
		}
	}

	reservation.OrgID = orgID
	reservation.OrderCode = orderCode
	reservation.WarehouseID = warehouseID
	reservation.WarehouseName = warehouseName
	reservation.Status = domain.ReservationStatusActive

	if err := tx.QueryRow(ctx, `
		INSERT INTO erp.inventory_reservations (
			id, tenant_id, org_id, code, order_id, order_code,
			warehouse_id, status, created_by
		) VALUES ($1,$2,$3,$4,$5,$6,$7,'active',$8)
		RETURNING created_at`,
		reservation.ID, tenantID, orgID, reservation.Code, reservation.OrderID, orderCode,
		warehouseID, userID,
	).Scan(&reservation.CreatedAt); err != nil {
		return fmt.Errorf("insert reservation: %w", mapReservationDBError(err))
	}

	lines := make([]*domain.ReservationLine, 0, len(orderLines))
	for _, row := range orderLines {
		line := &domain.ReservationLine{
			ID:            uuid.NewString(),
			TenantID:      tenantID,
			ReservationID: reservation.ID,
			OrderLineID:   row.id,
			MaterialID:    row.materialID,
			MaterialCode:  row.materialCode,
			MaterialName:  row.materialName,
			Quantity:      row.remaining,
			RemainingQty:  row.remaining,
			ConsumedQty:   decimal.Zero,
			ReleasedQty:   decimal.Zero,
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO erp.inventory_reservation_lines (
				id, tenant_id, reservation_id, order_line_id, material_id,
				quantity, remaining_qty, consumed_qty, released_qty
			) VALUES ($1,$2,$3,$4,$5,$6,$7,0,0)`,
			line.ID, tenantID, reservation.ID, line.OrderLineID, line.MaterialID,
			line.Quantity.String(), line.RemainingQty.String(),
		); err != nil {
			return fmt.Errorf("insert reservation line: %w", mapReservationDBError(err))
		}
		lines = append(lines, line)
	}
	reservation.Lines = lines
	reservation.LineCount = len(lines)

	for _, materialID := range materialIDs {
		qty := demand[materialID]
		tag, err := tx.Exec(ctx, `
			UPDATE erp.inventory_balances
			SET reserved = reserved + $4,
			    available = available - $4,
			    updated_at = now()
			WHERE tenant_id = $1 AND warehouse_id = $2 AND material_id = $3
			  AND available >= $4 AND reserved + $4 <= on_hand`,
			tenantID, warehouseID, materialID, qty.String(),
		)
		if err != nil {
			return fmt.Errorf("reserve inventory balance: %w", mapOpsDBError(err))
		}
		if tag.RowsAffected() != 1 {
			return domain.ErrInsufficientStock
		}
	}

	if err := stockalert.Evaluate(ctx, tx, tenantID, warehouseID, materialIDs); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit reservation: %w", err)
	}
	return nil
}

func (r *ReservationRepository) GetReservation(
	ctx context.Context,
	filter scope.Filter,
	tenantID, id string,
) (*domain.Reservation, error) {
	args := []any{tenantID, id}
	where := "r.tenant_id = $1 AND r.id = $2"
	where, args = appendOrgScope(where, args, "r", filter)
	item, err := scanReservationHeader(r.db.QueryRow(ctx, reservationSelectSQL+` WHERE `+where, args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get reservation: %w", mapOpsDBError(err))
	}
	lines, err := r.loadReservationLines(ctx, r.db, tenantID, id)
	if err != nil {
		return nil, err
	}
	item.Lines = lines
	item.LineCount = len(lines)
	return item, nil
}

type reservationQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func (r *ReservationRepository) loadReservationLines(
	ctx context.Context,
	q reservationQuerier,
	tenantID, reservationID string,
) ([]*domain.ReservationLine, error) {
	rows, err := q.Query(ctx, `
		SELECT l.id::text, l.tenant_id::text, l.reservation_id::text, l.order_line_id::text,
		       l.material_id::text, COALESCE(m.code, ''), COALESCE(m.name, ''),
		       l.quantity::text, l.remaining_qty::text, l.consumed_qty::text, l.released_qty::text
		FROM erp.inventory_reservation_lines l
		LEFT JOIN erp.materials m ON m.tenant_id = l.tenant_id AND m.id = l.material_id
		WHERE l.tenant_id = $1 AND l.reservation_id = $2
		ORDER BY l.material_id, l.order_line_id`, tenantID, reservationID)
	if err != nil {
		return nil, fmt.Errorf("list reservation lines: %w", mapOpsDBError(err))
	}
	defer rows.Close()

	lines := make([]*domain.ReservationLine, 0)
	for rows.Next() {
		line := &domain.ReservationLine{}
		var quantity, remaining, consumed, released string
		if err := rows.Scan(
			&line.ID, &line.TenantID, &line.ReservationID, &line.OrderLineID,
			&line.MaterialID, &line.MaterialCode, &line.MaterialName,
			&quantity, &remaining, &consumed, &released,
		); err != nil {
			return nil, fmt.Errorf("scan reservation line: %w", err)
		}
		line.Quantity = decimal.RequireFromString(quantity)
		line.RemainingQty = decimal.RequireFromString(remaining)
		line.ConsumedQty = decimal.RequireFromString(consumed)
		line.ReleasedQty = decimal.RequireFromString(released)
		lines = append(lines, line)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate reservation lines: %w", err)
	}
	return lines, nil
}

func (r *ReservationRepository) ReleaseReservation(
	ctx context.Context,
	filter scope.Filter,
	tenantID, userID, id string,
) (*domain.Reservation, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin release reservation: %w", err)
	}
	defer tx.Rollback(ctx)

	args := []any{tenantID, id}
	where := "r.tenant_id = $1 AND r.id = $2"
	where, args = appendOrgScope(where, args, "r", filter)
	var warehouseID, status string
	err = tx.QueryRow(ctx, `
		SELECT r.warehouse_id::text, r.status
		FROM erp.inventory_reservations r
		WHERE `+where+` FOR UPDATE OF r`, args...,
	).Scan(&warehouseID, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock reservation: %w", mapOpsDBError(err))
	}
	if status != domain.ReservationStatusActive {
		return nil, domain.ErrInvalidStatus
	}

	rows, err := tx.Query(ctx, `
		SELECT id::text, material_id::text, remaining_qty::text
		FROM erp.inventory_reservation_lines
		WHERE tenant_id = $1 AND reservation_id = $2 AND remaining_qty > 0
		ORDER BY material_id, order_line_id
		FOR UPDATE`, tenantID, id)
	if err != nil {
		return nil, fmt.Errorf("load reservation lines for release: %w", mapOpsDBError(err))
	}
	type releaseLine struct {
		id, materialID string
		remaining      decimal.Decimal
	}
	releaseLines := make([]releaseLine, 0)
	for rows.Next() {
		var line releaseLine
		var remainingRaw string
		if err := rows.Scan(&line.id, &line.materialID, &remainingRaw); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan reservation release line: %w", err)
		}
		line.remaining = decimal.RequireFromString(remainingRaw)
		releaseLines = append(releaseLines, line)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("iterate reservation release lines: %w", err)
	}
	rows.Close()

	if len(releaseLines) > 0 {
		if err := stockfreeze.EnsureUnfrozen(ctx, tx, tenantID, warehouseID); err != nil {
			return nil, err
		}
		demand := make(map[string]decimal.Decimal, len(releaseLines))
		materialIDs := make([]string, 0, len(releaseLines))
		for _, line := range releaseLines {
			if _, exists := demand[line.materialID]; !exists {
				materialIDs = append(materialIDs, line.materialID)
			}
			demand[line.materialID] = demand[line.materialID].Add(line.remaining)
		}
		materialIDs = uniqueMaterials(materialIDs)
		for _, materialID := range materialIDs {
			_, found, err := lockBalanceRow(ctx, tx, tenantID, warehouseID, materialID)
			if err != nil {
				return nil, err
			}
			if !found {
				return nil, domain.ErrConflict
			}
		}
		for _, materialID := range materialIDs {
			qty := demand[materialID]
			tag, err := tx.Exec(ctx, `
				UPDATE erp.inventory_balances
				SET reserved = reserved - $4,
				    available = available + $4,
				    updated_at = now()
				WHERE tenant_id = $1 AND warehouse_id = $2 AND material_id = $3
				  AND reserved >= $4`,
				tenantID, warehouseID, materialID, qty.String(),
			)
			if err != nil {
				return nil, fmt.Errorf("release inventory balance: %w", mapOpsDBError(err))
			}
			if tag.RowsAffected() != 1 {
				return nil, domain.ErrConflict
			}
		}
		for _, line := range releaseLines {
			if _, err := tx.Exec(ctx, `
				UPDATE erp.inventory_reservation_lines
				SET released_qty = released_qty + remaining_qty,
				    remaining_qty = 0
				WHERE tenant_id = $1 AND id = $2`,
				tenantID, line.id,
			); err != nil {
				return nil, fmt.Errorf("release reservation line: %w", mapOpsDBError(err))
			}
		}
		if err := stockalert.Evaluate(ctx, tx, tenantID, warehouseID, materialIDs); err != nil {
			return nil, err
		}
	}

	if _, err := tx.Exec(ctx, `
		UPDATE erp.inventory_reservations
		SET status = 'released', released_at = now(), released_by = $3
		WHERE tenant_id = $1 AND id = $2 AND status = 'active'`,
		tenantID, id, userID,
	); err != nil {
		return nil, fmt.Errorf("mark reservation released: %w", mapReservationDBError(err))
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit release reservation: %w", err)
	}
	reloadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return r.GetReservation(reloadCtx, filter, tenantID, id)
}

func (r *ReservationRepository) ListReservations(
	ctx context.Context,
	filter scope.Filter,
	tenantID, orderID, status, warehouseID, keyword string,
	offset, limit int,
) ([]*domain.Reservation, int, error) {
	args := []any{tenantID}
	where := "r.tenant_id = $1"
	if orderID != "" {
		args = append(args, orderID)
		where += fmt.Sprintf(" AND r.order_id = $%d", len(args))
	}
	if status != "" {
		args = append(args, status)
		where += fmt.Sprintf(" AND r.status = $%d", len(args))
	}
	if warehouseID != "" {
		args = append(args, warehouseID)
		where += fmt.Sprintf(" AND r.warehouse_id = $%d", len(args))
	}
	if keyword != "" {
		args = append(args, "%"+keyword+"%")
		idx := len(args)
		where += fmt.Sprintf(` AND (r.code ILIKE $%d OR r.order_code ILIKE $%d
			OR EXISTS (SELECT 1 FROM erp.warehouses kw WHERE kw.tenant_id = r.tenant_id
			           AND kw.id = r.warehouse_id AND kw.name ILIKE $%d)
			OR EXISTS (SELECT 1 FROM erp.inventory_reservation_lines kl
			           JOIN erp.materials km ON km.tenant_id = kl.tenant_id AND km.id = kl.material_id
			           WHERE kl.tenant_id = r.tenant_id AND kl.reservation_id = r.id
			             AND (km.code ILIKE $%d OR km.name ILIKE $%d)))`, idx, idx, idx, idx, idx)
	}
	where, args = appendOrgScope(where, args, "r", filter)

	var total int
	if err := r.db.QueryRow(ctx, `SELECT count(*) FROM erp.inventory_reservations r WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count reservations: %w", err)
	}
	query := reservationSelectSQL + ` WHERE ` + where +
		fmt.Sprintf(` ORDER BY r.created_at DESC, r.code DESC LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2)
	dataArgs := append(append([]any{}, args...), limit, offset)
	rows, err := r.db.Query(ctx, query, dataArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list reservations: %w", mapOpsDBError(err))
	}
	defer rows.Close()

	items := make([]*domain.Reservation, 0)
	for rows.Next() {
		item, err := scanReservationHeader(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("scan reservation: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate reservations: %w", err)
	}
	for _, item := range items {
		var count int
		if err := r.db.QueryRow(ctx, `
			SELECT count(*) FROM erp.inventory_reservation_lines
			WHERE tenant_id = $1 AND reservation_id = $2`, tenantID, item.ID).Scan(&count); err != nil {
			return nil, 0, fmt.Errorf("count reservation lines: %w", err)
		}
		item.LineCount = count
	}
	return items, total, nil
}
