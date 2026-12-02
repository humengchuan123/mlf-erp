//go:build integration

package api_test

import (
	"math"
	"net/http"
	"strconv"
	"testing"
	"time"
)

// TestStage4C2 shares the dedicated Stage 4C database fixture with TestStage4C.
// It closes and reopens the current UTC month several times, so every subtest
// explicitly establishes the period state it needs and restores the GL period
// after exercising the closed-period path.
func TestStage4C2(t *testing.T) {
	admin := newClient(t).login(
		env("TEST_ADMIN_USERNAME", "admin"),
		env("TEST_ADMIN_PASSWORD", "Admin@123456"),
	)
	demoDept := newClient(t).login("demo_dept", env("TEST_DEMO_PASSWORD", "Demo@123456"))

	// Stage 4B/4C may leave active approval flows behind. The tests create and
	// approve their own orders, so deactivate every active flow first.
	stage4CDeactivateApprovalFlows(t, admin)

	now := time.Now().UTC()
	year := now.Year()
	month := int(now.Month())
	today := now.Format("2006-01-02")
	periodStart := time.Date(year, time.Month(month), 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	periodEnd := time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC).Format("2006-01-02")

	customer := findItem(listItems(admin, "/masterdata/partners?keyword=CUS-DEMO-001&page_size=20", http.StatusOK), "code", "CUS-DEMO-001")
	supplier := findItem(listItems(admin, "/masterdata/partners?keyword=SUP-DEMO-001&page_size=20", http.StatusOK), "code", "SUP-DEMO-001")
	warehouse := findItem(listItems(admin, "/masterdata/warehouses?keyword=WH-SH&page_size=20", http.StatusOK), "code", "WH-SH")
	material := findItem(listItems(admin, "/masterdata/materials?keyword=MAT-DEMO-004&page_size=20", http.StatusOK), "code", "MAT-DEMO-004")
	unit := findItem(listItems(admin, "/masterdata/units?keyword=PCS&page_size=20", http.StatusOK), "code", "PCS")
	vat0 := findItem(listItems(admin, "/masterdata/tax-rates?keyword=VAT0&page_size=20", http.StatusOK), "code", "VAT0")
	vat13 := findItem(listItems(admin, "/masterdata/tax-rates?keyword=VAT13&page_size=20", http.StatusOK), "code", "VAT13")
	if customer == nil || supplier == nil || warehouse == nil || material == nil ||
		unit == nil || vat0 == nil || vat13 == nil {
		t.Fatal("demo master data missing")
	}
	customerID := text(customer, "id")
	supplierID := text(supplier, "id")
	warehouseID := text(warehouse, "id")
	materialID := text(material, "id")
	unitID := text(unit, "id")
	vat0ID := text(vat0, "id")
	vat13ID := text(vat13, "id")

	me := admin.mustGet("/auth/me", http.StatusOK)
	adminUser, _ := me["user"].(map[string]any)
	adminID := text(adminUser, "id")
	tenantID := text(adminUser, "tenant_id")
	if adminID == "" || tenantID == "" {
		t.Fatalf("admin identity missing from /auth/me: %v", me)
	}

	ensureTestYear(t, admin, year)
	periods := getArray(admin, "/finance/periods?year="+strconv.Itoa(year), http.StatusOK)
	var currentGLPeriod map[string]any
	for _, period := range periods {
		if periodMonth, ok := period["month"].(float64); ok && int(periodMonth) == month {
			currentGLPeriod = period
			break
		}
	}
	if currentGLPeriod == nil {
		t.Fatalf("current accounting period month %d not found", month)
	}
	if text(currentGLPeriod, "status") == "closed" {
		admin.mustPost("/finance/periods/"+text(currentGLPeriod, "id")+"/reopen", nil, http.StatusOK)
	}

	ensureStage3HStock(t, admin, supplierID, warehouseID, materialID, today)
	stage4C2EnsurePeriodOpen(t, admin, year, month)
	// Go runs test files in lexical order, so this file's test can execute before
	// TestStage4C in the shared clean-database chain. Leave the current cost
	// period open for later inventory writes; the closed/reopen behavior is
	// asserted inside the subtests before this cleanup runs.
	defer stage4C2EnsurePeriodOpen(t, admin, year, month)

	var snapshot map[string]any
	var periodID string

	// 1. Closing the current month produces a complete, internally consistent
	// snapshot. All monetary relationships are checked on both header and lines.
	t.Run("close current month creates snapshot", func(t *testing.T) {
		snapshot = stage4C2Close(t, admin, year, month)
		periodID = text(snapshot, "id")
		if periodID == "" {
			t.Fatalf("close response has empty id: %v", snapshot)
		}
		stage4C2ExpectSnapshot(t, snapshot, periodID, tenantID, adminID, year, month, periodStart, periodEnd)
		stage4C2ExpectGLDifference(t, admin, snapshot, periodStart, periodEnd)
		detail := stage4C2Period(t, admin, periodID)
		stage4C2ExpectSnapshot(t, detail, periodID, tenantID, adminID, year, month, periodStart, periodEnd)
		if got, want := len(stage4CItems(t, detail, "lines")), len(stage4CItems(t, snapshot, "lines")); got != want {
			t.Fatalf("detail lines = %d, close lines = %d, want equal", got, want)
		}
	})
	if snapshot == nil || periodID == "" {
		t.Fatal("initial close did not produce a snapshot")
	}

	// 2. Re-closing a closed period returns the stored snapshot: same identity,
	// same totals and no duplicate header or line rows.
	t.Run("close is idempotent", func(t *testing.T) {
		firstLines := stage4CItems(t, snapshot, "lines")
		again := stage4C2Close(t, admin, year, month)
		if got := text(again, "id"); got != periodID {
			t.Fatalf("idempotent close id = %q, want %q", got, periodID)
		}
		if got := text(again, "status"); got != "closed" {
			t.Fatalf("idempotent close status = %q, want closed", got)
		}
		for _, key := range []string{
			"opening_value", "inbound_value", "outbound_value", "adjustment_value",
			"closing_value", "cogs_amount", "gl_inventory_value", "gl_cogs_amount",
			"inventory_difference", "cogs_difference", "closed_at",
		} {
			if got, want := text(again, key), text(snapshot, key); got != want {
				t.Fatalf("idempotent close %s = %q, want %q", key, got, want)
			}
		}
		againLines := stage4CItems(t, again, "lines")
		if len(againLines) != len(firstLines) {
			t.Fatalf("idempotent close lines = %d, want %d", len(againLines), len(firstLines))
		}
		for i := range againLines {
			if got, want := text(againLines[i], "id"), text(firstLines[i], "id"); got != want {
				t.Fatalf("idempotent close line %d id = %q, want %q", i, got, want)
			}
		}
		items := stage4CItems(t, stage4C2Periods(t, admin, "year="+strconv.Itoa(year)), "items")
		matches := 0
		for _, item := range items {
			if stage4BInt(t, item, "year") == year && stage4BInt(t, item, "month") == month {
				matches++
			}
		}
		if matches != 1 {
			t.Fatalf("cost period rows for %04d-%02d = %d, want 1", year, month, matches)
		}
	})

	// 3. A closed cost period rejects every inventory write path before any
	// stock, transaction, return, adjustment or voucher side effect.
	t.Run("closed period rejects inventory writes", func(t *testing.T) {
		stage4C2EnsurePeriodOpen(t, admin, year, month)

		lockMaterial := stage4CCreateMaterial(t, admin, unitID, vat0ID, "stage4c2-lock")
		lockMaterialID := text(lockMaterial, "id")
		if lockMaterialID == "" {
			t.Fatal("lock material id is empty")
		}
		receiptID, receiptLineID, _, _, receiptUnitCost := stage3ICreatePurchaseReceipt(
			t, admin, supplierID, warehouseID, lockMaterialID, vat0ID,
			"20", "50.00", false, "CNY", "", today, today, stage4BUnique("stage4c2-lock-receipt"),
		)
		if !nearlyEqual(receiptUnitCost, 50) {
			t.Fatalf("pre-close receipt unit cost = %v, want 50", receiptUnitCost)
		}
		_, shipmentID, shipmentLineID, _, shipmentCost := createShippedOrder(
			t, admin, customerID, warehouseID, lockMaterialID, vat13ID,
			"3", "300.00", false, stage4BUnique("stage4c2-lock-sale"),
		)
		if shipmentCost <= 0 {
			t.Fatalf("pre-close shipment cost = %v, want > 0", shipmentCost)
		}

		pendingSalesOrderID, pendingSalesLineID := stage4C2CreateSalesOrder(
			t, admin, customerID, warehouseID, lockMaterialID, vat13ID, "2", "300.00",
			stage4BUnique("stage4c2-lock-pending-sale"),
		)
		pendingPurchaseOrderID, pendingPurchaseLineID := stage4C2CreatePurchaseOrder(
			t, admin, supplierID, warehouseID, lockMaterialID, vat0ID, "5", "50.00",
			stage4BUnique("stage4c2-lock-pending-receipt"),
		)

		closed := stage4C2Close(t, admin, year, month)
		if got := text(closed, "status"); got != "closed" {
			t.Fatalf("pre-lock close status = %q, want closed", got)
		}

		transactionTotalBefore := stage4CAllTransactionTotal(t, admin)
		adjustmentTotalBefore := stage4CListTotal(t, admin, "/inventory/cost-adjustments?page_size=1")
		salesReturnTotalBefore := stage4CListTotal(t, admin, "/sales/returns?page_size=1")
		purchaseReturnTotalBefore := stage4CListTotal(t, admin, "/purchase/returns?page_size=1")
		salesShipmentTotalBefore := stage4CListTotal(t, admin, "/sales/shipments?page_size=1")
		purchaseReceiptTotalBefore := stage4CListTotal(t, admin, "/purchase/receipts?page_size=1")
		balanceBefore := stage4CBalance(t, admin, warehouseID, lockMaterialID)
		if got := number(t, balanceBefore, "on_hand"); !nearlyEqual(got, 17) {
			t.Fatalf("pre-lock on_hand = %v, want 17", got)
		}

		admin.expectError(http.MethodPost, "/sales/orders/"+pendingSalesOrderID+"/ship", map[string]any{
			"shipment_date": today,
			"remark":        stage4BUnique("stage4c2-lock-ship"),
			"lines": []map[string]any{
				{"order_line_id": pendingSalesLineID, "quantity": "1"},
			},
		}, http.StatusConflict, "COST_PERIOD_CLOSED")

		admin.expectError(http.MethodPost, "/purchase/orders/"+pendingPurchaseOrderID+"/receive", map[string]any{
			"receipt_date": today,
			"remark":       stage4BUnique("stage4c2-lock-receive"),
			"lines": []map[string]any{
				{"order_line_id": pendingPurchaseLineID, "quantity": "1"},
			},
		}, http.StatusConflict, "COST_PERIOD_CLOSED")

		admin.expectError(http.MethodPost, "/sales/shipments/"+shipmentID+"/returns", map[string]any{
			"return_date": today,
			"reason":      "stage4c2 closed sales return",
			"remark":      stage4BUnique("stage4c2-lock-sales-return"),
			"lines": []map[string]any{
				{"shipment_line_id": shipmentLineID, "quantity": "1"},
			},
		}, http.StatusConflict, "COST_PERIOD_CLOSED")

		admin.expectError(http.MethodPost, "/purchase/receipts/"+receiptID+"/returns", map[string]any{
			"return_date": today,
			"reason":      "stage4c2 closed purchase return",
			"remark":      stage4BUnique("stage4c2-lock-purchase-return"),
			"lines": []map[string]any{
				{"receipt_line_id": receiptLineID, "quantity": "1"},
			},
		}, http.StatusConflict, "COST_PERIOD_CLOSED")

		adjustmentReason := stage4BUnique("stage4c2-lock-adjustment")
		admin.expectError(http.MethodPost, "/inventory/cost-adjustments",
			stage4CAdjustmentBody(warehouseID, lockMaterialID, today, adjustmentReason,
				stage4COffset(t, text(balanceBefore, "avg_cost"), 5)),
			http.StatusConflict, "COST_PERIOD_CLOSED")

		if got := stage4CAllTransactionTotal(t, admin); got != transactionTotalBefore {
			t.Fatalf("inventory transaction total after closed-period writes = %d, want %d", got, transactionTotalBefore)
		}
		if got := stage4CListTotal(t, admin, "/inventory/cost-adjustments?page_size=1"); got != adjustmentTotalBefore {
			t.Fatalf("adjustment total after closed-period writes = %d, want %d", got, adjustmentTotalBefore)
		}
		if got := stage4CListTotal(t, admin, "/sales/returns?page_size=1"); got != salesReturnTotalBefore {
			t.Fatalf("sales return total after closed-period writes = %d, want %d", got, salesReturnTotalBefore)
		}
		if got := stage4CListTotal(t, admin, "/purchase/returns?page_size=1"); got != purchaseReturnTotalBefore {
			t.Fatalf("purchase return total after closed-period writes = %d, want %d", got, purchaseReturnTotalBefore)
		}
		if got := stage4CListTotal(t, admin, "/sales/shipments?page_size=1"); got != salesShipmentTotalBefore {
			t.Fatalf("sales shipment total after closed-period writes = %d, want %d", got, salesShipmentTotalBefore)
		}
		if got := stage4CListTotal(t, admin, "/purchase/receipts?page_size=1"); got != purchaseReceiptTotalBefore {
			t.Fatalf("purchase receipt total after closed-period writes = %d, want %d", got, purchaseReceiptTotalBefore)
		}
		balanceAfter := stage4CBalance(t, admin, warehouseID, lockMaterialID)
		for _, key := range []string{"on_hand", "reserved", "available", "avg_cost"} {
			if got, want := text(balanceAfter, key), text(balanceBefore, key); got != want {
				t.Fatalf("balance %s after closed-period writes = %q, want %q", key, got, want)
			}
		}
		matches := admin.mustGet("/inventory/cost-adjustments?keyword="+adjustmentReason+"&page_size=20", http.StatusOK)
		if got := stage4BInt(t, matches, "total"); got != 0 {
			t.Fatalf("closed-period adjustment records = %d, want 0", got)
		}
	})

	// 4. Reopen requires a reason, restores inventory writes, and a second close
	// replaces the snapshot with the new adjustment included.
	t.Run("reopen requires reason and restores writes", func(t *testing.T) {
		admin.expectError(http.MethodPost, "/inventory/cost-periods/"+periodID+"/reopen",
			map[string]any{"reason": "   "}, http.StatusBadRequest, "REASON_REQUIRED")

		before := stage4C2Period(t, admin, periodID)
		reopened := stage4C2Reopen(t, admin, periodID, "stage4c2 reopen for write test")
		if got := text(reopened, "id"); got != periodID {
			t.Fatalf("reopen id = %q, want %q", got, periodID)
		}
		if got := text(reopened, "status"); got != "open" {
			t.Fatalf("reopen status = %q, want open", got)
		}
		if got := text(reopened, "reopen_reason"); got != "stage4c2 reopen for write test" {
			t.Fatalf("reopen_reason = %q", got)
		}
		if got := text(reopened, "reopened_by"); got != adminID {
			t.Fatalf("reopened_by = %q, want %q", got, adminID)
		}
		if _, err := time.Parse(time.RFC3339, text(reopened, "reopened_at")); err != nil {
			t.Fatalf("reopened_at = %q is not RFC3339: %v", text(reopened, "reopened_at"), err)
		}

		balance := stage4CBalance(t, admin, warehouseID, materialID)
		newAvgCost := stage4COffset(t, text(balance, "avg_cost"), 1)
		adjustment := stage4CPostAdjustment(t, admin,
			stage4CAdjustmentBody(warehouseID, materialID, today,
				stage4BUnique("stage4c2-reopen-adjustment"), newAvgCost), "")
		adjustmentAmount := number(t, adjustment, "total_amount")
		if adjustmentAmount <= 0 {
			t.Fatalf("reopen adjustment total = %v, want > 0", adjustmentAmount)
		}

		reclosed := stage4C2Close(t, admin, year, month)
		if got := text(reclosed, "id"); got != periodID {
			t.Fatalf("re-close id = %q, want %q", got, periodID)
		}
		if got := text(reclosed, "status"); got != "closed" {
			t.Fatalf("re-close status = %q, want closed", got)
		}
		if got := number(t, reclosed, "adjustment_value"); !nearlyEqual(got, number(t, before, "adjustment_value")+adjustmentAmount) {
			t.Fatalf("re-close adjustment_value = %v, want %v", got, number(t, before, "adjustment_value")+adjustmentAmount)
		}
		if got := number(t, reclosed, "closing_value"); !nearlyEqual(got, number(t, before, "closing_value")+adjustmentAmount) {
			t.Fatalf("re-close closing_value = %v, want %v", got, number(t, before, "closing_value")+adjustmentAmount)
		}
		if got := number(t, reclosed, "cogs_amount"); !nearlyEqual(got, number(t, before, "cogs_amount")) {
			t.Fatalf("re-close cogs_amount = %v, want unchanged %v", got, number(t, before, "cogs_amount"))
		}
		stage4C2ExpectSnapshot(t, reclosed, periodID, tenantID, adminID, year, month, periodStart, periodEnd)
		snapshot = reclosed
	})

	// 5. List/detail contract: filters, arrays, precision, timestamps and
	// invalid/missing identifiers.
	t.Run("list and detail contract", func(t *testing.T) {
		all := stage4C2Periods(t, admin, "year="+strconv.Itoa(year))
		allItems := stage4CItems(t, all, "items")
		if got := stage4BInt(t, all, "total"); got != len(allItems) {
			t.Fatalf("cost period list total = %d, want len(items) = %d", got, len(allItems))
		}
		if stage4C2FindPeriod(allItems, year, month) == nil {
			t.Fatalf("current cost period not found in list: %v", allItems)
		}
		for _, item := range allItems {
			if got := len(stage4BArray(t, item, "lines")); got != 0 {
				t.Fatalf("list item lines = %d, want empty array", got)
			}
		}

		closed := stage4C2Periods(t, admin, "year="+strconv.Itoa(year)+"&status=closed")
		closedItems := stage4CItems(t, closed, "items")
		if len(closedItems) == 0 {
			t.Fatal("closed cost period list is empty")
		}
		for _, item := range closedItems {
			if got := text(item, "status"); got != "closed" {
				t.Fatalf("closed filter status = %q, want closed", got)
			}
		}
		open := stage4C2Periods(t, admin, "year="+strconv.Itoa(year)+"&status=open")
		for _, item := range stage4CItems(t, open, "items") {
			if got := text(item, "status"); got != "open" {
				t.Fatalf("open filter status = %q, want open", got)
			}
		}

		detail := stage4C2Period(t, admin, periodID)
		stage4C2ExpectSnapshot(t, detail, periodID, tenantID, adminID, year, month, periodStart, periodEnd)
		if got := text(detail, "reopen_reason"); got == "" {
			t.Fatal("detail reopen_reason is empty after a reopen")
		}

		admin.expectError(http.MethodGet, "/inventory/cost-periods/not-a-uuid", nil, http.StatusBadRequest, "BAD_REQUEST")
		admin.expectError(http.MethodGet, "/inventory/cost-periods/00000000-0000-0000-0000-000000000099", nil, http.StatusNotFound, "NOT_FOUND")
		admin.expectError(http.MethodGet, "/inventory/cost-periods?year=abc", nil, http.StatusBadRequest, "BAD_REQUEST")
		admin.expectError(http.MethodGet, "/inventory/cost-periods?status=pending", nil, http.StatusBadRequest, "BAD_REQUEST")
		admin.expectError(http.MethodGet, "/inventory/cost-periods?year=1999", nil, http.StatusBadRequest, "BAD_REQUEST")
	})

	// 6. Reads and writes require the dedicated cost permissions.
	t.Run("permissions", func(t *testing.T) {
		demoDept.expectError(http.MethodGet, "/inventory/cost-periods?year="+strconv.Itoa(year), nil, http.StatusForbidden, "FORBIDDEN")
		demoDept.expectError(http.MethodGet, "/inventory/cost-periods/"+periodID, nil, http.StatusForbidden, "FORBIDDEN")
		demoDept.expectError(http.MethodPost, "/inventory/cost-periods/close",
			map[string]any{"year": year, "month": month}, http.StatusForbidden, "FORBIDDEN")
		demoDept.expectError(http.MethodPost, "/inventory/cost-periods/"+periodID+"/reopen",
			map[string]any{"reason": "stage4c2 denied"}, http.StatusForbidden, "FORBIDDEN")

		admin.mustGet("/inventory/cost-periods?year="+strconv.Itoa(year), http.StatusOK)
		admin.mustGet("/inventory/cost-periods/"+periodID, http.StatusOK)
		again := stage4C2Close(t, admin, year, month)
		if got := text(again, "id"); got != periodID {
			t.Fatalf("admin idempotent close id = %q, want %q", got, periodID)
		}
	})

	// 7. Future months are rejected; a closed GL period rejects the cost close
	// with PERIOD_CLOSED and leaves the cost period open.
	t.Run("future month and GL closed", func(t *testing.T) {
		future := time.Date(year, time.Month(month), 1, 0, 0, 0, 0, time.UTC).AddDate(0, 1, 0)
		admin.expectError(http.MethodPost, "/inventory/cost-periods/close",
			map[string]any{"year": future.Year(), "month": int(future.Month())},
			http.StatusBadRequest, "BAD_REQUEST")
		admin.expectError(http.MethodPost, "/inventory/cost-periods/close",
			map[string]any{"year": year, "month": 13}, http.StatusBadRequest, "BAD_REQUEST")

		stage4C2EnsurePeriodOpen(t, admin, year, month)
		glClosed := false
		defer func() {
			if glClosed {
				admin.mustPost("/finance/periods/"+text(currentGLPeriod, "id")+"/reopen", nil, http.StatusOK)
			}
		}()
		admin.mustPost("/finance/periods/"+text(currentGLPeriod, "id")+"/close", nil, http.StatusOK)
		glClosed = true

		admin.expectError(http.MethodPost, "/inventory/cost-periods/close",
			map[string]any{"year": year, "month": month}, http.StatusConflict, "PERIOD_CLOSED")

		current := stage4C2Period(t, admin, periodID)
		if got := text(current, "status"); got != "open" {
			t.Fatalf("cost period status after GL-closed rejection = %q, want open", got)
		}

		admin.mustPost("/finance/periods/"+text(currentGLPeriod, "id")+"/reopen", nil, http.StatusOK)
		glClosed = false
	})

	// 8. Snapshot COGS equals the period's sales shipment costs less sales
	// return costs for a controlled material, and header COGS equals line COGS.
	t.Run("snapshot COGS matches source", func(t *testing.T) {
		stage4C2EnsurePeriodOpen(t, admin, year, month)
		cogsMaterial := stage4CCreateMaterial(t, admin, unitID, vat0ID, "stage4c2-cogs")
		cogsMaterialID := text(cogsMaterial, "id")
		if cogsMaterialID == "" {
			t.Fatal("cogs material id is empty")
		}
		_, _, _, _, receiptUnitCost := stage3ICreatePurchaseReceipt(
			t, admin, supplierID, warehouseID, cogsMaterialID, vat0ID,
			"10", "10.00", false, "CNY", "", today, today, stage4BUnique("stage4c2-cogs-receipt"),
		)
		if !nearlyEqual(receiptUnitCost, 10) {
			t.Fatalf("cogs receipt unit cost = %v, want 10", receiptUnitCost)
		}
		_, shipmentID, shipmentLineID, _, shipmentCost := createShippedOrder(
			t, admin, customerID, warehouseID, cogsMaterialID, vat13ID,
			"4", "100.00", false, stage4BUnique("stage4c2-cogs-sale"),
		)
		if !nearlyEqual(shipmentCost, 40) {
			t.Fatalf("cogs shipment cost = %v, want 40", shipmentCost)
		}
		salesReturn := postReturn(t, admin, shipmentID, shipmentLineID, "1", today, stage4BUnique("stage4c2-cogs-return"))
		returnCost := number(t, salesReturn, "cost_amount")
		if !nearlyEqual(returnCost, 10) {
			t.Fatalf("cogs return cost = %v, want 10", returnCost)
		}
		expectedCOGS := shipmentCost - returnCost
		if !nearlyEqual(expectedCOGS, 30) {
			t.Fatalf("expected net COGS = %v, want 30", expectedCOGS)
		}

		cogs := admin.mustGet(
			"/inventory/cogs?date_from="+periodStart+"&date_to="+periodEnd+
				"&warehouse_id="+warehouseID+"&material_id="+cogsMaterialID+"&page_size=200",
			http.StatusOK,
		)
		if got := number(t, cogs, "total_cost"); !nearlyEqual(got, shipmentCost) {
			t.Fatalf("COGS report total_cost = %v, want shipment cost %v", got, shipmentCost)
		}

		closed := stage4C2Close(t, admin, year, month)
		line := stage4C2FindLine(t, stage4CItems(t, closed, "lines"), cogsMaterialID, warehouseID)
		if line == nil {
			t.Fatalf("cost period line for material %s not found", cogsMaterialID)
		}
		if got := number(t, line, "cogs_amount"); !nearlyEqual(got, expectedCOGS) {
			t.Fatalf("line cogs_amount = %v, want shipment %v - return %v = %v", got, shipmentCost, returnCost, expectedCOGS)
		}
		if got := number(t, line, "opening_qty"); !nearlyEqual(got, 0) {
			t.Fatalf("line opening_qty = %v, want 0", got)
		}
		if got := number(t, line, "inbound_qty"); !nearlyEqual(got, 11) {
			t.Fatalf("line inbound_qty = %v, want 11", got)
		}
		if got := number(t, line, "outbound_qty"); !nearlyEqual(got, 4) {
			t.Fatalf("line outbound_qty = %v, want 4", got)
		}
		if got := number(t, line, "closing_qty"); !nearlyEqual(got, 7) {
			t.Fatalf("line closing_qty = %v, want 7", got)
		}
		if got := number(t, line, "inbound_value"); !nearlyEqual(got, 110) {
			t.Fatalf("line inbound_value = %v, want 110", got)
		}
		if got := number(t, line, "outbound_value"); !nearlyEqual(got, 40) {
			t.Fatalf("line outbound_value = %v, want 40", got)
		}
		if got := number(t, line, "closing_value"); !nearlyEqual(got, 70) {
			t.Fatalf("line closing_value = %v, want 70", got)
		}

		sumCOGS := 0.0
		for _, item := range stage4CItems(t, closed, "lines") {
			sumCOGS += number(t, item, "cogs_amount")
		}
		if got := number(t, closed, "cogs_amount"); !nearlyEqual(got, sumCOGS) {
			t.Fatalf("header cogs_amount = %v, want line sum %v", got, sumCOGS)
		}
		snapshot = closed
	})

	// 9. Reopen, add a cost adjustment, close again: totals are recomputed on
	// the same period row and no duplicate (tenant, year, month) is created.
	t.Run("reopen then close recomputes", func(t *testing.T) {
		before := stage4C2Period(t, admin, periodID)
		beforeLines := stage4CItems(t, before, "lines")
		stage4C2Reopen(t, admin, periodID, "stage4c2 reopen for recompute")
		balance := stage4CBalance(t, admin, warehouseID, materialID)
		newAvgCost := stage4COffset(t, text(balance, "avg_cost"), 2)
		adjustment := stage4CPostAdjustment(t, admin,
			stage4CAdjustmentBody(warehouseID, materialID, today,
				stage4BUnique("stage4c2-recompute-adjustment"), newAvgCost), "")
		adjustmentAmount := number(t, adjustment, "total_amount")
		if adjustmentAmount <= 0 {
			t.Fatalf("recompute adjustment total = %v, want > 0", adjustmentAmount)
		}

		after := stage4C2Close(t, admin, year, month)
		if got := text(after, "id"); got != periodID {
			t.Fatalf("recompute period id = %q, want %q", got, periodID)
		}
		if got := text(after, "status"); got != "closed" {
			t.Fatalf("recompute status = %q, want closed", got)
		}
		if got := number(t, after, "adjustment_value"); !nearlyEqual(got, number(t, before, "adjustment_value")+adjustmentAmount) {
			t.Fatalf("recompute adjustment_value = %v, want %v", got, number(t, before, "adjustment_value")+adjustmentAmount)
		}
		if got := number(t, after, "closing_value"); !nearlyEqual(got, number(t, before, "closing_value")+adjustmentAmount) {
			t.Fatalf("recompute closing_value = %v, want %v", got, number(t, before, "closing_value")+adjustmentAmount)
		}
		if got := number(t, after, "cogs_amount"); !nearlyEqual(got, number(t, before, "cogs_amount")) {
			t.Fatalf("recompute cogs_amount = %v, want unchanged %v", got, number(t, before, "cogs_amount"))
		}
		if got, want := len(stage4CItems(t, after, "lines")), len(beforeLines); got != want {
			t.Fatalf("recompute lines = %d, want %d", got, want)
		}
		beforeAdjustedLine := stage4C2FindLine(t, beforeLines, materialID, warehouseID)
		afterAdjustedLine := stage4C2FindLine(t, stage4CItems(t, after, "lines"), materialID, warehouseID)
		if beforeAdjustedLine == nil || afterAdjustedLine == nil {
			t.Fatal("recompute adjustment line is missing")
		}
		if got := number(t, afterAdjustedLine, "adjustment_value"); !nearlyEqual(got, number(t, beforeAdjustedLine, "adjustment_value")+adjustmentAmount) {
			t.Fatalf("recompute line adjustment_value = %v, want %v", got, number(t, beforeAdjustedLine, "adjustment_value")+adjustmentAmount)
		}
		if got := number(t, afterAdjustedLine, "closing_value"); !nearlyEqual(got, number(t, beforeAdjustedLine, "closing_value")+adjustmentAmount) {
			t.Fatalf("recompute line closing_value = %v, want %v", got, number(t, beforeAdjustedLine, "closing_value")+adjustmentAmount)
		}
		stage4C2ExpectSnapshot(t, after, periodID, tenantID, adminID, year, month, periodStart, periodEnd)

		items := stage4CItems(t, stage4C2Periods(t, admin, "year="+strconv.Itoa(year)), "items")
		matches := 0
		for _, item := range items {
			if stage4BInt(t, item, "year") == year && stage4BInt(t, item, "month") == month {
				matches++
			}
		}
		if matches != 1 {
			t.Fatalf("cost period rows for %04d-%02d after recompute = %d, want 1", year, month, matches)
		}
	})

	// 10. A month without inventory movements closes with an explicit empty
	// lines array, not an omitted field. Use an early empty year so the test
	// does not depend on the current month's fixture data.
	t.Run("empty month serializes empty lines", func(t *testing.T) {
		const emptyYear = 2020
		const emptyMonth = 1
		ensureTestYear(t, admin, emptyYear)
		emptyPeriods := getArray(admin, "/finance/periods?year="+strconv.Itoa(emptyYear), http.StatusOK)
		var emptyGLPeriod map[string]any
		for _, period := range emptyPeriods {
			if periodMonth, ok := period["month"].(float64); ok && int(periodMonth) == emptyMonth {
				emptyGLPeriod = period
				break
			}
		}
		if emptyGLPeriod == nil {
			t.Fatalf("GL period %04d-%02d not found", emptyYear, emptyMonth)
		}
		if text(emptyGLPeriod, "status") == "closed" {
			admin.mustPost("/finance/periods/"+text(emptyGLPeriod, "id")+"/reopen", nil, http.StatusOK)
		}

		empty := stage4C2Close(t, admin, emptyYear, emptyMonth)
		emptyID := text(empty, "id")
		if emptyID == "" {
			t.Fatalf("empty period close response has empty id: %v", empty)
		}
		if got := text(empty, "status"); got != "closed" {
			t.Fatalf("empty period status = %q, want closed", got)
		}
		if lines := stage4BArray(t, empty, "lines"); len(lines) != 0 {
			t.Fatalf("empty period close lines = %d, want []", len(lines))
		}
		detail := stage4C2Period(t, admin, emptyID)
		if lines := stage4BArray(t, detail, "lines"); len(lines) != 0 {
			t.Fatalf("empty period detail lines = %d, want []", len(lines))
		}
		for _, key := range []string{
			"opening_value", "inbound_value", "outbound_value", "adjustment_value",
			"closing_value", "cogs_amount", "inventory_difference", "cogs_difference",
		} {
			if got := number(t, empty, key); !nearlyEqual(got, 0) {
				t.Fatalf("empty period %s = %v, want 0", key, got)
			}
		}

		stage4C2Reopen(t, admin, emptyID, "stage4c2 empty period cleanup")
	})
}

