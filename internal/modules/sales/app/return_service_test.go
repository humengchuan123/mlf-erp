package app

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/modules/sales/domain"
)

func TestPrepareReturnApproval(t *testing.T) {
	repo := &stubReturnRepo{source: testReturnSource()}
	codes := &stubCodes{}
	service := NewReturnService(repo, codes)
	ctx := salesTestContext("user-1", "self")

	draft, err := service.PrepareReturnApproval(ctx, " "+testShipmentID+" ", testReturnInput())
	if err != nil {
		t.Fatalf("PrepareReturnApproval() error = %v", err)
	}
	if repo.prepareCalls != 1 || repo.lastPrepareTenant != testTenantID ||
		repo.lastPrepareShipmentID != testShipmentID {
		t.Fatalf("Prepare() calls=%d tenant=%q shipment=%q, want 1/tenant-1/%s",
			repo.prepareCalls, repo.lastPrepareTenant, repo.lastPrepareShipmentID, testShipmentID)
	}
	if repo.lastPrepareFilter.DataScope != "self" || repo.lastPrepareFilter.UserID != "user-1" {
		t.Fatalf("Prepare() filter = %+v", repo.lastPrepareFilter)
	}
	if repo.createCalls != 0 || len(codes.calls) != 0 {
		t.Fatalf("prepare wrote: createCalls=%d codeCalls=%v", repo.createCalls, codes.calls)
	}
	if draft.OrgID != testOrgID || draft.SourceID != testShipmentID ||
		draft.DocumentCode != "SH-001" || draft.Currency != "USD" || draft.Reason != "damaged goods" {
		t.Fatalf("draft identity = %+v", draft)
	}
	assertDecimalEqual(t, "requested amount", draft.RequestedAmount, salesDec("476"))
	assertDecimalEqual(t, "requested base amount", draft.RequestedBaseAmount, salesDec("3427.2"))

	var payload returnApprovalPayload
	if err := json.Unmarshal(draft.Payload, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if payload.ShipmentID != testShipmentID || payload.ReturnDate != testShipmentDateString ||
		payload.Reason != "damaged goods" || payload.Remark != "handle with care" {
		t.Fatalf("payload = %+v", payload)
	}
	if len(payload.Lines) != 2 {
		t.Fatalf("payload lines = %d, want 2", len(payload.Lines))
	}
	if payload.Lines[0].ShipmentLineID != testShipmentLineID1 || payload.Lines[0].Quantity != "2" ||
		payload.Lines[1].ShipmentLineID != testShipmentLineID2 || payload.Lines[1].Quantity != "5" {
		t.Fatalf("payload lines = %+v", payload.Lines)
	}
}

func TestPrepareReturnApprovalDefaultDate(t *testing.T) {
	t.Run("zero return date resolves to today", func(t *testing.T) {
		source := testReturnSource()
		source.Shipment.ShipmentDate = time.Now().AddDate(0, 0, -1)
		repo := &stubReturnRepo{source: source}
		service := NewReturnService(repo, &stubCodes{})
		input := testReturnInput()
		input.ReturnDate = time.Time{}

		draft, err := service.PrepareReturnApproval(salesTestContext("user-1", "self"), testShipmentID, input)
		if err != nil {
			t.Fatalf("PrepareReturnApproval() error = %v", err)
		}
		today := time.Now().Format("2006-01-02")
		var payload returnApprovalPayload
		if err := json.Unmarshal(draft.Payload, &payload); err != nil {
			t.Fatalf("unmarshal payload: %v", err)
		}
		if payload.ReturnDate != today {
			t.Fatalf("payload return_date = %q, want %q", payload.ReturnDate, today)
		}
	})

	t.Run("defaulted date before shipment date is invalid", func(t *testing.T) {
		source := testReturnSource()
		source.Shipment.ShipmentDate = time.Now().AddDate(0, 0, 1)
		repo := &stubReturnRepo{source: source}
		service := NewReturnService(repo, &stubCodes{})
		input := testReturnInput()
		input.ReturnDate = time.Time{}

		if _, err := service.PrepareReturnApproval(salesTestContext("user-1", "self"), testShipmentID, input); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("PrepareReturnApproval() error = %v, want ErrInvalidInput", err)
		}
	})
}

