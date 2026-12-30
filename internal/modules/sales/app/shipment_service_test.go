package app

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/modules/sales/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/fx"
	"github.com/shopspring/decimal"
)

func TestPrepareShipmentApproval(t *testing.T) {
	repo := &stubOrderRepo{order: testOrder()}
	rates := &stubRates{rate: salesDec("7.2")}
	codes := &stubCodes{}
	service := NewShipmentService(repo, codes, rates)
	ctx := salesTestContext("user-1", "self")

	draft, err := service.PrepareShipmentApproval(ctx, "order-1", testShipInput())
	if err != nil {
		t.Fatalf("PrepareShipmentApproval() error = %v", err)
	}
	if repo.getCalls != 1 || repo.lastGetTenant != testTenantID || repo.lastGetID != "order-1" {
		t.Fatalf("orders.Get() calls=%d tenant=%q id=%q, want 1/tenant-1/order-1",
			repo.getCalls, repo.lastGetTenant, repo.lastGetID)
	}
	if repo.lastGetFilter.DataScope != "self" || repo.lastGetFilter.UserID != "user-1" {
		t.Fatalf("orders.Get() filter = %+v, want self/user-1", repo.lastGetFilter)
	}
	if repo.shipCalls != 0 || len(codes.calls) != 0 {
		t.Fatalf("prepare wrote: shipCalls=%d codeCalls=%v", repo.shipCalls, codes.calls)
	}
	if draft.OrgID != testOrgID || draft.SourceID != "order-1" ||
		draft.DocumentCode != "SO-001" || draft.Currency != "USD" || draft.Reason != "" {
		t.Fatalf("draft identity = %+v", draft)
	}
	assertDecimalEqual(t, "requested amount", draft.RequestedAmount, salesDec("359"))
	assertDecimalEqual(t, "requested base amount", draft.RequestedBaseAmount, salesDec("2584.8"))
	if rates.calls != 1 || rates.lastTenant != testTenantID || rates.lastCurrency != "USD" ||
		rates.lastDate.Format("2006-01-02") != "2026-12-20" {
		t.Fatalf("rates.Latest() calls=%d tenant=%q currency=%q date=%s",
			rates.calls, rates.lastTenant, rates.lastCurrency, rates.lastDate)
	}

	var payload shipmentApprovalPayload
	if err := json.Unmarshal(draft.Payload, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if payload.OrderID != "order-1" || payload.ShipmentDate != testShipmentDateString ||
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

func TestPrepareShipmentApprovalResolvedExchangeRateAndBaseCurrency(t *testing.T) {
	t.Run("explicit exchange rate is preserved", func(t *testing.T) {
		repo := &stubOrderRepo{order: testOrder()}
		rates := &stubRates{err: fx.ErrRateNotFound}
		service := NewShipmentService(repo, &stubCodes{}, rates)
		input := testShipInput()
		input.ExchangeRate = salesDec("8.5")

		draft, err := service.PrepareShipmentApproval(salesTestContext("user-1", "self"), "order-1", input)
		if err != nil {
			t.Fatalf("PrepareShipmentApproval() error = %v", err)
		}
		if rates.calls != 0 {
			t.Fatalf("rates.Latest() calls = %d, want 0 with explicit override", rates.calls)
		}
		var payload shipmentApprovalPayload
		if err := json.Unmarshal(draft.Payload, &payload); err != nil {
			t.Fatalf("unmarshal payload: %v", err)
		}
		if payload.ExchangeRate != "8.5" {
			t.Fatalf("payload exchange_rate = %q, want 8.5", payload.ExchangeRate)
		}
		assertDecimalEqual(t, "requested base amount", draft.RequestedBaseAmount, salesDec("3051.5"))
	})

	t.Run("base currency resolves to one without rate lookup", func(t *testing.T) {
		order := testOrder()
		order.Currency = "CNY"
		repo := &stubOrderRepo{order: order}
		rates := &stubRates{err: fx.ErrRateNotFound}
		service := NewShipmentService(repo, &stubCodes{}, rates)

		draft, err := service.PrepareShipmentApproval(salesTestContext("user-1", "self"), "order-1", testShipInput())
		if err != nil {
			t.Fatalf("PrepareShipmentApproval() error = %v", err)
		}
		if rates.calls != 0 {
			t.Fatalf("rates.Latest() calls = %d, want 0 for base currency", rates.calls)
		}
		var payload shipmentApprovalPayload
		if err := json.Unmarshal(draft.Payload, &payload); err != nil {
			t.Fatalf("unmarshal payload: %v", err)
		}
		if payload.ExchangeRate != "1" {
			t.Fatalf("payload exchange_rate = %q, want 1", payload.ExchangeRate)
		}
		assertDecimalEqual(t, "requested amount", draft.RequestedAmount, salesDec("359"))
		assertDecimalEqual(t, "requested base amount", draft.RequestedBaseAmount, salesDec("359"))
	})

	t.Run("zero shipment date defaults to today", func(t *testing.T) {
		repo := &stubOrderRepo{order: testOrder()}
		rates := &stubRates{rate: salesDec("7.2")}
		service := NewShipmentService(repo, &stubCodes{}, rates)
		input := testShipInput()
		input.ShipmentDate = time.Time{}

		draft, err := service.PrepareShipmentApproval(salesTestContext("user-1", "self"), "order-1", input)
		if err != nil {
			t.Fatalf("PrepareShipmentApproval() error = %v", err)
		}
		today := time.Now().Format("2006-01-02")
		if rates.lastDate.Format("2006-01-02") != today {
			t.Fatalf("rate date = %s, want %s", rates.lastDate.Format("2006-01-02"), today)
		}
		var payload shipmentApprovalPayload
		if err := json.Unmarshal(draft.Payload, &payload); err != nil {
			t.Fatalf("unmarshal payload: %v", err)
		}
		if payload.ShipmentDate != today {
			t.Fatalf("payload shipment_date = %q, want %q", payload.ShipmentDate, today)
		}
	})
}

func TestPrepareShipmentApprovalPreservesSerials(t *testing.T) {
	repo := &stubOrderRepo{order: testOrder()}
	rates := &stubRates{rate: salesDec("7.2")}
	service := NewShipmentService(repo, &stubCodes{}, rates)
	input := testShipInput()
	input.Lines = []ShipLineInput{
		{OrderLineID: "line-1", Quantity: salesDec("2"), Serials: []string{" SN-1 ", "SN-2"}},
		{OrderLineID: "line-2", Quantity: salesDec("1")},
	}

	draft, err := service.PrepareShipmentApproval(salesTestContext("user-1", "self"), "order-1", input)
	if err != nil {
		t.Fatalf("PrepareShipmentApproval() error = %v", err)
	}
	var payload shipmentApprovalPayload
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

	orderID, decoded, err := decodeShipmentApprovalPayload(draft.Payload)
	if err != nil || orderID != "order-1" {
		t.Fatalf("decodeShipmentApprovalPayload() = %q, %v", orderID, err)
	}
	if got := decoded.Lines[0].Serials; len(got) != 2 || got[0] != "SN-1" || got[1] != "SN-2" {
		t.Fatalf("decoded serials = %v", got)
	}
	_, legacy, err := decodeShipmentApprovalPayload([]byte(`{"order_id":"order-1","shipment_date":"2026-12-20","lines":[{"order_line_id":"line-1","quantity":"1"}]}`))
	if err != nil {
		t.Fatalf("decode legacy payload: %v", err)
	}
	if len(legacy.Lines[0].Serials) != 0 {
		t.Fatalf("legacy decoded serials = %v", legacy.Lines[0].Serials)
	}
}

func TestPrepareShipmentApprovalErrors(t *testing.T) {
	lookupErr := errors.New("order lookup failed")
	tests := []struct {
		name  string
		setup func(repo *stubOrderRepo, rates *stubRates, input *ShipInput)
		want  error
	}{
		{
			name: "order lookup error",
			setup: func(repo *stubOrderRepo, _ *stubRates, _ *ShipInput) {
				repo.getErr = lookupErr
			},
			want: lookupErr,
		},
		{
			name: "invalid order status",
			setup: func(repo *stubOrderRepo, _ *stubRates, _ *ShipInput) {
				repo.order.Status = domain.StatusDraft
			},
			want: domain.ErrInvalidStatus,
		},
		{
			name: "empty lines",
			setup: func(_ *stubOrderRepo, _ *stubRates, input *ShipInput) {
				input.Lines = nil
			},
			want: domain.ErrInvalidInput,
		},
		{
			name: "non-positive quantity",
			setup: func(_ *stubOrderRepo, _ *stubRates, input *ShipInput) {
				input.Lines = []ShipLineInput{{OrderLineID: "line-1", Quantity: decimal.Zero}}
			},
			want: domain.ErrInvalidInput,
		},
		{
			name: "unknown order line",
			setup: func(_ *stubOrderRepo, _ *stubRates, input *ShipInput) {
				input.Lines = []ShipLineInput{{OrderLineID: "line-x", Quantity: salesDec("1")}}
			},
			want: domain.ErrInvalidInput,
		},
		{
			name: "quantity exceeds remaining",
			setup: func(_ *stubOrderRepo, _ *stubRates, input *ShipInput) {
				input.Lines = []ShipLineInput{{OrderLineID: "line-1", Quantity: salesDec("9")}}
			},
			want: domain.ErrOverShipment,
		},
		{
			name: "aggregated quantity exceeds remaining",
			setup: func(_ *stubOrderRepo, _ *stubRates, input *ShipInput) {
				input.Lines = []ShipLineInput{
					{OrderLineID: "line-1", Quantity: salesDec("5")},
					{OrderLineID: "line-1", Quantity: salesDec("4")},
				}
			},
			want: domain.ErrOverShipment,
		},
		{
			name: "missing exchange rate",
			setup: func(_ *stubOrderRepo, rates *stubRates, _ *ShipInput) {
				rates.err = fx.ErrRateNotFound
			},
			want: fx.ErrRateNotFound,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &stubOrderRepo{order: testOrder()}
			rates := &stubRates{rate: salesDec("7.2")}
			input := testShipInput()
			tt.setup(repo, rates, &input)
			service := NewShipmentService(repo, &stubCodes{}, rates)

			draft, err := service.PrepareShipmentApproval(salesTestContext("user-1", "self"), "order-1", input)
			if draft != nil {
				t.Fatalf("PrepareShipmentApproval() draft = %+v, want nil", draft)
			}
			if !errors.Is(err, tt.want) {
				t.Fatalf("PrepareShipmentApproval() error = %v, want %v", err, tt.want)
			}
			if repo.shipCalls != 0 {
				t.Fatalf("orders.Ship() calls = %d, want 0", repo.shipCalls)
			}
		})
	}
}

func TestShipForApprovalMarksIntent(t *testing.T) {
	repo := &stubOrderRepo{order: testOrder()}
	rates := &stubRates{rate: salesDec("7.2")}
	codes := &stubCodes{values: map[string]string{
		"sales_shipment":   "SH-1",
		"sales_receivable": "AR-1",
		"gl_voucher":       "V-1",
	}}
	service := NewShipmentService(repo, codes, rates)
	ctx := salesTestContext("user-1", "self")

	shipment, err := service.ShipForApproval(ctx, "order-1", testShipInput(), "intent-1")
	if err != nil {
		t.Fatalf("ShipForApproval() error = %v", err)
	}
	if repo.shipCalls != 1 || repo.lastShipment != shipment {
		t.Fatalf("orders.Ship() calls=%d shipment=%p, want 1/%p", repo.shipCalls, repo.lastShipment, shipment)
	}
	if shipment.ApprovalRequestID != "intent-1" {
		t.Fatalf("shipment.ApprovalRequestID = %q, want intent-1", shipment.ApprovalRequestID)
	}
	if shipment.TenantID != testTenantID || shipment.OrgID != testOrgID ||
		shipment.OrderID != "order-1" || shipment.OrderCode != "SO-001" ||
		shipment.CreatedBy != "user-1" || shipment.Status != "posted" {
		t.Fatalf("shipment identity = %+v", shipment)
	}
	if shipment.Code != "SH-1" || shipment.InvoiceCode != "AR-1" || shipment.VoucherCode != "V-1" {
		t.Fatalf("shipment codes = %q/%q/%q", shipment.Code, shipment.InvoiceCode, shipment.VoucherCode)
	}
	if shipment.ShipmentDate.Format("2006-01-02") != testShipmentDateString ||
		shipment.InvoiceDueDate.Format("2006-01-02") != "2027-01-19" {
		t.Fatalf("shipment dates = %s / %s",
			shipment.ShipmentDate.Format("2006-01-02"), shipment.InvoiceDueDate.Format("2006-01-02"))
	}
	assertDecimalEqual(t, "exchange rate", shipment.ExchangeRate, salesDec("7.2"))
	assertDecimalEqual(t, "net amount", shipment.NetAmount, salesDec("320"))
	assertDecimalEqual(t, "tax amount", shipment.TaxAmount, salesDec("39"))
	assertDecimalEqual(t, "gross amount", shipment.GrossAmount, salesDec("359"))
	assertDecimalEqual(t, "base net amount", shipment.BaseNetAmount, salesDec("2304"))
	assertDecimalEqual(t, "base tax amount", shipment.BaseTaxAmount, salesDec("280.8"))
	assertDecimalEqual(t, "base total amount", shipment.BaseTotalAmount, salesDec("2584.8"))
	if shipment.Remark != "handle with care" {
		t.Fatalf("shipment.Remark = %q, want handle with care", shipment.Remark)
	}
	if len(shipment.Lines) != 2 {
		t.Fatalf("shipment lines = %d, want 2", len(shipment.Lines))
	}
	if shipment.Lines[0].OrderLineID != "line-1" || shipment.Lines[0].Quantity.String() != "3" ||
		shipment.Lines[1].OrderLineID != "line-2" || shipment.Lines[1].Quantity.String() != "1" {
		t.Fatalf("shipment lines = %+v", shipment.Lines)
	}
	for _, line := range shipment.Lines {
		if line.ID == "" || line.ShipmentID != shipment.ID {
			t.Fatalf("shipment line identifiers = id %q shipment %q", line.ID, line.ShipmentID)
		}
	}
	if len(codes.calls) != 3 || codes.calls[0] != "sales_shipment" ||
		codes.calls[1] != "sales_receivable" || codes.calls[2] != "gl_voucher" {
		t.Fatalf("code calls = %v", codes.calls)
	}
	if repo.lastShipFilter.DataScope != "self" || repo.lastShipFilter.UserID != "user-1" {
		t.Fatalf("orders.Ship() filter = %+v", repo.lastShipFilter)
	}
}

func TestShipLegacyPathLeavesApprovalRequestIDEmpty(t *testing.T) {
	repo := &stubOrderRepo{order: testOrder()}
	rates := &stubRates{rate: salesDec("7.2")}
	service := NewShipmentService(repo, &stubCodes{}, rates)

	shipment, err := service.Ship(salesTestContext("user-1", "self"), "order-1", testShipInput())
	if err != nil {
		t.Fatalf("Ship() error = %v", err)
	}
	if shipment.ApprovalRequestID != "" {
		t.Fatalf("shipment.ApprovalRequestID = %q, want empty for legacy ship", shipment.ApprovalRequestID)
	}
}
