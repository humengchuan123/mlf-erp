package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mlf-erp/mlf-erp/internal/modules/sales/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/lottrack"
	"github.com/shopspring/decimal"
)

type shipmentSerial struct {
	ID         string
	SerialNo   string
	BatchID    string
	BatchNo    string
	ExpiryDate *time.Time
}

type shipmentLotPlan struct {
	serials     []shipmentSerial
	allocations []domain.BatchAllocation
}

// prepareShipmentLots validates serial/batch rules for every shipment line,
// chooses serial numbers and FEFO/FIFO batch allocations, and locks the
// selected serial and batch-balance rows. It does not mutate balances.
func prepareShipmentLots(
	ctx context.Context,
	tx pgx.Tx,
	shipment *domain.Shipment,
	trackingByMaterial map[string]materialTracking,
) (map[string]*shipmentLotPlan, error) {
	shipmentDate := shipment.ShipmentDate.Format("2006-01-02")
	plans := make(map[string]*shipmentLotPlan, len(shipment.Lines))
	plannedSerialIDs := make(map[string]struct{}, len(shipment.Lines))
	plannedBatches := make(map[string]map[string]decimal.Decimal)

	for _, line := range shipment.Lines {
		tracking := trackingByMaterial[line.MaterialID]
		if !tracking.SerialManaged {
			if len(line.Serials) > 0 {
				return nil, lottrack.ErrSerialInvalid
			}
			line.Serials = nil
		}
		materialPlanned := plannedBatches[line.MaterialID]
		if materialPlanned == nil {
			materialPlanned = make(map[string]decimal.Decimal)
			plannedBatches[line.MaterialID] = materialPlanned
		}

		var selected []shipmentSerial
		if tracking.SerialManaged {
			if !lottrack.IsIntegerQuantity(line.Quantity) {
				return nil, lottrack.ErrSerialInvalid
			}
			if len(line.Serials) > 0 {
				normalized, err := lottrack.NormalizeSerials(line.Serials)
				if err != nil {
					return nil, err
				}
				if !lottrack.QuantityMatchesSerialCount(line.Quantity, len(normalized)) {
					return nil, lottrack.ErrSerialInvalid
				}
				// Lock explicit serials in a deterministic order to avoid
				// deadlocks between concurrent shipments, then keep the
				// caller-provided order for the response and events.
				lockOrder := append([]string(nil), normalized...)
				sort.Strings(lockOrder)
				lockedByNo := make(map[string]shipmentSerial, len(lockOrder))
				for _, serialNo := range lockOrder {
					item, lockErr := lockShipmentSerialByNo(
						ctx, tx, shipment.TenantID, line.MaterialID, serialNo,
					)
					if lockErr != nil {
						return nil, lockErr
					}
					if item.status != "in_stock" || item.warehouseID != shipment.WarehouseID {
						return nil, lottrack.ErrSerialUnavailable
					}
					if tracking.BatchManaged {
						if item.serial.BatchID == "" {
							return nil, lottrack.ErrSerialUnavailable
						}
						if isExpiredOn(item.serial.ExpiryDate, shipmentDate) {
							return nil, lottrack.ErrBatchExpired
						}
					}
					if _, planned := plannedSerialIDs[item.serial.ID]; planned {
						return nil, lottrack.ErrSerialUnavailable
					}
					lockedByNo[serialNo] = item.serial
				}
				selected = make([]shipmentSerial, 0, len(normalized))
				for _, serialNo := range normalized {
					item := lockedByNo[serialNo]
					plannedSerialIDs[item.ID] = struct{}{}
					selected = append(selected, item)
				}
				line.Serials = normalized
			} else {
				auto, err := selectAutoShipmentSerials(
					ctx, tx, shipment, line, tracking, shipmentDate, plannedSerialIDs,
				)
				if err != nil {
					return nil, err
				}
				selected = auto
				names := make([]string, 0, len(selected))
				for _, item := range selected {
					plannedSerialIDs[item.ID] = struct{}{}
					names = append(names, item.SerialNo)
				}
				line.Serials = names
			}
		}

		plan := &shipmentLotPlan{serials: selected}
		if tracking.BatchManaged {
			if tracking.SerialManaged {
				allocations, err := allocateSerialBatches(ctx, tx, shipment, line, selected, materialPlanned)
				if err != nil {
					return nil, err
				}
				plan.allocations = allocations
			} else {
				allocations, err := allocateAutoBatches(
					ctx, tx, shipment, line.MaterialID, line.Quantity, shipmentDate, materialPlanned,
				)
				if err != nil {
					return nil, err
				}
				plan.allocations = allocations
			}
		}
		line.BatchAllocations = plan.allocations
		plans[line.ID] = plan
	}
	return plans, nil
}

type lockedShipmentSerial struct {
	serial      shipmentSerial
	status      string
	warehouseID string
}