func TestPrepareReturnApprovalPreservesSerials(t *testing.T) {
	repo := &stubReturnRepo{source: testReturnSource()}
	service := NewReturnService(repo, &stubCodes{})
	input := testReturnInput()
	input.Lines = []domain.ReturnLineInput{
		{ShipmentLineID: testShipmentLineID1, Quantity: salesDec("2"), Serials: []string{" SN-1 ", "SN-2"}},
		{ShipmentLineID: testShipmentLineID2, Quantity: salesDec("1")},
	}

	draft, err := service.PrepareReturnApproval(salesTestContext("user-1", "self"), testShipmentID, input)
	if err != nil {
		t.Fatalf("PrepareReturnApproval() error = %v", err)
	}
	var payload returnApprovalPayload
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

	shipmentID, decoded, err := decodeReturnApprovalPayload(draft.Payload)
	if err != nil || shipmentID != testShipmentID {
		t.Fatalf("decodeReturnApprovalPayload() = %q, %v", shipmentID, err)
	}
	if got := decoded.Lines[0].Serials; len(got) != 2 || got[0] != "SN-1" || got[1] != "SN-2" {
		t.Fatalf("decoded serials = %v", got)
	}
	_, legacy, err := decodeReturnApprovalPayload([]byte(`{"shipment_id":"` + testShipmentID + `","return_date":"2026-12-20","lines":[{"shipment_line_id":"shipment-line-1","quantity":"1"}]}`))
	if err != nil {
		t.Fatalf("decode legacy payload: %v", err)
	}
	if len(legacy.Lines[0].Serials) != 0 {
		t.Fatalf("legacy decoded serials = %v", legacy.Lines[0].Serials)
	}
}

func TestPrepareReturnApprovalErrors(t *testing.T) {
	lookupErr := errors.New("shipment lookup failed")
	tests := []struct {
		name         string
		shipmentID   string
		setup        func(repo *stubReturnRepo, source *domain.ReturnSource, input *ReturnInput)
		want         error
		wantPrepareN int
	}{
		{
			name:       "blank shipment id",
			shipmentID: " ",
			want:       domain.ErrInvalidInput,
		},
		{
			name:       "non-uuid shipment id",
			shipmentID: "not-a-uuid",
			want:       domain.ErrInvalidInput,
		},
		{
			name: "repository error",
			setup: func(repo *stubReturnRepo, _ *domain.ReturnSource, _ *ReturnInput) {
				repo.prepareErr = lookupErr
			},
			want:         lookupErr,
			wantPrepareN: 1,
		},
		{
			name: "shipment not found",
			setup: func(repo *stubReturnRepo, _ *domain.ReturnSource, _ *ReturnInput) {
				repo.source = nil
			},
			want:         domain.ErrNotFound,
			wantPrepareN: 1,
		},
		{
			name: "shipment not posted",
			setup: func(_ *stubReturnRepo, source *domain.ReturnSource, _ *ReturnInput) {
				source.Shipment.Status = "draft"
			},
			want:         domain.ErrInvalidStatus,
			wantPrepareN: 1,
		},
		{
			name: "return date before shipment date",
			setup: func(_ *stubReturnRepo, _ *domain.ReturnSource, input *ReturnInput) {
				input.ReturnDate = time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
			},
			want:         domain.ErrInvalidInput,
			wantPrepareN: 1,
		},
		{
			name: "empty lines",
			setup: func(_ *stubReturnRepo, _ *domain.ReturnSource, input *ReturnInput) {
				input.Lines = nil
			},
			want:         domain.ErrInvalidInput,
			wantPrepareN: 1,
		},
		{
			name: "unknown shipment line",
			setup: func(_ *stubReturnRepo, _ *domain.ReturnSource, input *ReturnInput) {
				input.Lines = []domain.ReturnLineInput{{ShipmentLineID: "shipment-line-x", Quantity: salesDec("1")}}
			},
			want:         domain.ErrShipmentLineNotFound,
			wantPrepareN: 1,
		},
		{
			name: "quantity exceeds remaining",
			setup: func(_ *stubReturnRepo, _ *domain.ReturnSource, input *ReturnInput) {
				input.Lines = []domain.ReturnLineInput{{ShipmentLineID: testShipmentLineID1, Quantity: salesDec("11")}}
			},
			want:         domain.ErrOverReturn,
			wantPrepareN: 1,
		},
		{
			name: "previously returned quantity leaves too little",
			setup: func(_ *stubReturnRepo, source *domain.ReturnSource, input *ReturnInput) {
				source.Shipment.Lines[0].ReturnedQty = salesDec("8")
				input.Lines = []domain.ReturnLineInput{{ShipmentLineID: testShipmentLineID1, Quantity: salesDec("3")}}
			},
			want:         domain.ErrOverReturn,
			wantPrepareN: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source := testReturnSource()
			repo := &stubReturnRepo{source: source}
			codes := &stubCodes{}
			input := testReturnInput()
			if tt.setup != nil {
				tt.setup(repo, source, &input)
			}
			shipmentID := tt.shipmentID
			if shipmentID == "" {
				shipmentID = testShipmentID
			}
			service := NewReturnService(repo, codes)

			draft, err := service.PrepareReturnApproval(salesTestContext("user-1", "self"), shipmentID, input)
			if draft != nil {
				t.Fatalf("PrepareReturnApproval() draft = %+v, want nil", draft)
			}
			if !errors.Is(err, tt.want) {
				t.Fatalf("PrepareReturnApproval() error = %v, want %v", err, tt.want)
			}
			if repo.prepareCalls != tt.wantPrepareN {
				t.Fatalf("Prepare() calls = %d, want %d", repo.prepareCalls, tt.wantPrepareN)
			}
			if repo.createCalls != 0 || len(codes.calls) != 0 {
				t.Fatalf("prepare wrote: createCalls=%d codeCalls=%v", repo.createCalls, codes.calls)
			}
		})
	}
}

