package app

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/modules/purchase/domain"
)

func TestPrepareReturnApproval(t *testing.T) {
	repo := &stubReturnRepo{receipt: testReturnReceipt()}
	codes := &stubCodes{}
	service := NewReturnService(repo, codes)
	ctx := purchaseTestContext("user-1", "self")

	draft, err := service.PrepareReturnApproval(ctx, testReceiptID, testReturnInput())
	if err != nil {
		t.Fatalf("PrepareReturnApproval() error = %v", err)
	}
	if repo.prepareCalls != 1 || repo.lastPrepareTenant != testTenantID ||
		repo.lastPrepareReceiptID != testReceiptID ||
		repo.lastPrepareDate.Format("2006-01-02") != testReceiptDateStr {
		t.Fatalf("returns.Prepare() calls=%d tenant=%q receipt=%q date=%s",
			repo.prepareCalls, repo.lastPrepareTenant, repo.lastPrepareReceiptID,
			repo.lastPrepareDate.Format("2006-01-02"))
	}
	if repo.lastPrepareFilter.DataScope != "self" || repo.lastPrepareFilter.UserID != "user-1" {
		t.Fatalf("returns.Prepare() filter = %+v, want self/user-1", repo.lastPrepareFilter)
	}
	if repo.createCalls != 0 || len(codes.calls) != 0 {
		t.Fatalf("prepare wrote: createCalls=%d codeCalls=%v", repo.createCalls, codes.calls)
	}
	if draft.OrgID != testOrgID || draft.SourceID != testReceiptID ||
		draft.DocumentCode != "PR-001" || draft.Currency != "USD" || draft.Reason != "damaged goods" {
		t.Fatalf("draft identity = %+v", draft)
	}
	assertPurchaseDecimalEqual(t, "requested amount", draft.RequestedAmount, purchaseDec("476"))
	assertPurchaseDecimalEqual(t, "requested base amount", draft.RequestedBaseAmount, purchaseDec("3427.2"))

	var payload purchaseReturnApprovalPayload
	if err := json.Unmarshal(draft.Payload, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if payload.ReceiptID != testReceiptID || payload.ReturnDate != testReceiptDateStr ||
		payload.Reason != "damaged goods" || payload.Remark != "handle with care" {
		t.Fatalf("payload = %+v", payload)
	}
	if len(payload.Lines) != 2 {
		t.Fatalf("payload lines = %d, want 2", len(payload.Lines))
	}
	if payload.Lines[0].ReceiptLineID != testReceiptLineID1 || payload.Lines[0].Quantity != "2" ||
		payload.Lines[1].ReceiptLineID != testReceiptLineID2 || payload.Lines[1].Quantity != "5" {
		t.Fatalf("payload lines = %+v", payload.Lines)
	}
}

func TestPrepareReturnApprovalValidatesSourceStatusAndDate(t *testing.T) {
	t.Run("source not posted", func(t *testing.T) {
		receipt := testReturnReceipt()
		receipt.Status = "cancelled"
		repo := &stubReturnRepo{receipt: receipt}
		service := NewReturnService(repo, &stubCodes{})

		_, err := service.PrepareReturnApproval(purchaseTestContext("user-1", "self"), testReceiptID, testReturnInput())
		if !errors.Is(err, domain.ErrInvalidStatus) {
			t.Fatalf("PrepareReturnApproval() error = %v, want ErrInvalidStatus", err)
		}
		if repo.createCalls != 0 {
			t.Fatalf("returns.Create() calls = %d, want 0", repo.createCalls)
		}
	})

	t.Run("return date before receipt date", func(t *testing.T) {
		repo := &stubReturnRepo{receipt: testReturnReceipt()}
		service := NewReturnService(repo, &stubCodes{})
		input := testReturnInput()
		input.ReturnDate = time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)

		_, err := service.PrepareReturnApproval(purchaseTestContext("user-1", "self"), testReceiptID, input)
		if !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("PrepareReturnApproval() error = %v, want ErrInvalidInput", err)
		}
		if repo.createCalls != 0 {
			t.Fatalf("returns.Create() calls = %d, want 0", repo.createCalls)
		}
	})
}

