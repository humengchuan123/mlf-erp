package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/mlf-erp/mlf-erp/internal/modules/purchase/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/lottrack"
)

type receiptBatchGroup struct {
	materialID     string
	batchNo        string
	productionDate *time.Time
	expiryDate     *time.Time
	batchID        string
}

// prepareReceiptLots validates batch/serial rules for every receipt line,
// resolves or creates the material batch rows, and stamps the resolved batch
// identity and dates back onto the lines. Any error must roll back the whole
// receipt transaction.
func prepareReceiptLots(
	ctx context.Context,
	tx pgx.Tx,
	receipt *domain.Receipt,
	trackingByMaterial map[string]materialTracking,
) error {
	for _, line := range receipt.Lines {
		item := trackingByMaterial[line.MaterialID]
		batchNo := strings.TrimSpace(line.BatchNo)
		if !item.BatchManaged {
			if batchNo != "" || line.ProductionDate != nil || line.ExpiryDate != nil {
				return lottrack.ErrBatchInvalid
			}
			line.BatchID = ""
			line.BatchNo = ""
			line.ProductionDate = nil
			line.ExpiryDate = nil
		} else {
			if batchNo == "" {
				return lottrack.ErrBatchInvalid
			}
			productionDate, expiryDate, err := lottrack.ResolveBatchDates(
				line.ProductionDate, line.ExpiryDate, item.ShelfLifeDays,
			)
			if err != nil {
				return err
			}
			line.BatchNo = batchNo
			line.ProductionDate = productionDate
			line.ExpiryDate = expiryDate
		}

		if !item.SerialManaged {
			if len(line.Serials) > 0 {
				return lottrack.ErrSerialInvalid
			}
			line.Serials = nil
		} else {
			serials, err := lottrack.NormalizeSerials(line.Serials)
			if err != nil {
				return err
			}
			if len(serials) == 0 || !lottrack.QuantityMatchesSerialCount(line.Quantity, len(serials)) {
				return lottrack.ErrSerialInvalid
			}
			line.Serials = serials
		}
	}

	groups := make(map[string]*receiptBatchGroup)
	keys := make([]string, 0)
	for _, line := range receipt.Lines {
		if !trackingByMaterial[line.MaterialID].BatchManaged {
			continue
		}
		key := line.MaterialID + "\x00" + line.BatchNo
		group, exists := groups[key]
		if !exists {
			groups[key] = &receiptBatchGroup{
				materialID:     line.MaterialID,
				batchNo:        line.BatchNo,
				productionDate: line.ProductionDate,
				expiryDate:     line.ExpiryDate,
			}
			keys = append(keys, key)
			continue
		}
		mergedProd, ok := mergeBatchDate(group.productionDate, line.ProductionDate)
		if !ok {
			return lottrack.ErrBatchConflict
		}
		mergedExp, ok := mergeBatchDate(group.expiryDate, line.ExpiryDate)
		if !ok {
			return lottrack.ErrBatchConflict
		}
		if mergedProd != nil && mergedExp != nil && mergedExp.Before(*mergedProd) {
			return lottrack.ErrBatchConflict
		}
		group.productionDate = mergedProd
		group.expiryDate = mergedExp
	}

	sort.Strings(keys)
	for _, key := range keys {
		if err := resolveReceiptBatch(ctx, tx, receipt, groups[key]); err != nil {
			return err
		}
	}

	for _, line := range receipt.Lines {
		if !trackingByMaterial[line.MaterialID].BatchManaged {
			continue
		}
		group := groups[line.MaterialID+"\x00"+line.BatchNo]
		line.BatchID = group.batchID
		line.BatchNo = group.batchNo
		line.ProductionDate = group.productionDate
		line.ExpiryDate = group.expiryDate
	}
	return nil
}

func resolveReceiptBatch(
	ctx context.Context,
	tx pgx.Tx,
	receipt *domain.Receipt,
	group *receiptBatchGroup,
) error {
	for attempt := 0; attempt < 3; attempt++ {
		var batchID, status string
		var productionDate, expiryDate sql.NullTime
		err := tx.QueryRow(ctx, `
			SELECT id::text, production_date, expiry_date, status
			FROM erp.inventory_batches
			WHERE tenant_id = $1 AND material_id = $2 AND batch_no = $3
			FOR UPDATE`,
			receipt.TenantID, group.materialID, group.batchNo,
		).Scan(&batchID, &productionDate, &expiryDate, &status)
		if errors.Is(err, pgx.ErrNoRows) {
			batchID = uuid.NewString()
			tag, insertErr := tx.Exec(ctx, `
				INSERT INTO erp.inventory_batches (
					id, tenant_id, material_id, batch_no, production_date, expiry_date,
					status, created_by
				) VALUES ($1,$2,$3,$4,$5,$6,'active',$7)
				ON CONFLICT (tenant_id, material_id, batch_no) DO NOTHING`,
				batchID, receipt.TenantID, group.materialID, group.batchNo,
				nullableDate(group.productionDate), nullableDate(group.expiryDate),
				receipt.CreatedBy,
			)
			if insertErr != nil {
				return fmt.Errorf("insert inventory batch: %w", mapDBError(insertErr))
			}
			if tag.RowsAffected() == 1 {
				group.batchID = batchID
				return nil
			}
			// Another transaction created the batch first; retry the locked
			// lookup in a fresh statement without aborting this transaction.
			continue
		}
		if err != nil {
			return fmt.Errorf("lock inventory batch: %w", err)
		}
		if status != "active" {
			return lottrack.ErrBatchConflict
		}

		existingProd := nullableTime(productionDate)
		existingExp := nullableTime(expiryDate)
		mergedProd, ok := mergeBatchDate(existingProd, group.productionDate)
		if !ok {
			return lottrack.ErrBatchConflict
		}
		mergedExp, ok := mergeBatchDate(existingExp, group.expiryDate)
		if !ok {
			return lottrack.ErrBatchConflict
		}
		if mergedProd != nil && mergedExp != nil && mergedExp.Before(*mergedProd) {
			return lottrack.ErrBatchConflict
		}
		if (existingProd == nil && mergedProd != nil) || (existingExp == nil && mergedExp != nil) {
			if _, updateErr := tx.Exec(ctx, `
				UPDATE erp.inventory_batches
				SET production_date = $3, expiry_date = $4, updated_at = now()
				WHERE tenant_id = $1 AND id = $2`,
				receipt.TenantID, batchID, nullableDate(mergedProd), nullableDate(mergedExp),
			); updateErr != nil {
				return fmt.Errorf("update inventory batch dates: %w", mapDBError(updateErr))
			}
		}
		group.batchID = batchID
		group.productionDate = mergedProd
		group.expiryDate = mergedExp
		return nil
	}
	return lottrack.ErrBatchConflict
}
