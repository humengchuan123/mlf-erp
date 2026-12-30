package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	approvaldomain "github.com/mlf-erp/mlf-erp/internal/modules/approval/domain"
	glpost "github.com/mlf-erp/mlf-erp/internal/modules/gl/infra/postgres"
	"github.com/mlf-erp/mlf-erp/internal/modules/purchase/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/approvalintent"
	"github.com/mlf-erp/mlf-erp/internal/platform/costperiod"
	"github.com/mlf-erp/mlf-erp/internal/platform/lottrack"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/mlf-erp/mlf-erp/internal/platform/stockalert"
	"github.com/mlf-erp/mlf-erp/internal/platform/stockfreeze"
	"github.com/shopspring/decimal"
)

type Repository struct {
	db *pgxpool.Pool
}

func NewRepository(db *pgxpool.Pool) *Repository {
	return &Repository{db: db}
}

func (r *Repository) Create(ctx context.Context, order *domain.Order) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin create order: %w", err)
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `
		INSERT INTO erp.purchase_orders (
			id, tenant_id, org_id, code, supplier_id, warehouse_id, order_date,
			currency, exchange_rate, status, price_includes_tax, net_amount, tax_amount, total_amount,
			base_net_amount, base_tax_amount, base_total_amount, remark, created_by, updated_by
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20)`,
		order.ID, order.TenantID, order.OrgID, order.Code, order.SupplierID, order.WarehouseID,
		order.OrderDate, order.Currency, order.ExchangeRate.String(), string(order.Status), order.PriceIncludesTax,
		order.NetAmount.String(), order.TaxAmount.String(), order.TotalAmount.String(),
		order.BaseNetAmount.String(), order.BaseTaxAmount.String(), order.BaseTotalAmount.String(),
		order.Remark, order.CreatedBy, order.UpdatedBy,
	); err != nil {
		return fmt.Errorf("insert order: %w", mapDBError(err))
	}
	if err := insertLines(ctx, tx, order); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit create order: %w", err)
	}
	return nil
}

func (r *Repository) UpdateDraft(ctx context.Context, filter scope.Filter, order *domain.Order) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin update order: %w", err)
	}
	defer tx.Rollback(ctx)

	args := []any{
		order.TenantID, order.ID, order.SupplierID, order.WarehouseID, order.OrderDate,
		order.Currency, order.ExchangeRate.String(), order.PriceIncludesTax,
		order.NetAmount.String(), order.TaxAmount.String(), order.TotalAmount.String(),
		order.BaseNetAmount.String(), order.BaseTaxAmount.String(), order.BaseTotalAmount.String(),
		order.Remark, order.UpdatedBy,
	}
	where := "o.tenant_id = $1 AND o.id = $2 AND o.status = 'draft'"
	appendScope(&where, &args, "o", filter)

	tag, err := tx.Exec(ctx, `
		UPDATE erp.purchase_orders AS o
		SET supplier_id = $3, warehouse_id = $4, order_date = $5,
		    currency = $6, exchange_rate = $7, price_includes_tax = $8,
		    net_amount = $9, tax_amount = $10, total_amount = $11,
		    base_net_amount = $12, base_tax_amount = $13, base_total_amount = $14,
		    remark = $15, updated_by = $16, updated_at = now()
		WHERE `+where, args...)
	if err != nil {
		return fmt.Errorf("update order: %w", mapDBError(err))
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}

	if _, err := tx.Exec(ctx, `DELETE FROM erp.purchase_order_lines WHERE tenant_id = $1 AND order_id = $2`, order.TenantID, order.ID); err != nil {
		return fmt.Errorf("delete order lines: %w", err)
	}
	if err := insertLines(ctx, tx, order); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit update order: %w", err)
	}
	return nil
}

func (r *Repository) Get(ctx context.Context, filter scope.Filter, tenantID, id string) (*domain.Order, error) {
	args := []any{tenantID, id}
	where := "o.tenant_id = $1 AND o.id = $2"
	appendScope(&where, &args, "o", filter)

	row := r.db.QueryRow(ctx, orderSelectSQL+` WHERE `+where, args...)
	order, err := scanOrderHeader(row)
	if err != nil {
		return nil, err
	}
	lines, err := loadOrderLines(ctx, r.db, tenantID, id)
	if err != nil {
		return nil, err
	}
	order.Lines = lines
	return order, nil
}

