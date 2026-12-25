package app

import (
	"encoding/json"
	"errors"
	"testing"

	approvalapp "github.com/mlf-erp/mlf-erp/internal/modules/approval/app"
	approvaldomain "github.com/mlf-erp/mlf-erp/internal/modules/approval/domain"
	"github.com/mlf-erp/mlf-erp/internal/modules/purchase/domain"
)

func receiptIntentPayload(t *testing.T) []byte {
	t.Helper()
	payload, err := json.Marshal(receiptApprovalPayload{
		OrderID:      "order-1",
		ReceiptDate:  testReceiptDateStr,
		ExchangeRate: "7.2",
		Remark:       "approved remark",
		Lines: []receiptApprovalLine{
			{OrderLineID: "line-1", Quantity: "1"},
			{OrderLineID: "line-2", Quantity: "1"},
		},
	})
	if err != nil {
		t.Fatalf("marshal receipt payload: %v", err)
	}
	return payload
}

func returnIntentPayload(t *testing.T) []byte {
	t.Helper()
	payload, err := json.Marshal(purchaseReturnApprovalPayload{
		ReceiptID:  testReceiptID,
		ReturnDate: testReceiptDateStr,
		Reason:     "approved reason",
		Remark:     "approved remark",
		Lines: []purchaseReturnApprovalLine{
			{ReceiptLineID: testReceiptLineID1, Quantity: "2"},
			{ReceiptLineID: testReceiptLineID2, Quantity: "5"},
		},
	})
	if err != nil {
		t.Fatalf("marshal return payload: %v", err)
	}
	return payload
}

func TestOperationApprovalServiceExecuteReceiptStatuses(t *testing.T) {
	t.Run("executed is idempotent", func(t *testing.T) {
		repo := newStubIntentRepo()
		seedStubIntent(repo, testTenantID, testReceiptIntentID, approvaldomain.DocumentPurchaseReceipt,
			approvaldomain.OperationIntentStatusExecuted, []byte("{}"))
		service := NewOperationApprovalService(approvalapp.NewIntentService(repo), nil, nil)

		receipt, err := service.ExecuteReceipt(purchaseTestContext(testApproverID, "self"), testReceiptIntentID)
		if err != nil || receipt != nil {
			t.Fatalf("ExecuteReceipt() = %v, %v; want nil, nil", receipt, err)
		}
	})

	for _, status := range []string{
		approvaldomain.OperationIntentStatusRejected,
		approvaldomain.OperationIntentStatusCancelled,
	} {
		t.Run(status, func(t *testing.T) {
			repo := newStubIntentRepo()
			seedStubIntent(repo, testTenantID, testReceiptIntentID, approvaldomain.DocumentPurchaseReceipt,
				status, []byte("{}"))
			service := NewOperationApprovalService(approvalapp.NewIntentService(repo), nil, nil)

			receipt, err := service.ExecuteReceipt(purchaseTestContext(testApproverID, "self"), testReceiptIntentID)
			if receipt != nil {
				t.Fatalf("ExecuteReceipt() receipt = %+v, want nil", receipt)
			}
			if !errors.Is(err, approvaldomain.ErrOperationNotPending) {
				t.Fatalf("ExecuteReceipt() error = %v, want ErrOperationNotPending", err)
			}
		})
	}

	t.Run("wrong document type", func(t *testing.T) {
		repo := newStubIntentRepo()
		seedStubIntent(repo, testTenantID, testReturnIntentID, approvaldomain.DocumentPurchaseReturn,
			approvaldomain.OperationIntentStatusPendingApproval, []byte("{}"))
		service := NewOperationApprovalService(approvalapp.NewIntentService(repo), nil, nil)

		_, err := service.ExecuteReceipt(purchaseTestContext(testApproverID, "self"), testReturnIntentID)
		if !errors.Is(err, approvaldomain.ErrOperationNotPending) {
			t.Fatalf("ExecuteReceipt() error = %v, want ErrOperationNotPending", err)
		}
	})

	t.Run("missing intent", func(t *testing.T) {
		repo := newStubIntentRepo()
		service := NewOperationApprovalService(approvalapp.NewIntentService(repo), nil, nil)

		_, err := service.ExecuteReceipt(purchaseTestContext(testApproverID, "self"), testReceiptIntentID)
		if !errors.Is(err, approvaldomain.ErrNotFound) {
			t.Fatalf("ExecuteReceipt() error = %v, want ErrNotFound", err)
		}
	})

	t.Run("invalid payload", func(t *testing.T) {
		repo := newStubIntentRepo()
		seedStubIntent(repo, testTenantID, testReceiptIntentID, approvaldomain.DocumentPurchaseReceipt,
			approvaldomain.OperationIntentStatusPendingApproval, []byte("{not-json"))
		service := NewOperationApprovalService(approvalapp.NewIntentService(repo), nil, nil)

		_, err := service.ExecuteReceipt(purchaseTestContext(testApproverID, "self"), testReceiptIntentID)
		if !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("ExecuteReceipt() error = %v, want ErrInvalidInput", err)
		}
	})
}

