//go:build integration

package api_test

import (
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"sync"
	"testing"
	"time"
)

// TestStage4D2 exercises material batch/serial/shelf-life tracking, FEFO/FIFO
// allocation, returns restoration, traceability APIs, tracked-material guards
// and the freeze/period/idempotency/concurrency constraints.
func TestStage4D2(t *testing.T) {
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

	t.Run("material tracking flags validation and legacy flow", func(t *testing.T) {
		// Omitting tracking fields on creation must default to false/false/0.
		plain := admin.mustPost("/masterdata/materials", map[string]any{
			"code": stage4BUnique("4D2-PL"), "name": "Stage 4D2 4D2-PL",
			"unit_id": unitID, "tax_rate_id": vat0ID,
		}, http.StatusCreated)
		stage4D2ExpectMaterialFlags(t, plain, false, false, 0)
		plainID := text(plain, "id")

		admin.expectError(http.MethodPost, "/masterdata/materials", map[string]any{
			"code": stage4BUnique("4D2-BAD-SH"), "name": "bad shelf", "unit_id": unitID, "tax_rate_id": vat0ID,
			"batch_managed": false, "shelf_life_days": 30,
		}, http.StatusBadRequest, "BAD_REQUEST")
		admin.expectError(http.MethodPost, "/masterdata/materials", map[string]any{
			"code": stage4BUnique("4D2-NEG-SH"), "name": "negative shelf", "unit_id": unitID, "tax_rate_id": vat0ID,
			"batch_managed": true, "shelf_life_days": -1,
		}, http.StatusBadRequest, "BAD_REQUEST")

		tracked := stage4D2CreateMaterial(t, admin, unitID, vat0ID, "4D2-TRK", true, true, 30)
		stage4D2ExpectMaterialFlags(t, tracked, true, true, 30)
		trackedID := text(tracked, "id")

		admin.expectError(http.MethodPut, "/masterdata/materials/"+trackedID,
			stage4D2MaterialUpdateBody(tracked, map[string]any{"batch_managed": false}), http.StatusBadRequest, "BAD_REQUEST")
		admin.expectError(http.MethodPut, "/masterdata/materials/"+trackedID,
			stage4D2MaterialUpdateBody(tracked, map[string]any{"serial_managed": false}), http.StatusBadRequest, "BAD_REQUEST")
		admin.expectError(http.MethodPut, "/masterdata/materials/"+trackedID,
			stage4D2MaterialUpdateBody(tracked, map[string]any{"shelf_life_days": -5}), http.StatusBadRequest, "BAD_REQUEST")
		admin.expectError(http.MethodPut, "/masterdata/materials/"+plainID,
			stage4D2MaterialUpdateBody(plain, map[string]any{"shelf_life_days": 10}), http.StatusBadRequest, "BAD_REQUEST")

		updated := stage4D2Put(t, admin, "/masterdata/materials/"+trackedID,
			stage4D2MaterialUpdateBody(tracked, map[string]any{"shelf_life_days": 45}))
		stage4D2ExpectMaterialFlags(t, updated, true, true, 45)
		listed := findItem(listItems(admin, "/masterdata/materials?keyword="+url.QueryEscape(text(tracked, "code"))+"&page_size=20", http.StatusOK), "id", trackedID)
		if listed == nil {
			t.Fatalf("tracked material %s not found in list", trackedID)
		}
		stage4D2ExpectMaterialFlags(t, listed, true, true, 45)
		detail := admin.mustGet("/masterdata/materials/"+trackedID, http.StatusOK)
		stage4D2ExpectMaterialFlags(t, detail, true, true, 45)

		// Legacy untracked material receipt and shipment keep the old contract.
		legacyWh, _ := stage4D1Warehouse(t, admin, "4D2-LEG")
		poID, poLineID := stage4D2PurchaseOrder(t, admin, supplierID, legacyWh, plainID, vat0ID, "2", "10", "4d2 legacy")
		admin.expectError(http.MethodPost, "/purchase/orders/"+poID+"/receive",
			stage4D2ReceiveBody(poLineID, "1", stage4BUnique("BADB"), "", "", nil), http.StatusBadRequest, "BATCH_INVALID")
		admin.expectError(http.MethodPost, "/purchase/orders/"+poID+"/receive",
			stage4D2ReceiveBody(poLineID, "1", "", "", "", []string{stage4BUnique("BADSN")}), http.StatusBadRequest, "SERIAL_INVALID")
		admin.expectError(http.MethodPost, "/purchase/orders/"+poID+"/receive",
			stage4D2ReceiveBody(poLineID, "1", "", todayUTC(), "", nil), http.StatusBadRequest, "BATCH_INVALID")
		if row := stage4D1BalanceMaybe(t, admin, legacyWh, plainID); row != nil {
			t.Fatalf("failed legacy receipts changed balance: %v", row)
		}
		receipt := stage4D2ReceiveOK(t, admin, poID, poLineID, "2", "", "", "", nil)
		receiptLine := stage4D2Lines(t, receipt)[0]
		if text(receiptLine, "batch_id") != "" || text(receiptLine, "batch_no") != "" ||
			receiptLine["production_date"] != nil || receiptLine["expiry_date"] != nil || receiptLine["serials"] != nil {
			t.Fatalf("legacy receipt line lot fields = %v, want empty/null", receiptLine)
		}
		stage4D1ExpectBalance(t, admin, legacyWh, plainID, 2, 0, 2)

		soID, soLineID := stage4D2SalesOrder(t, admin, customerID, legacyWh, plainID, vat0ID, "2", "20", "4d2 legacy ship")
		shipment := stage4D2ShipOK(t, admin, soID, soLineID, "1", nil)
		shipLine := stage4D2Lines(t, shipment)[0]
		if shipLine["batches"] != nil || shipLine["serials"] != nil {
			t.Fatalf("legacy shipment line lot fields = %v, want absent", shipLine)
		}
		admin.expectError(http.MethodPost, "/sales/orders/"+soID+"/ship",
			stage4D2ShipBody(soLineID, "1", []string{stage4BUnique("BADSN")}), http.StatusBadRequest, "SERIAL_INVALID")
		orderDetail := admin.mustGet("/sales/orders/"+soID, http.StatusOK)
		if got := number(t, stage4D2Lines(t, orderDetail)[0], "shipped_qty"); !nearlyEqual(got, 1) {
			t.Fatalf("legacy order shipped_qty = %v, want 1", got)
		}
		if items := listItems(admin, "/inventory/batches?material_id="+plainID+"&page_size=50", http.StatusOK); len(items) != 0 {
			t.Fatalf("legacy material batches = %v, want empty", items)
		}
		if items := listItems(admin, "/inventory/serials?material_id="+plainID+"&page_size=50", http.StatusOK); len(items) != 0 {
			t.Fatalf("legacy material serials = %v, want empty", items)
		}
		stage4D1ExpectBalance(t, admin, legacyWh, plainID, 1, 0, 1)
	})

	t.Run("batch receipt dates balances and queries", func(t *testing.T) {
		whID, _ := stage4D1Warehouse(t, admin, "4D2-BR")
		otherWh, _ := stage4D1Warehouse(t, admin, "4D2-BR-OTHER")
		material := stage4D2CreateMaterial(t, admin, unitID, vat0ID, "4D2-BR-M", true, false, 30)
		matID := text(material, "id")
		batchNo := stage4BUnique("B-AUTO")
		production := todayUTC()
		expectedExpiry := stage4D2DateOffset(30)

		poID, lineID := stage4D2PurchaseOrder(t, admin, supplierID, whID, matID, vat0ID, "5", "10", "4d2 batch auto expiry")
		receipt := stage4D2ReceiveOK(t, admin, poID, lineID, "3", batchNo, production, "", nil)
		line := stage4D2Lines(t, receipt)[0]
		batchID := text(line, "batch_id")
		if batchID == "" || text(line, "batch_no") != batchNo ||
			text(line, "production_date") != production || text(line, "expiry_date") != expectedExpiry {
			t.Fatalf("auto expiry receipt line = %v, want batch=%s prod=%s exp=%s", line, batchNo, production, expectedExpiry)
		}
		row := stage4D2FindBatchRow(t, admin, matID, batchNo)
		if text(row, "on_hand") != "3.000000" || text(row, "production_date") != production ||
			text(row, "expiry_date") != expectedExpiry || stage4D2Bool(t, row, "expired") ||
			text(row, "status") != "active" || text(row, "material_code") != text(material, "code") ||
			text(row, "warehouse_name") == "" || text(row, "created_at") == "" || text(row, "updated_at") == "" {
			t.Fatalf("batch row = %v", row)
		}
		stage4D1ExpectBalance(t, admin, whID, matID, 3, 0, 3)

		po2, line2 := stage4D2PurchaseOrder(t, admin, supplierID, whID, matID, vat0ID, "2", "22", "4d2 batch merge")
		receipt2 := stage4D2ReceiveOK(t, admin, po2, line2, "2", batchNo, production, expectedExpiry, nil)
		line2Data := stage4D2Lines(t, receipt2)[0]
		if text(line2Data, "batch_id") != batchID || text(line2Data, "expiry_date") != expectedExpiry {
			t.Fatalf("merged batch receipt line = %v", line2Data)
		}
		if got := text(stage4D2FindBatchRow(t, admin, matID, batchNo), "on_hand"); got != "5.000000" {
			t.Fatalf("merged batch on_hand = %s, want 5.000000", got)
		}
		stage4D1ExpectBalance(t, admin, whID, matID, 5, 0, 5)

		po3, line3 := stage4D2PurchaseOrder(t, admin, supplierID, whID, matID, vat0ID, "1", "10", "4d2 batch conflict")
		admin.expectError(http.MethodPost, "/purchase/orders/"+po3+"/receive",
			stage4D2ReceiveBody(line3, "1", batchNo, stage4D2DateOffset(1), stage4D2DateOffset(20), nil),
			http.StatusConflict, "BATCH_CONFLICT")
		if got := text(stage4D2FindBatchRow(t, admin, matID, batchNo), "on_hand"); got != "5.000000" {
			t.Fatalf("batch on_hand after conflict = %s, want 5.000000", got)
		}
		conflictOrder := admin.mustGet("/purchase/orders/"+po3, http.StatusOK)
		if got := number(t, stage4D2Lines(t, conflictOrder)[0], "received_qty"); got != 0 {
			t.Fatalf("order received_qty after conflict = %v, want 0", got)
		}
		stage4D1ExpectBalance(t, admin, whID, matID, 5, 0, 5)

		// Missing dates on a shelf-life material and reverse date range are invalid.
		po4, line4 := stage4D2PurchaseOrder(t, admin, supplierID, whID, matID, vat0ID, "1", "10", "4d2 batch no date")
		noDateBatch := stage4BUnique("B-NODATE")
		admin.expectError(http.MethodPost, "/purchase/orders/"+po4+"/receive",
			stage4D2ReceiveBody(line4, "1", noDateBatch, "", "", nil), http.StatusBadRequest, "BATCH_INVALID")
		stage4D2AssertNoBatch(t, admin, matID, noDateBatch)
		admin.expectError(http.MethodPost, "/purchase/orders/"+po4+"/receive",
			stage4D2ReceiveBody(line4, "1", stage4BUnique("B-BADDATE"), todayUTC(), stage4D2DateOffset(-1), nil),
			http.StatusBadRequest, "BATCH_INVALID")

		// Batch dates can be filled on an existing batch but never overwritten.
		fillMat := stage4D2CreateMaterial(t, admin, unitID, vat0ID, "4D2-FILL", true, false, 0)
		fillMatID := text(fillMat, "id")
		fillBatch := stage4BUnique("B-FILL")
		fpo1, fl1 := stage4D2PurchaseOrder(t, admin, supplierID, whID, fillMatID, vat0ID, "1", "10", "4d2 fill initial")
		stage4D2ReceiveOK(t, admin, fpo1, fl1, "1", fillBatch, "", "", nil)
		fillRow := stage4D2FindBatchRow(t, admin, fillMatID, fillBatch)
		if fillRow["production_date"] != nil || fillRow["expiry_date"] != nil {
			t.Fatalf("fill batch initial dates = %v, want null", fillRow)
		}
		fpo2, fl2 := stage4D2PurchaseOrder(t, admin, supplierID, whID, fillMatID, vat0ID, "1", "10", "4d2 fill dates")
		fillReceipt := stage4D2ReceiveOK(t, admin, fpo2, fl2, "1", fillBatch, "2025-01-15", "2025-12-31", nil)
		if got := text(stage4D2Lines(t, fillReceipt)[0], "expiry_date"); got != "2025-12-31" {
			t.Fatalf("filled expiry_date = %q, want 2025-12-31", got)
		}
		fillRow = stage4D2FindBatchRow(t, admin, fillMatID, fillBatch)
		if text(fillRow, "production_date") != "2025-01-15" || text(fillRow, "expiry_date") != "2025-12-31" {
			t.Fatalf("filled batch dates = %v", fillRow)
		}
		fpo3, fl3 := stage4D2PurchaseOrder(t, admin, supplierID, whID, fillMatID, vat0ID, "1", "10", "4d2 fill conflict")
		admin.expectError(http.MethodPost, "/purchase/orders/"+fpo3+"/receive",
			stage4D2ReceiveBody(fl3, "1", fillBatch, "2025-01-15", "2026-01-31", nil),
			http.StatusConflict, "BATCH_CONFLICT")

		// Queries, ordering and filters on batches.
		expMat := stage4D2CreateMaterial(t, admin, unitID, vat0ID, "4D2-BQ", true, false, 0)
		expMatID := text(expMat, "id")
		expBatch := stage4BUnique("B-EXP")
		soonBatch := stage4BUnique("B-SOON")
		nullBatch := stage4BUnique("B-NULL")
		stage4D2CreateBatchStock(t, admin, supplierID, whID, expMatID, vat0ID, "2", "10", expBatch, "2020-01-01", "2020-06-01")
		stage4D2CreateBatchStock(t, admin, supplierID, whID, expMatID, vat0ID, "1", "10", soonBatch, "", stage4D2DateOffset(5))
		stage4D2CreateBatchStock(t, admin, supplierID, whID, expMatID, vat0ID, "1", "10", nullBatch, "", "")

		items := listItems(admin, "/inventory/batches?material_id="+expMatID+"&page_size=100", http.StatusOK)
		if len(items) != 3 {
			t.Fatalf("expiry material batch count = %d, want 3", len(items))
		}
		if text(items[0], "batch_no") != expBatch || text(items[1], "batch_no") != soonBatch || text(items[2], "batch_no") != nullBatch {
			t.Fatalf("batch ordering = [%s, %s, %s], want [%s, %s, %s]",
				text(items[0], "batch_no"), text(items[1], "batch_no"), text(items[2], "batch_no"),
				expBatch, soonBatch, nullBatch)
		}
		if !stage4D2Bool(t, items[0], "expired") || stage4D2Bool(t, items[1], "expired") || stage4D2Bool(t, items[2], "expired") {
			t.Fatalf("batch expired flags = %v/%v/%v, want true/false/false",
				stage4D2Bool(t, items[0], "expired"), stage4D2Bool(t, items[1], "expired"), stage4D2Bool(t, items[2], "expired"))
		}
		if text(items[0], "on_hand") != "2.000000" || text(items[1], "on_hand") != "1.000000" ||
			items[2]["production_date"] != nil || items[2]["expiry_date"] != nil {
			t.Fatalf("batch query fields = %v / %v / %v", items[0], items[1], items[2])
		}
		expiredItems := listItems(admin, "/inventory/batches?material_id="+expMatID+"&expired=true&page_size=100", http.StatusOK)
		if len(expiredItems) != 1 || text(expiredItems[0], "batch_no") != expBatch {
			t.Fatalf("expired batch filter = %v", expiredItems)
		}
		activeItems := listItems(admin, "/inventory/batches?material_id="+expMatID+"&expired=false&page_size=100", http.StatusOK)
		if len(activeItems) != 2 {
			t.Fatalf("non-expired batch filter count = %d, want 2", len(activeItems))
		}
		beforeItems := listItems(admin, "/inventory/batches?material_id="+expMatID+"&expiry_before="+stage4D2DateOffset(5)+"&page_size=100", http.StatusOK)
		if len(beforeItems) != 2 {
			t.Fatalf("expiry_before batch filter count = %d, want 2", len(beforeItems))
		}
		keywordItems := listItems(admin, "/inventory/batches?material_id="+expMatID+"&keyword="+url.QueryEscape("SOON")+"&page_size=100", http.StatusOK)
		if len(keywordItems) != 1 || text(keywordItems[0], "batch_no") != soonBatch {
			t.Fatalf("batch keyword filter = %v", keywordItems)
		}
		if otherItems := listItems(admin, "/inventory/batches?material_id="+expMatID+"&warehouse_id="+otherWh+"&page_size=100", http.StatusOK); len(otherItems) != 0 {
			t.Fatalf("batch warehouse filter unexpectedly returned %v", otherItems)
		}
		admin.expectError(http.MethodGet, "/inventory/batches?material_id=bad", nil, http.StatusBadRequest, "BAD_REQUEST")
		admin.expectError(http.MethodGet, "/inventory/batches?expired=maybe", nil, http.StatusBadRequest, "BAD_REQUEST")
		admin.expectError(http.MethodGet, "/inventory/batches?expiry_before=bad", nil, http.StatusBadRequest, "BAD_REQUEST")
	})

	t.Run("batch FEFO shipment FIFO ties and expired guard", func(t *testing.T) {
		whID, _ := stage4D1Warehouse(t, admin, "4D2-FEFO")
		material := stage4D2CreateMaterial(t, admin, unitID, vat0ID, "4D2-FEFO-M", true, false, 0)
		matID := text(material, "id")
		tag := stage4BUnique("B")
		earlyBatch := tag + "-EARLY"
		sameBatch := tag + "-SAME"
		lateBatch := tag + "-LATE"
		noExpBatch := tag + "-NOEXP"

		orderID, lineID := stage4D2PurchaseOrder(t, admin, supplierID, whID, matID, vat0ID, "12", "10", "4d2 fefo stock")
		stage4D2ReceiveOK(t, admin, orderID, lineID, "3", earlyBatch, "", stage4D2DateOffset(10), nil)
		stage4D2ReceiveOK(t, admin, orderID, lineID, "2", sameBatch, "", stage4D2DateOffset(10), nil)
		stage4D2ReceiveOK(t, admin, orderID, lineID, "4", lateBatch, "", stage4D2DateOffset(30), nil)
		stage4D2ReceiveOK(t, admin, orderID, lineID, "2", noExpBatch, "", "", nil)
		stage4D1ExpectBalance(t, admin, whID, matID, 11, 0, 11)

		soID, soLineID := stage4D2SalesOrder(t, admin, customerID, whID, matID, vat0ID, "5", "20", "4d2 fefo ship")
		shipment := stage4D2ShipOK(t, admin, soID, soLineID, "5", nil)
		shipLine := stage4D2Lines(t, shipment)[0]
		stage4D2AssertAllocations(t, "FEFO allocations", shipLine, map[string]float64{earlyBatch: 3, sameBatch: 2})
		if shipLine["serials"] != nil {
			t.Fatalf("batch-only shipment serials = %v, want absent", shipLine["serials"])
		}
		stage4D1ExpectBalance(t, admin, whID, matID, 6, 0, 6)
		stage4D2AssertBatchOnHand(t, admin, matID, earlyBatch, 0)
		stage4D2AssertBatchOnHand(t, admin, matID, sameBatch, 0)
		stage4D2AssertBatchOnHand(t, admin, matID, lateBatch, 4)
		stage4D2AssertBatchOnHand(t, admin, matID, noExpBatch, 2)

		shipments := listItems(admin, "/sales/shipments?order_id="+soID+"&page_size=20", http.StatusOK)
		if len(shipments) != 1 {
			t.Fatalf("shipments for order = %d, want 1", len(shipments))
		}
		detailLine := stage4D2Lines(t, shipments[0])[0]
		stage4D2AssertAllocations(t, "shipment detail allocations", detailLine, map[string]float64{earlyBatch: 3, sameBatch: 2})

		earlyRow := stage4D2FindBatchRow(t, admin, matID, earlyBatch)
		trace := stage4D2TraceBatch(t, admin, text(earlyRow, "batch_id"))
		if trace["serial"] != nil || trace["batch"] == nil {
			t.Fatalf("batch trace batch/serial = %v/%v", trace["batch"], trace["serial"])
		}
		batchInfo := trace["batch"].(map[string]any)
		if text(batchInfo, "batch_no") != earlyBatch || text(batchInfo, "material_id") != matID ||
			text(batchInfo, "expiry_date") != stage4D2DateOffset(10) || text(batchInfo, "status") != "active" {
			t.Fatalf("batch trace info = %v", batchInfo)
		}
		movements := stage4D2TraceMovements(t, trace)
		if len(movements) != 2 {
			t.Fatalf("early batch trace movements = %d, want 2: %v", len(movements), movements)
		}
		seenIn, seenOut := false, false
		for _, movement := range movements {
			if text(movement, "source") != "batch" || text(movement, "serial_no") != "" ||
				text(movement, "batch_no") != earlyBatch || text(movement, "expiry_date") != stage4D2DateOffset(10) ||
				text(movement, "warehouse_id") != whID || text(movement, "warehouse_name") == "" ||
				text(movement, "biz_code") == "" || text(movement, "line_id") == "" ||
				text(movement, "original_line_id") == "" || text(movement, "biz_date") != todayUTC() ||
				text(movement, "occurred_at") == "" || text(movement, "quantity") != "3.000000" {
				t.Fatalf("early batch movement = %v", movement)
			}
			switch text(movement, "event_type") {
			case "purchase_receipt":
				if text(movement, "direction") != "in" {
					t.Fatalf("receipt movement direction = %v", movement)
				}
				seenIn = true
			case "sales_shipment":
				if text(movement, "direction") != "out" || text(movement, "biz_id") != text(shipment, "id") {
					t.Fatalf("shipment movement = %v", movement)
				}
				seenOut = true
			default:
				t.Fatalf("unexpected early batch movement = %v", movement)
			}
		}
		if !seenIn || !seenOut {
			t.Fatalf("early batch trace movements missing receipt/shipment: %v", movements)
		}

		// Another shipment exhausts the later batch and falls through to the
		// no-expiry batch, which must sort last in FEFO order.
		so2ID, so2LineID := stage4D2SalesOrder(t, admin, customerID, whID, matID, vat0ID, "6", "20", "4d2 fefo null expiry last")
		shipment2 := stage4D2ShipOK(t, admin, so2ID, so2LineID, "6", nil)
		stage4D2AssertAllocations(t, "FEFO null-last allocations", stage4D2Lines(t, shipment2)[0], map[string]float64{lateBatch: 4, noExpBatch: 2})
		stage4D1ExpectBalance(t, admin, whID, matID, 0, 0, 0)
		stage4D2AssertBatchOnHand(t, admin, matID, lateBatch, 0)
		stage4D2AssertBatchOnHand(t, admin, matID, noExpBatch, 0)

		// Expired batches are never auto-allocated; if only expired stock covers
		// the quantity the request fails with BATCH_EXPIRED.
		expWh, _ := stage4D1Warehouse(t, admin, "4D2-EXP")
		expMaterial := stage4D2CreateMaterial(t, admin, unitID, vat0ID, "4D2-EXP-M", true, false, 0)
		expMatID := text(expMaterial, "id")
		expBatch := stage4BUnique("B-EXPIRED")
		validBatch := stage4BUnique("B-VALID")
		stage4D2CreateBatchStock(t, admin, supplierID, expWh, expMatID, vat0ID, "4", "10", expBatch, "2019-12-01", "2020-01-01")
		stage4D2CreateBatchStock(t, admin, supplierID, expWh, expMatID, vat0ID, "1", "10", validBatch, "", stage4D2DateOffset(30))

		blockedOrder, blockedLine := stage4D2SalesOrder(t, admin, customerID, expWh, expMatID, vat0ID, "5", "20", "4d2 expired blocked")
		admin.expectError(http.MethodPost, "/sales/orders/"+blockedOrder+"/ship",
			stage4D2ShipBody(blockedLine, "5", nil), http.StatusConflict, "BATCH_EXPIRED")
		stage4D1ExpectBalance(t, admin, expWh, expMatID, 5, 0, 5)
		blockedDetail := admin.mustGet("/sales/orders/"+blockedOrder, http.StatusOK)
		if got := number(t, stage4D2Lines(t, blockedDetail)[0], "shipped_qty"); got != 0 {
			t.Fatalf("expired blocked order shipped_qty = %v, want 0", got)
		}
		stage4D2AssertBatchOnHand(t, admin, expMatID, expBatch, 4)

		validOrder, validLine := stage4D2SalesOrder(t, admin, customerID, expWh, expMatID, vat0ID, "1", "20", "4d2 valid batch only")
		validShipment := stage4D2ShipOK(t, admin, validOrder, validLine, "1", nil)
		stage4D2AssertAllocations(t, "valid batch allocation", stage4D2Lines(t, validShipment)[0], map[string]float64{validBatch: 1})
		stage4D1ExpectBalance(t, admin, expWh, expMatID, 4, 0, 4)
		stage4D2AssertBatchOnHand(t, admin, expMatID, expBatch, 4)
		stage4D2AssertBatchOnHand(t, admin, expMatID, validBatch, 0)

		allExpiredOrder, allExpiredLine := stage4D2SalesOrder(t, admin, customerID, expWh, expMatID, vat0ID, "4", "20", "4d2 only expired left")
		admin.expectError(http.MethodPost, "/sales/orders/"+allExpiredOrder+"/ship",
			stage4D2ShipBody(allExpiredLine, "4", nil), http.StatusConflict, "BATCH_EXPIRED")
		stage4D1ExpectBalance(t, admin, expWh, expMatID, 4, 0, 4)
	})

	t.Run("serial lifecycle shipment returns trace and serial-only flow", func(t *testing.T) {
		whID, _ := stage4D1Warehouse(t, admin, "4D2-SER")
		material := stage4D2CreateMaterial(t, admin, unitID, vat0ID, "4D2-SER-M", true, true, 0)
		matID := text(material, "id")
		tag := stage4BUnique("4D2S")
		batchLate := tag + "-LATE"
		batchEarly := tag + "-EARLY"
		s1, s2, s3, s4 := tag+"-S1", tag+"-S2", tag+"-S3", tag+"-S4"

		poID, poLineID := stage4D2PurchaseOrder(t, admin, supplierID, whID, matID, vat0ID, "4", "10", "4d2 serial stock")
		receipt1 := stage4D2ReceiveOK(t, admin, poID, poLineID, "2", batchLate, "", stage4D2DateOffset(30), []string{s3, s4})
		receipt1Line := stage4D2Lines(t, receipt1)[0]
		if text(receipt1Line, "batch_no") != batchLate {
			t.Fatalf("serial receipt 1 line = %v", receipt1Line)
		}
		stage4D2AssertSet(t, "receipt late serials", stage4D2StringList(t, receipt1Line, "serials"), s3, s4)
		receipt2 := stage4D2ReceiveOK(t, admin, poID, poLineID, "2", batchEarly, "", stage4D2DateOffset(10), []string{s1, s2})
		receipt2Line := stage4D2Lines(t, receipt2)[0]
		stage4D2AssertSet(t, "receipt early serials", stage4D2StringList(t, receipt2Line, "serials"), s1, s2)
		earlyBatchID := text(stage4D2FindBatchRow(t, admin, matID, batchEarly), "batch_id")

		// Receipt validation failures roll back batch/serial/stock changes.
		dupOrder, dupLine := stage4D2PurchaseOrder(t, admin, supplierID, whID, matID, vat0ID, "1", "10", "4d2 serial dup")
		dupBatch := tag + "-DUP"
		admin.expectError(http.MethodPost, "/purchase/orders/"+dupOrder+"/receive",
			stage4D2ReceiveBody(dupLine, "1", dupBatch, "", "", []string{s1}), http.StatusConflict, "SERIAL_EXISTS")
		stage4D2AssertNoBatch(t, admin, matID, dupBatch)
		stage4D1ExpectBalance(t, admin, whID, matID, 4, 0, 4)

		countOrder, countLine := stage4D2PurchaseOrder(t, admin, supplierID, whID, matID, vat0ID, "2", "10", "4d2 serial count")
		admin.expectError(http.MethodPost, "/purchase/orders/"+countOrder+"/receive",
			stage4D2ReceiveBody(countLine, "2", tag+"-COUNT", "", "", []string{tag + "-ONLY"}), http.StatusBadRequest, "SERIAL_INVALID")
		stage4D2AssertNoBatch(t, admin, matID, tag+"-COUNT")
		admin.expectError(http.MethodPost, "/purchase/orders/"+countOrder+"/receive",
			stage4D2ReceiveBody(countLine, "2", tag+"-DUPSN", "", "", []string{tag + "-D1", tag + "-D1"}), http.StatusBadRequest, "SERIAL_INVALID")
		stage4D2AssertNoBatch(t, admin, matID, tag+"-DUPSN")
		admin.expectError(http.MethodPost, "/purchase/orders/"+countOrder+"/receive",
			stage4D2ReceiveBody(countLine, "1", tag+"-NOSER", "", "", nil), http.StatusBadRequest, "SERIAL_INVALID")
		stage4D2AssertNoBatch(t, admin, matID, tag+"-NOSER")

		inStock := listItems(admin, "/inventory/serials?material_id="+matID+"&status=in_stock&page_size=100", http.StatusOK)
		if len(inStock) != 4 {
			t.Fatalf("in_stock serial count = %d, want 4", len(inStock))
		}
		s1Row := stage4D2FindSerialRow(t, admin, matID, s1)
		if text(s1Row, "batch_id") != earlyBatchID || text(s1Row, "batch_no") != batchEarly ||
			text(s1Row, "status") != "in_stock" || text(s1Row, "warehouse_id") != whID ||
			text(s1Row, "warehouse_name") == "" || text(s1Row, "material_code") != text(material, "code") ||
			text(s1Row, "created_at") == "" || text(s1Row, "updated_at") == "" {
			t.Fatalf("serial row = %v", s1Row)
		}
		if got := listItems(admin, "/inventory/serials?material_id="+matID+"&batch_id="+earlyBatchID+"&page_size=100", http.StatusOK); len(got) != 2 {
			t.Fatalf("serials by early batch = %d, want 2", len(got))
		}
		if got := listItems(admin, "/inventory/serials?material_id="+matID+"&status=shipped&page_size=100", http.StatusOK); len(got) != 0 {
			t.Fatalf("shipped serials before shipment = %d, want 0", len(got))
		}

		// Auto FEFO serial selection prefers the earliest-expiring batch.
		autoOrder, autoLine := stage4D2SalesOrder(t, admin, customerID, whID, matID, vat0ID, "2", "20", "4d2 auto serial ship")
		autoShipment := stage4D2ShipOK(t, admin, autoOrder, autoLine, "2", nil)
		autoShipLine := stage4D2Lines(t, autoShipment)[0]
		stage4D2AssertAllocations(t, "auto serial batch allocation", autoShipLine, map[string]float64{batchEarly: 2})
		stage4D2AssertSet(t, "auto selected serials", stage4D2StringList(t, autoShipLine, "serials"), s1, s2)
		stage4D1ExpectBalance(t, admin, whID, matID, 2, 0, 2)
		stage4D2AssertBatchOnHand(t, admin, matID, batchEarly, 0)
		stage4D2AssertBatchOnHand(t, admin, matID, batchLate, 2)

		shippedRow := stage4D2FindSerialRow(t, admin, matID, s1)
		if text(shippedRow, "status") != "shipped" || shippedRow["warehouse_id"] != nil || text(shippedRow, "warehouse_name") != "" {
			t.Fatalf("shipped serial row = %v", shippedRow)
		}
		shippedItems := listItems(admin, "/inventory/serials?material_id="+matID+"&status=shipped&page_size=100", http.StatusOK)
		if len(shippedItems) != 2 {
			t.Fatalf("shipped serial count = %d, want 2", len(shippedItems))
		}
		inStockAfter := listItems(admin, "/inventory/serials?material_id="+matID+"&status=in_stock&page_size=100", http.StatusOK)
		if len(inStockAfter) != 2 {
			t.Fatalf("in_stock serial count after auto ship = %d, want 2", len(inStockAfter))
		}

		// Explicit serial selection.
		explicitOrder, explicitLine := stage4D2SalesOrder(t, admin, customerID, whID, matID, vat0ID, "1", "20", "4d2 explicit serial ship")
		explicitShipment := stage4D2ShipOK(t, admin, explicitOrder, explicitLine, "1", []string{s4})
		explicitShipLine := stage4D2Lines(t, explicitShipment)[0]
		stage4D2AssertAllocations(t, "explicit serial batch allocation", explicitShipLine, map[string]float64{batchLate: 1})
		stage4D2AssertSet(t, "explicit selected serials", stage4D2StringList(t, explicitShipLine, "serials"), s4)
		stage4D1ExpectBalance(t, admin, whID, matID, 1, 0, 1)
		stage4D2AssertBatchOnHand(t, admin, matID, batchLate, 1)

		unavailOrder, unavailLine := stage4D2SalesOrder(t, admin, customerID, whID, matID, vat0ID, "1", "20", "4d2 unavailable serial")
		admin.expectError(http.MethodPost, "/sales/orders/"+unavailOrder+"/ship",
			stage4D2ShipBody(unavailLine, "1", []string{s1}), http.StatusConflict, "SERIAL_UNAVAILABLE")
		admin.expectError(http.MethodPost, "/sales/orders/"+unavailOrder+"/ship",
			stage4D2ShipBody(unavailLine, "1", []string{s3, s4}), http.StatusBadRequest, "SERIAL_INVALID")
		admin.expectError(http.MethodPost, "/sales/orders/"+unavailOrder+"/ship",
			stage4D2ShipBody(unavailLine, "1", []string{tag + "-NOPE"}), http.StatusConflict, "SERIAL_UNAVAILABLE")
		unavailDetail := admin.mustGet("/sales/orders/"+unavailOrder, http.StatusOK)
		if got := number(t, stage4D2Lines(t, unavailDetail)[0], "shipped_qty"); got != 0 {
			t.Fatalf("unavailable serial order shipped_qty = %v, want 0", got)
		}
		stage4D1ExpectBalance(t, admin, whID, matID, 1, 0, 1)

		// A serial in another warehouse is in stock but unavailable for this shipment.
		wwWh1, _ := stage4D1Warehouse(t, admin, "4D2-WW-A")
		wwWh2, _ := stage4D1Warehouse(t, admin, "4D2-WW-B")
		wwMat := stage4D2CreateMaterial(t, admin, unitID, vat0ID, "4D2-WW-M", true, true, 0)
		wwMatID := text(wwMat, "id")
		wwSerial1 := stage4BUnique("4D2WW1")
		wwSerial2 := stage4BUnique("4D2WW2")
		stage4D2CreateSerialStock(t, admin, supplierID, wwWh1, wwMatID, vat0ID, stage4BUnique("B-WW1"), []string{wwSerial1})
		stage4D2CreateSerialStock(t, admin, supplierID, wwWh2, wwMatID, vat0ID, stage4BUnique("B-WW2"), []string{wwSerial2})
		wwOrder, wwLine := stage4D2SalesOrder(t, admin, customerID, wwWh1, wwMatID, vat0ID, "1", "20", "4d2 wrong warehouse serial")
		admin.expectError(http.MethodPost, "/sales/orders/"+wwOrder+"/ship",
			stage4D2ShipBody(wwLine, "1", []string{wwSerial2}), http.StatusConflict, "SERIAL_UNAVAILABLE")
		stage4D1ExpectBalance(t, admin, wwWh1, wwMatID, 1, 0, 1)
		stage4D1ExpectBalance(t, admin, wwWh2, wwMatID, 1, 0, 1)
		wwDetail := admin.mustGet("/sales/orders/"+wwOrder, http.StatusOK)
		if got := number(t, stage4D2Lines(t, wwDetail)[0], "shipped_qty"); got != 0 {
			t.Fatalf("wrong warehouse serial order shipped_qty = %v, want 0", got)
		}
		if row := stage4D2FindSerialRow(t, admin, wwMatID, wwSerial2); text(row, "status") != "in_stock" || text(row, "warehouse_id") != wwWh2 {
			t.Fatalf("wrong warehouse serial changed state: %v", row)
		}

		// Sales return restores serials and original batch.
		autoShipmentID := text(autoShipment, "id")
		autoShipLineID := text(autoShipLine, "id")
		salesReturn := stage4D2SalesReturnOK(t, admin, autoShipmentID, autoShipLineID, "2", []string{s2, s1})
		returnLine := stage4D2Lines(t, salesReturn)[0]
		stage4D2AssertSet(t, "sales return serials", stage4D2StringList(t, returnLine, "serials"), s1, s2)
		stage4D2AssertBatchOnHand(t, admin, matID, batchEarly, 2)
		stage4D1ExpectBalance(t, admin, whID, matID, 3, 0, 3)
		returnedRow := stage4D2FindSerialRow(t, admin, matID, s1)
		if text(returnedRow, "status") != "in_stock" || text(returnedRow, "warehouse_id") != whID {
			t.Fatalf("serial after sales return = %v", returnedRow)
		}

		explicitShipmentID := text(explicitShipment, "id")
		explicitShipLineID := text(explicitShipLine, "id")
		admin.expectError(http.MethodPost, "/sales/shipments/"+explicitShipmentID+"/returns",
			stage4D2SalesReturnBody(explicitShipLineID, "1", nil), http.StatusBadRequest, "SERIAL_INVALID")
		admin.expectError(http.MethodPost, "/sales/shipments/"+explicitShipmentID+"/returns",
			stage4D2SalesReturnBody(explicitShipLineID, "1", []string{s3}), http.StatusConflict, "SERIAL_UNAVAILABLE")
		admin.expectError(http.MethodPost, "/sales/shipments/"+explicitShipmentID+"/returns",
			stage4D2SalesReturnBody(explicitShipLineID, "1", []string{s4, s3}), http.StatusBadRequest, "SERIAL_INVALID")
		stage4D1ExpectBalance(t, admin, whID, matID, 3, 0, 3)

		// Purchase return removes serial from stock and marks it returned to supplier.
		receipt1ID := text(receipt1, "id")
		receipt1LineID := text(receipt1Line, "id")
		receipt2LineID := text(receipt2Line, "id")
		purchaseReturn := stage4D2PurchaseReturnOK(t, admin, receipt1ID, receipt1LineID, "1", []string{s3})
		prLine := stage4D2Lines(t, purchaseReturn)[0]
		stage4D2AssertSet(t, "purchase return serials", stage4D2StringList(t, prLine, "serials"), s3)
		stage4D2AssertBatchOnHand(t, admin, matID, batchLate, 0)
		stage4D1ExpectBalance(t, admin, whID, matID, 2, 0, 2)
		prSerial := stage4D2FindSerialRow(t, admin, matID, s3)
		if text(prSerial, "status") != "returned_to_supplier" || prSerial["warehouse_id"] != nil {
			t.Fatalf("serial after purchase return = %v", prSerial)
		}
		returnedSupplierItems := listItems(admin, "/inventory/serials?material_id="+matID+"&status=returned_to_supplier&page_size=100", http.StatusOK)
		if len(returnedSupplierItems) != 1 || text(returnedSupplierItems[0], "serial_no") != s3 {
			t.Fatalf("returned_to_supplier serial list = %v", returnedSupplierItems)
		}
		receipt2ID := text(receipt2, "id")
		admin.expectError(http.MethodPost, "/purchase/receipts/"+receipt2ID+"/returns",
			stage4D2PurchaseReturnBody(receipt2LineID, "1", nil), http.StatusBadRequest, "SERIAL_INVALID")
		admin.expectError(http.MethodPost, "/purchase/receipts/"+receipt2ID+"/returns",
			stage4D2PurchaseReturnBody(receipt2LineID, "1", []string{s4}), http.StatusConflict, "SERIAL_UNAVAILABLE")
		admin.expectError(http.MethodPost, "/purchase/receipts/"+receipt2ID+"/returns",
			stage4D2PurchaseReturnBody(receipt2LineID, "1", []string{s1}), http.StatusConflict, "SERIAL_UNAVAILABLE")
		stage4D1ExpectBalance(t, admin, whID, matID, 2, 0, 2)

		// Serial traceability includes batch info and full event timeline.
		salesReturnID := text(salesReturn, "id")
		returnLineID := text(returnLine, "id")
		s1Trace := stage4D2TraceSerial(t, admin, s1)
		if s1Trace["batch"] == nil || s1Trace["serial"] == nil {
			t.Fatalf("serial trace batch/serial = %v/%v", s1Trace["batch"], s1Trace["serial"])
		}
		traceSerial := s1Trace["serial"].(map[string]any)
		if text(traceSerial, "serial_no") != s1 || text(traceSerial, "status") != "in_stock" ||
			text(traceSerial, "batch_id") != earlyBatchID || text(traceSerial, "batch_no") != batchEarly ||
			text(traceSerial, "warehouse_id") != whID || text(traceSerial, "warehouse_name") == "" {
			t.Fatalf("serial trace info = %v", traceSerial)
		}
		if traceBatch := s1Trace["batch"].(map[string]any); text(traceBatch, "batch_no") != batchEarly || text(traceBatch, "batch_id") != earlyBatchID {
			t.Fatalf("serial trace batch info = %v", traceBatch)
		}
		s1Movements := stage4D2TraceMovements(t, s1Trace)
		if len(s1Movements) != 3 {
			t.Fatalf("serial %s movements = %d, want 3: %v", s1, len(s1Movements), s1Movements)
		}
		eventCounts := map[string]int{}
		for _, movement := range s1Movements {
			if text(movement, "source") != "serial" || text(movement, "serial_no") != s1 ||
				text(movement, "quantity") != "1.000000" || text(movement, "batch_id") != earlyBatchID ||
				text(movement, "batch_no") != batchEarly || text(movement, "expiry_date") != stage4D2DateOffset(10) ||
				text(movement, "warehouse_id") != whID || text(movement, "biz_code") == "" ||
				text(movement, "line_id") == "" || text(movement, "original_line_id") == "" ||
				text(movement, "biz_date") != todayUTC() || text(movement, "occurred_at") == "" {
				t.Fatalf("serial trace movement = %v", movement)
			}
			key := text(movement, "event_type") + ":" + text(movement, "direction")
			eventCounts[key]++
			switch text(movement, "event_type") {
			case "sales_shipment":
				if text(movement, "line_id") != autoShipLineID || text(movement, "original_line_id") != autoShipLineID ||
					text(movement, "biz_id") != autoShipmentID {
					t.Fatalf("serial shipment movement lineage = %v", movement)
				}
			case "sales_return":
				if text(movement, "line_id") != returnLineID || text(movement, "original_line_id") != autoShipLineID ||
					text(movement, "biz_id") != salesReturnID {
					t.Fatalf("serial return movement lineage = %v", movement)
				}
			}
		}
		if eventCounts["purchase_receipt:in"] != 1 || eventCounts["sales_shipment:out"] != 1 || eventCounts["sales_return:in"] != 1 {
			t.Fatalf("serial s1 movement counts = %v", eventCounts)
		}
		s3Trace := stage4D2TraceSerial(t, admin, s3)
		s3Serial := s3Trace["serial"].(map[string]any)
		if text(s3Serial, "status") != "returned_to_supplier" || s3Serial["warehouse_id"] != nil || text(s3Serial, "batch_no") != batchLate {
			t.Fatalf("s3 serial trace info = %v", s3Serial)
		}
		s3Movements := stage4D2TraceMovements(t, s3Trace)
		if len(s3Movements) != 2 {
			t.Fatalf("s3 movements = %d, want 2: %v", len(s3Movements), s3Movements)
		}
		s3Counts := map[string]int{}
		for _, movement := range s3Movements {
			s3Counts[text(movement, "event_type")+":"+text(movement, "direction")]++
		}
		if s3Counts["purchase_receipt:in"] != 1 || s3Counts["purchase_return:out"] != 1 {
			t.Fatalf("s3 movement counts = %v", s3Counts)
		}

		// Serial-only material (no batch) keeps batch fields null and allocates no batch.
		soWh, _ := stage4D1Warehouse(t, admin, "4D2-SO")
		soMat := stage4D2CreateMaterial(t, admin, unitID, vat0ID, "4D2-SO-M", false, true, 0)
		soMatID := text(soMat, "id")
		soSerial := stage4BUnique("4D2SO")
		soPO, soPOLine := stage4D2PurchaseOrder(t, admin, supplierID, soWh, soMatID, vat0ID, "1", "5", "4d2 serial only")
		soReceipt := stage4D2ReceiveOK(t, admin, soPO, soPOLine, "1", "", "", "", []string{soSerial})
		soReceiptLine := stage4D2Lines(t, soReceipt)[0]
		if text(soReceiptLine, "batch_id") != "" || text(soReceiptLine, "batch_no") != "" {
			t.Fatalf("serial-only receipt batch fields = %v", soReceiptLine)
		}
		stage4D2AssertSet(t, "serial-only receipt serials", stage4D2StringList(t, soReceiptLine, "serials"), soSerial)
		if items := listItems(admin, "/inventory/batches?material_id="+soMatID+"&page_size=50", http.StatusOK); len(items) != 0 {
			t.Fatalf("serial-only material batches = %v, want empty", items)
		}
		soSerialRow := stage4D2FindSerialRow(t, admin, soMatID, soSerial)
		if soSerialRow["batch_id"] != nil || soSerialRow["batch_no"] != nil || text(soSerialRow, "status") != "in_stock" ||
			text(soSerialRow, "warehouse_id") != soWh {
			t.Fatalf("serial-only serial row = %v", soSerialRow)
		}
		soOrder, soOrderLine := stage4D2SalesOrder(t, admin, customerID, soWh, soMatID, vat0ID, "1", "10", "4d2 serial only ship")
		soShipment := stage4D2ShipOK(t, admin, soOrder, soOrderLine, "1", nil)
		soShipLine := stage4D2Lines(t, soShipment)[0]
		if soShipLine["batches"] != nil {
			t.Fatalf("serial-only shipment batches = %v, want absent", soShipLine["batches"])
		}
		stage4D2AssertSet(t, "serial-only shipment serials", stage4D2StringList(t, soShipLine, "serials"), soSerial)
		stage4D1ExpectBalance(t, admin, soWh, soMatID, 0, 0, 0)
		soTrace := stage4D2TraceSerial(t, admin, soSerial)
		if soTrace["batch"] != nil || soTrace["serial"] == nil {
			t.Fatalf("serial-only trace batch/serial = %v/%v", soTrace["batch"], soTrace["serial"])
		}
		if serialInfo := soTrace["serial"].(map[string]any); serialInfo["batch_id"] != nil || serialInfo["batch_no"] != nil {
			t.Fatalf("serial-only trace serial info = %v", serialInfo)
		}
		soMovements := stage4D2TraceMovements(t, soTrace)
		if len(soMovements) != 2 {
			t.Fatalf("serial-only movements = %d, want 2: %v", len(soMovements), soMovements)
		}
		for _, movement := range soMovements {
			if movement["batch_id"] != nil || movement["batch_no"] != nil || movement["expiry_date"] != nil ||
				text(movement, "serial_no") != soSerial || text(movement, "quantity") != "1.000000" {
				t.Fatalf("serial-only movement = %v", movement)
			}
		}
		// Serial-only returns restore the serial and then mark it returned to supplier.
		soReturn := stage4D2SalesReturnOK(t, admin, text(soShipment, "id"), text(soShipLine, "id"), "1", []string{soSerial})
		stage4D2AssertSet(t, "serial-only sales return serials", stage4D2StringList(t, stage4D2Lines(t, soReturn)[0], "serials"), soSerial)
		stage4D1ExpectBalance(t, admin, soWh, soMatID, 1, 0, 1)
		soReturnedRow := stage4D2FindSerialRow(t, admin, soMatID, soSerial)
		if text(soReturnedRow, "status") != "in_stock" || text(soReturnedRow, "warehouse_id") != soWh || soReturnedRow["batch_id"] != nil {
			t.Fatalf("serial-only after sales return = %v", soReturnedRow)
		}
		soFinalRow := stage4D2FindSerialRow(t, admin, soMatID, soSerial)
		if text(soFinalRow, "status") != "in_stock" || text(soFinalRow, "warehouse_id") != soWh || soFinalRow["batch_id"] != nil {
			t.Fatalf("serial-only after sales return = %v", soFinalRow)
		}
		soFinalTrace := stage4D2TraceSerial(t, admin, soSerial)
		if soFinalTrace["batch"] != nil {
			t.Fatalf("serial-only final trace batch = %v, want null", soFinalTrace["batch"])
		}
		soFinalMovements := stage4D2TraceMovements(t, soFinalTrace)
		if len(soFinalMovements) != 3 {
			t.Fatalf("serial-only final movements = %d, want 3: %v", len(soFinalMovements), soFinalMovements)
		}
		soFinalCounts := map[string]int{}
		for _, movement := range soFinalMovements {
			if movement["batch_id"] != nil || movement["batch_no"] != nil || movement["expiry_date"] != nil ||
				text(movement, "serial_no") != soSerial || text(movement, "quantity") != "1.000000" {
				t.Fatalf("serial-only final movement = %v", movement)
			}
			soFinalCounts[text(movement, "event_type")+":"+text(movement, "direction")]++
		}
		if soFinalCounts["purchase_receipt:in"] != 1 || soFinalCounts["sales_shipment:out"] != 1 || soFinalCounts["sales_return:in"] != 1 {
			t.Fatalf("serial-only final movement counts = %v", soFinalCounts)
		}
		// A second untouched serial-only unit can be returned to the supplier.
		soSerial2 := stage4BUnique("4D2SO2")
		soPO2, soPOLine2 := stage4D2PurchaseOrder(t, admin, supplierID, soWh, soMatID, vat0ID, "1", "5", "4d2 serial only purchase return")
		soReceipt2 := stage4D2ReceiveOK(t, admin, soPO2, soPOLine2, "1", "", "", "", []string{soSerial2})
		stage4D1ExpectBalance(t, admin, soWh, soMatID, 2, 0, 2)
		soPR := stage4D2PurchaseReturnOK(t, admin, text(soReceipt2, "id"), text(stage4D2Lines(t, soReceipt2)[0], "id"), "1", []string{soSerial2})
		stage4D2AssertSet(t, "serial-only purchase return serials", stage4D2StringList(t, stage4D2Lines(t, soPR)[0], "serials"), soSerial2)
		stage4D1ExpectBalance(t, admin, soWh, soMatID, 1, 0, 1)
		soSerial2Row := stage4D2FindSerialRow(t, admin, soMatID, soSerial2)
		if text(soSerial2Row, "status") != "returned_to_supplier" || soSerial2Row["warehouse_id"] != nil || soSerial2Row["batch_id"] != nil {
			t.Fatalf("serial-only second serial after purchase return = %v", soSerial2Row)
		}
		soSerial2Trace := stage4D2TraceSerial(t, admin, soSerial2)
		if soSerial2Trace["batch"] != nil {
			t.Fatalf("serial-only second serial trace batch = %v, want null", soSerial2Trace["batch"])
		}
		soSerial2Movements := stage4D2TraceMovements(t, soSerial2Trace)
		if len(soSerial2Movements) != 2 {
			t.Fatalf("serial-only second serial movements = %d, want 2: %v", len(soSerial2Movements), soSerial2Movements)
		}
		soSerial2Counts := map[string]int{}
		for _, movement := range soSerial2Movements {
			if movement["batch_id"] != nil || movement["batch_no"] != nil || movement["expiry_date"] != nil ||
				text(movement, "serial_no") != soSerial2 || text(movement, "quantity") != "1.000000" {
				t.Fatalf("serial-only second serial movement = %v", movement)
			}
			soSerial2Counts[text(movement, "event_type")+":"+text(movement, "direction")]++
		}
		if soSerial2Counts["purchase_receipt:in"] != 1 || soSerial2Counts["purchase_return:out"] != 1 {
			t.Fatalf("serial-only second serial movement counts = %v", soSerial2Counts)
		}

		// Multi-line same-material shipments must not re-plan stock already
		// allocated by an earlier line in the same request.
		mlWh, _ := stage4D1Warehouse(t, admin, "4D2-ML")
		mlMat := stage4D2CreateMaterial(t, admin, unitID, vat0ID, "4D2-ML-M", true, false, 0)
		mlMatID := text(mlMat, "id")
		mlTag := stage4BUnique("4D2ML")
		mlBatch1 := mlTag + "-1"
		mlBatch2 := mlTag + "-2"
		stage4D2CreateBatchStock(t, admin, supplierID, mlWh, mlMatID, vat0ID, "2", "10", mlBatch1, "", stage4D2DateOffset(10))
		stage4D2CreateBatchStock(t, admin, supplierID, mlWh, mlMatID, vat0ID, "3", "10", mlBatch2, "", stage4D2DateOffset(30))
		mlOrderID, mlLineIDs := stage4D2SalesOrderMulti(t, admin, customerID, mlWh, []map[string]any{
			{"material_id": mlMatID, "quantity": "2", "unit_price": "20", "tax_rate_id": vat0ID},
			{"material_id": mlMatID, "quantity": "2", "unit_price": "20", "tax_rate_id": vat0ID},
		}, "4d2 multi-line batch")
		mlShip := admin.mustPost("/sales/orders/"+mlOrderID+"/ship", map[string]any{
			"shipment_date": todayUTC(), "remark": "4d2 multi-line batch",
			"lines": []map[string]any{
				{"order_line_id": mlLineIDs[0], "quantity": "2"},
				{"order_line_id": mlLineIDs[1], "quantity": "2"},
			},
		}, http.StatusCreated)
		mlAllocations := map[string]float64{}
		mlLines := stage4D2Lines(t, mlShip)
		if len(mlLines) != 2 {
			t.Fatalf("multi-line batch shipment lines = %d, want 2", len(mlLines))
		}
		for _, shipLine := range mlLines {
			lineAllocs := stage4D2Allocations(t, "multi-line batch", shipLine)
			lineQty := 0.0
			for batchNo, qty := range lineAllocs {
				mlAllocations[batchNo] += qty
				lineQty += qty
			}
			if !nearlyEqual(lineQty, 2) {
				t.Fatalf("multi-line batch line allocations = %v, want 2 total", lineAllocs)
			}
		}
		if !nearlyEqual(mlAllocations[mlBatch1], 2) || !nearlyEqual(mlAllocations[mlBatch2], 2) {
			t.Fatalf("multi-line batch combined allocations = %v, want %s=2 %s=2", mlAllocations, mlBatch1, mlBatch2)
		}
		stage4D1ExpectBalance(t, admin, mlWh, mlMatID, 1, 0, 1)
		stage4D2AssertBatchOnHand(t, admin, mlMatID, mlBatch1, 0)
		stage4D2AssertBatchOnHand(t, admin, mlMatID, mlBatch2, 1)

		mlsWh, _ := stage4D1Warehouse(t, admin, "4D2-MLS")
		mlsMat := stage4D2CreateMaterial(t, admin, unitID, vat0ID, "4D2-MLS-M", true, true, 0)
		mlsMatID := text(mlsMat, "id")
		mlsTag := stage4BUnique("4D2MLS")
		mlsBatch1 := mlsTag + "-1"
		mlsBatch2 := mlsTag + "-2"
		mlsSerialA, mlsSerialB, mlsSerialC := mlsTag+"-A", mlsTag+"-B", mlsTag+"-C"
		stage4D2CreateSerialStock(t, admin, supplierID, mlsWh, mlsMatID, vat0ID, mlsBatch1, []string{mlsSerialA, mlsSerialB})
		stage4D2CreateSerialStock(t, admin, supplierID, mlsWh, mlsMatID, vat0ID, mlsBatch2, []string{mlsSerialC})
		mlsOrderID, mlsLineIDs := stage4D2SalesOrderMulti(t, admin, customerID, mlsWh, []map[string]any{
			{"material_id": mlsMatID, "quantity": "2", "unit_price": "20", "tax_rate_id": vat0ID},
			{"material_id": mlsMatID, "quantity": "1", "unit_price": "20", "tax_rate_id": vat0ID},
		}, "4d2 multi-line serial")
		mlsShip := admin.mustPost("/sales/orders/"+mlsOrderID+"/ship", map[string]any{
			"shipment_date": todayUTC(), "remark": "4d2 multi-line serial",
			"lines": []map[string]any{
				{"order_line_id": mlsLineIDs[0], "quantity": "2"},
				{"order_line_id": mlsLineIDs[1], "quantity": "1"},
			},
		}, http.StatusCreated)
		mlsLines := stage4D2Lines(t, mlsShip)
		if len(mlsLines) != 2 {
			t.Fatalf("multi-line serial shipment lines = %d, want 2", len(mlsLines))
		}
		mlsSerials := []string{}
		mlsAllocations := map[string]float64{}
		for _, shipLine := range mlsLines {
			lineSerials := stage4D2StringList(t, shipLine, "serials")
			if len(lineSerials) != int(number(t, shipLine, "quantity")) {
				t.Fatalf("multi-line serial line %s serials = %v, want count %v", text(shipLine, "id"), lineSerials, shipLine["quantity"])
			}
			mlsSerials = append(mlsSerials, lineSerials...)
			for batchNo, qty := range stage4D2Allocations(t, "multi-line serial", shipLine) {
				mlsAllocations[batchNo] += qty
			}
		}
		stage4D2AssertSet(t, "multi-line serial serials", mlsSerials, mlsSerialA, mlsSerialB, mlsSerialC)
		if !nearlyEqual(mlsAllocations[mlsBatch1], 2) || !nearlyEqual(mlsAllocations[mlsBatch2], 1) {
			t.Fatalf("multi-line serial allocations = %v, want %s=2 %s=1", mlsAllocations, mlsBatch1, mlsBatch2)
		}
		stage4D1ExpectBalance(t, admin, mlsWh, mlsMatID, 0, 0, 0)
		stage4D2AssertBatchOnHand(t, admin, mlsMatID, mlsBatch1, 0)
		stage4D2AssertBatchOnHand(t, admin, mlsMatID, mlsBatch2, 0)
	})

	t.Run("batch sales return and purchase return restoration", func(t *testing.T) {
		whID, _ := stage4D1Warehouse(t, admin, "4D2-RET")
		material := stage4D2CreateMaterial(t, admin, unitID, vat0ID, "4D2-RET-M", true, false, 0)
		matID := text(material, "id")
		tag := stage4BUnique("4D2R")
		batchA := tag + "-A"
		batchB := tag + "-B"
		poID, poLineID := stage4D2PurchaseOrder(t, admin, supplierID, whID, matID, vat0ID, "7", "10", "4d2 return batches")
		receiptA := stage4D2ReceiveOK(t, admin, poID, poLineID, "3", batchA, "", stage4D2DateOffset(10), nil)
		receiptB := stage4D2ReceiveOK(t, admin, poID, poLineID, "4", batchB, "", stage4D2DateOffset(30), nil)
		receiptALineID := text(stage4D2Lines(t, receiptA)[0], "id")
		_ = receiptB
		stage4D1ExpectBalance(t, admin, whID, matID, 7, 0, 7)

		soID, soLineID := stage4D2SalesOrder(t, admin, customerID, whID, matID, vat0ID, "5", "20", "4d2 return fefo ship")
		shipment := stage4D2ShipOK(t, admin, soID, soLineID, "5", nil)
		shipLine := stage4D2Lines(t, shipment)[0]
		stage4D2AssertAllocations(t, "return test allocation", shipLine, map[string]float64{batchA: 3, batchB: 2})
		stage4D1ExpectBalance(t, admin, whID, matID, 2, 0, 2)
		shipmentID := text(shipment, "id")
		shipmentLineID := text(shipLine, "id")

		firstReturn := stage4D2SalesReturnOK(t, admin, shipmentID, shipmentLineID, "2", nil)
		if len(stage4D2Lines(t, firstReturn)) != 1 {
			t.Fatalf("first sales return lines = %v", firstReturn)
		}
		stage4D2AssertBatchOnHand(t, admin, matID, batchA, 2)
		stage4D2AssertBatchOnHand(t, admin, matID, batchB, 2)
		stage4D1ExpectBalance(t, admin, whID, matID, 4, 0, 4)

		stage4D2SalesReturnOK(t, admin, shipmentID, shipmentLineID, "3", nil)
		stage4D2AssertBatchOnHand(t, admin, matID, batchA, 3)
		stage4D2AssertBatchOnHand(t, admin, matID, batchB, 4)
		stage4D1ExpectBalance(t, admin, whID, matID, 7, 0, 7)

		admin.expectError(http.MethodPost, "/sales/shipments/"+shipmentID+"/returns",
			stage4D2SalesReturnBody(shipmentLineID, "1", nil), http.StatusConflict, "OVER_RETURN")
		stage4D1ExpectBalance(t, admin, whID, matID, 7, 0, 7)

		receiptAID := text(receiptA, "id")
		stage4D2PurchaseReturnOK(t, admin, receiptAID, receiptALineID, "1", nil)
		stage4D2AssertBatchOnHand(t, admin, matID, batchA, 2)
		stage4D2AssertBatchOnHand(t, admin, matID, batchB, 4)
		stage4D1ExpectBalance(t, admin, whID, matID, 6, 0, 6)

		batchATrace := stage4D2TraceBatch(t, admin, text(stage4D2FindBatchRow(t, admin, matID, batchA), "batch_id"))
		batchAMovements := stage4D2TraceMovements(t, batchATrace)
		if len(batchAMovements) != 5 {
			t.Fatalf("batch A movements = %d, want 5: %v", len(batchAMovements), batchAMovements)
		}
		counts := map[string]int{}
		inTotal, outTotal := 0.0, 0.0
		for _, movement := range batchAMovements {
			counts[text(movement, "event_type")+":"+text(movement, "direction")]++
			quantity := number(t, movement, "quantity")
			if text(movement, "direction") == "in" {
				inTotal += quantity
			} else {
				outTotal += quantity
			}
		}
		if counts["purchase_receipt:in"] != 1 || counts["sales_shipment:out"] != 1 ||
			counts["sales_return:in"] != 2 || counts["purchase_return:out"] != 1 {
			t.Fatalf("batch A movement counts = %v", counts)
		}
		if !nearlyEqual(inTotal, 6) || !nearlyEqual(outTotal, 4) || !nearlyEqual(inTotal-outTotal, 2) {
			t.Fatalf("batch A movement totals in=%v out=%v, want 6/4 net 2", inTotal, outTotal)
		}

		// Purchase return must not drive a batch balance negative.
		insWh, _ := stage4D1Warehouse(t, admin, "4D2-RET-INS")
		insMat := stage4D2CreateMaterial(t, admin, unitID, vat0ID, "4D2-RET-INS-M", true, false, 0)
		insMatID := text(insMat, "id")
		insBatch := stage4BUnique("B-INS")
		insPO, insPOLine := stage4D2PurchaseOrder(t, admin, supplierID, insWh, insMatID, vat0ID, "3", "10", "4d2 insuff batch return")
		insReceipt := stage4D2ReceiveOK(t, admin, insPO, insPOLine, "3", insBatch, "", stage4D2DateOffset(10), nil)
		insReceiptID := text(insReceipt, "id")
		insLineID := text(stage4D2Lines(t, insReceipt)[0], "id")
		insSO, insSOLine := stage4D2SalesOrder(t, admin, customerID, insWh, insMatID, vat0ID, "2", "20", "4d2 insuff batch ship")
		stage4D2ShipOK(t, admin, insSO, insSOLine, "2", nil)
		stage4D1ExpectBalance(t, admin, insWh, insMatID, 1, 0, 1)
		admin.expectError(http.MethodPost, "/purchase/receipts/"+insReceiptID+"/returns",
			stage4D2PurchaseReturnBody(insLineID, "2", nil), http.StatusConflict, "INSUFFICIENT_BATCH_STOCK")
		stage4D1ExpectBalance(t, admin, insWh, insMatID, 1, 0, 1)
		stage4D2AssertBatchOnHand(t, admin, insMatID, insBatch, 1)
		if items := listItems(admin, "/purchase/returns?receipt_id="+insReceiptID+"&page_size=20", http.StatusOK); len(items) != 0 {
			t.Fatalf("insufficient batch purchase return created rows: %v", items)
		}
		insTrace := stage4D2TraceBatch(t, admin, text(stage4D2FindBatchRow(t, admin, insMatID, insBatch), "batch_id"))
		if movements := stage4D2TraceMovements(t, insTrace); len(movements) != 2 {
			t.Fatalf("insufficient batch return trace movements = %d, want 2", len(movements))
		}

		// Untracked material rejects serials on purchase return.
		plainWh, _ := stage4D1Warehouse(t, admin, "4D2-RET-PL")
		plainMat := stage4D2CreateMaterial(t, admin, unitID, vat0ID, "4D2-RET-PL-M", false, false, 0)
		plainMatID := text(plainMat, "id")
		plainPO, plainPOLine := stage4D2PurchaseOrder(t, admin, supplierID, plainWh, plainMatID, vat0ID, "2", "10", "4d2 plain return")
		plainReceipt := stage4D2ReceiveOK(t, admin, plainPO, plainPOLine, "2", "", "", "", nil)
		admin.expectError(http.MethodPost, "/purchase/receipts/"+text(plainReceipt, "id")+"/returns",
			stage4D2PurchaseReturnBody(text(stage4D2Lines(t, plainReceipt)[0], "id"), "1", []string{stage4BUnique("PLSN")}),
			http.StatusBadRequest, "SERIAL_INVALID")
		stage4D1ExpectBalance(t, admin, plainWh, plainMatID, 2, 0, 2)
	})

	t.Run("traceability validation permissions and auth", func(t *testing.T) {
		whID, _ := stage4D1Warehouse(t, admin, "4D2-TR")
		material := stage4D2CreateMaterial(t, admin, unitID, vat0ID, "4D2-TR-M", true, false, 0)
		matID := text(material, "id")
		batchNo := stage4BUnique("B-TR")
		stage4D2CreateBatchStock(t, admin, supplierID, whID, matID, vat0ID, "1", "10", batchNo, "", stage4D2DateOffset(10))
		batchRow := stage4D2FindBatchRow(t, admin, matID, batchNo)
		batchID := text(batchRow, "batch_id")

		admin.expectError(http.MethodGet, "/inventory/traceability", nil, http.StatusBadRequest, "BAD_REQUEST")
		admin.expectError(http.MethodGet, "/inventory/traceability?batch_id="+batchID+"&serial_no=X", nil, http.StatusBadRequest, "BAD_REQUEST")
		admin.expectError(http.MethodGet, "/inventory/traceability?batch_id=bad", nil, http.StatusBadRequest, "BAD_REQUEST")
		admin.expectError(http.MethodGet, "/inventory/traceability?batch_id=11111111-1111-4111-8111-111111111111", nil, http.StatusNotFound, "NOT_FOUND")
		admin.expectError(http.MethodGet, "/inventory/traceability?serial_no="+url.QueryEscape("NO-SUCH-"+batchNo), nil, http.StatusNotFound, "NOT_FOUND")

		// Serial numbers are unique per material; trace without material_id is
		// rejected as ambiguous when two materials share the same serial_no.
		dupSerial := stage4BUnique("4D2DUP")
		dupMat1 := stage4D2CreateMaterial(t, admin, unitID, vat0ID, "4D2-DUP-A", false, true, 0)
		dupMat2 := stage4D2CreateMaterial(t, admin, unitID, vat0ID, "4D2-DUP-B", false, true, 0)
		dupMat1ID := text(dupMat1, "id")
		dupMat2ID := text(dupMat2, "id")
		stage4D2CreateSerialStockNoBatch(t, admin, supplierID, whID, dupMat1ID, vat0ID, dupSerial)
		stage4D2CreateSerialStockNoBatch(t, admin, supplierID, whID, dupMat2ID, vat0ID, dupSerial)
		admin.expectError(http.MethodGet, "/inventory/traceability?serial_no="+url.QueryEscape(dupSerial),
			nil, http.StatusBadRequest, "BAD_REQUEST")
		traceMat1 := admin.mustGet("/inventory/traceability?serial_no="+url.QueryEscape(dupSerial)+"&material_id="+dupMat1ID, http.StatusOK)
		if traceMat1["serial"] == nil || text(traceMat1["serial"].(map[string]any), "material_id") != dupMat1ID {
			t.Fatalf("disambiguated serial trace material 1 = %v", traceMat1)
		}
		if movements := stage4D2TraceMovements(t, traceMat1); len(movements) != 1 || text(movements[0], "serial_no") != dupSerial {
			t.Fatalf("disambiguated serial trace movements 1 = %v", movements)
		}
		traceMat2 := admin.mustGet("/inventory/traceability?serial_no="+url.QueryEscape(dupSerial)+"&material_id="+dupMat2ID, http.StatusOK)
		if traceMat2["serial"] == nil || text(traceMat2["serial"].(map[string]any), "material_id") != dupMat2ID {
			t.Fatalf("disambiguated serial trace material 2 = %v", traceMat2)
		}
		admin.expectError(http.MethodGet, "/inventory/traceability?serial_no="+url.QueryEscape(dupSerial)+"&material_id=11111111-1111-4111-8111-111111111111",
			nil, http.StatusNotFound, "NOT_FOUND")

		admin.expectError(http.MethodGet, "/inventory/batches?material_id=bad", nil, http.StatusBadRequest, "BAD_REQUEST")
		admin.expectError(http.MethodGet, "/inventory/batches?expired=maybe", nil, http.StatusBadRequest, "BAD_REQUEST")
		admin.expectError(http.MethodGet, "/inventory/batches?expiry_before=bad", nil, http.StatusBadRequest, "BAD_REQUEST")
		admin.expectError(http.MethodGet, "/inventory/serials?material_id=bad", nil, http.StatusBadRequest, "BAD_REQUEST")
		admin.expectError(http.MethodGet, "/inventory/serials?batch_id=bad", nil, http.StatusBadRequest, "BAD_REQUEST")
		admin.expectError(http.MethodGet, "/inventory/serials?status=bogus", nil, http.StatusBadRequest, "BAD_REQUEST")

		for _, path := range []string{"/inventory/batches", "/inventory/serials", "/inventory/traceability?batch_id=" + batchID} {
			demoDept.expectError(http.MethodGet, path, nil, http.StatusForbidden, "FORBIDDEN")
		}
		anonymous := &client{t: t, baseURL: admin.baseURL}
		for _, path := range []string{"/inventory/batches", "/inventory/serials", "/inventory/traceability?batch_id=" + batchID} {
			status, payload := anonymous.get(path)
			if status != http.StatusUnauthorized || payload.Code != "UNAUTHORIZED" {
				t.Fatalf("anonymous GET %s = %d/%q, want 401 UNAUTHORIZED", path, status, payload.Code)
			}
		}
	})

	t.Run("tracked material transfer stocktake guards and cost adjustment", func(t *testing.T) {
		// Transfers reject any tracked line atomically; plain lines still work.
		fromWh, _ := stage4D1Warehouse(t, admin, "4D2-GUARD-A")
		toWh, _ := stage4D1Warehouse(t, admin, "4D2-GUARD-B")
		plain := stage4D2CreateMaterial(t, admin, unitID, vat0ID, "4D2-GUARD-PL", false, false, 0)
		plainID := text(plain, "id")
		tracked := stage4D2CreateMaterial(t, admin, unitID, vat0ID, "4D2-GUARD-TR", true, true, 0)
		trackedID := text(tracked, "id")
		trackedBatch := stage4BUnique("B-GUARD")
		trackedSerial := stage4BUnique("4D2GS")
		poID, poLineID := stage4D2PurchaseOrder(t, admin, supplierID, fromWh, trackedID, vat0ID, "1", "10", "4d2 guard tracked")
		stage4D2ReceiveOK(t, admin, poID, poLineID, "1", trackedBatch, "", stage4D2DateOffset(10), []string{trackedSerial})
		plainPO, plainLine := stage4D2PurchaseOrder(t, admin, supplierID, fromWh, plainID, vat0ID, "5", "10", "4d2 guard plain")
		stage4D2ReceiveOK(t, admin, plainPO, plainLine, "5", "", "", "", nil)
		stage4D1ExpectBalance(t, admin, fromWh, trackedID, 1, 0, 1)
		stage4D1ExpectBalance(t, admin, fromWh, plainID, 5, 0, 5)

		transferBody := func(lines []map[string]any) map[string]any {
			return map[string]any{
				"transfer_date":     todayUTC(),
				"from_warehouse_id": fromWh,
				"to_warehouse_id":   toWh,
				"reason":            "stage4d2 guard transfer",
				"lines":             lines,
			}
		}
		admin.expectError(http.MethodPost, "/inventory/transfers",
			transferBody([]map[string]any{{"material_id": trackedID, "quantity": "1"}}),
			http.StatusConflict, "TRACKED_MATERIAL_UNSUPPORTED")
		admin.expectError(http.MethodPost, "/inventory/transfers",
			transferBody([]map[string]any{
				{"material_id": plainID, "quantity": "1"},
				{"material_id": trackedID, "quantity": "1"},
			}), http.StatusConflict, "TRACKED_MATERIAL_UNSUPPORTED")
		stage4D1ExpectBalance(t, admin, fromWh, trackedID, 1, 0, 1)
		stage4D1ExpectBalance(t, admin, fromWh, plainID, 5, 0, 5)
		if row := stage4D1BalanceMaybe(t, admin, toWh, trackedID); row != nil {
			t.Fatalf("rejected transfer created destination balance: %v", row)
		}
		if row := stage4D1BalanceMaybe(t, admin, toWh, plainID); row != nil {
			t.Fatalf("rejected mixed transfer changed plain destination balance: %v", row)
		}
		if items := listItems(admin, "/inventory/transfers?warehouse_id="+fromWh+"&page_size=50", http.StatusOK); len(items) != 0 {
			t.Fatalf("rejected transfer created rows: %v", items)
		}
		stage4D1PostKey(t, admin, "/inventory/transfers",
			transferBody([]map[string]any{{"material_id": plainID, "quantity": "1"}}),
			stage4BUnique("4d2-guard-tr"), http.StatusCreated)
		stage4D1ExpectBalance(t, admin, fromWh, plainID, 4, 0, 4)
		stage4D1ExpectBalance(t, admin, toWh, plainID, 1, 0, 1)

		// Stocktake rejects non-zero adjustments on tracked lines but allows zero diff.
		stWh, _ := stage4D1Warehouse(t, admin, "4D2-GUARD-ST")
		stTrackedBatch := stage4BUnique("B-GST")
		stPO, stPOLine := stage4D2PurchaseOrder(t, admin, supplierID, stWh, trackedID, vat0ID, "1", "10", "4d2 guard stocktake tracked")
		stage4D2ReceiveOK(t, admin, stPO, stPOLine, "1", stTrackedBatch, "", stage4D2DateOffset(10), []string{stage4BUnique("4D2GSS")})
		stPlainPO, stPlainLine := stage4D2PurchaseOrder(t, admin, supplierID, stWh, plainID, vat0ID, "5", "10", "4d2 guard stocktake plain")
		stage4D2ReceiveOK(t, admin, stPlainPO, stPlainLine, "5", "", "", "", nil)
		stocktake := stage4D1PostKey(t, admin, "/inventory/stocktakes", map[string]any{
			"warehouse_id": stWh, "stocktake_date": todayUTC(),
		}, stage4BUnique("4d2-guard-st-create"), http.StatusCreated)
		stocktakeID := text(stocktake, "id")
		badStatus, badPayload := admin.postWithHeaders("/inventory/stocktakes/"+stocktakeID+"/post", map[string]any{
			"lines": []map[string]any{
				{"material_id": trackedID, "counted_qty": "0"},
				{"material_id": plainID, "counted_qty": "5"},
			},
		}, map[string]string{"Idempotency-Key": stage4BUnique("4d2-guard-st-bad")})
		if badStatus != http.StatusConflict || badPayload.Code != "TRACKED_MATERIAL_UNSUPPORTED" {
			t.Fatalf("stocktake tracked diff post = %d/%q, want 409 TRACKED_MATERIAL_UNSUPPORTED", badStatus, badPayload.Code)
		}
		counting := admin.mustGet("/inventory/stocktakes/"+stocktakeID, http.StatusOK)
		if text(counting, "status") != "counting" {
			t.Fatalf("stocktake status after rejection = %q, want counting", text(counting, "status"))
		}
		stage4D1ExpectBalance(t, admin, stWh, trackedID, 1, 0, 1)
		stage4D1ExpectBalance(t, admin, stWh, plainID, 5, 0, 5)
		if txns := stage4D1Transactions(t, admin, stWh, trackedID); len(txns) != 1 {
			t.Fatalf("tracked transactions after rejected stocktake = %d, want 1 receipt only", len(txns))
		}
		posted := stage4D1PostKey(t, admin, "/inventory/stocktakes/"+stocktakeID+"/post", map[string]any{
			"lines": []map[string]any{
				{"material_id": trackedID, "counted_qty": "1"},
				{"material_id": plainID, "counted_qty": "5"},
			},
		}, stage4BUnique("4d2-guard-st-ok"), http.StatusOK)
		if text(posted, "status") != "posted" {
			t.Fatalf("zero diff stocktake post = %v", posted)
		}
		stage4D1ExpectBalance(t, admin, stWh, trackedID, 1, 0, 1)
		if txns := stage4D1Transactions(t, admin, stWh, trackedID); len(txns) != 1 {
			t.Fatalf("zero diff tracked stocktake wrote transactions: %d", len(txns))
		}
		stTrackedRow := stage4D2FindBatchRow(t, admin, trackedID, stTrackedBatch)
		if movements := stage4D2TraceMovements(t, stage4D2TraceBatch(t, admin, text(stTrackedRow, "batch_id"))); len(movements) != 1 {
			t.Fatalf("zero diff tracked stocktake changed batch movements: %d", len(movements))
		}

		// Cost adjustment is allowed for a tracked material and only changes avg_cost.
		stage4CPostAdjustment(t, admin,
			stage4CAdjustmentBody(stWh, trackedID, todayUTC(), "stage4d2 tracked cost adjustment", "11.000000"),
			stage4BUnique("4d2-guard-cost"))
		balance := stage4D1BalanceMaybe(t, admin, stWh, trackedID)
		if balance == nil || !nearlyEqual(number(t, balance, "avg_cost"), 11) || !nearlyEqual(number(t, balance, "on_hand"), 1) {
			t.Fatalf("tracked balance after cost adjustment = %v", balance)
		}
	})

	t.Run("freeze period concurrency and idempotency regression", func(t *testing.T) {
		// Freeze blocks tracked receipt, shipment, sales return and purchase return.
		freezeWh, _ := stage4D1Warehouse(t, admin, "4D2-FRZ")
		freezeMat := stage4D2CreateMaterial(t, admin, unitID, vat0ID, "4D2-FRZ-M", true, false, 0)
		freezeMatID := text(freezeMat, "id")
		freezeBatch := stage4BUnique("B-FRZ")
		po1, line1 := stage4D2PurchaseOrder(t, admin, supplierID, freezeWh, freezeMatID, vat0ID, "5", "10", "4d2 freeze stock")
		receipt1 := stage4D2ReceiveOK(t, admin, po1, line1, "5", freezeBatch, "", stage4D2DateOffset(30), nil)
		receipt1ID := text(receipt1, "id")
		receipt1LineID := text(stage4D2Lines(t, receipt1)[0], "id")

		so1, soLine1 := stage4D2SalesOrder(t, admin, customerID, freezeWh, freezeMatID, vat0ID, "3", "20", "4d2 freeze shipment")
		shipment1 := stage4D2ShipOK(t, admin, so1, soLine1, "2", nil)
		shipment1ID := text(shipment1, "id")
		shipment1LineID := text(stage4D2Lines(t, shipment1)[0], "id")
		stage4D1ExpectBalance(t, admin, freezeWh, freezeMatID, 3, 0, 3)

		po2, line2 := stage4D2PurchaseOrder(t, admin, supplierID, freezeWh, freezeMatID, vat0ID, "5", "10", "4d2 freeze unreceived")
		so2, soLine2 := stage4D2SalesOrder(t, admin, customerID, freezeWh, freezeMatID, vat0ID, "3", "20", "4d2 freeze unsent")
		stocktake := stage4D1PostKey(t, admin, "/inventory/stocktakes", map[string]any{
			"warehouse_id": freezeWh, "stocktake_date": todayUTC(),
		}, stage4BUnique("4d2-freeze-st"), http.StatusCreated)
		stocktakeID := text(stocktake, "id")
		if text(stocktake, "status") != "counting" {
			t.Fatalf("freeze stocktake status = %v", stocktake)
		}

		newBatch := stage4BUnique("B-FRZ2")
		admin.expectError(http.MethodPost, "/purchase/orders/"+po2+"/receive",
			stage4D2ReceiveBody(line2, "1", newBatch, "", stage4D2DateOffset(30), nil),
			http.StatusConflict, "WAREHOUSE_FROZEN")
		admin.expectError(http.MethodPost, "/sales/orders/"+so2+"/ship",
			stage4D2ShipBody(soLine2, "1", nil), http.StatusConflict, "WAREHOUSE_FROZEN")
		admin.expectError(http.MethodPost, "/sales/shipments/"+shipment1ID+"/returns",
			stage4D2SalesReturnBody(shipment1LineID, "1", nil), http.StatusConflict, "WAREHOUSE_FROZEN")
		admin.expectError(http.MethodPost, "/purchase/receipts/"+receipt1ID+"/returns",
			stage4D2PurchaseReturnBody(receipt1LineID, "1", nil), http.StatusConflict, "WAREHOUSE_FROZEN")

		stage4D1ExpectBalance(t, admin, freezeWh, freezeMatID, 3, 0, 3)
		stage4D2AssertBatchOnHand(t, admin, freezeMatID, freezeBatch, 3)
		stage4D2AssertNoBatch(t, admin, freezeMatID, newBatch)
		if detail := admin.mustGet("/purchase/orders/"+po2, http.StatusOK); number(t, stage4D2Lines(t, detail)[0], "received_qty") != 0 {
			t.Fatalf("frozen receive changed order received_qty")
		}
		if detail := admin.mustGet("/sales/orders/"+so2, http.StatusOK); number(t, stage4D2Lines(t, detail)[0], "shipped_qty") != 0 {
			t.Fatalf("frozen ship changed order shipped_qty")
		}
		if items := listItems(admin, "/sales/returns?shipment_id="+shipment1ID+"&page_size=20", http.StatusOK); len(items) != 0 {
			t.Fatalf("frozen sales return created rows: %v", items)
		}
		if items := listItems(admin, "/purchase/returns?receipt_id="+receipt1ID+"&page_size=20", http.StatusOK); len(items) != 0 {
			t.Fatalf("frozen purchase return created rows: %v", items)
		}
		cancelled := stage4D1PostKey(t, admin, "/inventory/stocktakes/"+stocktakeID+"/cancel", nil, stage4BUnique("4d2-freeze-cancel"), http.StatusOK)
		if text(cancelled, "status") != "cancelled" {
			t.Fatalf("freeze stocktake cancel = %v", cancelled)
		}
		// Receipt succeeds after unfreeze.
		stage4D2ReceiveOK(t, admin, po2, line2, "1", newBatch, "", stage4D2DateOffset(30), nil)
		stage4D1ExpectBalance(t, admin, freezeWh, freezeMatID, 4, 0, 4)

		// Closed cost period blocks batch receipt, shipment and returns until reopened.
		periodWh, _ := stage4D1Warehouse(t, admin, "4D2-PER")
		periodMat := stage4D2CreateMaterial(t, admin, unitID, vat0ID, "4D2-PER-M", true, false, 0)
		periodMatID := text(periodMat, "id")
		periodBatch := stage4BUnique("B-PER")
		periodBatch2 := stage4BUnique("B-PER2")
		periodPO1, periodLine1 := stage4D2PurchaseOrder(t, admin, supplierID, periodWh, periodMatID, vat0ID, "2", "10", "4d2 period stock")
		periodReceipt := stage4D2ReceiveOK(t, admin, periodPO1, periodLine1, "2", periodBatch, "", stage4D2DateOffset(30), nil)
		periodSO1, periodSOLine1 := stage4D2SalesOrder(t, admin, customerID, periodWh, periodMatID, vat0ID, "1", "20", "4d2 period shipment")
		periodShipment := stage4D2ShipOK(t, admin, periodSO1, periodSOLine1, "1", nil)
		periodPO, periodLine := stage4D2PurchaseOrder(t, admin, supplierID, periodWh, periodMatID, vat0ID, "2", "10", "4d2 period order")
		periodSO2, periodSOLine2 := stage4D2SalesOrder(t, admin, customerID, periodWh, periodMatID, vat0ID, "1", "20", "4d2 period blocked shipment")
		stage4D1ExpectBalance(t, admin, periodWh, periodMatID, 1, 0, 1)

		period := stage4C2Close(t, admin, year, month)
		periodID := text(period, "id")
		if text(period, "status") != "closed" {
			t.Fatalf("cost period close = %v", period)
		}
		closedBatch := stage4BUnique("B-CLOSED")
		admin.expectError(http.MethodPost, "/purchase/orders/"+periodPO+"/receive",
			stage4D2ReceiveBody(periodLine, "1", closedBatch, "", stage4D2DateOffset(30), nil),
			http.StatusConflict, "COST_PERIOD_CLOSED")
		stage4D2AssertNoBatch(t, admin, periodMatID, closedBatch)
		admin.expectError(http.MethodPost, "/sales/orders/"+periodSO2+"/ship",
			stage4D2ShipBody(periodSOLine2, "1", nil), http.StatusConflict, "COST_PERIOD_CLOSED")
		admin.expectError(http.MethodPost, "/sales/shipments/"+text(periodShipment, "id")+"/returns",
			stage4D2SalesReturnBody(text(stage4D2Lines(t, periodShipment)[0], "id"), "1", nil),
			http.StatusConflict, "COST_PERIOD_CLOSED")
		admin.expectError(http.MethodPost, "/purchase/receipts/"+text(periodReceipt, "id")+"/returns",
			stage4D2PurchaseReturnBody(text(stage4D2Lines(t, periodReceipt)[0], "id"), "1", nil),
			http.StatusConflict, "COST_PERIOD_CLOSED")
		stage4D1ExpectBalance(t, admin, periodWh, periodMatID, 1, 0, 1)
		stage4D2AssertBatchOnHand(t, admin, periodMatID, periodBatch, 1)
		if detail := admin.mustGet("/sales/orders/"+periodSO2, http.StatusOK); number(t, stage4D2Lines(t, detail)[0], "shipped_qty") != 0 {
			t.Fatalf("closed period shipment changed order shipped_qty")
		}
		reopened := stage4C2Reopen(t, admin, periodID, "stage4d2 period test cleanup")
		if text(reopened, "status") != "open" {
			t.Fatalf("cost period reopen = %v", reopened)
		}
		stage4D2ReceiveOK(t, admin, periodPO, periodLine, "2", periodBatch2, "", stage4D2DateOffset(20), nil)
		stage4D1ExpectBalance(t, admin, periodWh, periodMatID, 3, 0, 3)
		stage4D2ShipOK(t, admin, periodSO2, periodSOLine2, "1", nil)
		stage4D1ExpectBalance(t, admin, periodWh, periodMatID, 2, 0, 2)

		// Idempotent receipt/shipment replays do not duplicate batches, ledger or serial events.
		idemWh, _ := stage4D1Warehouse(t, admin, "4D2-IDEM")
		idemMat := stage4D2CreateMaterial(t, admin, unitID, vat0ID, "4D2-IDEM-M", true, true, 0)
		idemMatID := text(idemMat, "id")
		idemBatch := stage4BUnique("B-IDEM")
		idemSerial := stage4BUnique("4D2IS")
		idemPO, idemPOLine := stage4D2PurchaseOrder(t, admin, supplierID, idemWh, idemMatID, vat0ID, "1", "10", "4d2 idem order")
		receiveKey := stage4BUnique("4d2-idem-recv")
		receiveBody := stage4D2ReceiveBody(idemPOLine, "1", idemBatch, "", stage4D2DateOffset(20), []string{idemSerial})
		status, payload := admin.postWithHeaders("/purchase/orders/"+idemPO+"/receive", receiveBody, map[string]string{"Idempotency-Key": receiveKey})
		if status != http.StatusCreated {
			t.Fatalf("idempotent receive status = %d, payload = %v", status, payload)
		}
		idemReceiptID := text(payload.Data, "id")
		status, replay := admin.postWithHeaders("/purchase/orders/"+idemPO+"/receive", receiveBody, map[string]string{"Idempotency-Key": receiveKey})
		if status != http.StatusCreated || text(replay.Data, "id") != idemReceiptID {
			t.Fatalf("idempotent receive replay = %d/%v, want same receipt %s", status, replay.Data, idemReceiptID)
		}
		idemBatchRow := stage4D2FindBatchRow(t, admin, idemMatID, idemBatch)
		if movements := stage4D2TraceMovements(t, stage4D2TraceSerial(t, admin, idemSerial)); len(movements) != 1 {
			t.Fatalf("idempotent receive serial events = %d, want 1", len(movements))
		}
		if movements := stage4D2TraceMovements(t, stage4D2TraceBatch(t, admin, text(idemBatchRow, "batch_id"))); len(movements) != 1 {
			t.Fatalf("idempotent receive batch movements = %d, want 1", len(movements))
		}
		if items := listItems(admin, "/inventory/serials?material_id="+idemMatID+"&page_size=50", http.StatusOK); len(items) != 1 {
			t.Fatalf("idempotent receive serials = %d, want 1", len(items))
		}
		stage4D1ExpectBalance(t, admin, idemWh, idemMatID, 1, 0, 1)

		idemSO, idemSOLine := stage4D2SalesOrder(t, admin, customerID, idemWh, idemMatID, vat0ID, "1", "20", "4d2 idem ship")
		shipKey := stage4BUnique("4d2-idem-ship")
		shipBody := stage4D2ShipBody(idemSOLine, "1", nil)
		status, shipPayload := admin.postWithHeaders("/sales/orders/"+idemSO+"/ship", shipBody, map[string]string{"Idempotency-Key": shipKey})
		if status != http.StatusCreated {
			t.Fatalf("idempotent shipment status = %d, payload = %v", status, shipPayload)
		}
		idemShipmentID := text(shipPayload.Data, "id")
		status, shipReplay := admin.postWithHeaders("/sales/orders/"+idemSO+"/ship", shipBody, map[string]string{"Idempotency-Key": shipKey})
		if status != http.StatusCreated || text(shipReplay.Data, "id") != idemShipmentID {
			t.Fatalf("idempotent shipment replay = %d/%v, want same shipment %s", status, shipReplay.Data, idemShipmentID)
		}
		if movements := stage4D2TraceMovements(t, stage4D2TraceSerial(t, admin, idemSerial)); len(movements) != 2 {
			t.Fatalf("idempotent shipment serial events = %d, want 2", len(movements))
		}
		if movements := stage4D2TraceMovements(t, stage4D2TraceBatch(t, admin, text(idemBatchRow, "batch_id"))); len(movements) != 2 {
			t.Fatalf("idempotent shipment batch movements = %d, want 2", len(movements))
		}
		stage4D1ExpectBalance(t, admin, idemWh, idemMatID, 0, 0, 0)

		// Concurrent batch-only shipments against stock 3 with two orders of 2: one wins.
		ccWh, _ := stage4D1Warehouse(t, admin, "4D2-CC-B")
		ccMat := stage4D2CreateMaterial(t, admin, unitID, vat0ID, "4D2-CC-B-M", true, false, 0)
		ccMatID := text(ccMat, "id")
		ccBatch := stage4BUnique("B-CC")
		stage4D2CreateBatchStock(t, admin, supplierID, ccWh, ccMatID, vat0ID, "3", "10", ccBatch, "", stage4D2DateOffset(20))
		ccOrder1, ccLine1 := stage4D2SalesOrder(t, admin, customerID, ccWh, ccMatID, vat0ID, "2", "20", "4d2 cc batch order 1")
		ccOrder2, ccLine2 := stage4D2SalesOrder(t, admin, customerID, ccWh, ccMatID, vat0ID, "2", "20", "4d2 cc batch order 2")
		batchResults := stage4D2ConcurrentShip(t, admin, []stage4D2ShipTask{
			{path: "/sales/orders/" + ccOrder1 + "/ship", body: stage4D2ShipBody(ccLine1, "2", nil), key: stage4BUnique("4d2-cc-b1")},
			{path: "/sales/orders/" + ccOrder2 + "/ship", body: stage4D2ShipBody(ccLine2, "2", nil), key: stage4BUnique("4d2-cc-b2")},
		})
		ccSuccess, ccConflict := 0, 0
		for _, result := range batchResults {
			switch result.status {
			case http.StatusCreated:
				ccSuccess++
			case http.StatusConflict:
				if result.payload.Code == "INSUFFICIENT_BATCH_STOCK" {
					ccConflict++
				} else {
					t.Fatalf("concurrent batch ship conflict code = %q, want INSUFFICIENT_BATCH_STOCK", result.payload.Code)
				}
			default:
				t.Fatalf("concurrent batch ship status = %d, payload = %v", result.status, result.payload)
			}
		}
		if ccSuccess != 1 || ccConflict != 1 {
			t.Fatalf("concurrent batch ships success=%d conflict=%d, want 1/1", ccSuccess, ccConflict)
		}
		stage4D1ExpectBalance(t, admin, ccWh, ccMatID, 1, 0, 1)
		stage4D2AssertBatchOnHand(t, admin, ccMatID, ccBatch, 1)
		ccTrace := stage4D2TraceBatch(t, admin, text(stage4D2FindBatchRow(t, admin, ccMatID, ccBatch), "batch_id"))
		if movements := stage4D2TraceMovements(t, ccTrace); len(movements) != 2 {
			t.Fatalf("concurrent batch trace movements = %d, want 2", len(movements))
		}

		// Concurrent serial+batch shipments against a single serial: one wins.
		csWh, _ := stage4D1Warehouse(t, admin, "4D2-CC-S")
		csMat := stage4D2CreateMaterial(t, admin, unitID, vat0ID, "4D2-CC-S-M", true, true, 0)
		csMatID := text(csMat, "id")
		csBatch := stage4BUnique("B-CCS")
		csSerial := stage4BUnique("4D2CCS")
		csPO, csPOLine := stage4D2PurchaseOrder(t, admin, supplierID, csWh, csMatID, vat0ID, "1", "10", "4d2 cc serial stock")
		stage4D2ReceiveOK(t, admin, csPO, csPOLine, "1", csBatch, "", stage4D2DateOffset(20), []string{csSerial})
		csOrder1, csLine1 := stage4D2SalesOrder(t, admin, customerID, csWh, csMatID, vat0ID, "1", "20", "4d2 cc serial order 1")
		csOrder2, csLine2 := stage4D2SalesOrder(t, admin, customerID, csWh, csMatID, vat0ID, "1", "20", "4d2 cc serial order 2")
		serialResults := stage4D2ConcurrentShip(t, admin, []stage4D2ShipTask{
			{path: "/sales/orders/" + csOrder1 + "/ship", body: stage4D2ShipBody(csLine1, "1", nil), key: stage4BUnique("4d2-cc-s1")},
			{path: "/sales/orders/" + csOrder2 + "/ship", body: stage4D2ShipBody(csLine2, "1", nil), key: stage4BUnique("4d2-cc-s2")},
		})
		csSuccess, csConflict := 0, 0
		for _, result := range serialResults {
			switch result.status {
			case http.StatusCreated:
				csSuccess++
			case http.StatusConflict:
				if result.payload.Code == "INSUFFICIENT_STOCK" || result.payload.Code == "INSUFFICIENT_BATCH_STOCK" {
					csConflict++
				} else {
					t.Fatalf("concurrent serial ship conflict code = %q", result.payload.Code)
				}
			default:
				t.Fatalf("concurrent serial ship status = %d, payload = %v", result.status, result.payload)
			}
		}
		if csSuccess != 1 || csConflict != 1 {
			t.Fatalf("concurrent serial ships success=%d conflict=%d, want 1/1", csSuccess, csConflict)
		}
		stage4D1ExpectBalance(t, admin, csWh, csMatID, 0, 0, 0)
		stage4D2AssertBatchOnHand(t, admin, csMatID, csBatch, 0)
		csSerialRow := stage4D2FindSerialRow(t, admin, csMatID, csSerial)
		if text(csSerialRow, "status") != "shipped" {
			t.Fatalf("serial after concurrent shipment = %v", csSerialRow)
		}
		if movements := stage4D2TraceMovements(t, stage4D2TraceSerial(t, admin, csSerial)); len(movements) != 2 {
			t.Fatalf("concurrent serial events = %d, want 2", len(movements))
		}

		// Concurrent first-time receipts of the same new batch both succeed:
		// the loser must wait/retry the batch lookup without aborting the tx.
		crWh, _ := stage4D1Warehouse(t, admin, "4D2-CC-R")
		crMat := stage4D2CreateMaterial(t, admin, unitID, vat0ID, "4D2-CC-R-M", true, false, 0)
		crMatID := text(crMat, "id")
		crBatch := stage4BUnique("B-CCR")
		crPO1, crLine1 := stage4D2PurchaseOrder(t, admin, supplierID, crWh, crMatID, vat0ID, "1", "10", "4d2 cc receipt 1")
		crPO2, crLine2 := stage4D2PurchaseOrder(t, admin, supplierID, crWh, crMatID, vat0ID, "1", "10", "4d2 cc receipt 2")
		receiptResults := stage4D2ConcurrentPosts(t, admin, []stage4D2ShipTask{
			{
				path: "/purchase/orders/" + crPO1 + "/receive",
				body: stage4D2ReceiveBody(crLine1, "1", crBatch, "", stage4D2DateOffset(20), nil),
				key:  stage4BUnique("4d2-cc-r1"),
			},
			{
				path: "/purchase/orders/" + crPO2 + "/receive",
				body: stage4D2ReceiveBody(crLine2, "1", crBatch, "", stage4D2DateOffset(20), nil),
				key:  stage4BUnique("4d2-cc-r2"),
			},
		})
		for _, result := range receiptResults {
			if result.status != http.StatusCreated || text(result.payload.Data, "id") == "" {
				t.Fatalf("concurrent first-time batch receipts = %d/%v, want both 201", result.status, result.payload)
			}
		}
		stage4D1ExpectBalance(t, admin, crWh, crMatID, 2, 0, 2)
		stage4D2AssertBatchOnHand(t, admin, crMatID, crBatch, 2)
		if rows := listItems(admin, "/inventory/batches?material_id="+crMatID+"&keyword="+url.QueryEscape(crBatch)+"&page_size=50", http.StatusOK); len(rows) != 1 {
			t.Fatalf("concurrent first-time batch rows = %d, want 1", len(rows))
		}
		crTrace := stage4D2TraceBatch(t, admin, text(stage4D2FindBatchRow(t, admin, crMatID, crBatch), "batch_id"))
		crMovements := stage4D2TraceMovements(t, crTrace)
		if len(crMovements) != 2 {
			t.Fatalf("concurrent first-time batch movements = %d, want 2", len(crMovements))
		}
	})
}

