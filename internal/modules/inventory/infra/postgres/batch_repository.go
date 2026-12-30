package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/shopspring/decimal"
)

type BatchRepository struct {
	db *pgxpool.Pool
}

func NewBatchRepository(db *pgxpool.Pool) *BatchRepository {
	return &BatchRepository{db: db}
}

func (r *BatchRepository) ListBatches(
	ctx context.Context,
	filter scope.Filter,
	tenantID string,
	query domain.BatchQuery,
) ([]*domain.BatchBalance, int, error) {
	args := []any{tenantID}
	where := "b.tenant_id = $1"
	if query.MaterialID != "" {
		args = append(args, query.MaterialID)
		where += fmt.Sprintf(" AND bb.material_id = $%d", len(args))
	}
	if query.WarehouseID != "" {
		args = append(args, query.WarehouseID)
		where += fmt.Sprintf(" AND bb.warehouse_id = $%d", len(args))
	}
	if query.Keyword != "" {
		args = append(args, "%"+query.Keyword+"%")
		idx := len(args)
		where += fmt.Sprintf(
			" AND (b.batch_no ILIKE $%d OR m.code ILIKE $%d OR m.name ILIKE $%d OR w.name ILIKE $%d)",
			idx, idx, idx, idx,
		)
	}
	today := time.Now().UTC().Format("2006-01-02")
	if query.Expired != nil {
		args = append(args, today)
		idx := len(args)
		if *query.Expired {
			where += fmt.Sprintf(" AND b.expiry_date IS NOT NULL AND b.expiry_date < $%d::date", idx)
		} else {
			where += fmt.Sprintf(" AND (b.expiry_date IS NULL OR b.expiry_date >= $%d::date)", idx)
		}
	}
	if query.ExpiryBefore != nil {
		args = append(args, query.ExpiryBefore.Format("2006-01-02"))
		where += fmt.Sprintf(" AND b.expiry_date IS NOT NULL AND b.expiry_date <= $%d::date", len(args))
	}
	where, args = appendOrgScope(where, args, "w", filter)

	const fromSQL = `FROM erp.inventory_batch_balances bb
		JOIN erp.inventory_batches b ON b.tenant_id = bb.tenant_id AND b.id = bb.batch_id
		JOIN erp.materials m ON m.tenant_id = bb.tenant_id AND m.id = bb.material_id
		JOIN erp.warehouses w ON w.tenant_id = bb.tenant_id AND w.id = bb.warehouse_id`

	var total int
	if err := r.db.QueryRow(ctx, `SELECT count(*) `+fromSQL+` WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count inventory batches: %w", err)
	}

	dataQuery := `SELECT bb.batch_id::text, bb.tenant_id::text, bb.material_id::text,
	                     m.code, m.name, b.batch_no, b.production_date, b.expiry_date,
	                     b.status, bb.warehouse_id::text, w.name, bb.on_hand::text,
	                     b.created_at, bb.updated_at ` + fromSQL + ` WHERE ` + where +
		fmt.Sprintf(
			` ORDER BY b.expiry_date ASC NULLS LAST, b.batch_no, w.code, b.id LIMIT $%d OFFSET $%d`,
			len(args)+1, len(args)+2,
		)
	dataArgs := append(append([]any{}, args...), query.Limit, query.Offset)
	rows, err := r.db.Query(ctx, dataQuery, dataArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list inventory batches: %w", err)
	}
	defer rows.Close()

	items := make([]*domain.BatchBalance, 0)
	for rows.Next() {
		item := &domain.BatchBalance{}
		var productionDate, expiryDate sql.NullTime
		var onHandRaw string
		if scanErr := rows.Scan(
			&item.BatchID, &item.TenantID, &item.MaterialID,
			&item.MaterialCode, &item.MaterialName, &item.BatchNo,
			&productionDate, &expiryDate, &item.Status,
			&item.WarehouseID, &item.WarehouseName, &onHandRaw,
			&item.CreatedAt, &item.UpdatedAt,
		); scanErr != nil {
			return nil, 0, fmt.Errorf("scan inventory batch: %w", scanErr)
		}
		item.ProductionDate = batchNullableTime(productionDate)
		item.ExpiryDate = batchNullableTime(expiryDate)
		item.OnHand = decimal.RequireFromString(onHandRaw)
		item.Expired = item.ExpiryDate != nil && item.ExpiryDate.Format("2006-01-02") < today
		items = append(items, item)
	}
	return items, total, rows.Err()
}

func (r *BatchRepository) ListSerials(
	ctx context.Context,
	filter scope.Filter,
	tenantID string,
	query domain.SerialQuery,
) ([]*domain.SerialRecord, int, error) {
	args := []any{tenantID}
	where := "s.tenant_id = $1"
	if query.MaterialID != "" {
		args = append(args, query.MaterialID)
		where += fmt.Sprintf(" AND s.material_id = $%d", len(args))
	}
	if query.WarehouseID != "" {
		args = append(args, query.WarehouseID)
		where += fmt.Sprintf(" AND s.warehouse_id = $%d", len(args))
	}
	if query.BatchID != "" {
		args = append(args, query.BatchID)
		where += fmt.Sprintf(" AND s.batch_id = $%d", len(args))
	}
	if query.Status != "" {
		args = append(args, query.Status)
		where += fmt.Sprintf(" AND s.status = $%d", len(args))
	}
	if query.Keyword != "" {
		args = append(args, "%"+query.Keyword+"%")
		idx := len(args)
		where += fmt.Sprintf(
			" AND (s.serial_no ILIKE $%d OR m.code ILIKE $%d OR m.name ILIKE $%d OR b.batch_no ILIKE $%d)",
			idx, idx, idx, idx,
		)
	}
	where, args = appendOrgScope(where, args, "m", filter)

	const fromSQL = `FROM erp.inventory_serials s
		JOIN erp.materials m ON m.tenant_id = s.tenant_id AND m.id = s.material_id
		LEFT JOIN erp.inventory_batches b ON b.tenant_id = s.tenant_id AND b.id = s.batch_id
		LEFT JOIN erp.warehouses w ON w.tenant_id = s.tenant_id AND w.id = s.warehouse_id`

	var total int
	if err := r.db.QueryRow(ctx, `SELECT count(*) `+fromSQL+` WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count inventory serials: %w", err)
	}

	dataQuery := `SELECT s.id::text, s.tenant_id::text, s.material_id::text, m.code, m.name,
	                     s.batch_id::text, b.batch_no, s.serial_no, s.status,
	                     s.warehouse_id::text, COALESCE(w.name, ''), s.created_at, s.updated_at ` +
		fromSQL + ` WHERE ` + where +
		fmt.Sprintf(` ORDER BY s.serial_no, s.id LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2)
	dataArgs := append(append([]any{}, args...), query.Limit, query.Offset)
	rows, err := r.db.Query(ctx, dataQuery, dataArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list inventory serials: %w", err)
	}
	defer rows.Close()

	items := make([]*domain.SerialRecord, 0)
	for rows.Next() {
		item := &domain.SerialRecord{}
		var batchID, batchNo, warehouseID sql.NullString
		if scanErr := rows.Scan(
			&item.ID, &item.TenantID, &item.MaterialID, &item.MaterialCode, &item.MaterialName,
			&batchID, &batchNo, &item.SerialNo, &item.Status,
			&warehouseID, &item.WarehouseName, &item.CreatedAt, &item.UpdatedAt,
		); scanErr != nil {
			return nil, 0, fmt.Errorf("scan inventory serial: %w", scanErr)
		}
		item.BatchID = nullableStringPtr(batchID)
		item.BatchNo = nullableStringPtr(batchNo)
		item.WarehouseID = nullableStringPtr(warehouseID)
		items = append(items, item)
	}
	return items, total, rows.Err()
}

func (r *BatchRepository) TraceBatch(
	ctx context.Context,
	filter scope.Filter,
	tenantID, batchID string,
) (*domain.Traceability, error) {
	args := []any{tenantID, batchID}
	where := "b.tenant_id = $1 AND b.id = $2"
	where, args = appendOrgScope(where, args, "m", filter)
	batch, err := r.loadBatchInfo(ctx, where, args...)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load inventory batch: %w", err)
	}
	movements, err := r.loadBatchMovements(ctx, tenantID, batchID)
	if err != nil {
		return nil, err
	}
	return &domain.Traceability{Batch: batch, Movements: movements}, nil
}

func (r *BatchRepository) TraceSerial(
	ctx context.Context,
	filter scope.Filter,
	tenantID, serialNo, materialID string,
) (*domain.Traceability, error) {
	args := []any{tenantID, serialNo}
	where := "s.tenant_id = $1 AND s.serial_no = $2"
	if materialID != "" {
		args = append(args, materialID)
		where += fmt.Sprintf(" AND s.material_id = $%d", len(args))
	}
	where, args = appendOrgScope(where, args, "m", filter)

	rows, err := r.db.Query(ctx, `
		SELECT s.id::text, s.material_id::text, m.code, m.name,
		       s.batch_id::text, b.batch_no, s.serial_no, s.status,
		       s.warehouse_id::text, COALESCE(w.name, ''), s.created_at, s.updated_at
		FROM erp.inventory_serials s
		JOIN erp.materials m ON m.tenant_id = s.tenant_id AND m.id = s.material_id
		LEFT JOIN erp.inventory_batches b ON b.tenant_id = s.tenant_id AND b.id = s.batch_id
		LEFT JOIN erp.warehouses w ON w.tenant_id = s.tenant_id AND w.id = s.warehouse_id
		WHERE `+where+`
		ORDER BY s.material_id, s.id`, args...)
	if err != nil {
		return nil, fmt.Errorf("load inventory serial: %w", err)
	}
	candidates := make([]domain.TraceSerialInfo, 0, 2)
	for rows.Next() {
		var item domain.TraceSerialInfo
		var batchID, batchNo, warehouseID sql.NullString
		if scanErr := rows.Scan(
			&item.ID, &item.MaterialID, &item.MaterialCode, &item.MaterialName,
			&batchID, &batchNo, &item.SerialNo, &item.Status,
			&warehouseID, &item.WarehouseName, &item.CreatedAt, &item.UpdatedAt,
		); scanErr != nil {
			rows.Close()
			return nil, fmt.Errorf("scan inventory serial: %w", scanErr)
		}
		item.BatchID = nullableStringPtr(batchID)
		item.BatchNo = nullableStringPtr(batchNo)
		item.WarehouseID = nullableStringPtr(warehouseID)
		candidates = append(candidates, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("iterate inventory serials: %w", err)
	}
	rows.Close()
	if len(candidates) == 0 {
		return nil, domain.ErrNotFound
	}
	if len(candidates) > 1 {
		// Serial numbers are unique per material; without material_id the
		// selector is ambiguous when multiple materials share the same serial.
		return nil, domain.ErrInvalidInput
	}
	serial := &candidates[0]

	var batch *domain.TraceBatchInfo
	if serial.BatchID != nil {
		loadedBatch, batchErr := r.loadBatchInfo(
			ctx, "b.tenant_id = $1 AND b.id = $2", tenantID, *serial.BatchID,
		)
		if batchErr != nil && !errors.Is(batchErr, pgx.ErrNoRows) {
			return nil, fmt.Errorf("load serial batch: %w", batchErr)
		}
		if batchErr == nil {
			batch = loadedBatch
		}
	}
	movements, err := r.loadSerialMovements(ctx, tenantID, serial.ID)
	if err != nil {
		return nil, err
	}
	return &domain.Traceability{Batch: batch, Serial: serial, Movements: movements}, nil
}

func (r *BatchRepository) loadBatchInfo(
	ctx context.Context,
	where string,
	args ...any,
) (*domain.TraceBatchInfo, error) {
	info := &domain.TraceBatchInfo{}
	var productionDate, expiryDate sql.NullTime
	err := r.db.QueryRow(ctx, `
		SELECT b.id::text, b.material_id::text, m.code, m.name, b.batch_no,
		       b.production_date, b.expiry_date, b.status, b.created_at
		FROM erp.inventory_batches b
		JOIN erp.materials m ON m.tenant_id = b.tenant_id AND m.id = b.material_id
		WHERE `+where, args...,
	).Scan(
		&info.BatchID, &info.MaterialID, &info.MaterialCode, &info.MaterialName,
		&info.BatchNo, &productionDate, &expiryDate, &info.Status, &info.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	info.ProductionDate = batchNullableTime(productionDate)
	info.ExpiryDate = batchNullableTime(expiryDate)
	return info, nil
}

func (r *BatchRepository) loadBatchMovements(
	ctx context.Context,
	tenantID, batchID string,
) ([]*domain.TraceMovement, error) {
	rows, err := r.db.Query(ctx, `
		SELECT t.biz_type, t.direction, t.warehouse_id::text, COALESCE(w.name, ''),
		       t.quantity::text, t.batch_id::text, t.batch_no, t.expiry_date,
		       t.biz_id::text, t.biz_code, t.biz_date, t.line_id::text,
		       t.original_line_id::text, t.occurred_at
		FROM erp.inventory_batch_transactions t
		LEFT JOIN erp.warehouses w ON w.tenant_id = t.tenant_id AND w.id = t.warehouse_id
		WHERE t.tenant_id = $1 AND t.batch_id = $2
		ORDER BY t.occurred_at ASC, t.id ASC`, tenantID, batchID)
	if err != nil {
		return nil, fmt.Errorf("list inventory batch movements: %w", err)
	}
	defer rows.Close()

	movements := make([]*domain.TraceMovement, 0)
	for rows.Next() {
		item := &domain.TraceMovement{Source: "batch"}
		var quantityRaw, batchIDRaw, batchNo string
		var expiry sql.NullTime
		if scanErr := rows.Scan(
			&item.EventType, &item.Direction, &item.WarehouseID, &item.WarehouseName,
			&quantityRaw, &batchIDRaw, &batchNo, &expiry,
			&item.BizID, &item.BizCode, &item.BizDate, &item.LineID,
			&item.OriginalLineID, &item.OccurredAt,
		); scanErr != nil {
			return nil, fmt.Errorf("scan inventory batch movement: %w", scanErr)
		}
		item.Quantity = decimal.RequireFromString(quantityRaw)
		item.BatchID = stringPointer(batchIDRaw)
		item.BatchNo = stringPointer(batchNo)
		item.ExpiryDate = batchNullableTime(expiry)
		movements = append(movements, item)
	}
	return movements, rows.Err()
}

func (r *BatchRepository) loadSerialMovements(
	ctx context.Context,
	tenantID, serialID string,
) ([]*domain.TraceMovement, error) {
	rows, err := r.db.Query(ctx, `
		SELECT e.event_type,
		       CASE WHEN e.event_type IN ('purchase_receipt', 'sales_return') THEN 'in' ELSE 'out' END,
		       e.warehouse_id::text, COALESCE(w.name, ''), '1.000000',
		       e.batch_id::text, b.batch_no, b.expiry_date, e.serial_no,
		       e.biz_id::text, e.biz_code, e.biz_date, e.line_id::text,
		       e.original_line_id::text, e.occurred_at
		FROM erp.inventory_serial_events e
		LEFT JOIN erp.warehouses w ON w.tenant_id = e.tenant_id AND w.id = e.warehouse_id
		LEFT JOIN erp.inventory_batches b ON b.tenant_id = e.tenant_id AND b.id = e.batch_id
		WHERE e.tenant_id = $1 AND e.serial_id = $2
		ORDER BY e.occurred_at ASC, e.id ASC`, tenantID, serialID)
	if err != nil {
		return nil, fmt.Errorf("list inventory serial movements: %w", err)
	}
	defer rows.Close()

	movements := make([]*domain.TraceMovement, 0)
	for rows.Next() {
		item := &domain.TraceMovement{Source: "serial"}
		var quantityRaw string
		var batchID, batchNo sql.NullString
		var expiry sql.NullTime
		if scanErr := rows.Scan(
			&item.EventType, &item.Direction, &item.WarehouseID, &item.WarehouseName,
			&quantityRaw, &batchID, &batchNo, &expiry, &item.SerialNo,
			&item.BizID, &item.BizCode, &item.BizDate, &item.LineID,
			&item.OriginalLineID, &item.OccurredAt,
		); scanErr != nil {
			return nil, fmt.Errorf("scan inventory serial movement: %w", scanErr)
		}
		item.Quantity = decimal.RequireFromString(quantityRaw)
		item.BatchID = nullableStringPtr(batchID)
		item.BatchNo = nullableStringPtr(batchNo)
		item.ExpiryDate = batchNullableTime(expiry)
		movements = append(movements, item)
	}
	return movements, rows.Err()
}

func batchNullableTime(value sql.NullTime) *time.Time {
	if !value.Valid {
		return nil
	}
	result := value.Time
	return &result
}

func nullableStringPtr(value sql.NullString) *string {
	if !value.Valid {
		return nil
	}
	result := value.String
	return &result
}

func stringPointer(value string) *string {
	result := value
	return &result
}