func lockShipmentSerialByNo(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, materialID, serialNo string,
) (*lockedShipmentSerial, error) {
	var item lockedShipmentSerial
	var expiry sql.NullTime
	err := tx.QueryRow(ctx, `
		SELECT s.id::text, s.serial_no, COALESCE(s.batch_id::text, ''),
		       COALESCE(b.batch_no, ''), b.expiry_date, s.status,
		       COALESCE(s.warehouse_id::text, '')
		FROM erp.inventory_serials s
		LEFT JOIN erp.inventory_batches b ON b.tenant_id = s.tenant_id AND b.id = s.batch_id
		WHERE s.tenant_id = $1 AND s.material_id = $2 AND s.serial_no = $3
		FOR UPDATE OF s`,
		tenantID, materialID, serialNo,
	).Scan(
		&item.serial.ID, &item.serial.SerialNo, &item.serial.BatchID,
		&item.serial.BatchNo, &expiry, &item.status, &item.warehouseID,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, lottrack.ErrSerialUnavailable
	}
	if err != nil {
		return nil, fmt.Errorf("lock inventory serial: %w", err)
	}
	item.serial.ExpiryDate = nullableTime(expiry)
	return &item, nil
}

func selectAutoShipmentSerials(
	ctx context.Context,
	tx pgx.Tx,
	shipment *domain.Shipment,
	line *domain.ShipmentLine,
	tracking materialTracking,
	shipmentDate string,
	excluded map[string]struct{},
) ([]shipmentSerial, error) {
	need := int(line.Quantity.IntPart())
	// Excluded rows may appear before the needed rows in FEFO order; fetching
	// need+len(excluded) rows guarantees enough candidates when available.
	limit := need + len(excluded)
	rows, err := tx.Query(ctx, `
		SELECT s.id::text, s.serial_no, COALESCE(s.batch_id::text, ''),
		       COALESCE(b.batch_no, ''), b.expiry_date
		FROM erp.inventory_serials s
		LEFT JOIN erp.inventory_batches b ON b.tenant_id = s.tenant_id AND b.id = s.batch_id
		WHERE s.tenant_id = $1 AND s.material_id = $2 AND s.status = 'in_stock'
		  AND s.warehouse_id = $3
		  AND (b.id IS NULL OR b.expiry_date IS NULL OR b.expiry_date >= $4::date)
		ORDER BY b.expiry_date ASC NULLS LAST, b.created_at ASC NULLS FIRST,
		         b.id ASC NULLS FIRST, s.created_at ASC, s.id ASC
		LIMIT $5
		FOR UPDATE OF s`,
		shipment.TenantID, line.MaterialID, shipment.WarehouseID, shipmentDate, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("select available serials: %w", err)
	}
	defer rows.Close()

	selected := make([]shipmentSerial, 0, need)
	for rows.Next() {
		var item shipmentSerial
		var expiry sql.NullTime
		if scanErr := rows.Scan(
			&item.ID, &item.SerialNo, &item.BatchID, &item.BatchNo, &expiry,
		); scanErr != nil {
			return nil, fmt.Errorf("scan available serial: %w", scanErr)
		}
		item.ExpiryDate = nullableTime(expiry)
		if _, planned := excluded[item.ID]; planned {
			continue
		}
		if len(selected) < need {
			selected = append(selected, item)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate available serials: %w", err)
	}
	if len(selected) >= need {
		return selected, nil
	}
	if tracking.BatchManaged {
		var expiredCount int
		if countErr := tx.QueryRow(ctx, `
			SELECT count(*)
			FROM erp.inventory_serials s
			JOIN erp.inventory_batches b ON b.tenant_id = s.tenant_id AND b.id = s.batch_id
			WHERE s.tenant_id = $1 AND s.material_id = $2 AND s.status = 'in_stock'
			  AND s.warehouse_id = $3
			  AND b.expiry_date IS NOT NULL AND b.expiry_date < $4::date`,
			shipment.TenantID, line.MaterialID, shipment.WarehouseID, shipmentDate,
		).Scan(&expiredCount); countErr != nil {
			return nil, fmt.Errorf("count expired serials: %w", countErr)
		}
		if expiredCount > 0 && len(selected)+expiredCount >= need {
			return nil, lottrack.ErrBatchExpired
		}
	}
	return nil, domain.ErrInsufficientStock
}

func allocateSerialBatches(
	ctx context.Context,
	tx pgx.Tx,
	shipment *domain.Shipment,
	line *domain.ShipmentLine,
	serials []shipmentSerial,
	planned map[string]decimal.Decimal,
) ([]domain.BatchAllocation, error) {
	if len(serials) == 0 {
		return nil, nil
	}
	order := make([]string, 0, len(serials))
	counts := make(map[string]decimal.Decimal, len(serials))
	info := make(map[string]shipmentSerial, len(serials))
	for _, item := range serials {
		if item.BatchID == "" {
			return nil, lottrack.ErrSerialUnavailable
		}
		if _, exists := counts[item.BatchID]; !exists {
			order = append(order, item.BatchID)
			info[item.BatchID] = item
		}
		counts[item.BatchID] = counts[item.BatchID].Add(decimal.NewFromInt(1))
	}
	allocations := make([]domain.BatchAllocation, 0, len(order))
	for _, batchID := range order {
		quantity := counts[batchID]
		var onHandRaw string
		err := tx.QueryRow(ctx, `
			SELECT on_hand::text
			FROM erp.inventory_batch_balances
			WHERE tenant_id = $1 AND warehouse_id = $2 AND material_id = $3 AND batch_id = $4
			FOR UPDATE`,
			shipment.TenantID, shipment.WarehouseID, line.MaterialID, batchID,
		).Scan(&onHandRaw)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, lottrack.ErrInsufficientBatchStock
		}
		if err != nil {
			return nil, fmt.Errorf("lock inventory batch balance: %w", err)
		}
		available := decimal.RequireFromString(onHandRaw).Sub(planned[batchID])
		if available.LessThan(quantity) {
			return nil, lottrack.ErrInsufficientBatchStock
		}
		planned[batchID] = planned[batchID].Add(quantity)
		batch := info[batchID]
		allocations = append(allocations, domain.BatchAllocation{
			BatchID:    batchID,
			BatchNo:    batch.BatchNo,
			ExpiryDate: batch.ExpiryDate,
			Quantity:   quantity,
		})
	}
	return allocations, nil
}

