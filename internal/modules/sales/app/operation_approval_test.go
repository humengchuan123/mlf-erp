package app

import (
	"errors"
	"testing"

	approvalapp "github.com/mlf-erp/mlf-erp/internal/modules/approval/app"
	approvaldomain "github.com/mlf-erp/mlf-erp/internal/modules/approval/domain"
	"github.com/mlf-erp/mlf-erp/internal/modules/sales/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/fx"
)

func seedSalesIntent(repo *stubIntentRepo, intent *approvaldomain.OperationIntent) {
	repo.intents[stubIntentKey(intent.TenantID, intent.ID)] = intent
}

func TestExecuteShipmentReplaysPreparedPayload(t *testing.T) {
	order := testOrder()
	orderRepo := &stubOrderRepo{order: order}
	rates := &stubRates{rate: salesDec("7.2")}
	codes := &stubCodes{values: map[string]string{
		"sales_shipment":   "SH-1",
		"sales_receivable": "AR-1",
		"gl_voucher":       "V-1",
	}}
	shipmentSvc := NewShipmentService(orderRepo, codes, rates)
	prepCtx := salesTestContext(testRequesterID, "self")
	draft, err := shipmentSvc.PrepareShipmentApproval(prepCtx, order.ID, testShipInput())
	if err != nil {
		t.Fatalf("PrepareShipmentApproval() error = %v", err)
	}

	// Execution must reuse the exchange rate stored in the payload rather than
	// resolving it again.
	rates.err = fx.ErrRateNotFound
	rateCallsAfterPrepare := rates.calls
	orderRepo.getCalls = 0

	intent := &approvaldomain.OperationIntent{
		ID:                  testShipmentIntentID,
		TenantID:            testTenantID,
		OrgID:               testOrgID,
		DocumentType:        approvaldomain.DocumentSalesShipment,
		SourceID:            order.ID,
		DocumentCode:        "SO-001",
		Currency:            "USD",
		RequestedAmount:     draft.RequestedAmount,
		RequestedBaseAmount: draft.RequestedBaseAmount,
		Payload:             draft.Payload,
		Status:              approvaldomain.OperationIntentStatusPendingApproval,
		CreatedBy:           testRequesterID,
	}
	intentRepo := newStubIntentRepo()
	seedSalesIntent(intentRepo, intent)
	ops := NewOperationApprovalService(approvalapp.NewIntentService(intentRepo), shipmentSvc, nil)
	execCtx := salesTestContext(testApproverID, "self")

	shipment, err := ops.ExecuteShipment(execCtx, intent.ID)
	if err != nil {
		t.Fatalf("ExecuteShipment() error = %v", err)
	}
	if shipment == nil {
		t.Fatal("ExecuteShipment() returned nil shipment")
	}
	if intentRepo.getCalls != 1 || intentRepo.lastGetTenant != testTenantID || intentRepo.lastGetID != intent.ID {
		t.Fatalf("intents.Get() calls=%d tenant=%q id=%q",
			intentRepo.getCalls, intentRepo.lastGetTenant, intentRepo.lastGetID)
	}
	if rates.calls != rateCallsAfterPrepare {
		t.Fatalf("rates.Latest() calls = %d, want %d (stored FX must be replayed)", rates.calls, rateCallsAfterPrepare)
	}
	if orderRepo.getCalls != 1 || orderRepo.shipCalls != 1 {
		t.Fatalf("orders calls: get=%d ship=%d, want 1/1", orderRepo.getCalls, orderRepo.shipCalls)
	}
	stored := orderRepo.lastShipment
	if stored == nil || stored != shipment {
		t.Fatalf("orders.Ship() shipment = %p, returned %p", stored, shipment)
	}
	if stored.ApprovalRequestID != intent.ID {
		t.Fatalf("shipment.ApprovalRequestID = %q, want %q", stored.ApprovalRequestID, intent.ID)
	}
	if stored.CreatedBy != testRequesterID {
		t.Fatalf("shipment.CreatedBy = %q, want requester %q", stored.CreatedBy, testRequesterID)
	}
	if stored.TenantID != testTenantID || stored.OrgID != testOrgID {
		t.Fatalf("shipment tenant/org = %q/%q, want %q/%q", stored.TenantID, stored.OrgID, testTenantID, testOrgID)
	}
	if stored.ShipmentDate.Format("2006-01-02") != testShipmentDateString {
		t.Fatalf("shipment date = %s, want %s", stored.ShipmentDate.Format("2006-01-02"), testShipmentDateString)
	}
	if stored.Remark != "handle with care" {
		t.Fatalf("shipment.Remark = %q, want handle with care", stored.Remark)
	}
	assertDecimalEqual(t, "shipment exchange rate", stored.ExchangeRate, salesDec("7.2"))
	assertDecimalEqual(t, "shipment gross amount", stored.GrossAmount, salesDec("359"))
	assertDecimalEqual(t, "shipment base total", stored.BaseTotalAmount, salesDec("2584.8"))
	if orderRepo.lastShipFilter.DataScope != "all" || orderRepo.lastShipFilter.UserID != testRequesterID ||
		orderRepo.lastShipFilter.OrgID != testOrgID || orderRepo.lastShipFilter.TenantID != testTenantID {
		t.Fatalf("execution filter = %+v, want all scope for requester", orderRepo.lastShipFilter)
	}
}