func (r *Repository) List(
	ctx context.Context,
	filter scope.Filter,
	tenantID, status, keyword string,
	offset, limit int,
) ([]*domain.Order, int, error) {
	args := []any{tenantID}
	where := "o.tenant_id = $1"

	if status != "" {
		args = append(args, status)
		where += fmt.Sprintf(" AND o.status = $%d", len(args))
	}
	if keyword != "" {
		args = append(args, "%"+keyword+"%")
		index := len(args)
		where += fmt.Sprintf(" AND (o.code ILIKE $%d OR p.name ILIKE $%d OR w.name ILIKE $%d)", index, index, index)
	}
	appendScope(&where, &args, "o", filter)

	countQuery := `SELECT count(*) FROM erp.purchase_orders o
		LEFT JOIN erp.partners p ON p.tenant_id = o.tenant_id AND p.id = o.supplier_id
		LEFT JOIN erp.warehouses w ON w.tenant_id = o.tenant_id AND w.id = o.warehouse_id
		WHERE ` + where
	var total int
	if err := r.db.QueryRow(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count orders: %w", err)
	}

	dataQuery := orderSelectSQL + ` WHERE ` + where +
		fmt.Sprintf(` ORDER BY o.order_date DESC, o.created_at DESC LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2)
	dataArgs := append(append([]any{}, args...), limit, offset)

	rows, err := r.db.Query(ctx, dataQuery, dataArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list orders: %w", err)
	}
	defer rows.Close()

	orders := make([]*domain.Order, 0)
	for rows.Next() {
		order, scanErr := scanOrderHeader(rows)
		if scanErr != nil {
			return nil, 0, scanErr
		}
		lines, lineErr := loadOrderLines(ctx, r.db, tenantID, order.ID)
		if lineErr != nil {
			return nil, 0, lineErr
		}
		order.Lines = lines
		orders = append(orders, order)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate orders: %w", err)
	}
	return orders, total, nil
}

func (r *Repository) UpdateStatus(
	ctx context.Context,
	filter scope.Filter,
	tenantID, id string,
	from, to domain.Status,
	userID string,
) (bool, error) {
	args := []any{tenantID, id, string(to), userID, string(from)}
	where := "o.tenant_id = $1 AND o.id = $2 AND o.status = $5"
	appendScope(&where, &args, "o", filter)

	tag, err := r.db.Exec(ctx, `
		UPDATE erp.purchase_orders AS o
		SET status = $3, updated_by = $4, updated_at = now()
		WHERE `+where, args...)
	if err != nil {
		return false, fmt.Errorf("update order status: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *Repository) Receive(ctx context.Context, filter scope.Filter, receipt *domain.Receipt) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin receive: %w", err)
	}
	defer tx.Rollback(ctx)

	if receipt.ApprovalRequestID != "" {
		if err := approvalintent.LockPending(
			ctx, tx, receipt.TenantID, receipt.ApprovalRequestID,
			string(approvaldomain.DocumentPurchaseReceipt), receipt.OrderID,
		); err != nil {
			return err
		}
	} else {
		pending, err := approvalintent.HasPending(
			ctx, tx, receipt.TenantID, string(approvaldomain.DocumentPurchaseReceipt), receipt.OrderID, "",
		)
		if err != nil {
			return err
		}
		if pending {
			return domain.ErrReceiptApprovalPending
		}
	}

	if err := costperiod.EnsureOpen(ctx, tx, receipt.TenantID, receipt.ReceiptDate); err != nil {
		return err
	}

	args := []any{receipt.TenantID, receipt.OrderID}
	where := "o.tenant_id = $1 AND o.id = $2"
	appendScope(&where, &args, "o", filter)
	row := tx.QueryRow(ctx, orderSelectSQL+` WHERE `+where+` FOR UPDATE OF o`, args...)
	order, err := scanOrderHeader(row)
	if err != nil {
		return err
	}
	if !order.Status.CanReceive() {
		return domain.ErrInvalidStatus
	}
	if receipt.WarehouseID != order.WarehouseID || receipt.OrgID != order.OrgID {
		return domain.ErrInvalidInput
	}

	lines, err := loadOrderLinesForUpdate(ctx, tx, receipt.TenantID, receipt.OrderID)
	if err != nil {
		return err
	}
	lineByID := make(map[string]*domain.OrderLine, len(lines))
	for _, line := range lines {
		lineByID[line.ID] = line
	}

	newReceived := make(map[string]decimal.Decimal, len(lines))
	for _, line := range lines {
		newReceived[line.ID] = line.ReceivedQty
	}
	seenLines := make(map[string]struct{}, len(receipt.Lines))
	for _, line := range receipt.Lines {
		if !line.Quantity.IsPositive() {
			return domain.ErrInvalidInput
		}
		if _, exists := seenLines[line.OrderLineID]; exists {
			return domain.ErrInvalidInput
		}
		seenLines[line.OrderLineID] = struct{}{}
		orderLine, ok := lineByID[line.OrderLineID]
		if !ok {
			return domain.ErrInvalidInput
		}
		if line.Quantity.GreaterThan(orderLine.Remaining()) {
			return domain.ErrOverReceive
		}
		newReceived[orderLine.ID] = newReceived[orderLine.ID].Add(line.Quantity)
	}

	if err := stockfreeze.EnsureUnfrozen(ctx, tx, receipt.TenantID, receipt.WarehouseID); err != nil {
		return err
	}

	// Process inventory rows in a stable order to reduce deadlock risk for
	// multi-material concurrent receipts.
	sort.Slice(receipt.Lines, func(i, j int) bool {
		if receipt.Lines[i].MaterialID == receipt.Lines[j].MaterialID {
			return receipt.Lines[i].OrderLineID < receipt.Lines[j].OrderLineID
		}
		return receipt.Lines[i].MaterialID < receipt.Lines[j].MaterialID
	})

	receiptMaterialIDs := make([]string, 0, len(receipt.Lines))
	for _, line := range receipt.Lines {
		receiptMaterialIDs = append(receiptMaterialIDs, line.MaterialID)
	}
	trackingByMaterial, err := loadMaterialTracking(ctx, tx, receipt.TenantID, receiptMaterialIDs)
	if err != nil {
		return err
	}
	if err := prepareReceiptLots(ctx, tx, receipt, trackingByMaterial); err != nil {
		return err
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO erp.purchase_receipts (
			id, tenant_id, org_id, code, order_id, warehouse_id, receipt_date, status,
			price_includes_tax, exchange_rate, net_amount, tax_amount, total_amount,
			base_net_amount, base_tax_amount, base_total_amount, remark, created_by
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)`,
		receipt.ID, receipt.TenantID, receipt.OrgID, receipt.Code, receipt.OrderID,
		receipt.WarehouseID, receipt.ReceiptDate, receipt.Status,
		receipt.PriceIncludesTax, receipt.ExchangeRate.String(),
		receipt.NetAmount.String(), receipt.TaxAmount.String(), receipt.GrossAmount.String(),
		receipt.BaseNetAmount.String(), receipt.BaseTaxAmount.String(), receipt.BaseTotalAmount.String(),
		receipt.Remark, receipt.CreatedBy,
	); err != nil {
		return fmt.Errorf("insert receipt: %w", mapDBError(err))
	}

	invoiceTotal := decimal.Zero
	netTotal := decimal.Zero
	taxTotal := decimal.Zero
	for _, line := range receipt.Lines {
		netTotal = netTotal.Add(line.Amount)
		taxTotal = taxTotal.Add(line.TaxAmount)
		invoiceTotal = invoiceTotal.Add(line.GrossAmount)
		unitCost := line.BaseAmount.Div(line.Quantity).Round(6)
		if _, err := tx.Exec(ctx, `
			INSERT INTO erp.purchase_receipt_lines (
				id, tenant_id, receipt_id, order_line_id, material_id, quantity, unit_price,
				tax_rate_id, tax_rate, amount, tax_amount, gross_amount,
				base_amount, base_tax_amount, base_gross_amount,
				batch_id, batch_no, production_date, expiry_date
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`,
			line.ID, line.TenantID, receipt.ID, line.OrderLineID, line.MaterialID,
			line.Quantity.String(), line.UnitPrice.String(), nullableUUID(line.TaxRateID),
			line.TaxRate.String(), line.Amount.String(), line.TaxAmount.String(), line.GrossAmount.String(),
			line.BaseAmount.String(), line.BaseTaxAmount.String(), line.BaseGrossAmount.String(),
			nullableUUID(line.BatchID), line.BatchNo, nullableDate(line.ProductionDate), nullableDate(line.ExpiryDate),
		); err != nil {
			return fmt.Errorf("insert receipt line: %w", mapDBError(err))
		}
		tag, updateErr := tx.Exec(ctx, `
			UPDATE erp.purchase_order_lines
			SET received_qty = received_qty + $3
			WHERE tenant_id = $1 AND id = $2
			  AND received_qty + $3 <= quantity`,
			receipt.TenantID, line.OrderLineID, line.Quantity.String(),
		)
		if updateErr != nil {
			return fmt.Errorf("update received quantity: %w", updateErr)
		}
		if tag.RowsAffected() != 1 {
			return domain.ErrOverReceive
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO erp.inventory_balances (
				tenant_id, org_id, warehouse_id, material_id, on_hand, reserved, available, avg_cost, updated_at
			) VALUES ($1,$2,$3,$4,$5,0,$5,$6,now())
			ON CONFLICT (tenant_id, warehouse_id, material_id) DO UPDATE
			SET avg_cost = CASE
			        WHEN erp.inventory_balances.on_hand + EXCLUDED.on_hand = 0 THEN 0
			        ELSE (erp.inventory_balances.on_hand * erp.inventory_balances.avg_cost
			              + EXCLUDED.on_hand * EXCLUDED.avg_cost)
			             / (erp.inventory_balances.on_hand + EXCLUDED.on_hand)
			    END,
			    on_hand = erp.inventory_balances.on_hand + EXCLUDED.on_hand,
			    available = erp.inventory_balances.available + EXCLUDED.available,
			    updated_at = now()`,
			receipt.TenantID, receipt.OrgID, receipt.WarehouseID, line.MaterialID,
			line.Quantity.String(), unitCost.String(),
		); err != nil {
			return fmt.Errorf("upsert inventory balance: %w", err)
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO erp.inventory_transactions (
				id, tenant_id, org_id, warehouse_id, material_id, direction, biz_type,
				biz_id, biz_code, quantity, unit_cost, amount, occurred_at, created_by
			) VALUES ($1,$2,$3,$4,$5,'in','purchase_receipt',$6,$7,$8,$9,$10,
			          ($11::date + time '12:00'),$12)`,
			uuid.NewString(), receipt.TenantID, receipt.OrgID, receipt.WarehouseID, line.MaterialID,
			receipt.ID, receipt.Code, line.Quantity.String(), unitCost.String(), line.BaseAmount.String(),
			receipt.ReceiptDate, receipt.CreatedBy,
		); err != nil {
			return fmt.Errorf("insert inventory transaction: %w", err)
		}

		if line.BatchID != "" {
			if _, err := tx.Exec(ctx, `
				INSERT INTO erp.inventory_batch_balances (
					tenant_id, org_id, warehouse_id, material_id, batch_id, on_hand, updated_at
				) VALUES ($1,$2,$3,$4,$5,$6,now())
				ON CONFLICT (tenant_id, warehouse_id, material_id, batch_id) DO UPDATE
				SET on_hand = erp.inventory_batch_balances.on_hand + EXCLUDED.on_hand,
				    updated_at = now()`,
				receipt.TenantID, receipt.OrgID, receipt.WarehouseID, line.MaterialID,
				line.BatchID, line.Quantity.String(),
			); err != nil {
				return fmt.Errorf("upsert inventory batch balance: %w", err)
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO erp.inventory_batch_transactions (
					id, tenant_id, org_id, warehouse_id, material_id, batch_id, batch_no, expiry_date,
					direction, biz_type, biz_id, biz_code, biz_date, line_id, original_line_id,
					quantity, occurred_at, created_by
				) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'in','purchase_receipt',$9,$10,$11,$12,$12,$13,
				          ($11::date + time '12:00'),$14)`,
				uuid.NewString(), receipt.TenantID, receipt.OrgID, receipt.WarehouseID, line.MaterialID,
				line.BatchID, line.BatchNo, nullableDate(line.ExpiryDate),
				receipt.ID, receipt.Code, receipt.ReceiptDate, line.ID,
				line.Quantity.String(), receipt.CreatedBy,
			); err != nil {
				return fmt.Errorf("insert inventory batch transaction: %w", err)
			}
		}
		for serialSeq, serialNo := range line.Serials {
			serialID := uuid.NewString()
			if _, err := tx.Exec(ctx, `
				INSERT INTO erp.inventory_serials (
					id, tenant_id, material_id, batch_id, serial_no, status, warehouse_id, created_by
				) VALUES ($1,$2,$3,$4,$5,'in_stock',$6,$7)`,
				serialID, receipt.TenantID, line.MaterialID, nullableUUID(line.BatchID),
				serialNo, receipt.WarehouseID, receipt.CreatedBy,
			); err != nil {
				if isUniqueViolation(err) {
					return lottrack.ErrSerialExists
				}
				return fmt.Errorf("insert inventory serial: %w", mapDBError(err))
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO erp.inventory_serial_events (
					id, tenant_id, serial_id, serial_no, material_id, batch_id, warehouse_id,
					event_type, biz_id, biz_code, biz_date, line_id, original_line_id,
					serial_seq, occurred_at, created_by
				) VALUES ($1,$2,$3,$4,$5,$6,$7,'purchase_receipt',$8,$9,$10,$11,$11,
				          $13,($10::date + time '12:00'),$12)`,
				uuid.NewString(), receipt.TenantID, serialID, serialNo, line.MaterialID,
				nullableUUID(line.BatchID), receipt.WarehouseID,
				receipt.ID, receipt.Code, receipt.ReceiptDate, line.ID, receipt.CreatedBy,
				serialSeq,
			); err != nil {
				return fmt.Errorf("insert inventory serial event: %w", err)
			}
		}
	}

	if err := stockalert.Evaluate(ctx, tx, receipt.TenantID, receipt.WarehouseID, receiptMaterialIDs); err != nil {
		return err
	}

	invoiceTotal = invoiceTotal.Round(4)
	netTotal = netTotal.Round(4)
	taxTotal = taxTotal.Round(4)
	invoiceStatus := "open"
	if !invoiceTotal.IsPositive() {
		invoiceStatus = "paid"
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO erp.finance_invoices (
			id, tenant_id, org_id, code, invoice_type, source_type, source_id, source_code,
			partner_id, invoice_date, due_date, currency, exchange_rate, status,
			net_amount, tax_amount, total_amount, base_net_amount, base_tax_amount,
			base_total_amount, base_paid_amount, paid_amount, vat_invoice_status, remark,
			created_by, updated_by
		) VALUES ($1,$2,$3,$4,'payable','purchase_receipt',$5,$6,$7,$8,$9,$10,$11,$12,
		          $13,$14,$15,$16,$17,$18,0,0,'pending','',$19,$19)`,
		receipt.PayableID, receipt.TenantID, receipt.OrgID, receipt.PayableCode,
		receipt.ID, receipt.Code, order.SupplierID, receipt.ReceiptDate,
		receipt.PayableDueDate, order.Currency, receipt.ExchangeRate.String(), invoiceStatus,
		netTotal.String(), taxTotal.String(), invoiceTotal.String(),
		receipt.BaseNetAmount.String(), receipt.BaseTaxAmount.String(), receipt.BaseTotalAmount.String(),
		receipt.CreatedBy,
	); err != nil {
		return fmt.Errorf("insert payable invoice: %w", mapDBError(err))
	}

	if err := glpost.PostPurchaseReceipt(ctx, tx, glpost.PurchaseReceiptPosting{
		TenantID:        receipt.TenantID,
		OrgID:           receipt.OrgID,
		VoucherCode:     receipt.VoucherCode,
		SourceID:        receipt.ID,
		SourceCode:      receipt.Code,
		SupplierID:      order.SupplierID,
		CreatedBy:       receipt.CreatedBy,
		VoucherDate:     receipt.ReceiptDate,
		BaseNetAmount:   receipt.BaseNetAmount,
		BaseTaxAmount:   receipt.BaseTaxAmount,
		BaseGrossAmount: receipt.BaseTotalAmount,
	}); err != nil {
		return fmt.Errorf("post purchase receipt voucher: %w", err)
	}

	allReceived := true
	for _, line := range lines {
		received := newReceived[line.ID]
		if received.LessThan(line.Quantity) {
			allReceived = false
			break
		}
	}
	newStatus := domain.StatusPartiallyReceived
	if allReceived {
		newStatus = domain.StatusReceived
	}
	if _, err := tx.Exec(ctx, `
		UPDATE erp.purchase_orders
		SET status = $3, updated_by = $4, updated_at = now()
		WHERE tenant_id = $1 AND id = $2`,
		receipt.TenantID, receipt.OrderID, string(newStatus), receipt.CreatedBy,
	); err != nil {
		return fmt.Errorf("update order after receive: %w", err)
	}

	if receipt.ApprovalRequestID != "" {
		if err := approvalintent.MarkExecuted(
			ctx, tx, receipt.TenantID, receipt.ApprovalRequestID, receipt.CreatedBy,
		); err != nil {
			return err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit receive: %w", err)
	}
	return nil
}

func (r *Repository) ListReceipts(
	ctx context.Context,
	filter scope.Filter,
	tenantID, orderID string,
	offset, limit int,
) ([]*domain.Receipt, int, error) {
	args := []any{tenantID}
	where := "r.tenant_id = $1"
	if orderID != "" {
		args = append(args, orderID)
		where += fmt.Sprintf(" AND r.order_id = $%d", len(args))
	}
	appendScope(&where, &args, "r", filter)

	countQuery := `SELECT count(*) FROM erp.purchase_receipts r WHERE ` + where
	var total int
	if err := r.db.QueryRow(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count receipts: %w", err)
	}

	query := receiptSelectSQL + ` WHERE ` + where +
		fmt.Sprintf(` ORDER BY r.receipt_date DESC, r.created_at DESC LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2)
	dataArgs := append(append([]any{}, args...), limit, offset)

	rows, err := r.db.Query(ctx, query, dataArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list receipts: %w", err)
	}
	defer rows.Close()

	receipts := make([]*domain.Receipt, 0)
	for rows.Next() {
		receipt, scanErr := scanReceipt(rows)
		if scanErr != nil {
			return nil, 0, scanErr
		}
		lines, lineErr := loadReceiptLines(ctx, r.db, tenantID, receipt.ID)
		if lineErr != nil {
			return nil, 0, lineErr
		}
		receipt.Lines = lines
		receipts = append(receipts, receipt)
	}
	return receipts, total, rows.Err()
}

