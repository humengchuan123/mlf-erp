//go:build integration

package api_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStage4B2A(t *testing.T) {
	admin := newClient(t).login(
		env("TEST_ADMIN_USERNAME", "admin"),
		env("TEST_ADMIN_PASSWORD", "Admin@123456"),
	)
	demoAdmin := newClient(t).login("demo_admin", env("TEST_DEMO_PASSWORD", "Demo@123456"))
	demoDept := newClient(t).login("demo_dept", env("TEST_DEMO_PASSWORD", "Demo@123456"))

	now := time.Now().UTC()
	today := now.Format("2006-01-02")
	year, month := now.Year(), int(now.Month())

	ensureTestYear(t, admin, year)
	currentPeriod := stage4B2APeriod(t, admin, year, month)
	if currentPeriod == nil {
		t.Fatalf("current period %04d-%02d not found", year, month)
	}
	if text(currentPeriod, "status") == "closed" {
		admin.mustPost("/finance/periods/"+text(currentPeriod, "id")+"/reopen", nil, http.StatusOK)
	}

	customer := findItem(listItems(admin, "/masterdata/partners?keyword=CUS-DEMO-001&page_size=20", http.StatusOK), "code", "CUS-DEMO-001")
	supplier := findItem(listItems(admin, "/masterdata/partners?keyword=SUP-DEMO-001&page_size=20", http.StatusOK), "code", "SUP-DEMO-001")
	warehouse := findItem(listItems(admin, "/masterdata/warehouses?keyword=WH-SH&page_size=20", http.StatusOK), "code", "WH-SH")
	material := findItem(listItems(admin, "/masterdata/materials?keyword=MAT-DEMO-004&page_size=20", http.StatusOK), "code", "MAT-DEMO-004")
	vat0 := findItem(listItems(admin, "/masterdata/tax-rates?keyword=VAT0&page_size=20", http.StatusOK), "code", "VAT0")
	if customer == nil || supplier == nil || warehouse == nil || material == nil || vat0 == nil {
		t.Fatal("demo master data missing")
	}
	customerID := text(customer, "id")
	supplierID := text(supplier, "id")
	warehouseID := text(warehouse, "id")
	materialID := text(material, "id")
	vat0ID := text(vat0, "id")

	me := admin.mustGet("/auth/me", http.StatusOK)
	adminUser, _ := me["user"].(map[string]any)
	adminID := text(adminUser, "id")
	demoMe := demoAdmin.mustGet("/auth/me", http.StatusOK)
	demoUser, _ := demoMe["user"].(map[string]any)
	demoAdminID := text(demoUser, "id")
	if adminID == "" || demoAdminID == "" {
		t.Fatalf("admin/demo_admin identity missing: admin=%q demo=%q", adminID, demoAdminID)
	}
	hq := findItem(getArray(admin, "/system/orgs", http.StatusOK), "code", "HQ")
	if hq == nil {
		t.Fatal("HQ organization not found")
	}
	hqID := text(hq, "id")

	ensureStage3HStock(t, admin, supplierID, warehouseID, materialID, today)
	// The test runs in a fresh dedicated database and also inside the combined
	// Stage 3B–4B2A clean-database run, where earlier stages may leave active
	// approval flows. Deactivate all of them so note creation and stock setup
	// keep their direct-approval behaviour.
	stage4B2ADeactivateActiveFlows(t, admin)

	createdFlows := make([]string, 0)
	createFlow := func(
		t *testing.T, name, documentType, conditionType, threshold string,
		priority int, steps []map[string]any,
	) map[string]any {
		t.Helper()
		flow := stage4B2ACreateFlow(t, admin, name, documentType, conditionType, threshold, priority, steps)
		if id := text(flow, "id"); id != "" {
			createdFlows = append(createdFlows, id)
		}
		return flow
	}
	createNote := func(t *testing.T, remark string) string {
		t.Helper()
		return stage4B2ACreateCreditNote(
			t, admin, supplierID, customerID, warehouseID, materialID, vat0ID, today, remark,
		)
	}
	t.Cleanup(func() {
		for _, id := range createdFlows {
			_, _ = admin.post("/system/approval-flows/"+id+"/active", map[string]any{"active": false})
		}
	})

	var (
		baseFlowID string

		noFlowNoteID     string
		noFlowRefundID   string
		noFlowRefundCode string

		pendingNoteID     string
		pendingRefundID   string
		pendingRefundCode string
		pendingRequestID  string

		rejectedRequestID string

		retryRequestID string
	)

	// 1. No matching flow: refund posts immediately and keeps the legacy 200
	// credit-note detail response, balance update, GL voucher and no approval.
	t.Run("no flow refunds immediately", func(t *testing.T) {
		noteID := createNote(t, "stage4b2a-noflow")
		noFlowNoteID = noteID
		before := admin.mustGet("/finance/credit-notes/"+noteID, http.StatusOK)
		if got := text(before, "status"); got != "open" {
			t.Fatalf("credit note before refund status = %q, want open", got)
		}
		if got := text(before, "remaining_amount"); got != "100.0000" {
			t.Fatalf("credit note before refund remaining = %q, want 100.0000", got)
		}
		if got := len(stage4B2AObjects(t, before, "refunds")); got != 0 {
			t.Fatalf("credit note before refund rows = %d, want 0", got)
		}

		refunded := admin.mustPost("/finance/credit-notes/"+noteID+"/refunds", map[string]any{
			"refund_date": today,
			"amount":      "1.00",
			"method":      "bank",
			"reference":   "stage4b2a-noflow-refund",
			"remark":      "no flow refund",
		}, http.StatusOK)
		if got := text(refunded, "refunded_amount"); got != "1.0000" {
			t.Fatalf("refunded_amount = %q, want 1.0000", got)
		}
		if got := text(refunded, "remaining_amount"); got != "99.0000" {
			t.Fatalf("remaining_amount = %q, want 99.0000", got)
		}
		if got := text(refunded, "remaining_base_amount"); got != "99.0000" {
			t.Fatalf("remaining_base_amount = %q, want 99.0000", got)
		}
		refunds := stage4B2AObjects(t, refunded, "refunds")
		if len(refunds) != 1 {
			t.Fatalf("refund rows after immediate refund = %d, want 1", len(refunds))
		}
		refund := refunds[0]
		noFlowRefundID = text(refund, "id")
		noFlowRefundCode = text(refund, "code")
		if got := text(refund, "status"); got != "posted" {
			t.Fatalf("immediate refund status = %q, want posted", got)
		}
		if text(refund, "voucher_code") == "" {
			t.Fatal("immediate refund voucher_code is empty")
		}
		if got := text(refund, "amount"); got != "1.0000" {
			t.Fatalf("immediate refund amount = %q, want 1.0000", got)
		}
		if noFlowRefundID == "" || noFlowRefundCode == "" {
			t.Fatalf("immediate refund id/code missing: %v", refund)
		}

		detail := admin.mustGet("/finance/credit-notes/"+noteID, http.StatusOK)
		if got := text(detail, "remaining_amount"); got != "99.0000" {
			t.Fatalf("credit note detail remaining = %q, want 99.0000", got)
		}
		refundDetail := stage4B2AFindRefund(t, detail, noFlowRefundID)
		if refundDetail == nil || text(refundDetail, "status") != "posted" {
			t.Fatalf("credit note detail posted refund = %v", refundDetail)
		}
		if got := len(stage4B2AObjects(t, detail, "refunds")); got != 1 {
			t.Fatalf("credit note detail refund rows = %d, want 1", got)
		}

		voucher := findVoucherBySource(admin, noFlowRefundCode)
		if voucher == nil {
			t.Fatalf("refund voucher for %s not found", noFlowRefundCode)
		}
		if got := text(voucher, "voucher_type"); got != "credit_note_refund" {
			t.Fatalf("refund voucher type = %q, want credit_note_refund", got)
		}
		if got := text(voucher, "source_id"); got != noFlowRefundID {
			t.Fatalf("refund voucher source_id = %q, want %q", got, noFlowRefundID)
		}
		voucherDetail := admin.mustGet("/finance/vouchers/"+text(voucher, "id"), http.StatusOK)
		lines, _ := voucherDetail["lines"].([]any)
		assertVoucherBalanced(t, lines)
		if got := number(t, findLineByAccount(t, lines, "1122"), "debit"); !nearlyEqual(got, 1) {
			t.Fatalf("immediate refund AR debit = %v, want 1", got)
		}
		if got := number(t, findLineByAccount(t, lines, "1002"), "credit"); !nearlyEqual(got, 1) {
			t.Fatalf("immediate refund bank credit = %v, want 1", got)
		}

		if reqs := stage4BRequests(t, admin, "credit_note_refund", noFlowRefundID); len(reqs) != 0 {
			t.Fatalf("no-flow refund approval requests = %d, want 0", len(reqs))
		}
		if findItem(stage4BPending(t, admin), "document_id", noFlowRefundID) != nil {
			t.Fatalf("no-flow refund %s unexpectedly appears in pending approvals", noFlowRefundID)
		}
	})

	// 2. Matching flow: refund remains pending approval, balance and GL unchanged,
	// and the request appears in admin's pending list.
	t.Run("flow creates pending refund without side effects", func(t *testing.T) {
		flow := createFlow(
			t, "stage4b2a-refund-admin-1000", "credit_note_refund", "always", "0", 1000,
			[]map[string]any{stage4BUserStep(1, "Stage 4B2A admin approver", adminID)},
		)
		baseFlowID = text(flow, "id")

		noteID := createNote(t, "stage4b2a-pending")
		pendingNoteID = noteID
		before := admin.mustGet("/finance/credit-notes/"+noteID, http.StatusOK)

		pending := stage4B2APendingRefund(t, demoAdmin, noteID, today, "10.00", "bank", "stage4b2a-pending-refund")
		if got := text(pending, "status"); got != "pending_approval" {
			t.Fatalf("pending refund status = %q, want pending_approval", got)
		}
		if got := text(pending, "credit_note_id"); got != noteID {
			t.Fatalf("pending refund credit_note_id = %q, want %q", got, noteID)
		}
		if got := text(pending, "credit_note_code"); got != text(before, "code") {
			t.Fatalf("pending refund credit_note_code = %q, want %q", got, text(before, "code"))
		}
		if got := text(pending, "amount"); got != "10.0000" {
			t.Fatalf("pending refund amount = %q, want 10.0000", got)
		}
		if got := text(pending, "currency"); got != "CNY" {
			t.Fatalf("pending refund currency = %q, want CNY", got)
		}
		if !stage4BBool(t, pending, "approval_pending") {
			t.Fatal("pending refund approval_pending = false, want true")
		}
		pendingRefundID = text(pending, "refund_id")
		pendingRefundCode = text(pending, "refund_code")
		if pendingRefundID == "" || pendingRefundCode == "" {
			t.Fatalf("pending refund id/code missing: %v", pending)
		}

		after := admin.mustGet("/finance/credit-notes/"+noteID, http.StatusOK)
		for _, key := range []string{
			"refunded_amount", "refunded_base_amount", "remaining_amount", "remaining_base_amount", "status",
		} {
			if text(after, key) != text(before, key) {
				t.Fatalf("credit note %s changed before approval: %q -> %q", key, text(before, key), text(after, key))
			}
		}
		refunds := stage4B2AObjects(t, after, "refunds")
		if len(refunds) != 1 {
			t.Fatalf("pending refund rows on note = %d, want 1", len(refunds))
		}
		refund := refunds[0]
		if got := text(refund, "id"); got != pendingRefundID {
			t.Fatalf("pending refund row id = %q, want %q", got, pendingRefundID)
		}
		if got := text(refund, "status"); got != "pending_approval" {
			t.Fatalf("pending refund row status = %q, want pending_approval", got)
		}
		if text(refund, "voucher_code") != "" {
			t.Fatalf("pending refund voucher_code = %q, want empty", text(refund, "voucher_code"))
		}
		if got := text(refund, "base_amount"); got != "10.0000" {
			t.Fatalf("pending refund preview base_amount = %q, want 10.0000", got)
		}
		if got := text(refund, "cash_base_amount"); got != "10.0000" {
			t.Fatalf("pending refund preview cash_base_amount = %q, want 10.0000", got)
		}
		if got := text(refund, "fx_adjustment"); got != "0.0000" {
			t.Fatalf("pending refund preview fx_adjustment = %q, want 0.0000", got)
		}
		if findVoucherBySource(admin, pendingRefundCode) != nil {
			t.Fatalf("pending refund %s unexpectedly posted a GL voucher", pendingRefundCode)
		}

		requests := stage4BRequests(t, admin, "credit_note_refund", pendingRefundID)
		if len(requests) != 1 {
			t.Fatalf("pending refund approval requests = %d, want 1", len(requests))
		}
		request := requests[0]
		pendingRequestID = text(request, "id")
		if pendingRequestID == "" {
			t.Fatalf("pending refund request id missing: %v", request)
		}
		if got := text(request, "status"); got != "pending" {
			t.Fatalf("pending request status = %q, want pending", got)
		}
		if got := text(request, "document_type"); got != "credit_note_refund" {
			t.Fatalf("pending request document_type = %q, want credit_note_refund", got)
		}
		if got := text(request, "document_id"); got != pendingRefundID {
			t.Fatalf("pending request document_id = %q, want %q", got, pendingRefundID)
		}
		if got := text(request, "document_code"); got != pendingRefundCode {
			t.Fatalf("pending request document_code = %q, want %q", got, pendingRefundCode)
		}
		if got := text(request, "flow_id"); got != baseFlowID {
			t.Fatalf("pending request flow_id = %q, want %q", got, baseFlowID)
		}
		if got := text(request, "requested_by"); got != demoAdminID {
			t.Fatalf("pending request requested_by = %q, want %q", got, demoAdminID)
		}
		if got := text(request, "amount"); got != "10.0000" {
			t.Fatalf("pending request amount = %q, want 10.0000", got)
		}
		if got := text(request, "base_amount"); got != "10.0000" {
			t.Fatalf("pending request base_amount = %q, want 10.0000", got)
		}
		if got := text(request, "currency"); got != "CNY" {
			t.Fatalf("pending request currency = %q, want CNY", got)
		}
		if got := text(request, "execution_status"); got != "none" {
			t.Fatalf("pending request execution_status = %q, want none", got)
		}
		if got := text(request, "execution_error"); got != "" {
			t.Fatalf("pending request execution_error = %q, want empty", got)
		}
		if request["executed_at"] != nil {
			t.Fatalf("pending request executed_at = %v, want nil", request["executed_at"])
		}
		if got := text(request, "executed_by"); got != "" {
			t.Fatalf("pending request executed_by = %q, want empty", got)
		}
		if got := len(stage4BArray(t, request, "steps")); got != 1 {
			t.Fatalf("pending request steps = %d, want 1", got)
		}
		if got := len(stage4BArray(t, request, "actions")); got != 0 {
			t.Fatalf("pending request actions = %d, want 0", got)
		}

		detail := admin.mustGet("/approvals/requests/"+pendingRequestID, http.StatusOK)
		if got := text(detail, "execution_status"); got != "none" {
			t.Fatalf("request detail execution_status = %q, want none", got)
		}
		if got := len(stage4BArray(t, detail, "actions")); got != 0 {
			t.Fatalf("request detail actions = %d, want 0", got)
		}

		pendingItem := findItem(stage4BPending(t, admin), "document_id", pendingRefundID)
		if pendingItem == nil {
			t.Fatalf("pending list for admin does not contain refund %s", pendingRefundID)
		}
		if got := text(pendingItem, "document_type"); got != "credit_note_refund" {
			t.Fatalf("pending list document_type = %q, want credit_note_refund", got)
		}
		if got := text(pendingItem, "document_code"); got != pendingRefundCode {
			t.Fatalf("pending list document_code = %q, want %q", got, pendingRefundCode)
		}
		if got := text(pendingItem, "status"); got != "pending" {
			t.Fatalf("pending list status = %q, want pending", got)
		}
		if got := text(pendingItem, "flow_id"); got != baseFlowID {
			t.Fatalf("pending list flow_id = %q, want %q", got, baseFlowID)
		}
	})

	// 3. Only the step approver can approve; final approval executes the refund
	// exactly once, with a GL voucher, and repeated /execute is idempotent.
	t.Run("admin approves and executes refund", func(t *testing.T) {
		if pendingRequestID == "" || pendingRefundID == "" || pendingNoteID == "" {
			t.Fatal("pending refund state from subtest 2 missing")
		}
		approvePath := "/approvals/requests/" + pendingRequestID + "/approve"

		// demo_admin is both requester and super admin: the self-approval guard
		// runs before step checks, so the request cannot approve itself.
		demoAdmin.expectError(http.MethodPost, approvePath, map[string]any{"comment": "self approve"}, http.StatusForbidden, "SELF_APPROVAL")
		stillPending := admin.mustGet("/finance/credit-notes/"+pendingNoteID, http.StatusOK)
		if got := text(stillPending, "remaining_amount"); got != "100.0000" {
			t.Fatalf("remaining_amount after rejected self approval = %q, want 100.0000", got)
		}
		if refund := stage4B2AFindRefund(t, stillPending, pendingRefundID); refund == nil || text(refund, "status") != "pending_approval" {
			t.Fatalf("refund after rejected self approval = %v", refund)
		}

		approved := stage4B2AApprove(t, admin, pendingRequestID, "ok")
		if got := text(approved, "status"); got != "approved" {
			t.Fatalf("approved request status = %q, want approved", got)
		}
		if got := text(approved, "execution_status"); got != "executed" {
			t.Fatalf("approved request execution_status = %q, want executed", got)
		}
		if got := text(approved, "execution_error"); got != "" {
			t.Fatalf("approved request execution_error = %q, want empty", got)
		}
		if got := text(approved, "executed_by"); got != adminID {
			t.Fatalf("approved request executed_by = %q, want %q", got, adminID)
		}
		if text(approved, "executed_at") == "" {
			t.Fatal("approved request executed_at is empty")
		}
		if got := len(stage4BArray(t, approved, "steps")); got != 1 {
			t.Fatalf("approved request steps = %d, want 1", got)
		}
		actions := stage4BArray(t, approved, "actions")
		if len(actions) != 1 {
			t.Fatalf("approved request actions = %d, want 1", len(actions))
		}
		action, _ := actions[0].(map[string]any)
		if got := text(action, "action"); got != "approve" {
			t.Fatalf("approved request action = %q, want approve", got)
		}
		if got := text(action, "actor_id"); got != adminID {
			t.Fatalf("approved request action actor_id = %q, want %q", got, adminID)
		}
		if got := text(action, "comment"); got != "ok" {
			t.Fatalf("approved request action comment = %q, want ok", got)
		}

		note := admin.mustGet("/finance/credit-notes/"+pendingNoteID, http.StatusOK)
		if got := text(note, "refunded_amount"); got != "10.0000" {
			t.Fatalf("refunded_amount after approval = %q, want 10.0000", got)
		}
		if got := text(note, "refunded_base_amount"); got != "10.0000" {
			t.Fatalf("refunded_base_amount after approval = %q, want 10.0000", got)
		}
		if got := text(note, "remaining_amount"); got != "90.0000" {
			t.Fatalf("remaining_amount after approval = %q, want 90.0000", got)
		}
		if got := text(note, "remaining_base_amount"); got != "90.0000" {
			t.Fatalf("remaining_base_amount after approval = %q, want 90.0000", got)
		}
		if got := text(note, "status"); got != "open" {
			t.Fatalf("credit note status after partial refund = %q, want open", got)
		}
		refund := stage4B2AFindRefund(t, note, pendingRefundID)
		if refund == nil {
			t.Fatalf("approved refund %s not found on note", pendingRefundID)
		}
		if got := text(refund, "status"); got != "posted" {
			t.Fatalf("approved refund status = %q, want posted", got)
		}
		if got := text(refund, "code"); got != pendingRefundCode {
			t.Fatalf("approved refund code = %q, want %q", got, pendingRefundCode)
		}
		if text(refund, "voucher_code") == "" {
			t.Fatal("approved refund voucher_code is empty")
		}
		if got := len(stage4B2AObjects(t, note, "refunds")); got != 1 {
			t.Fatalf("credit note refund rows after approval = %d, want 1", got)
		}

		vouchers := stage4B2AVouchersForSource(t, admin, pendingRefundCode)
		if len(vouchers) != 1 {
			t.Fatalf("approval refund vouchers = %d, want 1", len(vouchers))
		}
		voucher := vouchers[0]
		if got := text(voucher, "voucher_type"); got != "credit_note_refund" {
			t.Fatalf("approval refund voucher_type = %q, want credit_note_refund", got)
		}
		if got := text(voucher, "source_id"); got != pendingRefundID {
			t.Fatalf("approval refund voucher source_id = %q, want %q", got, pendingRefundID)
		}
		voucherDetail := admin.mustGet("/finance/vouchers/"+text(voucher, "id"), http.StatusOK)
		lines, _ := voucherDetail["lines"].([]any)
		assertVoucherBalanced(t, lines)
		if got := number(t, findLineByAccount(t, lines, "1122"), "debit"); !nearlyEqual(got, 10) {
			t.Fatalf("approved refund AR debit = %v, want 10", got)
		}
		if got := number(t, findLineByAccount(t, lines, "1002"), "credit"); !nearlyEqual(got, 10) {
			t.Fatalf("approved refund bank credit = %v, want 10", got)
		}

		if findItem(stage4BPending(t, admin), "document_id", pendingRefundID) != nil {
			t.Fatalf("approved refund %s still appears in pending list", pendingRefundID)
		}

		replayed := stage4B2AExecute(t, admin, pendingRequestID)
		if got := text(replayed, "status"); got != "approved" {
			t.Fatalf("idempotent execute status = %q, want approved", got)
		}
		if got := text(replayed, "execution_status"); got != "executed" {
			t.Fatalf("idempotent execute execution_status = %q, want executed", got)
		}
		note = admin.mustGet("/finance/credit-notes/"+pendingNoteID, http.StatusOK)
		if got := text(note, "remaining_amount"); got != "90.0000" {
			t.Fatalf("remaining_amount after idempotent execute = %q, want 90.0000", got)
		}
		if got := len(stage4B2AObjects(t, note, "refunds")); got != 1 {
			t.Fatalf("refund rows after idempotent execute = %d, want 1", got)
		}
		if got := len(stage4B2AVouchersForSource(t, admin, pendingRefundCode)); got != 1 {
			t.Fatalf("refund vouchers after idempotent execute = %d, want 1", got)
		}

		t.Run("wrong approver and non-final approval", func(t *testing.T) {
			approver, approverID, _ := stage4B2AEnsureApprover(t, admin, hqID)
			twoStep := createFlow(
				t, "stage4b2a-refund-twostep-1700", "credit_note_refund", "always", "0", 1700,
				[]map[string]any{
					stage4BUserStep(1, "Stage 4B2A admin first step", adminID),
					stage4BUserStep(2, "Stage 4B2A non-admin approver", approverID),
				},
			)
			twoStepID := text(twoStep, "id")
			defer func() {
				_, _ = admin.post("/system/approval-flows/"+twoStepID+"/active", map[string]any{"active": false})
			}()

			noteID := createNote(t, "stage4b2a-twostep")
			resp := stage4B2APendingRefund(t, demoAdmin, noteID, today, "10.00", "bank", "stage4b2a-twostep-refund")
			refundID := text(resp, "refund_id")
			refundCode := text(resp, "refund_code")
			requests := stage4BRequests(t, admin, "credit_note_refund", refundID)
			if len(requests) != 1 {
				t.Fatalf("two-step refund requests = %d, want 1", len(requests))
			}
			reqID := text(requests[0], "id")
			if got := text(requests[0], "flow_id"); got != twoStepID {
				t.Fatalf("two-step request flow_id = %q, want %q", got, twoStepID)
			}
			if got := stage4BInt(t, requests[0], "current_step"); got != 1 {
				t.Fatalf("two-step request current_step = %d, want 1", got)
			}

			if findItem(stage4BPending(t, approver), "document_id", refundID) != nil {
				t.Fatalf("step-two approver sees refund %s before its step", refundID)
			}
			approver.expectError(
				http.MethodPost, "/approvals/requests/"+reqID+"/approve",
				map[string]any{"comment": "not my step"}, http.StatusForbidden, "NOT_APPROVER",
			)
			pendingDetail := admin.mustGet("/approvals/requests/"+reqID, http.StatusOK)
			if got := text(pendingDetail, "status"); got != "pending" {
				t.Fatalf("request after NOT_APPROVER status = %q, want pending", got)
			}
			if got := len(stage4BArray(t, pendingDetail, "actions")); got != 0 {
				t.Fatalf("request actions after NOT_APPROVER = %d, want 0", got)
			}

			first := stage4B2AApprove(t, admin, reqID, "step one")
			if got := text(first, "status"); got != "pending" {
				t.Fatalf("non-final approval status = %q, want pending", got)
			}
			if got := stage4BInt(t, first, "current_step"); got != 2 {
				t.Fatalf("non-final approval current_step = %d, want 2", got)
			}
			if got := text(first, "execution_status"); got != "none" {
				t.Fatalf("non-final approval execution_status = %q, want none", got)
			}
			if first["executed_at"] != nil {
				t.Fatalf("non-final approval executed_at = %v, want nil", first["executed_at"])
			}
			if got := len(stage4BArray(t, first, "actions")); got != 1 {
				t.Fatalf("non-final approval actions = %d, want 1", got)
			}
			stillPendingNote := admin.mustGet("/finance/credit-notes/"+noteID, http.StatusOK)
			if got := text(stillPendingNote, "remaining_amount"); got != "100.0000" {
				t.Fatalf("remaining_amount after non-final approval = %q, want 100.0000", got)
			}
			if refund := stage4B2AFindRefund(t, stillPendingNote, refundID); refund == nil || text(refund, "status") != "pending_approval" {
				t.Fatalf("refund after non-final approval = %v", refund)
			}
			if findVoucherBySource(admin, refundCode) != nil {
				t.Fatalf("non-final approval unexpectedly posted voucher for %s", refundCode)
			}
			if findItem(stage4BPending(t, approver), "document_id", refundID) == nil {
				t.Fatalf("step-two approver pending list missing refund %s", refundID)
			}

			final := stage4B2AApprove(t, approver, reqID, "step two")
			if got := text(final, "status"); got != "approved" {
				t.Fatalf("final approval status = %q, want approved", got)
			}
			if got := text(final, "execution_status"); got != "executed" {
				t.Fatalf("final approval execution_status = %q, want executed", got)
			}
			if got := text(final, "execution_error"); got != "" {
				t.Fatalf("final approval execution_error = %q, want empty", got)
			}
			if got := text(final, "executed_by"); got != approverID {
				t.Fatalf("final approval executed_by = %q, want %q", got, approverID)
			}
			if text(final, "executed_at") == "" {
				t.Fatal("final approval executed_at is empty")
			}
			stage4BExpectActions(t, final, map[int]stage4BExpectedAction{
				1: {action: "approve", actor: adminID},
				2: {action: "approve", actor: approverID},
			})

			note := admin.mustGet("/finance/credit-notes/"+noteID, http.StatusOK)
			if got := text(note, "remaining_amount"); got != "90.0000" {
				t.Fatalf("remaining_amount after final approval = %q, want 90.0000", got)
			}
			refund := stage4B2AFindRefund(t, note, refundID)
			if refund == nil || text(refund, "status") != "posted" || text(refund, "voucher_code") == "" {
				t.Fatalf("refund after final approval = %v", refund)
			}
			if vouchers := stage4B2AVouchersForSource(t, admin, refundCode); len(vouchers) != 1 {
				t.Fatalf("final approval refund vouchers = %d, want 1", len(vouchers))
			}

			deactivated := admin.mustPost("/system/approval-flows/"+twoStepID+"/active", map[string]any{"active": false}, http.StatusOK)
			if stage4BBool(t, deactivated, "active") {
				t.Fatal("two-step flow active after deactivation = true, want false")
			}
		})
	})

	// 4. Rejection marks the refund rejected without changing the note or GL.
	t.Run("reject marks refund rejected", func(t *testing.T) {
		noteID := createNote(t, "stage4b2a-reject")
		resp := stage4B2APendingRefund(t, demoAdmin, noteID, today, "10.00", "bank", "stage4b2a-reject-refund")
		refundID := text(resp, "refund_id")
		refundCode := text(resp, "refund_code")
		requests := stage4BRequests(t, admin, "credit_note_refund", refundID)
		if len(requests) != 1 {
			t.Fatalf("reject refund requests = %d, want 1", len(requests))
		}
		reqID := text(requests[0], "id")
		rejectedRequestID = reqID

		rejectPath := "/approvals/requests/" + reqID + "/reject"
		admin.expectError(http.MethodPost, rejectPath, map[string]any{"comment": "   "}, http.StatusBadRequest, "REASON_REQUIRED")
		pendingDetail := admin.mustGet("/approvals/requests/"+reqID, http.StatusOK)
		if got := text(pendingDetail, "status"); got != "pending" {
			t.Fatalf("request status after empty reject reason = %q, want pending", got)
		}

		rejected := admin.mustPost(rejectPath, map[string]any{"comment": "no"}, http.StatusOK)
		if got := text(rejected, "status"); got != "rejected" {
			t.Fatalf("rejected request status = %q, want rejected", got)
		}
		if got := text(rejected, "execution_status"); got != "executed" {
			t.Fatalf("rejected request execution_status = %q, want executed", got)
		}
		if got := text(rejected, "execution_error"); got != "" {
			t.Fatalf("rejected request execution_error = %q, want empty", got)
		}
		if got := text(rejected, "executed_by"); got != adminID {
			t.Fatalf("rejected request executed_by = %q, want %q", got, adminID)
		}
		if text(rejected, "executed_at") == "" {
			t.Fatal("rejected request executed_at is empty")
		}
		actions := stage4BArray(t, rejected, "actions")
		if len(actions) != 1 {
			t.Fatalf("rejected request actions = %d, want 1", len(actions))
		}
		action, _ := actions[0].(map[string]any)
		if got := text(action, "action"); got != "reject" {
			t.Fatalf("rejected request action = %q, want reject", got)
		}
		if got := text(action, "comment"); got != "no" {
			t.Fatalf("rejected request comment = %q, want no", got)
		}
		if got := text(action, "actor_id"); got != adminID {
			t.Fatalf("rejected request actor_id = %q, want %q", got, adminID)
		}

		note := admin.mustGet("/finance/credit-notes/"+noteID, http.StatusOK)
		if got := text(note, "refunded_amount"); got != "0.0000" {
			t.Fatalf("refunded_amount after rejection = %q, want 0.0000", got)
		}
		if got := text(note, "remaining_amount"); got != "100.0000" {
			t.Fatalf("remaining_amount after rejection = %q, want 100.0000", got)
		}
		if got := text(note, "status"); got != "open" {
			t.Fatalf("credit note status after rejection = %q, want open", got)
		}
		refunds := stage4B2AObjects(t, note, "refunds")
		if len(refunds) != 1 {
			t.Fatalf("refund rows after rejection = %d, want 1", len(refunds))
		}
		refund := stage4B2AFindRefund(t, note, refundID)
		if refund == nil {
			t.Fatalf("rejected refund %s not found", refundID)
		}
		if got := text(refund, "status"); got != "rejected" {
			t.Fatalf("rejected refund status = %q, want rejected", got)
		}
		if got := text(refund, "voucher_code"); got != "" {
			t.Fatalf("rejected refund voucher_code = %q, want empty", got)
		}
		if findVoucherBySource(admin, refundCode) != nil {
			t.Fatalf("rejected refund %s unexpectedly posted a voucher", refundCode)
		}
		if findItem(stage4BPending(t, admin), "document_id", refundID) != nil {
			t.Fatalf("rejected refund %s still appears in pending list", refundID)
		}
		admin.expectError(
			http.MethodPost, "/approvals/requests/"+reqID+"/approve",
			map[string]any{"comment": "late approve"}, http.StatusConflict, "INVALID_STATUS",
		)
	})

	// 4b. A stale request id cannot approve a newer pending refund for the same
	// document: generic actions must bind to the request id from the path.
	t.Run("stale request id cannot approve newer pending refund", func(t *testing.T) {
		if baseFlowID == "" {
			t.Fatal("base credit_note_refund flow missing")
		}
		noteID := createNote(t, "stage4b2a-stale-request-id")
		first := stage4B2APendingRefund(t, demoAdmin, noteID, today, "10.00", "bank", "stage4b2a-stale-first")
		firstRefundID := text(first, "refund_id")
		firstRefundCode := text(first, "refund_code")
		firstRequests := stage4BRequests(t, admin, "credit_note_refund", firstRefundID)
		if len(firstRequests) != 1 {
			t.Fatalf("stale first refund requests = %d, want 1", len(firstRequests))
		}
		oldRequestID := text(firstRequests[0], "id")
		if oldRequestID == "" {
			t.Fatal("stale old request id is empty")
		}
		if got := text(firstRequests[0], "flow_id"); got != baseFlowID {
			t.Fatalf("stale first request flow_id = %q, want %q", got, baseFlowID)
		}

		rejected := stage4B2AReject(t, admin, oldRequestID, "stale first reject")
		if got := text(rejected, "status"); got != "rejected" {
			t.Fatalf("old request status after reject = %q, want rejected", got)
		}
		if got := text(rejected, "execution_status"); got != "executed" {
			t.Fatalf("old request execution_status after reject = %q, want executed", got)
		}

		second := stage4B2APendingRefund(t, demoAdmin, noteID, today, "10.00", "bank", "stage4b2a-stale-second")
		secondRefundID := text(second, "refund_id")
		secondRefundCode := text(second, "refund_code")
		if secondRefundID == "" || secondRefundCode == "" || secondRefundID == firstRefundID {
			t.Fatalf("second stale refund id/code = %q/%q, want new distinct refund", secondRefundID, secondRefundCode)
		}
		secondRequests := stage4BRequests(t, admin, "credit_note_refund", secondRefundID)
		if len(secondRequests) != 1 {
			t.Fatalf("second stale refund requests = %d, want 1", len(secondRequests))
		}
		newRequestID := text(secondRequests[0], "id")
		if newRequestID == "" || newRequestID == oldRequestID {
			t.Fatalf("new request id = %q, want distinct from old %q", newRequestID, oldRequestID)
		}

		status, staleResp := admin.post("/approvals/requests/"+oldRequestID+"/approve", map[string]any{"comment": "stale approve"})
		if status != http.StatusConflict {
			t.Fatalf("stale approve status = %d, want 409; payload=%v", status, staleResp)
		}
		if staleResp.Code != "INVALID_STATUS" && staleResp.Code != "ALREADY_ACTED" {
			t.Fatalf("stale approve code = %q, want INVALID_STATUS or ALREADY_ACTED", staleResp.Code)
		}

		newRequest := admin.mustGet("/approvals/requests/"+newRequestID, http.StatusOK)
		if got := text(newRequest, "status"); got != "pending" {
			t.Fatalf("new request status after stale approve = %q, want pending", got)
		}
		if got := len(stage4BArray(t, newRequest, "actions")); got != 0 {
			t.Fatalf("new request actions after stale approve = %d, want 0", got)
		}
		if got := text(newRequest, "execution_status"); got != "none" {
			t.Fatalf("new request execution_status after stale approve = %q, want none", got)
		}
		oldRequest := admin.mustGet("/approvals/requests/"+oldRequestID, http.StatusOK)
		if got := text(oldRequest, "status"); got != "rejected" {
			t.Fatalf("old request status after stale approve = %q, want rejected", got)
		}
		if got := len(stage4BArray(t, oldRequest, "actions")); got != 1 {
			t.Fatalf("old request actions after stale approve = %d, want 1 reject only", got)
		}

		noteBefore := admin.mustGet("/finance/credit-notes/"+noteID, http.StatusOK)
		if got := text(noteBefore, "refunded_amount"); got != "0.0000" {
			t.Fatalf("refunded_amount after stale approve = %q, want 0.0000", got)
		}
		if got := text(noteBefore, "remaining_amount"); got != "100.0000" {
			t.Fatalf("remaining_amount after stale approve = %q, want 100.0000", got)
		}
		firstRefund := stage4B2AFindRefund(t, noteBefore, firstRefundID)
		if firstRefund == nil || text(firstRefund, "status") != "rejected" || text(firstRefund, "voucher_code") != "" {
			t.Fatalf("first refund after stale approve = %v", firstRefund)
		}
		secondRefund := stage4B2AFindRefund(t, noteBefore, secondRefundID)
		if secondRefund == nil || text(secondRefund, "status") != "pending_approval" || text(secondRefund, "voucher_code") != "" {
			t.Fatalf("second refund after stale approve = %v", secondRefund)
		}
		if findVoucherBySource(admin, firstRefundCode) != nil {
			t.Fatalf("first rejected refund %s unexpectedly posted a voucher", firstRefundCode)
		}
		if findVoucherBySource(admin, secondRefundCode) != nil {
			t.Fatalf("second pending refund %s unexpectedly posted a voucher", secondRefundCode)
		}

		approved := stage4B2AApprove(t, admin, newRequestID, "new request approved")
		if got := text(approved, "status"); got != "approved" {
			t.Fatalf("new request status after approve = %q, want approved", got)
		}
		if got := text(approved, "execution_status"); got != "executed" {
			t.Fatalf("new request execution_status after approve = %q, want executed", got)
		}
		noteAfter := admin.mustGet("/finance/credit-notes/"+noteID, http.StatusOK)
		if got := text(noteAfter, "refunded_amount"); got != "10.0000" {
			t.Fatalf("refunded_amount after new approve = %q, want 10.0000", got)
		}
		if got := text(noteAfter, "remaining_amount"); got != "90.0000" {
			t.Fatalf("remaining_amount after new approve = %q, want 90.0000", got)
		}
		posted := stage4B2AFindRefund(t, noteAfter, secondRefundID)
		if posted == nil || text(posted, "status") != "posted" || text(posted, "voucher_code") == "" {
			t.Fatalf("second refund after new approve = %v", posted)
		}
		if vouchers := stage4B2AVouchersForSource(t, admin, secondRefundCode); len(vouchers) != 1 {
			t.Fatalf("second refund vouchers = %d, want 1", len(vouchers))
		}
		if findVoucherBySource(admin, firstRefundCode) != nil {
			t.Fatalf("first rejected refund %s posted a voucher after new approve", firstRefundCode)
		}
	})

	// 5. Self approval is blocked: a sole self-user step fails at request start
	// (APPROVAL_NO_APPROVER); a mixed flow allows starting after skipping the
	// requester's step, but the requester still gets SELF_APPROVAL when trying
	// the generic approve action.
	t.Run("self approval blocked", func(t *testing.T) {
		sole := createFlow(
			t, "stage4b2a-refund-self-sole-1500", "credit_note_refund", "always", "0", 1500,
			[]map[string]any{stage4BUserStep(1, "Stage 4B2A demo_admin self step", demoAdminID)},
		)
		soleID := text(sole, "id")
		noteID := createNote(t, "stage4b2a-self")

		demoAdmin.expectError(
			http.MethodPost, "/finance/credit-notes/"+noteID+"/refunds",
			map[string]any{
				"refund_date": today,
				"amount":      "5.00",
				"method":      "bank",
				"reference":   "stage4b2a-self-sole",
			},
			http.StatusConflict, "APPROVAL_NO_APPROVER",
		)
		note := admin.mustGet("/finance/credit-notes/"+noteID, http.StatusOK)
		if got := text(note, "remaining_amount"); got != "100.0000" {
			t.Fatalf("remaining_amount after sole self flow = %q, want 100.0000", got)
		}
		if got := len(stage4B2AObjects(t, note, "refunds")); got != 0 {
			t.Fatalf("refund rows after sole self flow = %d, want 0 (cancelled hidden)", got)
		}
		for _, item := range stage4BPending(t, admin) {
			if text(item, "document_type") == "credit_note_refund" {
				t.Fatalf("sole self flow unexpectedly created pending refund request: %v", item)
			}
		}
		deactivated := admin.mustPost("/system/approval-flows/"+soleID+"/active", map[string]any{"active": false}, http.StatusOK)
		if stage4BBool(t, deactivated, "active") {
			t.Fatal("sole self flow active after deactivation = true, want false")
		}

		twoStep := createFlow(
			t, "stage4b2a-refund-self-two-1600", "credit_note_refund", "always", "0", 1600,
			[]map[string]any{
				stage4BUserStep(1, "Stage 4B2A self flow admin step", adminID),
				stage4BUserStep(2, "Stage 4B2A requester skipped step", demoAdminID),
			},
		)
		twoStepID := text(twoStep, "id")
		defer func() {
			_, _ = admin.post("/system/approval-flows/"+twoStepID+"/active", map[string]any{"active": false})
		}()

		resp := stage4B2APendingRefund(t, demoAdmin, noteID, today, "5.00", "bank", "stage4b2a-self-two")
		refundID := text(resp, "refund_id")
		refundCode := text(resp, "refund_code")
		requests := stage4BRequests(t, admin, "credit_note_refund", refundID)
		if len(requests) != 1 {
			t.Fatalf("self two-step refund requests = %d, want 1", len(requests))
		}
		reqID := text(requests[0], "id")
		if got := text(requests[0], "flow_id"); got != twoStepID {
			t.Fatalf("self two-step request flow_id = %q, want %q", got, twoStepID)
		}
		if got := stage4BInt(t, requests[0], "current_step"); got != 1 {
			t.Fatalf("self two-step request current_step = %d, want 1", got)
		}
		stage4BExpectActions(t, requests[0], map[int]stage4BExpectedAction{
			2: {action: "skip", actor: demoAdminID},
		})

		demoAdmin.expectError(
			http.MethodPost, "/approvals/requests/"+reqID+"/approve",
			map[string]any{"comment": "self approve"}, http.StatusForbidden, "SELF_APPROVAL",
		)
		note = admin.mustGet("/finance/credit-notes/"+noteID, http.StatusOK)
		if got := text(note, "remaining_amount"); got != "100.0000" {
			t.Fatalf("remaining_amount after self approval attempt = %q, want 100.0000", got)
		}
		if refund := stage4B2AFindRefund(t, note, refundID); refund == nil || text(refund, "status") != "pending_approval" {
			t.Fatalf("refund after self approval attempt = %v", refund)
		}
		if findVoucherBySource(admin, refundCode) != nil {
			t.Fatalf("self approval attempt unexpectedly posted voucher for %s", refundCode)
		}

		approved := stage4B2AApprove(t, admin, reqID, "admin self-flow approval")
		if got := text(approved, "status"); got != "approved" {
			t.Fatalf("self two-step final status = %q, want approved", got)
		}
		if got := text(approved, "execution_status"); got != "executed" {
			t.Fatalf("self two-step execution_status = %q, want executed", got)
		}
		if got := text(approved, "executed_by"); got != adminID {
			t.Fatalf("self two-step executed_by = %q, want %q", got, adminID)
		}
		stage4BExpectActions(t, approved, map[int]stage4BExpectedAction{
			1: {action: "approve", actor: adminID},
			2: {action: "skip", actor: demoAdminID},
		})
		note = admin.mustGet("/finance/credit-notes/"+noteID, http.StatusOK)
		if got := text(note, "refunded_amount"); got != "5.0000" {
			t.Fatalf("refunded_amount after self two-step approval = %q, want 5.0000", got)
		}
		if got := text(note, "remaining_amount"); got != "95.0000" {
			t.Fatalf("remaining_amount after self two-step approval = %q, want 95.0000", got)
		}
		refund := stage4B2AFindRefund(t, note, refundID)
		if refund == nil || text(refund, "status") != "posted" || text(refund, "voucher_code") == "" {
			t.Fatalf("refund after self two-step approval = %v", refund)
		}
		voucher := findVoucherBySource(admin, refundCode)
		if voucher == nil {
			t.Fatalf("self two-step refund voucher for %s not found", refundCode)
		}
		voucherDetail := admin.mustGet("/finance/vouchers/"+text(voucher, "id"), http.StatusOK)
		lines, _ := voucherDetail["lines"].([]any)
		assertVoucherBalanced(t, lines)
		if got := number(t, findLineByAccount(t, lines, "1122"), "debit"); !nearlyEqual(got, 5) {
			t.Fatalf("self two-step refund AR debit = %v, want 5", got)
		}
		if got := number(t, findLineByAccount(t, lines, "1002"), "credit"); !nearlyEqual(got, 5) {
			t.Fatalf("self two-step refund bank credit = %v, want 5", got)
		}
		deactivated = admin.mustPost("/system/approval-flows/"+twoStepID+"/active", map[string]any{"active": false}, http.StatusOK)
		if stage4BBool(t, deactivated, "active") {
			t.Fatal("self two-step flow active after deactivation = true, want false")
		}
	})

	// 6. One pending refund per credit note; after rejection the note can request
	// another refund.
	t.Run("duplicate pending refund rejected", func(t *testing.T) {
		noteID := createNote(t, "stage4b2a-duplicate")
		first := stage4B2APendingRefund(t, demoAdmin, noteID, today, "10.00", "bank", "stage4b2a-duplicate-first")
		refundID := text(first, "refund_id")
		refundCode := text(first, "refund_code")
		requests := stage4BRequests(t, admin, "credit_note_refund", refundID)
		if len(requests) != 1 {
			t.Fatalf("duplicate first requests = %d, want 1", len(requests))
		}
		reqID := text(requests[0], "id")

		admin.expectError(
			http.MethodPost, "/finance/credit-notes/"+noteID+"/refunds",
			map[string]any{
				"refund_date": today,
				"amount":      "5.00",
				"method":      "bank",
				"reference":   "stage4b2a-duplicate-second",
			},
			http.StatusConflict, "REFUND_APPROVAL_PENDING",
		)
		note := admin.mustGet("/finance/credit-notes/"+noteID, http.StatusOK)
		if got := text(note, "remaining_amount"); got != "100.0000" {
			t.Fatalf("remaining_amount after duplicate pending = %q, want 100.0000", got)
		}
		refunds := stage4B2AObjects(t, note, "refunds")
		if len(refunds) != 1 {
			t.Fatalf("refund rows after duplicate pending = %d, want 1", len(refunds))
		}
		if text(refunds[0], "status") != "pending_approval" {
			t.Fatalf("first refund status after duplicate pending = %q, want pending_approval", text(refunds[0], "status"))
		}
		if findVoucherBySource(admin, refundCode) != nil {
			t.Fatalf("pending refund %s unexpectedly posted a voucher", refundCode)
		}

		rejected := stage4B2AReject(t, admin, reqID, "replace pending refund")
		if got := text(rejected, "status"); got != "rejected" {
			t.Fatalf("first refund request status after reject = %q, want rejected", got)
		}
		if got := text(rejected, "execution_status"); got != "executed" {
			t.Fatalf("first refund reject execution_status = %q, want executed", got)
		}

		second := stage4B2APendingRefund(t, demoAdmin, noteID, today, "10.00", "bank", "stage4b2a-duplicate-third")
		secondRefundID := text(second, "refund_id")
		secondCode := text(second, "refund_code")
		if secondRefundID == "" || secondRefundID == refundID {
			t.Fatalf("second refund id = %q, want new id distinct from %q", secondRefundID, refundID)
		}
		secondRequests := stage4BRequests(t, admin, "credit_note_refund", secondRefundID)
		if len(secondRequests) != 1 {
			t.Fatalf("second refund requests = %d, want 1", len(secondRequests))
		}
		secondReqID := text(secondRequests[0], "id")
		approved := stage4B2AApprove(t, admin, secondReqID, "approved after reject")
		if got := text(approved, "status"); got != "approved" {
			t.Fatalf("second refund request status = %q, want approved", got)
		}
		if got := text(approved, "execution_status"); got != "executed" {
			t.Fatalf("second refund execution_status = %q, want executed", got)
		}

		note = admin.mustGet("/finance/credit-notes/"+noteID, http.StatusOK)
		if got := text(note, "refunded_amount"); got != "10.0000" {
			t.Fatalf("refunded_amount after second refund = %q, want 10.0000", got)
		}
		if got := text(note, "remaining_amount"); got != "90.0000" {
			t.Fatalf("remaining_amount after second refund = %q, want 90.0000", got)
		}
		if got := len(stage4B2AObjects(t, note, "refunds")); got != 2 {
			t.Fatalf("refund rows after reject and second refund = %d, want 2", got)
		}
		rejectedRefund := stage4B2AFindRefund(t, note, refundID)
		if rejectedRefund == nil || text(rejectedRefund, "status") != "rejected" || text(rejectedRefund, "voucher_code") != "" {
			t.Fatalf("first rejected refund = %v", rejectedRefund)
		}
		postedRefund := stage4B2AFindRefund(t, note, secondRefundID)
		if postedRefund == nil || text(postedRefund, "status") != "posted" || text(postedRefund, "voucher_code") == "" {
			t.Fatalf("second posted refund = %v", postedRefund)
		}
		if findVoucherBySource(admin, refundCode) != nil {
			t.Fatalf("rejected refund %s unexpectedly posted a voucher", refundCode)
		}
		if vouchers := stage4B2AVouchersForSource(t, admin, secondCode); len(vouchers) != 1 {
			t.Fatalf("second refund vouchers = %d, want 1", len(vouchers))
		}
		voucherDetail := admin.mustGet("/finance/vouchers/"+text(findVoucherBySource(admin, secondCode), "id"), http.StatusOK)
		lines, _ := voucherDetail["lines"].([]any)
		assertVoucherBalanced(t, lines)
		if got := number(t, findLineByAccount(t, lines, "1122"), "debit"); !nearlyEqual(got, 10) {
			t.Fatalf("second refund AR debit = %v, want 10", got)
		}
		if got := number(t, findLineByAccount(t, lines, "1002"), "credit"); !nearlyEqual(got, 10) {
			t.Fatalf("second refund bank credit = %v, want 10", got)
		}
	})

	// 7. Approval while the GL period is closed records execution failure with
	// no balance or voucher side effects; after reopening, /execute retries once.
	t.Run("execution failure can be retried", func(t *testing.T) {
		noteID := createNote(t, "stage4b2a-retry")
		resp := stage4B2APendingRefund(t, demoAdmin, noteID, today, "10.00", "bank", "stage4b2a-retry-refund")
		refundID := text(resp, "refund_id")
		refundCode := text(resp, "refund_code")
		requests := stage4BRequests(t, admin, "credit_note_refund", refundID)
		if len(requests) != 1 {
			t.Fatalf("retry refund requests = %d, want 1", len(requests))
		}
		reqID := text(requests[0], "id")
		retryRequestID = reqID

		period := stage4B2APeriod(t, admin, year, month)
		if period == nil {
			t.Fatalf("current period %04d-%02d not found", year, month)
		}
		periodID := text(period, "id")
		if text(period, "status") == "closed" {
			admin.mustPost("/finance/periods/"+periodID+"/reopen", nil, http.StatusOK)
		}
		admin.mustPost("/finance/periods/"+periodID+"/close", nil, http.StatusOK)
		reopened := false
		defer func() {
			if !reopened {
				_, _ = admin.post("/finance/periods/"+periodID+"/reopen", nil)
			}
		}()

		failed := stage4B2AApprove(t, admin, reqID, "approve while period closed")
		if got := text(failed, "status"); got != "approved" {
			t.Fatalf("failed-execution request status = %q, want approved", got)
		}
		if got := text(failed, "execution_status"); got != "failed" {
			t.Fatalf("failed-execution execution_status = %q, want failed", got)
		}
		execErr := text(failed, "execution_error")
		if execErr == "" {
			t.Fatal("failed-execution execution_error is empty")
		}
		if !strings.Contains(strings.ToLower(execErr), "period") {
			t.Fatalf("failed-execution execution_error = %q, want period-closed detail", execErr)
		}
		if failed["executed_at"] != nil {
			t.Fatalf("failed-execution executed_at = %v, want nil", failed["executed_at"])
		}
		if got := text(failed, "executed_by"); got != "" {
			t.Fatalf("failed-execution executed_by = %q, want empty", got)
		}

		detail := admin.mustGet("/approvals/requests/"+reqID, http.StatusOK)
		if got := text(detail, "status"); got != "approved" {
			t.Fatalf("failed request detail status = %q, want approved", got)
		}
		if got := text(detail, "execution_status"); got != "failed" {
			t.Fatalf("failed request detail execution_status = %q, want failed", got)
		}
		if got := text(detail, "execution_error"); got != execErr {
			t.Fatalf("failed request detail execution_error = %q, want %q", got, execErr)
		}
		if detail["executed_at"] != nil {
			t.Fatalf("failed request detail executed_at = %v, want nil", detail["executed_at"])
		}
		listed := stage4BRequests(t, admin, "credit_note_refund", refundID)
		if len(listed) != 1 || text(listed[0], "execution_status") != "failed" {
			t.Fatalf("failed request list = %v, want one failed request", listed)
		}

		note := admin.mustGet("/finance/credit-notes/"+noteID, http.StatusOK)
		if got := text(note, "refunded_amount"); got != "0.0000" {
			t.Fatalf("refunded_amount while execution failed = %q, want 0.0000", got)
		}
		if got := text(note, "remaining_amount"); got != "100.0000" {
			t.Fatalf("remaining_amount while execution failed = %q, want 100.0000", got)
		}
		if got := text(note, "status"); got != "open" {
			t.Fatalf("credit note status while execution failed = %q, want open", got)
		}
		refund := stage4B2AFindRefund(t, note, refundID)
		if refund == nil || text(refund, "status") != "pending_approval" || text(refund, "voucher_code") != "" {
			t.Fatalf("refund while execution failed = %v", refund)
		}
		if findVoucherBySource(admin, refundCode) != nil {
			t.Fatalf("failed execution unexpectedly posted voucher for %s", refundCode)
		}

		admin.mustPost("/finance/periods/"+periodID+"/reopen", nil, http.StatusOK)
		reopened = true

		retried := stage4B2AExecute(t, admin, reqID)
		if got := text(retried, "status"); got != "approved" {
			t.Fatalf("retry status = %q, want approved", got)
		}
		if got := text(retried, "execution_status"); got != "executed" {
			t.Fatalf("retry execution_status = %q, want executed", got)
		}
		if got := text(retried, "execution_error"); got != "" {
			t.Fatalf("retry execution_error = %q, want empty", got)
		}
		if got := text(retried, "executed_by"); got != adminID {
			t.Fatalf("retry executed_by = %q, want %q", got, adminID)
		}
		retriedAt := text(retried, "executed_at")
		if retriedAt == "" {
			t.Fatal("retry executed_at is empty")
		}

		note = admin.mustGet("/finance/credit-notes/"+noteID, http.StatusOK)
		if got := text(note, "refunded_amount"); got != "10.0000" {
			t.Fatalf("refunded_amount after retry = %q, want 10.0000", got)
		}
		if got := text(note, "remaining_amount"); got != "90.0000" {
			t.Fatalf("remaining_amount after retry = %q, want 90.0000", got)
		}
		if got := text(note, "status"); got != "open" {
			t.Fatalf("credit note status after retry = %q, want open", got)
		}
		refund = stage4B2AFindRefund(t, note, refundID)
		if refund == nil || text(refund, "status") != "posted" || text(refund, "voucher_code") == "" {
			t.Fatalf("refund after retry = %v", refund)
		}
		vouchers := stage4B2AVouchersForSource(t, admin, refundCode)
		if len(vouchers) != 1 {
			t.Fatalf("retry refund vouchers = %d, want 1", len(vouchers))
		}
		voucherDetail := admin.mustGet("/finance/vouchers/"+text(vouchers[0], "id"), http.StatusOK)
		lines, _ := voucherDetail["lines"].([]any)
		assertVoucherBalanced(t, lines)
		if got := number(t, findLineByAccount(t, lines, "1122"), "debit"); !nearlyEqual(got, 10) {
			t.Fatalf("retry refund AR debit = %v, want 10", got)
		}
		if got := number(t, findLineByAccount(t, lines, "1002"), "credit"); !nearlyEqual(got, 10) {
			t.Fatalf("retry refund bank credit = %v, want 10", got)
		}

		again := stage4B2AExecute(t, admin, reqID)
		if got := text(again, "status"); got != "approved" {
			t.Fatalf("second execute status = %q, want approved", got)
		}
		if got := text(again, "execution_status"); got != "executed" {
			t.Fatalf("second execute execution_status = %q, want executed", got)
		}
		if got := text(again, "executed_at"); got != retriedAt {
			t.Fatalf("second execute executed_at = %q, want unchanged %q", got, retriedAt)
		}
		note = admin.mustGet("/finance/credit-notes/"+noteID, http.StatusOK)
		if got := text(note, "refunded_amount"); got != "10.0000" {
			t.Fatalf("refunded_amount after second execute = %q, want 10.0000", got)
		}
		if got := text(note, "remaining_amount"); got != "90.0000" {
			t.Fatalf("remaining_amount after second execute = %q, want 90.0000", got)
		}
		if got := len(stage4B2AObjects(t, note, "refunds")); got != 1 {
			t.Fatalf("refund rows after second execute = %d, want 1", got)
		}
		if got := len(stage4B2AVouchersForSource(t, admin, refundCode)); got != 1 {
			t.Fatalf("refund vouchers after second execute = %d, want 1", got)
		}
	})

	// 8. Order requests use their dedicated endpoints; generic approval actions
	// refuse document types without a registered executor.
	t.Run("generic action refuses order requests", func(t *testing.T) {
		flow := createFlow(
			t, "stage4b2a-sales-order-2000", "sales_order", "always", "0", 2000,
			[]map[string]any{stage4BUserStep(1, "Stage 4B2A order approver", adminID)},
		)
		flowID := text(flow, "id")
		defer func() {
			_, _ = admin.post("/system/approval-flows/"+flowID+"/active", map[string]any{"active": false})
		}()

		order := stage4BCreateSalesOrder(t, demoAdmin, customerID, warehouseID, materialID, vat0ID, "10.00")
		orderID := text(order, "id")
		submitted := demoAdmin.mustPost("/sales/orders/"+orderID+"/submit", nil, http.StatusOK)
		if !stage4BBool(t, submitted, "approval_pending") {
			t.Fatal("order submit approval_pending = false, want true")
		}
		request := stage4BRequestForDocument(t, admin, "sales_order", orderID)
		if request == nil {
			t.Fatal("sales order approval request not found")
		}
		reqID := text(request, "id")
		if got := text(request, "status"); got != "pending" {
			t.Fatalf("sales order request status = %q, want pending", got)
		}

		admin.expectError(
			http.MethodPost, "/approvals/requests/"+reqID+"/approve",
			map[string]any{"comment": "ok"}, http.StatusBadRequest, "APPROVAL_EXECUTOR_NOT_FOUND",
		)
		admin.expectError(
			http.MethodPost, "/approvals/requests/"+reqID+"/reject",
			map[string]any{"comment": "no"}, http.StatusBadRequest, "APPROVAL_EXECUTOR_NOT_FOUND",
		)
		admin.expectError(
			http.MethodPost, "/approvals/requests/"+reqID+"/execute",
			nil, http.StatusBadRequest, "APPROVAL_EXECUTOR_NOT_FOUND",
		)
		still := admin.mustGet("/approvals/requests/"+reqID, http.StatusOK)
		if got := text(still, "status"); got != "pending" {
			t.Fatalf("sales order request after generic actions = %q, want pending", got)
		}
		if got := len(stage4BArray(t, still, "actions")); got != 0 {
			t.Fatalf("sales order request actions after generic actions = %d, want 0", got)
		}
		if got := text(still, "execution_status"); got != "none" {
			t.Fatalf("sales order request execution_status = %q, want none", got)
		}
		if got := text(admin.mustGet("/sales/orders/"+orderID, http.StatusOK), "status"); got != "submitted" {
			t.Fatalf("sales order status after generic actions = %q, want submitted", got)
		}

		demoAdmin.mustPost("/sales/orders/"+orderID+"/cancel", nil, http.StatusOK)
		if got := text(admin.mustGet("/sales/orders/"+orderID, http.StatusOK), "status"); got != "cancelled" {
			t.Fatalf("sales order status after cancel = %q, want cancelled", got)
		}
		if findItem(stage4BPending(t, admin), "document_id", orderID) != nil {
			t.Fatalf("cancelled sales order %s still appears in pending list", orderID)
		}
		deactivated := admin.mustPost("/system/approval-flows/"+flowID+"/active", map[string]any{"active": false}, http.StatusOK)
		if stage4BBool(t, deactivated, "active") {
			t.Fatal("sales order flow active after deactivation = true, want false")
		}
	})

	// 9. Permissions: demo_dept cannot act on approvals, read approval config,
	// or refund credit notes; admin retains full access.
	t.Run("permissions", func(t *testing.T) {
		noteID := createNote(t, "stage4b2a-perm")
		demoDept.expectError(
			http.MethodPost, "/finance/credit-notes/"+noteID+"/refunds",
			map[string]any{
				"refund_date": today,
				"amount":      "10.00",
				"method":      "bank",
				"reference":   "stage4b2a-perm-denied",
			},
			http.StatusForbidden, "FORBIDDEN",
		)
		if pendingRequestID == "" {
			t.Fatal("pending request id state missing for permission checks")
		}
		demoDept.expectError(
			http.MethodPost, "/approvals/requests/"+pendingRequestID+"/approve",
			map[string]any{"comment": "denied"}, http.StatusForbidden, "FORBIDDEN",
		)
		demoDept.expectError(
			http.MethodPost, "/approvals/requests/"+pendingRequestID+"/reject",
			map[string]any{"comment": "denied"}, http.StatusForbidden, "FORBIDDEN",
		)
		demoDept.expectError(
			http.MethodPost, "/approvals/requests/"+pendingRequestID+"/execute",
			nil, http.StatusForbidden, "FORBIDDEN",
		)
		demoDept.expectError(http.MethodGet, "/system/approval-flows", nil, http.StatusForbidden, "FORBIDDEN")
		demoDept.expectError(http.MethodGet, "/approvals/pending", nil, http.StatusForbidden, "FORBIDDEN")
		demoDept.expectError(http.MethodGet, "/approvals/requests", nil, http.StatusForbidden, "FORBIDDEN")

		flows := listItems(admin, "/system/approval-flows?document_type=credit_note_refund&page_size=100", http.StatusOK)
		if len(flows) == 0 {
			t.Fatal("admin credit_note_refund flow list is empty")
		}
		note := admin.mustGet("/finance/credit-notes/"+noteID, http.StatusOK)
		if got := text(note, "remaining_amount"); got != "100.0000" {
			t.Fatalf("remaining_amount after denied refund = %q, want 100.0000", got)
		}
		if got := len(stage4B2AObjects(t, note, "refunds")); got != 0 {
			t.Fatalf("refund rows after denied refund = %d, want 0", got)
		}
	})

	// 10. The Idempotency-Key middleware caches the 202 pending response and
	// prevents duplicate pending refunds/requests on retry.
	t.Run("idempotency", func(t *testing.T) {
		noteID := createNote(t, "stage4b2a-idem")
		path := "/finance/credit-notes/" + noteID + "/refunds"
		body := map[string]any{
			"refund_date": today,
			"amount":      "5.00",
			"method":      "bank",
			"reference":   "stage4b2a-idem-refund",
			"remark":      "idempotent refund request",
		}
		key := stage4BUnique("stage4b2a-idem-key")
		headers := map[string]string{"Idempotency-Key": key}

		status, first := demoAdmin.postWithHeaders(path, body, headers)
		if status != http.StatusAccepted || first.Code != "OK" {
			t.Fatalf("first idempotent refund status/code = %d/%q, want 202/OK, payload = %v", status, first.Code, first)
		}
		refundID := text(first.Data, "refund_id")
		refundCode := text(first.Data, "refund_code")
		if refundID == "" || refundCode == "" || text(first.Data, "status") != "pending_approval" {
			t.Fatalf("first idempotent refund payload = %v", first.Data)
		}

		status, replay := demoAdmin.postWithHeaders(path, body, headers)
		if status != http.StatusAccepted || replay.Code != "OK" {
			t.Fatalf("replayed idempotent refund status/code = %d/%q, want 202/OK, payload = %v", status, replay.Code, replay)
		}
		if got := text(replay.Data, "refund_id"); got != refundID {
			t.Fatalf("replayed refund_id = %q, want %q", got, refundID)
		}
		if got := text(replay.Data, "refund_code"); got != refundCode {
			t.Fatalf("replayed refund_code = %q, want %q", got, refundCode)
		}
		if got := text(replay.Data, "status"); got != "pending_approval" {
			t.Fatalf("replayed refund status = %q, want pending_approval", got)
		}
		if !stage4BBool(t, replay.Data, "approval_pending") {
			t.Fatal("replayed refund approval_pending = false, want true")
		}

		note := admin.mustGet("/finance/credit-notes/"+noteID, http.StatusOK)
		refunds := stage4B2AObjects(t, note, "refunds")
		if len(refunds) != 1 {
			t.Fatalf("refund rows after idempotent replay = %d, want 1", len(refunds))
		}
		if got := text(refunds[0], "id"); got != refundID {
			t.Fatalf("only refund row id = %q, want %q", got, refundID)
		}
		if got := text(refunds[0], "status"); got != "pending_approval" {
			t.Fatalf("only refund row status = %q, want pending_approval", got)
		}
		if got := text(note, "remaining_amount"); got != "100.0000" {
			t.Fatalf("remaining_amount after idempotent replay = %q, want 100.0000", got)
		}
		if findVoucherBySource(admin, refundCode) != nil {
			t.Fatalf("idempotent pending refund %s unexpectedly posted a voucher", refundCode)
		}
		requests := stage4BRequests(t, admin, "credit_note_refund", refundID)
		if len(requests) != 1 {
			t.Fatalf("approval requests after idempotent replay = %d, want 1", len(requests))
		}
		if got := text(requests[0], "status"); got != "pending" {
			t.Fatalf("idempotent request status = %q, want pending", got)
		}

		rejected := stage4B2AReject(t, admin, text(requests[0], "id"), "idempotency cleanup")
		if got := text(rejected, "status"); got != "rejected" {
			t.Fatalf("idempotency cleanup request status = %q, want rejected", got)
		}
		if got := text(rejected, "execution_status"); got != "executed" {
			t.Fatalf("idempotency cleanup execution_status = %q, want executed", got)
		}
		note = admin.mustGet("/finance/credit-notes/"+noteID, http.StatusOK)
		refund := stage4B2AFindRefund(t, note, refundID)
		if refund == nil || text(refund, "status") != "rejected" || text(refund, "voucher_code") != "" {
			t.Fatalf("idempotency cleanup refund = %v", refund)
		}
		if findVoucherBySource(admin, refundCode) != nil {
			t.Fatalf("idempotency cleanup refund %s unexpectedly posted a voucher", refundCode)
		}
	})

	// 11. Request detail/list execution fields, arrays, stage outcomes and audit
	// rows remain consistent.
	t.Run("execution fields and list contract", func(t *testing.T) {
		if pendingRequestID == "" || pendingRefundID == "" || rejectedRequestID == "" || retryRequestID == "" {
			t.Fatal("request state from earlier subtests missing")
		}

		detail := admin.mustGet("/approvals/requests/"+pendingRequestID, http.StatusOK)
		if got := text(detail, "document_type"); got != "credit_note_refund" {
			t.Fatalf("request detail document_type = %q, want credit_note_refund", got)
		}
		if got := text(detail, "status"); got != "approved" {
			t.Fatalf("request detail status = %q, want approved", got)
		}
		if got := text(detail, "execution_status"); got != "executed" {
			t.Fatalf("request detail execution_status = %q, want executed", got)
		}
		if got := text(detail, "execution_error"); got != "" {
			t.Fatalf("request detail execution_error = %q, want empty", got)
		}
		if text(detail, "executed_at") == "" {
			t.Fatal("request detail executed_at is empty")
		}
		if got := text(detail, "executed_by"); got != adminID {
			t.Fatalf("request detail executed_by = %q, want %q", got, adminID)
		}
		if got := text(detail, "amount"); got != "10.0000" {
			t.Fatalf("request detail amount = %q, want 10.0000", got)
		}
		if got := text(detail, "base_amount"); got != "10.0000" {
			t.Fatalf("request detail base_amount = %q, want 10.0000", got)
		}
		if got := text(detail, "currency"); got != "CNY" {
			t.Fatalf("request detail currency = %q, want CNY", got)
		}
		if got := len(stage4BArray(t, detail, "steps")); got != 1 {
			t.Fatalf("request detail steps = %d, want 1", got)
		}
		actions := stage4BArray(t, detail, "actions")
		if len(actions) != 1 {
			t.Fatalf("request detail actions = %d, want 1", len(actions))
		}
		action, _ := actions[0].(map[string]any)
		if got := text(action, "action"); got != "approve" {
			t.Fatalf("request detail action = %q, want approve", got)
		}

		listed := stage4BRequests(t, admin, "credit_note_refund", pendingRefundID)
		if len(listed) != 1 {
			t.Fatalf("request list rows = %d, want 1", len(listed))
		}
		row := listed[0]
		if got := text(row, "status"); got != "approved" {
			t.Fatalf("request list status = %q, want approved", got)
		}
		if got := text(row, "execution_status"); got != "executed" {
			t.Fatalf("request list execution_status = %q, want executed", got)
		}
		if got := text(row, "execution_error"); got != "" {
			t.Fatalf("request list execution_error = %q, want empty", got)
		}
		if text(row, "executed_at") == "" {
			t.Fatal("request list executed_at is empty")
		}
		if got := text(row, "executed_by"); got != adminID {
			t.Fatalf("request list executed_by = %q, want %q", got, adminID)
		}
		if got := len(stage4BArray(t, row, "steps")); got != 1 {
			t.Fatalf("request list steps = %d, want 1", got)
		}
		if got := len(stage4BArray(t, row, "actions")); got != 1 {
			t.Fatalf("request list actions = %d, want 1", got)
		}

		filtered := listItems(admin, "/approvals/requests?document_type=credit_note_refund&status=approved&page_size=200", http.StatusOK)
		if findByID(filtered, pendingRequestID) == nil {
			t.Fatalf("approved filter list missing request %s", pendingRequestID)
		}
		for _, item := range filtered {
			if got := text(item, "document_type"); got != "credit_note_refund" {
				t.Fatalf("approved filter document_type = %q, want credit_note_refund", got)
			}
			for _, key := range []string{"execution_status", "execution_error", "executed_at", "executed_by"} {
				if _, ok := item[key]; !ok {
					t.Fatalf("approved filter item %s missing field %s: %v", text(item, "id"), key, item)
				}
			}
			stage4BArray(t, item, "steps")
			stage4BArray(t, item, "actions")
		}

		rejectedDetail := admin.mustGet("/approvals/requests/"+rejectedRequestID, http.StatusOK)
		if got := text(rejectedDetail, "status"); got != "rejected" {
			t.Fatalf("rejected request detail status = %q, want rejected", got)
		}
		if got := text(rejectedDetail, "execution_status"); got != "executed" {
			t.Fatalf("rejected request detail execution_status = %q, want executed", got)
		}
		if got := text(rejectedDetail, "executed_by"); got != adminID {
			t.Fatalf("rejected request detail executed_by = %q, want %q", got, adminID)
		}
		if text(rejectedDetail, "executed_at") == "" {
			t.Fatal("rejected request detail executed_at is empty")
		}
		rejectedActions := stage4BArray(t, rejectedDetail, "actions")
		if len(rejectedActions) != 1 {
			t.Fatalf("rejected request detail actions = %d, want 1", len(rejectedActions))
		}
		rejectedAction, _ := rejectedActions[0].(map[string]any)
		if got := text(rejectedAction, "action"); got != "reject" {
			t.Fatalf("rejected request detail action = %q, want reject", got)
		}

		retryDetail := admin.mustGet("/approvals/requests/"+retryRequestID, http.StatusOK)
		if got := text(retryDetail, "status"); got != "approved" {
			t.Fatalf("retried request detail status = %q, want approved", got)
		}
		if got := text(retryDetail, "execution_status"); got != "executed" {
			t.Fatalf("retried request detail execution_status = %q, want executed", got)
		}
		if got := text(retryDetail, "execution_error"); got != "" {
			t.Fatalf("retried request detail execution_error = %q, want empty", got)
		}
		if got := text(retryDetail, "executed_by"); got != adminID {
			t.Fatalf("retried request detail executed_by = %q, want %q", got, adminID)
		}
		if text(retryDetail, "executed_at") == "" {
			t.Fatal("retried request detail executed_at is empty")
		}

		logs := stage4B2AAuditLogs(t, admin)
		wants := []struct {
			action       string
			resourceType string
			resourceID   string
		}{
			{action: "finance.credit_note.refund", resourceType: "finance_credit_note", resourceID: noFlowNoteID},
			{action: "finance.credit_note.refund_request", resourceType: "finance_credit_note", resourceID: pendingNoteID},
			{action: "approval.request.approve", resourceType: "approval_request", resourceID: pendingRequestID},
			{action: "approval.request.reject", resourceType: "approval_request", resourceID: rejectedRequestID},
			{action: "approval.request.execute", resourceType: "approval_request", resourceID: retryRequestID},
		}
		for _, want := range wants {
			if !stage4B2AHasAudit(logs, want.action, want.resourceType, want.resourceID) {
				t.Fatalf("audit log %s for %s %s not found (total=%d)", want.action, want.resourceType, want.resourceID, len(logs))
			}
		}
		if noFlowNoteID == "" || pendingNoteID == "" || pendingRequestID == "" {
			t.Fatal("audit state missing")
		}
	})

	// 11b. A pending refund blocks credit note allocations; rejecting the
	// refund clears the block without changing note balance.
	t.Run("pending refund blocks credit note allocation", func(t *testing.T) {
		flow := createFlow(
			t, "stage4b2a-refund-alloc-block-2100", "credit_note_refund", "always", "0", 2100,
			[]map[string]any{stage4BUserStep(1, "Stage 4B2A allocation block approver", adminID)},
		)
		flowID := text(flow, "id")
		defer func() {
			_, _ = admin.post("/system/approval-flows/"+flowID+"/active", map[string]any{"active": false})
		}()

		noteID := createNote(t, "stage4b2a-alloc-block")
		_, _, _, invoiceID, _ := createShippedOrder(
			t, admin, customerID, warehouseID, materialID, vat0ID,
			"2", "100.00", true, "stage4b2a-alloc-candidate",
		)
		invoiceBefore := admin.mustGet("/finance/invoices/"+invoiceID, http.StatusOK)
		if got := text(invoiceBefore, "status"); got != "open" {
			t.Fatalf("allocation candidate status = %q, want open", got)
		}
		if got := text(invoiceBefore, "outstanding_amount"); got != "200.0000" {
			t.Fatalf("allocation candidate outstanding = %q, want 200.0000", got)
		}

		pending := stage4B2APendingRefund(t, demoAdmin, noteID, today, "1.00", "bank", "stage4b2a-alloc-block-refund")
		refundID := text(pending, "refund_id")
		requests := stage4BRequests(t, admin, "credit_note_refund", refundID)
		if len(requests) != 1 {
			t.Fatalf("allocation block refund requests = %d, want 1", len(requests))
		}
		if got := text(requests[0], "flow_id"); got != flowID {
			t.Fatalf("allocation block request flow_id = %q, want %q", got, flowID)
		}
		reqID := text(requests[0], "id")

		allocationBody := map[string]any{
			"allocation_date": today,
			"allocations": []map[string]any{
				{"invoice_id": invoiceID, "amount": "10.00"},
			},
		}
		allocationPath := "/finance/credit-notes/" + noteID + "/allocations"
		demoAdmin.expectError(http.MethodPost, allocationPath, allocationBody, http.StatusConflict, "REFUND_APPROVAL_PENDING")

		blocked := admin.mustGet("/finance/credit-notes/"+noteID, http.StatusOK)
		if got := text(blocked, "remaining_amount"); got != "100.0000" {
			t.Fatalf("remaining_amount after blocked allocation = %q, want 100.0000", got)
		}
		if got := text(blocked, "applied_amount"); got != "0.0000" {
			t.Fatalf("applied_amount after blocked allocation = %q, want 0.0000", got)
		}
		if got := len(stage4B2AObjects(t, blocked, "allocations")); got != 0 {
			t.Fatalf("allocation rows after blocked allocation = %d, want 0", got)
		}
		invoiceBlocked := admin.mustGet("/finance/invoices/"+invoiceID, http.StatusOK)
		if got := text(invoiceBlocked, "credited_amount"); got != "0.0000" {
			t.Fatalf("candidate credited_amount after blocked allocation = %q, want 0.0000", got)
		}

		rejected := stage4B2AReject(t, admin, reqID, "reject clears allocation block")
		if got := text(rejected, "status"); got != "rejected" {
			t.Fatalf("rejected allocation block request status = %q, want rejected", got)
		}
		if got := text(rejected, "execution_status"); got != "executed" {
			t.Fatalf("rejected allocation block request execution_status = %q, want executed", got)
		}

		allocated := demoAdmin.mustPost(allocationPath, allocationBody, http.StatusOK)
		if got := text(allocated, "remaining_amount"); got != "90.0000" {
			t.Fatalf("remaining_amount after allocation = %q, want 90.0000", got)
		}
		if got := text(allocated, "remaining_base_amount"); got != "90.0000" {
			t.Fatalf("remaining_base_amount after allocation = %q, want 90.0000", got)
		}
		if got := text(allocated, "applied_amount"); got != "10.0000" {
			t.Fatalf("applied_amount after allocation = %q, want 10.0000", got)
		}
		allocations := stage4B2AObjects(t, allocated, "allocations")
		if len(allocations) != 1 {
			t.Fatalf("allocation rows after unblocked allocation = %d, want 1", len(allocations))
		}
		if got := text(allocations[0], "invoice_id"); got != invoiceID {
			t.Fatalf("allocation invoice_id = %q, want %q", got, invoiceID)
		}
		if got := text(allocations[0], "amount"); got != "10.0000" {
			t.Fatalf("allocation amount = %q, want 10.0000", got)
		}
		invoiceAfter := admin.mustGet("/finance/invoices/"+invoiceID, http.StatusOK)
		if got := text(invoiceAfter, "credited_amount"); got != "10.0000" {
			t.Fatalf("candidate credited_amount after allocation = %q, want 10.0000", got)
		}
		if got := text(invoiceAfter, "outstanding_amount"); got != "190.0000" {
			t.Fatalf("candidate outstanding_amount after allocation = %q, want 190.0000", got)
		}
		if got := text(invoiceAfter, "status"); got != "partially_paid" {
			t.Fatalf("candidate status after allocation = %q, want partially_paid", got)
		}

		deactivated := admin.mustPost("/system/approval-flows/"+flowID+"/active", map[string]any{"active": false}, http.StatusOK)
		if stage4BBool(t, deactivated, "active") {
			t.Fatal("allocation block flow active after deactivation = true, want false")
		}
	})

	// 11c. Concurrent duplicate refund requests and concurrent approvals are
	// resolved by the pending-unique index and request row lock.
	t.Run("concurrent duplicate refunds and approvals", func(t *testing.T) {
		flow := createFlow(
			t, "stage4b2a-refund-concurrent-2200", "credit_note_refund", "always", "0", 2200,
			[]map[string]any{stage4BUserStep(1, "Stage 4B2A concurrent approver", adminID)},
		)
		flowID := text(flow, "id")
		defer func() {
			_, _ = admin.post("/system/approval-flows/"+flowID+"/active", map[string]any{"active": false})
		}()

		noteID := createNote(t, "stage4b2a-concurrent")
		refundBody := map[string]any{
			"refund_date": today,
			"amount":      "10.00",
			"method":      "bank",
			"reference":   "stage4b2a-concurrent-refund",
			"remark":      "concurrent refund",
		}
		type rawResult struct {
			status int
			code   string
			data   map[string]any
			err    error
		}
		refundResults := make([]rawResult, 2)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range refundResults {
			wg.Add(1)
			go func(index int) {
				defer wg.Done()
				<-start
				status, code, data, err := stage4BRawPost(demoAdmin, "/finance/credit-notes/"+noteID+"/refunds", refundBody)
				refundResults[index] = rawResult{status: status, code: code, data: data, err: err}
			}(i)
		}
		close(start)
		wg.Wait()

		created := 0
		conflicted := 0
		var pendingData map[string]any
		for index, result := range refundResults {
			if result.err != nil {
				t.Fatalf("concurrent refund %d error: %v", index, result.err)
			}
			switch result.status {
			case http.StatusAccepted:
				created++
				if result.code != "OK" {
					t.Fatalf("concurrent refund %d code = %q, want OK", index, result.code)
				}
				if got := text(result.data, "status"); got != "pending_approval" {
					t.Fatalf("concurrent refund %d status = %q, want pending_approval", index, got)
				}
				if !stage4BBool(t, result.data, "approval_pending") {
					t.Fatalf("concurrent refund %d approval_pending = false, want true", index)
				}
				pendingData = result.data
			case http.StatusConflict:
				conflicted++
				if result.code != "REFUND_APPROVAL_PENDING" && result.code != "CREDIT_NOTE_CLOSED" {
					t.Fatalf("concurrent refund %d conflict code = %q, want REFUND_APPROVAL_PENDING or CREDIT_NOTE_CLOSED", index, result.code)
				}
			default:
				t.Fatalf("concurrent refund %d status = %d, code = %q, want 202 or 409", index, result.status, result.code)
			}
		}
		if created != 1 || conflicted != 1 {
			t.Fatalf("concurrent refund created/conflicted = %d/%d, want 1/1", created, conflicted)
		}
		refundID := text(pendingData, "refund_id")
		refundCode := text(pendingData, "refund_code")
		if refundID == "" || refundCode == "" {
			t.Fatalf("concurrent pending refund id/code missing: %v", pendingData)
		}

		note := admin.mustGet("/finance/credit-notes/"+noteID, http.StatusOK)
		refunds := stage4B2AObjects(t, note, "refunds")
		if len(refunds) != 1 {
			t.Fatalf("concurrent refund rows = %d, want 1", len(refunds))
		}
		if got := text(refunds[0], "status"); got != "pending_approval" {
			t.Fatalf("concurrent refund row status = %q, want pending_approval", got)
		}
		if got := text(refunds[0], "id"); got != refundID {
			t.Fatalf("concurrent refund row id = %q, want %q", got, refundID)
		}
		if got := text(note, "remaining_amount"); got != "100.0000" {
			t.Fatalf("remaining_amount after concurrent pending refund = %q, want 100.0000", got)
		}
		if findVoucherBySource(admin, refundCode) != nil {
			t.Fatalf("concurrent pending refund %s unexpectedly posted a voucher", refundCode)
		}

		pendingItem := findItem(stage4BPending(t, admin), "document_id", refundID)
		if pendingItem == nil {
			t.Fatalf("pending list for admin missing concurrent refund %s", refundID)
		}
		requestID := text(pendingItem, "id")
		if requestID == "" {
			t.Fatalf("concurrent pending request id missing: %v", pendingItem)
		}
		if got := text(pendingItem, "document_type"); got != "credit_note_refund" {
			t.Fatalf("concurrent request document_type = %q, want credit_note_refund", got)
		}
		if got := text(pendingItem, "flow_id"); got != flowID {
			t.Fatalf("concurrent request flow_id = %q, want %q", got, flowID)
		}

		approveBody := map[string]any{"comment": "concurrent"}
		approveResults := make([]rawResult, 2)
		start = make(chan struct{})
		for i := range approveResults {
			wg.Add(1)
			go func(index int) {
				defer wg.Done()
				<-start
				status, code, data, err := stage4BRawPost(admin, "/approvals/requests/"+requestID+"/approve", approveBody)
				approveResults[index] = rawResult{status: status, code: code, data: data, err: err}
			}(i)
		}
		close(start)
		wg.Wait()

		approved := 0
		approveConflicted := 0
		for index, result := range approveResults {
			if result.err != nil {
				t.Fatalf("concurrent approval %d error: %v", index, result.err)
			}
			switch result.status {
			case http.StatusOK:
				approved++
				if result.code != "OK" {
					t.Fatalf("concurrent approval %d code = %q, want OK", index, result.code)
				}
				if got := text(result.data, "status"); got != "approved" {
					t.Fatalf("concurrent approval %d status = %q, want approved", index, got)
				}
				if got := text(result.data, "execution_status"); got != "executed" {
					t.Fatalf("concurrent approval %d execution_status = %q, want executed", index, got)
				}
			case http.StatusConflict:
				approveConflicted++
				switch result.code {
				case "INVALID_STATUS", "ALREADY_ACTED", "NO_PENDING_APPROVAL":
				default:
					t.Fatalf("concurrent approval %d conflict code = %q, want INVALID_STATUS/ALREADY_ACTED/NO_PENDING_APPROVAL", index, result.code)
				}
			default:
				t.Fatalf("concurrent approval %d status = %d, code = %q, want 200 or 409", index, result.status, result.code)
			}
		}
		if approved != 1 || approveConflicted != 1 {
			t.Fatalf("concurrent approval approved/conflicted = %d/%d, want 1/1", approved, approveConflicted)
		}

		note = admin.mustGet("/finance/credit-notes/"+noteID, http.StatusOK)
		if got := text(note, "refunded_amount"); got != "10.0000" {
			t.Fatalf("refunded_amount after concurrent approval = %q, want 10.0000", got)
		}
		if got := text(note, "remaining_amount"); got != "90.0000" {
			t.Fatalf("remaining_amount after concurrent approval = %q, want 90.0000", got)
		}
		refunds = stage4B2AObjects(t, note, "refunds")
		if len(refunds) != 1 {
			t.Fatalf("refund rows after concurrent approval = %d, want 1", len(refunds))
		}
		if got := text(refunds[0], "status"); got != "posted" {
			t.Fatalf("refund status after concurrent approval = %q, want posted", got)
		}
		if text(refunds[0], "voucher_code") == "" {
			t.Fatal("refund voucher_code after concurrent approval is empty")
		}

		vouchers := stage4B2AVouchersForSource(t, admin, refundCode)
		if len(vouchers) != 1 {
			t.Fatalf("concurrent refund vouchers = %d, want 1", len(vouchers))
		}
		if got := text(vouchers[0], "voucher_type"); got != "credit_note_refund" {
			t.Fatalf("concurrent refund voucher_type = %q, want credit_note_refund", got)
		}
		if got := text(vouchers[0], "source_id"); got != refundID {
			t.Fatalf("concurrent refund voucher source_id = %q, want %q", got, refundID)
		}
		voucherDetail := admin.mustGet("/finance/vouchers/"+text(vouchers[0], "id"), http.StatusOK)
		lines, _ := voucherDetail["lines"].([]any)
		assertVoucherBalanced(t, lines)
		if got := number(t, findLineByAccount(t, lines, "1122"), "debit"); !nearlyEqual(got, 10) {
			t.Fatalf("concurrent refund AR debit = %v, want 10", got)
		}
		if got := number(t, findLineByAccount(t, lines, "1002"), "credit"); !nearlyEqual(got, 10) {
			t.Fatalf("concurrent refund bank credit = %v, want 10", got)
		}
		if findItem(stage4BPending(t, admin), "document_id", refundID) != nil {
			t.Fatalf("concurrent refund %s still appears in pending list", refundID)
		}

		deactivated := admin.mustPost("/system/approval-flows/"+flowID+"/active", map[string]any{"active": false}, http.StatusOK)
		if stage4BBool(t, deactivated, "active") {
			t.Fatal("concurrent flow active after deactivation = true, want false")
		}
	})

	// 12. Leave no active refund/sales approval flows, pending refund approvals,
	// or closed current period behind.
	t.Run("cleanup", func(t *testing.T) {
		for _, id := range createdFlows {
			if id == "" {
				continue
			}
			deactivated := admin.mustPost("/system/approval-flows/"+id+"/active", map[string]any{"active": false}, http.StatusOK)
			if stage4BBool(t, deactivated, "active") {
				t.Fatalf("flow %s active after cleanup = true, want false", id)
			}
		}
		refundFlows := listItems(admin, "/system/approval-flows?document_type=credit_note_refund&page_size=200", http.StatusOK)
		if len(refundFlows) == 0 {
			t.Fatal("expected credit_note_refund flows created by test")
		}
		for _, flow := range refundFlows {
			if stage4BBool(t, flow, "active") {
				t.Fatalf("credit_note_refund flow %s active after cleanup = true, want false", text(flow, "id"))
			}
		}
		for _, item := range stage4BPending(t, admin) {
			if text(item, "document_type") == "credit_note_refund" {
				t.Fatalf("pending credit_note_refund request left after cleanup: %v", item)
			}
		}
		period := stage4B2APeriod(t, admin, year, month)
		if period == nil {
			t.Fatalf("current period %04d-%02d missing during cleanup", year, month)
		}
		if text(period, "status") == "closed" {
			admin.mustPost("/finance/periods/"+text(period, "id")+"/reopen", nil, http.StatusOK)
			period = stage4B2APeriod(t, admin, year, month)
		}
		if period == nil || text(period, "status") != "open" {
			t.Fatalf("current period after cleanup = %v, want status open", period)
		}
	})
}