func newShipmentOpsFixture() (*OperationApprovalService, *stubIntentRepo, *stubOrderRepo, *approvaldomain.OperationIntent) {
	order := testOrder()
	orderRepo := &stubOrderRepo{order: order}
	shipmentSvc := NewShipmentService(orderRepo, &stubCodes{}, &stubRates{rate: salesDec("7.2")})
	intentRepo := newStubIntentRepo()
	intent := &approvaldomain.OperationIntent{
		ID:           testShipmentIntentID,
		TenantID:     testTenantID,
		OrgID:        testOrgID,
		DocumentType: approvaldomain.DocumentSalesShipment,
		SourceID:     order.ID,
		DocumentCode: "SO-001",
		Currency:     "USD",
		Payload:      []byte(`{"order_id":"order-1","shipment_date":"2026-12-20","exchange_rate":"7.2","remark":"","lines":[{"order_line_id":"line-1","quantity":"1"}]}`),
		Status:       approvaldomain.OperationIntentStatusPendingApproval,
		CreatedBy:    testRequesterID,
	}
	seedSalesIntent(intentRepo, intent)
	ops := NewOperationApprovalService(approvalapp.NewIntentService(intentRepo), shipmentSvc, nil)
	return ops, intentRepo, orderRepo, intent
}

func TestExecuteShipmentStateHandling(t *testing.T) {
	t.Run("executed intent is idempotent", func(t *testing.T) {
		ops, _, orderRepo, intent := newShipmentOpsFixture()
		intent.Status = approvaldomain.OperationIntentStatusExecuted

		shipment, err := ops.ExecuteShipment(salesTestContext(testApproverID, "self"), intent.ID)
		if err != nil {
			t.Fatalf("ExecuteShipment() error = %v", err)
		}
		if shipment != nil {
			t.Fatalf("ExecuteShipment() shipment = %+v, want nil", shipment)
		}
		if orderRepo.shipCalls != 0 {
			t.Fatalf("orders.Ship() calls = %d, want 0", orderRepo.shipCalls)
		}
	})

	for _, status := range []string{
		approvaldomain.OperationIntentStatusRejected,
		approvaldomain.OperationIntentStatusCancelled,
	} {
		t.Run("status "+status+" is not pending", func(t *testing.T) {
			ops, _, orderRepo, intent := newShipmentOpsFixture()
			intent.Status = status

			shipment, err := ops.ExecuteShipment(salesTestContext(testApproverID, "self"), intent.ID)
			if !errors.Is(err, approvaldomain.ErrOperationNotPending) {
				t.Fatalf("ExecuteShipment() error = %v, want ErrOperationNotPending", err)
			}
			if shipment != nil || orderRepo.shipCalls != 0 {
				t.Fatalf("ExecuteShipment() shipment=%+v shipCalls=%d, want nil/0", shipment, orderRepo.shipCalls)
			}
		})
	}

	t.Run("wrong document type", func(t *testing.T) {
		ops, _, orderRepo, intent := newShipmentOpsFixture()
		intent.DocumentType = approvaldomain.DocumentSalesReturn

		shipment, err := ops.ExecuteShipment(salesTestContext(testApproverID, "self"), intent.ID)
		if !errors.Is(err, approvaldomain.ErrOperationNotPending) {
			t.Fatalf("ExecuteShipment() error = %v, want ErrOperationNotPending", err)
		}
		if shipment != nil || orderRepo.shipCalls != 0 {
			t.Fatalf("ExecuteShipment() shipment=%+v shipCalls=%d, want nil/0", shipment, orderRepo.shipCalls)
		}
	})

	t.Run("missing intent", func(t *testing.T) {
		ops, _, orderRepo, _ := newShipmentOpsFixture()

		shipment, err := ops.ExecuteShipment(salesTestContext(testApproverID, "self"), "44444444-4444-4444-8444-444444444444")
		if !errors.Is(err, approvaldomain.ErrNotFound) {
			t.Fatalf("ExecuteShipment() error = %v, want ErrNotFound", err)
		}
		if shipment != nil || orderRepo.shipCalls != 0 {
			t.Fatalf("ExecuteShipment() shipment=%+v shipCalls=%d, want nil/0", shipment, orderRepo.shipCalls)
		}
	})

	t.Run("intent lookup error", func(t *testing.T) {
		ops, intentRepo, orderRepo, intent := newShipmentOpsFixture()
		lookupErr := errors.New("intent lookup failed")
		intentRepo.getErr = lookupErr

		_, err := ops.ExecuteShipment(salesTestContext(testApproverID, "self"), intent.ID)
		if !errors.Is(err, lookupErr) {
			t.Fatalf("ExecuteShipment() error = %v, want %v", err, lookupErr)
		}
		if orderRepo.shipCalls != 0 {
			t.Fatalf("orders.Ship() calls = %d, want 0", orderRepo.shipCalls)
		}
	})

	t.Run("malformed payload", func(t *testing.T) {
		ops, _, orderRepo, intent := newShipmentOpsFixture()
		intent.Payload = []byte("{not-json")

		shipment, err := ops.ExecuteShipment(salesTestContext(testApproverID, "self"), intent.ID)
		if !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("ExecuteShipment() error = %v, want ErrInvalidInput", err)
		}
		if shipment != nil || orderRepo.shipCalls != 0 {
			t.Fatalf("ExecuteShipment() shipment=%+v shipCalls=%d, want nil/0", shipment, orderRepo.shipCalls)
		}
	})
}