func TestOperationApprovalServiceExecuteReceiptReplaysPayload(t *testing.T) {
	repo := newStubIntentRepo()
	intent := seedStubIntent(repo, testTenantID, testReceiptIntentID, approvaldomain.DocumentPurchaseReceipt,
		approvaldomain.OperationIntentStatusPendingApproval, receiptIntentPayload(t))
	intent.SourceID = "order-1"

	orderRepo := &stubOrderRepo{order: testOrder()}
	rates := &stubRates{rate: purchaseDec("7.2")}
	codes := &stubCodes{values: map[string]string{
		"purchase_receipt": "PR-9",
		"purchase_payable": "AP-9",
		"gl_voucher":       "V-9",
	}}
	receipts := NewReceiptService(orderRepo, codes, rates)
	service := NewOperationApprovalService(approvalapp.NewIntentService(repo), receipts, nil)

	receipt, err := service.ExecuteReceipt(purchaseTestContext(testApproverID, "self"), testReceiptIntentID)
	if err != nil {
		t.Fatalf("ExecuteReceipt() error = %v", err)
	}
	if receipt == nil {
		t.Fatal("ExecuteReceipt() receipt = nil")
	}
	if receipt.ApprovalRequestID != testReceiptIntentID {
		t.Fatalf("receipt.ApprovalRequestID = %q, want %s", receipt.ApprovalRequestID, testReceiptIntentID)
	}
	if receipt.CreatedBy != testRequesterID {
		t.Fatalf("receipt.CreatedBy = %q, want requester %s", receipt.CreatedBy, testRequesterID)
	}
	if orderRepo.receiveCalls != 1 {
		t.Fatalf("orders.Receive() calls = %d, want 1", orderRepo.receiveCalls)
	}
	if orderRepo.lastReceiveFilter.DataScope != "all" || orderRepo.lastReceiveFilter.UserID != testRequesterID {
		t.Fatalf("orders.Receive() filter = %+v, want all/requester", orderRepo.lastReceiveFilter)
	}
	if orderRepo.lastReceipt.ReceiptDate.Format("2006-01-02") != testReceiptDateStr ||
		orderRepo.lastReceipt.Remark != "approved remark" {
		t.Fatalf("receipt replay = date %s remark %q",
			orderRepo.lastReceipt.ReceiptDate.Format("2006-01-02"), orderRepo.lastReceipt.Remark)
	}
	assertPurchaseDecimalEqual(t, "gross amount", receipt.GrossAmount, purchaseDec("133"))
	assertPurchaseDecimalEqual(t, "base total amount", receipt.BaseTotalAmount, purchaseDec("957.6"))
	if rates.calls != 0 {
		t.Fatalf("rates.Latest() calls = %d, want 0 with stored exchange rate", rates.calls)
	}
}

