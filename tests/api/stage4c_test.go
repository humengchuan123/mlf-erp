//go:build integration

package api_test

import (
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

func TestStage4C(t *testing.T) {
	admin := newClient(t).login(
		env("TEST_ADMIN_USERNAME", "admin"),
		env("TEST_ADMIN_PASSWORD", "Admin@123456"),
	)
	demoDept := newClient(t).login("demo_dept", env("TEST_DEMO_PASSWORD", "Demo@123456"))

	today := time.Now().Format("2006-01-02")

	customer := findItem(listItems(admin, "/masterdata/partners?keyword=CUS-DEMO-001&page_size=20", http.StatusOK), "code", "CUS-DEMO-001")
	supplier := findItem(listItems(admin, "/masterdata/partners?keyword=SUP-DEMO-001&page_size=20", http.StatusOK), "code", "SUP-DEMO-001")
	warehouse := findItem(listItems(admin, "/masterdata/warehouses?keyword=WH-SH&page_size=20", http.StatusOK), "code", "WH-SH")
	material := findItem(listItems(admin, "/masterdata/materials?keyword=MAT-DEMO-004&page_size=20", http.StatusOK), "code", "MAT-DEMO-004")
	materialAlt := findItem(listItems(admin, "/masterdata/materials?keyword=MAT-DEMO-001&page_size=20", http.StatusOK), "code", "MAT-DEMO-001")
	materialThird := findItem(listItems(admin, "/masterdata/materials?keyword=MAT-DEMO-003&page_size=20", http.StatusOK), "code", "MAT-DEMO-003")
	materialEmpty := findItem(listItems(admin, "/masterdata/materials?keyword=MAT-DEMO-005&page_size=20", http.StatusOK), "code", "MAT-DEMO-005")
	unit := findItem(listItems(admin, "/masterdata/units?keyword=PCS&page_size=20", http.StatusOK), "code", "PCS")
	vat0 := findItem(listItems(admin, "/masterdata/tax-rates?keyword=VAT0&page_size=20", http.StatusOK), "code", "VAT0")
	vat13 := findItem(listItems(admin, "/masterdata/tax-rates?keyword=VAT13&page_size=20", http.StatusOK), "code", "VAT13")
	if customer == nil || supplier == nil || warehouse == nil || material == nil || materialAlt == nil ||
		materialThird == nil || materialEmpty == nil || unit == nil || vat0 == nil || vat13 == nil {
		t.Fatal("demo master data missing")
	}
	customerID := text(customer, "id")
	supplierID := text(supplier, "id")
	warehouseID := text(warehouse, "id")
	materialID := text(material, "id")
	materialAltID := text(materialAlt, "id")
	materialThirdID := text(materialThird, "id")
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

	now := time.Now()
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

	var firstAdjustmentID string

	// 1. Baseline: inventory valuation equals the inventory GL balance.
	t.Run("baseline valuation reconciles to GL", func(t *testing.T) {
		valuation := stage4CValuation(t, admin, "page_size=200")
		reconciliation := stage4CReconciliation(t, admin)

		items := stage4CItems(t, valuation, "items")
		if len(items) == 0 {
			t.Fatal("valuation items are empty")
		}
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
			stage4CAdjustmentBody(warehouseID, materialID, stage4CDate(10), reason, newAvgCost), "")

		firstAdjustmentID = text(adjustment, "id")
		if firstAdjustmentID == "" {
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
		if got := text(adjustment, "adjustment_date"); got != stage4CDate(10) {
			t.Fatalf("adjustment date = %q, want %q", got, stage4CDate(10))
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
			if text(item, "biz_id") == firstAdjustmentID {
				adjustTransaction = item
				break
			}
		}
		if adjustTransaction == nil {
			t.Fatalf("cost adjustment transaction for %s not found", firstAdjustmentID)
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
		oldAvgCost := number(t, before, "avg_cost")
		if oldAvgCost < 5 {
			t.Fatalf("avg_cost = %v, cannot decrease by 5", oldAvgCost)
		}
		newAvgCost := stage4COffset(t, text(before, "avg_cost"), -5)
		reason := stage4BUnique("stage4c-decrease")
		adjustment := stage4CPostAdjustment(t, admin,
			stage4CAdjustmentBody(warehouseID, materialID, stage4CDate(9), reason, newAvgCost), "")

		totalAmount := number(t, adjustment, "total_amount")
		if totalAmount >= 0 {
			t.Fatalf("decrease total_amount = %v, want < 0", totalAmount)
		}
		lines := stage4CItems(t, adjustment, "lines")
		if len(lines) != 1 {
			t.Fatalf("decrease lines = %d, want 1", len(lines))
		}
		if got := number(t, lines[0], "amount"); got >= 0 {
			t.Fatalf("decrease line amount = %v, want < 0", got)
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
		date := stage4CDate(8)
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
		balance := stage4CBalance(t, admin, warehouseID, materialID)
		currentAvg := text(balance, "avg_cost")
		date := stage4CDate(7)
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

		countAfter := stage4BInt(t, admin.mustGet("/inventory/cost-adjustments?page_size=1", http.StatusOK), "total")
		if countAfter != countBefore {
			t.Fatalf("adjustment count after invalid requests = %d, want %d", countAfter, countBefore)
		}
		after := stage4CBalance(t, admin, warehouseID, materialID)
		if got := text(after, "on_hand"); got != text(balance, "on_hand") {
			t.Fatalf("on_hand after invalid requests = %s, want %s", got, text(balance, "on_hand"))
		}
		if got := text(after, "avg_cost"); got != text(balance, "avg_cost") {
			t.Fatalf("avg_cost after invalid requests = %s, want %s", got, text(balance, "avg_cost"))
		}
	})

	// 6. A closed GL period rejects the adjustment and rolls everything back.
	t.Run("closed period rolls back", func(t *testing.T) {
		countBefore := stage4BInt(t, admin.mustGet("/inventory/cost-adjustments?page_size=1", http.StatusOK), "total")
		balanceBefore := stage4CBalance(t, admin, warehouseID, materialID)
		reason := stage4BUnique("stage4c-period-closed")
		body := stage4CAdjustmentBody(warehouseID, materialID, today, reason, stage4COffset(t, text(balanceBefore, "avg_cost"), 3))

		admin.mustPost("/finance/periods/"+text(currentPeriod, "id")+"/close", nil, http.StatusOK)
		reopened := false
		defer func() {
			if !reopened {
				admin.mustPost("/finance/periods/"+text(currentPeriod, "id")+"/reopen", nil, http.StatusOK)
			}
		}()

		admin.expectError(http.MethodPost, "/inventory/cost-adjustments", body, http.StatusConflict, "PERIOD_CLOSED")

		balanceAfter := stage4CBalance(t, admin, warehouseID, materialID)
		if got := text(balanceAfter, "on_hand"); got != text(balanceBefore, "on_hand") {
			t.Fatalf("on_hand after closed-period rejection = %s, want %s", got, text(balanceBefore, "on_hand"))
		}
		if got := text(balanceAfter, "avg_cost"); got != text(balanceBefore, "avg_cost") {
			t.Fatalf("avg_cost after closed-period rejection = %s, want %s", got, text(balanceBefore, "avg_cost"))
		}
		countAfter := stage4BInt(t, admin.mustGet("/inventory/cost-adjustments?page_size=1", http.StatusOK), "total")
		if countAfter != countBefore {
			t.Fatalf("adjustment count after closed-period rejection = %d, want %d", countAfter, countBefore)
		}
		matches := admin.mustGet("/inventory/cost-adjustments?keyword="+url.QueryEscape(reason)+"&page_size=20", http.StatusOK)
		if got := stage4BInt(t, matches, "total"); got != 0 {
			t.Fatalf("closed-period adjustment records = %d, want 0", got)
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
			stage4CAdjustmentBody(warehouseID, materialID, stage4CDate(7), "stage4c denied", stage4COffset(t, text(balance, "avg_cost"), 1)),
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
		date := stage4CDate(7)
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

		replay := stage4CPostAdjustment(t, admin, body, key)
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

		conflictBody := stage4CAdjustmentBody(warehouseID, materialID, date, reason, stage4COffset(t, text(before, "avg_cost"), 3))
		status, payload := admin.request(http.MethodPost, "/inventory/cost-adjustments", conflictBody, admin.token,
			map[string]string{"Idempotency-Key": key})
		if status != http.StatusConflict || payload.Code != "IDEMPOTENCY_CONFLICT" {
			t.Fatalf("same-key different payload status = %d, code = %q, want 409 IDEMPOTENCY_CONFLICT", status, payload.Code)
		}
		countAfterConflict := stage4BInt(t, admin.mustGet("/inventory/cost-adjustments?page_size=1", http.StatusOK), "total")
		if countAfterConflict != countAfterFirst {
			t.Fatalf("adjustment count after conflict = %d, want %d", countAfterConflict, countAfterFirst)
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
		admin.expectError(http.MethodPost, "/sales/orders/"+orderID+"/ship", shipBody, http.StatusConflict, "INSUFFICIENT_STOCK")

		if balance := stage3IBalanceMaybe(t, admin, warehouseID, materialEmptyID); balance != nil {
			for _, key := range []string{"on_hand", "reserved", "available"} {
				if got := number(t, balance, key); got < -0.000001 {
					t.Fatalf("balance %s after rejected shipment = %v, want >= 0", key, got)
				}
			}
		}
	})

	// 12. A sales return restores the original shipment cost.
	t.Run("sales return restores original cost", func(t *testing.T) {
		_, shipmentID, shipmentLineID, _, lineCost := createShippedOrder(
			t, admin, customerID, warehouseID, materialID, vat13ID, "2", "300.00", false,
			stage4BUnique("stage4c-return"),
		)
		before := stage4CBalance(t, admin, warehouseID, materialID)
		onHandBefore := number(t, before, "on_hand")

		returned := postReturn(t, admin, shipmentID, shipmentLineID, "1", today, stage4BUnique("stage4c-return-doc"))
		returnID := text(returned, "id")
		if returnID == "" {
			t.Fatal("sales return id is empty")
		}
		returnCost := number(t, returned, "cost_amount")
		if !nearlyEqual(returnCost, lineCost/2) {
			t.Fatalf("sales return cost_amount = %v, want %v", returnCost, lineCost/2)
		}

		after := stage4CBalance(t, admin, warehouseID, materialID)
		if got := number(t, after, "on_hand"); !nearlyEqual(got, onHandBefore+1) {
			t.Fatalf("on_hand after sales return = %v, want %v", got, onHandBefore+1)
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
		receiptID, receiptLineID, _, _, _ := stage3ICreatePurchaseReceipt(
			t, admin, supplierID, warehouseID, materialID, vat0ID,
			"5", "10.00", false, "CNY", "", today, today, stage4BUnique("stage4c-purchase-normal"),
		)
		normalReturn := stage3IPostPurchaseReturn(
			t, admin, receiptID, receiptLineID, "1", today, "stage4c normal return", stage4BUnique("stage4c-purchase-normal-return"),
		)
		if text(normalReturn, "id") == "" {
			t.Fatal("normal purchase return id is empty")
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
			stage4CAdjustmentBody(warehouseID, negativeMaterialID, stage4CDate(6),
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
		reconciliationAfter := stage4CReconciliation(t, admin)
		for _, key := range []string{"inventory_value", "gl_balance", "difference"} {
			if got, want := text(reconciliationAfter, key), text(reconciliationBefore, key); got != want {
				t.Fatalf("reconciliation %s after rejected purchase return = %q, want %q", key, got, want)
			}
		}
		if !stage4BBool(t, reconciliationAfter, "balanced") {
			t.Fatalf("reconciliation after rejected purchase return is not balanced: %v", reconciliationAfter)
		}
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

		detail := admin.mustGet("/inventory/cost-adjustments/"+firstAdjustmentID, http.StatusOK)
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
	})

	// 15. Adjustment list/detail contract, amount precision, empty arrays and
	// pagination.
	t.Run("adjustment list and detail contract", func(t *testing.T) {
		balance := stage4CBalance(t, admin, warehouseID, materialID)
		reason := stage4BUnique("stage4c-contract")
		date := stage4CDate(5)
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

func stage4CDate(daysAgo int) string {
	return time.Now().AddDate(0, 0, -daysAgo).Format("2006-01-02")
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
