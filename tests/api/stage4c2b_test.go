//go:build integration

package api_test

import (
	"fmt"
	"math"
	"net/http"
	"strconv"
	"testing"
	"time"
)

// TestStage4C2B covers automatic inventory-GL variance carry-forward on monthly
// cost period close and its reversal on reopen. It shares the Stage 4C/4C2
// fixture database and leaves the current cost period open so later inventory
// tests can continue writing.
func TestStage4C2B(t *testing.T) {
	admin := newClient(t).login(
		env("TEST_ADMIN_USERNAME", "admin"),
		env("TEST_ADMIN_PASSWORD", "Admin@123456"),
	)
	demoDept := newClient(t).login("demo_dept", env("TEST_DEMO_PASSWORD", "Demo@123456"))

	stage4CDeactivateApprovalFlows(t, admin)

	now := time.Now().UTC()
	year := now.Year()
	month := int(now.Month())
	periodStart := time.Date(year, time.Month(month), 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	periodEnd := time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	sourceCode := fmt.Sprintf("CP-%04d-%02d", year, month)
	reversalSourceCode := sourceCode + "-R"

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

	stage4C2EnsurePeriodOpen(t, admin, year, month)
	defer stage4C2EnsurePeriodOpen(t, admin, year, month)

	accounts := getArray(admin, "/finance/accounts?page_size=200", http.StatusOK)
	inventoryAccount := findItem(accounts, "code", "1405")
	costAdjustmentAccount := findItem(accounts, "code", "6402")
	if inventoryAccount == nil || costAdjustmentAccount == nil {
		t.Fatalf("accounts 1405/6402 missing from account list")
	}
	inventoryAccountID := text(inventoryAccount, "id")
	costAdjustmentAccountID := text(costAdjustmentAccount, "id")

	postManualVoucher := func(t *testing.T, memo, debitAccountID, creditAccountID, amount string) map[string]any {
		t.Helper()
		voucher := admin.mustPost("/finance/vouchers", map[string]any{
			"voucher_date": periodEnd,
			"memo":         memo,
			"lines": []map[string]any{
				{"account_id": debitAccountID, "summary": memo, "debit": amount, "credit": "0"},
				{"account_id": creditAccountID, "summary": memo, "debit": "0", "credit": amount},
			},
		}, http.StatusCreated)
		admin.mustPost("/finance/vouchers/"+text(voucher, "id")+"/post", nil, http.StatusOK)
		return voucher
	}

	reconciliation := stage4CReconciliation(t, admin)
	if got := number(t, reconciliation, "difference"); math.Abs(got) > 0.01+0.0001 {
		t.Fatalf("inventory vs GL 1405 before variance fixture = %v, want balanced within 0.01", got)
	}

	var periodID string
	var varianceVoucherCode string
	var reversalVoucherCode string
	var preCloseInventoryGL float64

	// 1. A manual debit to 1405 makes GL inventory exceed the cost snapshot by
	// 50. Closing carries the -50 difference back to GL: Dr 6402 / Cr 1405.
	t.Run("close carries inventory variance", func(t *testing.T) {
		stage4C2EnsurePeriodOpen(t, admin, year, month)
		postManualVoucher(t, "stage4c2b manual inventory debit", inventoryAccountID, costAdjustmentAccountID, "50.00")

		before := admin.mustGet(
			"/finance/reports/trial-balance?start_date="+periodStart+"&end_date="+periodEnd,
			http.StatusOK,
		)
		preCloseInventoryGL = number(t, findTrialRow(t, before, "1405"), "closing")

		snapshot := stage4C2Close(t, admin, year, month)
		periodID = text(snapshot, "id")
		if periodID == "" {
			t.Fatalf("close response has empty id: %v", snapshot)
		}
		varianceVoucherCode = text(snapshot, "variance_voucher_code")
		if got := text(snapshot, "variance_amount"); got != "-50.0000" {
			t.Fatalf("variance_amount = %q, want -50.0000", got)
		}
		if varianceVoucherCode == "" {
			t.Fatal("variance_voucher_code is empty")
		}
		if got := text(snapshot, "reversal_voucher_code"); got != "" {
			t.Fatalf("reversal_voucher_code = %q, want empty on first close", got)
		}
		if got := text(snapshot, "inventory_difference"); !nearlyEqual(numberFromText(t, got), -50) {
			t.Fatalf("inventory_difference = %q, want -50.0000", got)
		}
		if got := text(snapshot, "status"); got != "closed" {
			t.Fatalf("close status = %q, want closed", got)
		}

		voucher := findVoucherBySource(admin, sourceCode)
		if voucher == nil {
			t.Fatalf("variance voucher for source %s not found", sourceCode)
		}
		if got := text(voucher, "code"); got != varianceVoucherCode {
			t.Fatalf("variance voucher code = %q, want %q", got, varianceVoucherCode)
		}
		if got := text(voucher, "voucher_type"); got != "cost_period_variance" {
			t.Fatalf("variance voucher type = %q, want cost_period_variance", got)
		}
		if got := text(voucher, "source_type"); got != "cost_period_variance" {
			t.Fatalf("variance voucher source_type = %q, want cost_period_variance", got)
		}
		if got := text(voucher, "source_code"); got != sourceCode {
			t.Fatalf("variance voucher source_code = %q, want %q", got, sourceCode)
		}
		if got := text(voucher, "voucher_date"); got != periodEnd {
			t.Fatalf("variance voucher date = %q, want %q", got, periodEnd)
		}

		detail := admin.mustGet("/finance/vouchers/"+text(voucher, "id"), http.StatusOK)
		lines, _ := detail["lines"].([]any)
		if len(lines) != 2 {
			t.Fatalf("variance voucher lines = %d, want 2", len(lines))
		}
		assertVoucherBalanced(t, lines)
		costLine := findLineByAccount(t, lines, "6402")
		if got := number(t, costLine, "debit"); !nearlyEqual(got, 50) {
			t.Fatalf("6402 debit = %v, want 50", got)
		}
		if got := number(t, costLine, "credit"); !nearlyEqual(got, 0) {
			t.Fatalf("6402 credit = %v, want 0", got)
		}
		inventoryLine := findLineByAccount(t, lines, "1405")
		if got := number(t, inventoryLine, "credit"); !nearlyEqual(got, 50) {
			t.Fatalf("1405 credit = %v, want 50", got)
		}
		if got := number(t, inventoryLine, "debit"); !nearlyEqual(got, 0) {
			t.Fatalf("1405 debit = %v, want 0", got)
		}

		after := admin.mustGet(
			"/finance/reports/trial-balance?start_date="+periodStart+"&end_date="+periodEnd,
			http.StatusOK,
		)
		inventoryRow := findTrialRow(t, after, "1405")
		if got, want := number(t, inventoryRow, "closing"), number(t, snapshot, "closing_value"); !nearlyEqual(got, want) {
			t.Fatalf("trial balance 1405 closing = %v, period closing_value = %v", got, want)
		}
		if got := number(t, inventoryRow, "closing"); !nearlyEqual(got, preCloseInventoryGL-50) {
			t.Fatalf("trial balance 1405 closing = %v, want pre-close %v - 50", got, preCloseInventoryGL)
		}
	})

	if periodID == "" || varianceVoucherCode == "" {
		t.Fatal("initial variance close did not produce a period and voucher")
	}

	// 2. Reopening reverses the variance: Dr 1405 / Cr 6402, restoring GL 1405
	// to its pre-close value and recording the reversal voucher.
	t.Run("reopen reverses variance", func(t *testing.T) {
		before := stage4C2Period(t, admin, periodID)
		if got := number(t, before, "closing_value"); !nearlyEqual(got, preCloseInventoryGL-50) {
			t.Fatalf("closed period closing_value = %v, want %v", got, preCloseInventoryGL-50)
		}

		opened := stage4C2Reopen(t, admin, periodID, "stage4c2b reopen variance")
		reversalVoucherCode = text(opened, "reversal_voucher_code")
		if reversalVoucherCode == "" {
			t.Fatal("reversal_voucher_code is empty")
		}
		if got := text(opened, "variance_voucher_code"); got != varianceVoucherCode {
			t.Fatalf("variance_voucher_code after reopen = %q, want retained %q", got, varianceVoucherCode)
		}
		if got := text(opened, "variance_amount"); got != "-50.0000" {
			t.Fatalf("variance_amount after reopen = %q, want -50.0000", got)
		}
		if got := text(opened, "status"); got != "open" {
			t.Fatalf("reopen status = %q, want open", got)
		}

		voucher := findVoucherBySource(admin, reversalSourceCode)
		if voucher == nil {
			t.Fatalf("reversal voucher for source %s not found", reversalSourceCode)
		}
		if got := text(voucher, "code"); got != reversalVoucherCode {
			t.Fatalf("reversal voucher code = %q, want %q", got, reversalVoucherCode)
		}
		if got := text(voucher, "voucher_type"); got != "cost_period_variance_reversal" {
			t.Fatalf("reversal voucher type = %q, want cost_period_variance_reversal", got)
		}
		if got := text(voucher, "source_type"); got != "cost_period_variance_reversal" {
			t.Fatalf("reversal voucher source_type = %q, want cost_period_variance_reversal", got)
		}
		if got := text(voucher, "source_code"); got != reversalSourceCode {
			t.Fatalf("reversal voucher source_code = %q, want %q", got, reversalSourceCode)
		}
		if got := text(voucher, "voucher_date"); got != periodEnd {
			t.Fatalf("reversal voucher date = %q, want %q", got, periodEnd)
		}

		detail := admin.mustGet("/finance/vouchers/"+text(voucher, "id"), http.StatusOK)
		lines, _ := detail["lines"].([]any)
		if len(lines) != 2 {
			t.Fatalf("reversal voucher lines = %d, want 2", len(lines))
		}
		assertVoucherBalanced(t, lines)
		inventoryLine := findLineByAccount(t, lines, "1405")
		if got := number(t, inventoryLine, "debit"); !nearlyEqual(got, 50) {
			t.Fatalf("reversal 1405 debit = %v, want 50", got)
		}
		costLine := findLineByAccount(t, lines, "6402")
		if got := number(t, costLine, "credit"); !nearlyEqual(got, 50) {
			t.Fatalf("reversal 6402 credit = %v, want 50", got)
		}

		after := admin.mustGet(
			"/finance/reports/trial-balance?start_date="+periodStart+"&end_date="+periodEnd,
			http.StatusOK,
		)
		if got := number(t, findTrialRow(t, after, "1405"), "closing"); !nearlyEqual(got, preCloseInventoryGL) {
			t.Fatalf("trial balance 1405 closing after reopen = %v, want pre-close %v", got, preCloseInventoryGL)
		}
	})

	// 3. Closing again recomputes the difference and posts a new variance
	// voucher on the same period row; the previous reversal is cleared.
	t.Run("reclose posts new variance", func(t *testing.T) {
		previousVoucherCode := varianceVoucherCode
		reclosed := stage4C2Close(t, admin, year, month)
		if got := text(reclosed, "id"); got != periodID {
			t.Fatalf("reclose id = %q, want %q", got, periodID)
		}
		if got := text(reclosed, "status"); got != "closed" {
			t.Fatalf("reclose status = %q, want closed", got)
		}
		varianceVoucherCode = text(reclosed, "variance_voucher_code")
		if varianceVoucherCode == "" {
			t.Fatal("reclose variance_voucher_code is empty")
		}
		if varianceVoucherCode == previousVoucherCode {
			t.Fatalf("reclose variance voucher = %q, want a new voucher code", varianceVoucherCode)
		}
		if got := text(reclosed, "reversal_voucher_code"); got != "" {
			t.Fatalf("reclose reversal_voucher_code = %q, want empty", got)
		}
		if got := text(reclosed, "variance_amount"); got != "-50.0000" {
			t.Fatalf("reclose variance_amount = %q, want -50.0000", got)
		}

		voucher := findVoucherBySource(admin, sourceCode)
		if voucher == nil {
			t.Fatalf("reclose variance voucher for source %s not found", sourceCode)
		}
		if got := text(voucher, "code"); got != varianceVoucherCode {
			t.Fatalf("latest variance voucher code = %q, want %q", got, varianceVoucherCode)
		}
		detail := admin.mustGet("/finance/vouchers/"+text(voucher, "id"), http.StatusOK)
		lines, _ := detail["lines"].([]any)
		assertVoucherBalanced(t, lines)
		if got := number(t, findLineByAccount(t, lines, "6402"), "debit"); !nearlyEqual(got, 50) {
			t.Fatalf("reclose 6402 debit = %v, want 50", got)
		}
		if got := number(t, findLineByAccount(t, lines, "1405"), "credit"); !nearlyEqual(got, 50) {
			t.Fatalf("reclose 1405 credit = %v, want 50", got)
		}

		items := stage4CItems(t, stage4C2Periods(t, admin, "year="+strconv.Itoa(year)), "items")
		matches := 0
		for _, item := range items {
			if stage4BInt(t, item, "year") == year && stage4BInt(t, item, "month") == month {
				matches++
			}
		}
		if matches != 1 {
			t.Fatalf("cost period rows for %04d-%02d after reclose = %d, want 1", year, month, matches)
		}
	})

	// 4. Re-closing a closed period is idempotent: same period and variance
	// voucher, no additional voucher rows.
	t.Run("close is idempotent", func(t *testing.T) {
		voucherTotalBefore := stage4CAllVoucherTotal(t, admin)
		again := stage4C2Close(t, admin, year, month)
		if got := text(again, "id"); got != periodID {
			t.Fatalf("idempotent close id = %q, want %q", got, periodID)
		}
		if got := text(again, "variance_voucher_code"); got != varianceVoucherCode {
			t.Fatalf("idempotent close variance voucher = %q, want %q", got, varianceVoucherCode)
		}
		if got := text(again, "reversal_voucher_code"); got != "" {
			t.Fatalf("idempotent close reversal voucher = %q, want empty", got)
		}
		if got := text(again, "variance_amount"); got != "-50.0000" {
			t.Fatalf("idempotent close variance_amount = %q, want -50.0000", got)
		}
		if got := stage4CAllVoucherTotal(t, admin); got != voucherTotalBefore {
			t.Fatalf("voucher total after idempotent close = %d, want %d", got, voucherTotalBefore)
		}
	})

	// 5. A period without inventory or GL movement closes with zero variance,
	// no voucher and an explicit empty lines array.
	t.Run("zero difference no voucher", func(t *testing.T) {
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
		stage4C2EnsurePeriodOpen(t, admin, emptyYear, emptyMonth)

		empty := stage4C2Close(t, admin, emptyYear, emptyMonth)
		emptyID := text(empty, "id")
		if emptyID == "" {
			t.Fatalf("zero-difference close response has empty id: %v", empty)
		}
		if got := text(empty, "status"); got != "closed" {
			t.Fatalf("zero-difference status = %q, want closed", got)
		}
		if got := text(empty, "variance_amount"); got != "0.0000" {
			t.Fatalf("zero-difference variance_amount = %q, want 0.0000", got)
		}
		if got := text(empty, "variance_voucher_code"); got != "" {
			t.Fatalf("zero-difference variance_voucher_code = %q, want empty", got)
		}
		if got := text(empty, "reversal_voucher_code"); got != "" {
			t.Fatalf("zero-difference reversal_voucher_code = %q, want empty", got)
		}
		if lines := stage4BArray(t, empty, "lines"); len(lines) != 0 {
			t.Fatalf("zero-difference lines = %d, want []", len(lines))
		}

		stage4C2Reopen(t, admin, emptyID, "stage4c2b zero period cleanup")
	})

	// 6. Cost period permissions and request validation.
	t.Run("permissions and errors", func(t *testing.T) {
		demoDept.expectError(http.MethodGet, "/inventory/cost-periods?year="+strconv.Itoa(year), nil, http.StatusForbidden, "FORBIDDEN")
		demoDept.expectError(http.MethodPost, "/inventory/cost-periods/close",
			map[string]any{"year": year, "month": month}, http.StatusForbidden, "FORBIDDEN")

		admin.expectError(http.MethodPost, "/inventory/cost-periods/close",
			map[string]any{"year": year, "month": 13}, http.StatusBadRequest, "BAD_REQUEST")
		future := time.Date(year, time.Month(month), 1, 0, 0, 0, 0, time.UTC).AddDate(0, 1, 0)
		admin.expectError(http.MethodPost, "/inventory/cost-periods/close",
			map[string]any{"year": future.Year(), "month": int(future.Month())}, http.StatusBadRequest, "BAD_REQUEST")

		admin.expectError(http.MethodGet, "/inventory/cost-periods/not-a-uuid", nil, http.StatusBadRequest, "BAD_REQUEST")
		admin.expectError(http.MethodGet, "/inventory/cost-periods/00000000-0000-0000-0000-000000000099", nil, http.StatusNotFound, "NOT_FOUND")
		admin.expectError(http.MethodPost, "/inventory/cost-periods/not-a-uuid/reopen",
			map[string]any{"reason": "invalid id"}, http.StatusBadRequest, "BAD_REQUEST")
		admin.expectError(http.MethodPost, "/inventory/cost-periods/00000000-0000-0000-0000-000000000099/reopen",
			map[string]any{"reason": "missing id"}, http.StatusNotFound, "NOT_FOUND")
		admin.expectError(http.MethodPost, "/inventory/cost-periods/"+periodID+"/reopen",
			map[string]any{"reason": "   "}, http.StatusBadRequest, "REASON_REQUIRED")
	})

	// 7. Positive variance posts the opposite direction: Dr 1405 / Cr 6402.
	// Reopen the current period first, offset the original +50 GL fixture, then
	// create a net 20 credit to 1405 so the period difference is +20.
	t.Run("variance direction positive", func(t *testing.T) {
		opened := stage4C2Reopen(t, admin, periodID, "stage4c2b positive variance setup")
		if got := text(opened, "status"); got != "open" {
			t.Fatalf("positive setup status = %q, want open", got)
		}
		postManualVoucher(t, "stage4c2b offset original inventory debit", costAdjustmentAccountID, inventoryAccountID, "50.00")
		postManualVoucher(t, "stage4c2b credit inventory", costAdjustmentAccountID, inventoryAccountID, "20.00")

		closed := stage4C2Close(t, admin, year, month)
		if got := text(closed, "id"); got != periodID {
			t.Fatalf("positive close id = %q, want %q", got, periodID)
		}
		if got := text(closed, "variance_amount"); got != "20.0000" {
			t.Fatalf("positive variance_amount = %q, want 20.0000", got)
		}
		varianceVoucherCode = text(closed, "variance_voucher_code")
		if varianceVoucherCode == "" {
			t.Fatal("positive variance_voucher_code is empty")
		}
		if got := text(closed, "reversal_voucher_code"); got != "" {
			t.Fatalf("positive reversal_voucher_code = %q, want empty", got)
		}

		voucher := findVoucherBySource(admin, sourceCode)
		if voucher == nil {
			t.Fatalf("positive variance voucher for source %s not found", sourceCode)
		}
		if got := text(voucher, "code"); got != varianceVoucherCode {
			t.Fatalf("positive variance voucher code = %q, want %q", got, varianceVoucherCode)
		}
		detail := admin.mustGet("/finance/vouchers/"+text(voucher, "id"), http.StatusOK)
		lines, _ := detail["lines"].([]any)
		assertVoucherBalanced(t, lines)
		inventoryLine := findLineByAccount(t, lines, "1405")
		if got := number(t, inventoryLine, "debit"); !nearlyEqual(got, 20) {
			t.Fatalf("positive variance 1405 debit = %v, want 20", got)
		}
		if got := number(t, inventoryLine, "credit"); !nearlyEqual(got, 0) {
			t.Fatalf("positive variance 1405 credit = %v, want 0", got)
		}
		costLine := findLineByAccount(t, lines, "6402")
		if got := number(t, costLine, "credit"); !nearlyEqual(got, 20) {
			t.Fatalf("positive variance 6402 credit = %v, want 20", got)
		}

		// Cleanup: reverse the positive variance by reopening, then restore the
		// manual GL fixture so the shared database remains balanced and open.
		reopened := stage4C2Reopen(t, admin, periodID, "stage4c2b positive variance cleanup")
		if got := text(reopened, "status"); got != "open" {
			t.Fatalf("positive cleanup status = %q, want open", got)
		}
		if got := text(reopened, "reversal_voucher_code"); got == "" {
			t.Fatal("positive cleanup reversal_voucher_code is empty")
		}
		postManualVoucher(t, "stage4c2b restore inventory credit", inventoryAccountID, costAdjustmentAccountID, "20.00")

		final := stage4CReconciliation(t, admin)
		if got := number(t, final, "difference"); math.Abs(got) > 0.01+0.0001 {
			t.Fatalf("inventory vs GL 1405 after positive cleanup = %v, want balanced within 0.01", got)
		}
	})
}