func stage4B2APeriod(t *testing.T, admin *client, year, month int) map[string]any {
	t.Helper()
	for _, period := range getArray(admin, periodsPath(year), http.StatusOK) {
		if value, ok := period["month"].(float64); ok && int(value) == month {
			return period
		}
	}
	return nil
}

func stage4B2ADeactivateActiveFlows(t *testing.T, admin *client) {
	t.Helper()
	for _, flow := range listItems(admin, "/system/approval-flows?active=true", http.StatusOK) {
		id := text(flow, "id")
		if id == "" {
			t.Fatalf("active approval flow has empty id: %v", flow)
		}
		updated := admin.mustPost("/system/approval-flows/"+id+"/active", map[string]any{"active": false}, http.StatusOK)
		if stage4BBool(t, updated, "active") {
			t.Fatalf("approval flow %s remains active after deactivation", id)
		}
	}
}

func stage4B2ACreateFlow(
	t *testing.T,
	admin *client,
	name, documentType, conditionType, threshold string,
	priority int,
	steps []map[string]any,
) map[string]any {
	t.Helper()
	body := map[string]any{
		"name":             name,
		"document_type":    documentType,
		"org_id":           "",
		"condition_type":   conditionType,
		"threshold_amount": threshold,
		"priority":         priority,
		"active":           true,
		"steps":            steps,
	}
	return stage4BCreateFlow(t, admin, body)
}

