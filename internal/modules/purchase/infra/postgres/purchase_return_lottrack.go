package postgres

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mlf-erp/mlf-erp/internal/modules/purchase/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/lottrack"
	"github.com/shopspring/decimal"
)

type purchaseReturnSerial struct {
	ID       string
	SerialNo string
	BatchID  string
}

type purchaseReturnBatch struct {
	BatchID    string
	BatchNo    string
	ExpiryDate *time.Time
	Quantity   decimal.Decimal
}

type purchaseReturnLotPlan struct {
	batch   *purchaseReturnBatch
	serials []purchaseReturnSerial
}

type lockedPurchaseReturnSerial struct {
	ID              string
	SerialNo        string
	BatchID         string
	Status          string
	WarehouseID     string
	LatestEventType string
	LatestLineID    string
}

// preparePurchaseReturnLots validates serial/batch return rules, locks the
// affected serial and batch-balance rows, and computes the batch decrement and
// serial transitions to apply later in the same transaction.
func preparePurchaseReturnLots(
	ctx context.Context,
	tx pgx.Tx,
	ret *domain.PurchaseReturn,
	sortedLines []*domain.PurchaseReturnLine,
	receiptLineByID map[string]*domain.ReceiptLine,
	trackingByMaterial map[string]materialTracking,
) (map[string]*purchaseReturnLotPlan, error) {
	plans := make(map[string]*purchaseReturnLotPlan, len(sortedLines))

	for _, line := range sortedLines {
		tracking := trackingByMaterial[line.MaterialID]
		plan := &purchaseReturnLotPlan{}
		receiptLine := receiptLineByID[line.ReceiptLineID]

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
			selected := make([]purchaseReturnSerial, 0, len(lockOrder))
			for _, serialNo := range lockOrder {
				serial, lockErr := lockPurchaseReturnSerial(
					ctx, tx, ret.TenantID, line.MaterialID, serialNo,
				)
				if lockErr != nil {
					return nil, lockErr
				}
				if serial.Status != "in_stock" || serial.WarehouseID != ret.WarehouseID ||
					serial.LatestEventType != "purchase_receipt" ||
					serial.LatestLineID != line.ReceiptLineID {
					return nil, lottrack.ErrSerialUnavailable
				}
				if tracking.BatchManaged {
					if receiptLine == nil || receiptLine.BatchID == "" ||
						serial.BatchID != receiptLine.BatchID {
						return nil, lottrack.ErrSerialUnavailable
					}
				}
				selected = append(selected, purchaseReturnSerial{
					ID:       serial.ID,
					SerialNo: serial.SerialNo,
					BatchID:  serial.BatchID,
				})
			}
			plan.serials = selected
		}

		if tracking.BatchManaged {
			if receiptLine == nil || receiptLine.BatchID == "" {
				return nil, lottrack.ErrInsufficientBatchStock
			}
			var onHandRaw string
			err := tx.QueryRow(ctx, `
				SELECT on_hand::text
				FROM erp.inventory_batch_balances
				WHERE tenant_id = $1 AND warehouse_id = $2 AND material_id = $3 AND batch_id = $4
				FOR UPDATE`,
				ret.TenantID, ret.WarehouseID, line.MaterialID, receiptLine.BatchID,
			).Scan(&onHandRaw)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, lottrack.ErrInsufficientBatchStock
			}
			if err != nil {
				return nil, fmt.Errorf("lock inventory batch balance: %w", err)
			}
			if decimal.RequireFromString(onHandRaw).LessThan(line.Quantity) {
				return nil, lottrack.ErrInsufficientBatchStock
			}
			plan.batch = &purchaseReturnBatch{
				BatchID:    receiptLine.BatchID,
				BatchNo:    receiptLine.BatchNo,
				ExpiryDate: receiptLine.ExpiryDate,
				Quantity:   line.Quantity,
			}
		}
		plans[line.ID] = plan
	}
	return plans, nil
}

func lockPurchaseReturnSerial(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, materialID, serialNo string,
) (*lockedPurchaseReturnSerial, error) {
	var item lockedPurchaseReturnSerial
	err := tx.QueryRow(ctx, `
		SELECT id::text, serial_no, COALESCE(batch_id::text, ''), status,
		       COALESCE(warehouse_id::text, '')
		FROM erp.inventory_serials
		WHERE tenant_id = $1 AND material_id = $2 AND serial_no = $3
		FOR UPDATE`,
		tenantID, materialID, serialNo,
	).Scan(&item.ID, &item.SerialNo, &item.BatchID, &item.Status, &item.WarehouseID)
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