func TestExecuteReturnReplaysPreparedPayload(t *testing.T) {
	returnRepo := &stubReturnRepo{source: testReturnSource()}
	returnCodes := &stubCodes{values: map[string]string{
		"sales_return":        "SR-1",
		"finance_credit_note": "CN-1",
		"gl_voucher":          "V-1",
	}}
	returnSvc := NewReturnService(returnRepo, returnCodes)
	prepCtx := salesTestContext(testRequesterID, "self")
	draft, err := returnSvc.PrepareReturnApproval(prepCtx, testShipmentID, testReturnInput())
	if err != nil {
		t.Fatalf("PrepareReturnApproval() error = %v", err)
	}
	returnRepo.prepareCalls = 0

	expectedReturn := &domain.SalesReturn{
		ID:              "return-1",
		Code:            "SR-1",
		ShipmentID:      testShipmentID,
		TotalAmount:     draft.RequestedAmount,
		BaseTotalAmount: draft.RequestedBaseAmount,
	}
	returnRepo.createdReturn = expectedReturn

	intent := &approvaldomain.OperationIntent{
		ID:                  testReturnIntentID,
		TenantID:            testTenantID,
		OrgID:               testOrgID,
		DocumentType:        approvaldomain.DocumentSalesReturn,
		SourceID:            testShipmentID,
		DocumentCode:        "SH-001",
		Currency:            "USD",
		Reason:              "damaged goods",
		RequestedAmount:     draft.RequestedAmount,
		RequestedBaseAmount: draft.RequestedBaseAmount,
		Payload:             draft.Payload,
		Status:              approvaldomain.OperationIntentStatusPendingApproval,
		CreatedBy:           testRequesterID,
	}
	intentRepo := newStubIntentRepo()
	seedSalesIntent(intentRepo, intent)
	ops := NewOperationApprovalService(approvalapp.NewIntentService(intentRepo), nil, returnSvc)
	execCtx := salesTestContext(testApproverID, "self")

	item, err := ops.ExecuteReturn(execCtx, intent.ID)
	if err != nil {
		t.Fatalf("ExecuteReturn() error = %v", err)
	}
	if item != expectedReturn {
		t.Fatalf("ExecuteReturn() item = %p, want %p", item, expectedReturn)
	}
	if intentRepo.getCalls != 1 || intentRepo.lastGetTenant != testTenantID || intentRepo.lastGetID != intent.ID {
		t.Fatalf("intents.Get() calls=%d tenant=%q id=%q",
			intentRepo.getCalls, intentRepo.lastGetTenant, intentRepo.lastGetID)
	}
	if returnRepo.createCalls != 1 || returnRepo.prepareCalls != 0 {
		t.Fatalf("return repo calls: create=%d prepare=%d, want 1/0", returnRepo.createCalls, returnRepo.prepareCalls)
	}
	params := returnRepo.lastCreateParams
	if params.ApprovalRequestID != intent.ID {
		t.Fatalf("params.ApprovalRequestID = %q, want %q", params.ApprovalRequestID, intent.ID)
	}
	if params.ShipmentID != testShipmentID ||
		params.ReturnDate.Format("2006-01-02") != testShipmentDateString ||
		params.Reason != "damaged goods" || params.Remark != "handle with care" {
		t.Fatalf("params = %+v", params)
	}
	if len(params.Lines) != 2 ||
		params.Lines[0].ShipmentLineID != testShipmentLineID1 || params.Lines[0].Quantity.String() != "2" ||
		params.Lines[1].ShipmentLineID != testShipmentLineID2 || params.Lines[1].Quantity.String() != "5" {
		t.Fatalf("params lines = %+v", params.Lines)
	}
	if returnRepo.lastCreateTenant != testTenantID || returnRepo.lastCreateUserID != testRequesterID {
		t.Fatalf("Create() tenant=%q user=%q, want %q/%q",
			returnRepo.lastCreateTenant, returnRepo.lastCreateUserID, testTenantID, testRequesterID)
	}
	if returnRepo.lastCreateFilter.DataScope != "all" || returnRepo.lastCreateFilter.UserID != testRequesterID ||
		returnRepo.lastCreateFilter.OrgID != testOrgID || returnRepo.lastCreateFilter.TenantID != testTenantID {
		t.Fatalf("execution filter = %+v, want all scope for requester", returnRepo.lastCreateFilter)
	}
	if len(returnCodes.calls) != 3 || returnCodes.calls[0] != "sales_return" ||
		returnCodes.calls[1] != "finance_credit_note" || returnCodes.calls[2] != "gl_voucher" {
		t.Fatalf("code calls = %v", returnCodes.calls)
	}
}