func stage4C2Close(t *testing.T, c *client, year, month int) map[string]any {
	t.Helper()
	return c.mustPost("/inventory/cost-periods/close", map[string]any{
		"year":  year,
		"month": month,
	}, http.StatusOK)
}

func stage4C2Periods(t *testing.T, c *client, query string) map[string]any {
	t.Helper()
	path := "/inventory/cost-periods"
	if query != "" {
		path += "?" + query
	}
	return c.mustGet(path, http.StatusOK)
}

func stage4C2Period(t *testing.T, c *client, id string) map[string]any {
	t.Helper()
	return c.mustGet("/inventory/cost-periods/"+id, http.StatusOK)
}

func stage4C2Reopen(t *testing.T, c *client, id, reason string) map[string]any {
	t.Helper()
	return c.mustPost("/inventory/cost-periods/"+id+"/reopen", map[string]any{
		"reason": reason,
	}, http.StatusOK)
}

func stage4C2EnsurePeriodOpen(t *testing.T, c *client, year, month int) {
	t.Helper()
	items := stage4CItems(t, stage4C2Periods(t, c, "year="+strconv.Itoa(year)), "items")
	period := stage4C2FindPeriod(items, year, month)
	if period == nil {
		return
	}
	if text(period, "status") == "closed" {
		period = stage4C2Reopen(t, c, text(period, "id"), "stage4c2 test setup reopen")
	}
	if got := text(period, "status"); got != "open" {
		t.Fatalf("cost period %04d-%02d status = %q, want open", year, month, got)
	}
}