// ---------- Stage 4D2 helpers ----------

func stage4D2DateOffset(days int) string {
	return time.Now().UTC().AddDate(0, 0, days).Format("2006-01-02")
}

func stage4D2Bool(t *testing.T, m map[string]any, key string) bool {
	t.Helper()
	value, ok := m[key].(bool)
	if !ok {
		t.Fatalf("field %s = %v is not bool", key, m[key])
	}
	return value
}

func stage4D2IntField(m map[string]any, key string) int {
	switch value := m[key].(type) {
	case float64:
		return int(value)
	case int:
		return value
	default:
		return 0
	}
}

func stage4D2ExpectMaterialFlags(t *testing.T, material map[string]any, batch, serial bool, shelf int) {
	t.Helper()
	if stage4D2Bool(t, material, "batch_managed") != batch ||
		stage4D2Bool(t, material, "serial_managed") != serial ||
		stage4D2IntField(material, "shelf_life_days") != shelf {
		t.Fatalf("material flags = batch %v serial %v shelf %v, want %v/%v/%v",
			material["batch_managed"], material["serial_managed"], material["shelf_life_days"], batch, serial, shelf)
	}
}

func stage4D2CreateMaterial(t *testing.T, c *client, unitID, taxID, prefix string, batchManaged, serialManaged bool, shelfLifeDays int) map[string]any {
	t.Helper()
	return c.mustPost("/masterdata/materials", map[string]any{
		"code":            stage4BUnique(prefix),
		"name":            "Stage 4D2 " + prefix,
		"unit_id":         unitID,
		"tax_rate_id":     taxID,
		"batch_managed":   batchManaged,
		"serial_managed":  serialManaged,
		"shelf_life_days": shelfLifeDays,
	}, http.StatusCreated)
}