func newReturnOpsFixture() (*OperationApprovalService, *stubIntentRepo, *stubReturnRepo, *approvaldomain.OperationIntent) {
	returnRepo := &stubReturnRepo{source: testReturnSource()}
	returnSvc := NewReturnService(returnRepo, &stubCodes{})
	intentRepo := newStubIntentRepo()
	intent := &approvaldomain.OperationIntent{
		ID:           testReturnIntentID,
		TenantID:     testTenantID,
		OrgID:        testOrgID,
		DocumentType: approvaldomain.DocumentSalesReturn,
		SourceID:     testShipmentID,
		DocumentCode: "SH-001",
		Currency:     "USD",
		Reason:       "damaged goods",
		Payload:      []byte(`{"shipment_id":"` + testShipmentID + `","return_date":"2026-12-20","reason":"damaged goods","remark":"","lines":[{"shipment_line_id":"shipment-line-1","quantity":"1"}]}`),
		Status:       approvaldomain.OperationIntentStatusPendingApproval,
		CreatedBy:    testRequesterID,
	}
	seedSalesIntent(intentRepo, intent)
	ops := NewOperationApprovalService(approvalapp.NewIntentService(intentRepo), nil, returnSvc)
	return ops, intentRepo, returnRepo, intent
}

func TestExecuteReturnStateHandling(t *testing.T) {
	t.Run("executed intent is idempotent", func(t *testing.T) {
		ops, _, returnRepo, intent := newReturnOpsFixture()
		intent.Status = approvaldomain.OperationIntentStatusExecuted

		item, err := ops.ExecuteReturn(salesTestContext(testApproverID, "self"), intent.ID)
		if err != nil {
			t.Fatalf("ExecuteReturn() error = %v", err)
		}
		if item != nil {
			t.Fatalf("ExecuteReturn() item = %+v, want nil", item)
		}
		if returnRepo.createCalls != 0 {
			t.Fatalf("returns.Create() calls = %d, want 0", returnRepo.createCalls)
		}
	})

	for _, status := range []string{
		approvaldomain.OperationIntentStatusRejected,
		approvaldomain.OperationIntentStatusCancelled,
	} {
		t.Run("status "+status+" is not pending", func(t *testing.T) {
			ops, _, returnRepo, intent := newReturnOpsFixture()
			intent.Status = status

			item, err := ops.ExecuteReturn(salesTestContext(testApproverID, "self"), intent.ID)
			if !errors.Is(err, approvaldomain.ErrOperationNotPending) {
				t.Fatalf("ExecuteReturn() error = %v, want ErrOperationNotPending", err)
			}
			if item != nil || returnRepo.createCalls != 0 {
				t.Fatalf("ExecuteReturn() item=%+v createCalls=%d, want nil/0", item, returnRepo.createCalls)
			}
		})
	}

	t.Run("wrong document type", func(t *testing.T) {
		ops, _, returnRepo, intent := newReturnOpsFixture()
		intent.DocumentType = approvaldomain.DocumentSalesShipment

		item, err := ops.ExecuteReturn(salesTestContext(testApproverID, "self"), intent.ID)
		if !errors.Is(err, approvaldomain.ErrOperationNotPending) {
			t.Fatalf("ExecuteReturn() error = %v, want ErrOperationNotPending", err)
		}
		if item != nil || returnRepo.createCalls != 0 {
			t.Fatalf("ExecuteReturn() item=%+v createCalls=%d, want nil/0", item, returnRepo.createCalls)
		}
	})

	t.Run("missing intent", func(t *testing.T) {
		ops, _, returnRepo, _ := newReturnOpsFixture()

		item, err := ops.ExecuteReturn(salesTestContext(testApproverID, "self"), "55555555-5555-4555-8555-555555555555")
		if !errors.Is(err, approvaldomain.ErrNotFound) {
			t.Fatalf("ExecuteReturn() error = %v, want ErrNotFound", err)
		}
		if item != nil || returnRepo.createCalls != 0 {
			t.Fatalf("ExecuteReturn() item=%+v createCalls=%d, want nil/0", item, returnRepo.createCalls)
		}
	})

	t.Run("intent lookup error", func(t *testing.T) {
		ops, intentRepo, returnRepo, intent := newReturnOpsFixture()
		lookupErr := errors.New("intent lookup failed")
		intentRepo.getErr = lookupErr

		_, err := ops.ExecuteReturn(salesTestContext(testApproverID, "self"), intent.ID)
		if !errors.Is(err, lookupErr) {
			t.Fatalf("ExecuteReturn() error = %v, want %v", err, lookupErr)
		}
		if returnRepo.createCalls != 0 {
			t.Fatalf("returns.Create() calls = %d, want 0", returnRepo.createCalls)
		}
	})

	t.Run("malformed payload", func(t *testing.T) {
		ops, _, returnRepo, intent := newReturnOpsFixture()
		intent.Payload = []byte("{not-json")

		item, err := ops.ExecuteReturn(salesTestContext(testApproverID, "self"), intent.ID)
		if !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("ExecuteReturn() error = %v, want ErrInvalidInput", err)
		}
		if item != nil || returnRepo.createCalls != 0 {
			t.Fatalf("ExecuteReturn() item=%+v createCalls=%d, want nil/0", item, returnRepo.createCalls)
		}
	})
}

