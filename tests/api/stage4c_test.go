//go:build integration

package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"testing"
	"time"
)

const (
	stage4CAmount4Pattern   = `^-?\d+\.\d{4}$`
	stage4CQuantity6Pattern = `^-?\d+\.\d{6}$`
	stage4CCodePattern      = `^CA-\d{8}-\d{4}$`
)

// TestStage4C shares one sequential database fixture across its 15 subtests;
// each subtest reads current balances before changing them. Cross-subtest counts
// assume no parallel test process owns the dedicated Stage 4C database. The
// demo database contains a single tenant, so tenant isolation is asserted via
// tenant_id and the dept-scoped user rather than a second seeded tenant.
func TestStage4C(t *testing.T) {
	admin := newClient(t).login(
		env("TEST_ADMIN_USERNAME", "admin"),
		env("TEST_ADMIN_PASSWORD", "Admin@123456"),
	)
	demoDept := newClient(t).login("demo_dept", env("TEST_DEMO_PASSWORD", "Demo@123456"))

	// Stage 4B leaves tenant-wide approval flows behind. Deactivate every active
	// flow so Stage 4C can create and approve its own orders when it runs after
	// Stage 4B in the full clean-database chain.
	stage4CDeactivateApprovalFlows(t, admin)

	now := time.Now().UTC()
	today := now.Format("2006-01-02")

	customer := findItem(listItems(admin, "/masterdata/partners?keyword=CUS-DEMO-001&page_size=20", http.StatusOK), "code", "CUS-DEMO-001")
	supplier := findItem(listItems(admin, "/masterdata/partners?keyword=SUP-DEMO-001&page_size=20", http.StatusOK), "code", "SUP-DEMO-001")
	warehouse := findItem(listItems(admin, "/masterdata/warehouses?keyword=WH-SH&page_size=20", http.StatusOK), "code", "WH-SH")
	eastWarehouse := findItem(listItems(admin, "/masterdata/warehouses?keyword=WH-EAST&page_size=20", http.StatusOK), "code", "WH-EAST")
	material := findItem(listItems(admin, "/masterdata/materials?keyword=MAT-DEMO-004&page_size=20", http.StatusOK), "code", "MAT-DEMO-004")
	materialAlt := findItem(listItems(admin, "/masterdata/materials?keyword=MAT-DEMO-001&page_size=20", http.StatusOK), "code", "MAT-DEMO-001")
	materialThird := findItem(listItems(admin, "/masterdata/materials?keyword=MAT-DEMO-003&page_size=20", http.StatusOK), "code", "MAT-DEMO-003")
	materialEast := findItem(listItems(admin, "/masterdata/materials?keyword=MAT-DEMO-011&page_size=20", http.StatusOK), "code", "MAT-DEMO-011")
	materialEmpty := findItem(listItems(admin, "/masterdata/materials?keyword=MAT-DEMO-005&page_size=20", http.StatusOK), "code", "MAT-DEMO-005")
	unit := findItem(listItems(admin, "/masterdata/units?keyword=PCS&page_size=20", http.StatusOK), "code", "PCS")
	vat0 := findItem(listItems(admin, "/masterdata/tax-rates?keyword=VAT0&page_size=20", http.StatusOK), "code", "VAT0")
	vat13 := findItem(listItems(admin, "/masterdata/tax-rates?keyword=VAT13&page_size=20", http.StatusOK), "code", "VAT13")
	if customer == nil || supplier == nil || warehouse == nil || eastWarehouse == nil || material == nil ||
		materialAlt == nil || materialThird == nil || materialEast == nil || materialEmpty == nil ||
		unit == nil || vat0 == nil || vat13 == nil {
		t.Fatal("demo master data missing")
	}
	customerID := text(customer, "id")
	supplierID := text(supplier, "id")
	warehouseID := text(warehouse, "id")
	eastWarehouseID := text(eastWarehouse, "id")
	materialID := text(material, "id")
	materialAltID := text(materialAlt, "id")
	materialThirdID := text(materialThird, "id")
	materialEastID := text(materialEast, "id")
	materialEmptyID := text(materialEmpty, "id")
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

	ensureTestYear(t, admin, now.Year())
	periods := getArray(admin, "/finance/periods?year="+strconv.Itoa(now.Year()), http.StatusOK)
	var currentPeriod map[string]any
	for _, period := range periods {
		if month, ok := period["month"].(float64); ok && int(month) == int(now.Month()) {
			currentPeriod = period
			break
		}
	}
	if currentPeriod == nil {
		t.Fatalf("current accounting period month %d not found", now.Month())
	}
	if text(currentPeriod, "status") == "closed" {
		admin.mustPost("/finance/periods/"+text(currentPeriod, "id")+"/reopen", nil, http.StatusOK)
	}

	ensureStage3HStock(t, admin, supplierID, warehouseID, materialID, today)
	if balance := stage3IBalanceMaybe(t, admin, eastWarehouseID, materialEastID); balance == nil || number(t, balance, "on_hand") <= 0 {
		stage3ICreatePurchaseReceipt(
			t, admin, supplierID, eastWarehouseID, materialEastID, vat0ID,
			"10", "60.00", false, "CNY", "", today, today, "stage4c-east-stock",
		)
	}

	// 1. Baseline: inventory valuation equals the inventory GL balance.
	t.Run("baseline valuation reconciles to GL", func(t *testing.T) {
		valuation := stage4CValuation(t, admin, "page_size=200")
		reconciliation := stage4CReconciliation(t, admin)

		items := stage4CItems(t, valuation, "items")
		if len(items) == 0 {
			t.Fatal("valuation items are empty")
		}
		stage4CExpectTotalMatchesItems(t, valuation, items, 200)
		totalValue := number(t, valuation, "total_value")
		if totalValue <= 0 {
			t.Fatalf("valuation total_value = %v, want > 0", totalValue)
		}
		sum := 0.0
		for _, item := range items {
			sum += number(t, item, "value")
			if got := text(item, "warehouse_id"); got == "" {
				t.Fatalf("valuation item warehouse_id is empty: %v", item)
			}
			if got := text(item, "material_id"); got == "" {
				t.Fatalf("valuation item material_id is empty: %v", item)
			}
			stage4CExpectFormat(t, item, "on_hand", stage4CQuantity6Pattern)
			stage4CExpectFormat(t, item, "avg_cost", stage4CQuantity6Pattern)
			stage4CExpectFormat(t, item, "value", stage4CAmount4Pattern)
		}
		if !nearlyEqual(sum, totalValue) {
			t.Fatalf("valuation items sum = %v, total_value = %v", sum, totalValue)
		}

		inventoryValue := number(t, reconciliation, "inventory_value")
		glBalance := number(t, reconciliation, "gl_balance")
		difference := number(t, reconciliation, "difference")
		if math.Abs(totalValue-inventoryValue) > 0.01 {
			t.Fatalf("valuation total_value = %v, reconciliation inventory_value = %v", totalValue, inventoryValue)
		}
		if math.Abs(inventoryValue-glBalance) > 0.01 {
			t.Fatalf("reconciliation inventory_value = %v, gl_balance = %v", inventoryValue, glBalance)
		}
		if math.Abs(difference) > 0.01 {
			t.Fatalf("reconciliation difference = %v, want <= 0.01", difference)
		}
		if !stage4BBool(t, reconciliation, "balanced") {
			t.Fatalf("reconciliation balanced = false: %v", reconciliation)
		}
		if got := text(reconciliation, "scope"); got == "" {
			t.Fatal("reconciliation scope is empty")
		}
		if got := number(t, reconciliation, "tolerance"); !nearlyEqual(got, 0.01) {
			t.Fatalf("reconciliation tolerance = %v, want 0.01", got)
		}
		if got := len(stage4CItems(t, reconciliation, "items")); got == 0 {
			t.Fatal("reconciliation organization items are empty")
		}
		stage4CExpectReconciliationItems(t, reconciliation)
	})

	// 2. An upward cost adjustment posts inventory debit / cost adjustment credit.
	t.Run("increase avg cost posts balanced voucher", func(t *testing.T) {
		before := stage4CBalance(t, admin, warehouseID, materialID)
		onHand := number(t, before, "on_hand")
		oldAvgCost := number(t, before, "avg_cost")
		if onHand <= 0 {
			t.Fatalf("on_hand = %v, want > 0", onHand)
		}
		newAvgCost := stage4COffset(t, text(before, "avg_cost"), 10)
		reason := stage4BUnique("stage4c-increase")
		adjustment := stage4CPostAdjustment(t, admin,
			stage4CAdjustmentBody(warehouseID, materialID, today, reason, newAvgCost), "")

		adjustmentID := text(adjustment, "id")
		if adjustmentID == "" {
			t.Fatal("created adjustment id is empty")
		}
		if got := text(adjustment, "tenant_id"); got != tenantID {
			t.Fatalf("adjustment tenant_id = %q, want %q", got, tenantID)
		}
		if got := text(adjustment, "org_id"); got == "" {
			t.Fatal("adjustment org_id is empty")
		}
		if got := text(adjustment, "code"); !regexp.MustCompile(stage4CCodePattern).MatchString(got) {
			t.Fatalf("adjustment code = %q, want %s", got, stage4CCodePattern)
		}
		if got := text(adjustment, "adjustment_date"); got != today {
			t.Fatalf("adjustment date = %q, want %q", got, today)
		}
		if got := text(adjustment, "reason"); got != reason {
			t.Fatalf("adjustment reason = %q, want %q", got, reason)
		}
		stage4CExpectFormat(t, adjustment, "total_amount", stage4CAmount4Pattern)

		totalAmount := number(t, adjustment, "total_amount")
		lines := stage4CItems(t, adjustment, "lines")
		if len(lines) != 1 {
			t.Fatalf("adjustment lines = %d, want 1", len(lines))
		}
		line := lines[0]
		if got := number(t, line, "on_hand"); !nearlyEqual(got, onHand) {
			t.Fatalf("line on_hand = %v, want %v", got, onHand)
		}
		if got := text(line, "old_avg_cost"); !nearlyEqual(numberFromText(t, got), oldAvgCost) {
			t.Fatalf("line old_avg_cost = %q, want %v", got, oldAvgCost)
		}
		if got := text(line, "new_avg_cost"); !nearlyEqual(numberFromText(t, got), numberFromText(t, newAvgCost)) {
			t.Fatalf("line new_avg_cost = %q, want %q", got, newAvgCost)
		}
		stage4CExpectFormat(t, line, "on_hand", stage4CQuantity6Pattern)
		stage4CExpectFormat(t, line, "old_avg_cost", stage4CQuantity6Pattern)
		stage4CExpectFormat(t, line, "new_avg_cost", stage4CQuantity6Pattern)
		stage4CExpectFormat(t, line, "old_value", stage4CAmount4Pattern)
		stage4CExpectFormat(t, line, "new_value", stage4CAmount4Pattern)
		stage4CExpectFormat(t, line, "amount", stage4CAmount4Pattern)
		oldValue := number(t, line, "old_value")
		newValue := number(t, line, "new_value")
		amount := number(t, line, "amount")
		if !nearlyEqual(oldValue, onHand*oldAvgCost) {
			t.Fatalf("line old_value = %v, want %v", oldValue, onHand*oldAvgCost)
		}
		if !nearlyEqual(newValue, onHand*numberFromText(t, newAvgCost)) {
			t.Fatalf("line new_value = %v, want %v", newValue, onHand*numberFromText(t, newAvgCost))
		}
		if !nearlyEqual(amount, newValue-oldValue) {
			t.Fatalf("line amount = %v, want %v", amount, newValue-oldValue)
		}
		if !nearlyEqual(amount, onHand*10) {
			t.Fatalf("line amount = %v, want %v", amount, onHand*10)
		}
		if !nearlyEqual(totalAmount, amount) {
			t.Fatalf("total_amount = %v, want %v", totalAmount, amount)
		}

		voucherCode := text(adjustment, "voucher_code")
		if voucherCode == "" {
			t.Fatal("adjustment voucher_code is empty")
		}
		voucherLines := stage4CVoucherLines(t, admin, adjustment)
		if len(voucherLines) != 2 {
			t.Fatalf("cost adjustment voucher lines = %d, want 2", len(voucherLines))
		}
		assertVoucherBalanced(t, voucherLines)
		inventoryLine := stage4CFindLine(t, voucherLines, "1405")
		costLine := stage4CFindLine(t, voucherLines, "6402")
		if got := number(t, inventoryLine, "debit"); !nearlyEqual(got, totalAmount) {
			t.Fatalf("inventory debit = %v, want %v", got, totalAmount)
		}
		if got := number(t, inventoryLine, "credit"); !nearlyEqual(got, 0) {
			t.Fatalf("inventory credit = %v, want 0", got)
		}
		if got := number(t, costLine, "credit"); !nearlyEqual(got, totalAmount) {
			t.Fatalf("cost adjustment credit = %v, want %v", got, totalAmount)
		}
		if got := number(t, costLine, "debit"); !nearlyEqual(got, 0) {
			t.Fatalf("cost adjustment debit = %v, want 0", got)
		}

		transactions := stage4CItems(t, admin.mustGet(
			"/inventory/transactions?warehouse_id="+warehouseID+"&material_id="+materialID+"&page_size=200",
			http.StatusOK,
		), "items")
		var adjustTransaction map[string]any
		for _, item := range transactions {
			if text(item, "biz_id") == adjustmentID {
				adjustTransaction = item
				break
			}
		}
		if adjustTransaction == nil {
			t.Fatalf("cost adjustment transaction for %s not found", adjustmentID)
		}
		if got := text(adjustTransaction, "direction"); got != "adjust" {
			t.Fatalf("transaction direction = %q, want adjust", got)
		}
		if got := text(adjustTransaction, "biz_type"); got != "cost_adjustment" {
			t.Fatalf("transaction biz_type = %q, want cost_adjustment", got)
		}
		if got := text(adjustTransaction, "biz_code"); got != text(adjustment, "code") {
			t.Fatalf("transaction biz_code = %q, want %q", got, text(adjustment, "code"))
		}
		if got := number(t, adjustTransaction, "quantity"); !nearlyEqual(got, 0) {
			t.Fatalf("transaction quantity = %v, want 0", got)
		}
		if got := number(t, adjustTransaction, "amount"); !nearlyEqual(got, totalAmount) {
			t.Fatalf("transaction amount = %v, want %v", got, totalAmount)
		}

		after := stage4CBalance(t, admin, warehouseID, materialID)
		if got := number(t, after, "on_hand"); !nearlyEqual(got, onHand) {
			t.Fatalf("on_hand after adjustment = %v, want %v", got, onHand)
		}
		if got := number(t, after, "avg_cost"); !nearlyEqual(got, numberFromText(t, newAvgCost)) {
			t.Fatalf("avg_cost after adjustment = %v, want %q", got, newAvgCost)
		}

		valuation := stage4CValuation(t, admin, "warehouse_id="+warehouseID+"&material_id="+materialID+"&page_size=20")
		valuationItems := stage4CItems(t, valuation, "items")
		if len(valuationItems) != 1 {
			t.Fatalf("valuation items for adjusted material = %d, want 1", len(valuationItems))
		}
		if got := number(t, valuationItems[0], "value"); !nearlyEqual(got, onHand*numberFromText(t, newAvgCost)) {
			t.Fatalf("valuation value = %v, want %v", got, onHand*numberFromText(t, newAvgCost))
		}

		stage4CExpectBalanced(t, admin)
	})

	// 3. A downward cost adjustment posts the reverse voucher.
	t.Run("decrease avg cost posts reverse voucher", func(t *testing.T) {
		before := stage4CBalance(t, admin, warehouseID, materialID)
		onHand := number(t, before, "on_hand")
		oldAvgCost := number(t, before, "avg_cost")
		if oldAvgCost < 5 {
			t.Fatalf("avg_cost = %v, cannot decrease by 5", oldAvgCost)
		}
		newAvgCost := stage4COffset(t, text(before, "avg_cost"), -5)
		reason := stage4BUnique("stage4c-decrease")
		adjustment := stage4CPostAdjustment(t, admin,
			stage4CAdjustmentBody(warehouseID, materialID, today, reason, newAvgCost), "")

		totalAmount := number(t, adjustment, "total_amount")
		if totalAmount >= 0 {
			t.Fatalf("decrease total_amount = %v, want < 0", totalAmount)
		}
		if !nearlyEqual(totalAmount, -5*onHand) {
			t.Fatalf("decrease total_amount = %v, want -5 * on_hand = %v", totalAmount, -5*onHand)
		}
		lines := stage4CItems(t, adjustment, "lines")
		if len(lines) != 1 {
			t.Fatalf("decrease lines = %d, want 1", len(lines))
		}
		line := lines[0]
		oldValue := number(t, line, "old_value")
		newValue := number(t, line, "new_value")
		amount := number(t, line, "amount")
		if got := number(t, line, "on_hand"); !nearlyEqual(got, onHand) {
			t.Fatalf("decrease line on_hand = %v, want %v", got, onHand)
		}
		if got := number(t, line, "old_avg_cost"); !nearlyEqual(got, oldAvgCost) {
			t.Fatalf("decrease line old_avg_cost = %v, want %v", got, oldAvgCost)
		}
		if got := number(t, line, "new_avg_cost"); !nearlyEqual(got, numberFromText(t, newAvgCost)) {
			t.Fatalf("decrease line new_avg_cost = %v, want %q", got, newAvgCost)
		}
		if !nearlyEqual(oldValue, onHand*oldAvgCost) {
			t.Fatalf("decrease line old_value = %v, want %v", oldValue, onHand*oldAvgCost)
		}
		if !nearlyEqual(newValue, onHand*numberFromText(t, newAvgCost)) {
			t.Fatalf("decrease line new_value = %v, want %v", newValue, onHand*numberFromText(t, newAvgCost))
		}
		if !nearlyEqual(amount, newValue-oldValue) {
			t.Fatalf("decrease line amount = %v, want %v", amount, newValue-oldValue)
		}
		if !nearlyEqual(amount, -5*onHand) {
			t.Fatalf("decrease line amount = %v, want -5 * on_hand = %v", amount, -5*onHand)
		}

		transactions := stage4CItems(t, admin.mustGet(
			"/inventory/transactions?warehouse_id="+warehouseID+"&material_id="+materialID+"&page_size=200",
			http.StatusOK,
		), "items")
		var adjustTransaction map[string]any
		for _, item := range transactions {
			if text(item, "biz_id") == text(adjustment, "id") {
				adjustTransaction = item
				break
			}
		}
		if adjustTransaction == nil {
			t.Fatalf("decrease transaction for adjustment %s not found", text(adjustment, "id"))
		}
		if got := text(adjustTransaction, "direction"); got != "adjust" {
			t.Fatalf("decrease transaction direction = %q, want adjust", got)
		}
		if got := number(t, adjustTransaction, "quantity"); !nearlyEqual(got, 0) {
			t.Fatalf("decrease transaction quantity = %v, want 0", got)
		}
		if got := number(t, adjustTransaction, "amount"); !nearlyEqual(got, totalAmount) {
			t.Fatalf("decrease transaction amount = %v, want %v", got, totalAmount)
		}

		voucherLines := stage4CVoucherLines(t, admin, adjustment)
		if len(voucherLines) != 2 {
			t.Fatalf("decrease voucher lines = %d, want 2", len(voucherLines))
		}
		assertVoucherBalanced(t, voucherLines)
		inventoryLine := stage4CFindLine(t, voucherLines, "1405")
		costLine := stage4CFindLine(t, voucherLines, "6402")
		if got := number(t, inventoryLine, "credit"); !nearlyEqual(got, math.Abs(totalAmount)) {
			t.Fatalf("inventory credit = %v, want %v", got, math.Abs(totalAmount))
		}
		if got := number(t, inventoryLine, "debit"); !nearlyEqual(got, 0) {
			t.Fatalf("inventory debit = %v, want 0", got)
		}
		if got := number(t, costLine, "debit"); !nearlyEqual(got, math.Abs(totalAmount)) {
			t.Fatalf("cost adjustment debit = %v, want %v", got, math.Abs(totalAmount))
		}
		if got := number(t, costLine, "credit"); !nearlyEqual(got, 0) {
			t.Fatalf("cost adjustment credit = %v, want 0", got)
		}

		after := stage4CBalance(t, admin, warehouseID, materialID)
		if got := number(t, after, "avg_cost"); !nearlyEqual(got, numberFromText(t, newAvgCost)) {
			t.Fatalf("avg_cost after decrease = %v, want %q", got, newAvgCost)
		}
		stage4CExpectBalanced(t, admin)
	})

	// 4. Multi-line adjustment with a zero net total: two materials are
	// reclassified and no GL voucher is created.
	t.Run("multi-line adjustment", func(t *testing.T) {
		firstBalance := stage4CBalance(t, admin, warehouseID, materialAltID)
		secondBalance := stage4CBalance(t, admin, warehouseID, materialThirdID)
		firstOnHand := number(t, firstBalance, "on_hand")
		secondOnHand := number(t, secondBalance, "on_hand")
		if firstOnHand <= 0 || secondOnHand <= 0 {
			t.Fatalf("multi-line stock on_hand = %v/%v, want both > 0", firstOnHand, secondOnHand)
		}
		if !nearlyEqual(firstOnHand, secondOnHand) {
			t.Fatalf("multi-line zero-net precondition on_hand = %v/%v, want equal", firstOnHand, secondOnHand)
		}
		firstNewAvg := stage4COffset(t, text(firstBalance, "avg_cost"), 10)
		secondNewAvg := stage4COffset(t, text(secondBalance, "avg_cost"), -10)
		if numberFromText(t, secondNewAvg) < 0 {
			t.Fatalf("multi-line second new avg cost = %q, want >= 0", secondNewAvg)
		}
		reason := stage4BUnique("stage4c-multiline")
		date := today
		adjustment := stage4CPostAdjustment(t, admin, map[string]any{
			"adjustment_date": date,
			"reason":          reason,
			"lines": []map[string]any{
				{"warehouse_id": warehouseID, "material_id": materialAltID, "new_avg_cost": firstNewAvg, "remark": "stage4c-up"},
				{"warehouse_id": warehouseID, "material_id": materialThirdID, "new_avg_cost": secondNewAvg, "remark": "stage4c-down"},
			},
		}, "")

		if got := number(t, adjustment, "total_amount"); !nearlyEqual(got, 0) {
			t.Fatalf("multi-line total_amount = %v, want 0", got)
		}
		if got := text(adjustment, "voucher_code"); got != "" {
			t.Fatalf("zero-net adjustment voucher_code = %q, want empty", got)
		}
		if got := len(stage4CItems(t, adjustment, "lines")); got != 2 {
			t.Fatalf("multi-line lines = %d, want 2", got)
		}
		if voucher := findVoucherBySource(admin, text(adjustment, "code")); voucher != nil {
			t.Fatalf("zero-net adjustment unexpectedly created voucher %v", voucher)
		}

		lines := stage4CItems(t, adjustment, "lines")
		firstLine := lines[0]
		secondLine := lines[1]
		if got := stage4BInt(t, firstLine, "line_no"); got != 1 {
			t.Fatalf("first line_no = %d, want 1", got)
		}
		if got := stage4BInt(t, secondLine, "line_no"); got != 2 {
			t.Fatalf("second line_no = %d, want 2", got)
		}
		if got := text(firstLine, "material_id"); got != materialAltID {
			t.Fatalf("first line material_id = %q, want %q", got, materialAltID)
		}
		if got := text(secondLine, "material_id"); got != materialThirdID {
			t.Fatalf("second line material_id = %q, want %q", got, materialThirdID)
		}
		if got := number(t, firstLine, "new_avg_cost"); !nearlyEqual(got, numberFromText(t, firstNewAvg)) {
			t.Fatalf("first line new_avg_cost = %v, want %q", got, firstNewAvg)
		}
		if got := number(t, secondLine, "new_avg_cost"); !nearlyEqual(got, numberFromText(t, secondNewAvg)) {
			t.Fatalf("second line new_avg_cost = %v, want %q", got, secondNewAvg)
		}
		if got := number(t, firstLine, "amount"); !nearlyEqual(got, firstOnHand*10) {
			t.Fatalf("first line amount = %v, want %v", got, firstOnHand*10)
		}
		if got := number(t, secondLine, "amount"); !nearlyEqual(got, -secondOnHand*10) {
			t.Fatalf("second line amount = %v, want %v", got, -secondOnHand*10)
		}

		firstAfter := stage4CBalance(t, admin, warehouseID, materialAltID)
		secondAfter := stage4CBalance(t, admin, warehouseID, materialThirdID)
		if got := number(t, firstAfter, "avg_cost"); !nearlyEqual(got, numberFromText(t, firstNewAvg)) {
			t.Fatalf("first material avg_cost = %v, want %q", got, firstNewAvg)
		}
		if got := number(t, secondAfter, "avg_cost"); !nearlyEqual(got, numberFromText(t, secondNewAvg)) {
			t.Fatalf("second material avg_cost = %v, want %q", got, secondNewAvg)
		}
		stage4CExpectBalanced(t, admin)
	})

	// 5. Invalid adjustment inputs are rejected without side effects.
	t.Run("adjustment validation", func(t *testing.T) {
		countBefore := stage4BInt(t, admin.mustGet("/inventory/cost-adjustments?page_size=1", http.StatusOK), "total")
		transactionTotalBefore := stage4CAllTransactionTotal(t, admin)
		voucherTotalBefore := stage4CAllVoucherTotal(t, admin)
		balance := stage4CBalance(t, admin, warehouseID, materialID)
		currentAvg := text(balance, "avg_cost")
		date := today
		future := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
		reason := stage4BUnique("stage4c-validation")

		admin.expectError(http.MethodPost, "/inventory/cost-adjustments",
			stage4CAdjustmentBody(warehouseID, materialID, date, "   ", stage4COffset(t, currentAvg, 5)),
			http.StatusBadRequest, "REASON_REQUIRED")
		admin.expectError(http.MethodPost, "/inventory/cost-adjustments",
			stage4CAdjustmentBody(warehouseID, materialID, date, reason, "-5.000000"),
			http.StatusBadRequest, "ADJUSTMENT_INVALID")
		admin.expectError(http.MethodPost, "/inventory/cost-adjustments",
			stage4CAdjustmentBody(warehouseID, materialID, date, reason, currentAvg),
			http.StatusBadRequest, "ADJUSTMENT_INVALID")
		admin.expectError(http.MethodPost, "/inventory/cost-adjustments",
			map[string]any{
				"adjustment_date": date,
				"reason":          reason,
				"lines": []map[string]any{
					{"warehouse_id": warehouseID, "material_id": materialID, "new_avg_cost": stage4COffset(t, currentAvg, 1)},
					{"warehouse_id": warehouseID, "material_id": materialID, "new_avg_cost": stage4COffset(t, currentAvg, 2)},
				},
			}, http.StatusBadRequest, "ADJUSTMENT_INVALID")
		admin.expectError(http.MethodPost, "/inventory/cost-adjustments",
			stage4CAdjustmentBody(warehouseID, materialID, future, reason, stage4COffset(t, currentAvg, 5)),
			http.StatusBadRequest, "BAD_REQUEST")
		admin.expectError(http.MethodPost, "/inventory/cost-adjustments",
			stage4CAdjustmentBody("not-a-uuid", materialID, date, reason, "1.000000"),
			http.StatusBadRequest, "ADJUSTMENT_INVALID")
		admin.expectError(http.MethodPost, "/inventory/cost-adjustments",
			stage4CAdjustmentBody(warehouseID, materialEmptyID, date, reason, "1.000000"),
			http.StatusBadRequest, "ADJUSTMENT_INVALID")
		admin.expectError(http.MethodPost, "/inventory/cost-adjustments",
			map[string]any{"adjustment_date": date, "reason": reason, "lines": []map[string]any{}},
			http.StatusBadRequest, "ADJUSTMENT_INVALID")
		admin.expectError(http.MethodPost, "/inventory/cost-adjustments",
			stage4CAdjustmentBody(warehouseID, materialID, "not-a-date", reason, stage4COffset(t, currentAvg, 5)),
			http.StatusBadRequest, "BAD_REQUEST")
		admin.expectError(http.MethodPost, "/inventory/cost-adjustments",
			stage4CAdjustmentBody(warehouseID, materialID, date, reason, "1.1234567"),
			http.StatusBadRequest, "ADJUSTMENT_INVALID")

		const missingID = "00000000-0000-0000-0000-000000000099"
		admin.expectError(http.MethodPost, "/inventory/cost-adjustments",
			stage4CAdjustmentBody(missingID, materialID, date, reason, "1.000000"),
			http.StatusNotFound, "NOT_FOUND")
		admin.expectError(http.MethodPost, "/inventory/cost-adjustments",
			stage4CAdjustmentBody(warehouseID, missingID, date, reason, "1.000000"),
			http.StatusNotFound, "NOT_FOUND")
		admin.expectError(http.MethodGet, "/inventory/cost-adjustments/"+missingID, nil, http.StatusNotFound, "NOT_FOUND")

		eastBalance := stage4CBalance(t, admin, eastWarehouseID, materialEastID)
		if number(t, eastBalance, "on_hand") <= 0 {
			t.Fatalf("east warehouse stock on_hand = %v, want > 0", number(t, eastBalance, "on_hand"))
		}
		admin.expectError(http.MethodPost, "/inventory/cost-adjustments",
			map[string]any{
				"adjustment_date": date,
				"reason":          reason,
				"lines": []map[string]any{
					{"warehouse_id": warehouseID, "material_id": materialID, "new_avg_cost": stage4COffset(t, currentAvg, 1)},
					{"warehouse_id": eastWarehouseID, "material_id": materialEastID, "new_avg_cost": stage4COffset(t, text(eastBalance, "avg_cost"), 1)},
				},
			}, http.StatusBadRequest, "ADJUSTMENT_INVALID")

		countAfter := stage4BInt(t, admin.mustGet("/inventory/cost-adjustments?page_size=1", http.StatusOK), "total")
		if countAfter != countBefore {
			t.Fatalf("adjustment count after invalid requests = %d, want %d", countAfter, countBefore)
		}
		if got := stage4CAllTransactionTotal(t, admin); got != transactionTotalBefore {
			t.Fatalf("inventory transaction count after invalid requests = %d, want %d", got, transactionTotalBefore)
		}
		if got := stage4CAllVoucherTotal(t, admin); got != voucherTotalBefore {
			t.Fatalf("GL voucher count after invalid requests = %d, want %d", got, voucherTotalBefore)
		}
		after := stage4CBalance(t, admin, warehouseID, materialID)
		if got := text(after, "on_hand"); got != text(balance, "on_hand") {
			t.Fatalf("on_hand after invalid requests = %s, want %s", got, text(balance, "on_hand"))
		}
		if got := text(after, "avg_cost"); got != text(balance, "avg_cost") {
			t.Fatalf("avg_cost after invalid requests = %s, want %s", got, text(balance, "avg_cost"))
		}
	})

	// 6. A closed GL period rejects both ordinary and zero-net adjustments and
	// rolls back every side effect, including the zero-net period check.
	t.Run("closed period rolls back", func(t *testing.T) {
		anchorBalance := stage4CBalance(t, admin, warehouseID, materialID)
		stage4CPostAdjustment(t, admin,
			stage4CAdjustmentBody(warehouseID, materialID, today,
				stage4BUnique("stage4c-period-anchor"), stage4COffset(t, text(anchorBalance, "avg_cost"), 1)), "")

		admin.mustPost("/finance/periods/"+text(currentPeriod, "id")+"/close", nil, http.StatusOK)
		reopened := false
		defer func() {
			if !reopened {
				admin.mustPost("/finance/periods/"+text(currentPeriod, "id")+"/reopen", nil, http.StatusOK)
			}
		}()

		countBefore := stage4BInt(t, admin.mustGet("/inventory/cost-adjustments?page_size=1", http.StatusOK), "total")
		transactionTotalBefore := stage4CAllTransactionTotal(t, admin)
		voucherTotalBefore := stage4CAllVoucherTotal(t, admin)
		balanceBefore := stage4CBalance(t, admin, warehouseID, materialID)
		reason := stage4BUnique("stage4c-period-closed")
		body := stage4CAdjustmentBody(warehouseID, materialID, today, reason, stage4COffset(t, text(balanceBefore, "avg_cost"), 3))

		firstZeroNetBalance := stage4CBalance(t, admin, warehouseID, materialAltID)
		secondZeroNetBalance := stage4CBalance(t, admin, warehouseID, materialThirdID)
		firstZeroNetTransactionsBefore := stage4CTransactionTotal(t, admin, warehouseID, materialAltID)
		secondZeroNetTransactionsBefore := stage4CTransactionTotal(t, admin, warehouseID, materialThirdID)
		if !nearlyEqual(number(t, firstZeroNetBalance, "on_hand"), number(t, secondZeroNetBalance, "on_hand")) {
			t.Fatalf("zero-net closed-period precondition on_hand = %v/%v, want equal",
				number(t, firstZeroNetBalance, "on_hand"), number(t, secondZeroNetBalance, "on_hand"))
		}
		zeroNetReason := stage4BUnique("stage4c-period-zero-net")
		zeroNetBody := map[string]any{
			"adjustment_date": today,
			"reason":          zeroNetReason,
			"lines": []map[string]any{
				{"warehouse_id": warehouseID, "material_id": materialAltID, "new_avg_cost": stage4COffset(t, text(firstZeroNetBalance, "avg_cost"), 10)},
				{"warehouse_id": warehouseID, "material_id": materialThirdID, "new_avg_cost": stage4COffset(t, text(secondZeroNetBalance, "avg_cost"), -10)},
			},
		}

		admin.expectError(http.MethodPost, "/inventory/cost-adjustments", body, http.StatusConflict, "PERIOD_CLOSED")
		admin.expectError(http.MethodPost, "/inventory/cost-adjustments", zeroNetBody, http.StatusConflict, "PERIOD_CLOSED")

		balanceAfter := stage4CBalance(t, admin, warehouseID, materialID)
		if got := text(balanceAfter, "on_hand"); got != text(balanceBefore, "on_hand") {
			t.Fatalf("on_hand after closed-period rejection = %s, want %s", got, text(balanceBefore, "on_hand"))
		}
		if got := text(balanceAfter, "avg_cost"); got != text(balanceBefore, "avg_cost") {
			t.Fatalf("avg_cost after closed-period rejection = %s, want %s", got, text(balanceBefore, "avg_cost"))
		}
		zeroNetFirstAfter := stage4CBalance(t, admin, warehouseID, materialAltID)
		zeroNetSecondAfter := stage4CBalance(t, admin, warehouseID, materialThirdID)
		for _, pair := range []struct {
			name               string
			before             map[string]any
			after              map[string]any
			material           string
			transactionsBefore int
		}{
			{"first", firstZeroNetBalance, zeroNetFirstAfter, materialAltID, firstZeroNetTransactionsBefore},
			{"second", secondZeroNetBalance, zeroNetSecondAfter, materialThirdID, secondZeroNetTransactionsBefore},
		} {
			if got, want := text(pair.after, "on_hand"), text(pair.before, "on_hand"); got != want {
				t.Fatalf("zero-net %s on_hand after closed-period rejection = %s, want %s", pair.name, got, want)
			}
			if got, want := text(pair.after, "avg_cost"), text(pair.before, "avg_cost"); got != want {
				t.Fatalf("zero-net %s avg_cost after closed-period rejection = %s, want %s (%s)", pair.name, got, want, pair.material)
			}
			if got := stage4CTransactionTotal(t, admin, warehouseID, pair.material); got != pair.transactionsBefore {
				t.Fatalf("zero-net %s inventory transaction count after closed-period rejection = %d, want %d", pair.name, got, pair.transactionsBefore)
			}
		}
		countAfter := stage4BInt(t, admin.mustGet("/inventory/cost-adjustments?page_size=1", http.StatusOK), "total")
		if countAfter != countBefore {
			t.Fatalf("adjustment count after closed-period rejection = %d, want %d", countAfter, countBefore)
		}
		transactionTotalAfter := stage4CAllTransactionTotal(t, admin)
		if transactionTotalAfter != transactionTotalBefore {
			t.Fatalf("inventory transaction count after closed-period rejection = %d, want %d", transactionTotalAfter, transactionTotalBefore)
		}
		voucherTotalAfter := stage4CAllVoucherTotal(t, admin)
		if voucherTotalAfter != voucherTotalBefore {
			t.Fatalf("GL voucher count after closed-period rejection = %d, want %d", voucherTotalAfter, voucherTotalBefore)
		}

		matches := admin.mustGet("/inventory/cost-adjustments?keyword="+url.QueryEscape(reason)+"&page_size=20", http.StatusOK)
		if got := stage4BInt(t, matches, "total"); got != 0 {
			t.Fatalf("closed-period adjustment records = %d, want 0", got)
		}
		zeroNetMatches := admin.mustGet("/inventory/cost-adjustments?keyword="+url.QueryEscape(zeroNetReason)+"&page_size=20", http.StatusOK)
		if got := stage4BInt(t, zeroNetMatches, "total"); got != 0 {
			t.Fatalf("closed-period zero-net adjustment records = %d, want 0", got)
		}

		admin.mustPost("/finance/periods/"+text(currentPeriod, "id")+"/reopen", nil, http.StatusOK)
		reopened = true
		periods := getArray(admin, "/finance/periods?year="+strconv.Itoa(now.Year()), http.StatusOK)
		for _, period := range periods {
			if text(period, "id") == text(currentPeriod, "id") {
				if got := text(period, "status"); got != "open" {
					t.Fatalf("current period status after reopen = %q, want open", got)
				}
			}
		}
	})

	// 7. Cost endpoints require the dedicated cost permissions.
	t.Run("cost permissions", func(t *testing.T) {
		for _, path := range []string{
			"/inventory/cost-adjustments",
			"/inventory/valuation",
			"/inventory/reconciliation",
			"/inventory/cogs",
		} {
			demoDept.expectError(http.MethodGet, path, nil, http.StatusForbidden, "FORBIDDEN")
		}
		balance := stage4CBalance(t, admin, warehouseID, materialID)
		demoDept.expectError(http.MethodPost, "/inventory/cost-adjustments",
			stage4CAdjustmentBody(warehouseID, materialID, today, "stage4c denied", stage4COffset(t, text(balance, "avg_cost"), 1)),
			http.StatusForbidden, "FORBIDDEN")

		if got := stage4BInt(t, admin.mustGet("/inventory/cost-adjustments?page_size=1", http.StatusOK), "total"); got < 3 {
			t.Fatalf("admin adjustment list total = %d, want >= 3", got)
		}
		admin.mustGet("/inventory/valuation?page_size=1", http.StatusOK)
		admin.mustGet("/inventory/reconciliation", http.StatusOK)
	})

	// 8. Idempotent create: a replay returns the first response and only one
	// adjustment is posted; a different payload with the same key conflicts.
	t.Run("idempotent create", func(t *testing.T) {
		before := stage4CBalance(t, admin, warehouseID, materialID)
		onHand := number(t, before, "on_hand")
		newAvgCost := stage4COffset(t, text(before, "avg_cost"), 2)
		reason := stage4BUnique("stage4c-idempotent")
		date := today
		body := stage4CAdjustmentBody(warehouseID, materialID, date, reason, newAvgCost)
		key := stage4BUnique("stage4c-key")
		countBefore := stage4BInt(t, admin.mustGet("/inventory/cost-adjustments?page_size=1", http.StatusOK), "total")

		first := stage4CPostAdjustment(t, admin, body, key)
		firstID := text(first, "id")
		if firstID == "" {
			t.Fatal("first idempotent adjustment id is empty")
		}
		countAfterFirst := stage4BInt(t, admin.mustGet("/inventory/cost-adjustments?page_size=1", http.StatusOK), "total")
		if countAfterFirst != countBefore+1 {
			t.Fatalf("adjustment count after first create = %d, want %d", countAfterFirst, countBefore+1)
		}
		transactionAfterFirst := stage4CAllTransactionTotal(t, admin)
		voucherAfterFirst := stage4CCostAdjustmentVoucherTotal(t, admin)

		replayStatus, replayPayload, replayHeaders := stage4CPostAdjustmentRaw(t, admin, body, key)
		if replayStatus != http.StatusCreated {
			t.Fatalf("replayed adjustment status = %d, want 201, payload = %v", replayStatus, replayPayload)
		}
		replay := replayPayload.Data
		if got := replayHeaders.Get("Idempotency-Replayed"); got != "true" {
			t.Fatalf("replayed adjustment Idempotency-Replayed header = %q, want true", got)
		}
		if got := text(replay, "id"); got != firstID {
			t.Fatalf("replayed adjustment id = %q, want %q", got, firstID)
		}
		if got := text(replay, "total_amount"); got != text(first, "total_amount") {
			t.Fatalf("replayed total_amount = %q, want %q", got, text(first, "total_amount"))
		}
		countAfterReplay := stage4BInt(t, admin.mustGet("/inventory/cost-adjustments?page_size=1", http.StatusOK), "total")
		if countAfterReplay != countAfterFirst {
			t.Fatalf("adjustment count after replay = %d, want %d", countAfterReplay, countAfterFirst)
		}
		if got := stage4CAllTransactionTotal(t, admin); got != transactionAfterFirst {
			t.Fatalf("inventory transaction count after replay = %d, want %d", got, transactionAfterFirst)
		}
		if got := stage4CCostAdjustmentVoucherTotal(t, admin); got != voucherAfterFirst {
			t.Fatalf("cost adjustment voucher count after replay = %d, want %d", got, voucherAfterFirst)
		}

		conflictBody := stage4CAdjustmentBody(warehouseID, materialID, date, reason, stage4COffset(t, text(before, "avg_cost"), 3))
		status, payload, _ := stage4CPostAdjustmentRaw(t, admin, conflictBody, key)
		if status != http.StatusConflict || payload.Code != "IDEMPOTENCY_CONFLICT" {
			t.Fatalf("same-key different payload status = %d, code = %q, want 409 IDEMPOTENCY_CONFLICT", status, payload.Code)
		}
		countAfterConflict := stage4BInt(t, admin.mustGet("/inventory/cost-adjustments?page_size=1", http.StatusOK), "total")
		if countAfterConflict != countAfterFirst {
			t.Fatalf("adjustment count after conflict = %d, want %d", countAfterConflict, countAfterFirst)
		}
		if got := stage4CAllTransactionTotal(t, admin); got != transactionAfterFirst {
			t.Fatalf("inventory transaction count after conflict = %d, want %d", got, transactionAfterFirst)
		}
		if got := stage4CCostAdjustmentVoucherTotal(t, admin); got != voucherAfterFirst {
			t.Fatalf("cost adjustment voucher count after conflict = %d, want %d", got, voucherAfterFirst)
		}

		after := stage4CBalance(t, admin, warehouseID, materialID)
		if got := number(t, after, "on_hand"); !nearlyEqual(got, onHand) {
			t.Fatalf("on_hand after idempotent create = %v, want %v", got, onHand)
		}
		if got := number(t, after, "avg_cost"); !nearlyEqual(got, numberFromText(t, newAvgCost)) {
			t.Fatalf("avg_cost after idempotent create = %v, want %q", got, newAvgCost)
		}
		stage4CExpectBalanced(t, admin)
	})

	// 9. Valuation report filters and totals.
	t.Run("valuation report filters", func(t *testing.T) {
		filtered := stage4CValuation(t, admin, "warehouse_id="+warehouseID+"&material_id="+materialID+"&page_size=200")
		filteredItems := stage4CItems(t, filtered, "items")
		if len(filteredItems) != 1 {
			t.Fatalf("filtered valuation items = %d, want 1", len(filteredItems))
		}
		stage4CExpectTotalMatchesItems(t, filtered, filteredItems, 200)
		totalValue := number(t, filtered, "total_value")
		itemValue := number(t, filteredItems[0], "value")
		if !nearlyEqual(totalValue, itemValue) {
			t.Fatalf("filtered total_value = %v, want %v", totalValue, itemValue)
		}
		if got := text(filteredItems[0], "warehouse_id"); got != warehouseID {
			t.Fatalf("filtered warehouse_id = %q, want %q", got, warehouseID)
		}
		if got := text(filteredItems[0], "material_id"); got != materialID {
			t.Fatalf("filtered material_id = %q, want %q", got, materialID)
		}
		if got := number(t, filteredItems[0], "value"); !nearlyEqual(got,
			number(t, filteredItems[0], "on_hand")*number(t, filteredItems[0], "avg_cost")) {
			t.Fatalf("valuation value = %v, want on_hand * avg_cost", got)
		}

		keyword := stage4CValuation(t, admin, "keyword="+url.QueryEscape("MAT-DEMO-004")+"&page_size=200")
		keywordItems := stage4CItems(t, keyword, "items")
		if len(keywordItems) == 0 {
			t.Fatal("keyword valuation items are empty")
		}
		stage4CExpectTotalMatchesItems(t, keyword, keywordItems, 200)
		keywordSum := 0.0
		for _, item := range keywordItems {
			if got := text(item, "material_code"); got != "MAT-DEMO-004" {
				t.Fatalf("keyword valuation material_code = %q, want MAT-DEMO-004", got)
			}
			keywordSum += number(t, item, "value")
		}
		if got := number(t, keyword, "total_value"); !nearlyEqual(got, keywordSum) {
			t.Fatalf("keyword total_value = %v, want %v", got, keywordSum)
		}
		if got := number(t, keyword, "total_value"); !nearlyEqual(got, totalValue) {
			t.Fatalf("keyword total_value = %v, want %v", got, totalValue)
		}

		empty := stage4CValuation(t, admin, "keyword="+url.QueryEscape("stage4c-no-such-valuation")+"&page_size=20")
		if got := stage4BInt(t, empty, "total"); got != 0 {
			t.Fatalf("empty valuation total = %d, want 0", got)
		}
		if got := len(stage4BArray(t, empty, "items")); got != 0 {
			t.Fatalf("empty valuation items = %d, want 0", got)
		}
		stage4CExpectTotalMatchesItems(t, empty, nil, 20)
		if got := number(t, empty, "total_value"); !nearlyEqual(got, 0) {
			t.Fatalf("empty valuation total_value = %v, want 0", got)
		}

		pageOne := stage4CValuation(t, admin, "page_size=1&page=1")
		pageTwo := stage4CValuation(t, admin, "page_size=1&page=2")
		one := stage4CItems(t, pageOne, "items")
		two := stage4CItems(t, pageTwo, "items")
		if len(one) != 1 || len(two) != 1 {
			t.Fatalf("valuation page item counts = %d/%d, want 1/1", len(one), len(two))
		}
		if text(one[0], "material_id") == text(two[0], "material_id") && text(one[0], "warehouse_id") == text(two[0], "warehouse_id") {
			t.Fatalf("valuation page 1 and page 2 returned the same row")
		}
		if got, want := stage4BInt(t, pageOne, "total"), stage4BInt(t, pageTwo, "total"); got != want {
			t.Fatalf("valuation paging totals = %d/%d, want equal", got, want)
		}
		if got, want := text(pageOne, "total_value"), text(pageTwo, "total_value"); got != want {
			t.Fatalf("valuation paging total_value = %q/%q, want equal", got, want)
		}

		admin.expectError(http.MethodGet, "/inventory/valuation?warehouse_id=not-a-uuid", nil, http.StatusBadRequest, "BAD_REQUEST")
	})

	// 10. COGS report uses the shipment line cost.
	t.Run("cogs report matches shipment", func(t *testing.T) {
		_, shipmentID, _, _, lineCost := createShippedOrder(
			t, admin, customerID, warehouseID, materialID, vat13ID, "2", "300.00", false,
			stage4BUnique("stage4c-cogs"),
		)
		if lineCost <= 0 {
			t.Fatalf("shipment line cost = %v, want > 0", lineCost)
		}
		data := admin.mustGet(
			"/inventory/cogs?date_from="+today+"&date_to="+today+
				"&warehouse_id="+warehouseID+"&material_id="+materialID+"&page_size=200",
			http.StatusOK,
		)
		items := stage4CItems(t, data, "items")
		var shipmentItem map[string]any
		for _, item := range items {
			if text(item, "shipment_id") == shipmentID {
				shipmentItem = item
				break
			}
		}
		if shipmentItem == nil {
			t.Fatalf("COGS row for shipment %s not found", shipmentID)
		}
		if got := number(t, shipmentItem, "cost_amount"); !nearlyEqual(got, lineCost) {
			t.Fatalf("COGS cost_amount = %v, want %v", got, lineCost)
		}
		if got := number(t, shipmentItem, "quantity"); !nearlyEqual(got, 2) {
			t.Fatalf("COGS quantity = %v, want 2", got)
		}
		if got := number(t, shipmentItem, "unit_cost"); !nearlyEqual(got, lineCost/2) {
			t.Fatalf("COGS unit_cost = %v, want %v", got, lineCost/2)
		}
		if got := text(shipmentItem, "shipment_date"); got != today {
			t.Fatalf("COGS shipment_date = %q, want %q", got, today)
		}
		if text(shipmentItem, "shipment_code") == "" || text(shipmentItem, "material_code") == "" ||
			text(shipmentItem, "warehouse_name") == "" || text(shipmentItem, "order_id") == "" ||
			text(shipmentItem, "order_code") == "" {
			t.Fatalf("COGS row has empty reference fields: %v", shipmentItem)
		}
		stage4CExpectFormat(t, shipmentItem, "quantity", stage4CQuantity6Pattern)
		stage4CExpectFormat(t, shipmentItem, "unit_cost", stage4CQuantity6Pattern)
		stage4CExpectFormat(t, shipmentItem, "cost_amount", stage4CAmount4Pattern)

		totalCost := number(t, data, "total_cost")
		if totalCost <= 0 {
			t.Fatalf("COGS total_cost = %v, want > 0", totalCost)
		}
		if totalCost+0.0001 < lineCost {
			t.Fatalf("COGS total_cost = %v, want >= %v", totalCost, lineCost)
		}
		sumCost := 0.0
		for _, item := range items {
			if got := text(item, "shipment_date"); got != today {
				t.Fatalf("COGS row shipment_date = %q, want %q (filter date_from/date_to)", got, today)
			}
			if got := text(item, "warehouse_id"); got != warehouseID {
				t.Fatalf("COGS row warehouse_id = %q, want %q", got, warehouseID)
			}
			if got := text(item, "material_id"); got != materialID {
				t.Fatalf("COGS row material_id = %q, want %q", got, materialID)
			}
			sumCost += number(t, item, "cost_amount")
		}
		if !nearlyEqual(sumCost, totalCost) {
			t.Fatalf("COGS items cost sum = %v, total_cost = %v, want equal within rounding", sumCost, totalCost)
		}
		if got := stage4BInt(t, data, "total"); got < len(items) {
			t.Fatalf("COGS total = %d, want >= returned items %d", got, len(items))
		}
		stage4CExpectTotalMatchesItems(t, data, items, 200)

		empty := admin.mustGet("/inventory/cogs?date_from=1990-01-01&date_to=1990-01-02&page_size=20", http.StatusOK)
		emptyItems := stage4CItems(t, empty, "items")
		if got := stage4BInt(t, empty, "total"); got != 0 {
			t.Fatalf("empty COGS total = %d, want 0", got)
		}
		if len(emptyItems) != 0 {
			t.Fatalf("empty COGS items = %d, want 0", len(emptyItems))
		}
		if got := number(t, empty, "total_cost"); !nearlyEqual(got, 0) {
			t.Fatalf("empty COGS total_cost = %v, want 0", got)
		}
		stage4CExpectTotalMatchesItems(t, empty, emptyItems, 20)

		keyword := admin.mustGet(
			"/inventory/cogs?date_from="+today+"&date_to="+today+
				"&keyword="+url.QueryEscape(text(shipmentItem, "shipment_code"))+"&page_size=200",
			http.StatusOK,
		)
		keywordItems := stage4CItems(t, keyword, "items")
		if len(keywordItems) == 0 {
			t.Fatalf("COGS keyword %q returned no rows", text(shipmentItem, "shipment_code"))
		}
		keywordSum := 0.0
		for _, item := range keywordItems {
			if got := text(item, "shipment_id"); got != shipmentID {
				t.Fatalf("COGS keyword row shipment_id = %q, want %q", got, shipmentID)
			}
			keywordSum += number(t, item, "cost_amount")
		}
		if !nearlyEqual(keywordSum, number(t, keyword, "total_cost")) {
			t.Fatalf("COGS keyword cost sum = %v, total_cost = %v", keywordSum, number(t, keyword, "total_cost"))
		}
		stage4CExpectTotalMatchesItems(t, keyword, keywordItems, 200)

		pageOne := admin.mustGet("/inventory/cogs?date_from="+today+"&date_to="+today+"&page_size=1&page=1", http.StatusOK)
		pageTwo := admin.mustGet("/inventory/cogs?date_from="+today+"&date_to="+today+"&page_size=1&page=2", http.StatusOK)
		one := stage4CItems(t, pageOne, "items")
		two := stage4CItems(t, pageTwo, "items")
		if len(one) != 1 || len(two) != 1 {
			t.Fatalf("COGS page item counts = %d/%d, want 1/1", len(one), len(two))
		}
		if text(one[0], "shipment_id") == text(two[0], "shipment_id") && text(one[0], "material_id") == text(two[0], "material_id") {
			t.Fatalf("COGS page 1 and page 2 returned the same row")
		}
		if got, want := stage4BInt(t, pageOne, "total"), stage4BInt(t, pageTwo, "total"); got != want || got < 2 {
			t.Fatalf("COGS paging totals = %d/%d, want equal and >= 2", got, want)
		}
		if got, want := text(pageOne, "total_cost"), text(pageTwo, "total_cost"); got != want {
			t.Fatalf("COGS paging total_cost = %q/%q, want equal", got, want)
		}
		if got := stage4CAllTransactionTotal(t, admin); got <= 0 {
			t.Fatalf("inventory transaction total = %d, want > 0", got)
		}

		admin.expectError(http.MethodGet, "/inventory/cogs?date_from=not-a-date", nil, http.StatusBadRequest, "BAD_REQUEST")
		admin.expectError(http.MethodGet, "/inventory/cogs?warehouse_id=not-a-uuid", nil, http.StatusBadRequest, "BAD_REQUEST")
	})

	// 11. Overselling a material without stock is rejected without negative
	// balances.
	t.Run("negative stock rejected", func(t *testing.T) {
		if balance := stage3IBalanceMaybe(t, admin, warehouseID, materialEmptyID); balance != nil && number(t, balance, "on_hand") > 0 {
			t.Fatalf("empty material %s unexpectedly has stock: %v", materialEmptyID, balance)
		}
		order := admin.mustPost("/sales/orders", map[string]any{
			"customer_id":  customerID,
			"warehouse_id": warehouseID,
			"order_date":   today,
			"currency":     "CNY",
			"remark":       stage4BUnique("stage4c-oversell"),
			"lines": []map[string]any{
				{"material_id": materialEmptyID, "quantity": "5", "unit_price": "100.00", "tax_rate_id": vat0ID},
			},
		}, http.StatusCreated)
		orderID := text(order, "id")
		admin.mustPost("/sales/orders/"+orderID+"/submit", nil, http.StatusOK)
		admin.mustPost("/sales/orders/"+orderID+"/approve", nil, http.StatusOK)
		detail := admin.mustGet("/sales/orders/"+orderID, http.StatusOK)
		lines := stage4CItems(t, detail, "lines")
		if len(lines) != 1 {
			t.Fatalf("oversell order lines = %d, want 1", len(lines))
		}
		shipBody := map[string]any{
			"shipment_date": today,
			"remark":        "stage4c-oversell-ship",
			"lines": []map[string]any{
				{"order_line_id": text(lines[0], "id"), "quantity": "5"},
			},
		}
		shipmentsBefore := stage4CListTotal(t, admin, "/sales/shipments?page_size=1")
		returnsBefore := stage4CListTotal(t, admin, "/sales/returns?page_size=1")
		transactionsBefore := stage4CAllTransactionTotal(t, admin)
		vouchersBefore := stage4CAllVoucherTotal(t, admin)
		admin.expectError(http.MethodPost, "/sales/orders/"+orderID+"/ship", shipBody, http.StatusConflict, "INSUFFICIENT_STOCK")
		if got := stage4CListTotal(t, admin, "/sales/shipments?page_size=1"); got != shipmentsBefore {
			t.Fatalf("sales shipment count after rejected shipment = %d, want %d", got, shipmentsBefore)
		}
		if got := stage4CListTotal(t, admin, "/sales/returns?page_size=1"); got != returnsBefore {
			t.Fatalf("sales return count after rejected shipment = %d, want %d", got, returnsBefore)
		}
		if got := stage4CAllTransactionTotal(t, admin); got != transactionsBefore {
			t.Fatalf("inventory transaction count after rejected shipment = %d, want %d", got, transactionsBefore)
		}
		if got := stage4CAllVoucherTotal(t, admin); got != vouchersBefore {
			t.Fatalf("GL voucher count after rejected shipment = %d, want %d", got, vouchersBefore)
		}

		if balance := stage3IBalanceMaybe(t, admin, warehouseID, materialEmptyID); balance != nil {
			for _, key := range []string{"on_hand", "reserved", "available"} {
				if got := number(t, balance, key); got < -0.000001 {
					t.Fatalf("balance %s after rejected shipment = %v, want >= 0", key, got)
				}
			}
		}

		_, returnShipmentID, returnShipmentLineID, _, _ := createShippedOrder(
			t, admin, customerID, warehouseID, materialID, vat13ID, "2", "300.00", false,
			stage4BUnique("stage4c-over-return"),
		)
		postReturn(t, admin, returnShipmentID, returnShipmentLineID, "1", today, stage4BUnique("stage4c-over-return-first"))
		overReturnReturnsBefore := stage4CListTotal(t, admin, "/sales/returns?page_size=1")
		overReturnTransactionsBefore := stage4CAllTransactionTotal(t, admin)
		overReturnVouchersBefore := stage4CAllVoucherTotal(t, admin)
		overReturnBody := map[string]any{
			"return_date": today,
			"reason":      "stage4c over return",
			"remark":      stage4BUnique("stage4c-over-return-second"),
			"lines": []map[string]any{
				{"shipment_line_id": returnShipmentLineID, "quantity": "2"},
			},
		}
		admin.expectError(http.MethodPost, "/sales/shipments/"+returnShipmentID+"/returns",
			overReturnBody, http.StatusConflict, "OVER_RETURN")
		if got := stage4CListTotal(t, admin, "/sales/returns?page_size=1"); got != overReturnReturnsBefore {
			t.Fatalf("sales return count after rejected over-return = %d, want %d", got, overReturnReturnsBefore)
		}
		if got := stage4CAllTransactionTotal(t, admin); got != overReturnTransactionsBefore {
			t.Fatalf("inventory transaction count after rejected over-return = %d, want %d", got, overReturnTransactionsBefore)
		}
		if got := stage4CAllVoucherTotal(t, admin); got != overReturnVouchersBefore {
			t.Fatalf("GL voucher count after rejected over-return = %d, want %d", got, overReturnVouchersBefore)
		}
		balanceAfterOverReturn := stage4CBalance(t, admin, warehouseID, materialID)
		for _, key := range []string{"on_hand", "reserved", "available"} {
			if got := number(t, balanceAfterOverReturn, key); got < -0.000001 {
				t.Fatalf("balance %s after rejected over-return = %v, want >= 0", key, got)
			}
		}
	})

	// 12. A sales return restores the original shipment cost.
	t.Run("sales return restores original cost", func(t *testing.T) {
		_, shipmentID, shipmentLineID, _, lineCost := createShippedOrder(
			t, admin, customerID, warehouseID, materialID, vat13ID, "2", "300.00", false,
			stage4BUnique("stage4c-return"),
		)
		stage3ICreatePurchaseReceipt(
			t, admin, supplierID, warehouseID, materialID, vat0ID,
			"10", "80.00", false, "CNY", "", today, today, stage4BUnique("stage4c-return-reprice"),
		)
		before := stage4CBalance(t, admin, warehouseID, materialID)
		onHandBefore := number(t, before, "on_hand")
		avgBefore := number(t, before, "avg_cost")
		originalUnitCost := lineCost / 2
		if nearlyEqual(avgBefore, originalUnitCost) {
			t.Fatalf("avg_cost before return = %v, want different from original shipment unit cost %v", avgBefore, originalUnitCost)
		}

		returned := postReturn(t, admin, shipmentID, shipmentLineID, "1", today, stage4BUnique("stage4c-return-doc"))
		returnID := text(returned, "id")
		if returnID == "" {
			t.Fatal("sales return id is empty")
		}
		returnCost := number(t, returned, "cost_amount")
		if !nearlyEqual(returnCost, originalUnitCost) {
			t.Fatalf("sales return cost_amount = %v, want original shipment unit cost %v (not current avg %v)", returnCost, originalUnitCost, avgBefore)
		}

		after := stage4CBalance(t, admin, warehouseID, materialID)
		onHandAfter := number(t, after, "on_hand")
		if !nearlyEqual(onHandAfter, onHandBefore+1) {
			t.Fatalf("on_hand after sales return = %v, want %v", onHandAfter, onHandBefore+1)
		}
		expectedAvg := (onHandBefore*avgBefore + returnCost) / (onHandBefore + 1)
		avgAfter := number(t, after, "avg_cost")
		if !nearlyEqual(avgAfter, expectedAvg) {
			t.Fatalf("avg_cost after sales return = %v, want %v", avgAfter, expectedAvg)
		}
		valuation := stage4CValuation(t, admin, "warehouse_id="+warehouseID+"&material_id="+materialID+"&page_size=20")
		valuationItems := stage4CItems(t, valuation, "items")
		if len(valuationItems) != 1 {
			t.Fatalf("valuation items after sales return = %d, want 1", len(valuationItems))
		}
		if got := number(t, valuationItems[0], "value"); !nearlyEqual(got, onHandAfter*avgAfter) {
			t.Fatalf("valuation value after sales return = %v, want %v", got, onHandAfter*avgAfter)
		}
		if got := number(t, valuationItems[0], "avg_cost"); !nearlyEqual(got, avgAfter) {
			t.Fatalf("valuation avg_cost after sales return = %v, want %v", got, avgAfter)
		}
		voucherLines := returnVoucherLines(t, admin, returnID, text(returned, "code"))
		assertVoucherBalanced(t, voucherLines)
		if got := number(t, findLineByAccount(t, voucherLines, "1405"), "debit"); !nearlyEqual(got, returnCost) {
			t.Fatalf("sales return inventory debit = %v, want %v", got, returnCost)
		}
		if got := number(t, findLineByAccount(t, voucherLines, "6401"), "credit"); !nearlyEqual(got, returnCost) {
			t.Fatalf("sales return COGS credit = %v, want %v", got, returnCost)
		}
		stage4CExpectBalanced(t, admin)
	})

	// 13. Purchase returns: a normal return keeps the ledger balanced; a
	// return that would drive inventory value negative is rejected.
	t.Run("purchase return cost guard", func(t *testing.T) {
		receiptID, receiptLineID, _, _, receiptUnitCost := stage3ICreatePurchaseReceipt(
			t, admin, supplierID, warehouseID, materialID, vat0ID,
			"5", "10.00", false, "CNY", "", today, today, stage4BUnique("stage4c-purchase-normal"),
		)
		valuationBefore := stage4CValuation(t, admin, "warehouse_id="+warehouseID+"&material_id="+materialID+"&page_size=20")
		normalReturn := stage3IPostPurchaseReturn(
			t, admin, receiptID, receiptLineID, "1", today, "stage4c normal return", stage4BUnique("stage4c-purchase-normal-return"),
		)
		normalReturnID := text(normalReturn, "id")
		if normalReturnID == "" {
			t.Fatal("normal purchase return id is empty")
		}
		normalReturnCost := number(t, normalReturn, "cost_amount")
		if !nearlyEqual(normalReturnCost, receiptUnitCost) {
			t.Fatalf("normal purchase return cost_amount = %v, want original receipt unit cost %v", normalReturnCost, receiptUnitCost)
		}
		valuationAfter := stage4CValuation(t, admin, "warehouse_id="+warehouseID+"&material_id="+materialID+"&page_size=20")
		if got := number(t, valuationBefore, "total_value") - number(t, valuationAfter, "total_value"); !nearlyEqual(got, normalReturnCost) {
			t.Fatalf("inventory value decrease after normal purchase return = %v, want %v", got, normalReturnCost)
		}
		normalReturnVoucherLines := stage3IPurchaseReturnVoucherLines(t, admin, normalReturnID, text(normalReturn, "code"))
		assertVoucherBalanced(t, normalReturnVoucherLines)
		if got := number(t, findLineByAccount(t, normalReturnVoucherLines, "1405"), "credit"); !nearlyEqual(got, normalReturnCost) {
			t.Fatalf("normal purchase return inventory credit = %v, want %v", got, normalReturnCost)
		}
		stage4CExpectBalanced(t, admin)

		negativeMaterial := stage4CCreateMaterial(t, admin, unitID, vat0ID, "stage4c-neg")
		negativeMaterialID := text(negativeMaterial, "id")
		if negativeMaterialID == "" {
			t.Fatal("negative valuation material id is empty")
		}
		negativeReceiptID, negativeLineID, _, _, unitCost := stage3ICreatePurchaseReceipt(
			t, admin, supplierID, warehouseID, negativeMaterialID, vat0ID,
			"2", "100.00", false, "CNY", "", today, today, stage4BUnique("stage4c-purchase-negative"),
		)
		if !nearlyEqual(unitCost, 100) {
			t.Fatalf("negative scenario receipt unit cost = %v, want 100", unitCost)
		}

		adjustment := stage4CPostAdjustment(t, admin,
			stage4CAdjustmentBody(warehouseID, negativeMaterialID, today,
				stage4BUnique("stage4c-negative-adjust"), "1.000000"), "")
		if got := number(t, adjustment, "total_amount"); !nearlyEqual(got, -198) {
			t.Fatalf("negative scenario adjustment total = %v, want -198", got)
		}
		voucherLines := stage4CVoucherLines(t, admin, adjustment)
		if got := number(t, stage4CFindLine(t, voucherLines, "1405"), "credit"); !nearlyEqual(got, 198) {
			t.Fatalf("negative scenario inventory credit = %v, want 198", got)
		}
		if got := number(t, stage4CFindLine(t, voucherLines, "6402"), "debit"); !nearlyEqual(got, 198) {
			t.Fatalf("negative scenario cost adjustment debit = %v, want 198", got)
		}

		balanceBefore := stage4CBalance(t, admin, warehouseID, negativeMaterialID)
		if got := number(t, balanceBefore, "on_hand"); !nearlyEqual(got, 2) {
			t.Fatalf("negative scenario on_hand = %v, want 2", got)
		}
		if got := number(t, balanceBefore, "avg_cost"); !nearlyEqual(got, 1) {
			t.Fatalf("negative scenario avg_cost = %v, want 1", got)
		}
		countBefore := stage4BInt(t, admin.mustGet("/inventory/cost-adjustments?page_size=1", http.StatusOK), "total")
		purchaseReturnsBefore := stage4CListTotal(t, admin, "/purchase/returns?page_size=1")
		transactionTotalBefore := stage4CAllTransactionTotal(t, admin)
		voucherTotalBefore := stage4CAllVoucherTotal(t, admin)
		reconciliationBefore := stage4CReconciliation(t, admin)

		returnBody := map[string]any{
			"return_date": today,
			"reason":      "stage4c negative valuation",
			"remark":      stage4BUnique("stage4c-purchase-negative-return"),
			"lines": []map[string]any{
				{"receipt_line_id": negativeLineID, "quantity": "1"},
			},
		}
		admin.expectError(http.MethodPost, "/purchase/receipts/"+negativeReceiptID+"/returns",
			returnBody, http.StatusConflict, "COST_VALUATION_NEGATIVE")

		balanceAfter := stage4CBalance(t, admin, warehouseID, negativeMaterialID)
		if got := text(balanceAfter, "on_hand"); got != text(balanceBefore, "on_hand") {
			t.Fatalf("on_hand after rejected purchase return = %s, want %s", got, text(balanceBefore, "on_hand"))
		}
		if got := text(balanceAfter, "avg_cost"); got != text(balanceBefore, "avg_cost") {
			t.Fatalf("avg_cost after rejected purchase return = %s, want %s", got, text(balanceBefore, "avg_cost"))
		}
		countAfter := stage4BInt(t, admin.mustGet("/inventory/cost-adjustments?page_size=1", http.StatusOK), "total")
		if countAfter != countBefore {
			t.Fatalf("adjustment count after rejected purchase return = %d, want %d", countAfter, countBefore)
		}
		if got := stage4CListTotal(t, admin, "/purchase/returns?page_size=1"); got != purchaseReturnsBefore {
			t.Fatalf("purchase return count after rejected purchase return = %d, want %d", got, purchaseReturnsBefore)
		}
		if got := stage4CAllTransactionTotal(t, admin); got != transactionTotalBefore {
			t.Fatalf("inventory transaction count after rejected purchase return = %d, want %d", got, transactionTotalBefore)
		}
		if got := stage4CAllVoucherTotal(t, admin); got != voucherTotalBefore {
			t.Fatalf("GL voucher count after rejected purchase return = %d, want %d", got, voucherTotalBefore)
		}
		reconciliationAfter := stage4CReconciliation(t, admin)
		for _, key := range []string{"inventory_value", "gl_balance", "difference"} {
			if got, want := text(reconciliationAfter, key), text(reconciliationBefore, key); got != want {
				t.Fatalf("reconciliation %s after rejected purchase return = %q, want %q", key, got, want)
			}
		}
		if !stage4BBool(t, reconciliationAfter, "balanced") {
			t.Fatalf("reconciliation after rejected purchase return is not balanced: %v", reconciliationAfter)
		}
		stage4CExpectReconciliationItems(t, reconciliationAfter)

		// A full return that would leave a positive cost residual is rejected
		// because no inventory quantity would remain to carry the value.
		residualMaterial := stage4CCreateMaterial(t, admin, unitID, vat0ID, "stage4c-full-residual")
		residualMaterialID := text(residualMaterial, "id")
		if residualMaterialID == "" {
			t.Fatal("full residual material id is empty")
		}
		residualReceiptID, residualLineID, _, _, residualUnitCost := stage3ICreatePurchaseReceipt(
			t, admin, supplierID, warehouseID, residualMaterialID, vat0ID,
			"1", "50.00", false, "CNY", "", today, today, stage4BUnique("stage4c-full-residual-low"),
		)
		if !nearlyEqual(residualUnitCost, 50) {
			t.Fatalf("full residual low receipt unit cost = %v, want 50", residualUnitCost)
		}
		stage3ICreatePurchaseReceipt(
			t, admin, supplierID, warehouseID, residualMaterialID, vat0ID,
			"1", "150.00", false, "CNY", "", today, today, stage4BUnique("stage4c-full-residual-high"),
		)
		residualBalanceBeforeSale := stage4CBalance(t, admin, warehouseID, residualMaterialID)
		if got := number(t, residualBalanceBeforeSale, "on_hand"); !nearlyEqual(got, 2) {
			t.Fatalf("full residual on_hand before sale = %v, want 2", got)
		}
		if got := number(t, residualBalanceBeforeSale, "avg_cost"); !nearlyEqual(got, 100) {
			t.Fatalf("full residual avg_cost before sale = %v, want 100", got)
		}
		createShippedOrder(
			t, admin, customerID, warehouseID, residualMaterialID, vat13ID,
			"1", "300.00", false, stage4BUnique("stage4c-full-residual-sale"),
		)
		residualBalanceBeforeReturn := stage4CBalance(t, admin, warehouseID, residualMaterialID)
		if got := number(t, residualBalanceBeforeReturn, "on_hand"); !nearlyEqual(got, 1) {
			t.Fatalf("full residual on_hand before return = %v, want 1", got)
		}
		if got := number(t, residualBalanceBeforeReturn, "avg_cost"); !nearlyEqual(got, 100) {
			t.Fatalf("full residual avg_cost before return = %v, want 100", got)
		}

		residualReturnsBefore := stage4CListTotal(t, admin, "/purchase/returns?receipt_id="+residualReceiptID+"&page_size=1")
		residualTransactionsBefore := stage4CTransactionTotal(t, admin, warehouseID, residualMaterialID)
		residualVouchersBefore := stage4CAllVoucherTotal(t, admin)
		residualReconciliationBefore := stage4CReconciliation(t, admin)

		fullReturnBody := map[string]any{
			"return_date": today,
			"reason":      "stage4c full return residual",
			"remark":      stage4BUnique("stage4c-full-residual-return"),
			"lines": []map[string]any{
				{"receipt_line_id": residualLineID, "quantity": "1"},
			},
		}
		admin.expectError(http.MethodPost, "/purchase/receipts/"+residualReceiptID+"/returns",
			fullReturnBody, http.StatusConflict, "COST_VARIANCE_RESIDUAL")

		residualBalanceAfterReject := stage4CBalance(t, admin, warehouseID, residualMaterialID)
		for _, key := range []string{"on_hand", "avg_cost", "available"} {
			if got, want := text(residualBalanceAfterReject, key), text(residualBalanceBeforeReturn, key); got != want {
				t.Fatalf("full residual balance %s after rejected return = %s, want %s", key, got, want)
			}
		}
		if got := stage4CListTotal(t, admin, "/purchase/returns?receipt_id="+residualReceiptID+"&page_size=1"); got != residualReturnsBefore {
			t.Fatalf("purchase return count after rejected full return = %d, want %d", got, residualReturnsBefore)
		}
		if got := stage4CTransactionTotal(t, admin, warehouseID, residualMaterialID); got != residualTransactionsBefore {
			t.Fatalf("inventory transaction count after rejected full return = %d, want %d", got, residualTransactionsBefore)
		}
		if got := stage4CAllVoucherTotal(t, admin); got != residualVouchersBefore {
			t.Fatalf("GL voucher count after rejected full return = %d, want %d", got, residualVouchersBefore)
		}
		residualReconciliationAfterReject := stage4CReconciliation(t, admin)
		for _, key := range []string{"inventory_value", "gl_balance", "difference"} {
			if got, want := text(residualReconciliationAfterReject, key), text(residualReconciliationBefore, key); got != want {
				t.Fatalf("reconciliation %s after rejected full return = %q, want %q", key, got, want)
			}
		}
		if !stage4BBool(t, residualReconciliationAfterReject, "balanced") {
			t.Fatalf("reconciliation after rejected full return is not balanced: %v", residualReconciliationAfterReject)
		}

		// Adjusting the remaining unit to the original receipt cost lets the
		// full return proceed and leaves inventory and GL both at zero.
		stage4CPostAdjustment(t, admin,
			stage4CAdjustmentBody(warehouseID, residualMaterialID, today,
				stage4BUnique("stage4c-full-residual-adjust"), "50.000000"), "")
		residualReturn := stage3IPostPurchaseReturn(
			t, admin, residualReceiptID, residualLineID, "1", today,
			"stage4c full return residual", stage4BUnique("stage4c-full-residual-return-ok"),
		)
		if got := number(t, residualReturn, "cost_amount"); !nearlyEqual(got, 50) {
			t.Fatalf("full residual return cost_amount = %v, want original receipt unit cost 50", got)
		}
		residualBalanceAfterReturn := stage4CBalance(t, admin, warehouseID, residualMaterialID)
		if got := number(t, residualBalanceAfterReturn, "on_hand"); !nearlyEqual(got, 0) {
			t.Fatalf("full residual on_hand after adjusted return = %v, want 0", got)
		}
		if got := number(t, residualBalanceAfterReturn, "avg_cost"); !nearlyEqual(got, 0) {
			t.Fatalf("full residual avg_cost after adjusted return = %v, want 0", got)
		}
		stage4CExpectBalanced(t, admin)
	})

	// 14. Tenant and data scope isolation on cost reads.
	t.Run("tenant and scope isolation", func(t *testing.T) {
		listing := admin.mustGet("/inventory/cost-adjustments?page_size=200", http.StatusOK)
		items := stage4CItems(t, listing, "items")
		if len(items) == 0 {
			t.Fatal("adjustment list is empty")
		}
		if got := stage4BInt(t, listing, "total"); got < 5 {
			t.Fatalf("adjustment list total = %d, want >= 5", got)
		}
		for _, item := range items {
			if got := text(item, "tenant_id"); got != tenantID {
				t.Fatalf("adjustment list tenant_id = %q, want %q", got, tenantID)
			}
			if got := text(item, "org_id"); got == "" {
				t.Fatalf("adjustment list org_id is empty: %v", item)
			}
		}

		detailID := text(items[0], "id")
		if detailID == "" {
			t.Fatalf("adjustment list first item has empty id: %v", items[0])
		}
		detail := admin.mustGet("/inventory/cost-adjustments/"+detailID, http.StatusOK)
		if got := text(detail, "tenant_id"); got != tenantID {
			t.Fatalf("adjustment detail tenant_id = %q, want %q", got, tenantID)
		}
		if got := len(stage4CItems(t, detail, "lines")); got == 0 {
			t.Fatal("adjustment detail lines are empty")
		}

		reconciliation := stage4CReconciliation(t, admin)
		if got := text(reconciliation, "scope"); got != "all" {
			t.Fatalf("admin reconciliation scope = %q, want all", got)
		}
		if got := len(stage4CItems(t, reconciliation, "items")); got == 0 {
			t.Fatal("reconciliation organization items are empty")
		}
		stage4CExpectReconciliationItems(t, reconciliation)
		if !stage4BBool(t, reconciliation, "balanced") {
			t.Fatalf("reconciliation is not balanced: %v", reconciliation)
		}

		valuation := stage4CValuation(t, admin, "page_size=200")
		if got := len(stage4CItems(t, valuation, "items")); got == 0 {
			t.Fatal("valuation items are empty")
		}

		demoDept.expectError(http.MethodGet, "/inventory/cost-adjustments", nil, http.StatusForbidden, "FORBIDDEN")
		demoDept.expectError(http.MethodGet, "/inventory/valuation", nil, http.StatusForbidden, "FORBIDDEN")
		demoDept.expectError(http.MethodGet, "/inventory/reconciliation", nil, http.StatusForbidden, "FORBIDDEN")

		roles := getArray(admin, "/system/roles", http.StatusOK)
		viewerRole := findItem(roles, "code", "demo_viewer")
		if viewerRole == nil {
			t.Fatal("demo_viewer role not found")
		}
		roleID := text(viewerRole, "id")
		originalPermissions := stage4CStringArray(t, viewerRole, "permissions")
		updatedPermissions := append([]string{}, originalPermissions...)
		hasCostRead := false
		for _, code := range updatedPermissions {
			if code == "inventory.cost.read" {
				hasCostRead = true
				break
			}
		}
		if !hasCostRead {
			updatedPermissions = append(updatedPermissions, "inventory.cost.read")
		}
		status, payload := admin.put("/system/roles/"+roleID+"/permissions", map[string]any{
			"permission_codes": updatedPermissions,
		})
		if status != http.StatusOK {
			t.Fatalf("grant inventory.cost.read to demo_viewer status = %d, payload = %v", status, payload)
		}
		defer func() {
			status, payload := admin.put("/system/roles/"+roleID+"/permissions", map[string]any{
				"permission_codes": originalPermissions,
			})
			if status != http.StatusOK {
				t.Errorf("restore demo_viewer permissions status = %d, payload = %v", status, payload)
			}
		}()

		company := newClient(t).login("demo_company", env("TEST_DEMO_PASSWORD", "Demo@123456"))
		eastBalance := stage4CBalance(t, admin, eastWarehouseID, materialEastID)
		westBalance := stage4CBalance(t, admin, warehouseID, materialID)
		eastReason := stage4BUnique("stage4c-scope-east")
		westReason := stage4BUnique("stage4c-scope-west")
		eastAdjustment := stage4CPostAdjustment(t, admin,
			stage4CAdjustmentBody(eastWarehouseID, materialEastID, today, eastReason, stage4COffset(t, text(eastBalance, "avg_cost"), 5)), "")
		westAdjustment := stage4CPostAdjustment(t, admin,
			stage4CAdjustmentBody(warehouseID, materialID, today, westReason, stage4COffset(t, text(westBalance, "avg_cost"), 1)), "")

		companyListing := company.mustGet("/inventory/cost-adjustments?page_size=200", http.StatusOK)
		companyItems := stage4CItems(t, companyListing, "items")
		if findItem(companyItems, "id", text(eastAdjustment, "id")) == nil {
			t.Fatalf("demo_company cannot see WH-EAST adjustment %s: %v", text(eastAdjustment, "id"), companyItems)
		}
		if got := company.mustGet("/inventory/cost-adjustments/"+text(eastAdjustment, "id"), http.StatusOK); text(got, "id") != text(eastAdjustment, "id") {
			t.Fatalf("demo_company WH-EAST detail id = %q, want %q", text(got, "id"), text(eastAdjustment, "id"))
		}

		// demo_company's data_scope=company resolves to the HQ company root,
		// which contains both WH-SH (HQ) and WH-EAST (DEPT-EAST). The demo_dept
		// user has data_scope=dept rooted at DEPT-EAST, so it exercises the
		// organization boundary that the company scope intentionally spans.
		deptListing := demoDept.mustGet("/inventory/cost-adjustments?page_size=200", http.StatusOK)
		deptItems := stage4CItems(t, deptListing, "items")
		if got := stage4BInt(t, deptListing, "total"); got != 1 {
			t.Fatalf("demo_dept adjustment list total = %d, want 1, items = %v", got, deptItems)
		}
		if got := text(deptItems[0], "id"); got != text(eastAdjustment, "id") {
			t.Fatalf("demo_dept adjustment id = %q, want WH-EAST adjustment %q", got, text(eastAdjustment, "id"))
		}
		if findItem(deptItems, "id", text(westAdjustment, "id")) != nil {
			t.Fatalf("demo_dept can see WH-SH adjustment %s", text(westAdjustment, "id"))
		}
		demoDept.expectError(http.MethodGet, "/inventory/cost-adjustments/"+text(westAdjustment, "id"), nil, http.StatusNotFound, "NOT_FOUND")
	})

	// 15. Adjustment list/detail contract, amount precision, empty arrays and
	// pagination.
	t.Run("adjustment list and detail contract", func(t *testing.T) {
		balance := stage4CBalance(t, admin, warehouseID, materialID)
		reason := stage4BUnique("stage4c-contract")
		date := today
		newAvgCost := stage4COffset(t, text(balance, "avg_cost"), 1)
		adjustment := stage4CPostAdjustment(t, admin,
			stage4CAdjustmentBody(warehouseID, materialID, date, reason, newAvgCost), "")
		adjustmentID := text(adjustment, "id")
		code := text(adjustment, "code")
		if adjustmentID == "" || code == "" {
			t.Fatalf("contract adjustment id/code = %q/%q", adjustmentID, code)
		}
		if got := text(adjustment, "adjustment_date"); got != date {
			t.Fatalf("contract adjustment_date = %q, want %q", got, date)
		}
		if got := text(adjustment, "reason"); got != reason {
			t.Fatalf("contract reason = %q, want %q", got, reason)
		}
		if got := stage4BInt(t, adjustment, "line_count"); got != 1 {
			t.Fatalf("contract line_count = %d, want 1", got)
		}
		stage4CExpectFormat(t, adjustment, "total_amount", stage4CAmount4Pattern)
		if text(adjustment, "voucher_code") == "" {
			t.Fatal("contract voucher_code is empty")
		}
		if text(adjustment, "created_by") == "" {
			t.Fatal("contract created_by is empty")
		}
		if _, err := time.Parse(time.RFC3339, text(adjustment, "created_at")); err != nil {
			t.Fatalf("contract created_at = %q is not RFC3339: %v", text(adjustment, "created_at"), err)
		}

		listing := admin.mustGet("/inventory/cost-adjustments?keyword="+url.QueryEscape(code)+"&page_size=20", http.StatusOK)
		items := stage4CItems(t, listing, "items")
		if got := stage4BInt(t, listing, "total"); got != 1 {
			t.Fatalf("keyword list total = %d, want 1", got)
		}
		if len(items) != 1 {
			t.Fatalf("keyword list items = %d, want 1", len(items))
		}
		if got := text(items[0], "id"); got != adjustmentID {
			t.Fatalf("keyword list id = %q, want %q", got, adjustmentID)
		}
		if got := stage4BInt(t, items[0], "line_count"); got != 1 {
			t.Fatalf("keyword list line_count = %d, want 1", got)
		}
		stage4CExpectFormat(t, items[0], "total_amount", stage4CAmount4Pattern)
		if got := text(items[0], "voucher_code"); got == "" {
			t.Fatal("keyword list voucher_code is empty")
		}

		detail := admin.mustGet("/inventory/cost-adjustments/"+adjustmentID, http.StatusOK)
		if got := text(detail, "id"); got != adjustmentID {
			t.Fatalf("detail id = %q, want %q", got, adjustmentID)
		}
		if got := text(detail, "tenant_id"); got != tenantID {
			t.Fatalf("detail tenant_id = %q, want %q", got, tenantID)
		}
		lines := stage4CItems(t, detail, "lines")
		if len(lines) != 1 {
			t.Fatalf("detail lines = %d, want 1", len(lines))
		}
		line := lines[0]
		if got := stage4BInt(t, line, "line_no"); got != 1 {
			t.Fatalf("detail line_no = %d, want 1", got)
		}
		if got := text(line, "warehouse_id"); got != warehouseID {
			t.Fatalf("detail warehouse_id = %q, want %q", got, warehouseID)
		}
		if got := text(line, "material_id"); got != materialID {
			t.Fatalf("detail material_id = %q, want %q", got, materialID)
		}
		if text(line, "warehouse_name") == "" || text(line, "material_code") == "" || text(line, "material_name") == "" {
			t.Fatalf("detail line has empty joined names: %v", line)
		}
		if got := text(line, "remark"); got != "" {
			t.Fatalf("detail line remark = %q, want empty", got)
		}
		stage4CExpectFormat(t, line, "on_hand", stage4CQuantity6Pattern)
		stage4CExpectFormat(t, line, "old_avg_cost", stage4CQuantity6Pattern)
		stage4CExpectFormat(t, line, "new_avg_cost", stage4CQuantity6Pattern)
		stage4CExpectFormat(t, line, "old_value", stage4CAmount4Pattern)
		stage4CExpectFormat(t, line, "new_value", stage4CAmount4Pattern)
		stage4CExpectFormat(t, line, "amount", stage4CAmount4Pattern)
		if got := number(t, line, "new_value"); !nearlyEqual(got, number(t, line, "old_value")+number(t, line, "amount")) {
			t.Fatalf("detail line new_value = %v, want old_value + amount", got)
		}
		if _, err := time.Parse(time.RFC3339, text(line, "created_at")); err != nil {
			t.Fatalf("detail line created_at = %q is not RFC3339: %v", text(line, "created_at"), err)
		}

		empty := admin.mustGet("/inventory/cost-adjustments?keyword="+url.QueryEscape("stage4c-no-such-adjustment")+"&page_size=20", http.StatusOK)
		if got := stage4BInt(t, empty, "total"); got != 0 {
			t.Fatalf("empty adjustment list total = %d, want 0", got)
		}
		if got := len(stage4BArray(t, empty, "items")); got != 0 {
			t.Fatalf("empty adjustment list items = %d, want 0", got)
		}

		pageOne := admin.mustGet("/inventory/cost-adjustments?page_size=1&page=1", http.StatusOK)
		pageTwo := admin.mustGet("/inventory/cost-adjustments?page_size=1&page=2", http.StatusOK)
		one := stage4CItems(t, pageOne, "items")
		two := stage4CItems(t, pageTwo, "items")
		if len(one) != 1 || len(two) != 1 {
			t.Fatalf("adjustment page item counts = %d/%d, want 1/1", len(one), len(two))
		}
		if text(one[0], "id") == text(two[0], "id") {
			t.Fatalf("adjustment page 1 and page 2 returned the same record")
		}
		if got, want := stage4BInt(t, pageOne, "total"), stage4BInt(t, pageTwo, "total"); got != want || got < 2 {
			t.Fatalf("adjustment paging totals = %d/%d, want equal and >= 2", got, want)
		}

		admin.expectError(http.MethodGet, "/inventory/cost-adjustments/not-a-uuid", nil, http.StatusBadRequest, "BAD_REQUEST")
	})
}