func TestOperationApprovalServiceExecuteReturnStatuses(t *testing.T) {
	t.Run("executed is idempotent", func(t *testing.T) {
		repo := newStubIntentRepo()
		seedStubIntent(repo, testTenantID, testReturnIntentID, approvaldomain.DocumentPurchaseReturn,
			approvaldomain.OperationIntentStatusExecuted, []byte("{}"))
		service := NewOperationApprovalService(approvalapp.NewIntentService(repo), nil, nil)

		item, err := service.ExecuteReturn(purchaseTestContext(testApproverID, "self"), testReturnIntentID)
		if err != nil || item != nil {
			t.Fatalf("ExecuteReturn() = %v, %v; want nil, nil", item, err)
		}
	})

	for _, status := range []string{
		approvaldomain.OperationIntentStatusRejected,
		approvaldomain.OperationIntentStatusCancelled,
	} {
		t.Run(status, func(t *testing.T) {
			repo := newStubIntentRepo()
			seedStubIntent(repo, testTenantID, testReturnIntentID, approvaldomain.DocumentPurchaseReturn,
				status, []byte("{}"))
			service := NewOperationApprovalService(approvalapp.NewIntentService(repo), nil, nil)

			item, err := service.ExecuteReturn(purchaseTestContext(testApproverID, "self"), testReturnIntentID)
			if item != nil {
				t.Fatalf("ExecuteReturn() item = %+v, want nil", item)
			}
			if !errors.Is(err, approvaldomain.ErrOperationNotPending) {
				t.Fatalf("ExecuteReturn() error = %v, want ErrOperationNotPending", err)
			}
		})
	}

	t.Run("wrong document type", func(t *testing.T) {
		repo := newStubIntentRepo()
		seedStubIntent(repo, testTenantID, testReceiptIntentID, approvaldomain.DocumentPurchaseReceipt,
			approvaldomain.OperationIntentStatusPendingApproval, []byte("{}"))
		service := NewOperationApprovalService(approvalapp.NewIntentService(repo), nil, nil)

		_, err := service.ExecuteReturn(purchaseTestContext(testApproverID, "self"), testReceiptIntentID)
		if !errors.Is(err, approvaldomain.ErrOperationNotPending) {
			t.Fatalf("ExecuteReturn() error = %v, want ErrOperationNotPending", err)
		}
	})

	t.Run("invalid payload", func(t *testing.T) {
		repo := newStubIntentRepo()
		seedStubIntent(repo, testTenantID, testReturnIntentID, approvaldomain.DocumentPurchaseReturn,
			approvaldomain.OperationIntentStatusPendingApproval, []byte("{not-json"))
		service := NewOperationApprovalService(approvalapp.NewIntentService(repo), nil, nil)

		_, err := service.ExecuteReturn(purchaseTestContext(testApproverID, "self"), testReturnIntentID)
		if !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("ExecuteReturn() error = %v, want ErrInvalidInput", err)
		}
	})
}

func TestOperationApprovalServiceExecuteReturnReplaysPayload(t *testing.T) {
	repo := newStubIntentRepo()
	intent := seedStubIntent(repo, testTenantID, testReturnIntentID, approvaldomain.DocumentPurchaseReturn,
		approvaldomain.OperationIntentStatusPendingApproval, returnIntentPayload(t))
	intent.SourceID = testReceiptID

	returnRepo := &stubReturnRepo{receipt: testReturnReceipt()}
	codes := &stubCodes{values: map[string]string{
		"purchase_return":     "RT-9",
		"finance_credit_note": "CN-9",
		"gl_voucher":          "V-9",
	}}
	returns := NewReturnService(returnRepo, codes)
	service := NewOperationApprovalService(approvalapp.NewIntentService(repo), nil, returns)

	item, err := service.ExecuteReturn(purchaseTestContext(testApproverID, "self"), testReturnIntentID)
	if err != nil {
		t.Fatalf("ExecuteReturn() error = %v", err)
	}
	if item == nil {
		t.Fatal("ExecuteReturn() item = nil")
	}
	if returnRepo.createCalls != 1 {
		t.Fatalf("returns.Create() calls = %d, want 1", returnRepo.createCalls)
	}
	params := returnRepo.lastCreateParams
	if params.ApprovalRequestID != testReturnIntentID {
		t.Fatalf("params.ApprovalRequestID = %q, want %s", params.ApprovalRequestID, testReturnIntentID)
	}
	if params.ReceiptID != testReceiptID || params.ReturnDate.Format("2006-01-02") != testReceiptDateStr ||
		params.Reason != "approved reason" || params.Remark != "approved remark" {
		t.Fatalf("params = %+v", params)
	}
	if len(params.Lines) != 2 ||
		params.Lines[0].ReceiptLineID != testReceiptLineID1 || params.Lines[0].Quantity.String() != "2" ||
		params.Lines[1].ReceiptLineID != testReceiptLineID2 || params.Lines[1].Quantity.String() != "5" {
		t.Fatalf("params lines = %+v", params.Lines)
	}
	if returnRepo.lastCreateUserID != testRequesterID {
		t.Fatalf("returns.Create() userID = %q, want requester %s", returnRepo.lastCreateUserID, testRequesterID)
	}
	if returnRepo.lastCreateFilter.DataScope != "all" || returnRepo.lastCreateFilter.UserID != testRequesterID {
		t.Fatalf("returns.Create() filter = %+v, want all/requester", returnRepo.lastCreateFilter)
	}
}