func TestDecodeShipmentApprovalPayload(t *testing.T) {
	orderID, input, err := decodeShipmentApprovalPayload([]byte(`{"order_id":"order-1","shipment_date":"2026-12-20","remark":"note","lines":[{"order_line_id":"line-1","quantity":"2.5"}]}`))
	if err != nil {
		t.Fatalf("decodeShipmentApprovalPayload() error = %v", err)
	}
	if orderID != "order-1" || input.ShipmentDate.Format("2006-01-02") != "2026-12-20" ||
		input.Remark != "note" || !input.ExchangeRate.IsZero() || len(input.Lines) != 1 ||
		input.Lines[0].OrderLineID != "line-1" || input.Lines[0].Quantity.String() != "2.5" {
		t.Fatalf("decoded orderID=%q input=%+v", orderID, input)
	}

	invalid := []string{
		`not-json`,
		`{"shipment_date":"2026-12-20","lines":[]}`,
		`{"order_id":"order-1","shipment_date":"bad","lines":[]}`,
		`{"order_id":"order-1","shipment_date":"2026-12-20","exchange_rate":"bad","lines":[]}`,
		`{"order_id":"order-1","shipment_date":"2026-12-20","lines":[{"order_line_id":"line-1","quantity":"bad"}]}`,
	}
	for _, raw := range invalid {
		if _, _, err := decodeShipmentApprovalPayload([]byte(raw)); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("decodeShipmentApprovalPayload(%s) error = %v, want ErrInvalidInput", raw, err)
		}
	}
}