func stage4CAdjustmentBody(warehouseID, materialID, date, reason, newAvgCost string) map[string]any {
	return map[string]any{
		"adjustment_date": date,
		"reason":          reason,
		"lines": []map[string]any{
			{
				"warehouse_id": warehouseID,
				"material_id":  materialID,
				"new_avg_cost": newAvgCost,
				"remark":       "",
			},
		},
	}
}

func stage4CPostAdjustment(t *testing.T, c *client, body map[string]any, key string) map[string]any {
	t.Helper()
	path := "/inventory/cost-adjustments"
	if key == "" {
		return c.mustPost(path, body, http.StatusCreated)
	}
	status, payload := c.postWithHeaders(path, body, map[string]string{"Idempotency-Key": key})
	if status != http.StatusCreated {
		t.Fatalf("POST %s with Idempotency-Key status = %d, want %d, payload = %v", path, status, http.StatusCreated, payload)
	}
	return payload.Data
}

func stage4CPostAdjustmentRaw(t *testing.T, c *client, body map[string]any, key string) (int, apiPayload, http.Header) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal cost adjustment: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, c.baseURL+apiPrefix+"/inventory/cost-adjustments", bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("build cost adjustment request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.token)
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("POST cost adjustment: %v", err)
	}
	defer resp.Body.Close()
	payloadRaw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read cost adjustment response: %v", err)
	}
	var payload apiPayload
	if len(payloadRaw) > 0 {
		if err := json.Unmarshal(payloadRaw, &payload); err != nil {
			t.Fatalf("decode cost adjustment response: %v, body = %s", err, string(payloadRaw))
		}
	}
	return resp.StatusCode, payload, resp.Header.Clone()
}

