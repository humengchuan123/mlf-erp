//go:build integration

package api_test

import (
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"testing"
	"time"
)

type stage4D1Result struct {
	status  int
	payload apiPayload
}

// TestStage4D1 exercises inventory transfers, stocktakes, sales-order
// reservations, and stock alerts. Each subtest creates its own warehouses and
// materials to keep balances, reservations, and alert state isolated.
func TestStage4D1(t *testing.T) {
	admin := newClient(t).login(
		env("TEST_ADMIN_USERNAME", "admin"),
		env("TEST_ADMIN_PASSWORD", "Admin@123456"),
	)
	demoDept := newClient(t).login("demo_dept", env("TEST_DEMO_PASSWORD", "Demo@123456"))
	stage4CDeactivateApprovalFlows(t, admin)

	now := time.Now().UTC()
	year := now.Year()
	month := int(now.Month())
	ensureTestYear(t, admin, year)
	stage4D1EnsureGLPeriodOpen(t, admin, year, month)
	stage4C2EnsurePeriodOpen(t, admin, year, month)
	defer func() {
		stage4C2EnsurePeriodOpen(t, admin, year, month)
		stage4D1EnsureGLPeriodOpen(t, admin, year, month)
	}()

	customer := findItem(listItems(admin, "/masterdata/partners?keyword=CUS-DEMO-001&page_size=20", http.StatusOK), "code", "CUS-DEMO-001")
	supplier := findItem(listItems(admin, "/masterdata/partners?keyword=SUP-DEMO-001&page_size=20", http.StatusOK), "code", "SUP-DEMO-001")
	unit := findItem(listItems(admin, "/masterdata/units?keyword=PCS&page_size=20", http.StatusOK), "code", "PCS")
	vat0 := findItem(listItems(admin, "/masterdata/tax-rates?keyword=VAT0&page_size=20", http.StatusOK), "code", "VAT0")
	if customer == nil || supplier == nil || unit == nil || vat0 == nil {
		t.Fatal("demo master data missing")
	}
	customerID := text(customer, "id")
	supplierID := text(supplier, "id")
	unitID := text(unit, "id")
	vat0ID := text(vat0, "id")

	t.Run("transfer success weighted average ledger and idempotency", func(t *testing.T) {
		fromID, _ := stage4D1Warehouse(t, admin, "4D1-TR-A")
		toID, _ := stage4D1Warehouse(t, admin, "4D1-TR-B")
		matID := stage4D1Material(t, admin, unitID, vat0ID, "4D1-TR-M")
		stage4D1Receive(t, admin, supplierID, fromID, matID, vat0ID, "10", "10.00", "4d1-transfer-source")
		stage4D1Receive(t, admin, supplierID, toID, matID, vat0ID, "5", "20.00", "4d1-transfer-dest")

		body := map[string]any{
			"transfer_date":     todayUTC(),
			"from_warehouse_id": fromID,
			"to_warehouse_id":   toID,
			"reason":            "rebalance stock",
			"remark":            "stage4d1 transfer",
			"lines": []map[string]any{
				{"material_id": matID, "quantity": "4", "remark": "move four"},
			},
		}
		key := stage4BUnique("4d1-transfer-key")
		transfer := stage4D1PostKey(t, admin, "/inventory/transfers", body, key, http.StatusCreated)
		transferID := text(transfer, "id")
		code := text(transfer, "code")
		if len(code) < 3 || code[:3] != "TR-" {
			t.Fatalf("transfer code = %q, want TR- prefix", code)
		}
		if text(transfer, "status") != "posted" || text(transfer, "org_id") == "" ||
			text(transfer, "from_warehouse_name") == "" || text(transfer, "to_warehouse_name") == "" {
			t.Fatalf("transfer header = %v", transfer)
		}
		lines, _ := transfer["lines"].([]any)
		if len(lines) != 1 {
			t.Fatalf("transfer lines = %d, want 1", len(lines))
		}
		line := lines[0].(map[string]any)
		if got := text(line, "unit_cost"); got != "10.000000" {
			t.Fatalf("transfer unit_cost = %s, want 10.000000", got)
		}
		if got := text(line, "amount"); got != "40.0000" {
			t.Fatalf("transfer amount = %s, want 40.0000", got)
		}

		stage4D1ExpectBalance(t, admin, fromID, matID, 6, 0, 6)
		dest := stage4D1ExpectBalance(t, admin, toID, matID, 9, 0, 9)
		if got := number(t, dest, "avg_cost"); !nearlyEqual(got, 140.0/9.0) {
			t.Fatalf("destination avg_cost = %v, want %v", got, 140.0/9.0)
		}
		if got := text(dest, "avg_cost"); got != "15.555556" {
			t.Fatalf("destination avg_cost string = %s, want 15.555556", got)
		}

		txns := stage4D1Transactions(t, admin, fromID, matID)
		outCount, inCount := 0, 0
		for _, txn := range txns {
			if text(txn, "biz_id") == transferID && text(txn, "biz_type") == "inventory_transfer" {
				if text(txn, "direction") == "out" {
					outCount++
					if !nearlyEqual(number(t, txn, "quantity"), 4) || !nearlyEqual(number(t, txn, "amount"), 40) {
						t.Fatalf("transfer out transaction = %v", txn)
					}
				}
			}
		}
		for _, txn := range stage4D1Transactions(t, admin, toID, matID) {
			if text(txn, "biz_id") == transferID && text(txn, "biz_type") == "inventory_transfer" {
				if text(txn, "direction") == "in" {
					inCount++
					if !nearlyEqual(number(t, txn, "quantity"), 4) || !nearlyEqual(number(t, txn, "amount"), 40) {
						t.Fatalf("transfer in transaction = %v", txn)
					}
				}
			}
		}
		if outCount != 1 || inCount != 1 {
			t.Fatalf("transfer transactions out=%d in=%d, want 1/1", outCount, inCount)
		}
		if voucher := stage4D1VoucherBySource(t, admin, "inventory_transfer", code); voucher != nil {
			t.Fatalf("transfer unexpectedly posted GL voucher: %v", voucher)
		}

		detail := admin.mustGet("/inventory/transfers/"+transferID, http.StatusOK)
		if text(detail, "code") != code || len(detail["lines"].([]any)) != 1 {
			t.Fatalf("transfer detail = %v", detail)
		}
		byWarehouse := listItems(admin, "/inventory/transfers?warehouse_id="+toID+"&page_size=50", http.StatusOK)
		if findItem(byWarehouse, "id", transferID) == nil {
			t.Fatalf("transfer %s not found by destination warehouse filter", transferID)
		}
		byMaterial := listItems(admin, "/inventory/transfers?material_id="+matID+"&page_size=50", http.StatusOK)
		if findItem(byMaterial, "id", transferID) == nil {
			t.Fatalf("transfer %s not found by material filter", transferID)
		}

		replay := stage4D1PostKey(t, admin, "/inventory/transfers", body, key, http.StatusCreated)
		if text(replay, "id") != transferID || text(replay, "code") != code {
			t.Fatalf("transfer replay = %v, want id=%s code=%s", replay, transferID, code)
		}
		conflictBody := map[string]any{
			"transfer_date":     todayUTC(),
			"from_warehouse_id": fromID,
			"to_warehouse_id":   toID,
			"reason":            "rebalance stock",
			"lines":             []map[string]any{{"material_id": matID, "quantity": "1"}},
		}
		status, conflict := admin.postWithHeaders("/inventory/transfers", conflictBody, map[string]string{"Idempotency-Key": key})
		if status != http.StatusConflict || conflict.Code != "IDEMPOTENCY_CONFLICT" {
			t.Fatalf("transfer idempotency conflict = %d/%q, want 409 IDEMPOTENCY_CONFLICT", status, conflict.Code)
		}
		stage4D1ExpectBalance(t, admin, fromID, matID, 6, 0, 6)
		stage4D1ExpectBalance(t, admin, toID, matID, 9, 0, 9)
	})

	t.Run("transfer validation atomicity and reserved stock", func(t *testing.T) {
		fromID, _ := stage4D1Warehouse(t, admin, "4D1-TV-A")
		toID, _ := stage4D1Warehouse(t, admin, "4D1-TV-B")
		matID := stage4D1Material(t, admin, unitID, vat0ID, "4D1-TV-M")
		stage4D1Receive(t, admin, supplierID, fromID, matID, vat0ID, "10", "12.00", "4d1-validation-stock")
		eastWarehouse := findItem(listItems(admin, "/masterdata/warehouses?keyword=WH-EAST&page_size=20", http.StatusOK), "code", "WH-EAST")
		if eastWarehouse == nil {
			t.Fatal("demo warehouse WH-EAST not found")
		}
		eastID := text(eastWarehouse, "id")
		eastMaterial := findItem(listItems(admin, "/masterdata/materials?keyword=MAT-DEMO-011&page_size=20", http.StatusOK), "code", "MAT-DEMO-011")
		if eastMaterial == nil {
			t.Fatal("demo material MAT-DEMO-011 not found")
		}
		eastMaterialID := text(eastMaterial, "id")

		validBody := map[string]any{
			"transfer_date":     todayUTC(),
			"from_warehouse_id": fromID,
			"to_warehouse_id":   toID,
			"reason":            "validation",
			"lines":             []map[string]any{{"material_id": matID, "quantity": "2"}},
		}
		same := stage4D1CloneMap(validBody)
		same["to_warehouse_id"] = fromID
		admin.expectError(http.MethodPost, "/inventory/transfers", same, http.StatusBadRequest, "TRANSFER_INVALID")

		missingReason := stage4D1CloneMap(validBody)
		missingReason["reason"] = "   "
		admin.expectError(http.MethodPost, "/inventory/transfers", missingReason, http.StatusBadRequest, "REASON_REQUIRED")

		future := stage4D1CloneMap(validBody)
		future["transfer_date"] = time.Now().UTC().AddDate(0, 0, 1).Format("2006-01-02")
		admin.expectError(http.MethodPost, "/inventory/transfers", future, http.StatusBadRequest, "BAD_REQUEST")

		duplicate := stage4D1CloneMap(validBody)
		duplicate["lines"] = []map[string]any{
			{"material_id": matID, "quantity": "1"},
			{"material_id": matID, "quantity": "1"},
		}
		admin.expectError(http.MethodPost, "/inventory/transfers", duplicate, http.StatusBadRequest, "TRANSFER_INVALID")

		zero := stage4D1CloneMap(validBody)
		zero["lines"] = []map[string]any{{"material_id": matID, "quantity": "0"}}
		admin.expectError(http.MethodPost, "/inventory/transfers", zero, http.StatusBadRequest, "TRANSFER_INVALID")

		crossOrg := stage4D1CloneMap(validBody)
		crossOrg["to_warehouse_id"] = eastID
		admin.expectError(http.MethodPost, "/inventory/transfers", crossOrg, http.StatusBadRequest, "CROSS_ORG_TRANSFER")

		crossOrgMaterial := stage4D1CloneMap(validBody)
		crossOrgMaterial["lines"] = []map[string]any{{"material_id": eastMaterialID, "quantity": "1"}}
		admin.expectError(http.MethodPost, "/inventory/transfers", crossOrgMaterial, http.StatusNotFound, "NOT_FOUND")

		tooMuch := stage4D1CloneMap(validBody)
		tooMuch["lines"] = []map[string]any{{"material_id": matID, "quantity": "11"}}
		admin.expectError(http.MethodPost, "/inventory/transfers", tooMuch, http.StatusConflict, "INSUFFICIENT_STOCK")
		stage4D1ExpectBalance(t, admin, fromID, matID, 10, 0, 10)
		if toBalance := stage4D1BalanceMaybe(t, admin, toID, matID); toBalance != nil {
			t.Fatalf("failed transfer left destination balance: %v", toBalance)
		}
		if txns := stage4D1Transactions(t, admin, fromID, matID); len(txns) != 1 {
			t.Fatalf("failed transfers changed ledger length: %d, want 1 receipt row", len(txns))
		}

		orderID, lineID, _ := stage4D1ApprovedOrder(t, admin, customerID, fromID, matID, vat0ID, "7", "20.00", "4d1-validation-reserve")
		reservation := stage4D1PostKey(t, admin, "/inventory/reservations", map[string]any{"order_id": orderID}, stage4BUnique("4d1-res-key"), http.StatusCreated)
		reservationID := text(reservation, "id")
		stage4D1ExpectBalance(t, admin, fromID, matID, 10, 7, 3)
		reservedBody := stage4D1CloneMap(validBody)
		reservedBody["lines"] = []map[string]any{{"material_id": matID, "quantity": "4"}}
		admin.expectError(http.MethodPost, "/inventory/transfers", reservedBody, http.StatusConflict, "INSUFFICIENT_STOCK")
		stage4D1ExpectBalance(t, admin, fromID, matID, 10, 7, 3)

		released := stage4D1PostKey(t, admin, "/inventory/reservations/"+reservationID+"/release", nil, stage4BUnique("4d1-rel-key"), http.StatusOK)
		if text(released, "status") != "released" {
			t.Fatalf("release status = %q, want released", text(released, "status"))
		}
		stage4D1ExpectBalance(t, admin, fromID, matID, 10, 0, 10)
		ok := stage4D1PostKey(t, admin, "/inventory/transfers", map[string]any{
			"transfer_date":     todayUTC(),
			"from_warehouse_id": fromID,
			"to_warehouse_id":   toID,
			"reason":            "validation after release",
			"lines":             []map[string]any{{"material_id": matID, "quantity": "2"}},
		}, stage4BUnique("4d1-tr-ok-key"), http.StatusCreated)
		if text(ok, "code") == "" {
			t.Fatalf("transfer after release = %v", ok)
		}
		_ = lineID
	})

	t.Run("stocktake freeze post GL and cancel", func(t *testing.T) {
		whID, _ := stage4D1Warehouse(t, admin, "4D1-ST-WH")
		otherID, _ := stage4D1Warehouse(t, admin, "4D1-ST-OTHER")
		matGain := stage4D1Material(t, admin, unitID, vat0ID, "4D1-ST-GAIN")
		matLoss := stage4D1Material(t, admin, unitID, vat0ID, "4D1-ST-LOSS")
		stage4D1Receive(t, admin, supplierID, whID, matGain, vat0ID, "10", "10.00", "4d1-stocktake-gain")
		stage4D1Receive(t, admin, supplierID, whID, matLoss, vat0ID, "10", "20.00", "4d1-stocktake-loss")
		stage4D1Receive(t, admin, supplierID, otherID, matGain, vat0ID, "5", "10.00", "4d1-stocktake-other")

		reconBefore := stage4CReconciliation(t, admin)
		stocktake := stage4D1PostKey(t, admin, "/inventory/stocktakes", map[string]any{
			"warehouse_id":   whID,
			"stocktake_date": todayUTC(),
			"remark":         "cycle count",
		}, stage4BUnique("4d1-st-create"), http.StatusCreated)
		stocktakeID := text(stocktake, "id")
		if text(stocktake, "status") != "counting" || text(stocktake, "warehouse_name") == "" {
			t.Fatalf("created stocktake = %v", stocktake)
		}
		lines, _ := stocktake["lines"].([]any)
		if len(lines) != 2 {
			t.Fatalf("stocktake snapshot lines = %d, want 2", len(lines))
		}
		for _, raw := range lines {
			line := raw.(map[string]any)
			if text(line, "system_qty") != "10.000000" || text(line, "counted_qty") != "10.000000" ||
				text(line, "diff_qty") != "0.000000" || text(line, "diff_amount") != "0.0000" {
				t.Fatalf("stocktake snapshot line = %v", line)
			}
		}
		admin.expectError(http.MethodPost, "/inventory/stocktakes", map[string]any{
			"warehouse_id":   whID,
			"stocktake_date": todayUTC(),
		}, http.StatusConflict, "STOCKTAKE_IN_PROGRESS")

		frozenShipOrder, frozenShipLine, _ := stage4D1ApprovedOrder(t, admin, customerID, whID, matGain, vat0ID, "1", "30.00", "4d1-frozen-ship")
		admin.expectError(http.MethodPost, "/sales/orders/"+frozenShipOrder+"/ship", stage4D1ShipBody(frozenShipLine, "1"), http.StatusConflict, "WAREHOUSE_FROZEN")

		frozenReserveOrder, _, _ := stage4D1ApprovedOrder(t, admin, customerID, whID, matGain, vat0ID, "1", "30.00", "4d1-frozen-reserve")
		admin.expectError(http.MethodPost, "/inventory/reservations", map[string]any{"order_id": frozenReserveOrder}, http.StatusConflict, "WAREHOUSE_FROZEN")

		admin.expectError(http.MethodPost, "/inventory/transfers", map[string]any{
			"transfer_date":     todayUTC(),
			"from_warehouse_id": otherID,
			"to_warehouse_id":   whID,
			"reason":            "frozen destination",
			"lines":             []map[string]any{{"material_id": matGain, "quantity": "1"}},
		}, http.StatusConflict, "WAREHOUSE_FROZEN")
		admin.expectError(http.MethodPost, "/inventory/transfers", map[string]any{
			"transfer_date":     todayUTC(),
			"from_warehouse_id": whID,
			"to_warehouse_id":   otherID,
			"reason":            "frozen source",
			"lines":             []map[string]any{{"material_id": matGain, "quantity": "1"}},
		}, http.StatusConflict, "WAREHOUSE_FROZEN")

		admin.expectError(http.MethodPost, "/inventory/cost-adjustments", map[string]any{
			"adjustment_date": todayUTC(),
			"reason":          "frozen cost",
			"lines": []map[string]any{{
				"warehouse_id": whID, "material_id": matGain, "new_avg_cost": "11",
			}},
		}, http.StatusConflict, "WAREHOUSE_FROZEN")

		purchaseOrderID, purchaseLineID := stage4D1ApprovedPurchaseOrder(t, admin, supplierID, whID, matGain, vat0ID, "2", "10.00", "4d1-frozen-receive")
		admin.expectError(http.MethodPost, "/purchase/orders/"+purchaseOrderID+"/receive", map[string]any{
			"receipt_date": todayUTC(),
			"lines":        []map[string]any{{"order_line_id": purchaseLineID, "quantity": "2"}},
		}, http.StatusConflict, "WAREHOUSE_FROZEN")

		// Other warehouses are not frozen.
		otherPurchaseID, otherPurchaseLineID := stage4D1ApprovedPurchaseOrder(t, admin, supplierID, otherID, matGain, vat0ID, "1", "10.00", "4d1-unfrozen-receive")
		admin.mustPost("/purchase/orders/"+otherPurchaseID+"/receive", map[string]any{
			"receipt_date": todayUTC(),
			"lines":        []map[string]any{{"order_line_id": otherPurchaseLineID, "quantity": "1"}},
		}, http.StatusCreated)

		posted := stage4D1PostKey(t, admin, "/inventory/stocktakes/"+stocktakeID+"/post", map[string]any{
			"lines": []map[string]any{
				{"material_id": matGain, "counted_qty": "15"},
				{"material_id": matLoss, "counted_qty": "8"},
			},
		}, stage4BUnique("4d1-st-post"), http.StatusOK)
		if text(posted, "status") != "posted" || text(posted, "voucher_code") == "" {
			t.Fatalf("posted stocktake = %v", posted)
		}
		if text(posted, "gain_amount") != "50.0000" || text(posted, "loss_amount") != "40.0000" {
			t.Fatalf("stocktake gain/loss = %s/%s, want 50.0000/40.0000", text(posted, "gain_amount"), text(posted, "loss_amount"))
		}
		if text(posted, "posted_by") == "" || posted["posted_at"] == nil {
			t.Fatalf("stocktake posting metadata missing: %v", posted)
		}
		postedLines, _ := posted["lines"].([]any)
		for _, raw := range postedLines {
			line := raw.(map[string]any)
			switch text(line, "material_id") {
			case matGain:
				if text(line, "counted_qty") != "15.000000" || text(line, "diff_qty") != "5.000000" || text(line, "diff_amount") != "50.0000" {
					t.Fatalf("gain line = %v", line)
				}
			case matLoss:
				if text(line, "counted_qty") != "8.000000" || text(line, "diff_qty") != "-2.000000" || text(line, "diff_amount") != "-40.0000" {
					t.Fatalf("loss line = %v", line)
				}
			}
		}
		stage4D1ExpectBalance(t, admin, whID, matGain, 15, 0, 15)
		stage4D1ExpectBalance(t, admin, whID, matLoss, 8, 0, 8)
		if got := number(t, stage4D1BalanceMaybe(t, admin, whID, matGain), "avg_cost"); !nearlyEqual(got, 10) {
			t.Fatalf("gain material avg_cost = %v, want 10", got)
		}
		if got := number(t, stage4D1BalanceMaybe(t, admin, whID, matLoss), "avg_cost"); !nearlyEqual(got, 20) {
			t.Fatalf("loss material avg_cost = %v, want 20", got)
		}

		stocktakeTxnCount := 0
		for _, txn := range stage4D1Transactions(t, admin, whID, matGain) {
			if text(txn, "biz_id") == stocktakeID && text(txn, "biz_type") == "stocktake_gain" {
				stocktakeTxnCount++
				if text(txn, "direction") != "in" || !nearlyEqual(number(t, txn, "quantity"), 5) || !nearlyEqual(number(t, txn, "amount"), 50) {
					t.Fatalf("stocktake gain transaction = %v", txn)
				}
			}
		}
		if stocktakeTxnCount != 1 {
			t.Fatalf("stocktake gain transaction count = %d, want 1", stocktakeTxnCount)
		}
		lossTxnCount := 0
		for _, txn := range stage4D1Transactions(t, admin, whID, matLoss) {
			if text(txn, "biz_id") == stocktakeID && text(txn, "biz_type") == "stocktake_loss" {
				lossTxnCount++
				if text(txn, "direction") != "out" || !nearlyEqual(number(t, txn, "quantity"), 2) || !nearlyEqual(number(t, txn, "amount"), 40) {
					t.Fatalf("stocktake loss transaction = %v", txn)
				}
			}
		}
		if lossTxnCount != 1 {
			t.Fatalf("stocktake loss transaction count = %d, want 1", lossTxnCount)
		}

		voucher := stage4D1VoucherBySource(t, admin, "stocktake", text(posted, "code"))
		if voucher == nil {
			t.Fatalf("stocktake voucher for %s not found", text(posted, "code"))
		}
		if text(voucher, "id") == "" || text(voucher, "voucher_type") != "stocktake" ||
			text(voucher, "source_id") != stocktakeID || text(voucher, "source_code") != text(posted, "code") ||
			text(voucher, "code") != text(posted, "voucher_code") || text(voucher, "status") != "posted" {
			t.Fatalf("stocktake voucher header = %v", voucher)
		}
		detailVoucher := admin.mustGet("/finance/vouchers/"+text(voucher, "id"), http.StatusOK)
		voucherLines, _ := detailVoucher["lines"].([]any)
		totals := stage4D1VoucherAccountTotals(t, voucherLines)
		if !nearlyEqual(totals.accounts["1405"].debit, 50) || !nearlyEqual(totals.accounts["1405"].credit, 40) ||
			!nearlyEqual(totals.accounts["6402"].debit, 40) || !nearlyEqual(totals.accounts["6402"].credit, 50) {
			t.Fatalf("stocktake voucher account totals = %+v", totals)
		}
		if !nearlyEqual(totals.totalDebit, 90) || !nearlyEqual(totals.totalCredit, 90) {
			t.Fatalf("stocktake voucher debit/credit = %v/%v, want 90/90", totals.totalDebit, totals.totalCredit)
		}
		reconAfter := stage4CReconciliation(t, admin)
		if !nearlyEqual(number(t, reconAfter, "difference"), number(t, reconBefore, "difference")) {
			t.Fatalf("reconciliation difference changed from %v to %v after stocktake",
				number(t, reconBefore, "difference"), number(t, reconAfter, "difference"))
		}
		if errorsCount, _ := reconAfter["negative_balances"].(float64); errorsCount != 0 {
			t.Fatalf("reconciliation negative_balances = %v, want 0", errorsCount)
		}

		admin.expectError(http.MethodPost, "/inventory/stocktakes/"+stocktakeID+"/post", map[string]any{}, http.StatusConflict, "INVALID_STATUS")
		admin.expectError(http.MethodPost, "/inventory/stocktakes/"+stocktakeID+"/cancel", nil, http.StatusConflict, "INVALID_STATUS")

		// Freeze is lifted after posting.
		admin.mustPost("/inventory/transfers", map[string]any{
			"transfer_date":     todayUTC(),
			"from_warehouse_id": otherID,
			"to_warehouse_id":   whID,
			"reason":            "after stocktake",
			"lines":             []map[string]any{{"material_id": matGain, "quantity": "1"}},
		}, http.StatusCreated)

		zero := stage4D1PostKey(t, admin, "/inventory/stocktakes", map[string]any{
			"warehouse_id":   whID,
			"stocktake_date": todayUTC(),
			"remark":         "no variance",
		}, stage4BUnique("4d1-st-zero"), http.StatusCreated)
		zeroID := text(zero, "id")
		zeroPosted := stage4D1PostKey(t, admin, "/inventory/stocktakes/"+zeroID+"/post", map[string]any{"lines": []map[string]any{}}, stage4BUnique("4d1-st-zero-post"), http.StatusOK)
		if text(zeroPosted, "status") != "posted" || text(zeroPosted, "voucher_code") != "" ||
			text(zeroPosted, "gain_amount") != "0.0000" || text(zeroPosted, "loss_amount") != "0.0000" {
			t.Fatalf("zero-diff stocktake = %v", zeroPosted)
		}
		if voucher := stage4D1VoucherBySource(t, admin, "stocktake", text(zeroPosted, "code")); voucher != nil {
			t.Fatalf("zero-diff stocktake unexpectedly posted voucher: %v", voucher)
		}

		toCancel := stage4D1PostKey(t, admin, "/inventory/stocktakes", map[string]any{
			"warehouse_id":   whID,
			"stocktake_date": todayUTC(),
		}, stage4BUnique("4d1-st-cancel"), http.StatusCreated)
		cancelID := text(toCancel, "id")
		admin.expectError(http.MethodPost, "/inventory/transfers", map[string]any{
			"transfer_date":     todayUTC(),
			"from_warehouse_id": otherID,
			"to_warehouse_id":   whID,
			"reason":            "still frozen",
			"lines":             []map[string]any{{"material_id": matGain, "quantity": "1"}},
		}, http.StatusConflict, "WAREHOUSE_FROZEN")
		cancelled := admin.mustPost("/inventory/stocktakes/"+cancelID+"/cancel", nil, http.StatusOK)
		if text(cancelled, "status") != "cancelled" || text(cancelled, "cancelled_by") == "" || cancelled["cancelled_at"] == nil {
			t.Fatalf("cancelled stocktake = %v", cancelled)
		}
		admin.expectError(http.MethodPost, "/inventory/stocktakes/"+cancelID+"/cancel", nil, http.StatusConflict, "INVALID_STATUS")
		admin.mustPost("/inventory/transfers", map[string]any{
			"transfer_date":     todayUTC(),
			"from_warehouse_id": otherID,
			"to_warehouse_id":   whID,
			"reason":            "after cancel",
			"lines":             []map[string]any{{"material_id": matGain, "quantity": "1"}},
		}, http.StatusCreated)
	})

	t.Run("stocktake validation rollback and closed periods", func(t *testing.T) {
		emptyWh, _ := stage4D1Warehouse(t, admin, "4D1-SE-EMPTY")
		admin.expectError(http.MethodPost, "/inventory/stocktakes", map[string]any{
			"warehouse_id":   emptyWh,
			"stocktake_date": todayUTC(),
		}, http.StatusBadRequest, "STOCKTAKE_INVALID")

		whID, _ := stage4D1Warehouse(t, admin, "4D1-SE-WH")
		matID := stage4D1Material(t, admin, unitID, vat0ID, "4D1-SE-M")
		stage4D1Receive(t, admin, supplierID, whID, matID, vat0ID, "10", "10.00", "4d1-stocktake-errors-stock")
		unknownMat := "11111111-1111-4111-8111-111111111111"

		stocktake := stage4D1PostKey(t, admin, "/inventory/stocktakes", map[string]any{
			"warehouse_id":   whID,
			"stocktake_date": todayUTC(),
		}, stage4BUnique("4d1-se-st"), http.StatusCreated)
		stocktakeID := text(stocktake, "id")
		admin.expectError(http.MethodPost, "/inventory/stocktakes/"+stocktakeID+"/post", map[string]any{
			"lines": []map[string]any{{"material_id": unknownMat, "counted_qty": "1"}},
		}, http.StatusBadRequest, "STOCKTAKE_INVALID")
		admin.expectError(http.MethodPost, "/inventory/stocktakes/"+stocktakeID+"/post", map[string]any{
			"lines": []map[string]any{
				{"material_id": matID, "counted_qty": "1"},
				{"material_id": matID, "counted_qty": "2"},
			},
		}, http.StatusBadRequest, "STOCKTAKE_INVALID")
		admin.expectError(http.MethodPost, "/inventory/stocktakes/"+stocktakeID+"/post", map[string]any{
			"lines": []map[string]any{{"material_id": matID, "counted_qty": "-1"}},
		}, http.StatusBadRequest, "STOCKTAKE_INVALID")
		admin.expectError(http.MethodPost, "/inventory/stocktakes/"+stocktakeID+"/post", map[string]any{
			"lines": []map[string]any{{"material_id": matID, "counted_qty": "1.1234567"}},
		}, http.StatusBadRequest, "STOCKTAKE_INVALID")
		stillCounting := admin.mustGet("/inventory/stocktakes/"+stocktakeID, http.StatusOK)
		if text(stillCounting, "status") != "counting" || text(stillCounting, "voucher_code") != "" {
			t.Fatalf("stocktake after failed post = %v", stillCounting)
		}
		stage4D1ExpectBalance(t, admin, whID, matID, 10, 0, 10)
		for _, txn := range stage4D1Transactions(t, admin, whID, matID) {
			if text(txn, "biz_id") == stocktakeID {
				t.Fatalf("failed stocktake post left transaction: %v", txn)
			}
		}
		cancelled := admin.mustPost("/inventory/stocktakes/"+stocktakeID+"/cancel", nil, http.StatusOK)
		if text(cancelled, "status") != "cancelled" {
			t.Fatalf("cancel stocktake = %v", cancelled)
		}

		// A loss larger than available stock (because of a reservation) is rejected.
		orderID, _, _ := stage4D1ApprovedOrder(t, admin, customerID, whID, matID, vat0ID, "8", "20.00", "4d1-se-reserve")
		reservation := stage4D1PostKey(t, admin, "/inventory/reservations", map[string]any{"order_id": orderID}, stage4BUnique("4d1-se-res"), http.StatusCreated)
		reservationID := text(reservation, "id")
		stage4D1ExpectBalance(t, admin, whID, matID, 10, 8, 2)
		reservedStocktake := stage4D1PostKey(t, admin, "/inventory/stocktakes", map[string]any{
			"warehouse_id":   whID,
			"stocktake_date": todayUTC(),
		}, stage4BUnique("4d1-se-st2"), http.StatusCreated)
		reservedStocktakeID := text(reservedStocktake, "id")
		admin.expectError(http.MethodPost, "/inventory/stocktakes/"+reservedStocktakeID+"/post", map[string]any{
			"lines": []map[string]any{{"material_id": matID, "counted_qty": "5"}},
		}, http.StatusConflict, "INSUFFICIENT_STOCK")
		stage4D1ExpectBalance(t, admin, whID, matID, 10, 8, 2)
		admin.mustPost("/inventory/stocktakes/"+reservedStocktakeID+"/cancel", nil, http.StatusOK)
		stage4D1PostKey(t, admin, "/inventory/reservations/"+reservationID+"/release", nil, stage4BUnique("4d1-se-rel"), http.StatusOK)
		stage4D1ExpectBalance(t, admin, whID, matID, 10, 0, 10)

		// Closed cost period rejects transfer and stocktake creation.
		stage4C2Close(t, admin, year, month)
		reopenedCost := false
		defer func() {
			if !reopenedCost {
				stage4C2EnsurePeriodOpen(t, admin, year, month)
			}
		}()
		admin.expectError(http.MethodPost, "/inventory/transfers", map[string]any{
			"transfer_date":     todayUTC(),
			"from_warehouse_id": whID,
			"to_warehouse_id":   emptyWh,
			"reason":            "closed cost period",
			"lines":             []map[string]any{{"material_id": matID, "quantity": "1"}},
		}, http.StatusConflict, "COST_PERIOD_CLOSED")
		admin.expectError(http.MethodPost, "/inventory/stocktakes", map[string]any{
			"warehouse_id":   whID,
			"stocktake_date": todayUTC(),
		}, http.StatusConflict, "COST_PERIOD_CLOSED")
		stage4C2EnsurePeriodOpen(t, admin, year, month)
		reopenedCost = true

		// Closed GL period rolls back stocktake posting and keeps it counting.
		glStocktake := stage4D1PostKey(t, admin, "/inventory/stocktakes", map[string]any{
			"warehouse_id":   whID,
			"stocktake_date": todayUTC(),
		}, stage4BUnique("4d1-se-gl"), http.StatusCreated)
		glStocktakeID := text(glStocktake, "id")
		period := stage4D1GLPeriod(t, admin, year, month)
		periodID := text(period, "id")
		admin.mustPost("/finance/periods/"+periodID+"/close", nil, http.StatusOK)
		reopenedGL := false
		defer func() {
			if !reopenedGL {
				_, _ = admin.post("/finance/periods/"+periodID+"/reopen", nil)
			}
		}()
		admin.expectError(http.MethodPost, "/inventory/stocktakes/"+glStocktakeID+"/post", map[string]any{
			"lines": []map[string]any{{"material_id": matID, "counted_qty": "12"}},
		}, http.StatusConflict, "PERIOD_CLOSED")
		afterFailedPost := admin.mustGet("/inventory/stocktakes/"+glStocktakeID, http.StatusOK)
		if text(afterFailedPost, "status") != "counting" || text(afterFailedPost, "voucher_code") != "" {
			t.Fatalf("stocktake after closed GL post = %v", afterFailedPost)
		}
		stage4D1ExpectBalance(t, admin, whID, matID, 10, 0, 10)
		admin.mustPost("/finance/periods/"+periodID+"/reopen", nil, http.StatusOK)
		reopenedGL = true
		posted := stage4D1PostKey(t, admin, "/inventory/stocktakes/"+glStocktakeID+"/post", map[string]any{
			"lines": []map[string]any{{"material_id": matID, "counted_qty": "12"}},
		}, stage4BUnique("4d1-se-gl-post"), http.StatusOK)
		if text(posted, "status") != "posted" || text(posted, "voucher_code") == "" {
			t.Fatalf("stocktake posted after GL reopen = %v", posted)
		}
		stage4D1ExpectBalance(t, admin, whID, matID, 12, 0, 12)
	})

	t.Run("stocktake freeze blocks sales and purchase returns", func(t *testing.T) {
		whID, _ := stage4D1Warehouse(t, admin, "4D1-FR-WH")
		matID := stage4D1Material(t, admin, unitID, vat0ID, "4D1-FR-M")
		receiptID, receiptLineID := stage4D1Receive(t, admin, supplierID, whID, matID, vat0ID, "10", "10.00", "4d1-freeze-returns-stock")
		orderID, orderLineID, _ := stage4D1ApprovedOrder(t, admin, customerID, whID, matID, vat0ID, "2", "20.00", "4d1-freeze-returns-ship")
		shipment := admin.mustPost("/sales/orders/"+orderID+"/ship", stage4D1ShipBody(orderLineID, "2"), http.StatusCreated)
		shipmentID := text(shipment, "id")
		shipmentLines, _ := shipment["lines"].([]any)
		if len(shipmentLines) != 1 {
			t.Fatalf("shipment lines = %d, want 1", len(shipmentLines))
		}
		shipmentLineID := text(shipmentLines[0].(map[string]any), "id")
		stage4D1ExpectBalance(t, admin, whID, matID, 8, 0, 8)
		ledgerBefore := len(stage4D1Transactions(t, admin, whID, matID))

		stocktake := stage4D1PostKey(t, admin, "/inventory/stocktakes", map[string]any{
			"warehouse_id":   whID,
			"stocktake_date": todayUTC(),
		}, stage4BUnique("4d1-fr-st"), http.StatusCreated)
		stocktakeID := text(stocktake, "id")
		admin.expectError(http.MethodPost, "/sales/shipments/"+shipmentID+"/returns", map[string]any{
			"return_date": todayUTC(),
			"reason":      "frozen sales return",
			"lines":       []map[string]any{{"shipment_line_id": shipmentLineID, "quantity": "1"}},
		}, http.StatusConflict, "WAREHOUSE_FROZEN")
		admin.expectError(http.MethodPost, "/purchase/receipts/"+receiptID+"/returns", map[string]any{
			"return_date": todayUTC(),
			"reason":      "frozen purchase return",
			"lines":       []map[string]any{{"receipt_line_id": receiptLineID, "quantity": "1"}},
		}, http.StatusConflict, "WAREHOUSE_FROZEN")
		stage4D1ExpectBalance(t, admin, whID, matID, 8, 0, 8)
		if ledgerAfter := len(stage4D1Transactions(t, admin, whID, matID)); ledgerAfter != ledgerBefore {
			t.Fatalf("inventory transactions after frozen returns = %d, want %d", ledgerAfter, ledgerBefore)
		}
		admin.mustPost("/inventory/stocktakes/"+stocktakeID+"/cancel", nil, http.StatusOK)
	})

	t.Run("reservation lifecycle blocks oversell and consumes on shipment", func(t *testing.T) {
		whID, _ := stage4D1Warehouse(t, admin, "4D1-RS-WH")
		matID := stage4D1Material(t, admin, unitID, vat0ID, "4D1-RS-M")
		stage4D1Receive(t, admin, supplierID, whID, matID, vat0ID, "10", "10.00", "4d1-reservation-stock")

		orderA, lineA, _ := stage4D1ApprovedOrder(t, admin, customerID, whID, matID, vat0ID, "6", "20.00", "4d1-res-order-a")
		reservationKey := stage4BUnique("4d1-res-a")
		reservation := stage4D1PostKey(t, admin, "/inventory/reservations", map[string]any{"order_id": orderA}, reservationKey, http.StatusCreated)
		reservationID := text(reservation, "id")
		if text(reservation, "status") != "active" || text(reservation, "warehouse_id") != whID || text(reservation, "order_id") != orderA {
			t.Fatalf("reservation = %v", reservation)
		}
		if code := text(reservation, "code"); len(code) < 3 || code[:3] != "RS-" {
			t.Fatalf("reservation code = %q, want RS- prefix", code)
		}
		resLines, _ := reservation["lines"].([]any)
		if len(resLines) != 1 {
			t.Fatalf("reservation lines = %d, want 1", len(resLines))
		}
		resLine := resLines[0].(map[string]any)
		if text(resLine, "quantity") != "6.000000" || text(resLine, "remaining_qty") != "6.000000" ||
			text(resLine, "consumed_qty") != "0.000000" || text(resLine, "released_qty") != "0.000000" {
			t.Fatalf("reservation line = %v", resLine)
		}
		stage4D1ExpectBalance(t, admin, whID, matID, 10, 6, 4)
		replayReservation := stage4D1PostKey(t, admin, "/inventory/reservations", map[string]any{"order_id": orderA}, reservationKey, http.StatusCreated)
		if text(replayReservation, "id") != reservationID {
			t.Fatalf("reservation replay id = %s, want %s", text(replayReservation, "id"), reservationID)
		}
		conflictStatus, conflictPayload := admin.postWithHeaders(
			"/inventory/reservations",
			map[string]any{"order_id": "11111111-1111-4111-8111-111111111111"},
			map[string]string{"Idempotency-Key": reservationKey},
		)
		if conflictStatus != http.StatusConflict || conflictPayload.Code != "IDEMPOTENCY_CONFLICT" {
			t.Fatalf("reservation idempotency conflict = %d/%q, want 409 IDEMPOTENCY_CONFLICT", conflictStatus, conflictPayload.Code)
		}
		stage4D1ExpectBalance(t, admin, whID, matID, 10, 6, 4)
		admin.expectError(http.MethodPost, "/inventory/reservations", map[string]any{"order_id": orderA}, http.StatusConflict, "RESERVATION_EXISTS")

		orderB, lineB, _ := stage4D1ApprovedOrder(t, admin, customerID, whID, matID, vat0ID, "5", "20.00", "4d1-res-order-b")
		admin.expectError(http.MethodPost, "/sales/orders/"+orderB+"/ship", stage4D1ShipBody(lineB, "5"), http.StatusConflict, "INSUFFICIENT_STOCK")
		shipmentsB := admin.mustGet("/sales/shipments?order_id="+orderB+"&page_size=50", http.StatusOK)
		if total, _ := shipmentsB["total"].(float64); total != 0 {
			t.Fatalf("order B shipments after rejected ship = %v, want 0", total)
		}
		stage4D1ExpectBalance(t, admin, whID, matID, 10, 6, 4)

		admin.mustPost("/sales/orders/"+orderA+"/ship", stage4D1ShipBody(lineA, "2"), http.StatusCreated)
		stage4D1ExpectBalance(t, admin, whID, matID, 8, 4, 4)
		partialReservation := admin.mustGet("/inventory/reservations/"+reservationID, http.StatusOK)
		if text(partialReservation, "status") != "active" {
			t.Fatalf("reservation status after partial ship = %q, want active", text(partialReservation, "status"))
		}
		partialLine := partialReservation["lines"].([]any)[0].(map[string]any)
		if text(partialLine, "remaining_qty") != "4.000000" || text(partialLine, "consumed_qty") != "2.000000" ||
			text(partialLine, "released_qty") != "0.000000" {
			t.Fatalf("reservation line after partial ship = %v", partialLine)
		}
		orderADetail := admin.mustGet("/sales/orders/"+orderA, http.StatusOK)
		if text(orderADetail, "status") != "partially_shipped" {
			t.Fatalf("order A status after partial ship = %q", text(orderADetail, "status"))
		}
		stage4D1Transactions(t, admin, whID, matID)

		admin.mustPost("/sales/orders/"+orderA+"/ship", stage4D1ShipBody(lineA, "4"), http.StatusCreated)
		stage4D1ExpectBalance(t, admin, whID, matID, 4, 0, 4)
		consumed := admin.mustGet("/inventory/reservations/"+reservationID, http.StatusOK)
		if text(consumed, "status") != "consumed" {
			t.Fatalf("reservation status after full ship = %q, want consumed", text(consumed, "status"))
		}
		consumedLine := consumed["lines"].([]any)[0].(map[string]any)
		if text(consumedLine, "remaining_qty") != "0.000000" || text(consumedLine, "consumed_qty") != "6.000000" {
			t.Fatalf("reservation line after full ship = %v", consumedLine)
		}
		if got := text(admin.mustGet("/sales/orders/"+orderA, http.StatusOK), "status"); got != "shipped" {
			t.Fatalf("order A status after full ship = %q, want shipped", got)
		}

		admin.mustPost("/sales/orders/"+orderB+"/ship", stage4D1ShipBody(lineB, "4"), http.StatusCreated)
		stage4D1ExpectBalance(t, admin, whID, matID, 0, 0, 0)
		admin.expectError(http.MethodPost, "/sales/orders/"+orderB+"/ship", stage4D1ShipBody(lineB, "1"), http.StatusConflict, "INSUFFICIENT_STOCK")

		// Partially shipped order can reserve its remaining quantity.
		stage4D1Receive(t, admin, supplierID, whID, matID, vat0ID, "3", "10.00", "4d1-res-restock")
		reservationB := stage4D1PostKey(t, admin, "/inventory/reservations", map[string]any{"order_id": orderB}, stage4BUnique("4d1-res-b"), http.StatusCreated)
		resBID := text(reservationB, "id")
		if text(reservationB, "status") != "active" {
			t.Fatalf("reservation B = %v", reservationB)
		}
		resBLines := reservationB["lines"].([]any)
		if len(resBLines) != 1 || text(resBLines[0].(map[string]any), "quantity") != "1.000000" {
			t.Fatalf("reservation B lines = %v, want single remaining 1", resBLines)
		}
		stage4D1ExpectBalance(t, admin, whID, matID, 3, 1, 2)
		admin.mustPost("/inventory/reservations/"+resBID+"/release", nil, http.StatusOK)
		stage4D1ExpectBalance(t, admin, whID, matID, 3, 0, 3)

		// Legacy orders without reservations keep using available stock.
		orderC, lineC, _ := stage4D1ApprovedOrder(t, admin, customerID, whID, matID, vat0ID, "2", "20.00", "4d1-res-order-c")
		admin.mustPost("/sales/orders/"+orderC+"/ship", stage4D1ShipBody(lineC, "2"), http.StatusCreated)
		stage4D1ExpectBalance(t, admin, whID, matID, 1, 0, 1)

		admin.expectError(http.MethodPost, "/inventory/reservations", map[string]any{"order_id": orderA}, http.StatusBadRequest, "RESERVATION_INVALID")
		consumedList := listItems(admin, "/inventory/reservations?order_id="+orderA+"&page_size=50", http.StatusOK)
		if len(consumedList) != 1 || text(consumedList[0], "id") != reservationID || text(consumedList[0], "status") != "consumed" {
			t.Fatalf("reservation list for order A = %v", consumedList)
		}
		consumedFilter := listItems(admin, "/inventory/reservations?status=consumed&warehouse_id="+whID+"&page_size=50", http.StatusOK)
		if findItem(consumedFilter, "id", reservationID) == nil {
			t.Fatalf("consumed reservation %s not found by status/warehouse filter", reservationID)
		}

		// Multi-line orders containing the same material reserve and consume each line independently.
		stage4D1Receive(t, admin, supplierID, whID, matID, vat0ID, "5", "10.00", "4d1-res-multiline-stock")
		multiOrder := admin.mustPost("/sales/orders", map[string]any{
			"customer_id":  customerID,
			"warehouse_id": whID,
			"order_date":   todayUTC(),
			"currency":     "CNY",
			"remark":       "4d1-res-multiline",
			"lines": []map[string]any{
				{"material_id": matID, "quantity": "2", "unit_price": "20.00", "tax_rate_id": vat0ID},
				{"material_id": matID, "quantity": "3", "unit_price": "20.00", "tax_rate_id": vat0ID},
			},
		}, http.StatusCreated)
		multiOrderID := text(multiOrder, "id")
		admin.mustPost("/sales/orders/"+multiOrderID+"/submit", nil, http.StatusOK)
		admin.mustPost("/sales/orders/"+multiOrderID+"/approve", nil, http.StatusOK)
		multiDetail := admin.mustGet("/sales/orders/"+multiOrderID, http.StatusOK)
		multiOrderLines, _ := multiDetail["lines"].([]any)
		if len(multiOrderLines) != 2 {
			t.Fatalf("multi-line order lines = %d, want 2", len(multiOrderLines))
		}
		multiLineOne := text(multiOrderLines[0].(map[string]any), "id")
		multiLineTwo := text(multiOrderLines[1].(map[string]any), "id")
		multiReservation := stage4D1PostKey(t, admin, "/inventory/reservations", map[string]any{"order_id": multiOrderID}, stage4BUnique("4d1-res-multi"), http.StatusCreated)
		multiReservationID := text(multiReservation, "id")
		if multiResLines, _ := multiReservation["lines"].([]any); len(multiResLines) != 2 {
			t.Fatalf("multi-line reservation lines = %d, want 2", len(multiResLines))
		}
		stage4D1ExpectBalance(t, admin, whID, matID, 6, 5, 1)
		admin.mustPost("/sales/orders/"+multiOrderID+"/ship", stage4D1ShipBody(multiLineOne, "2"), http.StatusCreated)
		stage4D1ExpectBalance(t, admin, whID, matID, 4, 3, 1)
		admin.mustPost("/sales/orders/"+multiOrderID+"/ship", stage4D1ShipBody(multiLineTwo, "3"), http.StatusCreated)
		stage4D1ExpectBalance(t, admin, whID, matID, 1, 0, 1)
		multiConsumed := admin.mustGet("/inventory/reservations/"+multiReservationID, http.StatusOK)
		if text(multiConsumed, "status") != "consumed" {
			t.Fatalf("multi-line reservation status = %q, want consumed", text(multiConsumed, "status"))
		}
	})

	t.Run("reservation release cancel validation and freeze", func(t *testing.T) {
		whID, _ := stage4D1Warehouse(t, admin, "4D1-RR-WH")
		matID := stage4D1Material(t, admin, unitID, vat0ID, "4D1-RR-M")
		stage4D1Receive(t, admin, supplierID, whID, matID, vat0ID, "10", "10.00", "4d1-release-stock")

		orderA, _, _ := stage4D1ApprovedOrder(t, admin, customerID, whID, matID, vat0ID, "4", "20.00", "4d1-release-order-a")
		reservation := stage4D1PostKey(t, admin, "/inventory/reservations", map[string]any{"order_id": orderA}, stage4BUnique("4d1-rr-res"), http.StatusCreated)
		reservationID := text(reservation, "id")
		stage4D1ExpectBalance(t, admin, whID, matID, 10, 4, 6)
		frozen := stage4D1PostKey(t, admin, "/inventory/stocktakes", map[string]any{
			"warehouse_id":   whID,
			"stocktake_date": todayUTC(),
		}, stage4BUnique("4d1-rr-st"), http.StatusCreated)
		frozenID := text(frozen, "id")
		admin.expectError(http.MethodPost, "/inventory/reservations/"+reservationID+"/release", nil, http.StatusConflict, "WAREHOUSE_FROZEN")
		admin.expectError(http.MethodPost, "/sales/orders/"+orderA+"/cancel", nil, http.StatusConflict, "WAREHOUSE_FROZEN")
		if got := text(admin.mustGet("/sales/orders/"+orderA, http.StatusOK), "status"); got != "approved" {
			t.Fatalf("order A status while frozen cancel rejected = %q, want approved", got)
		}
		if got := text(admin.mustGet("/inventory/reservations/"+reservationID, http.StatusOK), "status"); got != "active" {
			t.Fatalf("reservation status while frozen release rejected = %q, want active", got)
		}
		stage4D1ExpectBalance(t, admin, whID, matID, 10, 4, 6)

		// Cancelling an order without reservations is unaffected by freeze.
		plainOrder, _, _ := stage4D1ApprovedOrder(t, admin, customerID, whID, matID, vat0ID, "1", "20.00", "4d1-rr-plain")
		admin.mustPost("/sales/orders/"+plainOrder+"/cancel", nil, http.StatusOK)
		if got := text(admin.mustGet("/sales/orders/"+plainOrder, http.StatusOK), "status"); got != "cancelled" {
			t.Fatalf("plain order status after frozen cancel = %q, want cancelled", got)
		}
		admin.mustPost("/inventory/stocktakes/"+frozenID+"/cancel", nil, http.StatusOK)

		releaseKey := stage4BUnique("4d1-rr-rel")
		released := stage4D1PostKey(t, admin, "/inventory/reservations/"+reservationID+"/release", nil, releaseKey, http.StatusOK)
		if text(released, "status") != "released" || text(released, "released_by") == "" || released["released_at"] == nil {
			t.Fatalf("released reservation = %v", released)
		}
		releasedLine := released["lines"].([]any)[0].(map[string]any)
		if text(releasedLine, "remaining_qty") != "0.000000" || text(releasedLine, "released_qty") != "4.000000" {
			t.Fatalf("released reservation line = %v", releasedLine)
		}
		stage4D1ExpectBalance(t, admin, whID, matID, 10, 0, 10)
		releaseReplay := stage4D1PostKey(t, admin, "/inventory/reservations/"+reservationID+"/release", nil, releaseKey, http.StatusOK)
		if text(releaseReplay, "id") != reservationID || text(releaseReplay, "status") != "released" {
			t.Fatalf("release replay = %v, want released reservation %s", releaseReplay, reservationID)
		}
		stage4D1ExpectBalance(t, admin, whID, matID, 10, 0, 10)
		admin.expectError(http.MethodPost, "/inventory/reservations/"+reservationID+"/release", nil, http.StatusConflict, "INVALID_STATUS")

		// Order cancellation releases the active reservation atomically.
		orderB, _, _ := stage4D1ApprovedOrder(t, admin, customerID, whID, matID, vat0ID, "3", "20.00", "4d1-release-order-b")
		reservationB := stage4D1PostKey(t, admin, "/inventory/reservations", map[string]any{"order_id": orderB}, stage4BUnique("4d1-rr-res-b"), http.StatusCreated)
		resBID := text(reservationB, "id")
		stage4D1ExpectBalance(t, admin, whID, matID, 10, 3, 7)
		admin.mustPost("/sales/orders/"+orderB+"/cancel", nil, http.StatusOK)
		if got := text(admin.mustGet("/sales/orders/"+orderB, http.StatusOK), "status"); got != "cancelled" {
			t.Fatalf("order B status after cancel = %q, want cancelled", got)
		}
		cancelledRes := admin.mustGet("/inventory/reservations/"+resBID, http.StatusOK)
		if text(cancelledRes, "status") != "released" || cancelledRes["released_at"] == nil {
			t.Fatalf("reservation B after order cancel = %v", cancelledRes)
		}
		stage4D1ExpectBalance(t, admin, whID, matID, 10, 0, 10)

		// Validation failures do not mutate balances or create reservations.
		draft := admin.mustPost("/sales/orders", map[string]any{
			"customer_id":  customerID,
			"warehouse_id": whID,
			"order_date":   todayUTC(),
			"currency":     "CNY",
			"remark":       "4d1-release-draft",
			"lines":        []map[string]any{{"material_id": matID, "quantity": "1", "unit_price": "10.00", "tax_rate_id": vat0ID}},
		}, http.StatusCreated)
		draftID := text(draft, "id")
		admin.expectError(http.MethodPost, "/inventory/reservations", map[string]any{"order_id": draftID}, http.StatusBadRequest, "RESERVATION_INVALID")
		admin.mustPost("/sales/orders/"+draftID+"/submit", nil, http.StatusOK)
		admin.expectError(http.MethodPost, "/inventory/reservations", map[string]any{"order_id": draftID}, http.StatusBadRequest, "RESERVATION_INVALID")
		admin.expectError(http.MethodPost, "/inventory/reservations", map[string]any{"order_id": "11111111-1111-4111-8111-111111111111"}, http.StatusNotFound, "NOT_FOUND")
		overOrder, _, _ := stage4D1ApprovedOrder(t, admin, customerID, whID, matID, vat0ID, "11", "20.00", "4d1-release-over")
		admin.expectError(http.MethodPost, "/inventory/reservations", map[string]any{"order_id": overOrder}, http.StatusConflict, "INSUFFICIENT_STOCK")
		stage4D1ExpectBalance(t, admin, whID, matID, 10, 0, 10)
		admin.mustPost("/sales/orders/"+overOrder+"/cancel", nil, http.StatusOK)
	})

	t.Run("stock alerts rules evaluation dedup and resolution", func(t *testing.T) {
		whID, _ := stage4D1Warehouse(t, admin, "4D1-AL-WH")
		matID := stage4D1Material(t, admin, unitID, vat0ID, "4D1-AL-M")
		stage4D1Receive(t, admin, supplierID, whID, matID, vat0ID, "8", "10.00", "4d1-alert-stock")

		rule := stage4D1SaveRule(t, admin, whID, matID, "5", strPtr("10"), boolPtr(true), stage4BUnique("4d1-al-rule"), http.StatusOK)
		ruleID := text(rule, "id")
		if text(rule, "warehouse_name") == "" || text(rule, "material_code") == "" || !boolValue(rule["active"]) {
			t.Fatalf("saved rule = %v", rule)
		}
		if alerts := stage4D1Alerts(t, admin, "warehouse_id="+whID+"&material_id="+matID+"&page_size=100"); len(alerts) != 0 {
			t.Fatalf("alerts inside range = %v, want none", alerts)
		}

		order1, line1, _ := stage4D1ApprovedOrder(t, admin, customerID, whID, matID, vat0ID, "4", "20.00", "4d1-alert-ship-1")
		admin.mustPost("/sales/orders/"+order1+"/ship", stage4D1ShipBody(line1, "4"), http.StatusCreated) // available 4
		low := stage4D1Alerts(t, admin, "warehouse_id="+whID+"&material_id="+matID+"&status=active&page_size=100")
		if len(low) != 1 || text(low[0], "alert_type") != "low" || text(low[0], "status") != "active" ||
			text(low[0], "available_qty") != "4.000000" || text(low[0], "rule_id") != ruleID ||
			text(low[0], "min_qty") != "5.000000" || low[0]["max_qty"] == nil || text(low[0], "resolved_at") != "" {
			t.Fatalf("low alert after ship = %v", low)
		}
		lowAlertID := text(low[0], "id")

		order2, line2, _ := stage4D1ApprovedOrder(t, admin, customerID, whID, matID, vat0ID, "1", "20.00", "4d1-alert-ship-2")
		admin.mustPost("/sales/orders/"+order2+"/ship", stage4D1ShipBody(line2, "1"), http.StatusCreated) // available 3
		lowAgain := stage4D1Alerts(t, admin, "warehouse_id="+whID+"&material_id="+matID+"&status=active&page_size=100")
		if len(lowAgain) != 1 || text(lowAgain[0], "id") != lowAlertID || text(lowAgain[0], "available_qty") != "3.000000" {
			t.Fatalf("low alert after second ship = %v, want same id %s updated", lowAgain, lowAlertID)
		}

		stage4D1Receive(t, admin, supplierID, whID, matID, vat0ID, "15", "10.00", "4d1-alert-restock") // available 18
		active := stage4D1Alerts(t, admin, "warehouse_id="+whID+"&material_id="+matID+"&status=active&page_size=100")
		if len(active) != 1 || text(active[0], "alert_type") != "high" || text(active[0], "available_qty") != "18.000000" {
			t.Fatalf("active alerts after restock = %v, want one high alert", active)
		}
		highAlertID := text(active[0], "id")
		resolved := stage4D1Alerts(t, admin, "warehouse_id="+whID+"&material_id="+matID+"&status=resolved&page_size=100")
		if findItem(resolved, "id", lowAlertID) == nil {
			t.Fatalf("resolved alerts = %v, want old low alert %s", resolved, lowAlertID)
		}
		lowResolved := findByID(resolved, lowAlertID)
		if text(lowResolved, "resolved_at") == "" || text(lowResolved, "status") != "resolved" {
			t.Fatalf("resolved low alert = %v", lowResolved)
		}
		lowByType := stage4D1Alerts(t, admin, "warehouse_id="+whID+"&material_id="+matID+"&alert_type=low&page_size=100")
		if len(lowByType) != 1 || text(lowByType[0], "id") != lowAlertID || text(lowByType[0], "status") != "resolved" {
			t.Fatalf("low alert history = %v", lowByType)
		}

		order3, line3, _ := stage4D1ApprovedOrder(t, admin, customerID, whID, matID, vat0ID, "14", "20.00", "4d1-alert-ship-3")
		admin.mustPost("/sales/orders/"+order3+"/ship", stage4D1ShipBody(line3, "14"), http.StatusCreated) // available 4
		active = stage4D1Alerts(t, admin, "warehouse_id="+whID+"&material_id="+matID+"&status=active&page_size=100")
		if len(active) != 1 || text(active[0], "alert_type") != "low" {
			t.Fatalf("active alerts after second drop = %v", active)
		}
		secondLowID := text(active[0], "id")
		if secondLowID == lowAlertID {
			t.Fatalf("re-triggered low alert reused id %s, want a new alert", secondLowID)
		}
		resolved = stage4D1Alerts(t, admin, "warehouse_id="+whID+"&material_id="+matID+"&status=resolved&page_size=100")
		if findItem(resolved, "id", highAlertID) == nil {
			t.Fatalf("high alert %s not resolved after drop: %v", highAlertID, resolved)
		}

		// Rule update resolves the active low alert (min lowered below available).
		stage4D1SaveRule(t, admin, whID, matID, "2", nil, boolPtr(true), stage4BUnique("4d1-al-rule-2"), http.StatusOK)
		if alerts := stage4D1Alerts(t, admin, "warehouse_id="+whID+"&material_id="+matID+"&status=active&page_size=100"); len(alerts) != 0 {
			t.Fatalf("active alerts after lowering min = %v, want none", alerts)
		}
		// Raising min triggers again; deactivating the rule resolves it.
		stage4D1SaveRule(t, admin, whID, matID, "5", nil, nil, stage4BUnique("4d1-al-rule-3"), http.StatusOK)
		active = stage4D1Alerts(t, admin, "warehouse_id="+whID+"&material_id="+matID+"&status=active&page_size=100")
		if len(active) != 1 || text(active[0], "alert_type") != "low" || text(active[0], "available_qty") != "4.000000" {
			t.Fatalf("active alerts after raising min = %v", active)
		}
		thirdLowID := text(active[0], "id")
		stage4D1SaveRule(t, admin, whID, matID, "5", nil, boolPtr(false), stage4BUnique("4d1-al-rule-off"), http.StatusOK)
		if alerts := stage4D1Alerts(t, admin, "warehouse_id="+whID+"&material_id="+matID+"&status=active&page_size=100"); len(alerts) != 0 {
			t.Fatalf("active alerts after rule deactivation = %v, want none", alerts)
		}
		activeRules := listItems(admin, "/inventory/alert-rules?warehouse_id="+whID+"&material_id="+matID+"&active=false&page_size=20", http.StatusOK)
		if len(activeRules) != 1 || text(activeRules[0], "id") != ruleID || boolValue(activeRules[0]["active"]) {
			t.Fatalf("inactive alert rules = %v", activeRules)
		}
		resolved = stage4D1Alerts(t, admin, "warehouse_id="+whID+"&material_id="+matID+"&status=resolved&page_size=100")
		if findByID(resolved, thirdLowID) == nil {
			t.Fatalf("third low alert %s not in resolved history: %v", thirdLowID, resolved)
		}

		// Alert evaluation also runs on reservation and transfer changes.
		mat2 := stage4D1Material(t, admin, unitID, vat0ID, "4D1-AL-M2")
		wh2, _ := stage4D1Warehouse(t, admin, "4D1-AL-WH2")
		wh3, _ := stage4D1Warehouse(t, admin, "4D1-AL-WH3")
		stage4D1Receive(t, admin, supplierID, wh2, mat2, vat0ID, "5", "10.00", "4d1-alert-m2-stock")
		stage4D1SaveRule(t, admin, wh2, mat2, "3", nil, boolPtr(true), stage4BUnique("4d1-al-rule-m2"), http.StatusOK)
		if alerts := stage4D1Alerts(t, admin, "warehouse_id="+wh2+"&material_id="+mat2+"&status=active&page_size=100"); len(alerts) != 0 {
			t.Fatalf("m2 alerts inside range = %v", alerts)
		}
		admin.mustPost("/inventory/transfers", map[string]any{
			"transfer_date":     todayUTC(),
			"from_warehouse_id": wh2,
			"to_warehouse_id":   wh3,
			"reason":            "alert transfer",
			"lines":             []map[string]any{{"material_id": mat2, "quantity": "3"}},
		}, http.StatusCreated) // wh2 available 2 < 3
		m2Alerts := stage4D1Alerts(t, admin, "warehouse_id="+wh2+"&material_id="+mat2+"&status=active&page_size=100")
		if len(m2Alerts) != 1 || text(m2Alerts[0], "alert_type") != "low" || text(m2Alerts[0], "available_qty") != "2.000000" {
			t.Fatalf("m2 alerts after transfer = %v", m2Alerts)
		}
		m2Order, _, _ := stage4D1ApprovedOrder(t, admin, customerID, wh2, mat2, vat0ID, "1", "20.00", "4d1-alert-m2-reserve")
		stage4D1PostKey(t, admin, "/inventory/reservations", map[string]any{"order_id": m2Order}, stage4BUnique("4d1-al-m2-res"), http.StatusCreated) // available 1
		m2Alerts = stage4D1Alerts(t, admin, "warehouse_id="+wh2+"&material_id="+mat2+"&status=active&page_size=100")
		if len(m2Alerts) != 1 || text(m2Alerts[0], "available_qty") != "1.000000" {
			t.Fatalf("m2 alerts after reservation = %v", m2Alerts)
		}
		m2ActiveReservations := listItems(admin, "/inventory/reservations?order_id="+m2Order+"&status=active&page_size=5", http.StatusOK)
		if len(m2ActiveReservations) != 1 {
			t.Fatalf("m2 active reservations = %d, want 1", len(m2ActiveReservations))
		}
		releasedM2 := admin.mustPost("/inventory/reservations/"+text(m2ActiveReservations[0], "id")+"/release", nil, http.StatusOK)
		if text(releasedM2, "status") != "released" {
			t.Fatalf("m2 reservation release = %v", releasedM2)
		}
		m2Alerts = stage4D1Alerts(t, admin, "warehouse_id="+wh2+"&material_id="+mat2+"&status=active&page_size=100")
		if len(m2Alerts) != 1 || text(m2Alerts[0], "available_qty") != "2.000000" {
			t.Fatalf("m2 alerts after release = %v", m2Alerts)
		}
		m2AlertID := text(m2Alerts[0], "id")
		// Stocktake post also evaluates alerts: gaining 2 units restores available to 4 and resolves the low alert.
		m2Stocktake := stage4D1PostKey(t, admin, "/inventory/stocktakes", map[string]any{
			"warehouse_id":   wh2,
			"stocktake_date": todayUTC(),
		}, stage4BUnique("4d1-al-m2-st"), http.StatusCreated)
		stage4D1PostKey(t, admin, "/inventory/stocktakes/"+text(m2Stocktake, "id")+"/post", map[string]any{
			"lines": []map[string]any{{"material_id": mat2, "counted_qty": "4"}},
		}, stage4BUnique("4d1-al-m2-st-post"), http.StatusOK)
		if m2ActiveAlerts := stage4D1Alerts(t, admin, "warehouse_id="+wh2+"&material_id="+mat2+"&status=active&page_size=100"); len(m2ActiveAlerts) != 0 {
			t.Fatalf("m2 active alerts after stocktake gain = %v, want none", m2ActiveAlerts)
		}
		if m2ResolvedAlerts := stage4D1Alerts(t, admin, "warehouse_id="+wh2+"&material_id="+mat2+"&status=resolved&page_size=100"); findByID(m2ResolvedAlerts, m2AlertID) == nil {
			t.Fatalf("m2 low alert %s not resolved after stocktake gain: %v", m2AlertID, m2ResolvedAlerts)
		}

		// New rule on a material with no balance evaluates available as zero.
		mat3 := stage4D1Material(t, admin, unitID, vat0ID, "4D1-AL-M3")
		wh4, _ := stage4D1Warehouse(t, admin, "4D1-AL-WH4")
		stage4D1SaveRule(t, admin, wh4, mat3, "1", nil, nil, stage4BUnique("4d1-al-rule-m3"), http.StatusOK)
		m3Alerts := stage4D1Alerts(t, admin, "warehouse_id="+wh4+"&material_id="+mat3+"&status=active&page_size=100")
		if len(m3Alerts) != 1 || text(m3Alerts[0], "alert_type") != "low" || text(m3Alerts[0], "available_qty") != "0.000000" {
			t.Fatalf("m3 alerts for empty balance = %v", m3Alerts)
		}
	})

	t.Run("alert rule validation and filters", func(t *testing.T) {
		whID, _ := stage4D1Warehouse(t, admin, "4D1-AV-WH")
		matID := stage4D1Material(t, admin, unitID, vat0ID, "4D1-AV-M")
		admin.expectError(http.MethodPost, "/inventory/alert-rules", map[string]any{
			"warehouse_id": whID, "material_id": matID, "min_qty": "-1", "max_qty": "10",
		}, http.StatusBadRequest, "ALERT_RULE_INVALID")
		admin.expectError(http.MethodPost, "/inventory/alert-rules", map[string]any{
			"warehouse_id": whID, "material_id": matID, "min_qty": "5", "max_qty": "4",
		}, http.StatusBadRequest, "ALERT_RULE_INVALID")
		admin.expectError(http.MethodPost, "/inventory/alert-rules", map[string]any{
			"warehouse_id": whID, "material_id": matID, "min_qty": "1.1234567",
		}, http.StatusBadRequest, "ALERT_RULE_INVALID")
		admin.expectError(http.MethodPost, "/inventory/alert-rules", map[string]any{
			"warehouse_id": "11111111-1111-4111-8111-111111111111", "material_id": matID, "min_qty": "1",
		}, http.StatusNotFound, "NOT_FOUND")
		admin.expectError(http.MethodPost, "/inventory/alert-rules", map[string]any{
			"warehouse_id": whID, "material_id": "11111111-1111-4111-8111-111111111111", "min_qty": "1",
		}, http.StatusNotFound, "NOT_FOUND")
		eastMaterial := findItem(listItems(admin, "/masterdata/materials?keyword=MAT-DEMO-011&page_size=20", http.StatusOK), "code", "MAT-DEMO-011")
		if eastMaterial == nil {
			t.Fatal("demo material MAT-DEMO-011 not found")
		}
		admin.expectError(http.MethodPost, "/inventory/alert-rules", map[string]any{
			"warehouse_id": whID, "material_id": text(eastMaterial, "id"), "min_qty": "1",
		}, http.StatusNotFound, "NOT_FOUND")
		admin.expectError(http.MethodGet, "/inventory/alerts?status=bogus", nil, http.StatusBadRequest, "BAD_REQUEST")
		admin.expectError(http.MethodGet, "/inventory/alerts?alert_type=bogus", nil, http.StatusBadRequest, "BAD_REQUEST")
	})

	t.Run("concurrency idempotency permissions and audit", func(t *testing.T) {
		// Concurrent transfers cannot oversell source stock.
		fromID, _ := stage4D1Warehouse(t, admin, "4D1-CC-A")
		toID, _ := stage4D1Warehouse(t, admin, "4D1-CC-B")
		matID := stage4D1Material(t, admin, unitID, vat0ID, "4D1-CC-M")
		stage4D1Receive(t, admin, supplierID, fromID, matID, vat0ID, "10", "10.00", "4d1-concurrency-stock")
		transferBody := func() map[string]any {
			return map[string]any{
				"transfer_date":     todayUTC(),
				"from_warehouse_id": fromID,
				"to_warehouse_id":   toID,
				"reason":            "concurrent transfer",
				"lines":             []map[string]any{{"material_id": matID, "quantity": "8"}},
			}
		}
		results := stage4D1ConcurrentPosts(t, admin, "/inventory/transfers",
			[]map[string]any{transferBody(), transferBody()},
			[]string{stage4BUnique("4d1-cc-tr-1"), stage4BUnique("4d1-cc-tr-2")},
		)
		created, conflicts := 0, 0
		for _, result := range results {
			switch result.status {
			case http.StatusCreated:
				created++
			case http.StatusConflict:
				if result.payload.Code == "INSUFFICIENT_STOCK" {
					conflicts++
				} else {
					t.Fatalf("concurrent transfer conflict code = %q, want INSUFFICIENT_STOCK", result.payload.Code)
				}
			default:
				t.Fatalf("concurrent transfer status = %d, payload = %v", result.status, result.payload)
			}
		}
		if created != 1 || conflicts != 1 {
			t.Fatalf("concurrent transfers created=%d conflicts=%d, want 1/1", created, conflicts)
		}
		stage4D1ExpectBalance(t, admin, fromID, matID, 2, 0, 2)
		stage4D1ExpectBalance(t, admin, toID, matID, 8, 0, 8)
		transfers := listItems(admin, "/inventory/transfers?warehouse_id="+fromID+"&page_size=50", http.StatusOK)
		lineCount, _ := transfers[0]["line_count"].(float64)
		if len(transfers) != 1 || lineCount != 1 {
			t.Fatalf("persisted transfers after concurrent attempts = %v", transfers)
		}

		// Concurrent stocktake creation allows only one counting document per warehouse.
		stBody := map[string]any{"warehouse_id": fromID, "stocktake_date": todayUTC()}
		results = stage4D1ConcurrentPosts(t, admin, "/inventory/stocktakes",
			[]map[string]any{stBody, stBody},
			[]string{stage4BUnique("4d1-cc-st-1"), stage4BUnique("4d1-cc-st-2")},
		)
		created, conflicts = 0, 0
		countingID := ""
		for _, result := range results {
			switch result.status {
			case http.StatusCreated:
				created++
				countingID = text(result.payload.Data, "id")
			case http.StatusConflict:
				if result.payload.Code == "STOCKTAKE_IN_PROGRESS" {
					conflicts++
				} else {
					t.Fatalf("concurrent stocktake conflict code = %q, want STOCKTAKE_IN_PROGRESS", result.payload.Code)
				}
			default:
				t.Fatalf("concurrent stocktake status = %d, payload = %v", result.status, result.payload)
			}
		}
		if created != 1 || conflicts != 1 || countingID == "" {
			t.Fatalf("concurrent stocktakes created=%d conflicts=%d id=%q, want 1/1", created, conflicts, countingID)
		}
		admin.mustPost("/inventory/stocktakes/"+countingID+"/cancel", nil, http.StatusOK)

		// Concurrent reservations for the same order allow only one active reservation.
		orderID, _, _ := stage4D1ApprovedOrder(t, admin, customerID, fromID, matID, vat0ID, "2", "20.00", "4d1-concurrency-reserve")
		results = stage4D1ConcurrentPosts(t, admin, "/inventory/reservations",
			[]map[string]any{{"order_id": orderID}, {"order_id": orderID}},
			[]string{stage4BUnique("4d1-cc-res-1"), stage4BUnique("4d1-cc-res-2")},
		)
		created, conflicts = 0, 0
		reservationID := ""
		for _, result := range results {
			switch result.status {
			case http.StatusCreated:
				created++
				reservationID = text(result.payload.Data, "id")
			case http.StatusConflict:
				if result.payload.Code == "RESERVATION_EXISTS" {
					conflicts++
				} else {
					t.Fatalf("concurrent reservation conflict code = %q, want RESERVATION_EXISTS", result.payload.Code)
				}
			default:
				t.Fatalf("concurrent reservation status = %d, payload = %v", result.status, result.payload)
			}
		}
		if created != 1 || conflicts != 1 || reservationID == "" {
			t.Fatalf("concurrent reservations created=%d conflicts=%d id=%q, want 1/1", created, conflicts, reservationID)
		}
		stage4D1ExpectBalance(t, admin, fromID, matID, 2, 2, 0)
		admin.mustPost("/inventory/reservations/"+reservationID+"/release", nil, http.StatusOK)

		// Stocktake post idempotency replay and conflict.
		st := stage4D1PostKey(t, admin, "/inventory/stocktakes", map[string]any{
			"warehouse_id":   fromID,
			"stocktake_date": todayUTC(),
		}, stage4BUnique("4d1-cc-st-post-create"), http.StatusCreated)
		postPath := "/inventory/stocktakes/" + text(st, "id") + "/post"
		postBody := map[string]any{"lines": []map[string]any{{"material_id": matID, "counted_qty": "3"}}}
		postKey := stage4BUnique("4d1-cc-st-post")
		posted := stage4D1PostKey(t, admin, postPath, postBody, postKey, http.StatusOK)
		if text(posted, "status") != "posted" {
			t.Fatalf("stocktake post = %v", posted)
		}
		replay := stage4D1PostKey(t, admin, postPath, postBody, postKey, http.StatusOK)
		if text(replay, "id") != text(posted, "id") || text(replay, "voucher_code") != text(posted, "voucher_code") {
			t.Fatalf("stocktake post replay = %v", replay)
		}
		conflict := map[string]any{"lines": []map[string]any{{"material_id": matID, "counted_qty": "4"}}}
		status, payload := admin.postWithHeaders(postPath, conflict, map[string]string{"Idempotency-Key": postKey})
		if status != http.StatusConflict || payload.Code != "IDEMPOTENCY_CONFLICT" {
			t.Fatalf("stocktake post idempotency conflict = %d/%q", status, payload.Code)
		}
		stage4D1ExpectBalance(t, admin, fromID, matID, 3, 0, 3)
		stocktakeTxns := 0
		for _, txn := range stage4D1Transactions(t, admin, fromID, matID) {
			if text(txn, "biz_id") == text(posted, "id") {
				stocktakeTxns++
			}
		}
		if stocktakeTxns != 1 {
			t.Fatalf("stocktake transactions after replay = %d, want 1", stocktakeTxns)
		}

		// Stocktake cancel idempotency replay returns the cached response.
		cancelTarget := stage4D1PostKey(t, admin, "/inventory/stocktakes", map[string]any{
			"warehouse_id":   fromID,
			"stocktake_date": todayUTC(),
		}, stage4BUnique("4d1-cc-st-cancel-create"), http.StatusCreated)
		cancelKey := stage4BUnique("4d1-cc-st-cancel")
		cancelPath := "/inventory/stocktakes/" + text(cancelTarget, "id") + "/cancel"
		cancelledFirst := stage4D1PostKey(t, admin, cancelPath, nil, cancelKey, http.StatusOK)
		cancelledReplay := stage4D1PostKey(t, admin, cancelPath, nil, cancelKey, http.StatusOK)
		if text(cancelledFirst, "status") != "cancelled" || text(cancelledReplay, "id") != text(cancelTarget, "id") ||
			text(cancelledReplay, "status") != "cancelled" {
			t.Fatalf("stocktake cancel replay = %v / %v", cancelledFirst, cancelledReplay)
		}
		stage4D1ExpectBalance(t, admin, fromID, matID, 3, 0, 3)

		// A concurrent rule save and stock movement must converge on alert state for the committed balance.
		alertWh, _ := stage4D1Warehouse(t, admin, "4D1-CC-AL-WH")
		alertMat := stage4D1Material(t, admin, unitID, vat0ID, "4D1-CC-AL-M")
		stage4D1Receive(t, admin, supplierID, alertWh, alertMat, vat0ID, "10", "10.00", "4d1-concurrency-alert-stock")
		alertOrderID, alertLineID, _ := stage4D1ApprovedOrder(t, admin, customerID, alertWh, alertMat, vat0ID, "4", "20.00", "4d1-concurrency-alert-ship")
		shipResultCh := make(chan stage4D1Result, 1)
		ruleResultCh := make(chan stage4D1Result, 1)
		var alertWG sync.WaitGroup
		alertWG.Add(2)
		go func() {
			defer alertWG.Done()
			status, payload := admin.postWithHeaders(
				"/sales/orders/"+alertOrderID+"/ship",
				stage4D1ShipBody(alertLineID, "4"),
				map[string]string{"Idempotency-Key": stage4BUnique("4d1-cc-alert-ship")},
			)
			shipResultCh <- stage4D1Result{status: status, payload: payload}
		}()
		go func() {
			defer alertWG.Done()
			status, payload := admin.postWithHeaders(
				"/inventory/alert-rules",
				map[string]any{"warehouse_id": alertWh, "material_id": alertMat, "min_qty": "7"},
				map[string]string{"Idempotency-Key": stage4BUnique("4d1-cc-alert-rule")},
			)
			ruleResultCh <- stage4D1Result{status: status, payload: payload}
		}()
		alertWG.Wait()
		close(shipResultCh)
		close(ruleResultCh)
		shipResult := <-shipResultCh
		ruleResult := <-ruleResultCh
		if shipResult.status != http.StatusCreated {
			t.Fatalf("concurrent alert ship status = %d, payload = %v", shipResult.status, shipResult.payload)
		}
		if ruleResult.status != http.StatusOK {
			t.Fatalf("concurrent alert rule status = %d, payload = %v", ruleResult.status, ruleResult.payload)
		}
		stage4D1ExpectBalance(t, admin, alertWh, alertMat, 6, 0, 6)
		concurrentAlerts := stage4D1Alerts(t, admin, "warehouse_id="+alertWh+"&material_id="+alertMat+"&status=active&page_size=100")
		if len(concurrentAlerts) != 1 || text(concurrentAlerts[0], "alert_type") != "low" ||
			text(concurrentAlerts[0], "available_qty") != "6.000000" {
			t.Fatalf("alerts after concurrent rule save and shipment = %v, want one active low alert at 6", concurrentAlerts)
		}

		// Permissions: demo_dept role lacks the new inventory permissions across all 15 endpoints.
		permissionProbeID := "11111111-1111-4111-8111-111111111111"
		for _, path := range []string{
			"/inventory/transfers", "/inventory/transfers/" + permissionProbeID,
			"/inventory/stocktakes", "/inventory/stocktakes/" + permissionProbeID,
			"/inventory/reservations", "/inventory/reservations/" + permissionProbeID,
			"/inventory/alert-rules", "/inventory/alerts",
		} {
			demoDept.expectError(http.MethodGet, path, nil, http.StatusForbidden, "FORBIDDEN")
		}
		demoDept.expectError(http.MethodPost, "/inventory/transfers", transferBody(), http.StatusForbidden, "FORBIDDEN")
		demoDept.expectError(http.MethodPost, "/inventory/stocktakes", map[string]any{
			"warehouse_id": fromID, "stocktake_date": todayUTC(),
		}, http.StatusForbidden, "FORBIDDEN")
		demoDept.expectError(http.MethodPost, "/inventory/stocktakes/"+permissionProbeID+"/post", map[string]any{"lines": []map[string]any{}}, http.StatusForbidden, "FORBIDDEN")
		demoDept.expectError(http.MethodPost, "/inventory/stocktakes/"+permissionProbeID+"/cancel", nil, http.StatusForbidden, "FORBIDDEN")
		demoDept.expectError(http.MethodPost, "/inventory/reservations", map[string]any{"order_id": orderID}, http.StatusForbidden, "FORBIDDEN")
		demoDept.expectError(http.MethodPost, "/inventory/reservations/"+permissionProbeID+"/release", nil, http.StatusForbidden, "FORBIDDEN")
		demoDept.expectError(http.MethodPost, "/inventory/alert-rules", map[string]any{
			"warehouse_id": fromID, "material_id": matID, "min_qty": "1",
		}, http.StatusForbidden, "FORBIDDEN")
		anonymous := &client{t: t, baseURL: admin.baseURL}
		status, payload = anonymous.get("/inventory/transfers")
		if status != http.StatusUnauthorized || payload.Code != "UNAUTHORIZED" {
			t.Fatalf("anonymous transfers = %d/%q, want 401 UNAUTHORIZED", status, payload.Code)
		}

		// Audit logs include the new operation actions.
		auditLogs := listItems(admin, "/system/audit-logs?page_size=200", http.StatusOK)
		actions := map[string]bool{}
		for _, item := range auditLogs {
			actions[text(item, "action")] = true
		}
		for _, action := range []string{
			"inventory.transfer.create", "inventory.stocktake.create", "inventory.stocktake.post",
			"inventory.stocktake.cancel", "inventory.reservation.create", "inventory.reservation.release",
			"inventory.alert_rule.save",
		} {
			if !actions[action] {
				t.Fatalf("audit logs missing action %q (found %v)", action, actions)
			}
		}
	})
}