func stage4B2ACreateCreditNote(
	t *testing.T,
	admin *client,
	supplierID, customerID, warehouseID, materialID, vat0ID, date, remark string,
) string {
	t.Helper()
	ensureStage3HStock(t, admin, supplierID, warehouseID, materialID, date)
	_, shipmentID, lineID, invoiceID, _ := createShippedOrder(
		t, admin, customerID, warehouseID, materialID, vat0ID,
		"2", "100.00", true, remark+"-ship",
	)
	// Pay the invoice first so the return credit note stays open (remaining
	// 100.0000) instead of being auto-applied to the receivable.
	stage3JPayInvoice(t, admin, "receipt", customerID, invoiceID, "CNY", "200.00", "", date, remark+"-payment")
	returned := postReturn(t, admin, shipmentID, lineID, "1", date, remark+"-return")
	noteID := text(returned, "credit_note_id")
	if noteID == "" {
		t.Fatalf("credit note id missing from return: %v", returned)
	}
	note := admin.mustGet("/finance/credit-notes/"+noteID, http.StatusOK)
	if got := text(note, "status"); got != "open" {
		t.Fatalf("credit note %s status = %q, want open (remaining=%s)", noteID, got, text(note, "remaining_amount"))
	}
	if got := text(note, "remaining_amount"); got != "100.0000" {
		t.Fatalf("credit note %s remaining_amount = %q, want 100.0000", noteID, got)
	}
	return noteID
}