func stage4CReconciliation(t *testing.T, c *client) map[string]any {
	t.Helper()
	return c.mustGet("/inventory/reconciliation", http.StatusOK)
}

func stage4CValuation(t *testing.T, c *client, query string) map[string]any {
	t.Helper()
	path := "/inventory/valuation"
	if query != "" {
		path += "?" + query
	}
	return c.mustGet(path, http.StatusOK)
}

func stage4CBalance(t *testing.T, c *client, warehouseID, materialID string) map[string]any {
	t.Helper()
	return inventoryBalance(t, c, warehouseID, materialID)
}

func stage4CVoucherLines(t *testing.T, c *client, adjustment map[string]any) []any {
	t.Helper()
	code := text(adjustment, "code")
	if code == "" {
		t.Fatalf("adjustment has no code")
	}
	voucher := findVoucherBySource(c, code)
	if voucher == nil {
		t.Fatalf("cost adjustment voucher for %s not found", code)
	}
	if got := text(voucher, "source_id"); got != text(adjustment, "id") {
		t.Fatalf("cost adjustment voucher source_id = %q, want %q", got, text(adjustment, "id"))
	}
	if got := text(voucher, "source_code"); got != code {
		t.Fatalf("cost adjustment voucher source_code = %q, want %q", got, code)
	}
	if got := text(voucher, "voucher_type"); got != "cost_adjustment" {
		t.Fatalf("cost adjustment voucher type = %q, want cost_adjustment", got)
	}
	if want := text(adjustment, "voucher_code"); want == "" {
		t.Fatalf("adjustment %s has no voucher_code", code)
	} else if got := text(voucher, "code"); got != want {
		t.Fatalf("cost adjustment voucher code = %q, want %q", got, want)
	}
	detail := c.mustGet("/finance/vouchers/"+text(voucher, "id"), http.StatusOK)
	lines, ok := detail["lines"].([]any)
	if !ok {
		t.Fatalf("cost adjustment voucher lines = %v, want array", detail["lines"])
	}
	return lines
}