// ---------- Helpers ----------

func todayUTC() string {
	return time.Now().UTC().Format("2006-01-02")
}

func stage4D1Warehouse(t *testing.T, c *client, prefix string) (string, string) {
	t.Helper()
	code := stage4BUnique(prefix)
	created := c.mustPost("/masterdata/warehouses", map[string]any{
		"code": code,
		"name": "Stage 4D1 " + code,
		"type": "normal",
	}, http.StatusCreated)
	return text(created, "id"), code
}

func stage4D1Material(t *testing.T, c *client, unitID, taxRateID, prefix string) string {
	t.Helper()
	return text(stage4CCreateMaterial(t, c, unitID, taxRateID, prefix), "id")
}

func stage4D1Receive(t *testing.T, c *client, supplierID, warehouseID, materialID, taxID, qty, price, remark string) (string, string) {
	t.Helper()
	date := todayUTC()
	receiptID, lineID, _, _, _ := stage3ICreatePurchaseReceipt(
		t, c, supplierID, warehouseID, materialID, taxID,
		qty, price, false, "CNY", "", date, date, remark,
	)
	return receiptID, lineID
}

func stage4D1ApprovedPurchaseOrder(t *testing.T, c *client, supplierID, warehouseID, materialID, taxID, qty, price, remark string) (string, string) {
	t.Helper()
	order := c.mustPost("/purchase/orders", map[string]any{
		"supplier_id":        supplierID,
		"warehouse_id":       warehouseID,
		"order_date":         todayUTC(),
		"currency":           "CNY",
		"price_includes_tax": false,
		"remark":             remark,
		"lines": []map[string]any{{
			"material_id": materialID, "quantity": qty, "unit_price": price, "tax_rate_id": taxID,
		}},
	}, http.StatusCreated)
	orderID := text(order, "id")
	c.mustPost("/purchase/orders/"+orderID+"/submit", nil, http.StatusOK)
	c.mustPost("/purchase/orders/"+orderID+"/approve", nil, http.StatusOK)
	detail := c.mustGet("/purchase/orders/"+orderID, http.StatusOK)
	lines, _ := detail["lines"].([]any)
	if len(lines) != 1 {
		t.Fatalf("purchase order %s lines = %d, want 1", orderID, len(lines))
	}
	return orderID, text(lines[0].(map[string]any), "id")
}