func stage4B2APendingRefund(
	t *testing.T, c *client, noteID, date, amount, method, reference string,
) map[string]any {
	t.Helper()
	return c.mustPost("/finance/credit-notes/"+noteID+"/refunds", map[string]any{
		"refund_date": date,
		"amount":      amount,
		"method":      method,
		"reference":   reference,
	}, http.StatusAccepted)
}

func stage4B2AApprove(t *testing.T, c *client, requestID, comment string) map[string]any {
	t.Helper()
	return c.mustPost("/approvals/requests/"+requestID+"/approve", map[string]any{"comment": comment}, http.StatusOK)
}

func stage4B2AReject(t *testing.T, c *client, requestID, comment string) map[string]any {
	t.Helper()
	return c.mustPost("/approvals/requests/"+requestID+"/reject", map[string]any{"comment": comment}, http.StatusOK)
}

func stage4B2AExecute(t *testing.T, c *client, requestID string) map[string]any {
	t.Helper()
	return c.mustPost("/approvals/requests/"+requestID+"/execute", nil, http.StatusOK)
}

func stage4B2AEnsureApprover(t *testing.T, admin *client, hqID string) (*client, string, string) {
	t.Helper()
	const roleCode = "stage4b2a_approver"
	const username = "stage4b2a_approver"

	var roleID string
	if role := findItem(getArray(admin, "/system/roles", http.StatusOK), "code", roleCode); role != nil {
		roleID = text(role, "id")
	} else {
		roleID = text(admin.mustPost("/system/roles", map[string]any{
			"code": roleCode,
			"name": "Stage 4B2A approver",
		}, http.StatusCreated), "id")
	}
	status, payload := admin.put("/system/roles/"+roleID+"/permissions", map[string]any{
		"permission_codes": []string{
			"system.approval.read",
			"system.approval.act",
		},
	})
	if status != http.StatusOK {
		t.Fatalf("set stage4b2a approver permissions status = %d, payload = %v", status, payload)
	}

	users := listItems(admin, "/system/users?keyword="+url.QueryEscape(username)+"&page_size=20", http.StatusOK)
	var userID string
	if user := findItem(users, "username", username); user != nil {
		userID = text(user, "id")
		status, payload := admin.put("/system/users/"+userID, map[string]any{
			"display_name":   "Stage 4B2A approver",
			"org_id":         hqID,
			"status":         "active",
			"password":       "Demo@123456",
			"is_super_admin": false,
		})
		if status != http.StatusOK {
			t.Fatalf("update stage4b2a approver status = %d, payload = %v", status, payload)
		}
		admin.mustPost("/system/users/"+userID+"/roles", map[string]any{
			"role_ids": []string{roleID},
		}, http.StatusOK)
	} else {
		userID = text(admin.mustPost("/system/users", map[string]any{
			"username":       username,
			"display_name":   "Stage 4B2A approver",
			"password":       "Demo@123456",
			"org_id":         hqID,
			"is_super_admin": false,
			"role_ids":       []string{roleID},
		}, http.StatusCreated), "id")
	}
	return newClient(t).login(username, "Demo@123456"), userID, roleID
}