func TestCreateForApprovalMarksIntent(t *testing.T) {
	repo := &stubReturnRepo{}
	codes := &stubCodes{values: map[string]string{
		"sales_return":        "SR-1",
		"finance_credit_note": "CN-1",
		"gl_voucher":          "V-1",
	}}
	service := NewReturnService(repo, codes)
	ctx := salesTestContext("user-1", "self")
	input := testReturnInput()

	item, err := service.CreateForApproval(ctx, " "+testShipmentID+" ", input, "intent-9")
	if err != nil {
		t.Fatalf("CreateForApproval() error = %v", err)
	}
	if item == nil || item.Code != "SR-1" {
		t.Fatalf("CreateForApproval() item = %+v", item)
	}
	if repo.createCalls != 1 || repo.prepareCalls != 0 {
		t.Fatalf("repo calls: create=%d prepare=%d, want 1/0", repo.createCalls, repo.prepareCalls)
	}
	if repo.lastCreateTenant != testTenantID || repo.lastCreateUserID != "user-1" {
		t.Fatalf("Create() tenant=%q user=%q", repo.lastCreateTenant, repo.lastCreateUserID)
	}
	if repo.lastCreateFilter.DataScope != "self" || repo.lastCreateFilter.UserID != "user-1" {
		t.Fatalf("Create() filter = %+v", repo.lastCreateFilter)
	}
	params := repo.lastCreateParams
	if params.ApprovalRequestID != "intent-9" || params.ShipmentID != testShipmentID {
		t.Fatalf("params approval=%q shipment=%q", params.ApprovalRequestID, params.ShipmentID)
	}
	if params.ReturnCode != "SR-1" || params.CreditNoteCode != "CN-1" || params.VoucherCode != "V-1" {
		t.Fatalf("params codes = %q/%q/%q", params.ReturnCode, params.CreditNoteCode, params.VoucherCode)
	}
	if !params.ReturnDate.Equal(salesTestDate()) || params.Reason != "damaged goods" || params.Remark != "handle with care" {
		t.Fatalf("params = %+v", params)
	}
	if len(params.Lines) != 2 ||
		params.Lines[0].ShipmentLineID != testShipmentLineID1 || params.Lines[0].Quantity.String() != "2" ||
		params.Lines[1].ShipmentLineID != testShipmentLineID2 || params.Lines[1].Quantity.String() != "5" {
		t.Fatalf("params lines = %+v", params.Lines)
	}
	if len(codes.calls) != 3 || codes.calls[0] != "sales_return" ||
		codes.calls[1] != "finance_credit_note" || codes.calls[2] != "gl_voucher" {
		t.Fatalf("code calls = %v", codes.calls)
	}
}

func TestCreateLegacyPathLeavesApprovalRequestIDEmpty(t *testing.T) {
	repo := &stubReturnRepo{}
	service := NewReturnService(repo, &stubCodes{})

	if _, err := service.Create(salesTestContext("user-1", "self"), testShipmentID, testReturnInput()); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if repo.lastCreateParams.ApprovalRequestID != "" {
		t.Fatalf("ApprovalRequestID = %q, want empty for legacy create", repo.lastCreateParams.ApprovalRequestID)
	}
	if repo.lastCreateParams.Reason != "damaged goods" || repo.lastCreateParams.Remark != "handle with care" {
		t.Fatalf("params reason/remark = %q/%q", repo.lastCreateParams.Reason, repo.lastCreateParams.Remark)
	}
}