func stage4D1ApprovedOrder(t *testing.T, c *client, customerID, warehouseID, materialID, taxID, qty, price, remark string) (string, string, map[string]any) {
	t.Helper()
	order := c.mustPost("/sales/orders", map[string]any{
		"customer_id":  customerID,
		"warehouse_id": warehouseID,
		"order_date":   todayUTC(),
		"currency":     "CNY",
		"remark":       remark,
		"lines": []map[string]any{{
			"material_id": materialID, "quantity": qty, "unit_price": price, "tax_rate_id": taxID,
		}},
	}, http.StatusCreated)
	orderID := text(order, "id")
	c.mustPost("/sales/orders/"+orderID+"/submit", nil, http.StatusOK)
	c.mustPost("/sales/orders/"+orderID+"/approve", nil, http.StatusOK)
	detail := c.mustGet("/sales/orders/"+orderID, http.StatusOK)
	lines, _ := detail["lines"].([]any)
	if len(lines) != 1 {
		t.Fatalf("sales order %s lines = %d, want 1", orderID, len(lines))
	}
	return orderID, text(lines[0].(map[string]any), "id"), detail
}

func stage4D1ShipBody(orderLineID, qty string) map[string]any {
	return map[string]any{
		"shipment_date": todayUTC(),
		"lines":         []map[string]any{{"order_line_id": orderLineID, "quantity": qty}},
	}
}