func stage4D2MaterialUpdateBody(material map[string]any, overrides map[string]any) map[string]any {
	batchManaged, _ := material["batch_managed"].(bool)
	serialManaged, _ := material["serial_managed"].(bool)
	body := map[string]any{
		"code":            text(material, "code"),
		"name":            text(material, "name"),
		"spec":            text(material, "spec"),
		"category":        text(material, "category"),
		"unit_id":         text(material, "unit_id"),
		"tax_rate_id":     text(material, "tax_rate_id"),
		"barcode":         text(material, "barcode"),
		"batch_managed":   batchManaged,
		"serial_managed":  serialManaged,
		"shelf_life_days": stage4D2IntField(material, "shelf_life_days"),
	}
	for key, value := range overrides {
		body[key] = value
	}
	return body
}

func stage4D2Put(t *testing.T, c *client, path string, body any) map[string]any {
	t.Helper()
	status, payload := c.put(path, body)
	if status != http.StatusOK {
		t.Fatalf("PUT %s status = %d, payload = %v", path, status, payload)
	}
	return payload.Data
}

func stage4D2PurchaseOrder(
	t *testing.T, c *client, supplierID, warehouseID, materialID, taxID, qty, price, remark string,
) (string, string) {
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
	lines := stage4D2Lines(t, detail)
	if len(lines) != 1 {
		t.Fatalf("purchase order %s lines = %d, want 1", orderID, len(lines))
	}
	return orderID, text(lines[0], "id")
}