func TestDecodeReturnApprovalPayload(t *testing.T) {
	shipmentID, input, err := decodeReturnApprovalPayload([]byte(`{"shipment_id":"` + testShipmentID + `","return_date":"2026-12-20","reason":"damaged","remark":"note","lines":[{"shipment_line_id":"shipment-line-1","quantity":"2.5"}]}`))
	if err != nil {
		t.Fatalf("decodeReturnApprovalPayload() error = %v", err)
	}
	if shipmentID != testShipmentID || input.ReturnDate.Format("2006-01-02") != "2026-12-20" ||
		input.Reason != "damaged" || input.Remark != "note" || len(input.Lines) != 1 ||
		input.Lines[0].ShipmentLineID != "shipment-line-1" || input.Lines[0].Quantity.String() != "2.5" {
		t.Fatalf("decoded shipmentID=%q input=%+v", shipmentID, input)
	}

	invalid := []string{
		`not-json`,
		`{"return_date":"2026-12-20","lines":[]}`,
		`{"shipment_id":"` + testShipmentID + `","return_date":"bad","lines":[]}`,
		`{"shipment_id":"` + testShipmentID + `","return_date":"2026-12-20","lines":[{"shipment_line_id":"shipment-line-1","quantity":"bad"}]}`,
	}
	for _, raw := range invalid {
		if _, _, err := decodeReturnApprovalPayload([]byte(raw)); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("decodeReturnApprovalPayload(%s) error = %v, want ErrInvalidInput", raw, err)
		}
	}
}