func stage4D1PostKey(t *testing.T, c *client, path string, body any, key string, wantStatus int) map[string]any {
	t.Helper()
	status, payload := c.postWithHeaders(path, body, map[string]string{"Idempotency-Key": key})
	if status != wantStatus {
		t.Fatalf("POST %s with Idempotency-Key status = %d, want %d, payload = %v", path, status, wantStatus, payload)
	}
	return payload.Data
}

func stage4D1BalanceMaybe(t *testing.T, c *client, warehouseID, materialID string) map[string]any {
	t.Helper()
	data := c.mustGet("/inventory/balances?warehouse_id="+warehouseID+"&material_id="+materialID+"&page_size=50", http.StatusOK)
	items, _ := data["items"].([]any)
	for _, raw := range items {
		item, ok := raw.(map[string]any)
		if ok && text(item, "warehouse_id") == warehouseID && text(item, "material_id") == materialID {
			return item
		}
	}
	return nil
}

func stage4D1ExpectBalance(t *testing.T, c *client, warehouseID, materialID string, onHand, reserved, available float64) map[string]any {
	t.Helper()
	balance := stage4D1BalanceMaybe(t, c, warehouseID, materialID)
	if balance == nil {
		t.Fatalf("inventory balance for warehouse %s material %s not found", warehouseID, materialID)
	}
	if got := number(t, balance, "on_hand"); !nearlyEqual(got, onHand) {
		t.Fatalf("balance on_hand = %v, want %v (%v)", got, onHand, balance)
	}
	if got := number(t, balance, "reserved"); !nearlyEqual(got, reserved) {
		t.Fatalf("balance reserved = %v, want %v (%v)", got, reserved, balance)
	}
	if got := number(t, balance, "available"); !nearlyEqual(got, available) {
		t.Fatalf("balance available = %v, want %v (%v)", got, available, balance)
	}
	if got := number(t, balance, "on_hand") - number(t, balance, "reserved"); !nearlyEqual(got, number(t, balance, "available")) {
		t.Fatalf("balance invariant on_hand-reserved=%v available=%v", got, number(t, balance, "available"))
	}
	return balance
}