func stage4D2SalesOrder(
	t *testing.T, c *client, customerID, warehouseID, materialID, taxID, qty, price, remark string,
) (string, string) {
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
	lines := stage4D2Lines(t, detail)
	if len(lines) != 1 {
		t.Fatalf("sales order %s lines = %d, want 1", orderID, len(lines))
	}
	return orderID, text(lines[0], "id")
}

func stage4D2ReceiveBody(orderLineID, qty, batchNo, productionDate, expiryDate string, serials []string) map[string]any {
	line := map[string]any{"order_line_id": orderLineID, "quantity": qty}
	if batchNo != "" {
		line["batch_no"] = batchNo
	}
	if productionDate != "" {
		line["production_date"] = productionDate
	}
	if expiryDate != "" {
		line["expiry_date"] = expiryDate
	}
	if serials != nil {
		line["serials"] = serials
	}
	return map[string]any{
		"receipt_date": todayUTC(),
		"remark":       "stage4d2 receive",
		"lines":        []map[string]any{line},
	}
}

func stage4D2ReceiveOK(t *testing.T, c *client, orderID, orderLineID, qty, batchNo, productionDate, expiryDate string, serials []string) map[string]any {
	t.Helper()
	return c.mustPost("/purchase/orders/"+orderID+"/receive",
		stage4D2ReceiveBody(orderLineID, qty, batchNo, productionDate, expiryDate, serials), http.StatusCreated)
}

