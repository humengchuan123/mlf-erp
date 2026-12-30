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

type returnableSerial struct {
	ID              string
	SerialNo        string
	BatchID         string
	Status          string
	LatestEventType string
	LatestLineID    string
}

type returnableBatch struct {
	BatchID    string
	BatchNo    string
	ExpiryDate *time.Time
	Remaining  decimal.Decimal
}

type returnBatchAllocation struct {
	BatchID    string
	BatchNo    string
	ExpiryDate *time.Time
	Quantity   decimal.Decimal
}

type salesReturnLotPlan struct {
	serials []returnableSerial
	batches []returnBatchAllocation
}

// prepareSalesReturnLots validates serial numbers and computes which original
// batches a sales return restores. It locks serial rows in deterministic order
// and does not mutate balances.
func prepareSalesReturnLots(
	ctx context.Context,
	tx pgx.Tx,
	ret *domain.SalesReturn,
	sortedLines []*domain.SalesReturnLine,
	trackingByMaterial map[string]materialTracking,
) (map[string]*salesReturnLotPlan, error) {
	plans := make(map[string]*salesReturnLotPlan, len(sortedLines))

	for _, line := range sortedLines {
		tracking := trackingByMaterial[line.MaterialID]
		plan := &salesReturnLotPlan{}

		if !tracking.SerialManaged {
			if len(line.Serials) > 0 {
				return nil, lottrack.ErrSerialInvalid
			}
			line.Serials = nil
		} else {
			normalized, err := lottrack.NormalizeSerials(line.Serials)
			if err != nil {
				return nil, err
			}
			if len(normalized) == 0 || !lottrack.QuantityMatchesSerialCount(line.Quantity, len(normalized)) {
				return nil, lottrack.ErrSerialInvalid
			}
			line.Serials = normalized

			lockOrder := append([]string(nil), normalized...)
			sort.Strings(lockOrder)
			selected := make([]returnableSerial, 0, len(lockOrder))
			for _, serialNo := range lockOrder {
				serial, lockErr := lockSalesReturnSerial(
					ctx, tx, ret.TenantID, line.MaterialID, serialNo,
				)
				if lockErr != nil {
					return nil, lockErr
				}
				if serial.Status != "shipped" ||
					serial.LatestEventType != "sales_shipment" ||
					serial.LatestLineID != line.ShipmentLineID {
					return nil, lottrack.ErrSerialUnavailable
				}
				if tracking.BatchManaged && serial.BatchID == "" {
					return nil, lottrack.ErrSerialUnavailable
				}
				selected = append(selected, *serial)
			}
			plan.serials = selected
		}

		if tracking.BatchManaged {
			available, err := loadShipmentLineBatchRemaining(ctx, tx, ret.TenantID, line.ShipmentLineID)
			if err != nil {
				return nil, err
			}
			if tracking.SerialManaged {
				allocations, allocErr := allocateReturnFromSerials(plan.serials, available)
				if allocErr != nil {
					return nil, allocErr
				}
				plan.batches = allocations
			} else {
				allocations, allocErr := allocateReturnFromBatches(available, line.Quantity)
				if allocErr != nil {
					return nil, allocErr
				}
				plan.batches = allocations
			}
		}
		plans[line.ID] = plan
	}
	return plans, nil
}

func lockSalesReturnSerial(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, materialID, serialNo string,
) (*returnableSerial, error) {
	var item returnableSerial
	err := tx.QueryRow(ctx, `
		SELECT id::text, serial_no, COALESCE(batch_id::text, ''), status
		FROM erp.inventory_serials
		WHERE tenant_id = $1 AND material_id = $2 AND serial_no = $3
		FOR UPDATE`,
		tenantID, materialID, serialNo,
	).Scan(&item.ID, &item.SerialNo, &item.BatchID, &item.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, lottrack.ErrSerialUnavailable
	}
	if err != nil {
		return nil, fmt.Errorf("lock inventory serial: %w", err)
	}
	err = tx.QueryRow(ctx, `
		SELECT event_type, line_id::text
		FROM erp.inventory_serial_events
		WHERE tenant_id = $1 AND serial_id = $2
		ORDER BY created_at DESC, occurred_at DESC, id DESC
		LIMIT 1`,
		tenantID, item.ID,
	).Scan(&item.LatestEventType, &item.LatestLineID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, lottrack.ErrSerialUnavailable
	}
	if err != nil {
		return nil, fmt.Errorf("load latest inventory serial event: %w", err)
	}
	return &item, nil
}