func stage4CFindLine(t *testing.T, lines []any, accountCode string) map[string]any {
	t.Helper()
	return findLineByAccount(t, lines, accountCode)
}

func stage4CItems(t *testing.T, m map[string]any, key string) []map[string]any {
	t.Helper()
	raw := stage4BArray(t, m, key)
	items := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		object, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("field %s item = %v, want object", key, item)
		}
		items = append(items, object)
	}
	return items
}

func stage4CExpectTotalMatchesItems(t *testing.T, m map[string]any, items []map[string]any, pageSize int) {
	t.Helper()
	total := stage4BInt(t, m, "total")
	if total <= pageSize && total != len(items) {
		t.Fatalf("total = %d, want len(items) = %d when total <= page_size %d", total, len(items), pageSize)
	}
}

func stage4CExpectReconciliationItems(t *testing.T, reconciliation map[string]any) {
	t.Helper()
	items := stage4CItems(t, reconciliation, "items")
	tolerance := number(t, reconciliation, "tolerance")
	totalInventory := 0.0
	totalGL := 0.0
	allBalanced := true
	for _, item := range items {
		inventoryValue := number(t, item, "inventory_value")
		glBalance := number(t, item, "gl_balance")
		difference := number(t, item, "difference")
		if !nearlyEqual(difference, inventoryValue-glBalance) {
			t.Fatalf("org %s difference = %v, want inventory_value - gl_balance = %v", text(item, "org_id"), difference, inventoryValue-glBalance)
		}
		wantBalanced := math.Abs(difference) <= tolerance+0.0001
		if got := stage4BBool(t, item, "balanced"); got != wantBalanced {
			t.Fatalf("org %s balanced = %t, want %t (difference %v, tolerance %v)", text(item, "org_id"), got, wantBalanced, difference, tolerance)
		}
		if !wantBalanced {
			allBalanced = false
		}
		totalInventory += inventoryValue
		totalGL += glBalance
	}
	if got := number(t, reconciliation, "inventory_value"); !nearlyEqual(got, totalInventory) {
		t.Fatalf("reconciliation inventory_value = %v, want items sum = %v", got, totalInventory)
	}
	if got := number(t, reconciliation, "gl_balance"); !nearlyEqual(got, totalGL) {
		t.Fatalf("reconciliation gl_balance = %v, want items sum = %v", got, totalGL)
	}
	totalDifference := number(t, reconciliation, "difference")
	if !nearlyEqual(totalDifference, totalInventory-totalGL) {
		t.Fatalf("reconciliation difference = %v, want inventory_value - gl_balance = %v", totalDifference, totalInventory-totalGL)
	}
	negative := stage4BInt(t, reconciliation, "negative_balances")
	wantBalanced := allBalanced && math.Abs(totalDifference) <= tolerance+0.0001 && negative == 0
	if got := stage4BBool(t, reconciliation, "balanced"); got != wantBalanced {
		t.Fatalf("reconciliation balanced = %t, want %t (all orgs balanced %t, difference %v, negative_balances %d)", got, wantBalanced, allBalanced, totalDifference, negative)
	}
	if negative > 0 && stage4BBool(t, reconciliation, "balanced") {
		t.Fatal("reconciliation balanced = true with negative balances")
	}
}