func stage4D1Transactions(t *testing.T, c *client, warehouseID, materialID string) []map[string]any {
	t.Helper()
	return listItems(c, "/inventory/transactions?warehouse_id="+warehouseID+"&material_id="+materialID+"&page_size=200", http.StatusOK)
}

func stage4D1VoucherBySource(t *testing.T, c *client, sourceType, sourceCode string) map[string]any {
	t.Helper()
	items := listItems(c, "/finance/vouchers?keyword="+url.QueryEscape(sourceCode)+"&page_size=100", http.StatusOK)
	for _, item := range items {
		if text(item, "source_type") == sourceType && text(item, "source_code") == sourceCode {
			return item
		}
	}
	return nil
}

type stage4D1AccountTotal struct {
	debit  float64
	credit float64
}

type stage4D1VoucherTotals struct {
	accounts    map[string]stage4D1AccountTotal
	totalDebit  float64
	totalCredit float64
}

func stage4D1VoucherAccountTotals(t *testing.T, lines []any) stage4D1VoucherTotals {
	t.Helper()
	result := stage4D1VoucherTotals{accounts: map[string]stage4D1AccountTotal{}}
	for _, raw := range lines {
		line, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		code := text(line, "account_code")
		entry := result.accounts[code]
		debit := number(t, line, "debit")
		credit := number(t, line, "credit")
		entry.debit += debit
		entry.credit += credit
		result.accounts[code] = entry
		result.totalDebit += debit
		result.totalCredit += credit
	}
	return result
}

