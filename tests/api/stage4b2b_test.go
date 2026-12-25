//go:build integration

package api_test

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type stage4B2BAllocatedPayment struct {
	InvoiceID   string
	InvoiceCode string
	PaymentID   string
	PaymentCode string
}

func TestStage4B2B(t *testing.T) {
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

	ensureStage3HStock(t, admin, supplierID, warehouseID, materialID, today)
	// The test runs in a fresh dedicated database and also inside the combined
	// Stage 3B–4B2B clean-database run, where earlier stages may leave active
	// approval flows. Deactivate all of them so stock setup and invoice
	// creation keep their direct-approval behaviour.
	stage4B2ADeactivateActiveFlows(t, admin)

	rootT := t
	createdFlows := make([]string, 0)
	createFlow := func(
		t *testing.T, name string, priority int, steps []map[string]any,
	) map[string]any {
		t.Helper()
		body := stage4BFlowBody(name, "payment_unallocate", "0", priority, steps)
		flow := stage4BCreateFlow(t, admin, body)
		id := text(flow, "id")
		createdFlows = append(createdFlows, id)
		rootT.Cleanup(func() {
			_, _ = admin.post("/system/approval-flows/"+id+"/active", map[string]any{"active": false})
		})
		return flow
	}
	deactivateFlow := func(t *testing.T, flowID string) {
		t.Helper()
		deactivated := admin.mustPost("/system/approval-flows/"+flowID+"/active", map[string]any{"active": false}, http.StatusOK)
		if stage4BBool(t, deactivated, "active") {
			t.Fatalf("flow %s active after deactivation = true, want false", flowID)
		}
	}
	createInvoice := func(t *testing.T, remark string) (string, string) {
		t.Helper()
		return stage4B2BCreateInvoice(
			t, admin, supplierID, customerID, warehouseID, materialID, vat0ID, today, remark,
		)
	}
	createAllocated := func(t *testing.T, remark, paymentAmount string) stage4B2BAllocatedPayment {
		t.Helper()
		return stage4B2BCreateAllocatedPayment(
			t, admin, supplierID, customerID, warehouseID, materialID, vat0ID,
			today, remark, paymentAmount,
		)
	}

	var (
		baseFlowID string

		noFlowPaymentID string

		pendingIntentID          string
		pendingApprovalRequestID string
		pendingPaymentID         string
		pendingPaymentCode       string
		pendingInvoiceID         string

		rejectedApprovalRequestID string
		blockRejectedRequestID    string

		retryApprovalRequestID string

		concurrentApprovalRequestID string

		cancelledPendingRequestID string
		cancelledFailedRequestID  string
		cancelledRetryRequestID   string
		cancelledRefundRequestID  string
		orderApprovalRequestID    string
	)

	// 1. No matching flow: unallocation remains an immediate 200 payment
	// detail response with the reversal row, invoice/payment updates, and no
	// approval request.
	t.Run("no flow unallocate is immediate", func(t *testing.T) {
		allocated := createAllocated(t, "stage4b2b-noflow", "100.00")
		noFlowPaymentID = allocated.PaymentID
		beforeVouchers := stage4B2BVoucherTotal(t, admin)

		beforePayment := admin.mustGet("/finance/payments/"+allocated.PaymentID, http.StatusOK)
		if got := text(beforePayment, "allocated_amount"); got != "100.0000" {
			t.Fatalf("payment before immediate unallocate allocated_amount = %q, want 100.0000", got)
		}
		if got := text(beforePayment, "status"); got != "allocated" {
			t.Fatalf("payment before immediate unallocate status = %q, want allocated", got)
		}
		if got := len(stage3KObjects(t, beforePayment, "allocations")); got != 1 {
			t.Fatalf("payment before immediate unallocate allocations = %d, want 1", got)
		}
		if got := len(stage3KObjects(t, beforePayment, "reversals")); got != 0 {
			t.Fatalf("payment before immediate unallocate reversals = %d, want 0", got)
		}
		beforeInvoice := admin.mustGet("/finance/invoices/"+allocated.InvoiceID, http.StatusOK)
		if got := text(beforeInvoice, "paid_amount"); got != "100.0000" {
			t.Fatalf("invoice before immediate unallocate paid_amount = %q, want 100.0000", got)
		}
		if got := text(beforeInvoice, "status"); got != "paid" {
			t.Fatalf("invoice before immediate unallocate status = %q, want paid", got)
		}

		reason := "stage4b2b-noflow-reason"
		reversed := demoAdmin.mustPost(
			"/finance/payments/"+allocated.PaymentID+"/unallocate",
			stage3KUnallocateBody([]string{allocated.InvoiceID}, today, reason),
			http.StatusOK,
		)
		if got := text(reversed, "id"); got != allocated.PaymentID {
			t.Fatalf("immediate unallocate id = %q, want %q", got, allocated.PaymentID)
		}
		if got := text(reversed, "code"); got != allocated.PaymentCode {
			t.Fatalf("immediate unallocate code = %q, want %q", got, allocated.PaymentCode)
		}
		if got := text(reversed, "allocated_amount"); got != "0.0000" {
			t.Fatalf("immediate unallocate allocated_amount = %q, want 0.0000", got)
		}
		if got := text(reversed, "base_allocated_amount"); got != "0.0000" {
			t.Fatalf("immediate unallocate base_allocated_amount = %q, want 0.0000", got)
		}
		if got := text(reversed, "unallocated_amount"); got != "100.0000" {
			t.Fatalf("immediate unallocate unallocated_amount = %q, want 100.0000", got)
		}
		if got := text(reversed, "status"); got != "unallocated" {
			t.Fatalf("immediate unallocate status = %q, want unallocated", got)
		}
		if got := len(stage3KObjects(t, reversed, "allocations")); got != 0 {
			t.Fatalf("immediate unallocate allocations = %d, want 0", got)
		}
		reversals := stage3KObjects(t, reversed, "reversals")
		if len(reversals) != 1 {
			t.Fatalf("immediate unallocate reversals = %d, want 1", len(reversals))
		}
		reversal := reversals[0]
		stage4B2BExpectReversal(t, reversal, allocated.PaymentID, allocated.PaymentCode, allocated.InvoiceID, allocated.InvoiceCode, "100.0000", today, reason, demoAdminID)
		if codes := stage3KStringArray(t, reversal, "fx_reversal_voucher_codes"); len(codes) != 0 {
			t.Fatalf("CNY immediate unallocate fx_reversal_voucher_codes = %v, want empty", codes)
		}

		invoiceAfter := admin.mustGet("/finance/invoices/"+allocated.InvoiceID, http.StatusOK)
		if got := text(invoiceAfter, "paid_amount"); got != "0.0000" {
			t.Fatalf("invoice after immediate unallocate paid_amount = %q, want 0.0000", got)
		}
		if got := text(invoiceAfter, "base_paid_amount"); got != "0.0000" {
			t.Fatalf("invoice after immediate unallocate base_paid_amount = %q, want 0.0000", got)
		}
		if got := text(invoiceAfter, "outstanding_amount"); got != "100.0000" {
			t.Fatalf("invoice after immediate unallocate outstanding_amount = %q, want 100.0000", got)
		}
		if got := text(invoiceAfter, "status"); got != "open" {
			t.Fatalf("invoice after immediate unallocate status = %q, want open", got)
		}
		if got := len(stage3KObjects(t, invoiceAfter, "allocations")); got != 0 {
			t.Fatalf("invoice after immediate unallocate allocations = %d, want 0", got)
		}
		if got := len(stage3KObjects(t, invoiceAfter, "payment_allocation_reversals")); got != 1 {
			t.Fatalf("invoice after immediate unallocate payment_allocation_reversals = %d, want 1", got)
		}

		for _, request := range listItems(admin, "/approvals/requests?document_type=payment_unallocate&page_size=200", http.StatusOK) {
			if text(request, "document_code") == allocated.PaymentCode {
				t.Fatalf("no-flow unallocate unexpectedly created approval request %v", request)
			}
		}
		for _, item := range stage4BPending(t, admin) {
			if text(item, "document_type") == "payment_unallocate" && text(item, "document_code") == allocated.PaymentCode {
				t.Fatalf("no-flow unallocate unexpectedly appears in pending approvals: %v", item)
			}
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeVouchers {
			t.Fatalf("no-flow unallocate voucher total = %d, before = %d, want unchanged", got, beforeVouchers)
		}
	})

	// 2. Matching admin-step flow: request returns 202 pending fields, creates a
	// pending approval request without changing allocation/invoice/GL, and is
	// visible in admin's pending list.
	t.Run("flow creates pending unallocate without side effects", func(t *testing.T) {
		flow := createFlow(
			t, "stage4b2b-base-admin-3100", 3100,
			[]map[string]any{stage4BUserStep(1, "Stage 4B2B admin approver", adminID)},
		)
		baseFlowID = text(flow, "id")

		allocated := createAllocated(t, "stage4b2b-pending", "100.00")
		pendingPaymentID = allocated.PaymentID
		pendingPaymentCode = allocated.PaymentCode
		pendingInvoiceID = allocated.InvoiceID

		beforePayment := admin.mustGet("/finance/payments/"+allocated.PaymentID, http.StatusOK)
		beforeInvoice := admin.mustGet("/finance/invoices/"+allocated.InvoiceID, http.StatusOK)
		beforeVouchers := stage4B2BVoucherTotal(t, admin)

		pending := stage4B2BPendingUnallocate(
			t, demoAdmin, allocated.PaymentID, today, "stage4b2b-pending-reason", allocated.InvoiceID,
		)
		pendingIntentID = stage4B2BExpectPendingUnallocate(t, pending, allocated.PaymentID, allocated.PaymentCode, "100.0000", "CNY")

		afterPayment := admin.mustGet("/finance/payments/"+allocated.PaymentID, http.StatusOK)
		for _, key := range []string{"allocated_amount", "base_allocated_amount", "unallocated_amount", "status"} {
			if text(afterPayment, key) != text(beforePayment, key) {
				t.Fatalf("payment %s changed before approval: %q -> %q", key, text(beforePayment, key), text(afterPayment, key))
			}
		}
		if got := len(stage3KObjects(t, afterPayment, "allocations")); got != 1 {
			t.Fatalf("payment allocations while pending = %d, want 1", got)
		}
		if got := len(stage3KObjects(t, afterPayment, "reversals")); got != 0 {
			t.Fatalf("payment reversals while pending = %d, want 0", got)
		}

		afterInvoice := admin.mustGet("/finance/invoices/"+allocated.InvoiceID, http.StatusOK)
		for _, key := range []string{"paid_amount", "base_paid_amount", "outstanding_amount", "status"} {
			if text(afterInvoice, key) != text(beforeInvoice, key) {
				t.Fatalf("invoice %s changed before approval: %q -> %q", key, text(beforeInvoice, key), text(afterInvoice, key))
			}
		}
		if got := len(stage3KObjects(t, afterInvoice, "allocations")); got != 1 {
			t.Fatalf("invoice allocations while pending = %d, want 1", got)
		}
		if got := len(stage3KObjects(t, afterInvoice, "payment_allocation_reversals")); got != 0 {
			t.Fatalf("invoice reversals while pending = %d, want 0", got)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeVouchers {
			t.Fatalf("pending unallocate voucher total = %d, before = %d, want unchanged", got, beforeVouchers)
		}

		request := stage4B2BApprovalRequestForIntent(t, admin, pendingIntentID)
		pendingApprovalRequestID = text(request, "id")
		if pendingApprovalRequestID == "" {
			t.Fatalf("pending approval request id missing: %v", request)
		}
		if got := text(request, "status"); got != "pending" {
			t.Fatalf("pending request status = %q, want pending", got)
		}
		if got := text(request, "document_type"); got != "payment_unallocate" {
			t.Fatalf("pending request document_type = %q, want payment_unallocate", got)
		}
		if got := text(request, "document_id"); got != pendingIntentID {
			t.Fatalf("pending request document_id = %q, want %q", got, pendingIntentID)
		}
		if got := text(request, "document_code"); got != allocated.PaymentCode {
			t.Fatalf("pending request document_code = %q, want %q", got, allocated.PaymentCode)
		}
		if got := text(request, "flow_id"); got != baseFlowID {
			t.Fatalf("pending request flow_id = %q, want %q", got, baseFlowID)
		}
		if got := text(request, "requested_by"); got != demoAdminID {
			t.Fatalf("pending request requested_by = %q, want %q", got, demoAdminID)
		}
		if got := text(request, "amount"); got != "100.0000" {
			t.Fatalf("pending request amount = %q, want 100.0000", got)
		}
		if got := text(request, "base_amount"); got != "100.0000" {
			t.Fatalf("pending request base_amount = %q, want 100.0000", got)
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

		detail := admin.mustGet("/approvals/requests/"+pendingApprovalRequestID, http.StatusOK)
		if got := text(detail, "document_type"); got != "payment_unallocate" {
			t.Fatalf("request detail document_type = %q, want payment_unallocate", got)
		}
		if got := text(detail, "execution_status"); got != "none" {
			t.Fatalf("request detail execution_status = %q, want none", got)
		}
		if got := len(stage4BArray(t, detail, "actions")); got != 0 {
			t.Fatalf("request detail actions = %d, want 0", got)
		}

		pendingItem := findItem(stage4BPending(t, admin), "document_id", pendingIntentID)
		if pendingItem == nil {
			t.Fatalf("pending list for admin does not contain unallocation intent %s", pendingIntentID)
		}
		if got := text(pendingItem, "document_type"); got != "payment_unallocate" {
			t.Fatalf("pending list document_type = %q, want payment_unallocate", got)
		}
		if got := text(pendingItem, "document_code"); got != allocated.PaymentCode {
			t.Fatalf("pending list document_code = %q, want %q", got, allocated.PaymentCode)
		}
		if got := text(pendingItem, "status"); got != "pending" {
			t.Fatalf("pending list status = %q, want pending", got)
		}
		if got := text(pendingItem, "flow_id"); got != baseFlowID {
			t.Fatalf("pending list flow_id = %q, want %q", got, baseFlowID)
		}
	})

	// 3. Self approval is blocked; admin generic approve executes the
	// unallocation once, updates payment/invoice/reversal metadata, and
	// repeated /execute is idempotent.
	t.Run("approve executes unallocate", func(t *testing.T) {
		if pendingApprovalRequestID == "" || pendingIntentID == "" || pendingPaymentID == "" || pendingInvoiceID == "" {
			t.Fatal("pending unallocation state from subtest 2 missing")
		}
		beforeVouchers := stage4B2BVoucherTotal(t, admin)
		approvePath := "/approvals/requests/" + pendingApprovalRequestID + "/approve"

		demoAdmin.expectError(
			http.MethodPost, approvePath, map[string]any{"comment": "self approve"},
			http.StatusForbidden, "SELF_APPROVAL",
		)
		stillPayment := admin.mustGet("/finance/payments/"+pendingPaymentID, http.StatusOK)
		if got := text(stillPayment, "allocated_amount"); got != "100.0000" {
			t.Fatalf("allocated_amount after rejected self approval = %q, want 100.0000", got)
		}
		if got := len(stage3KObjects(t, stillPayment, "allocations")); got != 1 {
			t.Fatalf("allocations after rejected self approval = %d, want 1", got)
		}
		if got := len(stage3KObjects(t, stillPayment, "reversals")); got != 0 {
			t.Fatalf("reversals after rejected self approval = %d, want 0", got)
		}

		approved := stage4B2AApprove(t, admin, pendingApprovalRequestID, "ok")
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
		executedAt := text(approved, "executed_at")
		if executedAt == "" {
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

		payment := admin.mustGet("/finance/payments/"+pendingPaymentID, http.StatusOK)
		if got := text(payment, "allocated_amount"); got != "0.0000" {
			t.Fatalf("allocated_amount after approval = %q, want 0.0000", got)
		}
		if got := text(payment, "base_allocated_amount"); got != "0.0000" {
			t.Fatalf("base_allocated_amount after approval = %q, want 0.0000", got)
		}
		if got := text(payment, "unallocated_amount"); got != "100.0000" {
			t.Fatalf("unallocated_amount after approval = %q, want 100.0000", got)
		}
		if got := text(payment, "status"); got != "unallocated" {
			t.Fatalf("payment status after approval = %q, want unallocated", got)
		}
		if got := len(stage3KObjects(t, payment, "allocations")); got != 0 {
			t.Fatalf("payment allocations after approval = %d, want 0", got)
		}
		reversals := stage3KObjects(t, payment, "reversals")
		if len(reversals) != 1 {
			t.Fatalf("payment reversals after approval = %d, want 1", len(reversals))
		}
		stage4B2BExpectReversal(
			t, reversals[0], pendingPaymentID, pendingPaymentCode, pendingInvoiceID, "",
			"100.0000", today, "stage4b2b-pending-reason", adminID,
		)
		if codes := stage3KStringArray(t, reversals[0], "fx_reversal_voucher_codes"); len(codes) != 0 {
			t.Fatalf("CNY approval reversal fx_reversal_voucher_codes = %v, want empty", codes)
		}

		invoice := admin.mustGet("/finance/invoices/"+pendingInvoiceID, http.StatusOK)
		if got := text(invoice, "paid_amount"); got != "0.0000" {
			t.Fatalf("invoice paid_amount after approval = %q, want 0.0000", got)
		}
		if got := text(invoice, "base_paid_amount"); got != "0.0000" {
			t.Fatalf("invoice base_paid_amount after approval = %q, want 0.0000", got)
		}
		if got := text(invoice, "outstanding_amount"); got != "100.0000" {
			t.Fatalf("invoice outstanding_amount after approval = %q, want 100.0000", got)
		}
		if got := text(invoice, "status"); got != "open" {
			t.Fatalf("invoice status after approval = %q, want open", got)
		}
		if got := len(stage3KObjects(t, invoice, "allocations")); got != 0 {
			t.Fatalf("invoice allocations after approval = %d, want 0", got)
		}
		if got := len(stage3KObjects(t, invoice, "payment_allocation_reversals")); got != 1 {
			t.Fatalf("invoice payment_allocation_reversals after approval = %d, want 1", got)
		}
		if findItem(stage4BPending(t, admin), "document_id", pendingIntentID) != nil {
			t.Fatalf("approved unallocation %s still appears in pending list", pendingIntentID)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeVouchers {
			t.Fatalf("approved CNY unallocation voucher total = %d, before = %d, want unchanged", got, beforeVouchers)
		}

		replayed := stage4B2AExecute(t, admin, pendingApprovalRequestID)
		if got := text(replayed, "status"); got != "approved" {
			t.Fatalf("idempotent execute status = %q, want approved", got)
		}
		if got := text(replayed, "execution_status"); got != "executed" {
			t.Fatalf("idempotent execute execution_status = %q, want executed", got)
		}
		if got := text(replayed, "executed_at"); got != executedAt {
			t.Fatalf("idempotent execute executed_at = %q, want unchanged %q", got, executedAt)
		}
		payment = admin.mustGet("/finance/payments/"+pendingPaymentID, http.StatusOK)
		if got := len(stage3KObjects(t, payment, "allocations")); got != 0 {
			t.Fatalf("payment allocations after idempotent execute = %d, want 0", got)
		}
		if got := len(stage3KObjects(t, payment, "reversals")); got != 1 {
			t.Fatalf("payment reversals after idempotent execute = %d, want 1", got)
		}
	})

	// 4. Rejection marks the intent rejected with no payment/invoice/GL side
	// effects; the same payment can then create a new pending unallocation.
	t.Run("reject leaves allocation intact", func(t *testing.T) {
		flow := createFlow(
			t, "stage4b2b-reject-3200", 3200,
			[]map[string]any{stage4BUserStep(1, "Stage 4B2B reject approver", adminID)},
		)
		flowID := text(flow, "id")
		allocated := createAllocated(t, "stage4b2b-reject", "100.00")
		beforeVouchers := stage4B2BVoucherTotal(t, admin)

		pending := stage4B2BPendingUnallocate(
			t, demoAdmin, allocated.PaymentID, today, "stage4b2b-reject-reason", allocated.InvoiceID,
		)
		intentID := stage4B2BExpectPendingUnallocate(t, pending, allocated.PaymentID, allocated.PaymentCode, "100.0000", "CNY")
		request := stage4B2BApprovalRequestForIntent(t, admin, intentID)
		if got := text(request, "flow_id"); got != flowID {
			t.Fatalf("reject request flow_id = %q, want %q", got, flowID)
		}
		requestID := text(request, "id")
		rejectedApprovalRequestID = requestID

		rejectPath := "/approvals/requests/" + requestID + "/reject"
		admin.expectError(
			http.MethodPost, rejectPath, map[string]any{"comment": "   "},
			http.StatusBadRequest, "REASON_REQUIRED",
		)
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
		if got := text(action, "actor_id"); got != adminID {
			t.Fatalf("rejected request actor_id = %q, want %q", got, adminID)
		}

		payment := admin.mustGet("/finance/payments/"+allocated.PaymentID, http.StatusOK)
		if got := text(payment, "allocated_amount"); got != "100.0000" {
			t.Fatalf("allocated_amount after rejection = %q, want 100.0000", got)
		}
		if got := text(payment, "base_allocated_amount"); got != "100.0000" {
			t.Fatalf("base_allocated_amount after rejection = %q, want 100.0000", got)
		}
		if got := text(payment, "unallocated_amount"); got != "0.0000" {
			t.Fatalf("unallocated_amount after rejection = %q, want 0.0000", got)
		}
		if got := text(payment, "status"); got != "allocated" {
			t.Fatalf("payment status after rejection = %q, want allocated", got)
		}
		if got := len(stage3KObjects(t, payment, "allocations")); got != 1 {
			t.Fatalf("payment allocations after rejection = %d, want 1", got)
		}
		if got := len(stage3KObjects(t, payment, "reversals")); got != 0 {
			t.Fatalf("payment reversals after rejection = %d, want 0", got)
		}
		invoice := admin.mustGet("/finance/invoices/"+allocated.InvoiceID, http.StatusOK)
		if got := text(invoice, "paid_amount"); got != "100.0000" {
			t.Fatalf("invoice paid_amount after rejection = %q, want 100.0000", got)
		}
		if got := text(invoice, "outstanding_amount"); got != "0.0000" {
			t.Fatalf("invoice outstanding_amount after rejection = %q, want 0.0000", got)
		}
		if got := text(invoice, "status"); got != "paid" {
			t.Fatalf("invoice status after rejection = %q, want paid", got)
		}
		if got := len(stage3KObjects(t, invoice, "allocations")); got != 1 {
			t.Fatalf("invoice allocations after rejection = %d, want 1", got)
		}
		if got := len(stage3KObjects(t, invoice, "payment_allocation_reversals")); got != 0 {
			t.Fatalf("invoice reversals after rejection = %d, want 0", got)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeVouchers {
			t.Fatalf("rejected unallocation voucher total = %d, before = %d, want unchanged", got, beforeVouchers)
		}
		if findItem(stage4BPending(t, admin), "document_id", intentID) != nil {
			t.Fatalf("rejected unallocation %s still appears in pending list", intentID)
		}
		admin.expectError(
			http.MethodPost, "/approvals/requests/"+requestID+"/approve",
			map[string]any{"comment": "late approve"}, http.StatusConflict, "INVALID_STATUS",
		)

		second := stage4B2BPendingUnallocate(
			t, demoAdmin, allocated.PaymentID, today, "stage4b2b-reject-reason-2", allocated.InvoiceID,
		)
		secondIntentID := stage4B2BExpectPendingUnallocate(t, second, allocated.PaymentID, allocated.PaymentCode, "100.0000", "CNY")
		if secondIntentID == intentID {
			t.Fatalf("re-request intent id = %q, want new distinct intent", secondIntentID)
		}
		secondRequest := stage4B2BApprovalRequestForIntent(t, admin, secondIntentID)
		if got := text(secondRequest, "status"); got != "pending" {
			t.Fatalf("re-request status = %q, want pending", got)
		}
		if got := text(secondRequest, "flow_id"); got != flowID {
			t.Fatalf("re-request flow_id = %q, want %q", got, flowID)
		}
		secondRejected := stage4B2AReject(t, admin, text(secondRequest, "id"), "cleanup re-request")
		if got := text(secondRejected, "status"); got != "rejected" {
			t.Fatalf("re-request reject status = %q, want rejected", got)
		}
		if got := text(secondRejected, "execution_status"); got != "executed" {
			t.Fatalf("re-request reject execution_status = %q, want executed", got)
		}
		payment = admin.mustGet("/finance/payments/"+allocated.PaymentID, http.StatusOK)
		if got := text(payment, "allocated_amount"); got != "100.0000" {
			t.Fatalf("allocated_amount after second rejection = %q, want 100.0000", got)
		}
		if got := len(stage3KObjects(t, payment, "reversals")); got != 0 {
			t.Fatalf("reversals after second rejection = %d, want 0", got)
		}
		if findItem(stage4BPending(t, admin), "document_id", secondIntentID) != nil {
			t.Fatalf("second rejected unallocation %s still appears in pending list", secondIntentID)
		}
		deactivateFlow(t, flowID)
	})

	// 5. A pending intent blocks duplicate unallocation and new allocations for
	// the same payment; rejecting it clears the block.
	t.Run("pending blocks allocation and duplicate unallocate", func(t *testing.T) {
		if baseFlowID == "" {
			t.Fatal("base payment_unallocate flow missing")
		}
		invoiceAID, _ := createInvoice(t, "stage4b2b-block-invoice-a")
		invoiceBID, _ := createInvoice(t, "stage4b2b-block-invoice-b")
		payment := stage3KCreatePayment(t, admin, "receipt", customerID, "CNY", "", "200.00", today, "stage4b2b-block-payment")
		paymentID := text(payment, "id")
		paymentCode := text(payment, "code")
		if paymentID == "" || paymentCode == "" {
			t.Fatalf("block test payment id/code missing: %v", payment)
		}
		stage3KAllocate(t, admin, paymentID, stage3JAllocation{invoiceID: invoiceAID, amount: "100.00"})

		before := admin.mustGet("/finance/payments/"+paymentID, http.StatusOK)
		if got := text(before, "allocated_amount"); got != "100.0000" {
			t.Fatalf("block payment allocated_amount before = %q, want 100.0000", got)
		}
		if got := text(before, "unallocated_amount"); got != "100.0000" {
			t.Fatalf("block payment unallocated_amount before = %q, want 100.0000", got)
		}
		if got := text(before, "status"); got != "partially_allocated" {
			t.Fatalf("block payment status before = %q, want partially_allocated", got)
		}

		pending := stage4B2BPendingUnallocate(
			t, demoAdmin, paymentID, today, "stage4b2b-block-reason", invoiceAID,
		)
		intentID := stage4B2BExpectPendingUnallocate(t, pending, paymentID, paymentCode, "100.0000", "CNY")

		unallocateBody := stage3KUnallocateBody([]string{invoiceAID}, today, "stage4b2b-block-duplicate")
		demoAdmin.expectError(
			http.MethodPost, "/finance/payments/"+paymentID+"/unallocate", unallocateBody,
			http.StatusConflict, "UNALLOCATE_APPROVAL_PENDING",
		)

		allocateBody := map[string]any{
			"allocations": []map[string]any{
				{"invoice_id": invoiceBID, "amount": "100.00"},
			},
		}
		admin.expectError(
			http.MethodPost, "/finance/payments/"+paymentID+"/allocate", allocateBody,
			http.StatusConflict, "UNALLOCATE_APPROVAL_PENDING",
		)
		blocked := admin.mustGet("/finance/payments/"+paymentID, http.StatusOK)
		if got := text(blocked, "allocated_amount"); got != "100.0000" {
			t.Fatalf("blocked payment allocated_amount = %q, want 100.0000", got)
		}
		if got := len(stage3KObjects(t, blocked, "allocations")); got != 1 {
			t.Fatalf("blocked payment allocations = %d, want 1", got)
		}
		if got := len(stage3KObjects(t, blocked, "reversals")); got != 0 {
			t.Fatalf("blocked payment reversals = %d, want 0", got)
		}
		invoiceB := admin.mustGet("/finance/invoices/"+invoiceBID, http.StatusOK)
		if got := text(invoiceB, "paid_amount"); got != "0.0000" {
			t.Fatalf("invoice B paid_amount after blocked allocation = %q, want 0.0000", got)
		}
		if got := text(invoiceB, "outstanding_amount"); got != "100.0000" {
			t.Fatalf("invoice B outstanding_amount after blocked allocation = %q, want 100.0000", got)
		}
		if got := text(invoiceB, "status"); got != "open" {
			t.Fatalf("invoice B status after blocked allocation = %q, want open", got)
		}
		if got := len(stage3KObjects(t, invoiceB, "allocations")); got != 0 {
			t.Fatalf("invoice B allocations after blocked allocation = %d, want 0", got)
		}

		request := stage4B2BApprovalRequestForIntent(t, admin, intentID)
		blockRejectedRequestID = text(request, "id")
		rejected := stage4B2AReject(t, admin, blockRejectedRequestID, "reject clears allocation block")
		if got := text(rejected, "status"); got != "rejected" {
			t.Fatalf("block reject status = %q, want rejected", got)
		}
		if got := text(rejected, "execution_status"); got != "executed" {
			t.Fatalf("block reject execution_status = %q, want executed", got)
		}

		allocated := admin.mustPost("/finance/payments/"+paymentID+"/allocate", allocateBody, http.StatusOK)
		if got := text(allocated, "allocated_amount"); got != "200.0000" {
			t.Fatalf("allocated_amount after unblocked allocation = %q, want 200.0000", got)
		}
		if got := text(allocated, "status"); got != "allocated" {
			t.Fatalf("payment status after unblocked allocation = %q, want allocated", got)
		}
		after := admin.mustGet("/finance/payments/"+paymentID, http.StatusOK)
		if got := text(after, "allocated_amount"); got != "200.0000" {
			t.Fatalf("payment detail allocated_amount after unblocked allocation = %q, want 200.0000", got)
		}
		if got := text(after, "base_allocated_amount"); got != "200.0000" {
			t.Fatalf("payment detail base_allocated_amount after unblocked allocation = %q, want 200.0000", got)
		}
		if got := text(after, "unallocated_amount"); got != "0.0000" {
			t.Fatalf("payment detail unallocated_amount after unblocked allocation = %q, want 0.0000", got)
		}
		if got := text(after, "status"); got != "allocated" {
			t.Fatalf("payment detail status after unblocked allocation = %q, want allocated", got)
		}
		if got := len(stage3KObjects(t, after, "allocations")); got != 2 {
			t.Fatalf("payment allocations after unblocked allocation = %d, want 2", got)
		}
		if got := len(stage3KObjects(t, after, "reversals")); got != 0 {
			t.Fatalf("payment reversals after unblocked allocation = %d, want 0", got)
		}
		invoiceB = admin.mustGet("/finance/invoices/"+invoiceBID, http.StatusOK)
		if got := text(invoiceB, "paid_amount"); got != "100.0000" {
			t.Fatalf("invoice B paid_amount after allocation = %q, want 100.0000", got)
		}
		if got := text(invoiceB, "outstanding_amount"); got != "0.0000" {
			t.Fatalf("invoice B outstanding_amount after allocation = %q, want 0.0000", got)
		}
		if got := text(invoiceB, "status"); got != "paid" {
			t.Fatalf("invoice B status after allocation = %q, want paid", got)
		}
		if got := len(stage3KObjects(t, invoiceB, "allocations")); got != 1 {
			t.Fatalf("invoice B allocations after allocation = %d, want 1", got)
		}
	})

	// 6. Self approval is blocked: a sole self-user flow fails at request start
	// (APPROVAL_NO_APPROVER); a higher-priority mixed flow containing the
	// requester's user step allows starting after skipping that step, but the
	// requester still gets SELF_APPROVAL on the generic approve action.
	t.Run("self approval blocked", func(t *testing.T) {
		if baseFlowID == "" {
			t.Fatal("base payment_unallocate flow missing")
		}
		sole := createFlow(
			t, "stage4b2b-self-sole-3300", 3300,
			[]map[string]any{stage4BUserStep(1, "Stage 4B2B demo_admin self step", demoAdminID)},
		)
		soleID := text(sole, "id")
		allocated := createAllocated(t, "stage4b2b-self", "100.00")
		beforeVouchers := stage4B2BVoucherTotal(t, admin)

		demoAdmin.expectError(
			http.MethodPost, "/finance/payments/"+allocated.PaymentID+"/unallocate",
			stage3KUnallocateBody([]string{allocated.InvoiceID}, today, "stage4b2b-self-sole"),
			http.StatusConflict, "APPROVAL_NO_APPROVER",
		)
		payment := admin.mustGet("/finance/payments/"+allocated.PaymentID, http.StatusOK)
		if got := text(payment, "allocated_amount"); got != "100.0000" {
			t.Fatalf("allocated_amount after sole self flow = %q, want 100.0000", got)
		}
		if got := len(stage3KObjects(t, payment, "allocations")); got != 1 {
			t.Fatalf("allocations after sole self flow = %d, want 1", got)
		}
		if got := len(stage3KObjects(t, payment, "reversals")); got != 0 {
			t.Fatalf("reversals after sole self flow = %d, want 0", got)
		}
		for _, item := range stage4BPending(t, admin) {
			if text(item, "document_type") == "payment_unallocate" && text(item, "document_code") == allocated.PaymentCode {
				t.Fatalf("sole self flow unexpectedly created pending unallocation request: %v", item)
			}
		}
		for _, request := range listItems(admin, "/approvals/requests?document_type=payment_unallocate&page_size=200", http.StatusOK) {
			if text(request, "document_code") == allocated.PaymentCode {
				t.Fatalf("sole self flow unexpectedly created approval request: %v", request)
			}
		}
		deactivateFlow(t, soleID)

		twoStep := createFlow(
			t, "stage4b2b-self-two-3400", 3400,
			[]map[string]any{
				stage4BUserStep(1, "Stage 4B2B self flow admin step", adminID),
				stage4BUserStep(2, "Stage 4B2B self flow requester step", demoAdminID),
			},
		)
		twoStepID := text(twoStep, "id")
		pending := stage4B2BPendingUnallocate(
			t, demoAdmin, allocated.PaymentID, today, "stage4b2b-self-two", allocated.InvoiceID,
		)
		intentID := stage4B2BExpectPendingUnallocate(t, pending, allocated.PaymentID, allocated.PaymentCode, "100.0000", "CNY")
		request := stage4B2BApprovalRequestForIntent(t, admin, intentID)
		if got := text(request, "flow_id"); got != twoStepID {
			t.Fatalf("self two-step request flow_id = %q, want %q", got, twoStepID)
		}
		if got := stage4BInt(t, request, "current_step"); got != 1 {
			t.Fatalf("self two-step request current_step = %d, want 1", got)
		}
		stage4BExpectActions(t, request, map[int]stage4BExpectedAction{
			2: {action: "skip", actor: demoAdminID},
		})
		requestID := text(request, "id")

		demoAdmin.expectError(
			http.MethodPost, "/approvals/requests/"+requestID+"/approve",
			map[string]any{"comment": "self approve"}, http.StatusForbidden, "SELF_APPROVAL",
		)
		still := admin.mustGet("/approvals/requests/"+requestID, http.StatusOK)
		if got := text(still, "status"); got != "pending" {
			t.Fatalf("self two-step request status after SELF_APPROVAL = %q, want pending", got)
		}
		if got := len(stage4BArray(t, still, "actions")); got != 1 {
			t.Fatalf("self two-step actions after SELF_APPROVAL = %d, want 1 skip only", got)
		}
		payment = admin.mustGet("/finance/payments/"+allocated.PaymentID, http.StatusOK)
		if got := text(payment, "allocated_amount"); got != "100.0000" {
			t.Fatalf("allocated_amount after self approval attempt = %q, want 100.0000", got)
		}
		if got := len(stage3KObjects(t, payment, "reversals")); got != 0 {
			t.Fatalf("reversals after self approval attempt = %d, want 0", got)
		}

		rejected := stage4B2AReject(t, admin, requestID, "self flow cleanup")
		if got := text(rejected, "status"); got != "rejected" {
			t.Fatalf("self two-step reject status = %q, want rejected", got)
		}
		if got := text(rejected, "execution_status"); got != "executed" {
			t.Fatalf("self two-step reject execution_status = %q, want executed", got)
		}
		payment = admin.mustGet("/finance/payments/"+allocated.PaymentID, http.StatusOK)
		if got := text(payment, "allocated_amount"); got != "100.0000" {
			t.Fatalf("allocated_amount after self flow reject = %q, want 100.0000", got)
		}
		if got := len(stage3KObjects(t, payment, "allocations")); got != 1 {
			t.Fatalf("allocations after self flow reject = %d, want 1", got)
		}
		if got := len(stage3KObjects(t, payment, "reversals")); got != 0 {
			t.Fatalf("reversals after self flow reject = %d, want 0", got)
		}
		if findItem(stage4BPending(t, admin), "document_id", intentID) != nil {
			t.Fatalf("self two-step unallocation %s still appears in pending list", intentID)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeVouchers {
			t.Fatalf("self flow voucher total = %d, before = %d, want unchanged", got, beforeVouchers)
		}
		deactivateFlow(t, twoStepID)
	})

	// 7. Concurrent duplicate requests resolve to one pending intent; concurrent
	// approvals execute the reversal exactly once.
	t.Run("concurrent duplicate requests and approvals", func(t *testing.T) {
		if baseFlowID == "" {
			t.Fatal("base payment_unallocate flow missing")
		}
		allocated := createAllocated(t, "stage4b2b-concurrent", "100.00")
		body := stage3KUnallocateBody([]string{allocated.InvoiceID}, today, "stage4b2b-concurrent-reason")

		type rawResult struct {
			status int
			code   string
			data   map[string]any
			err    error
		}
		requestResults := make([]rawResult, 2)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range requestResults {
			wg.Add(1)
			go func(index int) {
				defer wg.Done()
				<-start
				status, code, data, err := stage4BRawPost(demoAdmin, "/finance/payments/"+allocated.PaymentID+"/unallocate", body)
				requestResults[index] = rawResult{status: status, code: code, data: data, err: err}
			}(i)
		}
		close(start)
		wg.Wait()

		created := 0
		conflicted := 0
		var pendingData map[string]any
		for index, result := range requestResults {
			if result.err != nil {
				t.Fatalf("concurrent unallocate %d error: %v", index, result.err)
			}
			switch result.status {
			case http.StatusAccepted:
				created++
				if result.code != "OK" {
					t.Fatalf("concurrent unallocate %d code = %q, want OK", index, result.code)
				}
				if got := text(result.data, "status"); got != "pending_approval" {
					t.Fatalf("concurrent unallocate %d status = %q, want pending_approval", index, got)
				}
				if got := text(result.data, "payment_id"); got != allocated.PaymentID {
					t.Fatalf("concurrent unallocate %d payment_id = %q, want %q", index, got, allocated.PaymentID)
				}
				if !stage4BBool(t, result.data, "approval_pending") {
					t.Fatalf("concurrent unallocate %d approval_pending = false, want true", index)
				}
				pendingData = result.data
			case http.StatusConflict:
				conflicted++
				if result.code != "UNALLOCATE_APPROVAL_PENDING" {
					t.Fatalf("concurrent unallocate %d conflict code = %q, want UNALLOCATE_APPROVAL_PENDING", index, result.code)
				}
			default:
				t.Fatalf("concurrent unallocate %d status = %d, code = %q, want 202 or 409", index, result.status, result.code)
			}
		}
		if created != 1 || conflicted != 1 {
			t.Fatalf("concurrent unallocate created/conflicted = %d/%d, want 1/1", created, conflicted)
		}
		intentID := text(pendingData, "request_id")
		if intentID == "" {
			t.Fatalf("concurrent pending unallocation intent id missing: %v", pendingData)
		}
		requests := stage4BRequests(t, admin, "payment_unallocate", intentID)
		if len(requests) != 1 {
			t.Fatalf("concurrent unallocation approval requests = %d, want 1", len(requests))
		}
		if got := text(requests[0], "status"); got != "pending" {
			t.Fatalf("concurrent unallocation request status = %q, want pending", got)
		}
		if got := text(requests[0], "flow_id"); got != baseFlowID {
			t.Fatalf("concurrent unallocation request flow_id = %q, want %q", got, baseFlowID)
		}

		pendingItems := stage4BPending(t, admin)
		pendingItem := findItem(pendingItems, "document_id", intentID)
		if pendingItem == nil {
			t.Fatalf("pending list for admin missing concurrent unallocation intent %s", intentID)
		}
		approvalRequestID := text(pendingItem, "id")
		if approvalRequestID == "" {
			t.Fatalf("concurrent pending approval request id missing: %v", pendingItem)
		}
		pendingForPayment := 0
		for _, item := range pendingItems {
			if text(item, "document_type") == "payment_unallocate" && text(item, "document_code") == allocated.PaymentCode {
				pendingForPayment++
			}
		}
		if pendingForPayment != 1 {
			t.Fatalf("pending unallocation items for payment %s = %d, want 1", allocated.PaymentCode, pendingForPayment)
		}

		beforeApprove := admin.mustGet("/finance/payments/"+allocated.PaymentID, http.StatusOK)
		if got := text(beforeApprove, "allocated_amount"); got != "100.0000" {
			t.Fatalf("allocated_amount before concurrent approve = %q, want 100.0000", got)
		}
		if got := len(stage3KObjects(t, beforeApprove, "allocations")); got != 1 {
			t.Fatalf("allocations before concurrent approve = %d, want 1", got)
		}
		if got := len(stage3KObjects(t, beforeApprove, "reversals")); got != 0 {
			t.Fatalf("reversals before concurrent approve = %d, want 0", got)
		}

		approveResults := make([]rawResult, 2)
		start = make(chan struct{})
		for i := range approveResults {
			wg.Add(1)
			go func(index int) {
				defer wg.Done()
				<-start
				status, code, data, err := stage4BRawPost(
					admin, "/approvals/requests/"+approvalRequestID+"/approve",
					map[string]any{"comment": "concurrent"},
				)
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
		concurrentApprovalRequestID = approvalRequestID

		after := admin.mustGet("/finance/payments/"+allocated.PaymentID, http.StatusOK)
		if got := text(after, "allocated_amount"); got != "0.0000" {
			t.Fatalf("allocated_amount after concurrent approval = %q, want 0.0000", got)
		}
		if got := text(after, "base_allocated_amount"); got != "0.0000" {
			t.Fatalf("base_allocated_amount after concurrent approval = %q, want 0.0000", got)
		}
		if got := text(after, "unallocated_amount"); got != "100.0000" {
			t.Fatalf("unallocated_amount after concurrent approval = %q, want 100.0000", got)
		}
		if got := text(after, "status"); got != "unallocated" {
			t.Fatalf("payment status after concurrent approval = %q, want unallocated", got)
		}
		if got := len(stage3KObjects(t, after, "allocations")); got != 0 {
			t.Fatalf("payment allocations after concurrent approval = %d, want 0", got)
		}
		reversals := stage3KObjects(t, after, "reversals")
		if len(reversals) != 1 {
			t.Fatalf("payment reversals after concurrent approval = %d, want 1", len(reversals))
		}
		stage4B2BExpectReversal(
			t, reversals[0], allocated.PaymentID, allocated.PaymentCode, allocated.InvoiceID, allocated.InvoiceCode,
			"100.0000", today, "stage4b2b-concurrent-reason", adminID,
		)

		invoice := admin.mustGet("/finance/invoices/"+allocated.InvoiceID, http.StatusOK)
		if got := text(invoice, "paid_amount"); got != "0.0000" {
			t.Fatalf("invoice paid_amount after concurrent approval = %q, want 0.0000", got)
		}
		if got := text(invoice, "outstanding_amount"); got != "100.0000" {
			t.Fatalf("invoice outstanding_amount after concurrent approval = %q, want 100.0000", got)
		}
		if got := text(invoice, "status"); got != "open" {
			t.Fatalf("invoice status after concurrent approval = %q, want open", got)
		}
		if got := len(stage3KObjects(t, invoice, "allocations")); got != 0 {
			t.Fatalf("invoice allocations after concurrent approval = %d, want 0", got)
		}
		if got := len(stage3KObjects(t, invoice, "payment_allocation_reversals")); got != 1 {
			t.Fatalf("invoice payment_allocation_reversals after concurrent approval = %d, want 1", got)
		}
		if findItem(stage4BPending(t, admin), "document_id", intentID) != nil {
			t.Fatalf("concurrent unallocation %s still appears in pending list", intentID)
		}
	})

	// 8. FX receipt unallocation posts an fx_settlement_reversal voucher. Closing
	// the GL period makes approval execution fail without side effects; after
	// reopening, /execute retries once and repeated /execute is idempotent.
	t.Run("execution failure can be retried", func(t *testing.T) {
		flow := createFlow(
			t, "stage4b2b-retry-3500", 3500,
			[]map[string]any{stage4BUserStep(1, "Stage 4B2B retry approver", adminID)},
		)
		flowID := text(flow, "id")

		ensureStage3HStock(t, admin, supplierID, warehouseID, materialID, today)
		_, _, _, invoiceID := stage3JCreateShippedInvoice(
			t, admin, customerID, warehouseID, materialID, vat0ID,
			"1", "100.00", "USD", "7.2", today, "stage4b2b-retry",
		)
		if invoiceID == "" {
			t.Fatal("FX retry invoice id is empty")
		}
		invoiceBefore := admin.mustGet("/finance/invoices/"+invoiceID, http.StatusOK)
		invoiceCode := text(invoiceBefore, "code")
		payment := stage3KCreatePayment(t, admin, "receipt", customerID, "USD", "7.3", "100.00", today, "stage4b2b-retry-payment")
		paymentID := text(payment, "id")
		paymentCode := text(payment, "code")
		if paymentID == "" || paymentCode == "" {
			t.Fatalf("FX retry payment id/code missing: %v", payment)
		}
		stage3KAllocate(t, admin, paymentID, stage3JAllocation{invoiceID: invoiceID, amount: "100.00"})

		beforePayment := admin.mustGet("/finance/payments/"+paymentID, http.StatusOK)
		if got := text(beforePayment, "allocated_amount"); got != "100.0000" {
			t.Fatalf("FX payment allocated_amount before = %q, want 100.0000", got)
		}
		if got := text(beforePayment, "base_allocated_amount"); got != "730.0000" {
			t.Fatalf("FX payment base_allocated_amount before = %q, want 730.0000", got)
		}
		if got := text(beforePayment, "status"); got != "allocated" {
			t.Fatalf("FX payment status before = %q, want allocated", got)
		}
		if got := len(stage3KObjects(t, beforePayment, "allocations")); got != 1 {
			t.Fatalf("FX payment allocations before = %d, want 1", got)
		}
		invoiceBefore = admin.mustGet("/finance/invoices/"+invoiceID, http.StatusOK)
		if got := text(invoiceBefore, "paid_amount"); got != "100.0000" {
			t.Fatalf("FX invoice paid_amount before = %q, want 100.0000", got)
		}
		if got := text(invoiceBefore, "base_paid_amount"); got != "720.0000" {
			t.Fatalf("FX invoice base_paid_amount before = %q, want 720.0000", got)
		}
		if got := text(invoiceBefore, "status"); got != "paid" {
			t.Fatalf("FX invoice status before = %q, want paid", got)
		}

		originalVouchers := stage3KSourceVouchers(stage3KFindVouchers(admin, "fx_settlement", paymentCode, today, today), paymentCode)
		if len(originalVouchers) != 1 {
			t.Fatalf("original FX settlement vouchers = %d, want 1", len(originalVouchers))
		}
		originalVoucher := originalVouchers[0]
		originalSourceID := text(originalVoucher, "source_id")
		if originalSourceID == "" {
			t.Fatal("original FX settlement source_id is empty")
		}
		originalLines := stage3KVoucherLines(t, admin, originalVoucher)
		assertVoucherBalanced(t, originalLines)
		if got := number(t, findLineByAccount(t, originalLines, "1122"), "debit"); !nearlyEqual(got, 10) {
			t.Fatalf("original FX settlement AR debit = %v, want 10", got)
		}
		if got := number(t, findLineByAccount(t, originalLines, "660302"), "credit"); !nearlyEqual(got, 10) {
			t.Fatalf("original FX settlement FX gain credit = %v, want 10", got)
		}

		pending := stage4B2BPendingUnallocate(
			t, demoAdmin, paymentID, today, "stage4b2b-retry-reason", invoiceID,
		)
		intentID := stage4B2BExpectPendingUnallocate(t, pending, paymentID, paymentCode, "100.0000", "USD")
		request := stage4B2BApprovalRequestForIntent(t, admin, intentID)
		if got := text(request, "flow_id"); got != flowID {
			t.Fatalf("retry request flow_id = %q, want %q", got, flowID)
		}
		if got := text(request, "base_amount"); got != "730.0000" {
			t.Fatalf("retry request base_amount = %q, want 730.0000", got)
		}
		requestID := text(request, "id")
		retryApprovalRequestID = requestID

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

		failed := stage4B2AApprove(t, admin, requestID, "approve while period closed")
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

		detail := admin.mustGet("/approvals/requests/"+requestID, http.StatusOK)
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
		listed := stage4BRequests(t, admin, "payment_unallocate", intentID)
		if len(listed) != 1 || text(listed[0], "execution_status") != "failed" {
			t.Fatalf("failed request list = %v, want one failed request", listed)
		}

		paymentAfterFail := admin.mustGet("/finance/payments/"+paymentID, http.StatusOK)
		if got := text(paymentAfterFail, "allocated_amount"); got != "100.0000" {
			t.Fatalf("allocated_amount while execution failed = %q, want 100.0000", got)
		}
		if got := text(paymentAfterFail, "base_allocated_amount"); got != "730.0000" {
			t.Fatalf("base_allocated_amount while execution failed = %q, want 730.0000", got)
		}
		if got := text(paymentAfterFail, "status"); got != "allocated" {
			t.Fatalf("payment status while execution failed = %q, want allocated", got)
		}
		if got := len(stage3KObjects(t, paymentAfterFail, "allocations")); got != 1 {
			t.Fatalf("payment allocations while execution failed = %d, want 1", got)
		}
		if got := len(stage3KObjects(t, paymentAfterFail, "reversals")); got != 0 {
			t.Fatalf("payment reversals while execution failed = %d, want 0", got)
		}
		invoiceAfterFail := admin.mustGet("/finance/invoices/"+invoiceID, http.StatusOK)
		if got := text(invoiceAfterFail, "paid_amount"); got != "100.0000" {
			t.Fatalf("invoice paid_amount while execution failed = %q, want 100.0000", got)
		}
		if got := text(invoiceAfterFail, "status"); got != "paid" {
			t.Fatalf("invoice status while execution failed = %q, want paid", got)
		}
		if got := len(stage3KSourceVouchers(stage3KFindVouchers(admin, "fx_settlement_reversal", paymentCode, today, today), paymentCode)); got != 0 {
			t.Fatalf("FX reversal vouchers while execution failed = %d, want 0", got)
		}
		if got := len(stage3KSourceVouchers(stage3KFindVouchers(admin, "fx_settlement", paymentCode, today, today), paymentCode)); got != 1 {
			t.Fatalf("original FX settlement vouchers while execution failed = %d, want 1", got)
		}

		// The failed intent remains pending and keeps blocking new unallocations.
		demoAdmin.expectError(
			http.MethodPost, "/finance/payments/"+paymentID+"/unallocate",
			stage3KUnallocateBody([]string{invoiceID}, today, "stage4b2b-retry-duplicate"),
			http.StatusConflict, "UNALLOCATE_APPROVAL_PENDING",
		)

		admin.mustPost("/finance/periods/"+periodID+"/reopen", nil, http.StatusOK)
		reopened = true

		retried := stage4B2AExecute(t, admin, requestID)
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

		paymentAfter := admin.mustGet("/finance/payments/"+paymentID, http.StatusOK)
		if got := text(paymentAfter, "allocated_amount"); got != "0.0000" {
			t.Fatalf("allocated_amount after retry = %q, want 0.0000", got)
		}
		if got := text(paymentAfter, "base_allocated_amount"); got != "0.0000" {
			t.Fatalf("base_allocated_amount after retry = %q, want 0.0000", got)
		}
		if got := text(paymentAfter, "unallocated_amount"); got != "100.0000" {
			t.Fatalf("unallocated_amount after retry = %q, want 100.0000", got)
		}
		if got := text(paymentAfter, "status"); got != "unallocated" {
			t.Fatalf("payment status after retry = %q, want unallocated", got)
		}
		if got := len(stage3KObjects(t, paymentAfter, "allocations")); got != 0 {
			t.Fatalf("payment allocations after retry = %d, want 0", got)
		}
		reversals := stage3KObjects(t, paymentAfter, "reversals")
		if len(reversals) != 1 {
			t.Fatalf("payment reversals after retry = %d, want 1", len(reversals))
		}
		reversal := reversals[0]
		if got := text(reversal, "payment_id"); got != paymentID {
			t.Fatalf("retry reversal payment_id = %q, want %q", got, paymentID)
		}
		if got := text(reversal, "payment_code"); got != paymentCode {
			t.Fatalf("retry reversal payment_code = %q, want %q", got, paymentCode)
		}
		if got := text(reversal, "invoice_id"); got != invoiceID {
			t.Fatalf("retry reversal invoice_id = %q, want %q", got, invoiceID)
		}
		if got := text(reversal, "invoice_code"); got != invoiceCode {
			t.Fatalf("retry reversal invoice_code = %q, want %q", got, invoiceCode)
		}
		if got := text(reversal, "amount"); got != "100.0000" {
			t.Fatalf("retry reversal amount = %q, want 100.0000", got)
		}
		if got := text(reversal, "base_amount"); got != "730.0000" {
			t.Fatalf("retry reversal base_amount = %q, want 730.0000", got)
		}
		if got := text(reversal, "invoice_base_amount"); got != "720.0000" {
			t.Fatalf("retry reversal invoice_base_amount = %q, want 720.0000", got)
		}
		if got := text(reversal, "reversal_date"); got != today {
			t.Fatalf("retry reversal reversal_date = %q, want %q", got, today)
		}
		if got := text(reversal, "reason"); got != "stage4b2b-retry-reason" {
			t.Fatalf("retry reversal reason = %q, want stage4b2b-retry-reason", got)
		}
		if got := text(reversal, "created_by"); got != adminID {
			t.Fatalf("retry reversal created_by = %q, want %q", got, adminID)
		}
		codes := stage3KStringArray(t, reversal, "fx_reversal_voucher_codes")
		if len(codes) != 1 {
			t.Fatalf("retry reversal fx_reversal_voucher_codes = %v, want 1", codes)
		}
		reversalVoucher := stage3KFindVoucherByCode(t, admin, codes[0])
		if got := text(reversalVoucher, "voucher_type"); got != "fx_settlement_reversal" {
			t.Fatalf("reversal voucher type = %q, want fx_settlement_reversal", got)
		}
		if got := text(reversalVoucher, "source_type"); got != "fx_settlement_reversal" {
			t.Fatalf("reversal voucher source_type = %q, want fx_settlement_reversal", got)
		}
		if got := text(reversalVoucher, "source_code"); got != paymentCode {
			t.Fatalf("reversal voucher source_code = %q, want %q", got, paymentCode)
		}
		if got := text(reversalVoucher, "source_id"); got != originalSourceID {
			t.Fatalf("reversal voucher source_id = %q, want %q", got, originalSourceID)
		}
		if !strings.Contains(text(reversalVoucher, "memo"), "汇兑结算反核销") {
			t.Fatalf("reversal voucher memo = %q, want 汇兑结算反核销", text(reversalVoucher, "memo"))
		}
		reversalLines := stage3KVoucherLines(t, admin, reversalVoucher)
		assertVoucherBalanced(t, reversalLines)
		stage3KAssertOppositeVoucherLines(t, originalLines, reversalLines)
		if got := number(t, findLineByAccount(t, reversalLines, "660301"), "debit"); !nearlyEqual(got, 10) {
			t.Fatalf("reversal voucher FX loss debit = %v, want 10", got)
		}
		if got := number(t, findLineByAccount(t, reversalLines, "1122"), "credit"); !nearlyEqual(got, 10) {
			t.Fatalf("reversal voucher AR credit = %v, want 10", got)
		}
		originalAfter := stage3KSourceVouchers(stage3KFindVouchers(admin, "fx_settlement", paymentCode, today, today), paymentCode)
		if len(originalAfter) != 1 {
			t.Fatalf("original FX settlement vouchers after retry = %d, want 1", len(originalAfter))
		}
		if got := text(originalAfter[0], "status"); got != "posted" {
			t.Fatalf("original FX settlement voucher status after retry = %q, want posted", got)
		}
		if got := len(stage3KSourceVouchers(stage3KFindVouchers(admin, "fx_settlement_reversal", paymentCode, today, today), paymentCode)); got != 1 {
			t.Fatalf("FX reversal vouchers after retry = %d, want 1", got)
		}

		invoiceAfter := admin.mustGet("/finance/invoices/"+invoiceID, http.StatusOK)
		if got := text(invoiceAfter, "paid_amount"); got != "0.0000" {
			t.Fatalf("invoice paid_amount after retry = %q, want 0.0000", got)
		}
		if got := text(invoiceAfter, "base_paid_amount"); got != "0.0000" {
			t.Fatalf("invoice base_paid_amount after retry = %q, want 0.0000", got)
		}
		if got := text(invoiceAfter, "outstanding_amount"); got != "100.0000" {
			t.Fatalf("invoice outstanding_amount after retry = %q, want 100.0000", got)
		}
		if got := text(invoiceAfter, "status"); got != "open" {
			t.Fatalf("invoice status after retry = %q, want open", got)
		}
		if got := len(stage3KObjects(t, invoiceAfter, "allocations")); got != 0 {
			t.Fatalf("invoice allocations after retry = %d, want 0", got)
		}
		if got := len(stage3KObjects(t, invoiceAfter, "payment_allocation_reversals")); got != 1 {
			t.Fatalf("invoice payment_allocation_reversals after retry = %d, want 1", got)
		}

		again := stage4B2AExecute(t, admin, requestID)
		if got := text(again, "status"); got != "approved" {
			t.Fatalf("second execute status = %q, want approved", got)
		}
		if got := text(again, "execution_status"); got != "executed" {
			t.Fatalf("second execute execution_status = %q, want executed", got)
		}
		if got := text(again, "executed_at"); got != retriedAt {
			t.Fatalf("second execute executed_at = %q, want unchanged %q", got, retriedAt)
		}
		paymentAfterAgain := admin.mustGet("/finance/payments/"+paymentID, http.StatusOK)
		if got := len(stage3KObjects(t, paymentAfterAgain, "allocations")); got != 0 {
			t.Fatalf("payment allocations after second execute = %d, want 0", got)
		}
		if got := len(stage3KObjects(t, paymentAfterAgain, "reversals")); got != 1 {
			t.Fatalf("payment reversals after second execute = %d, want 1", got)
		}
		if got := len(stage3KSourceVouchers(stage3KFindVouchers(admin, "fx_settlement_reversal", paymentCode, today, today), paymentCode)); got != 1 {
			t.Fatalf("FX reversal vouchers after second execute = %d, want 1", got)
		}
		// Re-allocate the reversed payment so the invoice is settled again;
		// later period closes in this test then have no open USD invoice to
		// revalue (the dedicated database has no USD closing rate).
		stage3KAllocate(t, admin, paymentID, stage3JAllocation{invoiceID: invoiceID, amount: "100.00"})
		deactivateFlow(t, flowID)
	})

	// 9. Cancelling a pending request marks it cancelled, releases the payment
	// block without financial side effects, and allows a fresh request; a
	// cancelled request cannot be cancelled/approved/executed again.
	t.Run("cancel pending request releases block", func(t *testing.T) {
		if baseFlowID == "" {
			t.Fatal("base payment_unallocate flow missing")
		}
		allocated := createAllocated(t, "stage4b2b-cancel-pending", "100.00")
		beforeVouchers := stage4B2BVoucherTotal(t, admin)

		pending := stage4B2BPendingUnallocate(
			t, demoAdmin, allocated.PaymentID, today, "stage4b2b-cancel-pending-reason", allocated.InvoiceID,
		)
		intentID := stage4B2BExpectPendingUnallocate(t, pending, allocated.PaymentID, allocated.PaymentCode, "100.0000", "CNY")
		request := stage4B2BApprovalRequestForIntent(t, admin, intentID)
		requestID := text(request, "id")
		cancelledPendingRequestID = requestID
		cancelPath := "/approvals/requests/" + requestID + "/cancel"

		admin.expectError(
			http.MethodPost, cancelPath, map[string]any{"comment": "   "},
			http.StatusBadRequest, "REASON_REQUIRED",
		)
		still := admin.mustGet("/approvals/requests/"+requestID, http.StatusOK)
		if got := text(still, "status"); got != "pending" {
			t.Fatalf("request status after empty cancel comment = %q, want pending", got)
		}
		if got := len(stage4BArray(t, still, "actions")); got != 0 {
			t.Fatalf("request actions after empty cancel comment = %d, want 0", got)
		}

		cancelled := admin.mustPost(cancelPath, map[string]any{"comment": "abandon pending unallocate"}, http.StatusOK)
		if got := text(cancelled, "status"); got != "cancelled" {
			t.Fatalf("cancelled request status = %q, want cancelled", got)
		}
		if got := text(cancelled, "execution_status"); got != "executed" {
			t.Fatalf("cancelled request execution_status = %q, want executed", got)
		}
		if got := text(cancelled, "execution_error"); got != "" {
			t.Fatalf("cancelled request execution_error = %q, want empty", got)
		}
		if got := text(cancelled, "executed_by"); got != adminID {
			t.Fatalf("cancelled request executed_by = %q, want %q", got, adminID)
		}
		if text(cancelled, "executed_at") == "" {
			t.Fatal("cancelled request executed_at is empty")
		}
		actions := stage4BArray(t, cancelled, "actions")
		if len(actions) != 1 {
			t.Fatalf("cancelled request actions = %d, want 1", len(actions))
		}
		action, _ := actions[0].(map[string]any)
		if got := text(action, "action"); got != "cancel" {
			t.Fatalf("cancelled request action = %q, want cancel", got)
		}
		if got := text(action, "actor_id"); got != adminID {
			t.Fatalf("cancelled request action actor_id = %q, want %q", got, adminID)
		}
		if got := text(action, "comment"); got != "abandon pending unallocate" {
			t.Fatalf("cancelled request action comment = %q, want abandon pending unallocate", got)
		}

		payment := admin.mustGet("/finance/payments/"+allocated.PaymentID, http.StatusOK)
		if got := text(payment, "allocated_amount"); got != "100.0000" {
			t.Fatalf("allocated_amount after cancel = %q, want 100.0000", got)
		}
		if got := text(payment, "unallocated_amount"); got != "0.0000" {
			t.Fatalf("unallocated_amount after cancel = %q, want 0.0000", got)
		}
		if got := text(payment, "status"); got != "allocated" {
			t.Fatalf("payment status after cancel = %q, want allocated", got)
		}
		if got := len(stage3KObjects(t, payment, "allocations")); got != 1 {
			t.Fatalf("payment allocations after cancel = %d, want 1", got)
		}
		if got := len(stage3KObjects(t, payment, "reversals")); got != 0 {
			t.Fatalf("payment reversals after cancel = %d, want 0", got)
		}
		invoice := admin.mustGet("/finance/invoices/"+allocated.InvoiceID, http.StatusOK)
		if got := text(invoice, "paid_amount"); got != "100.0000" {
			t.Fatalf("invoice paid_amount after cancel = %q, want 100.0000", got)
		}
		if got := text(invoice, "status"); got != "paid" {
			t.Fatalf("invoice status after cancel = %q, want paid", got)
		}
		if got := len(stage3KObjects(t, invoice, "allocations")); got != 1 {
			t.Fatalf("invoice allocations after cancel = %d, want 1", got)
		}
		if got := len(stage3KObjects(t, invoice, "payment_allocation_reversals")); got != 0 {
			t.Fatalf("invoice reversals after cancel = %d, want 0", got)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeVouchers {
			t.Fatalf("cancelled unallocate voucher total = %d, before = %d, want unchanged", got, beforeVouchers)
		}
		if findItem(stage4BPending(t, admin), "document_id", intentID) != nil {
			t.Fatalf("cancelled unallocation %s still appears in pending list", intentID)
		}

		admin.expectError(http.MethodPost, cancelPath, map[string]any{"comment": "again"}, http.StatusConflict, "INVALID_STATUS")
		admin.expectError(
			http.MethodPost, "/approvals/requests/"+requestID+"/approve",
			map[string]any{"comment": "late approve"}, http.StatusConflict, "INVALID_STATUS",
		)
		admin.expectError(http.MethodPost, "/approvals/requests/"+requestID+"/execute", nil, http.StatusConflict, "INVALID_STATUS")

		// The cancelled intent no longer blocks the payment: a fresh request can
		// be created and approved.
		second := stage4B2BPendingUnallocate(
			t, demoAdmin, allocated.PaymentID, today, "stage4b2b-cancel-pending-2", allocated.InvoiceID,
		)
		secondIntentID := stage4B2BExpectPendingUnallocate(t, second, allocated.PaymentID, allocated.PaymentCode, "100.0000", "CNY")
		if secondIntentID == intentID {
			t.Fatalf("re-request after cancel intent id = %q, want new distinct intent", secondIntentID)
		}
		secondRequest := stage4B2BApprovalRequestForIntent(t, admin, secondIntentID)
		secondRequestID := text(secondRequest, "id")
		approved := stage4B2AApprove(t, admin, secondRequestID, "approve after cancel")
		if got := text(approved, "status"); got != "approved" {
			t.Fatalf("post-cancel approve status = %q, want approved", got)
		}
		if got := text(approved, "execution_status"); got != "executed" {
			t.Fatalf("post-cancel approve execution_status = %q, want executed", got)
		}
		admin.expectError(
			http.MethodPost, "/approvals/requests/"+secondRequestID+"/cancel",
			map[string]any{"comment": "too late"}, http.StatusConflict, "INVALID_STATUS",
		)
		payment = admin.mustGet("/finance/payments/"+allocated.PaymentID, http.StatusOK)
		if got := text(payment, "allocated_amount"); got != "0.0000" {
			t.Fatalf("allocated_amount after post-cancel approve = %q, want 0.0000", got)
		}
		if got := len(stage3KObjects(t, payment, "reversals")); got != 1 {
			t.Fatalf("payment reversals after post-cancel approve = %d, want 1", got)
		}
	})

	// 10. Idempotency-Key on the 202 pending path replays the same 202 without
	// creating a second intent/approval request; a different payload with the
	// same key returns IDEMPOTENCY_CONFLICT.
	t.Run("idempotency on pending unallocate", func(t *testing.T) {
		if baseFlowID == "" {
			t.Fatal("base payment_unallocate flow missing")
		}
		allocated := createAllocated(t, "stage4b2b-idem", "100.00")
		beforeVouchers := stage4B2BVoucherTotal(t, admin)
		path := "/finance/payments/" + allocated.PaymentID + "/unallocate"
		body := stage3KUnallocateBody([]string{allocated.InvoiceID}, today, "stage4b2b-idem-reason")
		headers := stage4AHeaders(stage4AUnique("stage4b2b-idem-key"))

		status, first := demoAdmin.postWithHeaders(path, body, headers)
		if status != http.StatusAccepted || first.Code != "OK" {
			t.Fatalf("first idempotent unallocate status/code = %d/%q, want 202/OK, payload = %v", status, first.Code, first)
		}
		intentID := stage4B2BExpectPendingUnallocate(t, first.Data, allocated.PaymentID, allocated.PaymentCode, "100.0000", "CNY")

		status, replay := demoAdmin.postWithHeaders(path, body, headers)
		if status != http.StatusAccepted || replay.Code != "OK" {
			t.Fatalf("replayed unallocate status/code = %d/%q, want 202/OK, payload = %v", status, replay.Code, replay)
		}
		if got := text(replay.Data, "request_id"); got != intentID {
			t.Fatalf("replayed request_id = %q, want %q", got, intentID)
		}
		if got := text(replay.Data, "payment_id"); got != allocated.PaymentID {
			t.Fatalf("replayed payment_id = %q, want %q", got, allocated.PaymentID)
		}
		if got := text(replay.Data, "payment_code"); got != allocated.PaymentCode {
			t.Fatalf("replayed payment_code = %q, want %q", got, allocated.PaymentCode)
		}
		if got := text(replay.Data, "status"); got != "pending_approval" {
			t.Fatalf("replayed status = %q, want pending_approval", got)
		}
		if got := text(replay.Data, "amount"); got != "100.0000" {
			t.Fatalf("replayed amount = %q, want 100.0000", got)
		}
		if !stage4BBool(t, replay.Data, "approval_pending") {
			t.Fatal("replayed approval_pending = false, want true")
		}

		requests := stage4BRequests(t, admin, "payment_unallocate", intentID)
		if len(requests) != 1 {
			t.Fatalf("approval requests after idempotent replay = %d, want 1", len(requests))
		}
		if got := text(requests[0], "status"); got != "pending" {
			t.Fatalf("idempotent approval request status = %q, want pending", got)
		}
		pendingForPayment := 0
		for _, item := range stage4BPending(t, admin) {
			if text(item, "document_type") == "payment_unallocate" && text(item, "document_code") == allocated.PaymentCode {
				pendingForPayment++
			}
		}
		if pendingForPayment != 1 {
			t.Fatalf("pending unallocation items after replay = %d, want 1", pendingForPayment)
		}

		conflictBody := stage3KUnallocateBody([]string{allocated.InvoiceID}, today, "stage4b2b-idem-reason-different")
		status, conflict := demoAdmin.postWithHeaders(path, conflictBody, headers)
		if status != http.StatusConflict || conflict.Code != "IDEMPOTENCY_CONFLICT" {
			t.Fatalf("same-key different payload status/code = %d/%q, want 409/IDEMPOTENCY_CONFLICT, payload = %v", status, conflict.Code, conflict)
		}
		requestsAfterConflict := stage4BRequests(t, admin, "payment_unallocate", intentID)
		if len(requestsAfterConflict) != 1 {
			t.Fatalf("approval requests after idempotency conflict = %d, want 1", len(requestsAfterConflict))
		}
		pendingAfterConflict := 0
		for _, item := range stage4BPending(t, admin) {
			if text(item, "document_type") == "payment_unallocate" && text(item, "document_code") == allocated.PaymentCode {
				pendingAfterConflict++
			}
		}
		if pendingAfterConflict != 1 {
			t.Fatalf("pending unallocation items after conflict = %d, want 1", pendingAfterConflict)
		}

		payment := admin.mustGet("/finance/payments/"+allocated.PaymentID, http.StatusOK)
		if got := text(payment, "allocated_amount"); got != "100.0000" {
			t.Fatalf("allocated_amount after idempotent requests = %q, want 100.0000", got)
		}
		if got := len(stage3KObjects(t, payment, "allocations")); got != 1 {
			t.Fatalf("payment allocations after idempotent requests = %d, want 1", got)
		}
		if got := len(stage3KObjects(t, payment, "reversals")); got != 0 {
			t.Fatalf("payment reversals after idempotent requests = %d, want 0", got)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeVouchers {
			t.Fatalf("idempotent pending unallocate voucher total = %d, before = %d, want unchanged", got, beforeVouchers)
		}

		rejected := stage4B2AReject(t, admin, text(requests[0], "id"), "idempotency cleanup")
		if got := text(rejected, "status"); got != "rejected" {
			t.Fatalf("idempotency cleanup request status = %q, want rejected", got)
		}
		if got := text(rejected, "execution_status"); got != "executed" {
			t.Fatalf("idempotency cleanup execution_status = %q, want executed", got)
		}
	})

	// 11. An approved request whose execution failed can be cancelled: the
	// request becomes cancelled/executed, the intent is cancelled with no
	// reversal/GL side effects, the payment block is released, and a new
	// request can be created after the period reopens.
	t.Run("cancel approved failed execution releases block", func(t *testing.T) {
		if baseFlowID == "" {
			t.Fatal("base payment_unallocate flow missing")
		}
		ensureStage3HStock(t, admin, supplierID, warehouseID, materialID, today)
		_, _, _, invoiceID := stage3JCreateShippedInvoice(
			t, admin, customerID, warehouseID, materialID, vat0ID,
			"1", "100.00", "USD", "7.2", today, "stage4b2b-cancel-fail",
		)
		if invoiceID == "" {
			t.Fatal("FX cancel-fail invoice id is empty")
		}
		payment := stage3KCreatePayment(t, admin, "receipt", customerID, "USD", "7.3", "100.00", today, "stage4b2b-cancel-fail-payment")
		paymentID := text(payment, "id")
		paymentCode := text(payment, "code")
		if paymentID == "" || paymentCode == "" {
			t.Fatalf("FX cancel-fail payment id/code missing: %v", payment)
		}
		stage3KAllocate(t, admin, paymentID, stage3JAllocation{invoiceID: invoiceID, amount: "100.00"})

		originalVouchers := stage3KSourceVouchers(stage3KFindVouchers(admin, "fx_settlement", paymentCode, today, today), paymentCode)
		if len(originalVouchers) != 1 {
			t.Fatalf("cancel-fail original FX settlement vouchers = %d, want 1", len(originalVouchers))
		}

		pending := stage4B2BPendingUnallocate(
			t, demoAdmin, paymentID, today, "stage4b2b-cancel-fail-reason", invoiceID,
		)
		intentID := stage4B2BExpectPendingUnallocate(t, pending, paymentID, paymentCode, "100.0000", "USD")
		request := stage4B2BApprovalRequestForIntent(t, admin, intentID)
		requestID := text(request, "id")
		cancelPath := "/approvals/requests/" + requestID + "/cancel"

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
		// Capture the voucher count after the period close so any period-close
		// revaluation vouchers do not affect the cancellation comparison.
		beforeVouchers := stage4B2BVoucherTotal(t, admin)

		failed := stage4B2AApprove(t, admin, requestID, "approve while period closed")
		if got := text(failed, "status"); got != "approved" {
			t.Fatalf("failed-execution request status = %q, want approved", got)
		}
		if got := text(failed, "execution_status"); got != "failed" {
			t.Fatalf("failed-execution execution_status = %q, want failed", got)
		}
		if !strings.Contains(strings.ToLower(text(failed, "execution_error")), "period") {
			t.Fatalf("failed-execution execution_error = %q, want period-closed detail", text(failed, "execution_error"))
		}

		// While the request is approved/failed the intent keeps blocking.
		demoAdmin.expectError(
			http.MethodPost, "/finance/payments/"+paymentID+"/unallocate",
			stage3KUnallocateBody([]string{invoiceID}, today, "stage4b2b-cancel-fail-blocked"),
			http.StatusConflict, "UNALLOCATE_APPROVAL_PENDING",
		)

		admin.expectError(
			http.MethodPost, cancelPath, map[string]any{"comment": "  "},
			http.StatusBadRequest, "REASON_REQUIRED",
		)
		still := admin.mustGet("/approvals/requests/"+requestID, http.StatusOK)
		if got := text(still, "status"); got != "approved" {
			t.Fatalf("request status after empty failed cancel = %q, want approved", got)
		}
		if got := text(still, "execution_status"); got != "failed" {
			t.Fatalf("request execution_status after empty failed cancel = %q, want failed", got)
		}

		cancelled := admin.mustPost(cancelPath, map[string]any{"comment": "abandon failed unallocate"}, http.StatusOK)
		if got := text(cancelled, "status"); got != "cancelled" {
			t.Fatalf("failed-cancel request status = %q, want cancelled", got)
		}
		if got := text(cancelled, "execution_status"); got != "executed" {
			t.Fatalf("failed-cancel execution_status = %q, want executed", got)
		}
		if got := text(cancelled, "execution_error"); got != "" {
			t.Fatalf("failed-cancel execution_error = %q, want empty", got)
		}
		if got := text(cancelled, "executed_by"); got != adminID {
			t.Fatalf("failed-cancel executed_by = %q, want %q", got, adminID)
		}
		if text(cancelled, "executed_at") == "" {
			t.Fatal("failed-cancel executed_at is empty")
		}
		actions := stage4BArray(t, cancelled, "actions")
		if len(actions) != 2 {
			t.Fatalf("failed-cancel actions = %d, want 2 (approve + cancel)", len(actions))
		}
		cancelAction, _ := actions[1].(map[string]any)
		if got := text(cancelAction, "action"); got != "cancel" {
			t.Fatalf("failed-cancel action = %q, want cancel", got)
		}
		if got := text(cancelAction, "actor_id"); got != adminID {
			t.Fatalf("failed-cancel action actor_id = %q, want %q", got, adminID)
		}
		if got := text(cancelAction, "comment"); got != "abandon failed unallocate" {
			t.Fatalf("failed-cancel action comment = %q, want abandon failed unallocate", got)
		}
		cancelledFailedRequestID = requestID

		paymentAfter := admin.mustGet("/finance/payments/"+paymentID, http.StatusOK)
		if got := text(paymentAfter, "allocated_amount"); got != "100.0000" {
			t.Fatalf("allocated_amount after failed cancel = %q, want 100.0000", got)
		}
		if got := text(paymentAfter, "base_allocated_amount"); got != "730.0000" {
			t.Fatalf("base_allocated_amount after failed cancel = %q, want 730.0000", got)
		}
		if got := text(paymentAfter, "status"); got != "allocated" {
			t.Fatalf("payment status after failed cancel = %q, want allocated", got)
		}
		if got := len(stage3KObjects(t, paymentAfter, "allocations")); got != 1 {
			t.Fatalf("payment allocations after failed cancel = %d, want 1", got)
		}
		if got := len(stage3KObjects(t, paymentAfter, "reversals")); got != 0 {
			t.Fatalf("payment reversals after failed cancel = %d, want 0", got)
		}
		invoiceAfter := admin.mustGet("/finance/invoices/"+invoiceID, http.StatusOK)
		if got := text(invoiceAfter, "paid_amount"); got != "100.0000" {
			t.Fatalf("invoice paid_amount after failed cancel = %q, want 100.0000", got)
		}
		if got := text(invoiceAfter, "status"); got != "paid" {
			t.Fatalf("invoice status after failed cancel = %q, want paid", got)
		}
		if got := len(stage3KObjects(t, invoiceAfter, "allocations")); got != 1 {
			t.Fatalf("invoice allocations after failed cancel = %d, want 1", got)
		}
		if got := len(stage3KObjects(t, invoiceAfter, "payment_allocation_reversals")); got != 0 {
			t.Fatalf("invoice reversals after failed cancel = %d, want 0", got)
		}
		if got := len(stage3KSourceVouchers(stage3KFindVouchers(admin, "fx_settlement_reversal", paymentCode, today, today), paymentCode)); got != 0 {
			t.Fatalf("FX reversal vouchers after failed cancel = %d, want 0", got)
		}
		if got := len(stage3KSourceVouchers(stage3KFindVouchers(admin, "fx_settlement", paymentCode, today, today), paymentCode)); got != 1 {
			t.Fatalf("original FX settlement vouchers after failed cancel = %d, want 1", got)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeVouchers {
			t.Fatalf("failed-cancel voucher total = %d, before = %d, want unchanged", got, beforeVouchers)
		}
		if findItem(stage4BPending(t, admin), "document_id", intentID) != nil {
			t.Fatalf("cancelled failed unallocation %s still appears in pending list", intentID)
		}

		admin.expectError(http.MethodPost, cancelPath, map[string]any{"comment": "again"}, http.StatusConflict, "INVALID_STATUS")
		admin.expectError(
			http.MethodPost, "/approvals/requests/"+requestID+"/approve",
			map[string]any{"comment": "late approve"}, http.StatusConflict, "INVALID_STATUS",
		)
		admin.expectError(http.MethodPost, "/approvals/requests/"+requestID+"/execute", nil, http.StatusConflict, "INVALID_STATUS")

		admin.mustPost("/finance/periods/"+periodID+"/reopen", nil, http.StatusOK)
		reopened = true

		second := stage4B2BPendingUnallocate(
			t, demoAdmin, paymentID, today, "stage4b2b-cancel-fail-reason-2", invoiceID,
		)
		secondIntentID := stage4B2BExpectPendingUnallocate(t, second, paymentID, paymentCode, "100.0000", "USD")
		if secondIntentID == intentID {
			t.Fatalf("re-request after failed cancel intent id = %q, want new distinct intent", secondIntentID)
		}
		secondRequest := stage4B2BApprovalRequestForIntent(t, admin, secondIntentID)
		secondRejected := stage4B2AReject(t, admin, text(secondRequest, "id"), "cleanup failed-cancel re-request")
		if got := text(secondRejected, "status"); got != "rejected" {
			t.Fatalf("re-request after failed cancel status = %q, want rejected", got)
		}
		paymentAfter = admin.mustGet("/finance/payments/"+paymentID, http.StatusOK)
		if got := len(stage3KObjects(t, paymentAfter, "allocations")); got != 1 {
			t.Fatalf("payment allocations after failed-cancel cleanup = %d, want 1", got)
		}
		if got := len(stage3KObjects(t, paymentAfter, "reversals")); got != 0 {
			t.Fatalf("payment reversals after failed-cancel cleanup = %d, want 0", got)
		}
	})

	// 12. Executing and cancelling the same approved/failed request
	// concurrently is serialized by the approval request action lock: exactly
	// one action wins and a cancelled request never carries a reversal or FX
	// reversal voucher.
	t.Run("concurrent execute and cancel settle one outcome", func(t *testing.T) {
		if baseFlowID == "" {
			t.Fatal("base payment_unallocate flow missing")
		}
		ensureStage3HStock(t, admin, supplierID, warehouseID, materialID, today)
		_, _, _, invoiceID := stage3JCreateShippedInvoice(
			t, admin, customerID, warehouseID, materialID, vat0ID,
			"1", "100.00", "USD", "7.2", today, "stage4b2b-race",
		)
		if invoiceID == "" {
			t.Fatal("race FX invoice id is empty")
		}
		invoiceCode := text(admin.mustGet("/finance/invoices/"+invoiceID, http.StatusOK), "code")
		payment := stage3KCreatePayment(t, admin, "receipt", customerID, "USD", "7.3", "100.00", today, "stage4b2b-race-payment")
		paymentID := text(payment, "id")
		paymentCode := text(payment, "code")
		if paymentID == "" || paymentCode == "" {
			t.Fatalf("race FX payment id/code missing: %v", payment)
		}
		stage3KAllocate(t, admin, paymentID, stage3JAllocation{invoiceID: invoiceID, amount: "100.00"})
		if got := len(stage3KSourceVouchers(stage3KFindVouchers(admin, "fx_settlement", paymentCode, today, today), paymentCode)); got != 1 {
			t.Fatalf("race original FX settlement vouchers = %d, want 1", got)
		}

		pending := stage4B2BPendingUnallocate(
			t, demoAdmin, paymentID, today, "stage4b2b-race-reason", invoiceID,
		)
		intentID := stage4B2BExpectPendingUnallocate(t, pending, paymentID, paymentCode, "100.0000", "USD")
		request := stage4B2BApprovalRequestForIntent(t, admin, intentID)
		requestID := text(request, "id")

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
		failed := stage4B2AApprove(t, admin, requestID, "approve while closed for race")
		if got := text(failed, "status"); got != "approved" {
			t.Fatalf("race setup request status = %q, want approved", got)
		}
		if got := text(failed, "execution_status"); got != "failed" {
			t.Fatalf("race setup execution_status = %q, want failed", got)
		}
		admin.mustPost("/finance/periods/"+periodID+"/reopen", nil, http.StatusOK)
		reopened = true

		type raceResult struct {
			index  int
			status int
			code   string
			data   map[string]any
			err    error
		}
		results := make([]raceResult, 2)
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			status, code, data, err := stage4BRawPost(admin, "/approvals/requests/"+requestID+"/execute", nil)
			results[0] = raceResult{index: 0, status: status, code: code, data: data, err: err}
		}()
		go func() {
			defer wg.Done()
			<-start
			status, code, data, err := stage4BRawPost(
				admin, "/approvals/requests/"+requestID+"/cancel",
				map[string]any{"comment": "race cancel"},
			)
			results[1] = raceResult{index: 1, status: status, code: code, data: data, err: err}
		}()
		close(start)
		wg.Wait()

		winner := ""
		okCount, conflictCount := 0, 0
		for _, result := range results {
			if result.err != nil {
				t.Fatalf("race action %d error: %v", result.index, result.err)
			}
			switch result.status {
			case http.StatusOK:
				okCount++
				if result.code != "OK" {
					t.Fatalf("race action %d code = %q, want OK", result.index, result.code)
				}
				if got := text(result.data, "execution_status"); got != "executed" {
					t.Fatalf("race action %d execution_status = %q, want executed", result.index, got)
				}
				if result.index == 0 {
					if got := text(result.data, "status"); got != "approved" {
						t.Fatalf("race execute winner status = %q, want approved", got)
					}
					winner = "execute"
				} else {
					if got := text(result.data, "status"); got != "cancelled" {
						t.Fatalf("race cancel winner status = %q, want cancelled", got)
					}
					winner = "cancel"
				}
			case http.StatusConflict:
				conflictCount++
				if result.code != "INVALID_STATUS" {
					t.Fatalf("race action %d conflict code = %q, want INVALID_STATUS", result.index, result.code)
				}
			default:
				t.Fatalf("race action %d status = %d, code = %q, want 200 or 409", result.index, result.status, result.code)
			}
		}
		if okCount != 1 || conflictCount != 1 {
			t.Fatalf("race winners/conflicts = %d/%d, want 1/1 (winner=%q)", okCount, conflictCount, winner)
		}

		detail := admin.mustGet("/approvals/requests/"+requestID, http.StatusOK)
		paymentAfter := admin.mustGet("/finance/payments/"+paymentID, http.StatusOK)
		invoiceAfter := admin.mustGet("/finance/invoices/"+invoiceID, http.StatusOK)
		actions := stage4BArray(t, detail, "actions")
		if len(actions) == 0 {
			t.Fatalf("race winner %q request actions empty", winner)
		}
		lastAction, _ := actions[len(actions)-1].(map[string]any)
		switch winner {
		case "execute":
			if got := text(detail, "status"); got != "approved" {
				t.Fatalf("execute race winner status = %q, want approved", got)
			}
			if got := text(detail, "execution_status"); got != "executed" {
				t.Fatalf("execute race winner execution_status = %q, want executed", got)
			}
			if got := text(lastAction, "action"); got != "approve" {
				t.Fatalf("execute race last action = %q, want approve", got)
			}
			if got := text(paymentAfter, "allocated_amount"); got != "0.0000" {
				t.Fatalf("execute race allocated_amount = %q, want 0.0000", got)
			}
			if got := len(stage3KObjects(t, paymentAfter, "reversals")); got != 1 {
				t.Fatalf("execute race reversals = %d, want 1", got)
			}
			if got := len(stage3KObjects(t, invoiceAfter, "payment_allocation_reversals")); got != 1 {
				t.Fatalf("execute race invoice reversals = %d, want 1", got)
			}
			if got := len(stage3KSourceVouchers(stage3KFindVouchers(admin, "fx_settlement_reversal", paymentCode, today, today), paymentCode)); got != 1 {
				t.Fatalf("execute race FX reversal vouchers = %d, want 1", got)
			}
			reversal := stage3KObjects(t, paymentAfter, "reversals")[0]
			codes := stage3KStringArray(t, reversal, "fx_reversal_voucher_codes")
			if len(codes) != 1 {
				t.Fatalf("execute race reversal voucher codes = %v, want 1", codes)
			}
			// Settle the reopened invoice again so later period closes in this
			// test have no open USD invoice to revalue.
			stage3KAllocate(t, admin, paymentID, stage3JAllocation{invoiceID: invoiceID, amount: "100.00"})
		case "cancel":
			if got := text(detail, "status"); got != "cancelled" {
				t.Fatalf("cancel race winner status = %q, want cancelled", got)
			}
			if got := text(detail, "execution_status"); got != "executed" {
				t.Fatalf("cancel race winner execution_status = %q, want executed", got)
			}
			if got := text(lastAction, "action"); got != "cancel" {
				t.Fatalf("cancel race last action = %q, want cancel", got)
			}
			if got := text(paymentAfter, "allocated_amount"); got != "100.0000" {
				t.Fatalf("cancel race allocated_amount = %q, want 100.0000", got)
			}
			if got := len(stage3KObjects(t, paymentAfter, "allocations")); got != 1 {
				t.Fatalf("cancel race allocations = %d, want 1", got)
			}
			if got := len(stage3KObjects(t, paymentAfter, "reversals")); got != 0 {
				t.Fatalf("cancel race reversals = %d, want 0", got)
			}
			if got := text(invoiceAfter, "paid_amount"); got != "100.0000" {
				t.Fatalf("cancel race invoice paid_amount = %q, want 100.0000", got)
			}
			if got := len(stage3KObjects(t, invoiceAfter, "payment_allocation_reversals")); got != 0 {
				t.Fatalf("cancel race invoice reversals = %d, want 0", got)
			}
			if got := len(stage3KSourceVouchers(stage3KFindVouchers(admin, "fx_settlement_reversal", paymentCode, today, today), paymentCode)); got != 0 {
				t.Fatalf("cancel race FX reversal vouchers = %d, want 0", got)
			}
			if got := len(stage3KSourceVouchers(stage3KFindVouchers(admin, "fx_settlement", paymentCode, today, today), paymentCode)); got != 1 {
				t.Fatalf("cancel race original FX settlement vouchers = %d, want 1", got)
			}
		default:
			t.Fatalf("race winner = %q, want execute or cancel", winner)
		}
		if invoiceCode == "" {
			t.Fatal("race FX invoice code is empty")
		}
		if findItem(stage4BPending(t, admin), "document_id", intentID) != nil {
			t.Fatalf("race unallocation %s still appears in pending list", intentID)
		}
	})

	// 13. A cancellation whose executor failed can be retried: CancelByID keeps
	// the original cancel action (no duplicate) and a transient executor
	// failure leaves the request cancelled/failed with no financial effects
	// until a retry succeeds. The transient failure is injected with a
	// temporary database trigger on the dedicated test database because the
	// HTTP API cannot produce a failed unallocation cancellation on its own.
	t.Run("cancel retry succeeds after transient executor failure", func(t *testing.T) {
		if baseFlowID == "" {
			t.Fatal("base payment_unallocate flow missing")
		}
		allocated := createAllocated(t, "stage4b2b-cancel-retry", "100.00")
		beforeVouchers := stage4B2BVoucherTotal(t, admin)

		pending := stage4B2BPendingUnallocate(
			t, demoAdmin, allocated.PaymentID, today, "stage4b2b-cancel-retry-reason", allocated.InvoiceID,
		)
		intentID := stage4B2BExpectPendingUnallocate(t, pending, allocated.PaymentID, allocated.PaymentCode, "100.0000", "CNY")
		request := stage4B2BApprovalRequestForIntent(t, admin, intentID)
		requestID := text(request, "id")
		cancelledRetryRequestID = requestID
		cancelPath := "/approvals/requests/" + requestID + "/cancel"

		clearFault := stage4B2BFailIntentCancelFault(t, intentID)
		t.Cleanup(clearFault)
		failed := admin.mustPost(cancelPath, map[string]any{"comment": "first cancel attempt"}, http.StatusOK)
		if got := text(failed, "status"); got != "cancelled" {
			t.Fatalf("failed cancel request status = %q, want cancelled", got)
		}
		if got := text(failed, "execution_status"); got != "failed" {
			t.Fatalf("failed cancel execution_status = %q, want failed", got)
		}
		if text(failed, "execution_error") == "" {
			t.Fatal("failed cancel execution_error is empty")
		}
		if failed["executed_at"] != nil || text(failed, "executed_by") != "" {
			t.Fatalf("failed cancel executed_at/by = %v/%q, want empty", failed["executed_at"], text(failed, "executed_by"))
		}
		originalCompletedAt := text(failed, "completed_at")
		if originalCompletedAt == "" {
			t.Fatal("failed cancel completed_at is empty")
		}

		stillFailed := admin.mustPost(cancelPath, map[string]any{"comment": "second cancel attempt"}, http.StatusOK)
		if got := text(stillFailed, "execution_status"); got != "failed" {
			t.Fatalf("second failed cancel execution_status = %q, want failed", got)
		}
		if got := text(stillFailed, "completed_at"); got != originalCompletedAt {
			t.Fatalf("second failed cancel completed_at = %q, want unchanged %q", got, originalCompletedAt)
		}
		if got := len(stage4BArray(t, stillFailed, "actions")); got != 1 {
			t.Fatalf("retry failed cancel actions = %d, want original single cancel action", got)
		}
		action, _ := stage4BArray(t, stillFailed, "actions")[0].(map[string]any)
		if got := text(action, "action"); got != "cancel" {
			t.Fatalf("failed cancel action = %q, want cancel", got)
		}
		if got := text(action, "comment"); got != "first cancel attempt" {
			t.Fatalf("failed cancel action comment = %q, want first cancel attempt", got)
		}

		// Verify no side effects while cancellation execution is failed.
		paymentMid := admin.mustGet("/finance/payments/"+allocated.PaymentID, http.StatusOK)
		if got := text(paymentMid, "allocated_amount"); got != "100.0000" {
			t.Fatalf("allocated_amount while cancel failed = %q, want 100.0000", got)
		}
		if got := len(stage3KObjects(t, paymentMid, "allocations")); got != 1 {
			t.Fatalf("allocations while cancel failed = %d, want 1", got)
		}
		if got := len(stage3KObjects(t, paymentMid, "reversals")); got != 0 {
			t.Fatalf("reversals while cancel failed = %d, want 0", got)
		}
		invoiceMid := admin.mustGet("/finance/invoices/"+allocated.InvoiceID, http.StatusOK)
		if got := text(invoiceMid, "paid_amount"); got != "100.0000" {
			t.Fatalf("invoice paid_amount while cancel failed = %q, want 100.0000", got)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeVouchers {
			t.Fatalf("cancel-failed voucher total = %d, before = %d, want unchanged", got, beforeVouchers)
		}

		clearFault()
		retried := admin.mustPost(cancelPath, map[string]any{"comment": "retry cancel after transient failure"}, http.StatusOK)
		if got := text(retried, "status"); got != "cancelled" {
			t.Fatalf("retry cancel status = %q, want cancelled", got)
		}
		if got := text(retried, "execution_status"); got != "executed" {
			t.Fatalf("retry cancel execution_status = %q, want executed", got)
		}
		if got := text(retried, "execution_error"); got != "" {
			t.Fatalf("retry cancel execution_error = %q, want empty", got)
		}
		if got := text(retried, "executed_by"); got != adminID {
			t.Fatalf("retry cancel executed_by = %q, want %q", got, adminID)
		}
		if text(retried, "executed_at") == "" {
			t.Fatal("retry cancel executed_at is empty")
		}
		if got := text(retried, "completed_at"); got != originalCompletedAt {
			t.Fatalf("retry cancel completed_at = %q, want original %q", got, originalCompletedAt)
		}
		actions := stage4BArray(t, retried, "actions")
		if len(actions) != 1 {
			t.Fatalf("retry cancel actions = %d, want original single cancel action", len(actions))
		}
		retryAction, _ := actions[0].(map[string]any)
		if got := text(retryAction, "action"); got != "cancel" {
			t.Fatalf("retry cancel action = %q, want cancel", got)
		}
		if got := text(retryAction, "comment"); got != "first cancel attempt" {
			t.Fatalf("retry cancel action comment = %q, want original comment", got)
		}

		paymentAfter := admin.mustGet("/finance/payments/"+allocated.PaymentID, http.StatusOK)
		if got := text(paymentAfter, "allocated_amount"); got != "100.0000" {
			t.Fatalf("allocated_amount after cancel retry = %q, want 100.0000", got)
		}
		if got := len(stage3KObjects(t, paymentAfter, "allocations")); got != 1 {
			t.Fatalf("allocations after cancel retry = %d, want 1", got)
		}
		if got := len(stage3KObjects(t, paymentAfter, "reversals")); got != 0 {
			t.Fatalf("reversals after cancel retry = %d, want 0", got)
		}
		invoiceAfter := admin.mustGet("/finance/invoices/"+allocated.InvoiceID, http.StatusOK)
		if got := text(invoiceAfter, "status"); got != "paid" {
			t.Fatalf("invoice status after cancel retry = %q, want paid", got)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeVouchers {
			t.Fatalf("cancel-retry voucher total = %d, before = %d, want unchanged", got, beforeVouchers)
		}
		if findItem(stage4BPending(t, admin), "document_id", intentID) != nil {
			t.Fatalf("cancel-retried unallocation %s still appears in pending list", intentID)
		}
		admin.expectError(http.MethodPost, cancelPath, map[string]any{"comment": "again"}, http.StatusConflict, "INVALID_STATUS")
		admin.expectError(http.MethodPost, "/approvals/requests/"+requestID+"/execute", nil, http.StatusConflict, "INVALID_STATUS")
	})

	// 14. Cancel guard refuses before the request transition when the linked
	// finance intent is already executed: the request stays pending with no
	// action/state change instead of becoming a cancelled request over executed
	// finance data.
	t.Run("cancel guard refuses when intent already executed", func(t *testing.T) {
		if baseFlowID == "" {
			t.Fatal("base payment_unallocate flow missing")
		}
		allocated := createAllocated(t, "stage4b2b-cancel-guard", "100.00")
		beforeVouchers := stage4B2BVoucherTotal(t, admin)

		pending := stage4B2BPendingUnallocate(
			t, demoAdmin, allocated.PaymentID, today, "stage4b2b-cancel-guard-reason", allocated.InvoiceID,
		)
		intentID := stage4B2BExpectPendingUnallocate(t, pending, allocated.PaymentID, allocated.PaymentCode, "100.0000", "CNY")
		request := stage4B2BApprovalRequestForIntent(t, admin, intentID)
		requestID := text(request, "id")
		cancelPath := "/approvals/requests/" + requestID + "/cancel"

		stage4B2BSetIntentStatus(t, intentID, "executed")
		admin.expectError(
			http.MethodPost, cancelPath,
			map[string]any{"comment": "must not cancel executed intent"},
			http.StatusConflict, "INVALID_STATUS",
		)
		still := admin.mustGet("/approvals/requests/"+requestID, http.StatusOK)
		if got := text(still, "status"); got != "pending" {
			t.Fatalf("request status after refused cancel guard = %q, want pending", got)
		}
		if got := text(still, "execution_status"); got != "none" {
			t.Fatalf("request execution_status after refused cancel guard = %q, want none", got)
		}
		if got := len(stage4BArray(t, still, "actions")); got != 0 {
			t.Fatalf("request actions after refused cancel guard = %d, want 0", got)
		}
		payment := admin.mustGet("/finance/payments/"+allocated.PaymentID, http.StatusOK)
		if got := text(payment, "allocated_amount"); got != "100.0000" {
			t.Fatalf("allocated_amount after refused cancel guard = %q, want 100.0000", got)
		}
		if got := len(stage3KObjects(t, payment, "reversals")); got != 0 {
			t.Fatalf("reversals after refused cancel guard = %d, want 0", got)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeVouchers {
			t.Fatalf("cancel guard voucher total = %d, before = %d, want unchanged", got, beforeVouchers)
		}
		if findItem(stage4BPending(t, admin), "document_id", intentID) == nil {
			t.Fatalf("pending unallocation %s disappeared after refused cancel guard", intentID)
		}

		stage4B2BSetIntentStatus(t, intentID, "pending_approval")
		rejected := stage4B2AReject(t, admin, requestID, "cleanup cancel guard")
		if got := text(rejected, "status"); got != "rejected" {
			t.Fatalf("cancel guard cleanup status = %q, want rejected", got)
		}
	})

	// 15. More concurrent cancel actions than the default main pool size all
	// complete without pool starvation: the first cancels the request, every
	// other action reloads the cancelled request and returns INVALID_STATUS.
	t.Run("many concurrent cancel actions serialize without pool exhaustion", func(t *testing.T) {
		if baseFlowID == "" {
			t.Fatal("base payment_unallocate flow missing")
		}
		allocated := createAllocated(t, "stage4b2b-many-cancel", "100.00")
		beforeVouchers := stage4B2BVoucherTotal(t, admin)

		pending := stage4B2BPendingUnallocate(
			t, demoAdmin, allocated.PaymentID, today, "stage4b2b-many-cancel-reason", allocated.InvoiceID,
		)
		intentID := stage4B2BExpectPendingUnallocate(t, pending, allocated.PaymentID, allocated.PaymentCode, "100.0000", "CNY")
		request := stage4B2BApprovalRequestForIntent(t, admin, intentID)
		requestID := text(request, "id")

		const concurrency = 12
		type rawResult struct {
			status int
			code   string
			data   map[string]any
			err    error
		}
		results := make([]rawResult, concurrency)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := 0; i < concurrency; i++ {
			wg.Add(1)
			go func(index int) {
				defer wg.Done()
				<-start
				status, code, data, err := stage4BRawPost(
					admin, "/approvals/requests/"+requestID+"/cancel",
					map[string]any{"comment": fmt.Sprintf("many cancel %d", index)},
				)
				results[index] = rawResult{status: status, code: code, data: data, err: err}
			}(i)
		}
		close(start)
		wg.Wait()

		okCount, conflictCount := 0, 0
		for index, result := range results {
			if result.err != nil {
				t.Fatalf("many cancel %d error: %v", index, result.err)
			}
			switch result.status {
			case http.StatusOK:
				okCount++
				if result.code != "OK" {
					t.Fatalf("many cancel %d code = %q, want OK", index, result.code)
				}
				if got := text(result.data, "status"); got != "cancelled" {
					t.Fatalf("many cancel %d status = %q, want cancelled", index, got)
				}
				if got := text(result.data, "execution_status"); got != "executed" {
					t.Fatalf("many cancel %d execution_status = %q, want executed", index, got)
				}
				if got := len(stage4BArray(t, result.data, "actions")); got != 1 {
					t.Fatalf("many cancel %d actions = %d, want 1", index, got)
				}
			case http.StatusConflict:
				conflictCount++
				if result.code != "INVALID_STATUS" {
					t.Fatalf("many cancel %d conflict code = %q, want INVALID_STATUS", index, result.code)
				}
			default:
				t.Fatalf("many cancel %d status = %d, code = %q, want 200 or 409", index, result.status, result.code)
			}
		}
		if okCount != 1 || conflictCount != concurrency-1 {
			t.Fatalf("many cancel winners/conflicts = %d/%d, want 1/%d", okCount, conflictCount, concurrency-1)
		}

		detail := admin.mustGet("/approvals/requests/"+requestID, http.StatusOK)
		if got := text(detail, "status"); got != "cancelled" {
			t.Fatalf("many cancel request status = %q, want cancelled", got)
		}
		if got := text(detail, "execution_status"); got != "executed" {
			t.Fatalf("many cancel request execution_status = %q, want executed", got)
		}
		if got := len(stage4BArray(t, detail, "actions")); got != 1 {
			t.Fatalf("many cancel request actions = %d, want 1", got)
		}
		payment := admin.mustGet("/finance/payments/"+allocated.PaymentID, http.StatusOK)
		if got := text(payment, "allocated_amount"); got != "100.0000" {
			t.Fatalf("many cancel payment allocated_amount = %q, want 100.0000", got)
		}
		if got := len(stage3KObjects(t, payment, "allocations")); got != 1 {
			t.Fatalf("many cancel payment allocations = %d, want 1", got)
		}
		if got := len(stage3KObjects(t, payment, "reversals")); got != 0 {
			t.Fatalf("many cancel payment reversals = %d, want 0", got)
		}
		invoice := admin.mustGet("/finance/invoices/"+allocated.InvoiceID, http.StatusOK)
		if got := text(invoice, "paid_amount"); got != "100.0000" {
			t.Fatalf("many cancel invoice paid_amount = %q, want 100.0000", got)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeVouchers {
			t.Fatalf("many cancel voucher total = %d, before = %d, want unchanged", got, beforeVouchers)
		}
		if findItem(stage4BPending(t, admin), "document_id", intentID) != nil {
			t.Fatalf("many-cancel unallocation %s still appears in pending list", intentID)
		}
	})

	// 16. The generic cancel action also works for credit note refunds: the
	// pending refund intent is marked cancelled with no voucher/balance change.
	t.Run("cancel pending credit note refund", func(t *testing.T) {
		flow := stage4B2ACreateFlow(
			t, admin, "stage4b2b-cancel-refund-3700", "credit_note_refund", "always", "0", 3700,
			[]map[string]any{stage4BUserStep(1, "Stage 4B2B refund cancel approver", adminID)},
		)
		flowID := text(flow, "id")
		createdFlows = append(createdFlows, flowID)
		defer func() {
			_, _ = admin.post("/system/approval-flows/"+flowID+"/active", map[string]any{"active": false})
		}()

		noteID := stage4B2ACreateCreditNote(
			t, admin, supplierID, customerID, warehouseID, materialID, vat0ID, today, "stage4b2b-cancel-refund",
		)
		pending := stage4B2APendingRefund(t, demoAdmin, noteID, today, "10.00", "bank", "stage4b2b-cancel-refund-ref")
		if got := text(pending, "status"); got != "pending_approval" {
			t.Fatalf("pending refund status = %q, want pending_approval", got)
		}
		refundID := text(pending, "refund_id")
		refundCode := text(pending, "refund_code")
		if refundID == "" || refundCode == "" || !stage4BBool(t, pending, "approval_pending") {
			t.Fatalf("pending refund payload = %v", pending)
		}
		requests := stage4BRequests(t, admin, "credit_note_refund", refundID)
		if len(requests) != 1 {
			t.Fatalf("refund approval requests = %d, want 1", len(requests))
		}
		requestID := text(requests[0], "id")
		if got := text(requests[0], "flow_id"); got != flowID {
			t.Fatalf("refund request flow_id = %q, want %q", got, flowID)
		}
		cancelledRefundRequestID = requestID

		admin.expectError(
			http.MethodPost, "/approvals/requests/"+requestID+"/cancel",
			map[string]any{"comment": " "}, http.StatusBadRequest, "REASON_REQUIRED",
		)
		cancelled := admin.mustPost(
			"/approvals/requests/"+requestID+"/cancel",
			map[string]any{"comment": "cancel pending refund"}, http.StatusOK,
		)
		if got := text(cancelled, "status"); got != "cancelled" {
			t.Fatalf("cancelled refund request status = %q, want cancelled", got)
		}
		if got := text(cancelled, "execution_status"); got != "executed" {
			t.Fatalf("cancelled refund request execution_status = %q, want executed", got)
		}
		if got := text(cancelled, "executed_by"); got != adminID {
			t.Fatalf("cancelled refund request executed_by = %q, want %q", got, adminID)
		}
		actions := stage4BArray(t, cancelled, "actions")
		if len(actions) != 1 {
			t.Fatalf("cancelled refund request actions = %d, want 1", len(actions))
		}
		action, _ := actions[0].(map[string]any)
		if got := text(action, "action"); got != "cancel" {
			t.Fatalf("cancelled refund request action = %q, want cancel", got)
		}

		note := admin.mustGet("/finance/credit-notes/"+noteID, http.StatusOK)
		if got := text(note, "refunded_amount"); got != "0.0000" {
			t.Fatalf("refunded_amount after refund cancel = %q, want 0.0000", got)
		}
		if got := text(note, "remaining_amount"); got != "100.0000" {
			t.Fatalf("remaining_amount after refund cancel = %q, want 100.0000", got)
		}
		// Cancelled refunds are hidden from the credit note detail refund list.
		if refund := stage4B2AFindRefund(t, note, refundID); refund != nil {
			t.Fatalf("cancelled refund row unexpectedly listed = %v", refund)
		}
		if got := len(stage4B2AObjects(t, note, "refunds")); got != 0 {
			t.Fatalf("refund rows after cancel = %d, want 0", got)
		}
		if findVoucherBySource(admin, refundCode) != nil {
			t.Fatalf("cancelled refund %s unexpectedly posted a voucher", refundCode)
		}
		if findItem(stage4BPending(t, admin), "document_id", refundID) != nil {
			t.Fatalf("cancelled refund %s still appears in pending list", refundID)
		}

		// A new pending refund is allowed after cancellation (no block).
		second := stage4B2APendingRefund(t, demoAdmin, noteID, today, "10.00", "bank", "stage4b2b-cancel-refund-ref-2")
		secondRefundID := text(second, "refund_id")
		if secondRefundID == "" || secondRefundID == refundID {
			t.Fatalf("re-request refund id = %q, want new distinct refund", secondRefundID)
		}
		secondRequests := stage4BRequests(t, admin, "credit_note_refund", secondRefundID)
		if len(secondRequests) != 1 {
			t.Fatalf("re-request refund approval requests = %d, want 1", len(secondRequests))
		}
		secondRejected := stage4B2AReject(t, admin, text(secondRequests[0], "id"), "cleanup refund cancel re-request")
		if got := text(secondRejected, "status"); got != "rejected" {
			t.Fatalf("re-request refund cleanup status = %q, want rejected", got)
		}
	})

	// 17. Order requests have no registered generic executor: cancel (like
	// approve/reject/execute) returns APPROVAL_EXECUTOR_NOT_FOUND with no action
	// or order state change.
	t.Run("generic cancel refuses order request", func(t *testing.T) {
		flow := stage4BCreateFlow(
			t, admin, stage4BFlowBody("stage4b2b-order-3800", "sales_order", "0", 3800,
				[]map[string]any{stage4BUserStep(1, "Stage 4B2B order approver", adminID)}),
		)
		flowID := text(flow, "id")
		createdFlows = append(createdFlows, flowID)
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
		requestID := text(request, "id")
		orderApprovalRequestID = requestID
		if got := text(request, "status"); got != "pending" {
			t.Fatalf("sales order request status = %q, want pending", got)
		}

		admin.expectError(
			http.MethodPost, "/approvals/requests/"+requestID+"/cancel",
			map[string]any{"comment": "no executor"}, http.StatusBadRequest, "APPROVAL_EXECUTOR_NOT_FOUND",
		)
		admin.expectError(
			http.MethodPost, "/approvals/requests/"+requestID+"/approve",
			map[string]any{"comment": "no executor"}, http.StatusBadRequest, "APPROVAL_EXECUTOR_NOT_FOUND",
		)
		still := admin.mustGet("/approvals/requests/"+requestID, http.StatusOK)
		if got := text(still, "status"); got != "pending" {
			t.Fatalf("sales order request status after generic cancel = %q, want pending", got)
		}
		if got := len(stage4BArray(t, still, "actions")); got != 0 {
			t.Fatalf("sales order request actions after generic cancel = %d, want 0", got)
		}
		if got := text(still, "execution_status"); got != "none" {
			t.Fatalf("sales order request execution_status after generic cancel = %q, want none", got)
		}
		if got := text(admin.mustGet("/sales/orders/"+orderID, http.StatusOK), "status"); got != "submitted" {
			t.Fatalf("sales order status after generic cancel = %q, want submitted", got)
		}

		demoAdmin.mustPost("/sales/orders/"+orderID+"/cancel", nil, http.StatusOK)
		if got := text(admin.mustGet("/sales/orders/"+orderID, http.StatusOK), "status"); got != "cancelled" {
			t.Fatalf("sales order status after dedicated cancel = %q, want cancelled", got)
		}
		if findItem(stage4BPending(t, admin), "document_id", orderID) != nil {
			t.Fatalf("cancelled sales order %s still appears in pending list", orderID)
		}
		deactivated := admin.mustPost("/system/approval-flows/"+flowID+"/active", map[string]any{"active": false}, http.StatusOK)
		if stage4BBool(t, deactivated, "active") {
			t.Fatal("sales order flow active after deactivation = true, want false")
		}
	})

	// 18. Permissions, request detail/list contract, and audit logs.
	t.Run("permissions and contract", func(t *testing.T) {
		if pendingApprovalRequestID == "" || pendingIntentID == "" || pendingPaymentID == "" ||
			rejectedApprovalRequestID == "" || retryApprovalRequestID == "" || concurrentApprovalRequestID == "" ||
			noFlowPaymentID == "" || cancelledPendingRequestID == "" || cancelledFailedRequestID == "" ||
			cancelledRetryRequestID == "" || cancelledRefundRequestID == "" || orderApprovalRequestID == "" {
			t.Fatal("request/payment state from earlier subtests missing")
		}

		allocated := createAllocated(t, "stage4b2b-perm", "100.00")
		demoDept.expectError(
			http.MethodPost, "/finance/payments/"+allocated.PaymentID+"/unallocate",
			stage3KUnallocateBody([]string{allocated.InvoiceID}, today, "stage4b2b-perm-denied"),
			http.StatusForbidden, "FORBIDDEN",
		)
		payment := admin.mustGet("/finance/payments/"+allocated.PaymentID, http.StatusOK)
		if got := text(payment, "allocated_amount"); got != "100.0000" {
			t.Fatalf("allocated_amount after denied unallocate = %q, want 100.0000", got)
		}
		if got := len(stage3KObjects(t, payment, "allocations")); got != 1 {
			t.Fatalf("allocations after denied unallocate = %d, want 1", got)
		}
		if got := len(stage3KObjects(t, payment, "reversals")); got != 0 {
			t.Fatalf("reversals after denied unallocate = %d, want 0", got)
		}

		demoDept.expectError(http.MethodGet, "/system/approval-flows", nil, http.StatusForbidden, "FORBIDDEN")
		demoDept.expectError(http.MethodGet, "/system/approval-flows?document_type=payment_unallocate", nil, http.StatusForbidden, "FORBIDDEN")
		demoDept.expectError(http.MethodGet, "/approvals/pending", nil, http.StatusForbidden, "FORBIDDEN")
		demoDept.expectError(http.MethodGet, "/approvals/requests", nil, http.StatusForbidden, "FORBIDDEN")
		demoDept.expectError(http.MethodGet, "/approvals/requests/"+pendingApprovalRequestID, nil, http.StatusForbidden, "FORBIDDEN")
		demoDept.expectError(
			http.MethodPost, "/approvals/requests/"+pendingApprovalRequestID+"/approve",
			map[string]any{"comment": "denied"}, http.StatusForbidden, "FORBIDDEN",
		)
		demoDept.expectError(
			http.MethodPost, "/approvals/requests/"+pendingApprovalRequestID+"/reject",
			map[string]any{"comment": "denied"}, http.StatusForbidden, "FORBIDDEN",
		)
		demoDept.expectError(
			http.MethodPost, "/approvals/requests/"+pendingApprovalRequestID+"/execute",
			nil, http.StatusForbidden, "FORBIDDEN",
		)
		demoDept.expectError(
			http.MethodPost, "/approvals/requests/"+pendingApprovalRequestID+"/cancel",
			map[string]any{"comment": "denied"}, http.StatusForbidden, "FORBIDDEN",
		)

		flows := listItems(admin, "/system/approval-flows?document_type=payment_unallocate&page_size=200", http.StatusOK)
		if len(flows) == 0 {
			t.Fatal("admin payment_unallocate flow list is empty")
		}
		if baseFlowID != "" && findItem(flows, "id", baseFlowID) == nil {
			t.Fatalf("admin payment_unallocate flow list missing base flow %s", baseFlowID)
		}

		detail := admin.mustGet("/approvals/requests/"+pendingApprovalRequestID, http.StatusOK)
		if got := text(detail, "document_type"); got != "payment_unallocate" {
			t.Fatalf("request detail document_type = %q, want payment_unallocate", got)
		}
		if got := text(detail, "document_id"); got != pendingIntentID {
			t.Fatalf("request detail document_id = %q, want %q", got, pendingIntentID)
		}
		if got := text(detail, "document_code"); got != pendingPaymentCode {
			t.Fatalf("request detail document_code = %q, want %q", got, pendingPaymentCode)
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
		if got := text(detail, "executed_by"); got != adminID {
			t.Fatalf("request detail executed_by = %q, want %q", got, adminID)
		}
		if text(detail, "executed_at") == "" {
			t.Fatal("request detail executed_at is empty")
		}
		if got := text(detail, "amount"); got != "100.0000" {
			t.Fatalf("request detail amount = %q, want 100.0000", got)
		}
		if got := text(detail, "base_amount"); got != "100.0000" {
			t.Fatalf("request detail base_amount = %q, want 100.0000", got)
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

		rejectedDetail := admin.mustGet("/approvals/requests/"+rejectedApprovalRequestID, http.StatusOK)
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

		retryDetail := admin.mustGet("/approvals/requests/"+retryApprovalRequestID, http.StatusOK)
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

		concurrentDetail := admin.mustGet("/approvals/requests/"+concurrentApprovalRequestID, http.StatusOK)
		if got := text(concurrentDetail, "status"); got != "approved" {
			t.Fatalf("concurrent request detail status = %q, want approved", got)
		}
		if got := text(concurrentDetail, "execution_status"); got != "executed" {
			t.Fatalf("concurrent request detail execution_status = %q, want executed", got)
		}

		filtered := listItems(admin, "/approvals/requests?document_type=payment_unallocate&status=approved&page_size=200", http.StatusOK)
		for _, id := range []string{pendingApprovalRequestID, retryApprovalRequestID, concurrentApprovalRequestID} {
			if findByID(filtered, id) == nil {
				t.Fatalf("approved filter list missing request %s", id)
			}
		}
		for _, item := range filtered {
			if got := text(item, "document_type"); got != "payment_unallocate" {
				t.Fatalf("approved filter document_type = %q, want payment_unallocate", got)
			}
			for _, key := range []string{"execution_status", "execution_error", "executed_at", "executed_by"} {
				if _, ok := item[key]; !ok {
					t.Fatalf("approved filter item %s missing field %s: %v", text(item, "id"), key, item)
				}
			}
			stage4BArray(t, item, "steps")
			stage4BArray(t, item, "actions")
		}
		rejectedList := listItems(admin, "/approvals/requests?document_type=payment_unallocate&status=rejected&page_size=200", http.StatusOK)
		if findByID(rejectedList, rejectedApprovalRequestID) == nil {
			t.Fatalf("rejected filter list missing request %s", rejectedApprovalRequestID)
		}
		if blockRejectedRequestID != "" && findByID(rejectedList, blockRejectedRequestID) == nil {
			t.Fatalf("rejected filter list missing allocation-block request %s", blockRejectedRequestID)
		}
		for _, item := range rejectedList {
			if got := text(item, "document_type"); got != "payment_unallocate" {
				t.Fatalf("rejected filter document_type = %q, want payment_unallocate", got)
			}
			for _, key := range []string{"execution_status", "execution_error", "executed_at", "executed_by"} {
				if _, ok := item[key]; !ok {
					t.Fatalf("rejected filter item %s missing field %s: %v", text(item, "id"), key, item)
				}
			}
			stage4BArray(t, item, "steps")
			stage4BArray(t, item, "actions")
		}
		cancelledList := listItems(admin, "/approvals/requests?document_type=payment_unallocate&status=cancelled&page_size=200", http.StatusOK)
		for _, id := range []string{cancelledPendingRequestID, cancelledFailedRequestID, cancelledRetryRequestID} {
			item := findByID(cancelledList, id)
			if item == nil {
				t.Fatalf("cancelled filter list missing request %s", id)
			}
			if got := text(item, "status"); got != "cancelled" {
				t.Fatalf("cancelled filter request %s status = %q, want cancelled", id, got)
			}
			if got := text(item, "execution_status"); got != "executed" {
				t.Fatalf("cancelled filter request %s execution_status = %q, want executed", id, got)
			}
			if got := text(item, "execution_error"); got != "" {
				t.Fatalf("cancelled filter request %s execution_error = %q, want empty", id, got)
			}
			actions := stage4BArray(t, item, "actions")
			if len(actions) == 0 {
				t.Fatalf("cancelled filter request %s actions = 0, want cancel action", id)
			}
			lastAction, _ := actions[len(actions)-1].(map[string]any)
			if got := text(lastAction, "action"); got != "cancel" {
				t.Fatalf("cancelled filter request %s last action = %q, want cancel", id, got)
			}
		}
		refundCancelledDetail := admin.mustGet("/approvals/requests/"+cancelledRefundRequestID, http.StatusOK)
		if got := text(refundCancelledDetail, "document_type"); got != "credit_note_refund" {
			t.Fatalf("cancelled refund request document_type = %q, want credit_note_refund", got)
		}
		if got := text(refundCancelledDetail, "status"); got != "cancelled" {
			t.Fatalf("cancelled refund request status = %q, want cancelled", got)
		}
		if got := text(refundCancelledDetail, "execution_status"); got != "executed" {
			t.Fatalf("cancelled refund request execution_status = %q, want executed", got)
		}
		if got := text(refundCancelledDetail, "executed_by"); got != adminID {
			t.Fatalf("cancelled refund request executed_by = %q, want %q", got, adminID)
		}
		orderDetail := admin.mustGet("/approvals/requests/"+orderApprovalRequestID, http.StatusOK)
		if got := text(orderDetail, "status"); got != "cancelled" {
			t.Fatalf("order request status after dedicated order cancel = %q, want cancelled", got)
		}
		if got := text(orderDetail, "execution_status"); got != "none" {
			t.Fatalf("order request execution_status after dedicated order cancel = %q, want none", got)
		}
		orderActions := stage4BArray(t, orderDetail, "actions")
		if len(orderActions) != 1 {
			t.Fatalf("order request actions = %d, want 1 (dedicated cancel only)", len(orderActions))
		}
		orderAction, _ := orderActions[0].(map[string]any)
		if got := text(orderAction, "action"); got != "cancel" {
			t.Fatalf("order request action = %q, want cancel", got)
		}

		byIntent := stage4BRequests(t, admin, "payment_unallocate", pendingIntentID)
		if len(byIntent) != 1 || text(byIntent[0], "execution_status") != "executed" {
			t.Fatalf("requests by pending intent = %v, want one executed request", byIntent)
		}

		logs := stage4B2AAuditLogs(t, admin)
		wants := []struct {
			action       string
			resourceType string
			resourceID   string
		}{
			{action: "finance.payment.unallocate", resourceType: "finance_payment", resourceID: noFlowPaymentID},
			{action: "finance.payment.unallocate_request", resourceType: "finance_payment", resourceID: pendingPaymentID},
			{action: "approval.request.approve", resourceType: "approval_request", resourceID: pendingApprovalRequestID},
			{action: "approval.request.reject", resourceType: "approval_request", resourceID: rejectedApprovalRequestID},
			{action: "approval.request.execute", resourceType: "approval_request", resourceID: retryApprovalRequestID},
			{action: "approval.request.approve", resourceType: "approval_request", resourceID: concurrentApprovalRequestID},
			{action: "approval.request.cancel", resourceType: "approval_request", resourceID: cancelledPendingRequestID},
			{action: "approval.request.cancel", resourceType: "approval_request", resourceID: cancelledFailedRequestID},
			{action: "approval.request.cancel", resourceType: "approval_request", resourceID: cancelledRetryRequestID},
			{action: "approval.request.cancel", resourceType: "approval_request", resourceID: cancelledRefundRequestID},
		}
		for _, want := range wants {
			if !stage4B2AHasAudit(logs, want.action, want.resourceType, want.resourceID) {
				t.Fatalf("audit log %s for %s %s not found (total=%d)", want.action, want.resourceType, want.resourceID, len(logs))
			}
		}
	})

	// 19. Leave no active payment_unallocate flows, pending intents/requests,
	// or closed current period behind.
	t.Run("cleanup", func(t *testing.T) {
		for _, id := range createdFlows {
			if id == "" {
				continue
			}
			deactivateFlow(t, id)
		}
		flows := listItems(admin, "/system/approval-flows?document_type=payment_unallocate&page_size=200", http.StatusOK)
		if len(flows) == 0 {
			t.Fatal("expected payment_unallocate flows created by test")
		}
		for _, flow := range flows {
			if stage4BBool(t, flow, "active") {
				t.Fatalf("payment_unallocate flow %s active after cleanup = true, want false", text(flow, "id"))
			}
		}
		for _, item := range stage4BPending(t, admin) {
			if text(item, "document_type") == "payment_unallocate" {
				t.Fatalf("pending payment_unallocate request left after cleanup: %v", item)
			}
		}
		pendingRequests := listItems(admin, "/approvals/requests?document_type=payment_unallocate&status=pending&page_size=200", http.StatusOK)
		if len(pendingRequests) != 0 {
			t.Fatalf("pending payment_unallocate approval requests left after cleanup: %d", len(pendingRequests))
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

func stage4B2BCreateInvoice(
	t *testing.T, admin *client,
	supplierID, customerID, warehouseID, materialID, vat0ID, date, remark string,
) (string, string) {
	t.Helper()
	ensureStage3HStock(t, admin, supplierID, warehouseID, materialID, date)
	_, _, _, invoiceID := stage3JCreateShippedInvoice(
		t, admin, customerID, warehouseID, materialID, vat0ID,
		"1", "100.00", "CNY", "", date, remark,
	)
	if invoiceID == "" {
		t.Fatalf("invoice id missing for %s", remark)
	}
	invoice := admin.mustGet("/finance/invoices/"+invoiceID, http.StatusOK)
	invoiceCode := text(invoice, "code")
	if invoiceCode == "" {
		t.Fatalf("invoice code missing for %s", invoiceID)
	}
	if got := text(invoice, "total_amount"); got != "100.0000" {
		t.Fatalf("invoice %s total_amount = %q, want 100.0000", invoiceID, got)
	}
	return invoiceID, invoiceCode
}

func stage4B2BCreateAllocatedPayment(
	t *testing.T, admin *client,
	supplierID, customerID, warehouseID, materialID, vat0ID, date, remark, paymentAmount string,
) stage4B2BAllocatedPayment {
	t.Helper()
	invoiceID, invoiceCode := stage4B2BCreateInvoice(
		t, admin, supplierID, customerID, warehouseID, materialID, vat0ID, date, remark+"-invoice",
	)
	payment := stage3KCreatePayment(t, admin, "receipt", customerID, "CNY", "", paymentAmount, date, remark+"-payment")
	paymentID := text(payment, "id")
	paymentCode := text(payment, "code")
	if paymentID == "" || paymentCode == "" {
		t.Fatalf("payment id/code missing for %s: %v", remark, payment)
	}
	stage3KAllocate(t, admin, paymentID, stage3JAllocation{invoiceID: invoiceID, amount: "100.00"})
	return stage4B2BAllocatedPayment{
		InvoiceID:   invoiceID,
		InvoiceCode: invoiceCode,
		PaymentID:   paymentID,
		PaymentCode: paymentCode,
	}
}

func stage4B2BPendingUnallocate(
	t *testing.T, c *client, paymentID, date, reason string, invoiceIDs ...string,
) map[string]any {
	t.Helper()
	return c.mustPost(
		"/finance/payments/"+paymentID+"/unallocate",
		stage3KUnallocateBody(invoiceIDs, date, reason),
		http.StatusAccepted,
	)
}

func stage4B2BExpectPendingUnallocate(
	t *testing.T, payload map[string]any, paymentID, paymentCode, amount, currency string,
) string {
	t.Helper()
	if got := text(payload, "status"); got != "pending_approval" {
		t.Fatalf("pending unallocate status = %q, want pending_approval", got)
	}
	if got := text(payload, "payment_id"); got != paymentID {
		t.Fatalf("pending unallocate payment_id = %q, want %q", got, paymentID)
	}
	if got := text(payload, "payment_code"); got != paymentCode {
		t.Fatalf("pending unallocate payment_code = %q, want %q", got, paymentCode)
	}
	if got := text(payload, "amount"); got != amount {
		t.Fatalf("pending unallocate amount = %q, want %q", got, amount)
	}
	if got := text(payload, "currency"); got != currency {
		t.Fatalf("pending unallocate currency = %q, want %s", got, currency)
	}
	if !stage4BBool(t, payload, "approval_pending") {
		t.Fatal("pending unallocate approval_pending = false, want true")
	}
	intentID := text(payload, "request_id")
	if intentID == "" {
		t.Fatalf("pending unallocate request_id is empty: %v", payload)
	}
	return intentID
}

func stage4B2BApprovalRequestForIntent(
	t *testing.T, admin *client, intentID string,
) map[string]any {
	t.Helper()
	requests := stage4BRequests(t, admin, "payment_unallocate", intentID)
	if len(requests) != 1 {
		t.Fatalf("payment_unallocate approval requests for intent %s = %d, want 1", intentID, len(requests))
	}
	return requests[0]
}

func stage4B2BVoucherTotal(t *testing.T, admin *client) int {
	t.Helper()
	data := admin.mustGet("/finance/vouchers?page_size=1", http.StatusOK)
	total, ok := data["total"].(float64)
	if !ok {
		t.Fatalf("voucher total = %v, want number", data["total"])
	}
	return int(total)
}

func stage4B2BSetIntentStatus(t *testing.T, intentID, status string) {
	t.Helper()
	databaseURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if databaseURL == "" {
		t.Fatal("DATABASE_URL is required for unallocation intent fault injection")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatalf("connect test database: %v", err)
	}
	defer pool.Close()
	tag, err := pool.Exec(ctx, `
		UPDATE erp.finance_payment_unallocation_requests
		SET status = $2
		WHERE id = $1`, intentID, status)
	if err != nil {
		t.Fatalf("set unallocation intent %s status=%s: %v", intentID, status, err)
	}
	if tag.RowsAffected() != 1 {
		t.Fatalf("set unallocation intent %s status=%s rows affected = %d, want 1", intentID, status, tag.RowsAffected())
	}
}

func stage4B2BFailIntentCancelFault(t *testing.T, intentID string) func() {
	t.Helper()
	databaseURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if databaseURL == "" {
		t.Fatal("DATABASE_URL is required for unallocation cancel fault injection")
	}
	parsed, err := uuid.Parse(intentID)
	if err != nil {
		t.Fatalf("invalid intent id %q for fault injection: %v", intentID, err)
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatalf("connect test database: %v", err)
	}
	statements := []string{
		`CREATE OR REPLACE FUNCTION public.stage4b2b_fail_cancel() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'transient cancel failure'; END $$`,
		fmt.Sprintf(`
			CREATE TRIGGER stage4b2b_fail_cancel_trg
			BEFORE UPDATE ON erp.finance_payment_unallocation_requests
			FOR EACH ROW
			WHEN (NEW.id = '%s'::uuid AND OLD.status = 'pending_approval' AND NEW.status = 'cancelled')
			EXECUTE FUNCTION public.stage4b2b_fail_cancel()`, parsed.String()),
	}
	for _, statement := range statements {
		if _, err := pool.Exec(ctx, statement); err != nil {
			pool.Close()
			t.Fatalf("install unallocation cancel fault trigger: %v", err)
		}
	}
	cleared := false
	clear := func() {
		if cleared {
			return
		}
		cleared = true
		for _, statement := range []string{
			`DROP TRIGGER IF EXISTS stage4b2b_fail_cancel_trg ON erp.finance_payment_unallocation_requests`,
			`DROP FUNCTION IF EXISTS public.stage4b2b_fail_cancel()`,
		} {
			if _, err := pool.Exec(ctx, statement); err != nil {
				t.Errorf("clear unallocation cancel fault trigger: %v", err)
			}
		}
		pool.Close()
	}
	return clear
}

func stage4B2BExpectReversal(
	t *testing.T, reversal map[string]any,
	paymentID, paymentCode, invoiceID, invoiceCode, amount, date, reason, actorID string,
) {
	t.Helper()
	if got := text(reversal, "payment_id"); got != paymentID {
		t.Fatalf("reversal payment_id = %q, want %q", got, paymentID)
	}
	if got := text(reversal, "payment_code"); got != paymentCode {
		t.Fatalf("reversal payment_code = %q, want %q", got, paymentCode)
	}
	if got := text(reversal, "invoice_id"); got != invoiceID {
		t.Fatalf("reversal invoice_id = %q, want %q", got, invoiceID)
	}
	if invoiceCode != "" {
		if got := text(reversal, "invoice_code"); got != invoiceCode {
			t.Fatalf("reversal invoice_code = %q, want %q", got, invoiceCode)
		}
	}
	if got := text(reversal, "amount"); got != amount {
		t.Fatalf("reversal amount = %q, want %q", got, amount)
	}
	if got := text(reversal, "base_amount"); got != amount {
		t.Fatalf("reversal base_amount = %q, want %q", got, amount)
	}
	if got := text(reversal, "invoice_base_amount"); got != amount {
		t.Fatalf("reversal invoice_base_amount = %q, want %q", got, amount)
	}
	if got := text(reversal, "reversal_date"); got != date {
		t.Fatalf("reversal reversal_date = %q, want %q", got, date)
	}
	if got := text(reversal, "reason"); got != reason {
		t.Fatalf("reversal reason = %q, want %q", got, reason)
	}
	if got := text(reversal, "created_by"); got != actorID {
		t.Fatalf("reversal created_by = %q, want %q", got, actorID)
	}
	if text(reversal, "created_at") == "" {
		t.Fatal("reversal created_at is empty")
	}
}
