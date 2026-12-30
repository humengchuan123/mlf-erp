package app

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/modules/purchase/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/fx"
	"github.com/shopspring/decimal"
)

func TestPrepareReceiptApproval(t *testing.T) {
	repo := &stubOrderRepo{order: testOrder()}
	rates := &stubRates{rate: purchaseDec("7.2")}
	codes := &stubCodes{}
	service := NewReceiptService(repo, codes, rates)
	ctx := purchaseTestContext("user-1", "self")

	draft, err := service.PrepareReceiptApproval(ctx, "order-1", testReceiveInput())
	if err != nil {
		t.Fatalf("PrepareReceiptApproval() error = %v", err)
	}
	if repo.getCalls != 1 || repo.lastGetTenant != testTenantID || repo.lastGetID != "order-1" {
		t.Fatalf("orders.Get() calls=%d tenant=%q id=%q, want 1/tenant-1/order-1",
			repo.getCalls, repo.lastGetTenant, repo.lastGetID)
	}
	if repo.lastGetFilter.DataScope != "self" || repo.lastGetFilter.UserID != "user-1" {
		t.Fatalf("orders.Get() filter = %+v, want self/user-1", repo.lastGetFilter)
	}
	if repo.receiveCalls != 0 || len(codes.calls) != 0 {
		t.Fatalf("prepare wrote: receiveCalls=%d codeCalls=%v", repo.receiveCalls, codes.calls)
	}
	if draft.OrgID != testOrgID || draft.SourceID != "order-1" ||
		draft.DocumentCode != "PO-001" || draft.Currency != "USD" || draft.Reason != "" {
		t.Fatalf("draft identity = %+v", draft)
	}
	assertPurchaseDecimalEqual(t, "requested amount", draft.RequestedAmount, purchaseDec("359"))
	assertPurchaseDecimalEqual(t, "requested base amount", draft.RequestedBaseAmount, purchaseDec("2584.8"))
	if rates.calls != 1 || rates.lastTenant != testTenantID || rates.lastCurrency != "USD" ||
		rates.lastDate.Format("2006-01-02") != testReceiptDateStr {
		t.Fatalf("rates.Latest() calls=%d tenant=%q currency=%q date=%s",
			rates.calls, rates.lastTenant, rates.lastCurrency, rates.lastDate)
	}

	var payload receiptApprovalPayload
	if err := json.Unmarshal(draft.Payload, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if payload.OrderID != "order-1" || payload.ReceiptDate != testReceiptDateStr ||
		payload.ExchangeRate != "7.2" || payload.Remark != "handle with care" {
		t.Fatalf("payload = %+v", payload)
	}
	if len(payload.Lines) != 2 {
		t.Fatalf("payload lines = %d, want 2", len(payload.Lines))
	}
	if payload.Lines[0].OrderLineID != "line-1" || payload.Lines[0].Quantity != "3" ||
		payload.Lines[1].OrderLineID != "line-2" || payload.Lines[1].Quantity != "1" {
		t.Fatalf("payload lines = %+v", payload.Lines)
	}
}

func TestPrepareReceiptApprovalResolvedExchangeRateAndBaseCurrency(t *testing.T) {
	t.Run("explicit exchange rate is preserved", func(t *testing.T) {
		repo := &stubOrderRepo{order: testOrder()}
		rates := &stubRates{err: fx.ErrRateNotFound}
		service := NewReceiptService(repo, &stubCodes{}, rates)
		input := testReceiveInput()
		input.ExchangeRate = purchaseDec("8.5")

		draft, err := service.PrepareReceiptApproval(purchaseTestContext("user-1", "self"), "order-1", input)
		if err != nil {
			t.Fatalf("PrepareReceiptApproval() error = %v", err)
		}
		if rates.calls != 0 {
			t.Fatalf("rates.Latest() calls = %d, want 0 with explicit override", rates.calls)
		}
		var payload receiptApprovalPayload
		if err := json.Unmarshal(draft.Payload, &payload); err != nil {
			t.Fatalf("unmarshal payload: %v", err)
		}
		if payload.ExchangeRate != "8.5" {
			t.Fatalf("payload exchange_rate = %q, want 8.5", payload.ExchangeRate)
		}
		assertPurchaseDecimalEqual(t, "requested base amount", draft.RequestedBaseAmount, purchaseDec("3051.5"))
	})

	t.Run("base currency resolves to one without rate lookup", func(t *testing.T) {
		order := testOrder()
		order.Currency = "CNY"
		repo := &stubOrderRepo{order: order}
		rates := &stubRates{err: fx.ErrRateNotFound}
		service := NewReceiptService(repo, &stubCodes{}, rates)

		draft, err := service.PrepareReceiptApproval(purchaseTestContext("user-1", "self"), "order-1", testReceiveInput())
		if err != nil {
			t.Fatalf("PrepareReceiptApproval() error = %v", err)
		}
		if rates.calls != 0 {
			t.Fatalf("rates.Latest() calls = %d, want 0 for base currency", rates.calls)
		}
		var payload receiptApprovalPayload
		if err := json.Unmarshal(draft.Payload, &payload); err != nil {
			t.Fatalf("unmarshal payload: %v", err)
		}
		if payload.ExchangeRate != "1" {
			t.Fatalf("payload exchange_rate = %q, want 1", payload.ExchangeRate)
		}
		assertPurchaseDecimalEqual(t, "requested amount", draft.RequestedAmount, purchaseDec("359"))
		assertPurchaseDecimalEqual(t, "requested base amount", draft.RequestedBaseAmount, purchaseDec("359"))
	})

	t.Run("zero receipt date defaults to today", func(t *testing.T) {
		repo := &stubOrderRepo{order: testOrder()}
		rates := &stubRates{rate: purchaseDec("7.2")}
		service := NewReceiptService(repo, &stubCodes{}, rates)
		input := testReceiveInput()
		input.ReceiptDate = time.Time{}

		draft, err := service.PrepareReceiptApproval(purchaseTestContext("user-1", "self"), "order-1", input)
		if err != nil {
			t.Fatalf("PrepareReceiptApproval() error = %v", err)
		}
		today := time.Now().Format("2006-01-02")
		if rates.lastDate.Format("2006-01-02") != today {
			t.Fatalf("rate date = %s, want %s", rates.lastDate.Format("2006-01-02"), today)
		}
		var payload receiptApprovalPayload
		if err := json.Unmarshal(draft.Payload, &payload); err != nil {
			t.Fatalf("unmarshal payload: %v", err)
		}
		if payload.ReceiptDate != today {
			t.Fatalf("payload receipt_date = %q, want %q", payload.ReceiptDate, today)
		}
	})
}

func TestPrepareReceiptApprovalPreservesLotTracking(t *testing.T) {
	repo := &stubOrderRepo{order: testOrder()}
	rates := &stubRates{rate: purchaseDec("7.2")}
	service := NewReceiptService(repo, &stubCodes{}, rates)
	production := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	expiry := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	input := testReceiveInput()
	input.Lines = []ReceiveLineInput{
		{
			OrderLineID: "line-1", Quantity: purchaseDec("2"), BatchNo: " B-001 ",
			ProductionDate: &production, ExpiryDate: &expiry,
			Serials: []string{"SN-1", "SN-2"},
		},
		{OrderLineID: "line-2", Quantity: purchaseDec("1")},
	}

	draft, err := service.PrepareReceiptApproval(purchaseTestContext("user-1", "self"), "order-1", input)
	if err != nil {
		t.Fatalf("PrepareReceiptApproval() error = %v", err)
	}
	var payload receiptApprovalPayload
	if err := json.Unmarshal(draft.Payload, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if len(payload.Lines) != 2 {
		t.Fatalf("payload lines = %d, want 2", len(payload.Lines))
	}
	line := payload.Lines[0]
	if line.BatchNo != "B-001" || line.ProductionDate != "2026-12-01" || line.ExpiryDate != "2027-03-01" {
		t.Fatalf("payload lot fields = %+v", line)
	}
	if len(line.Serials) != 2 || line.Serials[0] != "SN-1" || line.Serials[1] != "SN-2" {
		t.Fatalf("payload serials = %v", line.Serials)
	}
	legacyLine := payload.Lines[1]
	if legacyLine.BatchNo != "" || legacyLine.ProductionDate != "" || legacyLine.ExpiryDate != "" || len(legacyLine.Serials) != 0 {
		t.Fatalf("legacy payload line unexpectedly carries lot fields: %+v", legacyLine)
	}
	var raw struct {
		Lines []map[string]any `json:"lines"`
	}
	if err := json.Unmarshal(draft.Payload, &raw); err != nil {
		t.Fatalf("unmarshal raw payload: %v", err)
	}
	for _, key := range []string{"batch_no", "production_date", "expiry_date", "serials"} {
		if _, exists := raw.Lines[1][key]; exists {
			t.Fatalf("legacy payload line unexpectedly contains key %q", key)
		}
	}

	orderID, decoded, err := decodeReceiptApprovalPayload(draft.Payload)
	if err != nil {
		t.Fatalf("decodeReceiptApprovalPayload() error = %v", err)
	}
	if orderID != "order-1" || len(decoded.Lines) != 2 {
		t.Fatalf("decoded payload = order %q lines %d", orderID, len(decoded.Lines))
	}
	decodedLine := decoded.Lines[0]
	if decodedLine.BatchNo != "B-001" || decodedLine.ProductionDate == nil ||
		decodedLine.ProductionDate.Format("2006-01-02") != "2026-12-01" ||
		decodedLine.ExpiryDate == nil || decodedLine.ExpiryDate.Format("2006-01-02") != "2027-03-01" {
		t.Fatalf("decoded lot fields = %+v", decodedLine)
	}
	if len(decodedLine.Serials) != 2 || decodedLine.Serials[1] != "SN-2" {
		t.Fatalf("decoded serials = %v", decodedLine.Serials)
	}

	legacyPayload, err := json.Marshal(receiptApprovalPayload{
		OrderID:     "order-1",
		ReceiptDate: testReceiptDateStr,
		Lines:       []receiptApprovalLine{{OrderLineID: "line-1", Quantity: "1"}},
	})
	if err != nil {
		t.Fatalf("marshal legacy payload: %v", err)
	}
	_, legacyDecoded, err := decodeReceiptApprovalPayload(legacyPayload)
	if err != nil {
		t.Fatalf("decode legacy payload: %v", err)
	}
	legacy := legacyDecoded.Lines[0]
	if legacy.BatchNo != "" || legacy.ProductionDate != nil || legacy.ExpiryDate != nil || len(legacy.Serials) != 0 {
		t.Fatalf("legacy decoded line = %+v", legacy)
	}
}

func TestPrepareReceiptApprovalErrors(t *testing.T) {
	lookupErr := errors.New("order lookup failed")
	tests := []struct {
		name  string
		setup func(repo *stubOrderRepo, rates *stubRates, input *ReceiveInput)
		want  error
	}{
		{
			name: "order lookup error",
			setup: func(repo *stubOrderRepo, _ *stubRates, _ *ReceiveInput) {
				repo.getErr = lookupErr
			},
			want: lookupErr,
		},
		{
			name: "invalid order status",
			setup: func(repo *stubOrderRepo, _ *stubRates, _ *ReceiveInput) {
				repo.order.Status = domain.StatusDraft
			},
			want: domain.ErrInvalidStatus,
		},
		{
			name: "empty lines",
			setup: func(_ *stubOrderRepo, _ *stubRates, input *ReceiveInput) {
				input.Lines = nil
			},
			want: domain.ErrInvalidInput,
		},
		{
			name: "non-positive quantity",
			setup: func(_ *stubOrderRepo, _ *stubRates, input *ReceiveInput) {
				input.Lines = []ReceiveLineInput{{OrderLineID: "line-1", Quantity: decimal.Zero}}
			},
			want: domain.ErrInvalidInput,
		},
		{
			name: "unknown order line",
			setup: func(_ *stubOrderRepo, _ *stubRates, input *ReceiveInput) {
				input.Lines = []ReceiveLineInput{{OrderLineID: "line-x", Quantity: purchaseDec("1")}}
			},
			want: domain.ErrInvalidInput,
		},
		{
			name: "quantity exceeds remaining",
			setup: func(_ *stubOrderRepo, _ *stubRates, input *ReceiveInput) {
				input.Lines = []ReceiveLineInput{{OrderLineID: "line-1", Quantity: purchaseDec("9")}}
			},
			want: domain.ErrOverReceive,
		},
		{
			name: "aggregated quantity exceeds remaining",
			setup: func(_ *stubOrderRepo, _ *stubRates, input *ReceiveInput) {
				input.Lines = []ReceiveLineInput{
					{OrderLineID: "line-1", Quantity: purchaseDec("5")},
					{OrderLineID: "line-1", Quantity: purchaseDec("4")},
				}
			},
			want: domain.ErrOverReceive,
		},
		{
			name: "missing exchange rate",
			setup: func(_ *stubOrderRepo, rates *stubRates, _ *ReceiveInput) {
				rates.err = fx.ErrRateNotFound
			},
			want: fx.ErrRateNotFound,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &stubOrderRepo{order: testOrder()}
			rates := &stubRates{rate: purchaseDec("7.2")}
			input := testReceiveInput()
			tt.setup(repo, rates, &input)
			service := NewReceiptService(repo, &stubCodes{}, rates)

			draft, err := service.PrepareReceiptApproval(purchaseTestContext("user-1", "self"), "order-1", input)
			if draft != nil {
				t.Fatalf("PrepareReceiptApproval() draft = %+v, want nil", draft)
			}
			if !errors.Is(err, tt.want) {
				t.Fatalf("PrepareReceiptApproval() error = %v, want %v", err, tt.want)
			}
			if repo.receiveCalls != 0 {
				t.Fatalf("orders.Receive() calls = %d, want 0", repo.receiveCalls)
			}
		})
	}
}

func TestReceiveForApprovalMarksIntent(t *testing.T) {
	repo := &stubOrderRepo{order: testOrder()}
	rates := &stubRates{rate: purchaseDec("7.2")}
	codes := &stubCodes{values: map[string]string{
		"purchase_receipt": "PR-1",
		"purchase_payable": "AP-1",
		"gl_voucher":       "V-1",
	}}
	service := NewReceiptService(repo, codes, rates)
	ctx := purchaseTestContext("user-1", "self")

	receipt, err := service.ReceiveForApproval(ctx, "order-1", testReceiveInput(), "intent-1")
	if err != nil {
		t.Fatalf("ReceiveForApproval() error = %v", err)
	}
	if repo.receiveCalls != 1 || repo.lastReceipt != receipt {
		t.Fatalf("orders.Receive() calls=%d receipt=%p, want 1/%p", repo.receiveCalls, repo.lastReceipt, receipt)
	}
	if receipt.ApprovalRequestID != "intent-1" {
		t.Fatalf("receipt.ApprovalRequestID = %q, want intent-1", receipt.ApprovalRequestID)
	}
	if receipt.TenantID != testTenantID || receipt.OrgID != testOrgID ||
		receipt.OrderID != "order-1" || receipt.OrderCode != "PO-001" ||
		receipt.CreatedBy != "user-1" || receipt.Status != "posted" ||
		receipt.Currency != "USD" {
		t.Fatalf("receipt identity = %+v", receipt)
	}
	if receipt.Code != "PR-1" || receipt.PayableCode != "AP-1" || receipt.VoucherCode != "V-1" {
		t.Fatalf("receipt codes = %q/%q/%q", receipt.Code, receipt.PayableCode, receipt.VoucherCode)
	}
	if receipt.ReceiptDate.Format("2006-01-02") != testReceiptDateStr ||
		receipt.PayableDueDate.Format("2006-01-02") != "2027-01-19" {
		t.Fatalf("receipt dates = %s / %s",
			receipt.ReceiptDate.Format("2006-01-02"), receipt.PayableDueDate.Format("2006-01-02"))
	}
	assertPurchaseDecimalEqual(t, "exchange rate", receipt.ExchangeRate, purchaseDec("7.2"))
	assertPurchaseDecimalEqual(t, "net amount", receipt.NetAmount, purchaseDec("320"))
	assertPurchaseDecimalEqual(t, "tax amount", receipt.TaxAmount, purchaseDec("39"))
	assertPurchaseDecimalEqual(t, "gross amount", receipt.GrossAmount, purchaseDec("359"))
	assertPurchaseDecimalEqual(t, "base net amount", receipt.BaseNetAmount, purchaseDec("2304"))
	assertPurchaseDecimalEqual(t, "base tax amount", receipt.BaseTaxAmount, purchaseDec("280.8"))
	assertPurchaseDecimalEqual(t, "base total amount", receipt.BaseTotalAmount, purchaseDec("2584.8"))
	if receipt.Remark != "handle with care" {
		t.Fatalf("receipt.Remark = %q, want handle with care", receipt.Remark)
	}
	if len(receipt.Lines) != 2 {
		t.Fatalf("receipt lines = %d, want 2", len(receipt.Lines))
	}
	if receipt.Lines[0].OrderLineID != "line-1" || receipt.Lines[0].Quantity.String() != "3" ||
		receipt.Lines[1].OrderLineID != "line-2" || receipt.Lines[1].Quantity.String() != "1" {
		t.Fatalf("receipt lines = %+v", receipt.Lines)
	}
	for _, line := range receipt.Lines {
		if line.ID == "" || line.ReceiptID != receipt.ID {
			t.Fatalf("receipt line identifiers = id %q receipt %q", line.ID, line.ReceiptID)
		}
	}
	if len(codes.calls) != 3 || codes.calls[0] != "purchase_receipt" ||
		codes.calls[1] != "purchase_payable" || codes.calls[2] != "gl_voucher" {
		t.Fatalf("code calls = %v", codes.calls)
	}
	if repo.lastReceiveFilter.DataScope != "self" || repo.lastReceiveFilter.UserID != "user-1" {
		t.Fatalf("orders.Receive() filter = %+v", repo.lastReceiveFilter)
	}
}

func TestReceiveLegacyPathLeavesApprovalRequestIDEmpty(t *testing.T) {
	repo := &stubOrderRepo{order: testOrder()}
	rates := &stubRates{rate: purchaseDec("7.2")}
	service := NewReceiptService(repo, &stubCodes{}, rates)

	receipt, err := service.Receive(purchaseTestContext("user-1", "self"), "order-1", testReceiveInput())
	if err != nil {
		t.Fatalf("Receive() error = %v", err)
	}
	if receipt.ApprovalRequestID != "" {
		t.Fatalf("receipt.ApprovalRequestID = %q, want empty for legacy receive", receipt.ApprovalRequestID)
	}
}