func stage4D2CreateBatchStock(t *testing.T, c *client, supplierID, warehouseID, materialID, taxID, qty, price, batchNo, productionDate, expiryDate string) map[string]any {
	t.Helper()
	orderID, lineID := stage4D2PurchaseOrder(t, c, supplierID, warehouseID, materialID, taxID, qty, price, "stage4d2 batch stock "+batchNo)
	return stage4D2ReceiveOK(t, c, orderID, lineID, qty, batchNo, productionDate, expiryDate, nil)
}

func stage4D2CreateSerialStock(t *testing.T, c *client, supplierID, warehouseID, materialID, taxID, batchNo string, serials []string) map[string]any {
	t.Helper()
	qty := strconv.Itoa(len(serials))
	orderID, lineID := stage4D2PurchaseOrder(t, c, supplierID, warehouseID, materialID, taxID, qty, "10", "stage4d2 serial stock "+batchNo)
	return stage4D2ReceiveOK(t, c, orderID, lineID, qty, batchNo, "", stage4D2DateOffset(20), serials)
}

func stage4D2CreateSerialStockNoBatch(t *testing.T, c *client, supplierID, warehouseID, materialID, taxID, serial string) map[string]any {
	t.Helper()
	orderID, lineID := stage4D2PurchaseOrder(t, c, supplierID, warehouseID, materialID, taxID, "1", "10", "stage4d2 serial stock")
	return stage4D2ReceiveOK(t, c, orderID, lineID, "1", "", "", "", []string{serial})
}