func TestPrepareReturnApprovalDefaultDate(t *testing.T) {
	repo := &stubReturnRepo{receipt: testReturnReceipt()}
	service := NewReturnService(repo, &stubCodes{})
	input := testReturnInput()
	input.ReturnDate = time.Time{}

	draft, err := service.PrepareReturnApproval(purchaseTestContext("user-1", "self"), testReceiptID, input)
	if err != nil {
		t.Fatalf("PrepareReturnApproval() error = %v", err)
	}
	today := time.Now().Format("2006-01-02")
	if repo.lastPrepareDate.Format("2006-01-02") != today {
		t.Fatalf("prepare date = %s, want %s", repo.lastPrepareDate.Format("2006-01-02"), today)
	}
	var payload purchaseReturnApprovalPayload
	if err := json.Unmarshal(draft.Payload, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if payload.ReturnDate != today {
		t.Fatalf("payload return_date = %q, want %q", payload.ReturnDate, today)
	}
}

func TestPrepareReturnApprovalPreservesSerials(t *testing.T) {
	repo := &stubReturnRepo{receipt: testReturnReceipt()}
	service := NewReturnService(repo, &stubCodes{})
	input := testReturnInput()
	input.Lines = []domain.ReturnLineInput{
		{ReceiptLineID: testReceiptLineID1, Quantity: purchaseDec("2"), Serials: []string{" SN-1 ", "SN-2"}},
		{ReceiptLineID: testReceiptLineID2, Quantity: purchaseDec("1")},
	}

	draft, err := service.PrepareReturnApproval(purchaseTestContext("user-1", "self"), testReceiptID, input)
	if err != nil {
		t.Fatalf("PrepareReturnApproval() error = %v", err)
	}
	var payload purchaseReturnApprovalPayload
	if err := json.Unmarshal(draft.Payload, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if len(payload.Lines) != 2 {
		t.Fatalf("payload lines = %d, want 2", len(payload.Lines))
	}
	if got := payload.Lines[0].Serials; len(got) != 2 || got[0] != "SN-1" || got[1] != "SN-2" {
		t.Fatalf("payload serials = %v", got)
	}
	if len(payload.Lines[1].Serials) != 0 {
		t.Fatalf("legacy line serials = %v, want empty", payload.Lines[1].Serials)
	}
	var raw struct {
		Lines []map[string]any `json:"lines"`
	}
	if err := json.Unmarshal(draft.Payload, &raw); err != nil {
		t.Fatalf("unmarshal raw payload: %v", err)
	}
	if _, exists := raw.Lines[1]["serials"]; exists {
		t.Fatalf("legacy payload line unexpectedly contains serials key")
	}

	receiptID, decoded, err := decodePurchaseReturnApprovalPayload(draft.Payload)
	if err != nil || receiptID != testReceiptID {
		t.Fatalf("decodePurchaseReturnApprovalPayload() = %q, %v", receiptID, err)
	}
	if got := decoded.Lines[0].Serials; len(got) != 2 || got[0] != "SN-1" || got[1] != "SN-2" {
		t.Fatalf("decoded serials = %v", got)
	}
	_, legacy, err := decodePurchaseReturnApprovalPayload([]byte(`{"receipt_id":"` + testReceiptID + `","return_date":"2026-12-20","lines":[{"receipt_line_id":"receipt-line-1","quantity":"1"}]}`))
	if err != nil {
		t.Fatalf("decode legacy payload: %v", err)
	}
	if len(legacy.Lines[0].Serials) != 0 {
		t.Fatalf("legacy decoded serials = %v", legacy.Lines[0].Serials)
	}
}

func TestPrepareReturnApprovalErrors(t *testing.T) {
	lookupErr := errors.New("return prepare failed")
	tests := []struct {
		name      string
		receiptID string
		setup     func(repo *stubReturnRepo, input *ReturnInput)
		want      error
	}{
		{
			name:      "blank receipt id",
			receiptID: "  ",
			setup:     func(*stubReturnRepo, *ReturnInput) {},
			want:      domain.ErrInvalidInput,
		},
		{
			name:      "invalid receipt id",
			receiptID: "not-a-uuid",
			setup:     func(*stubReturnRepo, *ReturnInput) {},
			want:      domain.ErrInvalidInput,
		},
		{
			name:      "receipt not found",
			receiptID: testReceiptID,
			setup: func(repo *stubReturnRepo, _ *ReturnInput) {
				repo.prepareErr = domain.ErrNotFound
			},
			want: domain.ErrNotFound,
		},
		{
			name:      "receipt not posted",
			receiptID: testReceiptID,
			setup: func(repo *stubReturnRepo, _ *ReturnInput) {
				repo.prepareErr = domain.ErrInvalidStatus
			},
			want: domain.ErrInvalidStatus,
		},
		{
			name:      "return date before receipt date",
			receiptID: testReceiptID,
			setup: func(repo *stubReturnRepo, _ *ReturnInput) {
				repo.prepareErr = domain.ErrInvalidInput
			},
			want: domain.ErrInvalidInput,
		},
		{
			name:      "prepare error is propagated",
			receiptID: testReceiptID,
			setup: func(repo *stubReturnRepo, _ *ReturnInput) {
				repo.prepareErr = lookupErr
			},
			want: lookupErr,
		},
		{
			name:      "empty lines",
			receiptID: testReceiptID,
			setup: func(_ *stubReturnRepo, input *ReturnInput) {
				input.Lines = nil
			},
			want: domain.ErrInvalidInput,
		},
		{
			name:      "unknown receipt line",
			receiptID: testReceiptID,
			setup: func(_ *stubReturnRepo, input *ReturnInput) {
				input.Lines = []domain.ReturnLineInput{
					{ReceiptLineID: "missing", Quantity: purchaseDec("1")},
				}
			},
			want: domain.ErrReceiptLineNotFound,
		},
		{
			name:      "over return",
			receiptID: testReceiptID,
			setup: func(_ *stubReturnRepo, input *ReturnInput) {
				input.Lines = []domain.ReturnLineInput{
					{ReceiptLineID: testReceiptLineID1, Quantity: purchaseDec("11")},
				}
			},
			want: domain.ErrOverReturn,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &stubReturnRepo{receipt: testReturnReceipt()}
			input := testReturnInput()
			tt.setup(repo, &input)
			service := NewReturnService(repo, &stubCodes{})

			draft, err := service.PrepareReturnApproval(purchaseTestContext("user-1", "self"), tt.receiptID, input)
			if draft != nil {
				t.Fatalf("PrepareReturnApproval() draft = %+v, want nil", draft)
			}
			if !errors.Is(err, tt.want) {
				t.Fatalf("PrepareReturnApproval() error = %v, want %v", err, tt.want)
			}
			if repo.createCalls != 0 {
				t.Fatalf("returns.Create() calls = %d, want 0", repo.createCalls)
			}
		})
	}
}

func TestCreateForApprovalMarksIntent(t *testing.T) {
	repo := &stubReturnRepo{}
	codes := &stubCodes{values: map[string]string{
		"purchase_return":     "RT-1",
		"finance_credit_note": "CN-1",
		"gl_voucher":          "V-1",
	}}
	service := NewReturnService(repo, codes)
	ctx := purchaseTestContext("user-1", "self")

	item, err := service.CreateForApproval(ctx, testReceiptID, testReturnInput(), "intent-1")
	if err != nil {
		t.Fatalf("CreateForApproval() error = %v", err)
	}
	if repo.createCalls != 1 {
		t.Fatalf("returns.Create() calls = %d, want 1", repo.createCalls)
	}
	params := repo.lastCreateParams
	if params.ApprovalRequestID != "intent-1" {
		t.Fatalf("params.ApprovalRequestID = %q, want intent-1", params.ApprovalRequestID)
	}
	if params.ReceiptID != testReceiptID || params.ReturnDate.Format("2006-01-02") != testReceiptDateStr ||
		params.Reason != "damaged goods" || params.Remark != "handle with care" {
		t.Fatalf("params = %+v", params)
	}
	if params.ReturnCode != "RT-1" || params.CreditNoteCode != "CN-1" || params.VoucherCode != "V-1" {
		t.Fatalf("params codes = %q/%q/%q", params.ReturnCode, params.CreditNoteCode, params.VoucherCode)
	}
	if len(params.Lines) != 2 || params.Lines[0].ReceiptLineID != testReceiptLineID1 ||
		params.Lines[1].ReceiptLineID != testReceiptLineID2 {
		t.Fatalf("params lines = %+v", params.Lines)
	}
	if repo.lastCreateTenant != testTenantID || repo.lastCreateUserID != "user-1" {
		t.Fatalf("returns.Create() tenant/user = %q/%q", repo.lastCreateTenant, repo.lastCreateUserID)
	}
	if repo.lastCreateFilter.DataScope != "self" || repo.lastCreateFilter.UserID != "user-1" {
		t.Fatalf("returns.Create() filter = %+v, want self/user-1", repo.lastCreateFilter)
	}
	if len(codes.calls) != 3 || codes.calls[0] != "purchase_return" ||
		codes.calls[1] != "finance_credit_note" || codes.calls[2] != "gl_voucher" {
		t.Fatalf("code calls = %v", codes.calls)
	}
	if item == nil || item.ReceiptID != testReceiptID {
		t.Fatalf("returned item = %+v", item)
	}
}

func TestCreateLegacyPathLeavesApprovalRequestIDEmpty(t *testing.T) {
	repo := &stubReturnRepo{}
	service := NewReturnService(repo, &stubCodes{})

	if _, err := service.Create(purchaseTestContext("user-1", "self"), testReceiptID, testReturnInput()); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if repo.lastCreateParams.ApprovalRequestID != "" {
		t.Fatalf("params.ApprovalRequestID = %q, want empty for legacy create", repo.lastCreateParams.ApprovalRequestID)
	}
}