func stage4D1SaveRule(t *testing.T, c *client, warehouseID, materialID, minQty string, maxQty *string, active *bool, key string, wantStatus int) map[string]any {
	t.Helper()
	body := map[string]any{
		"warehouse_id": warehouseID,
		"material_id":  materialID,
		"min_qty":      minQty,
	}
	if maxQty != nil {
		body["max_qty"] = *maxQty
	}
	if active != nil {
		body["active"] = *active
	}
	return stage4D1PostKey(t, c, "/inventory/alert-rules", body, key, wantStatus)
}

func stage4D1Alerts(t *testing.T, c *client, query string) []map[string]any {
	t.Helper()
	return listItems(c, "/inventory/alerts?"+query, http.StatusOK)
}

func stage4D1GLPeriod(t *testing.T, c *client, year, month int) map[string]any {
	t.Helper()
	periods := getArray(c, "/finance/periods?year="+strconv.Itoa(year), http.StatusOK)
	for _, period := range periods {
		if value, ok := period["month"].(float64); ok && int(value) == month {
			return period
		}
	}
	t.Fatalf("GL period %04d-%02d not found", year, month)
	return nil
}

func stage4D1EnsureGLPeriodOpen(t *testing.T, c *client, year, month int) {
	t.Helper()
	period := stage4D1GLPeriod(t, c, year, month)
	if text(period, "status") == "closed" {
		c.mustPost("/finance/periods/"+text(period, "id")+"/reopen", nil, http.StatusOK)
	}
	if got := text(stage4D1GLPeriod(t, c, year, month), "status"); got != "open" {
		t.Fatalf("GL period %04d-%02d status = %q, want open", year, month, got)
	}
}

func stage4D1ConcurrentPosts(t *testing.T, c *client, path string, bodies []map[string]any, keys []string) []stage4D1Result {
	t.Helper()
	if len(bodies) != len(keys) {
		t.Fatalf("bodies/keys mismatch")
	}
	results := make(chan stage4D1Result, len(bodies))
	var wg sync.WaitGroup
	for i := range bodies {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			headers := map[string]string{"Idempotency-Key": keys[index]}
			status, payload := c.postWithHeaders(path, bodies[index], headers)
			results <- stage4D1Result{status: status, payload: payload}
		}(i)
	}
	wg.Wait()
	close(results)
	out := make([]stage4D1Result, 0, len(bodies))
	for result := range results {
		out = append(out, result)
	}
	return out
}

func stage4D1CloneMap(input map[string]any) map[string]any {
	output := make(map[string]any, len(input))
	for key, value := range input {
		output[key] = value
	}
	return output
}

func strPtr(value string) *string { return &value }
func boolPtr(value bool) *bool    { return &value }

func boolValue(raw any) bool {
	value, _ := raw.(bool)
	return value
}