func stage4CExpectFormat(t *testing.T, m map[string]any, key, pattern string) {
	t.Helper()
	value := text(m, key)
	if !regexp.MustCompile(pattern).MatchString(value) {
		t.Fatalf("field %s = %q, want format %s", key, value, pattern)
	}
}

func stage4COffset(t *testing.T, value string, delta float64) string {
	t.Helper()
	base := numberFromText(t, value)
	return strconv.FormatFloat(base+delta, 'f', 6, 64)
}

func stage4CTransactionTotal(t *testing.T, c *client, warehouseID, materialID string) int {
	t.Helper()
	data := c.mustGet(
		"/inventory/transactions?warehouse_id="+warehouseID+"&material_id="+materialID+"&page_size=1",
		http.StatusOK,
	)
	return stage4BInt(t, data, "total")
}

func stage4CAllTransactionTotal(t *testing.T, c *client) int {
	t.Helper()
	data := c.mustGet("/inventory/transactions?page_size=1", http.StatusOK)
	return stage4BInt(t, data, "total")
}

func stage4CListTotal(t *testing.T, c *client, path string) int {
	t.Helper()
	data := c.mustGet(path, http.StatusOK)
	return stage4BInt(t, data, "total")
}

func stage4CAllVoucherTotal(t *testing.T, c *client) int {
	t.Helper()
	data := c.mustGet("/finance/vouchers?page_size=1", http.StatusOK)
	return stage4BInt(t, data, "total")
}