func stage4D2SalesOrderMulti(t *testing.T, c *client, customerID, warehouseID string, lines []map[string]any, remark string) (string, []string) {
	t.Helper()
	order := c.mustPost("/sales/orders", map[string]any{
		"customer_id":  customerID,
		"warehouse_id": warehouseID,
		"order_date":   todayUTC(),
		"currency":     "CNY",
		"remark":       remark,
		"lines":        lines,
	}, http.StatusCreated)
	orderID := text(order, "id")
	c.mustPost("/sales/orders/"+orderID+"/submit", nil, http.StatusOK)
	c.mustPost("/sales/orders/"+orderID+"/approve", nil, http.StatusOK)
	detail := c.mustGet("/sales/orders/"+orderID, http.StatusOK)
	orderLines := stage4D2Lines(t, detail)
	if len(orderLines) != len(lines) {
		t.Fatalf("sales order %s lines = %d, want %d", orderID, len(orderLines), len(lines))
	}
	ids := make([]string, 0, len(orderLines))
	for _, line := range orderLines {
		ids = append(ids, text(line, "id"))
	}
	return orderID, ids
}

func stage4D2Allocations(t *testing.T, label string, line map[string]any) map[string]float64 {
	t.Helper()
	raw, ok := line["batches"]
	if !ok || raw == nil {
		return map[string]float64{}
	}
	items, ok := raw.([]any)
	if !ok {
		t.Fatalf("%s batches = %v is not array", label, raw)
	}
	got := map[string]float64{}
	for _, item := range items {
		allocation, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("%s allocation = %v", label, item)
		}
		quantity, err := strconv.ParseFloat(text(allocation, "quantity"), 64)
		if err != nil {
			t.Fatalf("%s allocation quantity = %v: %v", label, allocation["quantity"], err)
		}
		got[text(allocation, "batch_no")] += quantity
	}
	return got
}