// allocateAutoBatches consumes unexpired batches in FEFO/FIFO order and
// returns the per-batch quantities to deduct.
func allocateAutoBatches(
	ctx context.Context,
	tx pgx.Tx,
	shipment *domain.Shipment,
	materialID string,
	quantity decimal.Decimal,
	shipmentDate string,
	planned map[string]decimal.Decimal,
) ([]domain.BatchAllocation, error) {
	rows, err := tx.Query(ctx, `
		SELECT bb.batch_id::text, b.batch_no, b.expiry_date, bb.on_hand::text
		FROM erp.inventory_batch_balances bb
		JOIN erp.inventory_batches b ON b.tenant_id = bb.tenant_id AND b.id = bb.batch_id
		WHERE bb.tenant_id = $1 AND bb.warehouse_id = $2 AND bb.material_id = $3
		  AND bb.on_hand > 0
		  AND (b.expiry_date IS NULL OR b.expiry_date >= $4::date)
		ORDER BY b.expiry_date ASC NULLS LAST, b.created_at ASC, b.id ASC
		FOR UPDATE OF bb`,
		shipment.TenantID, shipment.WarehouseID, materialID, shipmentDate,
	)
	if err != nil {
		return nil, fmt.Errorf("lock inventory batch balances: %w", err)
	}
	defer rows.Close()

	remaining := quantity
	allocations := make([]domain.BatchAllocation, 0)
	for rows.Next() {
		var batchID, batchNo, onHandRaw string
		var expiry sql.NullTime
		if scanErr := rows.Scan(&batchID, &batchNo, &expiry, &onHandRaw); scanErr != nil {
			return nil, fmt.Errorf("scan inventory batch balance: %w", scanErr)
		}
		if !remaining.IsPositive() {
			continue
		}
		onHand := decimal.RequireFromString(onHandRaw).Sub(planned[batchID])
		if !onHand.IsPositive() {
			continue
		}
		take := onHand
		if take.GreaterThan(remaining) {
			take = remaining
		}
		allocations = append(allocations, domain.BatchAllocation{
			BatchID:    batchID,
			BatchNo:    batchNo,
			ExpiryDate: nullableTime(expiry),
			Quantity:   take,
		})
		remaining = remaining.Sub(take)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate inventory batch balances: %w", err)
	}
	if remaining.IsPositive() {
		var totalRaw string
		if totalErr := tx.QueryRow(ctx, `
			SELECT COALESCE(SUM(on_hand), 0)::text
			FROM erp.inventory_batch_balances
			WHERE tenant_id = $1 AND warehouse_id = $2 AND material_id = $3`,
			shipment.TenantID, shipment.WarehouseID, materialID,
		).Scan(&totalRaw); totalErr != nil {
			return nil, fmt.Errorf("sum inventory batch balances: %w", totalErr)
		}
		plannedTotal := decimal.Zero
		for _, value := range planned {
			plannedTotal = plannedTotal.Add(value)
		}
		if decimal.RequireFromString(totalRaw).Sub(plannedTotal).GreaterThanOrEqual(quantity) {
			return nil, lottrack.ErrBatchExpired
		}
		return nil, lottrack.ErrInsufficientBatchStock
	}
	for _, allocation := range allocations {
		planned[allocation.BatchID] = planned[allocation.BatchID].Add(allocation.Quantity)
	}
	return allocations, nil
}