func loadShipmentLineBatchRemaining(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, shipmentLineID string,
) ([]returnableBatch, error) {
	// Expiry/batch_no are taken from the original shipment transaction snapshot
	// and allocation_seq preserves the original FEFO/FIFO allocation order.
	rows, err := tx.Query(ctx, `
		SELECT t.batch_id::text, t.batch_no, t.expiry_date, t.quantity::text
		FROM erp.inventory_batch_transactions t
		WHERE t.tenant_id = $1 AND t.original_line_id = $2
		  AND t.biz_type = 'sales_shipment' AND t.direction = 'out'
		ORDER BY t.allocation_seq ASC, t.occurred_at ASC, t.id ASC`,
		tenantID, shipmentLineID,
	)
	if err != nil {
		return nil, fmt.Errorf("load shipment line batch allocations: %w", err)
	}
	order := make([]string, 0)
	byBatch := make(map[string]*returnableBatch)
	for rows.Next() {
		var batchID, batchNo, quantityRaw string
		var expiry sql.NullTime
		if scanErr := rows.Scan(&batchID, &batchNo, &expiry, &quantityRaw); scanErr != nil {
			rows.Close()
			return nil, fmt.Errorf("scan shipment line batch allocation: %w", scanErr)
		}
		quantity := decimal.RequireFromString(quantityRaw)
		if existing, ok := byBatch[batchID]; ok {
			existing.Remaining = existing.Remaining.Add(quantity)
			continue
		}
		byBatch[batchID] = &returnableBatch{
			BatchID:    batchID,
			BatchNo:    batchNo,
			ExpiryDate: nullableTime(expiry),
			Remaining:  quantity,
		}
		order = append(order, batchID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	returnedRows, err := tx.Query(ctx, `
		SELECT batch_id::text, quantity::text
		FROM erp.inventory_batch_transactions
		WHERE tenant_id = $1 AND original_line_id = $2
		  AND biz_type = 'sales_return' AND direction = 'in'`,
		tenantID, shipmentLineID,
	)
	if err != nil {
		return nil, fmt.Errorf("load shipment line returned batch quantities: %w", err)
	}
	for returnedRows.Next() {
		var batchID, quantityRaw string
		if scanErr := returnedRows.Scan(&batchID, &quantityRaw); scanErr != nil {
			returnedRows.Close()
			return nil, fmt.Errorf("scan returned batch quantity: %w", scanErr)
		}
		if existing, ok := byBatch[batchID]; ok {
			existing.Remaining = existing.Remaining.Sub(decimal.RequireFromString(quantityRaw))
		}
	}
	if err := returnedRows.Err(); err != nil {
		returnedRows.Close()
		return nil, err
	}
	returnedRows.Close()

	result := make([]returnableBatch, 0, len(order))
	for _, batchID := range order {
		item := byBatch[batchID]
		if item.Remaining.IsNegative() {
			item.Remaining = decimal.Zero
		}
		result = append(result, *item)
	}
	return result, nil
}

func allocateReturnFromSerials(
	serials []returnableSerial,
	available []returnableBatch,
) ([]returnBatchAllocation, error) {
	order := make([]string, 0, len(serials))
	counts := make(map[string]decimal.Decimal, len(serials))
	for _, serial := range serials {
		if serial.BatchID == "" {
			return nil, lottrack.ErrSerialUnavailable
		}
		if _, exists := counts[serial.BatchID]; !exists {
			order = append(order, serial.BatchID)
		}
		counts[serial.BatchID] = counts[serial.BatchID].Add(decimal.NewFromInt(1))
	}
	availableByID := make(map[string]returnableBatch, len(available))
	for _, batch := range available {
		availableByID[batch.BatchID] = batch
	}
	allocations := make([]returnBatchAllocation, 0, len(order))
	for _, batchID := range order {
		quantity := counts[batchID]
		batch, ok := availableByID[batchID]
		if !ok || batch.Remaining.LessThan(quantity) {
			return nil, lottrack.ErrSerialUnavailable
		}
		allocations = append(allocations, returnBatchAllocation{
			BatchID:    batch.BatchID,
			BatchNo:    batch.BatchNo,
			ExpiryDate: batch.ExpiryDate,
			Quantity:   quantity,
		})
	}
	return allocations, nil
}

func allocateReturnFromBatches(
	available []returnableBatch,
	quantity decimal.Decimal,
) ([]returnBatchAllocation, error) {
	remaining := quantity
	allocations := make([]returnBatchAllocation, 0, len(available))
	for _, batch := range available {
		if !remaining.IsPositive() {
			break
		}
		if !batch.Remaining.IsPositive() {
			continue
		}
		take := batch.Remaining
		if take.GreaterThan(remaining) {
			take = remaining
		}
		allocations = append(allocations, returnBatchAllocation{
			BatchID:    batch.BatchID,
			BatchNo:    batch.BatchNo,
			ExpiryDate: batch.ExpiryDate,
			Quantity:   take,
		})
		remaining = remaining.Sub(take)
	}
	if remaining.IsPositive() {
		return nil, lottrack.ErrInsufficientBatchStock
	}
	return allocations, nil
}