func stage4C2FindPeriod(items []map[string]any, year, month int) map[string]any {
	for _, item := range items {
		itemYear, ok := item["year"].(float64)
		if !ok || int(itemYear) != year {
			continue
		}
		itemMonth, ok := item["month"].(float64)
		if ok && int(itemMonth) == month {
			return item
		}
	}
	return nil
}

func stage4C2FindLine(t *testing.T, lines []map[string]any, materialID, warehouseID string) map[string]any {
	t.Helper()
	for _, line := range lines {
		if text(line, "material_id") != materialID {
			continue
		}
		if warehouseID == "" || text(line, "warehouse_id") == warehouseID {
			return line
		}
	}
	return nil
}

func stage4C2ExpectSnapshot(
	t *testing.T,
	snapshot map[string]any,
	periodID, tenantID, adminID string,
	year, month int,
	periodStart, periodEnd string,
) {
	t.Helper()
	if got := text(snapshot, "id"); got != periodID {
		t.Fatalf("snapshot id = %q, want %q", got, periodID)
	}
	if got := text(snapshot, "tenant_id"); got != tenantID {
		t.Fatalf("snapshot tenant_id = %q, want %q", got, tenantID)
	}
	if got := stage4BInt(t, snapshot, "year"); got != year {
		t.Fatalf("snapshot year = %d, want %d", got, year)
	}
	if got := stage4BInt(t, snapshot, "month"); got != month {
		t.Fatalf("snapshot month = %d, want %d", got, month)
	}
	if got := text(snapshot, "status"); got != "closed" {
		t.Fatalf("snapshot status = %q, want closed", got)
	}
	if got := text(snapshot, "period_start"); got != periodStart {
		t.Fatalf("snapshot period_start = %q, want %q", got, periodStart)
	}
	if got := text(snapshot, "period_end"); got != periodEnd {
		t.Fatalf("snapshot period_end = %q, want %q", got, periodEnd)
	}
	if got := text(snapshot, "closed_by"); got != adminID {
		t.Fatalf("snapshot closed_by = %q, want %q", got, adminID)
	}
	if _, err := time.Parse(time.RFC3339, text(snapshot, "closed_at")); err != nil {
		t.Fatalf("snapshot closed_at = %q is not RFC3339: %v", text(snapshot, "closed_at"), err)
	}

	for _, key := range []string{
		"opening_value", "inbound_value", "outbound_value", "adjustment_value",
		"closing_value", "cogs_amount", "gl_inventory_value", "gl_cogs_amount",
		"inventory_difference", "cogs_difference",
	} {
		stage4CExpectFormat(t, snapshot, key, stage4CAmount4Pattern)
	}
	if got := number(t, snapshot, "inventory_difference"); !nearlyEqual(got,
		number(t, snapshot, "closing_value")-number(t, snapshot, "gl_inventory_value")) {
		t.Fatalf("inventory_difference = %v, want closing_value - gl_inventory_value", got)
	}
	if got := number(t, snapshot, "cogs_difference"); !nearlyEqual(got,
		number(t, snapshot, "cogs_amount")-number(t, snapshot, "gl_cogs_amount")) {
		t.Fatalf("cogs_difference = %v, want cogs_amount - gl_cogs_amount", got)
	}

	lines := stage4CItems(t, snapshot, "lines")
	if len(lines) == 0 {
		t.Fatal("snapshot lines are empty")
	}
	sums := map[string]float64{}
	for i, line := range lines {
		if got := text(line, "id"); got == "" {
			t.Fatalf("line %d id is empty", i)
		}
		if got := text(line, "warehouse_id"); got == "" {
			t.Fatalf("line %d warehouse_id is empty", i)
		}
		if got := text(line, "material_id"); got == "" {
			t.Fatalf("line %d material_id is empty", i)
		}
		if text(line, "warehouse_name") == "" || text(line, "material_code") == "" || text(line, "material_name") == "" {
			t.Fatalf("line %d has empty joined names: %v", i, line)
		}
		for _, key := range []string{"opening_qty", "inbound_qty", "outbound_qty", "closing_qty"} {
			stage4CExpectFormat(t, line, key, stage4CQuantity6Pattern)
			if key != "closing_qty" {
				sums[key+"_sum"] += number(t, line, key)
			}
		}
		for _, key := range []string{"opening_value", "inbound_value", "outbound_value", "adjustment_value", "closing_value", "cogs_amount"} {
			stage4CExpectFormat(t, line, key, stage4CAmount4Pattern)
			sums[key] += number(t, line, key)
		}
		if got := number(t, line, "closing_qty"); !nearlyEqual(got,
			number(t, line, "opening_qty")+number(t, line, "inbound_qty")-number(t, line, "outbound_qty")) {
			t.Fatalf("line %d closing_qty = %v, want opening + inbound - outbound", i, got)
		}
		if got := number(t, line, "closing_value"); !nearlyEqual(got,
			number(t, line, "opening_value")+number(t, line, "inbound_value")-number(t, line, "outbound_value")+number(t, line, "adjustment_value")) {
			t.Fatalf("line %d closing_value = %v, want opening + inbound - outbound + adjustment", i, got)
		}
	}

	for _, key := range []string{"opening_value", "inbound_value", "outbound_value", "adjustment_value", "closing_value", "cogs_amount"} {
		if got, want := number(t, snapshot, key), sums[key]; !nearlyEqual(got, want) {
			t.Fatalf("header %s = %v, want line sum %v", key, got, want)
		}
	}
	if math.Abs(number(t, snapshot, "inventory_difference")) > 0.01+0.0001 {
		t.Logf("cost period inventory_difference = %v (reported, not required to be zero)",
			number(t, snapshot, "inventory_difference"))
	}
}