const orderSelectSQL = `
	SELECT o.id::text, o.tenant_id::text, o.org_id::text, o.code,
	       o.supplier_id::text, COALESCE(p.name, ''), o.warehouse_id::text, COALESCE(w.name, ''),
	       o.order_date, o.currency, o.exchange_rate::text, o.status, o.price_includes_tax,
	       o.net_amount::text, o.tax_amount::text, o.total_amount::text,
	       o.base_net_amount::text, o.base_tax_amount::text, o.base_total_amount::text, o.remark,
	       o.created_by::text, o.updated_by::text, o.created_at, o.updated_at
	FROM erp.purchase_orders o
	LEFT JOIN erp.partners p ON p.tenant_id = o.tenant_id AND p.id = o.supplier_id
	LEFT JOIN erp.warehouses w ON w.tenant_id = o.tenant_id AND w.id = o.warehouse_id`

const receiptSelectSQL = `
	SELECT r.id::text, r.tenant_id::text, r.org_id::text, r.code,
	       r.order_id::text, o.code, COALESCE(p.name, ''), r.warehouse_id::text, COALESCE(w.name, ''),
	       r.receipt_date, r.status, r.price_includes_tax, r.exchange_rate::text,
	       r.net_amount::text, r.tax_amount::text, r.total_amount::text,
	       r.base_net_amount::text, r.base_tax_amount::text, r.base_total_amount::text,
	       r.remark, r.created_by::text, r.created_at,
	       COALESCE(i.code, ''), i.due_date
	FROM erp.purchase_receipts r
	JOIN erp.purchase_orders o ON o.tenant_id = r.tenant_id AND o.id = r.order_id
	LEFT JOIN erp.partners p ON p.tenant_id = o.tenant_id AND p.id = o.supplier_id
	LEFT JOIN erp.warehouses w ON w.tenant_id = r.tenant_id AND w.id = r.warehouse_id
	LEFT JOIN erp.finance_invoices i ON i.tenant_id = r.tenant_id
	  AND i.source_type = 'purchase_receipt' AND i.source_id = r.id AND i.invoice_type = 'payable'`

