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

	"github.com/jackc/pgx/v5/pgxpool"
)

type stage4B2COperationRecord struct {
	DocumentType string
	IntentID     string
	DocumentCode string
	RequestID    string
	ResourceType string
	ResourceID   string
}

func TestStage4B2C(t *testing.T) {
	admin := newClient(t).login(
		env("TEST_ADMIN_USERNAME", "admin"),
		env("TEST_ADMIN_PASSWORD", "Admin@123456"),
	)
	demoAdmin := newClient(t).login("demo_admin", env("TEST_DEMO_PASSWORD", "Demo@123456"))
	demoDept := newClient(t).login("demo_dept", env("TEST_DEMO_PASSWORD", "Demo@123456"))

	now := time.Now().UTC()
	today := now.Format("2006-01-02")
	year, month := now.Year(), int(now.Month())
	monthCode := fmt.Sprintf("%04d-%02d", year, month)
	periodEnd := time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC).Format("2006-01-02")

	ensureTestYear(t, admin, year)
	// The test runs in a fresh dedicated database and also inside the combined
	// Stage 3B-4B2C clean-database run, where earlier stages may leave active
	// approval flows. Deactivate all of them so fixture setup and direct
	// operations keep their legacy behaviour.
	stage4B2ADeactivateActiveFlows(t, admin)

	currentPeriod := stage4B2APeriod(t, admin, year, month)
	if currentPeriod == nil {
		t.Fatalf("current GL period %s not found", monthCode)
	}
	glPeriodID := text(currentPeriod, "id")
	if text(currentPeriod, "status") == "closed" {
		admin.mustPost("/finance/periods/"+glPeriodID+"/reopen", nil, http.StatusOK)
	}
	stage4C2EnsurePeriodOpen(t, admin, year, month)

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
	tenantID := text(adminUser, "tenant_id")
	demoMe := demoAdmin.mustGet("/auth/me", http.StatusOK)
	demoUser, _ := demoMe["user"].(map[string]any)
	demoAdminID := text(demoUser, "id")
	if adminID == "" || tenantID == "" || demoAdminID == "" {
		t.Fatalf("admin/demo_admin identity missing: admin=%q tenant=%q demo=%q", adminID, tenantID, demoAdminID)
	}

	ensureStage3HStock(t, admin, supplierID, warehouseID, materialID, today)
	db := stage4B2CDB(t)

	createdFlows := make([]string, 0)
	t.Cleanup(func() {
		for _, id := range createdFlows {
			if id != "" {
				_, _ = admin.post("/system/approval-flows/"+id+"/active", map[string]any{"active": false})
			}
		}
	})
	deactivateFlow := func(t *testing.T, flowID string) {
		t.Helper()
		deactivated := admin.mustPost(
			"/system/approval-flows/"+flowID+"/active",
			map[string]any{"active": false},
			http.StatusOK,
		)
		if stage4BBool(t, deactivated, "active") {
			t.Fatalf("flow %s active after deactivation = true, want false", flowID)
		}
	}
	createFlow := func(
		t *testing.T, name, documentType string, priority int, steps []map[string]any,
	) string {
		t.Helper()
		flow := stage4B2ACreateFlow(
			t, admin, stage4BUnique(name), documentType, "always", "0", priority, steps,
		)
		id := text(flow, "id")
		if id == "" {
			t.Fatalf("created %s flow has empty id: %v", documentType, flow)
		}
		createdFlows = append(createdFlows, id)
		t.Cleanup(func() {
			_, _ = admin.post("/system/approval-flows/"+id+"/active", map[string]any{"active": false})
		})
		return id
	}
	adminStep := func(stepName string) []map[string]any {
		return []map[string]any{stage4BUserStep(1, stepName, adminID)}
	}

	shipPayload := func(orderLineID, remark string) map[string]any {
		return map[string]any{
			"shipment_date": today,
			"remark":        remark,
			"lines": []map[string]any{
				{"order_line_id": orderLineID, "quantity": "1"},
			},
		}
	}
	receivePayload := func(orderLineID, remark string) map[string]any {
		return map[string]any{
			"receipt_date": today,
			"remark":       remark,
			"lines": []map[string]any{
				{"order_line_id": orderLineID, "quantity": "1"},
			},
		}
	}
	salesReturnPayload := func(shipmentLineID, remark string) map[string]any {
		return map[string]any{
			"return_date": today,
			"reason":      "customer return",
			"remark":      remark,
			"lines": []map[string]any{
				{"shipment_line_id": shipmentLineID, "quantity": "1"},
			},
		}
	}
	purchaseReturnPayload := func(receiptLineID, remark string) map[string]any {
		return map[string]any{
			"return_date": today,
			"reason":      "supplier return",
			"remark":      remark,
			"lines": []map[string]any{
				{"receipt_line_id": receiptLineID, "quantity": "1"},
			},
		}
	}
	createSalesOrder := func(t *testing.T, remark string) (string, string, string) {
		t.Helper()
		return stage4B2CCreateApprovedSalesOrder(
			t, admin, customerID, warehouseID, materialID, vat0ID, today, "100.00", remark,
		)
	}
	createPurchaseOrder := func(t *testing.T, remark string) (string, string, string) {
		t.Helper()
		return stage4B2CCreateApprovedPurchaseOrder(
			t, admin, supplierID, warehouseID, materialID, vat0ID, today, "100.00", remark,
		)
	}
	createReceipt := func(t *testing.T, remark string) (string, string, string, string) {
		t.Helper()
		receiptID, receiptLineID, orderID, invoiceID, _ := stage3ICreatePurchaseReceipt(
			t, admin, supplierID, warehouseID, materialID, vat0ID,
			"1", "100.00", true, "CNY", "", today, today, remark,
		)
		return receiptID, receiptLineID, orderID, invoiceID
	}
	ensureGLPeriodOpen := func(t *testing.T) map[string]any {
		t.Helper()
		period := stage4B2APeriod(t, admin, year, month)
		if period == nil {
			t.Fatalf("current GL period %s not found", monthCode)
		}
		if text(period, "status") == "closed" {
			admin.mustPost("/finance/periods/"+text(period, "id")+"/reopen", nil, http.StatusOK)
			period = stage4B2APeriod(t, admin, year, month)
		}
		if period == nil || text(period, "status") != "open" {
			t.Fatalf("current GL period after ensure open = %v, want open", period)
		}
		return period
	}
	closeCostPeriod := func(t *testing.T) map[string]any {
		t.Helper()
		closed := stage4C2Close(t, admin, year, month)
		if text(closed, "id") == "" || text(closed, "status") != "closed" {
			t.Fatalf("cost period close response = %v, want closed period with id", closed)
		}
		return closed
	}

	var (
		noFlowShipmentID     string
		noFlowReceiptID      string
		noFlowSalesReturnID  string
		noFlowPurchaseReturn string
		noFlowCostPeriodID   string

		salesShipmentRecord   stage4B2COperationRecord
		purchaseReceiptRecord stage4B2COperationRecord
		salesReturnRecord     stage4B2COperationRecord
		purchaseReturnRecord  stage4B2COperationRecord
		glReopenRecord        stage4B2COperationRecord
		costReopenRecord      stage4B2COperationRecord

		salesReturnRejectedRequestID  string
		purchaseReturnRejectedRequest string
		glReopenRejectedRequestID     string
		costReopenRejectedRequestID   string
		costReopenCancelledRequestID  string

		failureRetryRequestID string
		failedCancelRequestID string
		concurrentRequestID   string
	)

	// 1. With no matching approval flow all six operations keep their legacy
	// 201/200 behaviour and create no operation intent.
	t.Run("no-flow operations remain compatible", func(t *testing.T) {
		ensureGLPeriodOpen(t)
		stage4C2EnsurePeriodOpen(t, admin, year, month)

		orderID, _, orderLineID := createSalesOrder(t, "stage4b2c-noflow-ship")
		beforeShipBalance := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand")
		beforeShipVouchers := stage4B2BVoucherTotal(t, admin)
		shipment := admin.mustPost(
			"/sales/orders/"+orderID+"/ship",
			shipPayload(orderLineID, "stage4b2c-noflow-ship"),
			http.StatusCreated,
		)
		noFlowShipmentID = text(shipment, "id")
		if noFlowShipmentID == "" || text(shipment, "status") != "posted" ||
			text(shipment, "invoice_id") == "" || text(shipment, "voucher_code") == "" {
			t.Fatalf("no-flow shipment = %v, want posted shipment with invoice/voucher", shipment)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeShipBalance-1) {
			t.Fatalf("no-flow shipment on_hand = %v, want %v", got, beforeShipBalance-1)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeShipVouchers+1 {
			t.Fatalf("no-flow shipment voucher total = %d, want %d", got, beforeShipVouchers+1)
		}
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.approval_operation_requests
			WHERE document_type = 'sales_shipment' AND source_id = $1::uuid`, orderID); got != 0 {
			t.Fatalf("no-flow shipment operation intents = %d, want 0", got)
		}
		if got := text(admin.mustGet("/sales/orders/"+orderID, http.StatusOK), "status"); got != "shipped" {
			t.Fatalf("no-flow shipment order status = %q, want shipped", got)
		}

		purchaseOrderID, _, purchaseOrderLineID := createPurchaseOrder(t, "stage4b2c-noflow-receive")
		beforeReceiveBalance := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand")
		beforeReceiveVouchers := stage4B2BVoucherTotal(t, admin)
		receipt := admin.mustPost(
			"/purchase/orders/"+purchaseOrderID+"/receive",
			receivePayload(purchaseOrderLineID, "stage4b2c-noflow-receive"),
			http.StatusCreated,
		)
		noFlowReceiptID = text(receipt, "id")
		if noFlowReceiptID == "" || text(receipt, "status") != "posted" ||
			text(receipt, "payable_id") == "" || text(receipt, "voucher_code") == "" {
			t.Fatalf("no-flow receipt = %v, want posted receipt with payable/voucher", receipt)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeReceiveBalance+1) {
			t.Fatalf("no-flow receipt on_hand = %v, want %v", got, beforeReceiveBalance+1)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeReceiveVouchers+1 {
			t.Fatalf("no-flow receipt voucher total = %d, want %d", got, beforeReceiveVouchers+1)
		}
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.approval_operation_requests
			WHERE document_type = 'purchase_receipt' AND source_id = $1::uuid`, purchaseOrderID); got != 0 {
			t.Fatalf("no-flow receipt operation intents = %d, want 0", got)
		}
		if got := text(admin.mustGet("/purchase/orders/"+purchaseOrderID, http.StatusOK), "status"); got != "received" {
			t.Fatalf("no-flow receipt order status = %q, want received", got)
		}

		returnOrderID, shipmentID, shipmentLineID, invoiceID, _ := createShippedOrder(
			t, admin, customerID, warehouseID, materialID, vat0ID,
			"1", "100.00", true, "stage4b2c-noflow-sales-return",
		)
		beforeReturnBalance := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand")
		beforeReturnVouchers := stage4B2BVoucherTotal(t, admin)
		returned := postReturn(t, admin, shipmentID, shipmentLineID, "1", today, "stage4b2c-noflow-sales-return")
		noFlowSalesReturnID = text(returned, "id")
		if noFlowSalesReturnID == "" || text(returned, "credit_note_id") == "" || text(returned, "voucher_code") == "" {
			t.Fatalf("no-flow sales return = %v, want credit note and voucher", returned)
		}
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.approval_operation_requests
			WHERE document_type = 'sales_return' AND source_id = $1::uuid`, shipmentID); got != 0 {
			t.Fatalf("no-flow sales return operation intents = %d, want 0", got)
		}
		if got := text(shipmentLineByID(t, admin, returnOrderID, shipmentID, shipmentLineID), "returned_qty"); got != "1" {
			t.Fatalf("no-flow sales return shipment line returned_qty = %q, want 1", got)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeReturnBalance+1) {
			t.Fatalf("no-flow sales return on_hand = %v, want %v", got, beforeReturnBalance+1)
		}
		invoice := admin.mustGet("/finance/invoices/"+invoiceID, http.StatusOK)
		if got := text(invoice, "credited_amount"); got != "100.0000" {
			t.Fatalf("no-flow sales return invoice credited_amount = %q, want 100.0000", got)
		}
		if got := text(invoice, "status"); got != "paid" {
			t.Fatalf("no-flow sales return invoice status = %q, want paid", got)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeReturnVouchers+1 {
			t.Fatalf("no-flow sales return voucher total = %d, want %d", got, beforeReturnVouchers+1)
		}

		receiptID, receiptLineID, _, _ := createReceipt(t, "stage4b2c-noflow-purchase-return")
		beforePurchaseReturnBalance := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand")
		beforePurchaseReturnVouchers := stage4B2BVoucherTotal(t, admin)
		purchaseReturn := stage3IPostPurchaseReturn(
			t, admin, receiptID, receiptLineID, "1", today,
			"supplier return", "stage4b2c-noflow-purchase-return",
		)
		noFlowPurchaseReturn = text(purchaseReturn, "id")
		if noFlowPurchaseReturn == "" || text(purchaseReturn, "credit_note_id") == "" ||
			text(purchaseReturn, "voucher_code") == "" {
			t.Fatalf("no-flow purchase return = %v, want credit note and voucher", purchaseReturn)
		}
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.approval_operation_requests
			WHERE document_type = 'purchase_return' AND source_id = $1::uuid`, receiptID); got != 0 {
			t.Fatalf("no-flow purchase return operation intents = %d, want 0", got)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforePurchaseReturnBalance-1) {
			t.Fatalf("no-flow purchase return on_hand = %v, want %v", got, beforePurchaseReturnBalance-1)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforePurchaseReturnVouchers+1 {
			t.Fatalf("no-flow purchase return voucher total = %d, want %d", got, beforePurchaseReturnVouchers+1)
		}

		admin.mustPost("/finance/periods/"+glPeriodID+"/close", nil, http.StatusOK)
		if period := stage4B2APeriod(t, admin, year, month); period == nil || text(period, "status") != "closed" {
			t.Fatalf("GL period after no-flow close = %v, want closed", period)
		}
		reopened := admin.mustPost("/finance/periods/"+glPeriodID+"/reopen", nil, http.StatusOK)
		if text(reopened, "status") != "open" {
			t.Fatalf("no-flow GL period reopen status = %q, want open", text(reopened, "status"))
		}
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.approval_operation_requests
			WHERE document_type = 'gl_period_reopen' AND source_id = $1::uuid`, glPeriodID); got != 0 {
			t.Fatalf("no-flow GL reopen operation intents = %d, want 0", got)
		}

		closedCost := closeCostPeriod(t)
		noFlowCostPeriodID = text(closedCost, "id")
		costReopened := stage4C2Reopen(t, admin, noFlowCostPeriodID, "stage4b2c noflow cost reopen")
		if got := text(costReopened, "status"); got != "open" {
			t.Fatalf("no-flow cost period reopen status = %q, want open", got)
		}
		if got := text(costReopened, "reopen_reason"); got != "stage4b2c noflow cost reopen" {
			t.Fatalf("no-flow cost period reopen_reason = %q, want stage4b2c noflow cost reopen", got)
		}
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.approval_operation_requests
			WHERE document_type = 'cost_period_reopen' AND source_id = $1::uuid`, noFlowCostPeriodID); got != 0 {
			t.Fatalf("no-flow cost reopen operation intents = %d, want 0", got)
		}

		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.approval_operation_requests
			WHERE status = 'pending_approval' AND document_type IN (
				'sales_shipment', 'purchase_receipt', 'sales_return',
				'purchase_return', 'gl_period_reopen', 'cost_period_reopen'
			)`); got != 0 {
			t.Fatalf("pending operation intents after no-flow operations = %d, want 0", got)
		}
	})

	// 2. sales_shipment: matching flow creates a pending request with 202 and
	// no side effects, blocks duplicates, rejects self approval, then the
	// admin approval executes the shipment exactly once.
	t.Run("sales shipment approval lifecycle", func(t *testing.T) {
		ensureGLPeriodOpen(t)
		stage4C2EnsurePeriodOpen(t, admin, year, month)
		flowID := createFlow(t, "s4b2c-shipment", "sales_shipment", 4100, adminStep("Stage 4B2C shipment approver"))
		orderID, orderCode, orderLineID := createSalesOrder(t, "stage4b2c-shipment")

		beforeBalance := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand")
		beforeVouchers := stage4B2BVoucherTotal(t, admin)

		pending := demoAdmin.mustPost(
			"/sales/orders/"+orderID+"/ship",
			shipPayload(orderLineID, "stage4b2c-shipment"),
			http.StatusAccepted,
		)
		intentID := stage4B2CExpectPending(
			t, pending, "sales_shipment", orderCode, orderID, "100.0000", "100.0000", "CNY",
		)

		if got := text(admin.mustGet("/sales/orders/"+orderID, http.StatusOK), "status"); got != "approved" {
			t.Fatalf("order status while shipment pending = %q, want approved", got)
		}
		if got := len(listItems(admin, "/sales/shipments?order_id="+orderID+"&page_size=200", http.StatusOK)); got != 0 {
			t.Fatalf("shipments while pending = %d, want 0", got)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeBalance) {
			t.Fatalf("on_hand while shipment pending = %v, want %v", got, beforeBalance)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeVouchers {
			t.Fatalf("voucher total while shipment pending = %d, want %d", got, beforeVouchers)
		}

		request := stage4B2CApprovalRequestForIntent(t, admin, "sales_shipment", intentID)
		requestID := text(request, "id")
		if requestID == "" {
			t.Fatalf("pending shipment approval request has empty id: %v", request)
		}
		stage4B2CExpectRequestShape(t, request, "sales_shipment", intentID, orderCode)
		if got := text(request, "status"); got != "pending" {
			t.Fatalf("pending shipment request status = %q, want pending", got)
		}
		if got := text(request, "flow_id"); got != flowID {
			t.Fatalf("pending shipment request flow_id = %q, want %q", got, flowID)
		}
		if got := text(request, "execution_status"); got != "none" {
			t.Fatalf("pending shipment request execution_status = %q, want none", got)
		}
		if got := text(request, "execution_error"); got != "" {
			t.Fatalf("pending shipment request execution_error = %q, want empty", got)
		}
		if request["executed_at"] != nil || text(request, "executed_by") != "" {
			t.Fatalf("pending shipment request executed_at/by = %v/%q, want empty", request["executed_at"], text(request, "executed_by"))
		}
		if got := text(request, "amount"); got != "100.0000" {
			t.Fatalf("pending shipment request amount = %q, want 100.0000", got)
		}
		if got := text(request, "base_amount"); got != "100.0000" {
			t.Fatalf("pending shipment request base_amount = %q, want 100.0000", got)
		}
		if got := text(request, "currency"); got != "CNY" {
			t.Fatalf("pending shipment request currency = %q, want CNY", got)
		}
		pendingItem := findItem(stage4BPending(t, admin), "document_id", intentID)
		if pendingItem == nil {
			t.Fatalf("pending list for admin missing shipment intent %s", intentID)
		}
		if got := text(pendingItem, "document_type"); got != "sales_shipment" {
			t.Fatalf("pending shipment item document_type = %q, want sales_shipment", got)
		}
		if got := text(pendingItem, "document_code"); got != orderCode {
			t.Fatalf("pending shipment item document_code = %q, want %q", got, orderCode)
		}

		demoAdmin.expectError(
			http.MethodPost, "/sales/orders/"+orderID+"/ship",
			shipPayload(orderLineID, "stage4b2c-shipment-duplicate"),
			http.StatusConflict, "SALES_SHIPMENT_APPROVAL_PENDING",
		)
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.approval_operation_requests
			WHERE document_type = 'sales_shipment' AND source_id = $1::uuid`, orderID); got != 1 {
			t.Fatalf("shipment operation intents while blocked = %d, want 1", got)
		}

		demoAdmin.expectError(
			http.MethodPost, "/approvals/requests/"+requestID+"/approve",
			map[string]any{"comment": "self approve"}, http.StatusForbidden, "SELF_APPROVAL",
		)
		stillPending := admin.mustGet("/approvals/requests/"+requestID, http.StatusOK)
		if got := text(stillPending, "status"); got != "pending" {
			t.Fatalf("shipment request status after SELF_APPROVAL = %q, want pending", got)
		}

		approved := stage4B2AApprove(t, admin, requestID, "approve shipment")
		executedAt := stage4B2CExpectExecutedRequest(t, approved, "approved", adminID)
		approveAction, count := stage4B2CActionOfType(t, approved, "approve")
		if count != 1 || text(approveAction, "actor_id") != adminID || stage4BInt(t, approveAction, "step_no") != 1 {
			t.Fatalf("shipment approve action = %v (count=%d), want one approve by %s on step 1", approveAction, count, adminID)
		}

		if got := text(admin.mustGet("/sales/orders/"+orderID, http.StatusOK), "status"); got != "shipped" {
			t.Fatalf("order status after shipment approval = %q, want shipped", got)
		}
		shipments := listItems(admin, "/sales/shipments?order_id="+orderID+"&page_size=200", http.StatusOK)
		if len(shipments) != 1 {
			t.Fatalf("shipments after approval = %d, want 1", len(shipments))
		}
		shipment := shipments[0]
		if text(shipment, "status") != "posted" || text(shipment, "invoice_id") == "" {
			t.Fatalf("approved shipment = %v, want posted with invoice", shipment)
		}
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.gl_vouchers
			WHERE source_type = 'sales_shipment' AND source_id = $1::uuid AND status = 'posted'`, text(shipment, "id")); got != 1 {
			t.Fatalf("approved shipment posted vouchers = %d, want 1", got)
		}
		if got := text(shipment, "code"); got == "" {
			t.Fatal("approved shipment code is empty")
		}
		invoice := admin.mustGet("/finance/invoices/"+text(shipment, "invoice_id"), http.StatusOK)
		if got := text(invoice, "total_amount"); got != "100.0000" {
			t.Fatalf("shipment invoice total_amount = %q, want 100.0000", got)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeBalance-1) {
			t.Fatalf("on_hand after shipment approval = %v, want %v", got, beforeBalance-1)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeVouchers+1 {
			t.Fatalf("voucher total after shipment approval = %d, want %d", got, beforeVouchers+1)
		}
		if got := stage4B2CQueryString(t, db, `
			SELECT created_by::text FROM erp.sales_shipments WHERE id = $1::uuid`, text(shipment, "id")); got != demoAdminID {
			t.Fatalf("approved shipment created_by = %q, want requester %q", got, demoAdminID)
		}
		if got := stage4B2CQueryString(t, db, `
			SELECT status FROM erp.approval_operation_requests WHERE id = $1::uuid`, intentID); got != "executed" {
			t.Fatalf("shipment intent status after approval = %q, want executed", got)
		}
		stage4B2CExpectExecutedBy(t, db, "sales_shipment", intentID, adminID, demoAdminID)

		replayed := stage4B2AExecute(t, admin, requestID)
		if got := text(replayed, "status"); got != "approved" {
			t.Fatalf("idempotent shipment execute status = %q, want approved", got)
		}
		if got := text(replayed, "execution_status"); got != "executed" {
			t.Fatalf("idempotent shipment execute execution_status = %q, want executed", got)
		}
		if got := text(replayed, "executed_at"); got != executedAt {
			t.Fatalf("idempotent shipment execute executed_at = %q, want unchanged %q", got, executedAt)
		}
		if got := len(listItems(admin, "/sales/shipments?order_id="+orderID+"&page_size=200", http.StatusOK)); got != 1 {
			t.Fatalf("shipments after idempotent execute = %d, want 1", got)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeBalance-1) {
			t.Fatalf("on_hand after idempotent execute = %v, want %v", got, beforeBalance-1)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeVouchers+1 {
			t.Fatalf("voucher total after idempotent execute = %d, want %d", got, beforeVouchers+1)
		}

		// Reject variant: no side effects and the order block is released.
		rejectOrderID, rejectOrderCode, rejectLineID := createSalesOrder(t, "stage4b2c-shipment-reject")
		beforeRejectBalance := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand")
		beforeRejectVouchers := stage4B2BVoucherTotal(t, admin)
		beforeRejectAllInvoices := stage4B2CListTotal(t, admin, "/finance/invoices?page_size=1")
		beforeRejectInvoices := stage4B2CListTotal(t, admin, "/finance/invoices?invoice_type=receivable&page_size=1")
		rejectPending := demoAdmin.mustPost(
			"/sales/orders/"+rejectOrderID+"/ship",
			shipPayload(rejectLineID, "stage4b2c-shipment-reject"),
			http.StatusAccepted,
		)
		rejectIntent := stage4B2CExpectPending(
			t, rejectPending, "sales_shipment", rejectOrderCode, rejectOrderID, "100.0000", "100.0000", "CNY",
		)
		if findItem(stage4BPending(t, admin), "document_id", rejectIntent) == nil {
			t.Fatalf("pending list missing shipment reject intent %s", rejectIntent)
		}
		rejectRequest := stage4B2CApprovalRequestForIntent(t, admin, "sales_shipment", rejectIntent)
		rejected := stage4B2AReject(t, admin, text(rejectRequest, "id"), "reject shipment")
		stage4B2CExpectExecutedRequest(t, rejected, "rejected", adminID)
		rejectAction, rejectCount := stage4B2CActionOfType(t, rejected, "reject")
		if rejectCount != 1 || text(rejectAction, "actor_id") != adminID {
			t.Fatalf("shipment reject action = %v (count=%d), want one reject by %s", rejectAction, rejectCount, adminID)
		}
		if got := text(admin.mustGet("/sales/orders/"+rejectOrderID, http.StatusOK), "status"); got != "approved" {
			t.Fatalf("order status after shipment reject = %q, want approved", got)
		}
		if got := len(listItems(admin, "/sales/shipments?order_id="+rejectOrderID+"&page_size=200", http.StatusOK)); got != 0 {
			t.Fatalf("shipments after shipment reject = %d, want 0", got)
		}
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.sales_shipments WHERE order_id = $1::uuid`, rejectOrderID); got != 0 {
			t.Fatalf("sales_shipments rows after shipment reject = %d, want 0", got)
		}
		if got := stage4B2CListTotal(t, admin, "/finance/invoices?page_size=1"); got != beforeRejectAllInvoices {
			t.Fatalf("invoice total after shipment reject = %d, want %d", got, beforeRejectAllInvoices)
		}
		if got := stage4B2CListTotal(t, admin, "/finance/invoices?invoice_type=receivable&page_size=1"); got != beforeRejectInvoices {
			t.Fatalf("receivable invoice total after shipment reject = %d, want %d", got, beforeRejectInvoices)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeRejectBalance) {
			t.Fatalf("on_hand after shipment reject = %v, want %v", got, beforeRejectBalance)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeRejectVouchers {
			t.Fatalf("voucher total after shipment reject = %d, want %d", got, beforeRejectVouchers)
		}
		if findItem(stage4BPending(t, admin), "document_id", rejectIntent) != nil {
			t.Fatalf("rejected shipment intent %s still pending", rejectIntent)
		}
		stage4B2CExpectIntentStatus(t, db, rejectIntent, "rejected")

		// Rejection released the order block: a new request is accepted and
		// rejected for cleanup.
		reRelease := demoAdmin.mustPost(
			"/sales/orders/"+rejectOrderID+"/ship",
			shipPayload(rejectLineID, "stage4b2c-shipment-reject-release"),
			http.StatusAccepted,
		)
		reReleaseIntent := stage4B2CExpectPending(
			t, reRelease, "sales_shipment", rejectOrderCode, rejectOrderID, "100.0000", "100.0000", "CNY",
		)
		if reReleaseIntent == rejectIntent {
			t.Fatalf("re-request after shipment reject reused intent %s", reReleaseIntent)
		}
		reReleaseRequest := stage4B2CApprovalRequestForIntent(t, admin, "sales_shipment", reReleaseIntent)
		reReleaseRejected := stage4B2AReject(t, admin, text(reReleaseRequest, "id"), "cleanup shipment reject release")
		stage4B2CExpectExecutedRequest(t, reReleaseRejected, "rejected", adminID)
		if got := len(listItems(admin, "/sales/shipments?order_id="+rejectOrderID+"&page_size=200", http.StatusOK)); got != 0 {
			t.Fatalf("shipments after shipment reject cleanup = %d, want 0", got)
		}

		salesShipmentRecord = stage4B2COperationRecord{
			DocumentType: "sales_shipment", IntentID: intentID, DocumentCode: orderCode,
			RequestID: requestID, ResourceType: "sales_order", ResourceID: orderID,
		}
		deactivateFlow(t, flowID)
	})

	// 3. purchase_receipt: same lifecycle for receiving an approved purchase
	// order.
	t.Run("purchase receipt approval lifecycle", func(t *testing.T) {
		ensureGLPeriodOpen(t)
		stage4C2EnsurePeriodOpen(t, admin, year, month)
		flowID := createFlow(t, "s4b2c-receipt", "purchase_receipt", 4200, adminStep("Stage 4B2C receipt approver"))
		orderID, orderCode, orderLineID := createPurchaseOrder(t, "stage4b2c-receipt")

		beforeBalance := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand")
		beforeVouchers := stage4B2BVoucherTotal(t, admin)

		pending := demoAdmin.mustPost(
			"/purchase/orders/"+orderID+"/receive",
			receivePayload(orderLineID, "stage4b2c-receipt"),
			http.StatusAccepted,
		)
		intentID := stage4B2CExpectPending(
			t, pending, "purchase_receipt", orderCode, orderID, "100.0000", "100.0000", "CNY",
		)

		if got := text(admin.mustGet("/purchase/orders/"+orderID, http.StatusOK), "status"); got != "approved" {
			t.Fatalf("purchase order status while receipt pending = %q, want approved", got)
		}
		if got := len(listItems(admin, "/purchase/receipts?order_id="+orderID+"&page_size=200", http.StatusOK)); got != 0 {
			t.Fatalf("receipts while pending = %d, want 0", got)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeBalance) {
			t.Fatalf("on_hand while receipt pending = %v, want %v", got, beforeBalance)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeVouchers {
			t.Fatalf("voucher total while receipt pending = %d, want %d", got, beforeVouchers)
		}

		request := stage4B2CApprovalRequestForIntent(t, admin, "purchase_receipt", intentID)
		requestID := text(request, "id")
		stage4B2CExpectRequestShape(t, request, "purchase_receipt", intentID, orderCode)
		if text(request, "status") != "pending" || text(request, "flow_id") != flowID {
			t.Fatalf("pending receipt request = %v, want pending for flow %s", request, flowID)
		}
		if got := text(request, "execution_status"); got != "none" || text(request, "execution_error") != "" {
			t.Fatalf("pending receipt execution fields = %q/%q, want none/empty", got, text(request, "execution_error"))
		}
		if findItem(stage4BPending(t, admin), "document_id", intentID) == nil {
			t.Fatalf("pending list missing receipt intent %s", intentID)
		}

		demoAdmin.expectError(
			http.MethodPost, "/purchase/orders/"+orderID+"/receive",
			receivePayload(orderLineID, "stage4b2c-receipt-duplicate"),
			http.StatusConflict, "PURCHASE_RECEIPT_APPROVAL_PENDING",
		)
		demoAdmin.expectError(
			http.MethodPost, "/approvals/requests/"+requestID+"/approve",
			map[string]any{"comment": "self approve"}, http.StatusForbidden, "SELF_APPROVAL",
		)

		approved := stage4B2AApprove(t, admin, requestID, "approve receipt")
		executedAt := stage4B2CExpectExecutedRequest(t, approved, "approved", adminID)

		if got := text(admin.mustGet("/purchase/orders/"+orderID, http.StatusOK), "status"); got != "received" {
			t.Fatalf("purchase order status after receipt approval = %q, want received", got)
		}
		receipts := listItems(admin, "/purchase/receipts?order_id="+orderID+"&page_size=200", http.StatusOK)
		if len(receipts) != 1 {
			t.Fatalf("receipts after approval = %d, want 1", len(receipts))
		}
		receipt := receipts[0]
		if text(receipt, "status") != "posted" || text(receipt, "payable_code") == "" {
			t.Fatalf("approved receipt = %v, want posted with payable code", receipt)
		}
		receiptLines := stage4CItems(t, receipt, "lines")
		if len(receiptLines) != 1 || text(receiptLines[0], "returned_qty") != "0" {
			t.Fatalf("approved receipt lines = %v, want one line with returned_qty 0", receiptLines)
		}
		payableID := stage4B2CQueryString(t, db, `
			SELECT id::text FROM erp.finance_invoices
			WHERE source_type = 'purchase_receipt' AND source_id = $1::uuid AND invoice_type = 'payable'
			LIMIT 1`, text(receipt, "id"))
		if payableID == "" {
			t.Fatalf("approved receipt %s payable invoice missing", text(receipt, "id"))
		}
		payable := admin.mustGet("/finance/invoices/"+payableID, http.StatusOK)
		if got := text(payable, "total_amount"); got != "100.0000" {
			t.Fatalf("receipt payable total_amount = %q, want 100.0000", got)
		}
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.gl_vouchers
			WHERE source_type = 'purchase_receipt' AND source_id = $1::uuid AND status = 'posted'`, text(receipt, "id")); got != 1 {
			t.Fatalf("approved receipt posted vouchers = %d, want 1", got)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeBalance+1) {
			t.Fatalf("on_hand after receipt approval = %v, want %v", got, beforeBalance+1)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeVouchers+1 {
			t.Fatalf("voucher total after receipt approval = %d, want %d", got, beforeVouchers+1)
		}
		if got := stage4B2CQueryString(t, db, `
			SELECT created_by::text FROM erp.purchase_receipts WHERE id = $1::uuid`, text(receipt, "id")); got != demoAdminID {
			t.Fatalf("approved receipt created_by = %q, want requester %q", got, demoAdminID)
		}
		if got := stage4B2CQueryString(t, db, `
			SELECT status FROM erp.approval_operation_requests WHERE id = $1::uuid`, intentID); got != "executed" {
			t.Fatalf("receipt intent status after approval = %q, want executed", got)
		}
		stage4B2CExpectExecutedBy(t, db, "purchase_receipt", intentID, adminID, demoAdminID)

		replayed := stage4B2AExecute(t, admin, requestID)
		if got := text(replayed, "status"); got != "approved" || text(replayed, "execution_status") != "executed" {
			t.Fatalf("idempotent receipt execute = %v, want approved/executed", replayed)
		}
		if got := text(replayed, "executed_at"); got != executedAt {
			t.Fatalf("idempotent receipt execute executed_at = %q, want unchanged %q", got, executedAt)
		}
		if got := len(listItems(admin, "/purchase/receipts?order_id="+orderID+"&page_size=200", http.StatusOK)); got != 1 {
			t.Fatalf("receipts after idempotent execute = %d, want 1", got)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeBalance+1) {
			t.Fatalf("on_hand after idempotent execute = %v, want %v", got, beforeBalance+1)
		}

		// Reject variant: no side effects and the order block is released.
		rejectOrderID, rejectOrderCode, rejectLineID := createPurchaseOrder(t, "stage4b2c-receipt-reject")
		beforeRejectBalance := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand")
		beforeRejectVouchers := stage4B2BVoucherTotal(t, admin)
		beforeRejectAllInvoices := stage4B2CListTotal(t, admin, "/finance/invoices?page_size=1")
		beforeRejectPayables := stage4B2CListTotal(t, admin, "/finance/invoices?invoice_type=payable&page_size=1")
		rejectPending := demoAdmin.mustPost(
			"/purchase/orders/"+rejectOrderID+"/receive",
			receivePayload(rejectLineID, "stage4b2c-receipt-reject"),
			http.StatusAccepted,
		)
		rejectIntent := stage4B2CExpectPending(
			t, rejectPending, "purchase_receipt", rejectOrderCode, rejectOrderID, "100.0000", "100.0000", "CNY",
		)
		if findItem(stage4BPending(t, admin), "document_id", rejectIntent) == nil {
			t.Fatalf("pending list missing receipt reject intent %s", rejectIntent)
		}
		rejectRequest := stage4B2CApprovalRequestForIntent(t, admin, "purchase_receipt", rejectIntent)
		rejected := stage4B2AReject(t, admin, text(rejectRequest, "id"), "reject receipt")
		stage4B2CExpectExecutedRequest(t, rejected, "rejected", adminID)
		rejectAction, rejectCount := stage4B2CActionOfType(t, rejected, "reject")
		if rejectCount != 1 || text(rejectAction, "actor_id") != adminID {
			t.Fatalf("receipt reject action = %v (count=%d), want one reject by %s", rejectAction, rejectCount, adminID)
		}
		if got := text(admin.mustGet("/purchase/orders/"+rejectOrderID, http.StatusOK), "status"); got != "approved" {
			t.Fatalf("purchase order status after receipt reject = %q, want approved", got)
		}
		if got := len(listItems(admin, "/purchase/receipts?order_id="+rejectOrderID+"&page_size=200", http.StatusOK)); got != 0 {
			t.Fatalf("receipts after receipt reject = %d, want 0", got)
		}
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.purchase_receipts WHERE order_id = $1::uuid`, rejectOrderID); got != 0 {
			t.Fatalf("purchase_receipts rows after receipt reject = %d, want 0", got)
		}
		if got := stage4B2CListTotal(t, admin, "/finance/invoices?page_size=1"); got != beforeRejectAllInvoices {
			t.Fatalf("invoice total after receipt reject = %d, want %d", got, beforeRejectAllInvoices)
		}
		if got := stage4B2CListTotal(t, admin, "/finance/invoices?invoice_type=payable&page_size=1"); got != beforeRejectPayables {
			t.Fatalf("payable invoice total after receipt reject = %d, want %d", got, beforeRejectPayables)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeRejectBalance) {
			t.Fatalf("on_hand after receipt reject = %v, want %v", got, beforeRejectBalance)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeRejectVouchers {
			t.Fatalf("voucher total after receipt reject = %d, want %d", got, beforeRejectVouchers)
		}
		if findItem(stage4BPending(t, admin), "document_id", rejectIntent) != nil {
			t.Fatalf("rejected receipt intent %s still pending", rejectIntent)
		}
		stage4B2CExpectIntentStatus(t, db, rejectIntent, "rejected")

		// Rejection released the order block: a new request is accepted and
		// rejected for cleanup.
		reRelease := demoAdmin.mustPost(
			"/purchase/orders/"+rejectOrderID+"/receive",
			receivePayload(rejectLineID, "stage4b2c-receipt-reject-release"),
			http.StatusAccepted,
		)
		reReleaseIntent := stage4B2CExpectPending(
			t, reRelease, "purchase_receipt", rejectOrderCode, rejectOrderID, "100.0000", "100.0000", "CNY",
		)
		if reReleaseIntent == rejectIntent {
			t.Fatalf("re-request after receipt reject reused intent %s", reReleaseIntent)
		}
		reReleaseRequest := stage4B2CApprovalRequestForIntent(t, admin, "purchase_receipt", reReleaseIntent)
		reReleaseRejected := stage4B2AReject(t, admin, text(reReleaseRequest, "id"), "cleanup receipt reject release")
		stage4B2CExpectExecutedRequest(t, reReleaseRejected, "rejected", adminID)
		if got := len(listItems(admin, "/purchase/receipts?order_id="+rejectOrderID+"&page_size=200", http.StatusOK)); got != 0 {
			t.Fatalf("receipts after receipt reject cleanup = %d, want 0", got)
		}

		purchaseReceiptRecord = stage4B2COperationRecord{
			DocumentType: "purchase_receipt", IntentID: intentID, DocumentCode: orderCode,
			RequestID: requestID, ResourceType: "purchase_order", ResourceID: orderID,
		}
		deactivateFlow(t, flowID)
	})

	// 4. sales_return: pending return leaves shipment/invoice/inventory/GL
	// untouched; approval executes the return once; rejection has no side
	// effects and releases the shipment block.
	t.Run("sales return approval lifecycle", func(t *testing.T) {
		ensureGLPeriodOpen(t)
		stage4C2EnsurePeriodOpen(t, admin, year, month)
		flowID := createFlow(t, "s4b2c-sales-return", "sales_return", 4300, adminStep("Stage 4B2C sales return approver"))

		orderID, shipmentID, shipmentLineID, invoiceID, _ := createShippedOrder(
			t, admin, customerID, warehouseID, materialID, vat0ID,
			"1", "100.00", true, "stage4b2c-sales-return",
		)
		shipment := stage4B2CFindShipment(t, admin, orderID, shipmentID)
		shipmentCode := text(shipment, "code")
		if shipmentCode == "" {
			t.Fatalf("sales return shipment %s has empty code", shipmentID)
		}

		beforeBalance := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand")
		beforeVouchers := stage4B2BVoucherTotal(t, admin)
		beforeInvoice := admin.mustGet("/finance/invoices/"+invoiceID, http.StatusOK)
		if got := text(beforeInvoice, "credited_amount"); got != "0.0000" {
			t.Fatalf("invoice credited before return = %q, want 0.0000", got)
		}

		pending := demoAdmin.mustPost(
			"/sales/shipments/"+shipmentID+"/returns",
			salesReturnPayload(shipmentLineID, "stage4b2c-sales-return"),
			http.StatusAccepted,
		)
		intentID := stage4B2CExpectPending(
			t, pending, "sales_return", shipmentCode, shipmentID, "100.0000", "100.0000", "CNY",
		)
		if got := text(shipmentLineByID(t, admin, orderID, shipmentID, shipmentLineID), "returned_qty"); got != "0" {
			t.Fatalf("returned_qty while pending = %q, want 0", got)
		}
		if got := len(listItems(admin, "/sales/returns?shipment_id="+shipmentID+"&page_size=200", http.StatusOK)); got != 0 {
			t.Fatalf("sales returns while pending = %d, want 0", got)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeBalance) {
			t.Fatalf("on_hand while sales return pending = %v, want %v", got, beforeBalance)
		}
		midInvoice := admin.mustGet("/finance/invoices/"+invoiceID, http.StatusOK)
		if text(midInvoice, "credited_amount") != "0.0000" || text(midInvoice, "status") != "open" {
			t.Fatalf("invoice while sales return pending = %v, want credited 0/open", midInvoice)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeVouchers {
			t.Fatalf("voucher total while sales return pending = %d, want %d", got, beforeVouchers)
		}

		request := stage4B2CApprovalRequestForIntent(t, admin, "sales_return", intentID)
		requestID := text(request, "id")
		stage4B2CExpectRequestShape(t, request, "sales_return", intentID, shipmentCode)
		if text(request, "status") != "pending" || text(request, "flow_id") != flowID {
			t.Fatalf("pending sales return request = %v, want pending for flow %s", request, flowID)
		}
		if findItem(stage4BPending(t, admin), "document_id", intentID) == nil {
			t.Fatalf("pending list missing sales return intent %s", intentID)
		}

		demoAdmin.expectError(
			http.MethodPost, "/sales/shipments/"+shipmentID+"/returns",
			salesReturnPayload(shipmentLineID, "stage4b2c-sales-return-duplicate"),
			http.StatusConflict, "SALES_RETURN_APPROVAL_PENDING",
		)

		approved := stage4B2AApprove(t, admin, requestID, "approve sales return")
		executedAt := stage4B2CExpectExecutedRequest(t, approved, "approved", adminID)

		if got := text(shipmentLineByID(t, admin, orderID, shipmentID, shipmentLineID), "returned_qty"); got != "1" {
			t.Fatalf("returned_qty after sales return approval = %q, want 1", got)
		}
		returns := listItems(admin, "/sales/returns?shipment_id="+shipmentID+"&page_size=200", http.StatusOK)
		if len(returns) != 1 {
			t.Fatalf("sales returns after approval = %d, want 1", len(returns))
		}
		item := returns[0]
		if text(item, "status") != "posted" || text(item, "credit_note_id") == "" || text(item, "voucher_code") == "" {
			t.Fatalf("approved sales return = %v, want posted with credit note/voucher", item)
		}
		if got := text(item, "credit_note_status"); got != "applied" {
			t.Fatalf("approved sales return credit_note_status = %q, want applied", got)
		}
		if got := text(item, "total_amount"); got != "100.0000" {
			t.Fatalf("approved sales return total_amount = %q, want 100.0000", got)
		}
		invoiceAfter := admin.mustGet("/finance/invoices/"+invoiceID, http.StatusOK)
		if text(invoiceAfter, "credited_amount") != "100.0000" || text(invoiceAfter, "outstanding_amount") != "0.0000" ||
			text(invoiceAfter, "status") != "paid" {
			t.Fatalf("invoice after sales return approval = %v, want credited 100/outstanding 0/paid", invoiceAfter)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeBalance+1) {
			t.Fatalf("on_hand after sales return approval = %v, want %v", got, beforeBalance+1)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeVouchers+1 {
			t.Fatalf("voucher total after sales return approval = %d, want %d", got, beforeVouchers+1)
		}
		if got := stage4B2CQueryString(t, db, `
			SELECT created_by::text FROM erp.sales_returns WHERE id = $1::uuid`, text(item, "id")); got != demoAdminID {
			t.Fatalf("approved sales return created_by = %q, want requester %q", got, demoAdminID)
		}
		stage4B2CExpectExecutedBy(t, db, "sales_return", intentID, adminID, demoAdminID)

		replayed := stage4B2AExecute(t, admin, requestID)
		if text(replayed, "status") != "approved" || text(replayed, "execution_status") != "executed" ||
			text(replayed, "executed_at") != executedAt {
			t.Fatalf("idempotent sales return execute = %v, want unchanged approved/executed", replayed)
		}
		if got := len(listItems(admin, "/sales/returns?shipment_id="+shipmentID+"&page_size=200", http.StatusOK)); got != 1 {
			t.Fatalf("sales returns after idempotent execute = %d, want 1", got)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeBalance+1) {
			t.Fatalf("on_hand after idempotent sales return execute = %v, want %v", got, beforeBalance+1)
		}

		salesReturnRecord = stage4B2COperationRecord{
			DocumentType: "sales_return", IntentID: intentID, DocumentCode: shipmentCode,
			RequestID: requestID, ResourceType: "sales_shipment", ResourceID: shipmentID,
		}

		// Reject variant: no side effects and the shipment block is released.
		order2, shipment2, line2, invoice2, _ := createShippedOrder(
			t, admin, customerID, warehouseID, materialID, vat0ID,
			"1", "100.00", true, "stage4b2c-sales-return-reject",
		)
		shipment2Code := text(stage4B2CFindShipment(t, admin, order2, shipment2), "code")
		beforeRejectBalance := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand")
		beforeRejectVouchers := stage4B2BVoucherTotal(t, admin)
		pending2 := demoAdmin.mustPost(
			"/sales/shipments/"+shipment2+"/returns",
			salesReturnPayload(line2, "stage4b2c-sales-return-reject"),
			http.StatusAccepted,
		)
		intent2 := stage4B2CExpectPending(
			t, pending2, "sales_return", shipment2Code, shipment2, "100.0000", "100.0000", "CNY",
		)
		request2 := stage4B2CApprovalRequestForIntent(t, admin, "sales_return", intent2)
		request2ID := text(request2, "id")
		rejected := stage4B2AReject(t, admin, request2ID, "reject sales return")
		stage4B2CExpectExecutedRequest(t, rejected, "rejected", adminID)
		rejectAction, count := stage4B2CActionOfType(t, rejected, "reject")
		if count != 1 || text(rejectAction, "actor_id") != adminID {
			t.Fatalf("sales return reject action = %v (count=%d), want one reject by %s", rejectAction, count, adminID)
		}
		if got := text(shipmentLineByID(t, admin, order2, shipment2, line2), "returned_qty"); got != "0" {
			t.Fatalf("returned_qty after sales return reject = %q, want 0", got)
		}
		if got := len(listItems(admin, "/sales/returns?shipment_id="+shipment2+"&page_size=200", http.StatusOK)); got != 0 {
			t.Fatalf("sales returns after reject = %d, want 0", got)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeRejectBalance) {
			t.Fatalf("on_hand after sales return reject = %v, want %v", got, beforeRejectBalance)
		}
		invoice2After := admin.mustGet("/finance/invoices/"+invoice2, http.StatusOK)
		if text(invoice2After, "credited_amount") != "0.0000" || text(invoice2After, "status") != "open" {
			t.Fatalf("invoice after sales return reject = %v, want credited 0/open", invoice2After)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeRejectVouchers {
			t.Fatalf("voucher total after sales return reject = %d, want %d", got, beforeRejectVouchers)
		}
		if findItem(stage4BPending(t, admin), "document_id", intent2) != nil {
			t.Fatalf("rejected sales return intent %s still pending", intent2)
		}
		salesReturnRejectedRequestID = request2ID

		// A fresh request is allowed after rejection; reject it for cleanup.
		pending3 := demoAdmin.mustPost(
			"/sales/shipments/"+shipment2+"/returns",
			salesReturnPayload(line2, "stage4b2c-sales-return-reject-release"),
			http.StatusAccepted,
		)
		intent3 := stage4B2CExpectPending(
			t, pending3, "sales_return", shipment2Code, shipment2, "100.0000", "100.0000", "CNY",
		)
		if intent3 == intent2 {
			t.Fatalf("re-request after sales return reject reused intent %s", intent3)
		}
		request3 := stage4B2CApprovalRequestForIntent(t, admin, "sales_return", intent3)
		rejected3 := stage4B2AReject(t, admin, text(request3, "id"), "cleanup sales return release")
		stage4B2CExpectExecutedRequest(t, rejected3, "rejected", adminID)
		if got := len(listItems(admin, "/sales/returns?shipment_id="+shipment2+"&page_size=200", http.StatusOK)); got != 0 {
			t.Fatalf("sales returns after release cleanup = %d, want 0", got)
		}
		deactivateFlow(t, flowID)
	})

	// 5. purchase_return: pending return leaves receipt/invoice/inventory/GL
	// untouched; approval executes once; rejection has no side effects and
	// releases the receipt block.
	t.Run("purchase return approval lifecycle", func(t *testing.T) {
		ensureGLPeriodOpen(t)
		stage4C2EnsurePeriodOpen(t, admin, year, month)
		flowID := createFlow(t, "s4b2c-purchase-return", "purchase_return", 4400, adminStep("Stage 4B2C purchase return approver"))

		receiptID, receiptLineID, orderID, invoiceID := createReceipt(t, "stage4b2c-purchase-return")
		receipt := stage4B2CFindReceipt(t, admin, orderID, receiptID)
		receiptCode := text(receipt, "code")
		if receiptCode == "" {
			t.Fatalf("purchase return receipt %s has empty code", receiptID)
		}

		beforeBalance := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand")
		beforeVouchers := stage4B2BVoucherTotal(t, admin)
		beforeInvoice := admin.mustGet("/finance/invoices/"+invoiceID, http.StatusOK)
		if got := text(beforeInvoice, "credited_amount"); got != "0.0000" {
			t.Fatalf("payable credited before return = %q, want 0.0000", got)
		}

		pending := demoAdmin.mustPost(
			"/purchase/receipts/"+receiptID+"/returns",
			purchaseReturnPayload(receiptLineID, "stage4b2c-purchase-return"),
			http.StatusAccepted,
		)
		intentID := stage4B2CExpectPending(
			t, pending, "purchase_return", receiptCode, receiptID, "100.0000", "100.0000", "CNY",
		)
		if got := text(stage3IReceiptLineByID(t, admin, orderID, receiptID, receiptLineID), "returned_qty"); got != "0" {
			t.Fatalf("receipt returned_qty while pending = %q, want 0", got)
		}
		if got := len(listItems(admin, "/purchase/returns?receipt_id="+receiptID+"&page_size=200", http.StatusOK)); got != 0 {
			t.Fatalf("purchase returns while pending = %d, want 0", got)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeBalance) {
			t.Fatalf("on_hand while purchase return pending = %v, want %v", got, beforeBalance)
		}
		midInvoice := admin.mustGet("/finance/invoices/"+invoiceID, http.StatusOK)
		if text(midInvoice, "credited_amount") != "0.0000" || text(midInvoice, "status") != "open" {
			t.Fatalf("payable while purchase return pending = %v, want credited 0/open", midInvoice)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeVouchers {
			t.Fatalf("voucher total while purchase return pending = %d, want %d", got, beforeVouchers)
		}

		request := stage4B2CApprovalRequestForIntent(t, admin, "purchase_return", intentID)
		requestID := text(request, "id")
		stage4B2CExpectRequestShape(t, request, "purchase_return", intentID, receiptCode)
		if text(request, "status") != "pending" || text(request, "flow_id") != flowID {
			t.Fatalf("pending purchase return request = %v, want pending for flow %s", request, flowID)
		}
		if findItem(stage4BPending(t, admin), "document_id", intentID) == nil {
			t.Fatalf("pending list missing purchase return intent %s", intentID)
		}

		demoAdmin.expectError(
			http.MethodPost, "/purchase/receipts/"+receiptID+"/returns",
			purchaseReturnPayload(receiptLineID, "stage4b2c-purchase-return-duplicate"),
			http.StatusConflict, "PURCHASE_RETURN_APPROVAL_PENDING",
		)

		approved := stage4B2AApprove(t, admin, requestID, "approve purchase return")
		executedAt := stage4B2CExpectExecutedRequest(t, approved, "approved", adminID)

		if got := text(stage3IReceiptLineByID(t, admin, orderID, receiptID, receiptLineID), "returned_qty"); got != "1" {
			t.Fatalf("receipt returned_qty after purchase return approval = %q, want 1", got)
		}
		returns := listItems(admin, "/purchase/returns?receipt_id="+receiptID+"&page_size=200", http.StatusOK)
		if len(returns) != 1 {
			t.Fatalf("purchase returns after approval = %d, want 1", len(returns))
		}
		item := returns[0]
		if text(item, "status") != "posted" || text(item, "credit_note_id") == "" || text(item, "voucher_code") == "" {
			t.Fatalf("approved purchase return = %v, want posted with credit note/voucher", item)
		}
		if got := text(item, "credit_note_status"); got != "applied" {
			t.Fatalf("approved purchase return credit_note_status = %q, want applied", got)
		}
		if got := text(item, "total_amount"); got != "100.0000" {
			t.Fatalf("approved purchase return total_amount = %q, want 100.0000", got)
		}
		invoiceAfter := admin.mustGet("/finance/invoices/"+invoiceID, http.StatusOK)
		if text(invoiceAfter, "credited_amount") != "100.0000" || text(invoiceAfter, "outstanding_amount") != "0.0000" ||
			text(invoiceAfter, "status") != "paid" {
			t.Fatalf("payable after purchase return approval = %v, want credited 100/outstanding 0/paid", invoiceAfter)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeBalance-1) {
			t.Fatalf("on_hand after purchase return approval = %v, want %v", got, beforeBalance-1)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeVouchers+1 {
			t.Fatalf("voucher total after purchase return approval = %d, want %d", got, beforeVouchers+1)
		}
		if got := stage4B2CQueryString(t, db, `
			SELECT created_by::text FROM erp.purchase_returns WHERE id = $1::uuid`, text(item, "id")); got != demoAdminID {
			t.Fatalf("approved purchase return created_by = %q, want requester %q", got, demoAdminID)
		}
		stage4B2CExpectExecutedBy(t, db, "purchase_return", intentID, adminID, demoAdminID)

		replayed := stage4B2AExecute(t, admin, requestID)
		if text(replayed, "status") != "approved" || text(replayed, "execution_status") != "executed" ||
			text(replayed, "executed_at") != executedAt {
			t.Fatalf("idempotent purchase return execute = %v, want unchanged approved/executed", replayed)
		}
		if got := len(listItems(admin, "/purchase/returns?receipt_id="+receiptID+"&page_size=200", http.StatusOK)); got != 1 {
			t.Fatalf("purchase returns after idempotent execute = %d, want 1", got)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeBalance-1) {
			t.Fatalf("on_hand after idempotent purchase return execute = %v, want %v", got, beforeBalance-1)
		}

		purchaseReturnRecord = stage4B2COperationRecord{
			DocumentType: "purchase_return", IntentID: intentID, DocumentCode: receiptCode,
			RequestID: requestID, ResourceType: "purchase_receipt", ResourceID: receiptID,
		}

		// Reject variant with no side effects and block release.
		receipt2, receiptLine2, order2, invoice2 := createReceipt(t, "stage4b2c-purchase-return-reject")
		receipt2Code := text(stage4B2CFindReceipt(t, admin, order2, receipt2), "code")
		beforeRejectBalance := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand")
		beforeRejectVouchers := stage4B2BVoucherTotal(t, admin)
		pending2 := demoAdmin.mustPost(
			"/purchase/receipts/"+receipt2+"/returns",
			purchaseReturnPayload(receiptLine2, "stage4b2c-purchase-return-reject"),
			http.StatusAccepted,
		)
		intent2 := stage4B2CExpectPending(
			t, pending2, "purchase_return", receipt2Code, receipt2, "100.0000", "100.0000", "CNY",
		)
		request2 := stage4B2CApprovalRequestForIntent(t, admin, "purchase_return", intent2)
		request2ID := text(request2, "id")
		rejected := stage4B2AReject(t, admin, request2ID, "reject purchase return")
		stage4B2CExpectExecutedRequest(t, rejected, "rejected", adminID)
		rejectAction, count := stage4B2CActionOfType(t, rejected, "reject")
		if count != 1 || text(rejectAction, "actor_id") != adminID {
			t.Fatalf("purchase return reject action = %v (count=%d), want one reject by %s", rejectAction, count, adminID)
		}
		if got := text(stage3IReceiptLineByID(t, admin, order2, receipt2, receiptLine2), "returned_qty"); got != "0" {
			t.Fatalf("receipt returned_qty after purchase return reject = %q, want 0", got)
		}
		if got := len(listItems(admin, "/purchase/returns?receipt_id="+receipt2+"&page_size=200", http.StatusOK)); got != 0 {
			t.Fatalf("purchase returns after reject = %d, want 0", got)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeRejectBalance) {
			t.Fatalf("on_hand after purchase return reject = %v, want %v", got, beforeRejectBalance)
		}
		invoice2After := admin.mustGet("/finance/invoices/"+invoice2, http.StatusOK)
		if text(invoice2After, "credited_amount") != "0.0000" || text(invoice2After, "status") != "open" {
			t.Fatalf("payable after purchase return reject = %v, want credited 0/open", invoice2After)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeRejectVouchers {
			t.Fatalf("voucher total after purchase return reject = %d, want %d", got, beforeRejectVouchers)
		}
		purchaseReturnRejectedRequest = request2ID

		pending3 := demoAdmin.mustPost(
			"/purchase/receipts/"+receipt2+"/returns",
			purchaseReturnPayload(receiptLine2, "stage4b2c-purchase-return-reject-release"),
			http.StatusAccepted,
		)
		intent3 := stage4B2CExpectPending(
			t, pending3, "purchase_return", receipt2Code, receipt2, "100.0000", "100.0000", "CNY",
		)
		if intent3 == intent2 {
			t.Fatalf("re-request after purchase return reject reused intent %s", intent3)
		}
		request3 := stage4B2CApprovalRequestForIntent(t, admin, "purchase_return", intent3)
		rejected3 := stage4B2AReject(t, admin, text(request3, "id"), "cleanup purchase return release")
		stage4B2CExpectExecutedRequest(t, rejected3, "rejected", adminID)
		deactivateFlow(t, flowID)
	})

	// 6. gl_period_reopen: pending reopen keeps the period closed and blocks a
	// duplicate; approval reopens once as the requester; rejection leaves it
	// closed and releases the block; an already open period stays a legacy
	// 200 no-op without creating an intent.
	t.Run("gl period reopen approval lifecycle", func(t *testing.T) {
		ensureGLPeriodOpen(t)
		flowID := createFlow(t, "s4b2c-gl-reopen", "gl_period_reopen", 4500, adminStep("Stage 4B2C GL reopen approver"))

		// Post a manual P&L expense voucher so closing the period produces a
		// period_close voucher (earlier revenue and returns can net to zero)
		// and reopening produces a period_close_reversal voucher.
		accounts := getArray(admin, "/finance/accounts?page_size=200", http.StatusOK)
		expenseAccount := findItem(accounts, "code", "6602")
		bankAccount := findItem(accounts, "code", "1002")
		if expenseAccount == nil || bankAccount == nil {
			t.Fatal("accounts 6602/1002 missing for GL reopen fixture")
		}
		manualVoucher := admin.mustPost("/finance/vouchers", map[string]any{
			"voucher_date": periodEnd,
			"memo":         "stage4b2c GL reopen P&L fixture",
			"lines": []map[string]any{
				{"account_id": text(expenseAccount, "id"), "summary": "fixture expense", "debit": "50.00", "credit": "0"},
				{"account_id": text(bankAccount, "id"), "summary": "fixture bank", "debit": "0", "credit": "50.00"},
			},
		}, http.StatusCreated)
		manualVoucherID := text(manualVoucher, "id")
		if manualVoucherID == "" {
			t.Fatalf("GL reopen fixture voucher missing id: %v", manualVoucher)
		}
		admin.mustPost("/finance/vouchers/"+manualVoucherID+"/post", nil, http.StatusOK)

		periodCloseBefore := stage4B2CVoucherCount(t, admin, "period_close")
		vouchersBeforeClose := stage4B2BVoucherTotal(t, admin)
		admin.mustPost("/finance/periods/"+glPeriodID+"/close", nil, http.StatusOK)
		if period := stage4B2APeriod(t, admin, year, month); period == nil || text(period, "status") != "closed" {
			t.Fatalf("GL period after close = %v, want closed", period)
		}
		if got := stage4B2CVoucherCount(t, admin, "period_close"); got != periodCloseBefore+1 {
			t.Fatalf("period_close voucher count after close = %d, want %d", got, periodCloseBefore+1)
		}
		if got := stage4B2BVoucherTotal(t, admin); got <= vouchersBeforeClose {
			t.Fatalf("voucher total after close = %d, want > %d", got, vouchersBeforeClose)
		}
		closingVoucherID := stage4B2CQueryString(t, db, `
			SELECT COALESCE(voucher_id::text, '') FROM erp.gl_period_closes
			WHERE period_id = $1::uuid ORDER BY created_at DESC, id DESC LIMIT 1`, glPeriodID)
		if closingVoucherID == "" {
			t.Fatal("GL period close did not create a closing voucher")
		}

		beforePendingVouchers := stage4B2BVoucherTotal(t, admin)
		beforePendingReversals := stage4B2CVoucherCount(t, admin, "period_close_reversal")
		beforePendingBalance := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand")
		pending := demoAdmin.mustPost("/finance/periods/"+glPeriodID+"/reopen", nil, http.StatusAccepted)
		intentID := stage4B2CExpectPending(
			t, pending, "gl_period_reopen", monthCode, glPeriodID, "0.0000", "0.0000", "CNY",
		)
		if period := stage4B2APeriod(t, admin, year, month); period == nil || text(period, "status") != "closed" {
			t.Fatalf("GL period while reopen pending = %v, want closed", period)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforePendingVouchers {
			t.Fatalf("voucher total while GL reopen pending = %d, want %d", got, beforePendingVouchers)
		}
		if got := stage4B2CVoucherCount(t, admin, "period_close_reversal"); got != beforePendingReversals {
			t.Fatalf("period_close_reversal count while GL reopen pending = %d, want %d", got, beforePendingReversals)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforePendingBalance) {
			t.Fatalf("on_hand while GL reopen pending = %v, want %v", got, beforePendingBalance)
		}
		demoAdmin.expectError(
			http.MethodPost, "/finance/periods/"+glPeriodID+"/reopen", nil,
			http.StatusConflict, "GL_PERIOD_REOPEN_APPROVAL_PENDING",
		)
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.approval_operation_requests
			WHERE document_type = 'gl_period_reopen' AND source_id = $1::uuid AND status = 'pending_approval'`, glPeriodID); got != 1 {
			t.Fatalf("pending GL reopen intents = %d, want 1", got)
		}

		request := stage4B2CApprovalRequestForIntent(t, admin, "gl_period_reopen", intentID)
		requestID := text(request, "id")
		stage4B2CExpectRequestShape(t, request, "gl_period_reopen", intentID, monthCode)
		if text(request, "status") != "pending" || text(request, "flow_id") != flowID ||
			text(request, "amount") != "0.0000" || text(request, "base_amount") != "0.0000" ||
			text(request, "currency") != "CNY" {
			t.Fatalf("pending GL reopen request = %v, want pending zero-amount CNY request in flow %s", request, flowID)
		}
		if findItem(stage4BPending(t, admin), "document_id", intentID) == nil {
			t.Fatalf("pending list missing GL reopen intent %s", intentID)
		}

		approved := stage4B2AApprove(t, admin, requestID, "approve GL reopen")
		executedAt := stage4B2CExpectExecutedRequest(t, approved, "approved", adminID)
		if period := stage4B2APeriod(t, admin, year, month); period == nil || text(period, "status") != "open" {
			t.Fatalf("GL period after reopen approval = %v, want open", period)
		}
		if got := stage4B2CQueryString(t, db, `
			SELECT COALESCE(reopened_by::text, '') FROM erp.gl_period_closes
			WHERE period_id = $1::uuid ORDER BY created_at DESC, id DESC LIMIT 1`, glPeriodID); got != demoAdminID {
			t.Fatalf("GL period close reopened_by = %q, want requester %q", got, demoAdminID)
		}
		if got := stage4B2CQueryString(t, db, `
			SELECT status FROM erp.gl_period_closes
			WHERE period_id = $1::uuid ORDER BY created_at DESC, id DESC LIMIT 1`, glPeriodID); got != "reopened" {
			t.Fatalf("GL period close status after reopen = %q, want reopened", got)
		}
		reversalVoucherID := stage4B2CQueryString(t, db, `
			SELECT COALESCE(reversal_voucher_id::text, '') FROM erp.gl_period_closes
			WHERE period_id = $1::uuid ORDER BY created_at DESC, id DESC LIMIT 1`, glPeriodID)
		if reversalVoucherID == "" {
			t.Fatal("GL period close after reopen missing reversal_voucher_id")
		}
		reversalVoucher := admin.mustGet("/finance/vouchers/"+reversalVoucherID, http.StatusOK)
		if text(reversalVoucher, "voucher_type") != "period_close_reversal" ||
			text(reversalVoucher, "source_type") != "period_close_reversal" ||
			text(reversalVoucher, "source_code") != monthCode ||
			text(reversalVoucher, "status") != "posted" ||
			text(reversalVoucher, "reversal_of_voucher_id") != closingVoucherID {
			t.Fatalf("GL reopen reversal voucher = %v, want posted period_close_reversal for %s reversing %s",
				reversalVoucher, monthCode, closingVoucherID)
		}
		reversalList := listItems(admin, "/finance/vouchers?voucher_type=period_close_reversal&page_size=200", http.StatusOK)
		if findItem(reversalList, "id", reversalVoucherID) == nil {
			t.Fatalf("filtered period_close_reversal list missing voucher %s", reversalVoucherID)
		}
		if got := stage4B2CVoucherCount(t, admin, "period_close_reversal"); got != beforePendingReversals+1 {
			t.Fatalf("period_close_reversal count after reopen = %d, want %d", got, beforePendingReversals+1)
		}
		vouchersAfterReopen := stage4B2BVoucherTotal(t, admin)
		if vouchersAfterReopen <= beforePendingVouchers {
			t.Fatalf("voucher total after reopen = %d, want > %d", vouchersAfterReopen, beforePendingVouchers)
		}
		if got := stage4B2CQueryString(t, db, `
			SELECT status FROM erp.approval_operation_requests WHERE id = $1::uuid`, intentID); got != "executed" {
			t.Fatalf("GL reopen intent status after approval = %q, want executed", got)
		}
		stage4B2CExpectExecutedBy(t, db, "gl_period_reopen", intentID, adminID, demoAdminID)

		replayed := stage4B2AExecute(t, admin, requestID)
		if text(replayed, "status") != "approved" || text(replayed, "execution_status") != "executed" ||
			text(replayed, "executed_at") != executedAt {
			t.Fatalf("idempotent GL reopen execute = %v, want unchanged approved/executed", replayed)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != vouchersAfterReopen {
			t.Fatalf("voucher total after idempotent GL reopen execute = %d, want %d", got, vouchersAfterReopen)
		}

		noop := demoAdmin.mustPost("/finance/periods/"+glPeriodID+"/reopen", nil, http.StatusOK)
		if text(noop, "id") != glPeriodID || text(noop, "status") != "open" {
			t.Fatalf("open GL period reopen no-op = %v, want id %s/status open", noop, glPeriodID)
		}
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.approval_operation_requests
			WHERE document_type = 'gl_period_reopen' AND source_id = $1::uuid AND status = 'pending_approval'`, glPeriodID); got != 0 {
			t.Fatalf("pending GL reopen intents after open no-op = %d, want 0", got)
		}
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.approval_operation_requests
			WHERE document_type = 'gl_period_reopen' AND source_id = $1::uuid`, glPeriodID); got != 1 {
			t.Fatalf("total GL reopen intents after open no-op = %d, want 1", got)
		}

		glReopenRecord = stage4B2COperationRecord{
			DocumentType: "gl_period_reopen", IntentID: intentID, DocumentCode: monthCode,
			RequestID: requestID, ResourceType: "gl_period", ResourceID: glPeriodID,
		}

		// Reject variant: period stays closed, no new reversal voucher, then a
		// new request is allowed after rejection.
		periodCloseBeforeReject := stage4B2CVoucherCount(t, admin, "period_close")
		admin.mustPost("/finance/periods/"+glPeriodID+"/close", nil, http.StatusOK)
		if got := stage4B2CVoucherCount(t, admin, "period_close"); got != periodCloseBeforeReject+1 {
			t.Fatalf("period_close voucher count after reject close = %d, want %d", got, periodCloseBeforeReject+1)
		}
		beforeRejectVouchers := stage4B2BVoucherTotal(t, admin)
		beforeRejectReversals := stage4B2CVoucherCount(t, admin, "period_close_reversal")
		pending2 := demoAdmin.mustPost("/finance/periods/"+glPeriodID+"/reopen", nil, http.StatusAccepted)
		intent2 := stage4B2CExpectPending(
			t, pending2, "gl_period_reopen", monthCode, glPeriodID, "0.0000", "0.0000", "CNY",
		)
		if period := stage4B2APeriod(t, admin, year, month); period == nil || text(period, "status") != "closed" {
			t.Fatalf("GL period while reject reopen pending = %v, want closed", period)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeRejectVouchers {
			t.Fatalf("voucher total while reject reopen pending = %d, want %d", got, beforeRejectVouchers)
		}
		request2 := stage4B2CApprovalRequestForIntent(t, admin, "gl_period_reopen", intent2)
		request2ID := text(request2, "id")
		rejected := stage4B2AReject(t, admin, request2ID, "reject GL reopen")
		stage4B2CExpectExecutedRequest(t, rejected, "rejected", adminID)
		if period := stage4B2APeriod(t, admin, year, month); period == nil || text(period, "status") != "closed" {
			t.Fatalf("GL period after reject = %v, want closed", period)
		}
		if got := stage4B2CQueryString(t, db, `
			SELECT COALESCE(reopened_by::text, '') FROM erp.gl_period_closes
			WHERE period_id = $1::uuid ORDER BY created_at DESC, id DESC LIMIT 1`, glPeriodID); got != "" {
			t.Fatalf("GL period close reopened_by after reject = %q, want empty", got)
		}
		if got := stage4B2CQueryString(t, db, `
			SELECT status FROM erp.gl_period_closes
			WHERE period_id = $1::uuid ORDER BY created_at DESC, id DESC LIMIT 1`, glPeriodID); got != "closed" {
			t.Fatalf("GL period close status after reject = %q, want closed", got)
		}
		if got := stage4B2CQueryString(t, db, `
			SELECT COALESCE(reversal_voucher_id::text, '') FROM erp.gl_period_closes
			WHERE period_id = $1::uuid ORDER BY created_at DESC, id DESC LIMIT 1`, glPeriodID); got != "" {
			t.Fatalf("GL period close reversal_voucher_id after reject = %q, want empty", got)
		}
		if got := stage4B2CQueryString(t, db, `
			SELECT status FROM erp.approval_operation_requests WHERE id = $1::uuid`, intent2); got != "rejected" {
			t.Fatalf("rejected GL reopen intent status = %q, want rejected", got)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeRejectVouchers {
			t.Fatalf("voucher total after GL reopen reject = %d, want %d", got, beforeRejectVouchers)
		}
		if got := stage4B2CVoucherCount(t, admin, "period_close_reversal"); got != beforeRejectReversals {
			t.Fatalf("period_close_reversal count after GL reopen reject = %d, want %d", got, beforeRejectReversals)
		}
		glReopenRejectedRequestID = request2ID

		pending3 := demoAdmin.mustPost("/finance/periods/"+glPeriodID+"/reopen", nil, http.StatusAccepted)
		intent3 := stage4B2CExpectPending(
			t, pending3, "gl_period_reopen", monthCode, glPeriodID, "0.0000", "0.0000", "CNY",
		)
		if intent3 == intent2 {
			t.Fatalf("re-request after GL reopen reject reused intent %s", intent3)
		}
		request3 := stage4B2CApprovalRequestForIntent(t, admin, "gl_period_reopen", intent3)
		rejected3 := stage4B2AReject(t, admin, text(request3, "id"), "cleanup GL reopen release")
		stage4B2CExpectExecutedRequest(t, rejected3, "rejected", adminID)

		deactivateFlow(t, flowID)
		admin.mustPost("/finance/periods/"+glPeriodID+"/reopen", nil, http.StatusOK)
		if period := stage4B2APeriod(t, admin, year, month); period == nil || text(period, "status") != "open" {
			t.Fatalf("GL period after cleanup reopen = %v, want open", period)
		}
		if got := stage4B2CVoucherCount(t, admin, "period_close_reversal"); got != beforeRejectReversals+1 {
			t.Fatalf("period_close_reversal count after cleanup reopen = %d, want %d", got, beforeRejectReversals+1)
		}
		// Reverse the P&L fixture so later periods/tests see net zero impact.
		manualReversal := admin.mustPost("/finance/vouchers/"+manualVoucherID+"/reverse", nil, http.StatusCreated)
		if text(manualReversal, "voucher_type") != "reversal" || text(manualReversal, "status") != "posted" {
			t.Fatalf("GL reopen fixture reversal = %v, want posted reversal voucher", manualReversal)
		}
	})

	// 7. cost_period_reopen: validation precedes the approval gate; pending
	// keeps the period closed and blocks inventory writes/duplicates; approval
	// reopens once as the requester; rejection and pending cancellation release
	// the block; an already open period keeps the 409 CONFLICT error.
	t.Run("cost period reopen approval lifecycle", func(t *testing.T) {
		ensureGLPeriodOpen(t)
		stage4C2EnsurePeriodOpen(t, admin, year, month)
		flowID := createFlow(t, "s4b2c-cost-reopen", "cost_period_reopen", 4600, adminStep("Stage 4B2C cost reopen approver"))

		closed := closeCostPeriod(t)
		costPeriodID := text(closed, "id")

		admin.expectError(
			http.MethodPost, "/inventory/cost-periods/"+costPeriodID+"/reopen",
			map[string]any{"reason": "   "}, http.StatusBadRequest, "REASON_REQUIRED",
		)
		admin.expectError(
			http.MethodPost, "/inventory/cost-periods/not-a-uuid/reopen",
			map[string]any{"reason": "invalid id"}, http.StatusBadRequest, "BAD_REQUEST",
		)
		admin.expectError(
			http.MethodPost, "/inventory/cost-periods/00000000-0000-0000-0000-000000000099/reopen",
			map[string]any{"reason": "missing id"}, http.StatusNotFound, "NOT_FOUND",
		)
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.approval_operation_requests
			WHERE document_type = 'cost_period_reopen' AND source_id = $1::uuid`, costPeriodID); got != 0 {
			t.Fatalf("invalid cost reopen requests created %d intents, want 0", got)
		}

		pending := demoAdmin.mustPost(
			"/inventory/cost-periods/"+costPeriodID+"/reopen",
			map[string]any{"reason": "stage4b2c cost reopen"},
			http.StatusAccepted,
		)
		intentID := stage4B2CExpectPending(
			t, pending, "cost_period_reopen", monthCode, costPeriodID, "0.0000", "0.0000", "CNY",
		)
		if detail := stage4C2Period(t, admin, costPeriodID); text(detail, "status") != "closed" {
			t.Fatalf("cost period while reopen pending = %q, want closed", text(detail, "status"))
		}
		demoAdmin.expectError(
			http.MethodPost, "/inventory/cost-periods/"+costPeriodID+"/reopen",
			map[string]any{"reason": "stage4b2c cost reopen duplicate"},
			http.StatusConflict, "COST_PERIOD_REOPEN_APPROVAL_PENDING",
		)

		// Inventory writes stay rejected while the period is closed.
		lockOrderID, _, lockLineID := createSalesOrder(t, "stage4b2c-cost-locked")
		lockBalance := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand")
		admin.expectError(
			http.MethodPost, "/sales/orders/"+lockOrderID+"/ship",
			shipPayload(lockLineID, "stage4b2c-cost-locked"),
			http.StatusConflict, "COST_PERIOD_CLOSED",
		)
		if got := len(listItems(admin, "/sales/shipments?order_id="+lockOrderID+"&page_size=200", http.StatusOK)); got != 0 {
			t.Fatalf("shipments while cost period closed = %d, want 0", got)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, lockBalance) {
			t.Fatalf("on_hand while cost period closed = %v, want %v", got, lockBalance)
		}

		request := stage4B2CApprovalRequestForIntent(t, admin, "cost_period_reopen", intentID)
		requestID := text(request, "id")
		stage4B2CExpectRequestShape(t, request, "cost_period_reopen", intentID, monthCode)
		if text(request, "status") != "pending" || text(request, "flow_id") != flowID ||
			text(request, "amount") != "0.0000" || text(request, "base_amount") != "0.0000" ||
			text(request, "currency") != "CNY" {
			t.Fatalf("pending cost reopen request = %v, want pending zero-amount CNY request in flow %s", request, flowID)
		}
		if findItem(stage4BPending(t, admin), "document_id", intentID) == nil {
			t.Fatalf("pending list missing cost reopen intent %s", intentID)
		}

		approved := stage4B2AApprove(t, admin, requestID, "approve cost reopen")
		executedAt := stage4B2CExpectExecutedRequest(t, approved, "approved", adminID)
		detail := stage4C2Period(t, admin, costPeriodID)
		if got := text(detail, "status"); got != "open" {
			t.Fatalf("cost period after reopen approval = %q, want open", got)
		}
		if got := text(detail, "reopen_reason"); got != "stage4b2c cost reopen" {
			t.Fatalf("cost period reopen_reason = %q, want stage4b2c cost reopen", got)
		}
		if got := text(detail, "reopened_by"); got != demoAdminID {
			t.Fatalf("cost period reopened_by = %q, want requester %q", got, demoAdminID)
		}
		if got := stage4B2CQueryString(t, db, `
			SELECT status FROM erp.approval_operation_requests WHERE id = $1::uuid`, intentID); got != "executed" {
			t.Fatalf("cost reopen intent status after approval = %q, want executed", got)
		}
		stage4B2CExpectExecutedBy(t, db, "cost_period_reopen", intentID, adminID, demoAdminID)

		replayed := stage4B2AExecute(t, admin, requestID)
		if text(replayed, "status") != "approved" || text(replayed, "execution_status") != "executed" ||
			text(replayed, "executed_at") != executedAt {
			t.Fatalf("idempotent cost reopen execute = %v, want unchanged approved/executed", replayed)
		}
		if detail := stage4C2Period(t, admin, costPeriodID); text(detail, "status") != "open" {
			t.Fatalf("cost period after idempotent execute = %q, want open", text(detail, "status"))
		}

		admin.expectError(
			http.MethodPost, "/inventory/cost-periods/"+costPeriodID+"/reopen",
			map[string]any{"reason": "open period reopen"}, http.StatusConflict, "CONFLICT",
		)
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.approval_operation_requests
			WHERE document_type = 'cost_period_reopen' AND source_id = $1::uuid AND status = 'pending_approval'`, costPeriodID); got != 0 {
			t.Fatalf("pending cost reopen intents after open-period call = %d, want 0", got)
		}

		costReopenRecord = stage4B2COperationRecord{
			DocumentType: "cost_period_reopen", IntentID: intentID, DocumentCode: monthCode,
			RequestID: requestID, ResourceType: "inventory_cost_period", ResourceID: costPeriodID,
		}

		// Reject variant: stays closed with no side effects.
		closeCostPeriod(t)
		beforeRejectVouchers := stage4B2BVoucherTotal(t, admin)
		pending2 := demoAdmin.mustPost(
			"/inventory/cost-periods/"+costPeriodID+"/reopen",
			map[string]any{"reason": "stage4b2c cost reopen reject"},
			http.StatusAccepted,
		)
		intent2 := stage4B2CExpectPending(
			t, pending2, "cost_period_reopen", monthCode, costPeriodID, "0.0000", "0.0000", "CNY",
		)
		request2 := stage4B2CApprovalRequestForIntent(t, admin, "cost_period_reopen", intent2)
		request2ID := text(request2, "id")
		rejected := stage4B2AReject(t, admin, request2ID, "reject cost reopen")
		stage4B2CExpectExecutedRequest(t, rejected, "rejected", adminID)
		if detail := stage4C2Period(t, admin, costPeriodID); text(detail, "status") != "closed" {
			t.Fatalf("cost period after reject = %q, want closed", text(detail, "status"))
		}
		if got := stage4B2CQueryString(t, db, `
			SELECT status FROM erp.approval_operation_requests WHERE id = $1::uuid`, intent2); got != "rejected" {
			t.Fatalf("rejected cost reopen intent status = %q, want rejected", got)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeRejectVouchers {
			t.Fatalf("voucher total after cost reopen reject = %d, want %d", got, beforeRejectVouchers)
		}
		costReopenRejectedRequestID = request2ID

		// Rejection released the block: a new pending request can be created and
		// then cancelled via the generic cancel action.
		pending3 := demoAdmin.mustPost(
			"/inventory/cost-periods/"+costPeriodID+"/reopen",
			map[string]any{"reason": "stage4b2c cost reopen cancel"},
			http.StatusAccepted,
		)
		intent3 := stage4B2CExpectPending(
			t, pending3, "cost_period_reopen", monthCode, costPeriodID, "0.0000", "0.0000", "CNY",
		)
		if intent3 == intent2 {
			t.Fatalf("re-request after cost reopen reject reused intent %s", intent3)
		}
		request3 := stage4B2CApprovalRequestForIntent(t, admin, "cost_period_reopen", intent3)
		request3ID := text(request3, "id")
		admin.expectError(
			http.MethodPost, "/approvals/requests/"+request3ID+"/cancel",
			map[string]any{"comment": "   "}, http.StatusBadRequest, "REASON_REQUIRED",
		)
		cancelled := admin.mustPost(
			"/approvals/requests/"+request3ID+"/cancel",
			map[string]any{"comment": "cancel cost reopen request"},
			http.StatusOK,
		)
		stage4B2CExpectExecutedRequest(t, cancelled, "cancelled", adminID)
		cancelAction, count := stage4B2CActionOfType(t, cancelled, "cancel")
		if count != 1 || text(cancelAction, "actor_id") != adminID || text(cancelAction, "comment") != "cancel cost reopen request" {
			t.Fatalf("cost reopen cancel action = %v (count=%d), want one cancel by %s", cancelAction, count, adminID)
		}
		if detail := stage4C2Period(t, admin, costPeriodID); text(detail, "status") != "closed" {
			t.Fatalf("cost period after cancel pending reopen = %q, want closed", text(detail, "status"))
		}
		if got := stage4B2CQueryString(t, db, `
			SELECT status FROM erp.approval_operation_requests WHERE id = $1::uuid`, intent3); got != "cancelled" {
			t.Fatalf("cancelled cost reopen intent status = %q, want cancelled", got)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeRejectVouchers {
			t.Fatalf("voucher total after cancel pending reopen = %d, want %d", got, beforeRejectVouchers)
		}
		if findItem(stage4BPending(t, admin), "document_id", intent3) != nil {
			t.Fatalf("cancelled cost reopen intent %s still pending", intent3)
		}
		admin.expectError(
			http.MethodPost, "/approvals/requests/"+request3ID+"/cancel",
			map[string]any{"comment": "again"}, http.StatusConflict, "INVALID_STATUS",
		)
		admin.expectError(
			http.MethodPost, "/approvals/requests/"+request3ID+"/execute", nil,
			http.StatusConflict, "INVALID_STATUS",
		)
		costReopenCancelledRequestID = request3ID

		// Cancellation released the block: another pending request is accepted.
		pending4 := demoAdmin.mustPost(
			"/inventory/cost-periods/"+costPeriodID+"/reopen",
			map[string]any{"reason": "stage4b2c cost reopen release"},
			http.StatusAccepted,
		)
		intent4 := stage4B2CExpectPending(
			t, pending4, "cost_period_reopen", monthCode, costPeriodID, "0.0000", "0.0000", "CNY",
		)
		if intent4 == intent3 {
			t.Fatalf("re-request after cost reopen cancel reused intent %s", intent4)
		}
		request4 := stage4B2CApprovalRequestForIntent(t, admin, "cost_period_reopen", intent4)
		rejected4 := stage4B2AReject(t, admin, text(request4, "id"), "cleanup cost reopen release")
		stage4B2CExpectExecutedRequest(t, rejected4, "rejected", adminID)

		deactivateFlow(t, flowID)
		reopened := stage4C2Reopen(t, admin, costPeriodID, "stage4b2c cost reopen cleanup")
		if got := text(reopened, "status"); got != "open" {
			t.Fatalf("cost period after cleanup reopen = %q, want open", got)
		}
	})

	// 8. Mixed two-step flow: the requester's own step is skipped and self
	// approval is forbidden; a sole requester step leaves no pending request;
	// demo_dept cannot call the six business endpoints or generic approvals.
	t.Run("self approval and permissions", func(t *testing.T) {
		ensureGLPeriodOpen(t)
		twoStepFlowID := createFlow(
			t, "s4b2c-gl-two-step", "gl_period_reopen", 4800,
			[]map[string]any{
				stage4BUserStep(1, "Stage 4B2C two-step admin", adminID),
				stage4BUserStep(2, "Stage 4B2C two-step requester", demoAdminID),
			},
		)
		admin.mustPost("/finance/periods/"+glPeriodID+"/close", nil, http.StatusOK)
		pending := demoAdmin.mustPost("/finance/periods/"+glPeriodID+"/reopen", nil, http.StatusAccepted)
		intentID := stage4B2CExpectPending(
			t, pending, "gl_period_reopen", monthCode, glPeriodID, "0.0000", "0.0000", "CNY",
		)
		request := stage4B2CApprovalRequestForIntent(t, admin, "gl_period_reopen", intentID)
		requestID := text(request, "id")
		if got := text(request, "flow_id"); got != twoStepFlowID {
			t.Fatalf("two-step GL request flow_id = %q, want %q", got, twoStepFlowID)
		}
		if got := stage4BInt(t, request, "current_step"); got != 1 {
			t.Fatalf("two-step GL request current_step = %d, want 1", got)
		}
		stage4BExpectActions(t, request, map[int]stage4BExpectedAction{
			2: {action: "skip", actor: demoAdminID},
		})
		demoAdmin.expectError(
			http.MethodPost, "/approvals/requests/"+requestID+"/approve",
			map[string]any{"comment": "self approve"}, http.StatusForbidden, "SELF_APPROVAL",
		)
		still := admin.mustGet("/approvals/requests/"+requestID, http.StatusOK)
		if got := text(still, "status"); got != "pending" {
			t.Fatalf("two-step GL request status after SELF_APPROVAL = %q, want pending", got)
		}
		if got := len(stage4BArray(t, still, "actions")); got != 1 {
			t.Fatalf("two-step GL request actions after SELF_APPROVAL = %d, want 1 skip only", got)
		}
		if period := stage4B2APeriod(t, admin, year, month); period == nil || text(period, "status") != "closed" {
			t.Fatalf("GL period after refused self approval = %v, want closed", period)
		}
		rejected := stage4B2AReject(t, admin, requestID, "cleanup two-step GL request")
		stage4B2CExpectExecutedRequest(t, rejected, "rejected", adminID)
		deactivateFlow(t, twoStepFlowID)
		admin.mustPost("/finance/periods/"+glPeriodID+"/reopen", nil, http.StatusOK)

		// Sole requester-user flow fails at request start and leaves no pending
		// intent/request behind.
		soleFlowID := createFlow(
			t, "s4b2c-sole-self", "sales_shipment", 4810,
			[]map[string]any{stage4BUserStep(1, "Stage 4B2C sole requester", demoAdminID)},
		)
		soleOrderID, _, soleLineID := createSalesOrder(t, "stage4b2c-sole-self")
		demoAdmin.expectError(
			http.MethodPost, "/sales/orders/"+soleOrderID+"/ship",
			shipPayload(soleLineID, "stage4b2c-sole-self"),
			http.StatusConflict, "APPROVAL_NO_APPROVER",
		)
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.approval_operation_requests
			WHERE document_type = 'sales_shipment' AND source_id = $1::uuid`, soleOrderID); got != 1 {
			t.Fatalf("sole self flow intents = %d, want 1 cancelled intent", got)
		}
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.approval_operation_requests
			WHERE document_type = 'sales_shipment' AND source_id = $1::uuid AND status = 'pending_approval'`, soleOrderID); got != 0 {
			t.Fatalf("sole self flow pending intents = %d, want 0", got)
		}
		if got := len(listItems(admin, "/sales/shipments?order_id="+soleOrderID+"&page_size=200", http.StatusOK)); got != 0 {
			t.Fatalf("sole self flow shipments = %d, want 0", got)
		}
		deactivateFlow(t, soleFlowID)

		// Permissions: demo_dept is forbidden on every new business endpoint
		// and on all approval views/actions; a pending request stays untouched.
		permFlowID := createFlow(t, "s4b2c-perm-ship", "sales_shipment", 4820, adminStep("Stage 4B2C permission approver"))
		permOrderID, permOrderCode, permLineID := createSalesOrder(t, "stage4b2c-perm")
		permPending := demoAdmin.mustPost(
			"/sales/orders/"+permOrderID+"/ship",
			shipPayload(permLineID, "stage4b2c-perm"), http.StatusAccepted,
		)
		permIntentID := stage4B2CExpectPending(
			t, permPending, "sales_shipment", permOrderCode, permOrderID, "100.0000", "100.0000", "CNY",
		)
		permRequest := stage4B2CApprovalRequestForIntent(t, admin, "sales_shipment", permIntentID)
		permRequestID := text(permRequest, "id")

		demoDept.expectError(
			http.MethodPost, "/sales/orders/"+salesShipmentRecord.ResourceID+"/ship",
			shipPayload("00000000-0000-0000-0000-000000000011", "denied"), http.StatusForbidden, "FORBIDDEN",
		)
		demoDept.expectError(
			http.MethodPost, "/purchase/orders/"+purchaseReceiptRecord.ResourceID+"/receive",
			receivePayload("00000000-0000-0000-0000-000000000012", "denied"), http.StatusForbidden, "FORBIDDEN",
		)
		demoDept.expectError(
			http.MethodPost, "/sales/shipments/"+salesReturnRecord.ResourceID+"/returns",
			salesReturnPayload("00000000-0000-0000-0000-000000000013", "denied"), http.StatusForbidden, "FORBIDDEN",
		)
		demoDept.expectError(
			http.MethodPost, "/purchase/receipts/"+purchaseReturnRecord.ResourceID+"/returns",
			purchaseReturnPayload("00000000-0000-0000-0000-000000000014", "denied"), http.StatusForbidden, "FORBIDDEN",
		)
		demoDept.expectError(
			http.MethodPost, "/finance/periods/"+glPeriodID+"/reopen", nil, http.StatusForbidden, "FORBIDDEN",
		)
		demoDept.expectError(
			http.MethodPost, "/inventory/cost-periods/"+costReopenRecord.ResourceID+"/reopen",
			map[string]any{"reason": "denied"}, http.StatusForbidden, "FORBIDDEN",
		)
		demoDept.expectError(http.MethodGet, "/system/approval-flows", nil, http.StatusForbidden, "FORBIDDEN")
		demoDept.expectError(
			http.MethodGet, "/system/approval-flows?document_type=sales_shipment", nil,
			http.StatusForbidden, "FORBIDDEN",
		)
		demoDept.expectError(http.MethodGet, "/approvals/pending", nil, http.StatusForbidden, "FORBIDDEN")
		demoDept.expectError(http.MethodGet, "/approvals/requests", nil, http.StatusForbidden, "FORBIDDEN")
		demoDept.expectError(
			http.MethodGet, "/approvals/requests/"+permRequestID, nil, http.StatusForbidden, "FORBIDDEN",
		)
		demoDept.expectError(
			http.MethodPost, "/approvals/requests/"+permRequestID+"/approve",
			map[string]any{"comment": "denied"}, http.StatusForbidden, "FORBIDDEN",
		)
		demoDept.expectError(
			http.MethodPost, "/approvals/requests/"+permRequestID+"/reject",
			map[string]any{"comment": "denied"}, http.StatusForbidden, "FORBIDDEN",
		)
		demoDept.expectError(
			http.MethodPost, "/approvals/requests/"+permRequestID+"/execute", nil,
			http.StatusForbidden, "FORBIDDEN",
		)
		demoDept.expectError(
			http.MethodPost, "/approvals/requests/"+permRequestID+"/cancel",
			map[string]any{"comment": "denied"}, http.StatusForbidden, "FORBIDDEN",
		)
		permDetail := admin.mustGet("/approvals/requests/"+permRequestID, http.StatusOK)
		if text(permDetail, "status") != "pending" || len(stage4BArray(t, permDetail, "actions")) != 0 {
			t.Fatalf("permission-denied request changed = %v, want pending with no actions", permDetail)
		}
		if got := len(listItems(admin, "/sales/shipments?order_id="+permOrderID+"&page_size=200", http.StatusOK)); got != 0 {
			t.Fatalf("permission-denied shipments = %d, want 0", got)
		}
		cleanupReject := stage4B2AReject(t, admin, permRequestID, "cleanup permission request")
		stage4B2CExpectExecutedRequest(t, cleanupReject, "rejected", adminID)
		deactivateFlow(t, permFlowID)
	})

	// 9. Execution failure can be retried: a pending shipment approved while
	// the cost period is closed fails without side effects; reopening and
	// calling /execute executes once and repeated /execute stays idempotent.
	t.Run("execution failure retries once", func(t *testing.T) {
		ensureGLPeriodOpen(t)
		stage4C2EnsurePeriodOpen(t, admin, year, month)
		flowID := createFlow(t, "s4b2c-retry-ship", "sales_shipment", 4900, adminStep("Stage 4B2C retry approver"))
		orderID, orderCode, orderLineID := createSalesOrder(t, "stage4b2c-retry-ship")

		closed := closeCostPeriod(t)
		costPeriodID := text(closed, "id")

		pending := demoAdmin.mustPost(
			"/sales/orders/"+orderID+"/ship",
			shipPayload(orderLineID, "stage4b2c-retry-ship"), http.StatusAccepted,
		)
		intentID := stage4B2CExpectPending(
			t, pending, "sales_shipment", orderCode, orderID, "100.0000", "100.0000", "CNY",
		)
		request := stage4B2CApprovalRequestForIntent(t, admin, "sales_shipment", intentID)
		requestID := text(request, "id")
		failureRetryRequestID = requestID

		beforeBalance := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand")
		beforeVouchers := stage4B2BVoucherTotal(t, admin)
		failed := stage4B2AApprove(t, admin, requestID, "approve while cost period closed")
		if got := text(failed, "status"); got != "approved" {
			t.Fatalf("failed shipment request status = %q, want approved", got)
		}
		if got := text(failed, "execution_status"); got != "failed" {
			t.Fatalf("failed shipment execution_status = %q, want failed", got)
		}
		execErr := text(failed, "execution_error")
		if execErr == "" || !strings.Contains(strings.ToLower(execErr), "closed") {
			t.Fatalf("failed shipment execution_error = %q, want closed-period detail", execErr)
		}
		if failed["executed_at"] != nil || text(failed, "executed_by") != "" {
			t.Fatalf("failed shipment executed_at/by = %v/%q, want empty", failed["executed_at"], text(failed, "executed_by"))
		}
		failedActions := stage4B2CActionsOfType(t, failed, "approve")
		if len(failedActions) != 1 {
			t.Fatalf("failed shipment approve actions = %d, want 1", len(failedActions))
		}
		if got := text(admin.mustGet("/sales/orders/"+orderID, http.StatusOK), "status"); got != "approved" {
			t.Fatalf("order status after failed shipment execution = %q, want approved", got)
		}
		if got := len(listItems(admin, "/sales/shipments?order_id="+orderID+"&page_size=200", http.StatusOK)); got != 0 {
			t.Fatalf("shipments after failed execution = %d, want 0", got)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeBalance) {
			t.Fatalf("on_hand after failed execution = %v, want %v", got, beforeBalance)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeVouchers {
			t.Fatalf("voucher total after failed execution = %d, want %d", got, beforeVouchers)
		}
		if got := stage4B2CQueryString(t, db, `
			SELECT status FROM erp.approval_operation_requests WHERE id = $1::uuid`, intentID); got != "pending_approval" {
			t.Fatalf("shipment intent status after failed execution = %q, want pending_approval", got)
		}
		demoAdmin.expectError(
			http.MethodPost, "/sales/orders/"+orderID+"/ship",
			shipPayload(orderLineID, "stage4b2c-retry-ship-blocked"),
			http.StatusConflict, "SALES_SHIPMENT_APPROVAL_PENDING",
		)

		reopened := stage4C2Reopen(t, admin, costPeriodID, "stage4b2c retry reopen")
		if got := text(reopened, "status"); got != "open" {
			t.Fatalf("cost period reopen before retry = %q, want open", got)
		}
		beforeRetryVouchers := stage4B2BVoucherTotal(t, admin)
		retried := stage4B2AExecute(t, admin, requestID)
		retriedAt := stage4B2CExpectExecutedRequest(t, retried, "approved", adminID)
		if got := text(retried, "execution_error"); got != "" {
			t.Fatalf("retried shipment execution_error = %q, want empty", got)
		}
		if got := text(admin.mustGet("/sales/orders/"+orderID, http.StatusOK), "status"); got != "shipped" {
			t.Fatalf("order status after shipment retry = %q, want shipped", got)
		}
		if got := len(listItems(admin, "/sales/shipments?order_id="+orderID+"&page_size=200", http.StatusOK)); got != 1 {
			t.Fatalf("shipments after retry = %d, want 1", got)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeBalance-1) {
			t.Fatalf("on_hand after retry = %v, want %v", got, beforeBalance-1)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeRetryVouchers+1 {
			t.Fatalf("voucher total after retry = %d, want %d", got, beforeRetryVouchers+1)
		}
		if got := stage4B2CQueryString(t, db, `
			SELECT status FROM erp.approval_operation_requests WHERE id = $1::uuid`, intentID); got != "executed" {
			t.Fatalf("shipment intent status after retry = %q, want executed", got)
		}
		again := stage4B2AExecute(t, admin, requestID)
		if text(again, "status") != "approved" || text(again, "execution_status") != "executed" ||
			text(again, "executed_at") != retriedAt {
			t.Fatalf("repeat shipment execute after retry = %v, want unchanged approved/executed", again)
		}
		if got := len(listItems(admin, "/sales/shipments?order_id="+orderID+"&page_size=200", http.StatusOK)); got != 1 {
			t.Fatalf("shipments after repeat execute = %d, want 1", got)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeRetryVouchers+1 {
			t.Fatalf("voucher total after repeat execute = %d, want %d", got, beforeRetryVouchers+1)
		}
		deactivateFlow(t, flowID)
	})

	// 10. An approved/failed request can be cancelled: the request becomes
	// cancelled/executed, the intent is cancelled with no side effects, and the
	// source order block is released for a new request.
	t.Run("failed execution can be cancelled", func(t *testing.T) {
		ensureGLPeriodOpen(t)
		stage4C2EnsurePeriodOpen(t, admin, year, month)
		flowID := createFlow(t, "s4b2c-cancel-receipt", "purchase_receipt", 5000, adminStep("Stage 4B2C cancel approver"))
		orderID, orderCode, orderLineID := createPurchaseOrder(t, "stage4b2c-cancel-receipt")

		closed := closeCostPeriod(t)
		costPeriodID := text(closed, "id")

		pending := demoAdmin.mustPost(
			"/purchase/orders/"+orderID+"/receive",
			receivePayload(orderLineID, "stage4b2c-cancel-receipt"), http.StatusAccepted,
		)
		intentID := stage4B2CExpectPending(
			t, pending, "purchase_receipt", orderCode, orderID, "100.0000", "100.0000", "CNY",
		)
		request := stage4B2CApprovalRequestForIntent(t, admin, "purchase_receipt", intentID)
		requestID := text(request, "id")
		failedCancelRequestID = requestID

		beforeBalance := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand")
		beforeVouchers := stage4B2BVoucherTotal(t, admin)
		failed := stage4B2AApprove(t, admin, requestID, "approve while cost period closed")
		if text(failed, "status") != "approved" || text(failed, "execution_status") != "failed" ||
			text(failed, "execution_error") == "" {
			t.Fatalf("failed receipt request = %v, want approved/failed with error", failed)
		}
		if got := len(listItems(admin, "/purchase/receipts?order_id="+orderID+"&page_size=200", http.StatusOK)); got != 0 {
			t.Fatalf("receipts after failed execution = %d, want 0", got)
		}

		admin.expectError(
			http.MethodPost, "/approvals/requests/"+requestID+"/cancel",
			map[string]any{"comment": "   "}, http.StatusBadRequest, "REASON_REQUIRED",
		)
		stillFailed := admin.mustGet("/approvals/requests/"+requestID, http.StatusOK)
		if text(stillFailed, "status") != "approved" || text(stillFailed, "execution_status") != "failed" {
			t.Fatalf("request after empty cancel = %v, want approved/failed", stillFailed)
		}
		cancelled := admin.mustPost(
			"/approvals/requests/"+requestID+"/cancel",
			map[string]any{"comment": "abandon failed receipt"},
			http.StatusOK,
		)
		stage4B2CExpectExecutedRequest(t, cancelled, "cancelled", adminID)
		cancelAction, cancelCount := stage4B2CActionOfType(t, cancelled, "cancel")
		if cancelCount != 1 || text(cancelAction, "actor_id") != adminID ||
			text(cancelAction, "comment") != "abandon failed receipt" {
			t.Fatalf("failed receipt cancel action = %v (count=%d), want one cancel by %s", cancelAction, cancelCount, adminID)
		}
		approveAction, approveCount := stage4B2CActionOfType(t, cancelled, "approve")
		if approveCount != 1 || text(approveAction, "actor_id") != adminID {
			t.Fatalf("failed receipt approve action = %v (count=%d), want one approve by %s", approveAction, approveCount, adminID)
		}
		if got := stage4B2CQueryString(t, db, `
			SELECT status FROM erp.approval_operation_requests WHERE id = $1::uuid`, intentID); got != "cancelled" {
			t.Fatalf("cancelled receipt intent status = %q, want cancelled", got)
		}
		if got := len(listItems(admin, "/purchase/receipts?order_id="+orderID+"&page_size=200", http.StatusOK)); got != 0 {
			t.Fatalf("receipts after failed cancel = %d, want 0", got)
		}
		if got := text(admin.mustGet("/purchase/orders/"+orderID, http.StatusOK), "status"); got != "approved" {
			t.Fatalf("order status after failed cancel = %q, want approved", got)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeBalance) {
			t.Fatalf("on_hand after failed cancel = %v, want %v", got, beforeBalance)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeVouchers {
			t.Fatalf("voucher total after failed cancel = %d, want %d", got, beforeVouchers)
		}
		if findItem(stage4BPending(t, admin), "document_id", intentID) != nil {
			t.Fatalf("cancelled receipt intent %s still pending", intentID)
		}
		admin.expectError(
			http.MethodPost, "/approvals/requests/"+requestID+"/cancel",
			map[string]any{"comment": "again"}, http.StatusConflict, "INVALID_STATUS",
		)
		admin.expectError(
			http.MethodPost, "/approvals/requests/"+requestID+"/approve",
			map[string]any{"comment": "late"}, http.StatusConflict, "INVALID_STATUS",
		)
		admin.expectError(
			http.MethodPost, "/approvals/requests/"+requestID+"/execute", nil,
			http.StatusConflict, "INVALID_STATUS",
		)

		// The cancelled intent released the order block: a new pending request
		// is accepted and can be rejected cleanly.
		second := demoAdmin.mustPost(
			"/purchase/orders/"+orderID+"/receive",
			receivePayload(orderLineID, "stage4b2c-cancel-receipt-release"), http.StatusAccepted,
		)
		secondIntentID := stage4B2CExpectPending(
			t, second, "purchase_receipt", orderCode, orderID, "100.0000", "100.0000", "CNY",
		)
		if secondIntentID == intentID {
			t.Fatalf("re-request after failed cancel reused intent %s", secondIntentID)
		}
		secondRequest := stage4B2CApprovalRequestForIntent(t, admin, "purchase_receipt", secondIntentID)
		secondRejected := stage4B2AReject(t, admin, text(secondRequest, "id"), "cleanup receipt cancel release")
		stage4B2CExpectExecutedRequest(t, secondRejected, "rejected", adminID)

		reopened := stage4C2Reopen(t, admin, costPeriodID, "stage4b2c cancel reopen")
		if got := text(reopened, "status"); got != "open" {
			t.Fatalf("cost period after cancel cleanup reopen = %q, want open", got)
		}
		deactivateFlow(t, flowID)
	})

	// 11. A cost period reopen with a variance reversal fails while the GL
	// period is closed; after reopening the GL period /execute retries once
	// and records the reversal voucher.
	t.Run("cost period reopen fails while GL closed and retries", func(t *testing.T) {
		ensureGLPeriodOpen(t)
		stage4C2EnsurePeriodOpen(t, admin, year, month)

		accounts := getArray(admin, "/finance/accounts?page_size=200", http.StatusOK)
		inventoryAccount := findItem(accounts, "code", "1405")
		costAccount := findItem(accounts, "code", "6402")
		if inventoryAccount == nil || costAccount == nil {
			t.Fatal("accounts 1405/6402 missing for variance fixture")
		}
		inventoryAccountID := text(inventoryAccount, "id")
		costAccountID := text(costAccount, "id")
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
		postManualVoucher(t, "stage4b2c variance fixture", inventoryAccountID, costAccountID, "50.00")

		closed := closeCostPeriod(t)
		costPeriodID := text(closed, "id")
		if got := text(closed, "variance_voucher_code"); got == "" {
			t.Fatalf("cost period close variance_voucher_code = %q, want variance voucher", got)
		}
		if got := text(closed, "variance_amount"); got == "0.0000" || got == "" {
			t.Fatalf("cost period close variance_amount = %q, want non-zero variance", got)
		}

		flowID := createFlow(t, "s4b2c-cost-gl-closed", "cost_period_reopen", 5100, adminStep("Stage 4B2C GL-closed approver"))
		admin.mustPost("/finance/periods/"+glPeriodID+"/close", nil, http.StatusOK)
		if period := stage4B2APeriod(t, admin, year, month); period == nil || text(period, "status") != "closed" {
			t.Fatalf("GL period for closed-GL retry = %v, want closed", period)
		}

		pending := demoAdmin.mustPost(
			"/inventory/cost-periods/"+costPeriodID+"/reopen",
			map[string]any{"reason": "stage4b2c gl closed retry"}, http.StatusAccepted,
		)
		intentID := stage4B2CExpectPending(
			t, pending, "cost_period_reopen", monthCode, costPeriodID, "0.0000", "0.0000", "CNY",
		)
		request := stage4B2CApprovalRequestForIntent(t, admin, "cost_period_reopen", intentID)
		requestID := text(request, "id")
		demoAdmin.expectError(
			http.MethodPost, "/inventory/cost-periods/"+costPeriodID+"/reopen",
			map[string]any{"reason": "stage4b2c gl closed retry duplicate"},
			http.StatusConflict, "COST_PERIOD_REOPEN_APPROVAL_PENDING",
		)

		beforeFailedVouchers := stage4B2BVoucherTotal(t, admin)
		failed := stage4B2AApprove(t, admin, requestID, "approve while GL period closed")
		if text(failed, "status") != "approved" || text(failed, "execution_status") != "failed" {
			t.Fatalf("cost reopen closed-GL request = %v, want approved/failed", failed)
		}
		execErr := text(failed, "execution_error")
		if execErr == "" || !strings.Contains(strings.ToLower(execErr), "closed") {
			t.Fatalf("cost reopen closed-GL execution_error = %q, want closed-period detail", execErr)
		}
		if failed["executed_at"] != nil || text(failed, "executed_by") != "" {
			t.Fatalf("cost reopen closed-GL executed_at/by = %v/%q, want empty", failed["executed_at"], text(failed, "executed_by"))
		}
		detailAfterFail := stage4C2Period(t, admin, costPeriodID)
		if text(detailAfterFail, "status") != "closed" || text(detailAfterFail, "reversal_voucher_code") != "" {
			t.Fatalf("cost period after closed-GL failure = %v, want closed without reversal voucher", detailAfterFail)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeFailedVouchers {
			t.Fatalf("voucher total after closed-GL failure = %d, want %d", got, beforeFailedVouchers)
		}
		if got := stage4B2CQueryString(t, db, `
			SELECT status FROM erp.approval_operation_requests WHERE id = $1::uuid`, intentID); got != "pending_approval" {
			t.Fatalf("cost reopen intent status after closed-GL failure = %q, want pending_approval", got)
		}

		// /execute while the GL period is still closed fails again without side
		// effects; the intent stays pending and blocking.
		failedAgain := stage4B2AExecute(t, admin, requestID)
		if text(failedAgain, "status") != "approved" || text(failedAgain, "execution_status") != "failed" ||
			text(failedAgain, "execution_error") == "" {
			t.Fatalf("repeat execute while GL closed = %v, want approved/failed with error", failedAgain)
		}
		if got := text(stage4C2Period(t, admin, costPeriodID), "reversal_voucher_code"); got != "" {
			t.Fatalf("cost period reversal_voucher_code while GL closed = %q, want empty", got)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeFailedVouchers {
			t.Fatalf("voucher total after repeat closed-GL failure = %d, want %d", got, beforeFailedVouchers)
		}

		reopenedGL := admin.mustPost("/finance/periods/"+glPeriodID+"/reopen", nil, http.StatusOK)
		if text(reopenedGL, "status") != "open" {
			t.Fatalf("GL period reopen before retry status = %q, want open", text(reopenedGL, "status"))
		}
		beforeRetryVouchers := stage4B2BVoucherTotal(t, admin)
		retried := stage4B2AExecute(t, admin, requestID)
		retriedAt := stage4B2CExpectExecutedRequest(t, retried, "approved", adminID)
		if got := text(retried, "execution_error"); got != "" {
			t.Fatalf("cost reopen retry execution_error = %q, want empty", got)
		}
		detailAfterRetry := stage4C2Period(t, admin, costPeriodID)
		if got := text(detailAfterRetry, "status"); got != "open" {
			t.Fatalf("cost period after GL reopen retry = %q, want open", got)
		}
		if got := text(detailAfterRetry, "reopened_by"); got != demoAdminID {
			t.Fatalf("cost period after GL reopen retry reopened_by = %q, want requester %q", got, demoAdminID)
		}
		if got := text(detailAfterRetry, "reopen_reason"); got != "stage4b2c gl closed retry" {
			t.Fatalf("cost period after GL reopen retry reopen_reason = %q, want stage4b2c gl closed retry", got)
		}
		if got := text(detailAfterRetry, "reversal_voucher_code"); got == "" {
			t.Fatal("cost period reversal_voucher_code after retry is empty")
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeRetryVouchers+1 {
			t.Fatalf("voucher total after cost reopen retry = %d, want %d", got, beforeRetryVouchers+1)
		}
		if got := stage4B2CQueryString(t, db, `
			SELECT status FROM erp.approval_operation_requests WHERE id = $1::uuid`, intentID); got != "executed" {
			t.Fatalf("cost reopen intent status after retry = %q, want executed", got)
		}
		again := stage4B2AExecute(t, admin, requestID)
		if text(again, "status") != "approved" || text(again, "execution_status") != "executed" ||
			text(again, "executed_at") != retriedAt {
			t.Fatalf("repeat cost reopen execute = %v, want unchanged approved/executed", again)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeRetryVouchers+1 {
			t.Fatalf("voucher total after repeat cost reopen execute = %d, want %d", got, beforeRetryVouchers+1)
		}

		// Restore the inventory/GL fixture and leave both periods open.
		postManualVoucher(t, "stage4b2c variance fixture restore", costAccountID, inventoryAccountID, "50.00")
		reconciliation := stage4CReconciliation(t, admin)
		if diff := number(t, reconciliation, "difference"); diff > 0.0101 || diff < -0.0101 {
			t.Fatalf("inventory vs GL difference after variance fixture restore = %v, want within 0.01", diff)
		}
		deactivateFlow(t, flowID)
	})

	// 12. Concurrent duplicate requests and approvals settle to one pending
	// intent and one execution with a single business side effect.
	t.Run("concurrent duplicate requests and approvals", func(t *testing.T) {
		ensureGLPeriodOpen(t)
		stage4C2EnsurePeriodOpen(t, admin, year, month)
		flowID := createFlow(t, "s4b2c-concurrent-ship", "sales_shipment", 5200, adminStep("Stage 4B2C concurrent approver"))
		orderID, _, orderLineID := createSalesOrder(t, "stage4b2c-concurrent-ship")

		type rawResult struct {
			status int
			code   string
			data   map[string]any
			err    error
		}
		body := shipPayload(orderLineID, "stage4b2c-concurrent-ship")
		requestResults := make([]rawResult, 2)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range requestResults {
			wg.Add(1)
			go func(index int) {
				defer wg.Done()
				<-start
				status, code, data, err := stage4BRawPost(demoAdmin, "/sales/orders/"+orderID+"/ship", body)
				requestResults[index] = rawResult{status: status, code: code, data: data, err: err}
			}(i)
		}
		close(start)
		wg.Wait()

		created, conflicted := 0, 0
		var pendingData map[string]any
		for index, result := range requestResults {
			if result.err != nil {
				t.Fatalf("concurrent shipment %d error: %v", index, result.err)
			}
			switch result.status {
			case http.StatusAccepted:
				created++
				if result.code != "OK" {
					t.Fatalf("concurrent shipment %d code = %q, want OK", index, result.code)
				}
				if got := text(result.data, "status"); got != "pending_approval" {
					t.Fatalf("concurrent shipment %d status = %q, want pending_approval", index, got)
				}
				if got := text(result.data, "document_type"); got != "sales_shipment" {
					t.Fatalf("concurrent shipment %d document_type = %q, want sales_shipment", index, got)
				}
				if !stage4BBool(t, result.data, "approval_pending") {
					t.Fatalf("concurrent shipment %d approval_pending = false, want true", index)
				}
				pendingData = result.data
			case http.StatusConflict:
				conflicted++
				if result.code != "SALES_SHIPMENT_APPROVAL_PENDING" {
					t.Fatalf("concurrent shipment %d conflict code = %q, want SALES_SHIPMENT_APPROVAL_PENDING", index, result.code)
				}
			default:
				t.Fatalf("concurrent shipment %d status = %d, code = %q, want 202 or 409", index, result.status, result.code)
			}
		}
		if created != 1 || conflicted != 1 {
			t.Fatalf("concurrent shipment created/conflicted = %d/%d, want 1/1", created, conflicted)
		}
		intentID := text(pendingData, "request_id")
		if intentID == "" {
			t.Fatalf("concurrent pending shipment intent id missing: %v", pendingData)
		}
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.approval_operation_requests
			WHERE document_type = 'sales_shipment' AND source_id = $1::uuid AND status = 'pending_approval'`, orderID); got != 1 {
			t.Fatalf("concurrent shipment pending intents = %d, want 1", got)
		}
		requests := stage4BRequests(t, admin, "sales_shipment", intentID)
		if len(requests) != 1 || text(requests[0], "status") != "pending" {
			t.Fatalf("concurrent shipment approval requests = %v, want one pending", requests)
		}
		requestID := text(requests[0], "id")
		concurrentRequestID = requestID
		if got := len(listItems(admin, "/sales/shipments?order_id="+orderID+"&page_size=200", http.StatusOK)); got != 0 {
			t.Fatalf("shipments while concurrent approval pending = %d, want 0", got)
		}

		beforeBalance := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand")
		beforeVouchers := stage4B2BVoucherTotal(t, admin)
		approveResults := make([]rawResult, 2)
		start = make(chan struct{})
		for i := range approveResults {
			wg.Add(1)
			go func(index int) {
				defer wg.Done()
				<-start
				status, code, data, err := stage4BRawPost(
					admin, "/approvals/requests/"+requestID+"/approve",
					map[string]any{"comment": "concurrent approve"},
				)
				approveResults[index] = rawResult{status: status, code: code, data: data, err: err}
			}(i)
		}
		close(start)
		wg.Wait()

		approved, approveConflicted := 0, 0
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
		if got := text(admin.mustGet("/sales/orders/"+orderID, http.StatusOK), "status"); got != "shipped" {
			t.Fatalf("order status after concurrent approval = %q, want shipped", got)
		}
		shipments := listItems(admin, "/sales/shipments?order_id="+orderID+"&page_size=200", http.StatusOK)
		if len(shipments) != 1 {
			t.Fatalf("shipments after concurrent approval = %d, want 1", len(shipments))
		}
		if got := text(shipments[0], "status"); got != "posted" {
			t.Fatalf("shipment status after concurrent approval = %q, want posted", got)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeBalance-1) {
			t.Fatalf("on_hand after concurrent approval = %v, want %v", got, beforeBalance-1)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeVouchers+1 {
			t.Fatalf("voucher total after concurrent approval = %d, want %d", got, beforeVouchers+1)
		}
		replayed := stage4B2AExecute(t, admin, requestID)
		if text(replayed, "status") != "approved" || text(replayed, "execution_status") != "executed" {
			t.Fatalf("idempotent execute after concurrent approval = %v, want approved/executed", replayed)
		}
		if got := len(listItems(admin, "/sales/shipments?order_id="+orderID+"&page_size=200", http.StatusOK)); got != 1 {
			t.Fatalf("shipments after idempotent concurrent execute = %d, want 1", got)
		}
		deactivateFlow(t, flowID)
	})

	// 13. Executing and cancelling the same approved/failed operation request
	// concurrently is serialized by the approval request action lock: exactly
	// one action wins and a cancelled request leaves no shipment/invoice/
	// inventory/GL side effects.
	t.Run("concurrent execute and cancel settle one outcome", func(t *testing.T) {
		ensureGLPeriodOpen(t)
		stage4C2EnsurePeriodOpen(t, admin, year, month)
		flowID := createFlow(t, "s4b2c-race-ship", "sales_shipment", 5250, adminStep("Stage 4B2C race approver"))
		orderID, orderCode, orderLineID := createSalesOrder(t, "stage4b2c-race-ship")

		closed := closeCostPeriod(t)
		costPeriodID := text(closed, "id")

		pending := demoAdmin.mustPost(
			"/sales/orders/"+orderID+"/ship",
			shipPayload(orderLineID, "stage4b2c-race-ship"), http.StatusAccepted,
		)
		intentID := stage4B2CExpectPending(
			t, pending, "sales_shipment", orderCode, orderID, "100.0000", "100.0000", "CNY",
		)
		request := stage4B2CApprovalRequestForIntent(t, admin, "sales_shipment", intentID)
		requestID := text(request, "id")

		failed := stage4B2AApprove(t, admin, requestID, "approve while cost period closed for race")
		if text(failed, "status") != "approved" || text(failed, "execution_status") != "failed" {
			t.Fatalf("race setup request = %v, want approved/failed", failed)
		}
		stage4B2CExpectIntentStatus(t, db, intentID, "pending_approval")
		if got := len(listItems(admin, "/sales/shipments?order_id="+orderID+"&page_size=200", http.StatusOK)); got != 0 {
			t.Fatalf("race setup shipments after failed execution = %d, want 0", got)
		}
		reopened := stage4C2Reopen(t, admin, costPeriodID, "stage4b2c race reopen")
		if text(reopened, "status") != "open" {
			t.Fatalf("race cost period reopen status = %q, want open", text(reopened, "status"))
		}

		beforeBalance := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand")
		beforeVouchers := stage4B2BVoucherTotal(t, admin)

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
		intentStatus := stage4B2CQueryString(t, db, `
			SELECT status FROM erp.approval_operation_requests WHERE id = $1::uuid`, intentID)
		shipments := listItems(admin, "/sales/shipments?order_id="+orderID+"&page_size=200", http.StatusOK)
		orderStatus := text(admin.mustGet("/sales/orders/"+orderID, http.StatusOK), "status")
		balanceAfter := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand")
		vouchersAfter := stage4B2BVoucherTotal(t, admin)
		switch winner {
		case "execute":
			if text(detail, "status") != "approved" || text(detail, "execution_status") != "executed" ||
				text(detail, "execution_error") != "" || text(detail, "executed_by") != adminID {
				t.Fatalf("execute race winner detail = %v, want approved/executed by %s", detail, adminID)
			}
			if text(detail, "executed_at") == "" {
				t.Fatal("execute race winner executed_at is empty")
			}
			if intentStatus != "executed" {
				t.Fatalf("execute race winner intent status = %q, want executed", intentStatus)
			}
			if got := stage4B2CIntentExecutedBy(t, db, intentID, "sales_shipment"); got != adminID {
				t.Fatalf("execute race winner intent executed_by = %q, want %q", got, adminID)
			}
			if len(shipments) != 1 || text(shipments[0], "status") != "posted" {
				t.Fatalf("execute race winner shipments = %v, want one posted shipment", shipments)
			}
			if orderStatus != "shipped" {
				t.Fatalf("execute race winner order status = %q, want shipped", orderStatus)
			}
			if !nearlyEqual(balanceAfter, beforeBalance-1) {
				t.Fatalf("execute race winner on_hand = %v, want %v", balanceAfter, beforeBalance-1)
			}
			if vouchersAfter != beforeVouchers+1 {
				t.Fatalf("execute race winner voucher total = %d, want %d", vouchersAfter, beforeVouchers+1)
			}
			if got := stage4B2CDBInt(t, db, `
				SELECT count(*)::int FROM erp.sales_shipments WHERE order_id = $1::uuid`, orderID); got != 1 {
				t.Fatalf("execute race winner shipment rows = %d, want 1", got)
			}
			if got := stage4B2CDBInt(t, db, `
				SELECT count(*)::int FROM erp.finance_invoices
				WHERE source_type = 'sales_shipment'
				  AND source_id IN (SELECT id FROM erp.sales_shipments WHERE order_id = $1::uuid)`, orderID); got != 1 {
				t.Fatalf("execute race winner shipment invoices = %d, want 1", got)
			}
			if got := len(stage4B2CActionsOfType(t, detail, "cancel")); got != 0 {
				t.Fatalf("execute race winner recorded %d cancel actions, want 0", got)
			}
		case "cancel":
			if text(detail, "status") != "cancelled" || text(detail, "execution_status") != "executed" ||
				text(detail, "execution_error") != "" || text(detail, "executed_by") != adminID {
				t.Fatalf("cancel race winner detail = %v, want cancelled/executed by %s", detail, adminID)
			}
			if text(detail, "executed_at") == "" {
				t.Fatal("cancel race winner executed_at is empty")
			}
			if intentStatus != "cancelled" {
				t.Fatalf("cancel race winner intent status = %q, want cancelled", intentStatus)
			}
			if len(shipments) != 0 {
				t.Fatalf("cancel race winner shipments = %d, want 0", len(shipments))
			}
			if orderStatus != "approved" {
				t.Fatalf("cancel race winner order status = %q, want approved", orderStatus)
			}
			if !nearlyEqual(balanceAfter, beforeBalance) {
				t.Fatalf("cancel race winner on_hand = %v, want %v", balanceAfter, beforeBalance)
			}
			if vouchersAfter != beforeVouchers {
				t.Fatalf("cancel race winner voucher total = %d, want %d", vouchersAfter, beforeVouchers)
			}
			if got := stage4B2CDBInt(t, db, `
				SELECT count(*)::int FROM erp.sales_shipments WHERE order_id = $1::uuid`, orderID); got != 0 {
				t.Fatalf("cancel race winner shipment rows = %d, want 0", got)
			}
			if got := stage4B2CDBInt(t, db, `
				SELECT count(*)::int FROM erp.finance_invoices
				WHERE source_type = 'sales_shipment'
				  AND source_id IN (SELECT id FROM erp.sales_shipments WHERE order_id = $1::uuid)`, orderID); got != 0 {
				t.Fatalf("cancel race winner shipment invoices = %d, want 0", got)
			}
			cancelActions := stage4B2CActionsOfType(t, detail, "cancel")
			if len(cancelActions) != 1 || text(cancelActions[0], "actor_id") != adminID ||
				text(cancelActions[0], "comment") != "race cancel" {
				t.Fatalf("cancel race winner actions = %v, want one cancel by %s", cancelActions, adminID)
			}
		default:
			t.Fatalf("race winner = %q, want execute or cancel", winner)
		}
		if findItem(stage4BPending(t, admin), "document_id", intentID) != nil {
			t.Fatalf("race intent %s still appears in pending list", intentID)
		}
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.approval_operation_requests
			WHERE id = $1::uuid AND status = 'pending_approval'`, intentID); got != 0 {
			t.Fatalf("race intent still pending after winner %q", winner)
		}
		stage4C2EnsurePeriodOpen(t, admin, year, month)
		deactivateFlow(t, flowID)
	})

	// 14. Idempotency-Key on pending 202 paths for a protected business endpoint
	// (sales shipment) and a protected reopen endpoint (GL period reopen):
	// same key+body replays the same 202 without new intents; same key with a
	// different body conflicts.
	t.Run("idempotency on pending operation requests", func(t *testing.T) {
		ensureGLPeriodOpen(t)
		stage4C2EnsurePeriodOpen(t, admin, year, month)
		shipFlowID := createFlow(t, "s4b2c-idem-ship", "sales_shipment", 5300, adminStep("Stage 4B2C idempotency ship approver"))
		orderID, orderCode, orderLineID := createSalesOrder(t, "stage4b2c-idem-ship")
		beforeBalance := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand")
		beforeVouchers := stage4B2BVoucherTotal(t, admin)

		path := "/sales/orders/" + orderID + "/ship"
		headers := stage4AHeaders(stage4AUnique("stage4b2c-ship-idem"))
		body := shipPayload(orderLineID, "stage4b2c-idem-first")
		status, first := demoAdmin.postWithHeaders(path, body, headers)
		if status != http.StatusAccepted || first.Code != "OK" {
			t.Fatalf("first idempotent shipment status/code = %d/%q, want 202/OK, payload = %v", status, first.Code, first)
		}
		intentID := stage4B2CExpectPending(
			t, first.Data, "sales_shipment", orderCode, orderID, "100.0000", "100.0000", "CNY",
		)
		status, replay := demoAdmin.postWithHeaders(path, body, headers)
		if status != http.StatusAccepted || replay.Code != "OK" {
			t.Fatalf("replayed shipment status/code = %d/%q, want 202/OK, payload = %v", status, replay.Code, replay)
		}
		stage4AExpectReplay(t, first.Data, replay.Data)
		if got := text(replay.Data, "request_id"); got != intentID {
			t.Fatalf("replayed shipment request_id = %q, want %q", got, intentID)
		}
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.approval_operation_requests
			WHERE document_type = 'sales_shipment' AND source_id = $1::uuid`, orderID); got != 1 {
			t.Fatalf("shipment intents after idempotent replay = %d, want 1", got)
		}
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.approval_requests
			WHERE document_type = 'sales_shipment' AND document_id = $1::uuid`, intentID); got != 1 {
			t.Fatalf("shipment approval requests after idempotent replay = %d, want 1", got)
		}

		conflictBody := shipPayload(orderLineID, "stage4b2c-idem-different")
		status, conflict := demoAdmin.postWithHeaders(path, conflictBody, headers)
		if status != http.StatusConflict || conflict.Code != "IDEMPOTENCY_CONFLICT" {
			t.Fatalf("same-key different shipment status/code = %d/%q, want 409/IDEMPOTENCY_CONFLICT, payload = %v", status, conflict.Code, conflict)
		}
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.approval_operation_requests
			WHERE document_type = 'sales_shipment' AND source_id = $1::uuid`, orderID); got != 1 {
			t.Fatalf("shipment intents after idempotency conflict = %d, want 1", got)
		}
		if got := len(listItems(admin, "/sales/shipments?order_id="+orderID+"&page_size=200", http.StatusOK)); got != 0 {
			t.Fatalf("shipments while idempotent request pending = %d, want 0", got)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeBalance) {
			t.Fatalf("on_hand while idempotent request pending = %v, want %v", got, beforeBalance)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeVouchers {
			t.Fatalf("voucher total while idempotent request pending = %d, want %d", got, beforeVouchers)
		}

		idemRequest := stage4B2CApprovalRequestForIntent(t, admin, "sales_shipment", intentID)
		idemRejected := stage4B2AReject(t, admin, text(idemRequest, "id"), "cleanup idempotent shipment")
		stage4B2CExpectExecutedRequest(t, idemRejected, "rejected", adminID)
		second := demoAdmin.mustPost(
			"/sales/orders/"+orderID+"/ship",
			shipPayload(orderLineID, "stage4b2c-idem-after-reject"), http.StatusAccepted,
		)
		secondIntentID := stage4B2CExpectPending(
			t, second, "sales_shipment", orderCode, orderID, "100.0000", "100.0000", "CNY",
		)
		if secondIntentID == intentID {
			t.Fatalf("re-request after idempotent shipment cleanup reused intent %s", secondIntentID)
		}
		secondRequest := stage4B2CApprovalRequestForIntent(t, admin, "sales_shipment", secondIntentID)
		secondRejected := stage4B2AReject(t, admin, text(secondRequest, "id"), "cleanup shipment after reject release")
		stage4B2CExpectExecutedRequest(t, secondRejected, "rejected", adminID)
		deactivateFlow(t, shipFlowID)

		// GL period reopen uses the same idempotency contract on its newly
		// protected path.
		ensureGLPeriodOpen(t)
		glFlowID := createFlow(t, "s4b2c-idem-gl", "gl_period_reopen", 5400, adminStep("Stage 4B2C idempotency GL approver"))
		admin.mustPost("/finance/periods/"+glPeriodID+"/close", nil, http.StatusOK)
		glPath := "/finance/periods/" + glPeriodID + "/reopen"
		glHeaders := stage4AHeaders(stage4AUnique("stage4b2c-gl-idem"))
		glBody := map[string]any{"note": "one"}
		status, glFirst := demoAdmin.postWithHeaders(glPath, glBody, glHeaders)
		if status != http.StatusAccepted || glFirst.Code != "OK" {
			t.Fatalf("first idempotent GL reopen status/code = %d/%q, want 202/OK, payload = %v", status, glFirst.Code, glFirst)
		}
		glIntentID := stage4B2CExpectPending(
			t, glFirst.Data, "gl_period_reopen", monthCode, glPeriodID, "0.0000", "0.0000", "CNY",
		)
		status, glReplay := demoAdmin.postWithHeaders(glPath, glBody, glHeaders)
		if status != http.StatusAccepted || glReplay.Code != "OK" {
			t.Fatalf("replayed GL reopen status/code = %d/%q, want 202/OK, payload = %v", status, glReplay.Code, glReplay)
		}
		stage4AExpectReplay(t, glFirst.Data, glReplay.Data)
		if got := text(glReplay.Data, "request_id"); got != glIntentID {
			t.Fatalf("replayed GL reopen request_id = %q, want %q", got, glIntentID)
		}
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.approval_operation_requests
			WHERE document_type = 'gl_period_reopen' AND source_id = $1::uuid AND status = 'pending_approval'`, glPeriodID); got != 1 {
			t.Fatalf("pending GL reopen intents after idempotent replay = %d, want 1", got)
		}
		status, glConflict := demoAdmin.postWithHeaders(glPath, map[string]any{"note": "two"}, glHeaders)
		if status != http.StatusConflict || glConflict.Code != "IDEMPOTENCY_CONFLICT" {
			t.Fatalf("same-key different GL reopen status/code = %d/%q, want 409/IDEMPOTENCY_CONFLICT, payload = %v", status, glConflict.Code, glConflict)
		}
		if period := stage4B2APeriod(t, admin, year, month); period == nil || text(period, "status") != "closed" {
			t.Fatalf("GL period while idempotent reopen pending = %v, want closed", period)
		}
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.approval_requests
			WHERE document_type = 'gl_period_reopen' AND document_id = $1::uuid`, glIntentID); got != 1 {
			t.Fatalf("GL reopen approval requests after idempotency conflict = %d, want 1", got)
		}
		glRequest := stage4B2CApprovalRequestForIntent(t, admin, "gl_period_reopen", glIntentID)
		glRejected := stage4B2AReject(t, admin, text(glRequest, "id"), "cleanup idempotent GL reopen")
		stage4B2CExpectExecutedRequest(t, glRejected, "rejected", adminID)
		deactivateFlow(t, glFlowID)
		admin.mustPost("/finance/periods/"+glPeriodID+"/reopen", nil, http.StatusOK)
		if period := stage4B2APeriod(t, admin, year, month); period == nil || text(period, "status") != "open" {
			t.Fatalf("GL period after idempotency cleanup = %v, want open", period)
		}
	})

	// 15. Legacy direct-path pending guards: after the matching flow is
	// deactivated, a still-pending operation intent blocks the original
	// endpoint with the corresponding *_APPROVAL_PENDING error and no new
	// side effects for all six operation types.
	t.Run("legacy direct paths honor pending guards for all six operations", func(t *testing.T) {
		ensureGLPeriodOpen(t)
		stage4C2EnsurePeriodOpen(t, admin, year, month)

		// sales_shipment
		shipFlowID := createFlow(t, "s4b2c-legacy-ship", "sales_shipment", 5500, adminStep("Stage 4B2C legacy ship approver"))
		shipOrderID, shipOrderCode, shipLineID := createSalesOrder(t, "stage4b2c-legacy-ship")
		beforeShipBalance := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand")
		beforeShipVouchers := stage4B2BVoucherTotal(t, admin)
		beforeShipInvoices := stage4B2CListTotal(t, admin, "/finance/invoices?page_size=1")
		shipPending := demoAdmin.mustPost(
			"/sales/orders/"+shipOrderID+"/ship",
			shipPayload(shipLineID, "stage4b2c-legacy-ship"), http.StatusAccepted,
		)
		shipIntent := stage4B2CExpectPending(
			t, shipPending, "sales_shipment", shipOrderCode, shipOrderID, "100.0000", "100.0000", "CNY",
		)
		shipRequest := stage4B2CApprovalRequestForIntent(t, admin, "sales_shipment", shipIntent)
		shipRequestID := text(shipRequest, "id")
		deactivateFlow(t, shipFlowID)
		demoAdmin.expectError(
			http.MethodPost, "/sales/orders/"+shipOrderID+"/ship",
			shipPayload(shipLineID, "stage4b2c-legacy-ship-direct"),
			http.StatusConflict, "SALES_SHIPMENT_APPROVAL_PENDING",
		)
		if got := text(admin.mustGet("/sales/orders/"+shipOrderID, http.StatusOK), "status"); got != "approved" {
			t.Fatalf("legacy shipment guard order status = %q, want approved", got)
		}
		if got := len(listItems(admin, "/sales/shipments?order_id="+shipOrderID+"&page_size=200", http.StatusOK)); got != 0 {
			t.Fatalf("legacy shipment guard shipments = %d, want 0", got)
		}
		if got := stage4B2CListTotal(t, admin, "/finance/invoices?page_size=1"); got != beforeShipInvoices {
			t.Fatalf("legacy shipment guard invoice total = %d, want %d", got, beforeShipInvoices)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeShipBalance) {
			t.Fatalf("legacy shipment guard on_hand = %v, want %v", got, beforeShipBalance)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeShipVouchers {
			t.Fatalf("legacy shipment guard voucher total = %d, want %d", got, beforeShipVouchers)
		}
		stage4B2CExpectIntentStatus(t, db, shipIntent, "pending_approval")
		shipRejected := stage4B2AReject(t, admin, shipRequestID, "cleanup legacy shipment guard")
		stage4B2CExpectExecutedRequest(t, shipRejected, "rejected", adminID)
		stage4B2CExpectIntentStatus(t, db, shipIntent, "rejected")

		// purchase_receipt
		receiptFlowID := createFlow(t, "s4b2c-legacy-receipt", "purchase_receipt", 5510, adminStep("Stage 4B2C legacy receipt approver"))
		receiptOrderID, receiptOrderCode, receiptLineID := createPurchaseOrder(t, "stage4b2c-legacy-receipt")
		beforeReceiptBalance := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand")
		beforeReceiptVouchers := stage4B2BVoucherTotal(t, admin)
		beforeReceiptInvoices := stage4B2CListTotal(t, admin, "/finance/invoices?page_size=1")
		receiptPending := demoAdmin.mustPost(
			"/purchase/orders/"+receiptOrderID+"/receive",
			receivePayload(receiptLineID, "stage4b2c-legacy-receipt"), http.StatusAccepted,
		)
		receiptIntent := stage4B2CExpectPending(
			t, receiptPending, "purchase_receipt", receiptOrderCode, receiptOrderID, "100.0000", "100.0000", "CNY",
		)
		receiptRequest := stage4B2CApprovalRequestForIntent(t, admin, "purchase_receipt", receiptIntent)
		receiptRequestID := text(receiptRequest, "id")
		deactivateFlow(t, receiptFlowID)
		demoAdmin.expectError(
			http.MethodPost, "/purchase/orders/"+receiptOrderID+"/receive",
			receivePayload(receiptLineID, "stage4b2c-legacy-receipt-direct"),
			http.StatusConflict, "PURCHASE_RECEIPT_APPROVAL_PENDING",
		)
		if got := text(admin.mustGet("/purchase/orders/"+receiptOrderID, http.StatusOK), "status"); got != "approved" {
			t.Fatalf("legacy receipt guard order status = %q, want approved", got)
		}
		if got := len(listItems(admin, "/purchase/receipts?order_id="+receiptOrderID+"&page_size=200", http.StatusOK)); got != 0 {
			t.Fatalf("legacy receipt guard receipts = %d, want 0", got)
		}
		if got := stage4B2CListTotal(t, admin, "/finance/invoices?page_size=1"); got != beforeReceiptInvoices {
			t.Fatalf("legacy receipt guard invoice total = %d, want %d", got, beforeReceiptInvoices)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeReceiptBalance) {
			t.Fatalf("legacy receipt guard on_hand = %v, want %v", got, beforeReceiptBalance)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeReceiptVouchers {
			t.Fatalf("legacy receipt guard voucher total = %d, want %d", got, beforeReceiptVouchers)
		}
		stage4B2CExpectIntentStatus(t, db, receiptIntent, "pending_approval")
		receiptRejected := stage4B2AReject(t, admin, receiptRequestID, "cleanup legacy receipt guard")
		stage4B2CExpectExecutedRequest(t, receiptRejected, "rejected", adminID)
		stage4B2CExpectIntentStatus(t, db, receiptIntent, "rejected")

		// sales_return
		salesReturnFlowID := createFlow(t, "s4b2c-legacy-sales-return", "sales_return", 5520, adminStep("Stage 4B2C legacy sales return approver"))
		returnOrderID, returnShipmentID, returnShipmentLineID, returnInvoiceID, _ := createShippedOrder(
			t, admin, customerID, warehouseID, materialID, vat0ID,
			"1", "100.00", true, "stage4b2c-legacy-sales-return",
		)
		returnShipmentCode := text(stage4B2CFindShipment(t, admin, returnOrderID, returnShipmentID), "code")
		beforeSalesReturnBalance := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand")
		beforeSalesReturnVouchers := stage4B2BVoucherTotal(t, admin)
		beforeSalesReturnInvoices := stage4B2CListTotal(t, admin, "/finance/invoices?page_size=1")
		salesReturnPending := demoAdmin.mustPost(
			"/sales/shipments/"+returnShipmentID+"/returns",
			salesReturnPayload(returnShipmentLineID, "stage4b2c-legacy-sales-return"), http.StatusAccepted,
		)
		salesReturnIntent := stage4B2CExpectPending(
			t, salesReturnPending, "sales_return", returnShipmentCode, returnShipmentID,
			"100.0000", "100.0000", "CNY",
		)
		salesReturnRequest := stage4B2CApprovalRequestForIntent(t, admin, "sales_return", salesReturnIntent)
		salesReturnRequestID := text(salesReturnRequest, "id")
		deactivateFlow(t, salesReturnFlowID)
		demoAdmin.expectError(
			http.MethodPost, "/sales/shipments/"+returnShipmentID+"/returns",
			salesReturnPayload(returnShipmentLineID, "stage4b2c-legacy-sales-return-direct"),
			http.StatusConflict, "SALES_RETURN_APPROVAL_PENDING",
		)
		if got := text(shipmentLineByID(t, admin, returnOrderID, returnShipmentID, returnShipmentLineID), "returned_qty"); got != "0" {
			t.Fatalf("legacy sales return guard returned_qty = %q, want 0", got)
		}
		if got := len(listItems(admin, "/sales/returns?shipment_id="+returnShipmentID+"&page_size=200", http.StatusOK)); got != 0 {
			t.Fatalf("legacy sales return guard returns = %d, want 0", got)
		}
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.sales_returns WHERE shipment_id = $1::uuid`, returnShipmentID); got != 0 {
			t.Fatalf("legacy sales return guard return rows = %d, want 0", got)
		}
		if got := stage4B2CListTotal(t, admin, "/finance/invoices?page_size=1"); got != beforeSalesReturnInvoices {
			t.Fatalf("legacy sales return guard invoice total = %d, want %d", got, beforeSalesReturnInvoices)
		}
		invoiceAfterGuard := admin.mustGet("/finance/invoices/"+returnInvoiceID, http.StatusOK)
		if text(invoiceAfterGuard, "credited_amount") != "0.0000" || text(invoiceAfterGuard, "status") != "open" {
			t.Fatalf("legacy sales return guard invoice = %v, want credited 0/open", invoiceAfterGuard)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeSalesReturnBalance) {
			t.Fatalf("legacy sales return guard on_hand = %v, want %v", got, beforeSalesReturnBalance)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeSalesReturnVouchers {
			t.Fatalf("legacy sales return guard voucher total = %d, want %d", got, beforeSalesReturnVouchers)
		}
		stage4B2CExpectIntentStatus(t, db, salesReturnIntent, "pending_approval")
		salesReturnRejected := stage4B2AReject(t, admin, salesReturnRequestID, "cleanup legacy sales return guard")
		stage4B2CExpectExecutedRequest(t, salesReturnRejected, "rejected", adminID)
		stage4B2CExpectIntentStatus(t, db, salesReturnIntent, "rejected")

		// purchase_return
		purchaseReturnFlowID := createFlow(t, "s4b2c-legacy-purchase-return", "purchase_return", 5530, adminStep("Stage 4B2C legacy purchase return approver"))
		prReceiptID, prReceiptLineID, prOrderID, prInvoiceID := createReceipt(t, "stage4b2c-legacy-purchase-return")
		prReceiptCode := text(stage4B2CFindReceipt(t, admin, prOrderID, prReceiptID), "code")
		beforePurchaseReturnBalance := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand")
		beforePurchaseReturnVouchers := stage4B2BVoucherTotal(t, admin)
		beforePurchaseReturnInvoices := stage4B2CListTotal(t, admin, "/finance/invoices?page_size=1")
		purchaseReturnPending := demoAdmin.mustPost(
			"/purchase/receipts/"+prReceiptID+"/returns",
			purchaseReturnPayload(prReceiptLineID, "stage4b2c-legacy-purchase-return"), http.StatusAccepted,
		)
		purchaseReturnIntent := stage4B2CExpectPending(
			t, purchaseReturnPending, "purchase_return", prReceiptCode, prReceiptID,
			"100.0000", "100.0000", "CNY",
		)
		purchaseReturnRequest := stage4B2CApprovalRequestForIntent(t, admin, "purchase_return", purchaseReturnIntent)
		purchaseReturnRequestID := text(purchaseReturnRequest, "id")
		deactivateFlow(t, purchaseReturnFlowID)
		demoAdmin.expectError(
			http.MethodPost, "/purchase/receipts/"+prReceiptID+"/returns",
			purchaseReturnPayload(prReceiptLineID, "stage4b2c-legacy-purchase-return-direct"),
			http.StatusConflict, "PURCHASE_RETURN_APPROVAL_PENDING",
		)
		if got := text(stage3IReceiptLineByID(t, admin, prOrderID, prReceiptID, prReceiptLineID), "returned_qty"); got != "0" {
			t.Fatalf("legacy purchase return guard returned_qty = %q, want 0", got)
		}
		if got := len(listItems(admin, "/purchase/returns?receipt_id="+prReceiptID+"&page_size=200", http.StatusOK)); got != 0 {
			t.Fatalf("legacy purchase return guard returns = %d, want 0", got)
		}
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.purchase_returns WHERE receipt_id = $1::uuid`, prReceiptID); got != 0 {
			t.Fatalf("legacy purchase return guard return rows = %d, want 0", got)
		}
		if got := stage4B2CListTotal(t, admin, "/finance/invoices?page_size=1"); got != beforePurchaseReturnInvoices {
			t.Fatalf("legacy purchase return guard invoice total = %d, want %d", got, beforePurchaseReturnInvoices)
		}
		prInvoiceAfterGuard := admin.mustGet("/finance/invoices/"+prInvoiceID, http.StatusOK)
		if text(prInvoiceAfterGuard, "credited_amount") != "0.0000" || text(prInvoiceAfterGuard, "status") != "open" {
			t.Fatalf("legacy purchase return guard invoice = %v, want credited 0/open", prInvoiceAfterGuard)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforePurchaseReturnBalance) {
			t.Fatalf("legacy purchase return guard on_hand = %v, want %v", got, beforePurchaseReturnBalance)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforePurchaseReturnVouchers {
			t.Fatalf("legacy purchase return guard voucher total = %d, want %d", got, beforePurchaseReturnVouchers)
		}
		stage4B2CExpectIntentStatus(t, db, purchaseReturnIntent, "pending_approval")
		purchaseReturnRejected := stage4B2AReject(t, admin, purchaseReturnRequestID, "cleanup legacy purchase return guard")
		stage4B2CExpectExecutedRequest(t, purchaseReturnRejected, "rejected", adminID)
		stage4B2CExpectIntentStatus(t, db, purchaseReturnIntent, "rejected")

		// gl_period_reopen
		glLegacyFlowID := createFlow(t, "s4b2c-legacy-gl", "gl_period_reopen", 5540, adminStep("Stage 4B2C legacy GL approver"))
		admin.mustPost("/finance/periods/"+glPeriodID+"/close", nil, http.StatusOK)
		beforeLegacyGLBalance := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand")
		beforeLegacyGLVouchers := stage4B2BVoucherTotal(t, admin)
		glPending := demoAdmin.mustPost("/finance/periods/"+glPeriodID+"/reopen", nil, http.StatusAccepted)
		glIntent := stage4B2CExpectPending(
			t, glPending, "gl_period_reopen", monthCode, glPeriodID, "0.0000", "0.0000", "CNY",
		)
		glRequest := stage4B2CApprovalRequestForIntent(t, admin, "gl_period_reopen", glIntent)
		glRequestID := text(glRequest, "id")
		deactivateFlow(t, glLegacyFlowID)
		demoAdmin.expectError(
			http.MethodPost, "/finance/periods/"+glPeriodID+"/reopen", nil,
			http.StatusConflict, "GL_PERIOD_REOPEN_APPROVAL_PENDING",
		)
		if period := stage4B2APeriod(t, admin, year, month); period == nil || text(period, "status") != "closed" {
			t.Fatalf("legacy GL reopen guard period = %v, want closed", period)
		}
		if got := number(t, inventoryBalance(t, admin, warehouseID, materialID), "on_hand"); !nearlyEqual(got, beforeLegacyGLBalance) {
			t.Fatalf("legacy GL reopen guard on_hand = %v, want %v", got, beforeLegacyGLBalance)
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeLegacyGLVouchers {
			t.Fatalf("legacy GL reopen guard voucher total = %d, want %d", got, beforeLegacyGLVouchers)
		}
		stage4B2CExpectIntentStatus(t, db, glIntent, "pending_approval")
		glRejected := stage4B2AReject(t, admin, glRequestID, "cleanup legacy GL reopen guard")
		stage4B2CExpectExecutedRequest(t, glRejected, "rejected", adminID)
		stage4B2CExpectIntentStatus(t, db, glIntent, "rejected")
		if period := stage4B2APeriod(t, admin, year, month); period == nil || text(period, "status") != "closed" {
			t.Fatalf("legacy GL reopen guard period after reject = %v, want closed", period)
		}
		admin.mustPost("/finance/periods/"+glPeriodID+"/reopen", nil, http.StatusOK)
		if period := stage4B2APeriod(t, admin, year, month); period == nil || text(period, "status") != "open" {
			t.Fatalf("legacy GL reopen guard cleanup period = %v, want open", period)
		}

		// cost_period_reopen
		costLegacyFlowID := createFlow(t, "s4b2c-legacy-cost", "cost_period_reopen", 5550, adminStep("Stage 4B2C legacy cost approver"))
		closedLegacyCost := closeCostPeriod(t)
		legacyCostPeriodID := text(closedLegacyCost, "id")
		beforeLegacyCostVouchers := stage4B2BVoucherTotal(t, admin)
		costPending := demoAdmin.mustPost(
			"/inventory/cost-periods/"+legacyCostPeriodID+"/reopen",
			map[string]any{"reason": "stage4b2c legacy cost guard"}, http.StatusAccepted,
		)
		costIntent := stage4B2CExpectPending(
			t, costPending, "cost_period_reopen", monthCode, legacyCostPeriodID, "0.0000", "0.0000", "CNY",
		)
		costRequest := stage4B2CApprovalRequestForIntent(t, admin, "cost_period_reopen", costIntent)
		costRequestID := text(costRequest, "id")
		deactivateFlow(t, costLegacyFlowID)
		demoAdmin.expectError(
			http.MethodPost, "/inventory/cost-periods/"+legacyCostPeriodID+"/reopen",
			map[string]any{"reason": "stage4b2c legacy cost guard direct"},
			http.StatusConflict, "COST_PERIOD_REOPEN_APPROVAL_PENDING",
		)
		if detail := stage4C2Period(t, admin, legacyCostPeriodID); text(detail, "status") != "closed" {
			t.Fatalf("legacy cost reopen guard period status = %q, want closed", text(detail, "status"))
		}
		if got := stage4B2BVoucherTotal(t, admin); got != beforeLegacyCostVouchers {
			t.Fatalf("legacy cost reopen guard voucher total = %d, want %d", got, beforeLegacyCostVouchers)
		}
		stage4B2CExpectIntentStatus(t, db, costIntent, "pending_approval")
		costRejected := stage4B2AReject(t, admin, costRequestID, "cleanup legacy cost reopen guard")
		stage4B2CExpectExecutedRequest(t, costRejected, "rejected", adminID)
		stage4B2CExpectIntentStatus(t, db, costIntent, "rejected")
		if detail := stage4C2Period(t, admin, legacyCostPeriodID); text(detail, "status") != "closed" {
			t.Fatalf("legacy cost reopen guard period after reject = %q, want closed", text(detail, "status"))
		}
		reopenedLegacyCost := stage4C2Reopen(t, admin, legacyCostPeriodID, "stage4b2c legacy cost guard cleanup")
		if got := text(reopenedLegacyCost, "status"); got != "open" {
			t.Fatalf("legacy cost reopen guard cleanup status = %q, want open", got)
		}

		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.approval_operation_requests
			WHERE status = 'pending_approval' AND document_type IN (
				'sales_shipment', 'purchase_receipt', 'sales_return',
				'purchase_return', 'gl_period_reopen', 'cost_period_reopen'
			)`); got != 0 {
			t.Fatalf("pending operation intents after legacy guard subtest = %d, want 0", got)
		}
	})

	// 16. Audit actions, request list/detail contract, and cleanup.
	t.Run("audit list detail and cleanup", func(t *testing.T) {
		records := []stage4B2COperationRecord{
			salesShipmentRecord, purchaseReceiptRecord, salesReturnRecord,
			purchaseReturnRecord, glReopenRecord, costReopenRecord,
		}
		for index, record := range records {
			if record.DocumentType == "" || record.IntentID == "" || record.DocumentCode == "" ||
				record.RequestID == "" || record.ResourceType == "" || record.ResourceID == "" {
				t.Fatalf("operation record %d is incomplete: %+v", index, record)
			}
			detail := admin.mustGet("/approvals/requests/"+record.RequestID, http.StatusOK)
			stage4B2CExpectRequestShape(t, detail, record.DocumentType, record.IntentID, record.DocumentCode)
			if got := text(detail, "status"); got != "approved" {
				t.Fatalf("record %s detail status = %q, want approved", record.DocumentType, got)
			}
			if got := text(detail, "execution_status"); got != "executed" {
				t.Fatalf("record %s detail execution_status = %q, want executed", record.DocumentType, got)
			}
			if got := text(detail, "execution_error"); got != "" {
				t.Fatalf("record %s detail execution_error = %q, want empty", record.DocumentType, got)
			}
			if got := text(detail, "executed_by"); got != adminID {
				t.Fatalf("record %s detail executed_by = %q, want %q", record.DocumentType, got, adminID)
			}
			if text(detail, "executed_at") == "" {
				t.Fatalf("record %s detail executed_at is empty", record.DocumentType)
			}
			approveAction, count := stage4B2CActionOfType(t, detail, "approve")
			if count != 1 || text(approveAction, "actor_id") != adminID {
				t.Fatalf("record %s detail approve action = %v (count=%d), want one by %s", record.DocumentType, approveAction, count, adminID)
			}
			if got := len(stage4BArray(t, detail, "steps")); got != 1 {
				t.Fatalf("record %s detail steps = %d, want 1", record.DocumentType, got)
			}
			listed := stage4BRequests(t, admin, record.DocumentType, record.IntentID)
			if len(listed) != 1 || text(listed[0], "id") != record.RequestID {
				t.Fatalf("record %s list by intent = %v, want request %s", record.DocumentType, listed, record.RequestID)
			}
			if got := text(listed[0], "document_type"); got != record.DocumentType {
				t.Fatalf("record %s list document_type = %q", record.DocumentType, got)
			}
			if got := text(listed[0], "document_code"); got != record.DocumentCode {
				t.Fatalf("record %s list document_code = %q, want %q", record.DocumentType, got, record.DocumentCode)
			}
			for _, key := range []string{"execution_status", "execution_error", "executed_at", "executed_by"} {
				if _, ok := listed[0][key]; !ok {
					t.Fatalf("record %s list item missing field %s: %v", record.DocumentType, key, listed[0])
				}
			}
			stage4BArray(t, listed[0], "steps")
			stage4BArray(t, listed[0], "actions")
		}

		rejectedChecks := []struct {
			label     string
			requestID string
		}{
			{"sales return", salesReturnRejectedRequestID},
			{"purchase return", purchaseReturnRejectedRequest},
			{"gl reopen", glReopenRejectedRequestID},
			{"cost reopen", costReopenRejectedRequestID},
		}
		for _, check := range rejectedChecks {
			if check.requestID == "" {
				t.Fatalf("rejected request id for %s is empty", check.label)
			}
			detail := admin.mustGet("/approvals/requests/"+check.requestID, http.StatusOK)
			if text(detail, "status") != "rejected" || text(detail, "execution_status") != "executed" ||
				text(detail, "executed_by") != adminID || text(detail, "executed_at") == "" {
				t.Fatalf("rejected %s request = %v, want rejected/executed by %s", check.label, detail, adminID)
			}
			action, count := stage4B2CActionOfType(t, detail, "reject")
			if count != 1 || text(action, "actor_id") != adminID {
				t.Fatalf("rejected %s request reject action = %v (count=%d), want one by %s", check.label, action, count, adminID)
			}
		}

		cancelledChecks := []struct {
			label     string
			requestID string
		}{
			{"pending cost reopen", costReopenCancelledRequestID},
			{"failed receipt", failedCancelRequestID},
		}
		for _, check := range cancelledChecks {
			if check.requestID == "" {
				t.Fatalf("cancelled request id for %s is empty", check.label)
			}
			detail := admin.mustGet("/approvals/requests/"+check.requestID, http.StatusOK)
			if text(detail, "status") != "cancelled" || text(detail, "execution_status") != "executed" ||
				text(detail, "execution_error") != "" || text(detail, "executed_by") != adminID ||
				text(detail, "executed_at") == "" {
				t.Fatalf("cancelled %s request = %v, want cancelled/executed by %s", check.label, detail, adminID)
			}
			action, count := stage4B2CActionOfType(t, detail, "cancel")
			if count != 1 || text(action, "actor_id") != adminID {
				t.Fatalf("cancelled %s request cancel action = %v (count=%d), want one by %s", check.label, action, count, adminID)
			}
		}

		for label, requestID := range map[string]string{
			"retry shipment":      failureRetryRequestID,
			"concurrent shipment": concurrentRequestID,
		} {
			if requestID == "" {
				t.Fatalf("%s request id is empty", label)
			}
			detail := admin.mustGet("/approvals/requests/"+requestID, http.StatusOK)
			if text(detail, "status") != "approved" || text(detail, "execution_status") != "executed" ||
				text(detail, "execution_error") != "" || text(detail, "executed_by") != adminID ||
				text(detail, "executed_at") == "" {
				t.Fatalf("%s request = %v, want approved/executed by %s", label, detail, adminID)
			}
		}

		for _, item := range stage4BPending(t, admin) {
			if stage4B2CIsOperationDocumentType(text(item, "document_type")) {
				t.Fatalf("pending approval list still contains operation request: %v", item)
			}
		}

		logs := stage4B2CAuditLogs(t, admin)
		wants := []struct {
			action       string
			resourceType string
			resourceID   string
		}{
			{"sales.shipment.create_request", "sales_order", salesShipmentRecord.ResourceID},
			{"purchase.receipt.create_request", "purchase_order", purchaseReceiptRecord.ResourceID},
			{"sales.return.create_request", "sales_shipment", salesReturnRecord.ResourceID},
			{"purchase.return.create_request", "purchase_receipt", purchaseReturnRecord.ResourceID},
			{"finance.period.reopen_request", "gl_period", glReopenRecord.ResourceID},
			{"inventory.cost_period.reopen_request", "inventory_cost_period", costReopenRecord.ResourceID},
			{"sales.shipment.create", "sales_shipment", noFlowShipmentID},
			{"purchase.receipt.create", "purchase_receipt", noFlowReceiptID},
			{"sales.return.create", "sales_return", noFlowSalesReturnID},
			{"purchase.return.create", "purchase_return", noFlowPurchaseReturn},
			{"finance.period.reopen", "gl_period", glPeriodID},
			{"inventory.cost_period.reopen", "inventory_cost_period", noFlowCostPeriodID},
			{"approval.request.approve", "approval_request", salesShipmentRecord.RequestID},
			{"approval.request.approve", "approval_request", glReopenRecord.RequestID},
			{"approval.request.approve", "approval_request", costReopenRecord.RequestID},
			{"approval.request.reject", "approval_request", salesReturnRejectedRequestID},
			{"approval.request.reject", "approval_request", purchaseReturnRejectedRequest},
			{"approval.request.reject", "approval_request", glReopenRejectedRequestID},
			{"approval.request.reject", "approval_request", costReopenRejectedRequestID},
			{"approval.request.cancel", "approval_request", costReopenCancelledRequestID},
			{"approval.request.cancel", "approval_request", failedCancelRequestID},
			{"approval.request.execute", "approval_request", failureRetryRequestID},
		}
		for _, want := range wants {
			if !stage4B2AHasAudit(logs, want.action, want.resourceType, want.resourceID) {
				t.Fatalf("audit log %s for %s %s not found (logs=%d)", want.action, want.resourceType, want.resourceID, len(logs))
			}
		}

		// Cleanup: deactivate all created flows, leave no pending intents or
		// approval requests for the new document types, and leave the current GL
		// and cost periods open.
		for _, id := range createdFlows {
			if id == "" {
				continue
			}
			deactivateFlow(t, id)
			flow := admin.mustGet("/system/approval-flows/"+id, http.StatusOK)
			if stage4BBool(t, flow, "active") {
				t.Fatalf("created flow %s active after cleanup", id)
			}
		}
		for _, flow := range listItems(admin, "/system/approval-flows?active=true&page_size=200", http.StatusOK) {
			if stage4B2CIsOperationDocumentType(text(flow, "document_type")) {
				t.Fatalf("active operation approval flow left after cleanup: %v", flow)
			}
		}
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.approval_operation_requests
			WHERE status = 'pending_approval' AND document_type IN (
				'sales_shipment', 'purchase_receipt', 'sales_return',
				'purchase_return', 'gl_period_reopen', 'cost_period_reopen'
			)`); got != 0 {
			t.Fatalf("pending operation intents after cleanup = %d, want 0", got)
		}
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.approval_requests
			WHERE status = 'pending' AND document_type IN (
				'sales_shipment', 'purchase_receipt', 'sales_return',
				'purchase_return', 'gl_period_reopen', 'cost_period_reopen'
			)`); got != 0 {
			t.Fatalf("pending operation approval requests after cleanup = %d, want 0", got)
		}
		if got := stage4B2CDBInt(t, db, `
			SELECT count(*)::int FROM erp.approval_requests
			WHERE tenant_id = $1::uuid AND status = 'pending' AND document_type IN (
				'sales_shipment', 'purchase_receipt', 'sales_return',
				'purchase_return', 'gl_period_reopen', 'cost_period_reopen'
			)`, tenantID); got != 0 {
			t.Fatalf("tenant pending operation approval requests after cleanup = %d, want 0", got)
		}

		period := stage4B2APeriod(t, admin, year, month)
		if period == nil {
			t.Fatalf("current GL period %s missing after cleanup", monthCode)
		}
		if text(period, "status") == "closed" {
			admin.mustPost("/finance/periods/"+glPeriodID+"/reopen", nil, http.StatusOK)
			period = stage4B2APeriod(t, admin, year, month)
		}
		if period == nil || text(period, "status") != "open" {
			t.Fatalf("current GL period after cleanup = %v, want open", period)
		}
		stage4C2EnsurePeriodOpen(t, admin, year, month)
		for _, item := range stage4C2ItemsForTest(t, admin, year) {
			if stage4BInt(t, item, "year") == year && stage4BInt(t, item, "month") == month {
				if got := text(item, "status"); got != "open" {
					t.Fatalf("current cost period after cleanup status = %q, want open", got)
				}
			}
		}
	})
}

func stage4B2CDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	databaseURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if databaseURL == "" {
		t.Fatal("DATABASE_URL is required for Stage 4B-2C database assertions")
	}
	pool, err := pgxpool.New(context.Background(), databaseURL)
	if err != nil {
		t.Fatalf("connect Stage 4B-2C test database: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func stage4B2CDBInt(t *testing.T, db *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var value int
	if err := db.QueryRow(context.Background(), query, args...).Scan(&value); err != nil {
		t.Fatalf("query int failed: %v\n%s", err, query)
	}
	return value
}

func stage4B2CQueryString(t *testing.T, db *pgxpool.Pool, query string, args ...any) string {
	t.Helper()
	var value string
	if err := db.QueryRow(context.Background(), query, args...).Scan(&value); err != nil {
		t.Fatalf("query string failed: %v\n%s", err, query)
	}
	return value
}

func stage4B2CIntentExecutedBy(t *testing.T, db *pgxpool.Pool, intentID, documentType string) string {
	t.Helper()
	return stage4B2CQueryString(t, db, `
		SELECT COALESCE(executed_by::text, '')
		FROM erp.approval_operation_requests
		WHERE id = $1::uuid AND document_type = $2`, intentID, documentType)
}

func stage4B2CApprovalRequestExecutedBy(t *testing.T, db *pgxpool.Pool, documentType, intentID string) string {
	t.Helper()
	return stage4B2CQueryString(t, db, `
		SELECT COALESCE(executed_by::text, '')
		FROM erp.approval_requests
		WHERE document_type = $1 AND document_id = $2::uuid
		ORDER BY created_at DESC, id DESC
		LIMIT 1`, documentType, intentID)
}

func stage4B2CExpectExecutedBy(
	t *testing.T, db *pgxpool.Pool, documentType, intentID, approverID, requesterID string,
) {
	t.Helper()
	if got := stage4B2CQueryString(t, db, `
		SELECT COALESCE(created_by::text, '')
		FROM erp.approval_operation_requests
		WHERE id = $1::uuid AND document_type = $2`, intentID, documentType); got != requesterID {
		t.Fatalf("%s intent created_by = %q, want requester %q", documentType, got, requesterID)
	}
	if got := stage4B2CIntentExecutedBy(t, db, intentID, documentType); got != approverID {
		t.Fatalf("%s intent executed_by = %q, want approver %q", documentType, got, approverID)
	}
	if got := stage4B2CApprovalRequestExecutedBy(t, db, documentType, intentID); got != approverID {
		t.Fatalf("%s approval request executed_by = %q, want approver %q", documentType, got, approverID)
	}
}

func stage4B2CExpectIntentStatus(t *testing.T, db *pgxpool.Pool, intentID, want string) {
	t.Helper()
	if got := stage4B2CQueryString(t, db, `
		SELECT status FROM erp.approval_operation_requests WHERE id = $1::uuid`, intentID); got != want {
		t.Fatalf("intent %s status = %q, want %q", intentID, got, want)
	}
}

func stage4B2CListTotal(t *testing.T, admin *client, path string) int {
	t.Helper()
	data := admin.mustGet(path, http.StatusOK)
	total, ok := data["total"].(float64)
	if !ok {
		t.Fatalf("list total for %s = %v, want number", path, data["total"])
	}
	return int(total)
}

func stage4B2CVoucherCount(t *testing.T, admin *client, voucherType string) int {
	t.Helper()
	return stage4B2CListTotal(t, admin, "/finance/vouchers?voucher_type="+voucherType+"&page_size=1")
}

func stage4B2CIsOperationDocumentType(documentType string) bool {
	switch documentType {
	case "sales_shipment", "purchase_receipt", "sales_return",
		"purchase_return", "gl_period_reopen", "cost_period_reopen":
		return true
	default:
		return false
	}
}

func stage4B2CExpectPending(
	t *testing.T, payload map[string]any,
	documentType, documentCode, sourceID, amount, baseAmount, currency string,
) string {
	t.Helper()
	if got := text(payload, "status"); got != "pending_approval" {
		t.Fatalf("pending response status = %q, want pending_approval (payload=%v)", got, payload)
	}
	if got := text(payload, "document_type"); got != documentType {
		t.Fatalf("pending response document_type = %q, want %q", got, documentType)
	}
	if got := text(payload, "document_code"); got != documentCode {
		t.Fatalf("pending response document_code = %q, want %q", got, documentCode)
	}
	if got := text(payload, "source_id"); got != sourceID {
		t.Fatalf("pending response source_id = %q, want %q", got, sourceID)
	}
	if got := text(payload, "amount"); got != amount {
		t.Fatalf("pending response amount = %q, want %q", got, amount)
	}
	if got := text(payload, "base_amount"); got != baseAmount {
		t.Fatalf("pending response base_amount = %q, want %q", got, baseAmount)
	}
	if got := text(payload, "currency"); got != currency {
		t.Fatalf("pending response currency = %q, want %q", got, currency)
	}
	if !stage4BBool(t, payload, "approval_pending") {
		t.Fatal("pending response approval_pending = false, want true")
	}
	intentID := text(payload, "request_id")
	if intentID == "" {
		t.Fatalf("pending response request_id is empty: %v", payload)
	}
	return intentID
}

func stage4B2CExpectRequestShape(
	t *testing.T, request map[string]any,
	documentType, intentID, documentCode string,
) {
	t.Helper()
	if got := text(request, "document_type"); got != documentType {
		t.Fatalf("approval request document_type = %q, want %q", got, documentType)
	}
	if got := text(request, "document_id"); got != intentID {
		t.Fatalf("approval request document_id = %q, want intent %q", got, intentID)
	}
	if got := text(request, "document_code"); got != documentCode {
		t.Fatalf("approval request document_code = %q, want %q", got, documentCode)
	}
	for _, key := range []string{
		"status", "amount", "base_amount", "currency",
		"execution_status", "execution_error", "executed_at", "executed_by",
	} {
		if _, ok := request[key]; !ok {
			t.Fatalf("approval request missing field %s: %v", key, request)
		}
	}
	if got := len(stage4BArray(t, request, "steps")); got == 0 {
		t.Fatalf("approval request steps = %d, want at least 1", got)
	}
	stage4BArray(t, request, "actions")
}

func stage4B2CExpectExecutedRequest(
	t *testing.T, response map[string]any, wantStatus, wantActorID string,
) string {
	t.Helper()
	if got := text(response, "status"); got != wantStatus {
		t.Fatalf("request status = %q, want %q (response=%v)", got, wantStatus, response)
	}
	if got := text(response, "execution_status"); got != "executed" {
		t.Fatalf("request execution_status = %q, want executed (response=%v)", got, response)
	}
	if got := text(response, "execution_error"); got != "" {
		t.Fatalf("request execution_error = %q, want empty", got)
	}
	if got := text(response, "executed_by"); got != wantActorID {
		t.Fatalf("request executed_by = %q, want %q", got, wantActorID)
	}
	executedAt := text(response, "executed_at")
	if executedAt == "" {
		t.Fatalf("request executed_at is empty (response=%v)", response)
	}
	return executedAt
}

func stage4B2CActionsOfType(t *testing.T, request map[string]any, actionType string) []map[string]any {
	t.Helper()
	matches := make([]map[string]any, 0)
	for _, raw := range stage4BArray(t, request, "actions") {
		action, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("approval action payload = %v, want object", raw)
		}
		if text(action, "action") == actionType {
			matches = append(matches, action)
		}
	}
	return matches
}

func stage4B2CActionOfType(t *testing.T, request map[string]any, actionType string) (map[string]any, int) {
	t.Helper()
	matches := stage4B2CActionsOfType(t, request, actionType)
	if len(matches) == 0 {
		return nil, 0
	}
	return matches[0], len(matches)
}

func stage4B2CApprovalRequestForIntent(
	t *testing.T, admin *client, documentType, intentID string,
) map[string]any {
	t.Helper()
	requests := stage4BRequests(t, admin, documentType, intentID)
	if len(requests) != 1 {
		t.Fatalf("%s approval requests for intent %s = %d, want 1", documentType, intentID, len(requests))
	}
	return requests[0]
}

func stage4B2CCreateApprovedSalesOrder(
	t *testing.T, admin *client,
	customerID, warehouseID, materialID, taxRateID, date, amount, remark string,
) (string, string, string) {
	t.Helper()
	order := admin.mustPost("/sales/orders", map[string]any{
		"customer_id":        customerID,
		"warehouse_id":       warehouseID,
		"order_date":         date,
		"currency":           "CNY",
		"price_includes_tax": true,
		"remark":             remark,
		"lines": []map[string]any{
			{"material_id": materialID, "quantity": "1", "unit_price": amount, "tax_rate_id": taxRateID},
		},
	}, http.StatusCreated)
	orderID := text(order, "id")
	admin.mustPost("/sales/orders/"+orderID+"/submit", nil, http.StatusOK)
	admin.mustPost("/sales/orders/"+orderID+"/approve", nil, http.StatusOK)
	detail := admin.mustGet("/sales/orders/"+orderID, http.StatusOK)
	if got := text(detail, "status"); got != "approved" {
		t.Fatalf("sales order %s status after direct approval = %q, want approved", orderID, got)
	}
	lines := stage4CItems(t, detail, "lines")
	if len(lines) != 1 {
		t.Fatalf("sales order %s lines = %d, want 1", orderID, len(lines))
	}
	return orderID, text(detail, "code"), text(lines[0], "id")
}

func stage4B2CCreateApprovedPurchaseOrder(
	t *testing.T, admin *client,
	supplierID, warehouseID, materialID, taxRateID, date, amount, remark string,
) (string, string, string) {
	t.Helper()
	order := admin.mustPost("/purchase/orders", map[string]any{
		"supplier_id":        supplierID,
		"warehouse_id":       warehouseID,
		"order_date":         date,
		"currency":           "CNY",
		"price_includes_tax": true,
		"remark":             remark,
		"lines": []map[string]any{
			{"material_id": materialID, "quantity": "1", "unit_price": amount, "tax_rate_id": taxRateID},
		},
	}, http.StatusCreated)
	orderID := text(order, "id")
	admin.mustPost("/purchase/orders/"+orderID+"/submit", nil, http.StatusOK)
	admin.mustPost("/purchase/orders/"+orderID+"/approve", nil, http.StatusOK)
	detail := admin.mustGet("/purchase/orders/"+orderID, http.StatusOK)
	if got := text(detail, "status"); got != "approved" {
		t.Fatalf("purchase order %s status after direct approval = %q, want approved", orderID, got)
	}
	lines := stage4CItems(t, detail, "lines")
	if len(lines) != 1 {
		t.Fatalf("purchase order %s lines = %d, want 1", orderID, len(lines))
	}
	return orderID, text(detail, "code"), text(lines[0], "id")
}

func stage4B2CFindShipment(t *testing.T, admin *client, orderID, shipmentID string) map[string]any {
	t.Helper()
	for _, item := range listItems(admin, "/sales/shipments?order_id="+orderID+"&page_size=200", http.StatusOK) {
		if text(item, "id") == shipmentID {
			return item
		}
	}
	t.Fatalf("sales shipment %s for order %s not found", shipmentID, orderID)
	return nil
}

func stage4B2CFindReceipt(t *testing.T, admin *client, orderID, receiptID string) map[string]any {
	t.Helper()
	for _, item := range listItems(admin, "/purchase/receipts?order_id="+orderID+"&page_size=200", http.StatusOK) {
		if text(item, "id") == receiptID {
			return item
		}
	}
	t.Fatalf("purchase receipt %s for order %s not found", receiptID, orderID)
	return nil
}

func stage4B2CAuditLogs(t *testing.T, admin *client) []map[string]any {
	t.Helper()
	all := make([]map[string]any, 0)
	for page := 1; page <= 100; page++ {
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

func stage4C2ItemsForTest(t *testing.T, admin *client, year int) []map[string]any {
	t.Helper()
	data := stage4C2Periods(t, admin, fmt.Sprintf("year=%d", year))
	items, ok := data["items"].([]any)
	if !ok {
		t.Fatalf("cost period items = %v, want array", data["items"])
	}
	result := make([]map[string]any, 0, len(items))
	for _, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("cost period item = %v, want object", raw)
		}
		result = append(result, item)
	}
	return result
}