// stage4C2ExpectGLDifference independently re-derives the snapshot's GL
// inventory and COGS values from the trial balance instead of trusting the
// fields returned by the cost period endpoints.
func stage4C2ExpectGLDifference(t *testing.T, c *client, snapshot map[string]any, periodStart, periodEnd string) {
	t.Helper()
	report := c.mustGet(
		"/finance/reports/trial-balance?start_date="+periodStart+"&end_date="+periodEnd,
		http.StatusOK,
	)
	inventoryRow := findTrialRow(t, report, "1405")
	cogsRow := findTrialRow(t, report, "6401")

	if got, want := number(t, inventoryRow, "closing"), number(t, snapshot, "gl_inventory_value"); !nearlyEqual(got, want) {
		t.Fatalf("trial balance 1405 closing = %v, cost period gl_inventory_value = %v", got, want)
	}
	cogsNet := number(t, cogsRow, "period_debit") - number(t, cogsRow, "period_credit")
	if want := number(t, snapshot, "gl_cogs_amount"); !nearlyEqual(cogsNet, want) {
		t.Fatalf("trial balance 6401 period net = %v, cost period gl_cogs_amount = %v", cogsNet, want)
	}
}

func stage4C2CreateSalesOrder(
	t *testing.T,
	c *client,
	customerID, warehouseID, materialID, taxID, quantity, unitPrice, remark string,
) (string, string) {
	t.Helper()
	order := c.mustPost("/sales/orders", map[string]any{
		"customer_id":  customerID,
		"warehouse_id": warehouseID,
		"order_date":   time.Now().UTC().Format("2006-01-02"),
		"currency":     "CNY",
		"remark":       remark,
		"lines": []map[string]any{
			{"material_id": materialID, "quantity": quantity, "unit_price": unitPrice, "tax_rate_id": taxID},
		},
	}, http.StatusCreated)
	orderID := text(order, "id")
	c.mustPost("/sales/orders/"+orderID+"/submit", nil, http.StatusOK)
	c.mustPost("/sales/orders/"+orderID+"/approve", nil, http.StatusOK)
	detail := c.mustGet("/sales/orders/"+orderID, http.StatusOK)
	lines := stage4CItems(t, detail, "lines")
	if len(lines) != 1 {
		t.Fatalf("pending sales order %s lines = %d, want 1", orderID, len(lines))
	}
	return orderID, text(lines[0], "id")
}

func stage4C2CreatePurchaseOrder(
	t *testing.T,
	c *client,
	supplierID, warehouseID, materialID, taxID, quantity, unitPrice, remark string,
) (string, string) {
	t.Helper()
	order := c.mustPost("/purchase/orders", map[string]any{
		"supplier_id":        supplierID,
		"warehouse_id":       warehouseID,
		"order_date":         time.Now().UTC().Format("2006-01-02"),
		"currency":           "CNY",
		"price_includes_tax": false,
		"remark":             remark,
		"lines": []map[string]any{
			{"material_id": materialID, "quantity": quantity, "unit_price": unitPrice, "tax_rate_id": taxID},
		},
	}, http.StatusCreated)
	orderID := text(order, "id")
	c.mustPost("/purchase/orders/"+orderID+"/submit", nil, http.StatusOK)
	c.mustPost("/purchase/orders/"+orderID+"/approve", nil, http.StatusOK)
	detail := c.mustGet("/purchase/orders/"+orderID, http.StatusOK)
	lines := stage4CItems(t, detail, "lines")
	if len(lines) != 1 {
		t.Fatalf("pending purchase order %s lines = %d, want 1", orderID, len(lines))
	}
	return orderID, text(lines[0], "id")
}