func insertLines(ctx context.Context, tx pgx.Tx, order *domain.Order) error {
	for _, line := range order.Lines {
		if _, err := tx.Exec(ctx, `
			INSERT INTO erp.purchase_order_lines (
				id, tenant_id, order_id, line_no, material_id, quantity, unit_price,
				tax_rate_id, tax_rate, amount, tax_amount, gross_amount,
				base_amount, base_tax_amount, base_gross_amount, received_qty
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
			line.ID, line.TenantID, order.ID, line.LineNo, line.MaterialID,
			line.Quantity.String(), line.UnitPrice.String(), nullableUUID(line.TaxRateID),
			line.TaxRate.String(), line.Amount.String(), line.TaxAmount.String(),
			line.GrossAmount.String(), line.BaseAmount.String(), line.BaseTaxAmount.String(),
			line.BaseGrossAmount.String(), line.ReceivedQty.String(),
		); err != nil {
			return fmt.Errorf("insert order line: %w", mapDBError(err))
		}
	}
	return nil
}

func loadOrderLines(ctx context.Context, q querier, tenantID, orderID string) ([]*domain.OrderLine, error) {
	rows, err := q.Query(ctx, `
		SELECT l.id::text, l.tenant_id::text, l.order_id::text, l.line_no,
		       l.material_id::text, COALESCE(m.name, ''), l.quantity::text,
		       l.unit_price::text, COALESCE(l.tax_rate_id::text, ''), l.tax_rate::text,
		       l.amount::text, l.tax_amount::text, l.gross_amount::text,
		       l.base_amount::text, l.base_tax_amount::text, l.base_gross_amount::text, l.received_qty::text
		FROM erp.purchase_order_lines l
		LEFT JOIN erp.materials m ON m.tenant_id = l.tenant_id AND m.id = l.material_id
		WHERE l.tenant_id = $1 AND l.order_id = $2
		ORDER BY l.line_no`, tenantID, orderID)
	if err != nil {
		return nil, fmt.Errorf("list order lines: %w", err)
	}
	defer rows.Close()

	lines := make([]*domain.OrderLine, 0)
	for rows.Next() {
		line, scanErr := scanOrderLine(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		lines = append(lines, line)
	}
	return lines, rows.Err()
}

func loadOrderLinesForUpdate(ctx context.Context, tx pgx.Tx, tenantID, orderID string) ([]*domain.OrderLine, error) {
	rows, err := tx.Query(ctx, `
		SELECT l.id::text, l.tenant_id::text, l.order_id::text, l.line_no,
		       l.material_id::text, COALESCE(m.name, ''), l.quantity::text,
		       l.unit_price::text, COALESCE(l.tax_rate_id::text, ''), l.tax_rate::text,
		       l.amount::text, l.tax_amount::text, l.gross_amount::text,
		       l.base_amount::text, l.base_tax_amount::text, l.base_gross_amount::text, l.received_qty::text
		FROM erp.purchase_order_lines l
		LEFT JOIN erp.materials m ON m.tenant_id = l.tenant_id AND m.id = l.material_id
		WHERE l.tenant_id = $1 AND l.order_id = $2
		ORDER BY l.line_no
		FOR UPDATE OF l`, tenantID, orderID)
	if err != nil {
		return nil, fmt.Errorf("lock order lines: %w", err)
	}
	defer rows.Close()

	lines := make([]*domain.OrderLine, 0)
	for rows.Next() {
		line, scanErr := scanOrderLine(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		lines = append(lines, line)
	}
	return lines, rows.Err()
}

const receiptLineSelectColumns = `
	rl.id::text, rl.tenant_id::text, rl.receipt_id::text, rl.order_line_id::text,
	rl.material_id::text, COALESCE(m.name, ''), rl.quantity::text,
	rl.unit_price::text, COALESCE(rl.tax_rate_id::text, ''), rl.tax_rate::text,
	rl.amount::text, rl.tax_amount::text, rl.gross_amount::text,
	rl.base_amount::text, rl.base_tax_amount::text, rl.base_gross_amount::text,
	rl.returned_qty::text, COALESCE(rl.batch_id::text, ''), rl.batch_no,
	rl.production_date, rl.expiry_date`

func loadReceiptLines(ctx context.Context, q querier, tenantID, receiptID string) ([]*domain.ReceiptLine, error) {
	rows, err := q.Query(ctx, `
		SELECT `+receiptLineSelectColumns+`
		FROM erp.purchase_receipt_lines rl
		LEFT JOIN erp.materials m ON m.tenant_id = rl.tenant_id AND m.id = rl.material_id
		WHERE rl.tenant_id = $1 AND rl.receipt_id = $2
		ORDER BY rl.id`, tenantID, receiptID)
	if err != nil {
		return nil, fmt.Errorf("list receipt lines: %w", err)
	}
	defer rows.Close()

	lines := make([]*domain.ReceiptLine, 0)
	for rows.Next() {
		line, scanErr := scanReceiptLine(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		lines = append(lines, line)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if err := loadReceiptLineSerials(ctx, q, tenantID, receiptID, lines); err != nil {
		return nil, err
	}
	return lines, nil
}

func loadReceiptLineSerials(
	ctx context.Context,
	q querier,
	tenantID, receiptID string,
	lines []*domain.ReceiptLine,
) error {
	if len(lines) == 0 {
		return nil
	}
	rows, err := q.Query(ctx, `
		SELECT line_id::text, serial_no
		FROM erp.inventory_serial_events
		WHERE tenant_id = $1 AND biz_id = $2 AND event_type = 'purchase_receipt'
		ORDER BY line_id, serial_seq, id`, tenantID, receiptID)
	if err != nil {
		return fmt.Errorf("list receipt line serials: %w", err)
	}
	defer rows.Close()

	byLine := make(map[string][]string, len(lines))
	for rows.Next() {
		var lineID, serialNo string
		if scanErr := rows.Scan(&lineID, &serialNo); scanErr != nil {
			return fmt.Errorf("scan receipt line serial: %w", scanErr)
		}
		byLine[lineID] = append(byLine[lineID], serialNo)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, line := range lines {
		if serials := byLine[line.ID]; len(serials) > 0 {
			line.Serials = serials
		}
	}
	return nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanOrderHeader(row rowScanner) (*domain.Order, error) {
	var order domain.Order
	var status string
	var exchangeRate, netAmount, taxAmount, totalAmount string
	var baseNet, baseTax, baseTotal string

	err := row.Scan(
		&order.ID, &order.TenantID, &order.OrgID, &order.Code,
		&order.SupplierID, &order.SupplierName, &order.WarehouseID, &order.WarehouseName,
		&order.OrderDate, &order.Currency, &exchangeRate, &status, &order.PriceIncludesTax,
		&netAmount, &taxAmount, &totalAmount, &baseNet, &baseTax, &baseTotal, &order.Remark,
		&order.CreatedBy, &order.UpdatedBy, &order.CreatedAt, &order.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan order: %w", err)
	}
	order.Status = domain.Status(status)
	order.ExchangeRate = decimal.RequireFromString(exchangeRate)
	order.NetAmount = decimal.RequireFromString(netAmount)
	order.TaxAmount = decimal.RequireFromString(taxAmount)
	order.TotalAmount = decimal.RequireFromString(totalAmount)
	order.BaseNetAmount = decimal.RequireFromString(baseNet)
	order.BaseTaxAmount = decimal.RequireFromString(baseTax)
	order.BaseTotalAmount = decimal.RequireFromString(baseTotal)
	return &order, nil
}

func scanOrderLine(row rowScanner) (*domain.OrderLine, error) {
	var line domain.OrderLine
	var quantity, unitPrice, taxRate, amount, taxAmount, grossAmount string
	var baseAmount, baseTax, baseGross, receivedQty string

	err := row.Scan(
		&line.ID, &line.TenantID, &line.OrderID, &line.LineNo,
		&line.MaterialID, &line.MaterialName, &quantity, &unitPrice,
		&line.TaxRateID, &taxRate, &amount, &taxAmount, &grossAmount,
		&baseAmount, &baseTax, &baseGross, &receivedQty,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan order line: %w", err)
	}
	line.Quantity = decimal.RequireFromString(quantity)
	line.UnitPrice = decimal.RequireFromString(unitPrice)
	line.TaxRate = decimal.RequireFromString(taxRate)
	line.Amount = decimal.RequireFromString(amount)
	line.TaxAmount = decimal.RequireFromString(taxAmount)
	line.GrossAmount = decimal.RequireFromString(grossAmount)
	line.BaseAmount = decimal.RequireFromString(baseAmount)
	line.BaseTaxAmount = decimal.RequireFromString(baseTax)
	line.BaseGrossAmount = decimal.RequireFromString(baseGross)
	line.ReceivedQty = decimal.RequireFromString(receivedQty)
	return &line, nil
}

func scanReceipt(row rowScanner) (*domain.Receipt, error) {
	var receipt domain.Receipt
	var payableDueDate sql.NullTime
	var exchangeRate, netAmount, taxAmount, totalAmount string
	var baseNet, baseTax, baseTotal string
	err := row.Scan(
		&receipt.ID, &receipt.TenantID, &receipt.OrgID, &receipt.Code,
		&receipt.OrderID, &receipt.OrderCode, &receipt.SupplierName,
		&receipt.WarehouseID, &receipt.WarehouseName, &receipt.ReceiptDate,
		&receipt.Status, &receipt.PriceIncludesTax, &exchangeRate,
		&netAmount, &taxAmount, &totalAmount, &baseNet, &baseTax, &baseTotal,
		&receipt.Remark, &receipt.CreatedBy, &receipt.CreatedAt,
		&receipt.PayableCode, &payableDueDate,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan receipt: %w", err)
	}
	receipt.ExchangeRate = decimal.RequireFromString(exchangeRate)
	receipt.NetAmount = decimal.RequireFromString(netAmount)
	receipt.TaxAmount = decimal.RequireFromString(taxAmount)
	receipt.GrossAmount = decimal.RequireFromString(totalAmount)
	receipt.BaseNetAmount = decimal.RequireFromString(baseNet)
	receipt.BaseTaxAmount = decimal.RequireFromString(baseTax)
	receipt.BaseTotalAmount = decimal.RequireFromString(baseTotal)
	if payableDueDate.Valid {
		receipt.PayableDueDate = payableDueDate.Time
	}
	return &receipt, nil
}

func scanReceiptLine(row rowScanner) (*domain.ReceiptLine, error) {
	var line domain.ReceiptLine
	var quantity, unitPrice, taxRate, amount, taxAmount, grossAmount string
	var baseAmount, baseTax, baseGross, returnedQty string
	var productionDate, expiryDate sql.NullTime
	err := row.Scan(
		&line.ID, &line.TenantID, &line.ReceiptID, &line.OrderLineID,
		&line.MaterialID, &line.MaterialName, &quantity, &unitPrice,
		&line.TaxRateID, &taxRate, &amount, &taxAmount, &grossAmount,
		&baseAmount, &baseTax, &baseGross, &returnedQty,
		&line.BatchID, &line.BatchNo, &productionDate, &expiryDate,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan receipt line: %w", err)
	}
	line.Quantity = decimal.RequireFromString(quantity)
	line.UnitPrice = decimal.RequireFromString(unitPrice)
	line.TaxRate = decimal.RequireFromString(taxRate)
	line.Amount = decimal.RequireFromString(amount)
	line.TaxAmount = decimal.RequireFromString(taxAmount)
	line.GrossAmount = decimal.RequireFromString(grossAmount)
	line.BaseAmount = decimal.RequireFromString(baseAmount)
	line.BaseTaxAmount = decimal.RequireFromString(baseTax)
	line.BaseGrossAmount = decimal.RequireFromString(baseGross)
	line.ReturnedQty = decimal.RequireFromString(returnedQty)
	line.ProductionDate = nullableTime(productionDate)
	line.ExpiryDate = nullableTime(expiryDate)
	return &line, nil
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func appendScope(where *string, args *[]any, alias string, filter scope.Filter) {
	if filter.DataScope == "all" {
		return
	}
	if filter.DataScope == "" {
		filter.DataScope = "self"
	}

	switch filter.DataScope {
	case "self":
		if filter.UserID == "" {
			*where += " AND 1 = 0"
			return
		}
		*args = append(*args, filter.UserID)
		*where += fmt.Sprintf(" AND %s.created_by = $%d", alias, len(*args))
	case "dept":
		if filter.OrgPath == "" {
			*where += " AND 1 = 0"
			return
		}
		*args = append(*args, filter.OrgPath)
		*where += fmt.Sprintf(
			" AND EXISTS (SELECT 1 FROM erp.organizations so WHERE so.tenant_id = %s.tenant_id AND so.id = %s.org_id AND (so.path = $%d OR so.path LIKE $%d || '/%%'))",
			alias, alias, len(*args), len(*args),
		)
	case "company":
		if filter.CompanyPath == "" {
			*where += " AND 1 = 0"
			return
		}
		*args = append(*args, filter.CompanyPath)
		*where += fmt.Sprintf(
			" AND EXISTS (SELECT 1 FROM erp.organizations so WHERE so.tenant_id = %s.tenant_id AND so.id = %s.org_id AND (so.path = $%d OR so.path LIKE $%d || '/%%'))",
			alias, alias, len(*args), len(*args),
		)
	default:
		if filter.UserID == "" {
			*where += " AND 1 = 0"
			return
		}
		*args = append(*args, filter.UserID)
		*where += fmt.Sprintf(" AND %s.created_by = $%d", alias, len(*args))
	}
}

func mapDBError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505", "23503":
			return domain.ErrConflict
		case "22P02", "23502", "22003", "23514":
			return domain.ErrInvalidInput
		}
	}
	return err
}

func nullableUUID(value string) any {
	if value == "" {
		return nil
	}
	return value
}