func stage4CCostAdjustmentVoucherTotal(t *testing.T, c *client) int {
	t.Helper()
	data := c.mustGet("/finance/vouchers?voucher_type=cost_adjustment&page_size=1", http.StatusOK)
	return stage4BInt(t, data, "total")
}

func stage4CStringArray(t *testing.T, m map[string]any, key string) []string {
	t.Helper()
	raw := stage4BArray(t, m, key)
	values := make([]string, 0, len(raw))
	for _, item := range raw {
		value, ok := item.(string)
		if !ok {
			t.Fatalf("field %s item = %v, want string", key, item)
		}
		values = append(values, value)
	}
	return values
}

func numberFromText(t *testing.T, value string) float64 {
	t.Helper()
	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil {
		t.Fatalf("value %q is not numeric: %v", value, err)
	}
	return parsed
}

func stage4CExpectBalanced(t *testing.T, c *client) {
	t.Helper()
	reconciliation := stage4CReconciliation(t, c)
	stage4CExpectReconciliationItems(t, reconciliation)
	if !stage4BBool(t, reconciliation, "balanced") {
		t.Fatalf("reconciliation is not balanced: %v", reconciliation)
	}
	if got := number(t, reconciliation, "difference"); math.Abs(got) > 0.01 {
		t.Fatalf("reconciliation difference = %v, want <= 0.01", got)
	}
	inventoryValue := number(t, reconciliation, "inventory_value")
	glBalance := number(t, reconciliation, "gl_balance")
	if math.Abs(inventoryValue-glBalance) > 0.01 {
		t.Fatalf("reconciliation inventory_value = %v, gl_balance = %v", inventoryValue, glBalance)
	}
}

func stage4CDeactivateApprovalFlows(t *testing.T, c *client) {
	t.Helper()
	flows := listItems(c, "/system/approval-flows?active=true", http.StatusOK)
	for _, flow := range flows {
		id := text(flow, "id")
		if id == "" {
			t.Fatalf("active approval flow has empty id: %v", flow)
		}
		updated := c.mustPost("/system/approval-flows/"+id+"/active", map[string]any{"active": false}, http.StatusOK)
		if active, ok := updated["active"].(bool); ok && active {
			t.Fatalf("approval flow %s is still active after deactivation", id)
		}
	}
}

func stage4CCreateMaterial(t *testing.T, c *client, unitID, taxRateID, prefix string) map[string]any {
	t.Helper()
	code := stage4BUnique(prefix)
	return c.mustPost("/masterdata/materials", map[string]any{
		"code":        code,
		"name":        "Stage 4C " + code,
		"spec":        "stage4c",
		"category":    "raw",
		"unit_id":     unitID,
		"tax_rate_id": taxRateID,
	}, http.StatusCreated)
}