func stage4B2AObjects(t *testing.T, data map[string]any, key string) []map[string]any {
	t.Helper()
	raw, ok := data[key].([]any)
	if !ok {
		t.Fatalf("field %s = %v, want array", key, data[key])
	}
	items := make([]map[string]any, 0, len(raw))
	for _, entry := range raw {
		item, ok := entry.(map[string]any)
		if !ok {
			t.Fatalf("field %s entry = %v, want object", key, entry)
		}
		items = append(items, item)
	}
	return items
}

func stage4B2AFindRefund(t *testing.T, note map[string]any, refundID string) map[string]any {
	t.Helper()
	for _, refund := range stage4B2AObjects(t, note, "refunds") {
		if text(refund, "id") == refundID {
			return refund
		}
	}
	return nil
}

func stage4B2AVouchersForSource(t *testing.T, admin *client, sourceCode string) []map[string]any {
	t.Helper()
	items := listItems(admin, "/finance/vouchers?keyword="+url.QueryEscape(sourceCode)+"&page_size=200", http.StatusOK)
	matches := make([]map[string]any, 0, 1)
	for _, item := range items {
		if text(item, "source_code") == sourceCode {
			matches = append(matches, item)
		}
	}
	return matches
}

func stage4B2AAuditLogs(t *testing.T, admin *client) []map[string]any {
	t.Helper()
	all := make([]map[string]any, 0)
	for page := 1; page <= 50; page++ {
		data := admin.mustGet(fmt.Sprintf("/system/audit-logs?page=%d&page_size=200", page), http.StatusOK)
		raw, ok := data["items"].([]any)
		if !ok {
			t.Fatalf("audit log items = %v, want array", data["items"])
		}
		for _, entry := range raw {
			item, ok := entry.(map[string]any)
			if !ok {
				t.Fatalf("audit log entry = %v, want object", entry)
			}
			all = append(all, item)
		}
		total, _ := data["total"].(float64)
		if len(raw) == 0 || len(all) >= int(total) {
			break
		}
	}
	return all
}

func stage4B2AHasAudit(logs []map[string]any, action, resourceType, resourceID string) bool {
	for _, item := range logs {
		if text(item, "action") == action &&
			text(item, "resource_type") == resourceType &&
			text(item, "resource_id") == resourceID {
			return true
		}
	}
	return false
}