func stage4D2ShipBody(orderLineID, qty string, serials []string) map[string]any {
	line := map[string]any{"order_line_id": orderLineID, "quantity": qty}
	if serials != nil {
		line["serials"] = serials
	}
	return map[string]any{
		"shipment_date": todayUTC(),
		"remark":        "stage4d2 ship",
		"lines":         []map[string]any{line},
	}
}

func stage4D2ShipOK(t *testing.T, c *client, orderID, orderLineID, qty string, serials []string) map[string]any {
	t.Helper()
	return c.mustPost("/sales/orders/"+orderID+"/ship", stage4D2ShipBody(orderLineID, qty, serials), http.StatusCreated)
}

func stage4D2SalesReturnBody(shipmentLineID, qty string, serials []string) map[string]any {
	line := map[string]any{"shipment_line_id": shipmentLineID, "quantity": qty}
	if serials != nil {
		line["serials"] = serials
	}
	return map[string]any{
		"return_date": todayUTC(),
		"reason":      "stage4d2 sales return",
		"remark":      "stage4d2 sales return",
		"lines":       []map[string]any{line},
	}
}

func stage4D2SalesReturnOK(t *testing.T, c *client, shipmentID, shipmentLineID, qty string, serials []string) map[string]any {
	t.Helper()
	return c.mustPost("/sales/shipments/"+shipmentID+"/returns",
		stage4D2SalesReturnBody(shipmentLineID, qty, serials), http.StatusCreated)
}

func stage4D2PurchaseReturnBody(receiptLineID, qty string, serials []string) map[string]any {
	line := map[string]any{"receipt_line_id": receiptLineID, "quantity": qty}
	if serials != nil {
		line["serials"] = serials
	}
	return map[string]any{
		"return_date": todayUTC(),
		"reason":      "stage4d2 purchase return",
		"remark":      "stage4d2 purchase return",
		"lines":       []map[string]any{line},
	}
}

func stage4D2PurchaseReturnOK(t *testing.T, c *client, receiptID, receiptLineID, qty string, serials []string) map[string]any {
	t.Helper()
	return c.mustPost("/purchase/receipts/"+receiptID+"/returns",
		stage4D2PurchaseReturnBody(receiptLineID, qty, serials), http.StatusCreated)
}

func stage4D2Lines(t *testing.T, doc map[string]any) []map[string]any {
	t.Helper()
	raw, ok := doc["lines"].([]any)
	if !ok {
		t.Fatalf("document lines missing: %v", doc)
	}
	lines := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		line, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("document line = %v", item)
		}
		lines = append(lines, line)
	}
	return lines
}

func stage4D2StringList(t *testing.T, m map[string]any, key string) []string {
	t.Helper()
	raw, ok := m[key]
	if !ok || raw == nil {
		return nil
	}
	items, ok := raw.([]any)
	if !ok {
		t.Fatalf("field %s = %v is not array", key, raw)
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		value, ok := item.(string)
		if !ok {
			t.Fatalf("field %s item = %v is not string", key, item)
		}
		out = append(out, value)
	}
	return out
}

func stage4D2AssertSet(t *testing.T, label string, got []string, want ...string) {
	t.Helper()
	gotCopy := append([]string(nil), got...)
	wantCopy := append([]string(nil), want...)
	sort.Strings(gotCopy)
	sort.Strings(wantCopy)
	if len(gotCopy) != len(wantCopy) {
		t.Fatalf("%s = %v, want set %v", label, got, want)
	}
	for i := range gotCopy {
		if gotCopy[i] != wantCopy[i] {
			t.Fatalf("%s = %v, want set %v", label, got, want)
		}
	}
}

func stage4D2AssertAllocations(t *testing.T, label string, line map[string]any, want map[string]float64) {
	t.Helper()
	raw, ok := line["batches"]
	if !ok || raw == nil {
		if len(want) == 0 {
			return
		}
		t.Fatalf("%s batches = %v, want %v", label, raw, want)
	}
	items, ok := raw.([]any)
	if !ok {
		t.Fatalf("%s batches = %v is not array", label, raw)
	}
	got := map[string]float64{}
	for _, item := range items {
		allocation, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("%s allocation = %v", label, item)
		}
		quantity, err := strconv.ParseFloat(text(allocation, "quantity"), 64)
		if err != nil {
			t.Fatalf("%s allocation quantity = %v: %v", label, allocation["quantity"], err)
		}
		got[text(allocation, "batch_no")] += quantity
	}
	if len(got) != len(want) {
		t.Fatalf("%s allocations = %v, want %v", label, got, want)
	}
	for batchNo, wantQty := range want {
		if gotQty, exists := got[batchNo]; !exists || !nearlyEqual(gotQty, wantQty) {
			t.Fatalf("%s allocations = %v, want %v", label, got, want)
		}
	}
}

func stage4D2FindBatchRow(t *testing.T, c *client, materialID, batchNo string) map[string]any {
	t.Helper()
	items := listItems(c, "/inventory/batches?material_id="+materialID+"&keyword="+url.QueryEscape(batchNo)+"&page_size=100", http.StatusOK)
	for _, item := range items {
		if text(item, "batch_no") == batchNo {
			return item
		}
	}
	t.Fatalf("batch %q for material %s not found in %v", batchNo, materialID, items)
	return nil
}

func stage4D2AssertNoBatch(t *testing.T, c *client, materialID, batchNo string) {
	t.Helper()
	items := listItems(c, "/inventory/batches?material_id="+materialID+"&keyword="+url.QueryEscape(batchNo)+"&page_size=100", http.StatusOK)
	for _, item := range items {
		if text(item, "batch_no") == batchNo {
			t.Fatalf("batch %q unexpectedly exists: %v", batchNo, item)
		}
	}
}

func stage4D2AssertBatchOnHand(t *testing.T, c *client, materialID, batchNo string, want float64) {
	t.Helper()
	row := stage4D2FindBatchRow(t, c, materialID, batchNo)
	if got := number(t, row, "on_hand"); !nearlyEqual(got, want) {
		t.Fatalf("batch %s on_hand = %v, want %v", batchNo, got, want)
	}
}

func stage4D2FindSerialRow(t *testing.T, c *client, materialID, serialNo string) map[string]any {
	t.Helper()
	items := listItems(c, "/inventory/serials?material_id="+materialID+"&keyword="+url.QueryEscape(serialNo)+"&page_size=100", http.StatusOK)
	for _, item := range items {
		if text(item, "serial_no") == serialNo {
			return item
		}
	}
	t.Fatalf("serial %q for material %s not found in %v", serialNo, materialID, items)
	return nil
}

func stage4D2TraceBatch(t *testing.T, c *client, batchID string) map[string]any {
	t.Helper()
	return c.mustGet("/inventory/traceability?batch_id="+url.QueryEscape(batchID), http.StatusOK)
}

func stage4D2TraceSerial(t *testing.T, c *client, serialNo string) map[string]any {
	t.Helper()
	return c.mustGet("/inventory/traceability?serial_no="+url.QueryEscape(serialNo), http.StatusOK)
}

func stage4D2TraceMovements(t *testing.T, trace map[string]any) []map[string]any {
	t.Helper()
	raw, ok := trace["movements"].([]any)
	if !ok {
		t.Fatalf("trace movements missing: %v", trace)
	}
	movements := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		movement, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("trace movement = %v", item)
		}
		movements = append(movements, movement)
	}
	return movements
}

type stage4D2ShipTask struct {
	path string
	body map[string]any
	key  string
}

func stage4D2ConcurrentShip(t *testing.T, c *client, tasks []stage4D2ShipTask) []stage4D1Result {
	t.Helper()
	return stage4D2ConcurrentPosts(t, c, tasks)
}

func stage4D2ConcurrentPosts(t *testing.T, c *client, tasks []stage4D2ShipTask) []stage4D1Result {
	t.Helper()
	results := make(chan stage4D1Result, len(tasks))
	var wg sync.WaitGroup
	for _, task := range tasks {
		wg.Add(1)
		go func(task stage4D2ShipTask) {
			defer wg.Done()
			status, payload := c.postWithHeaders(task.path, task.body, map[string]string{"Idempotency-Key": task.key})
			results <- stage4D1Result{status: status, payload: payload}
		}(task)
	}
	wg.Wait()
	close(results)
	out := make([]stage4D1Result, 0, len(tasks))
	for result := range results {
		out = append(out, result)
	}
	return out
}
