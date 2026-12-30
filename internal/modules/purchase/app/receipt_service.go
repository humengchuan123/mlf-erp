package app

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mlf-erp/mlf-erp/internal/modules/purchase/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/fx"
	"github.com/mlf-erp/mlf-erp/internal/platform/lottrack"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/mlf-erp/mlf-erp/internal/platform/taxcalc"
	"github.com/shopspring/decimal"
)

type ReceiptService struct {
	orders domain.OrderRepository
	codes  CodeGenerator
	rates  fx.RateReader
}

func NewReceiptService(orders domain.OrderRepository, codes CodeGenerator, rates fx.RateReader) *ReceiptService {
	return &ReceiptService{orders: orders, codes: codes, rates: rates}
}

type ReceiveLineInput struct {
	OrderLineID    string
	Quantity       decimal.Decimal
	BatchNo        string
	ProductionDate *time.Time
	ExpiryDate     *time.Time
	Serials        []string
}

type ReceiveInput struct {
	ReceiptDate  time.Time
	ExchangeRate decimal.Decimal
	Remark       string
	Lines        []ReceiveLineInput
}

type ReceiptApprovalDraft struct {
	OrgID               string
	SourceID            string
	DocumentCode        string
	Currency            string
	RequestedAmount     decimal.Decimal
	RequestedBaseAmount decimal.Decimal
	Reason              string
	Payload             []byte
}

type receiptApprovalPayload struct {
	OrderID      string                `json:"order_id"`
	ReceiptDate  string                `json:"receipt_date"`
	ExchangeRate string                `json:"exchange_rate"`
	Remark       string                `json:"remark"`
	Lines        []receiptApprovalLine `json:"lines"`
}

type receiptApprovalLine struct {
	OrderLineID    string   `json:"order_line_id"`
	Quantity       string   `json:"quantity"`
	BatchNo        string   `json:"batch_no,omitempty"`
	ProductionDate string   `json:"production_date,omitempty"`
	ExpiryDate     string   `json:"expiry_date,omitempty"`
	Serials        []string `json:"serials,omitempty"`
}

type requestedReceiptLine struct {
	quantity       decimal.Decimal
	batchNo        string
	productionDate *time.Time
	expiryDate     *time.Time
	serials        []string
}

type computedReceiptLine struct {
	orderLine       *domain.OrderLine
	quantity        decimal.Decimal
	amount          decimal.Decimal
	taxAmount       decimal.Decimal
	grossAmount     decimal.Decimal
	baseAmount      decimal.Decimal
	baseTaxAmount   decimal.Decimal
	baseGrossAmount decimal.Decimal
	batchNo         string
	productionDate  *time.Time
	expiryDate      *time.Time
	serials         []string
}

type receiptComputation struct {
	order          *domain.Order
	receiptDate    time.Time
	exchangeRate   decimal.Decimal
	remark         string
	lines          []computedReceiptLine
	netTotal       decimal.Decimal
	taxTotal       decimal.Decimal
	grossTotal     decimal.Decimal
	baseNetTotal   decimal.Decimal
	baseTaxTotal   decimal.Decimal
	baseGrossTotal decimal.Decimal
}

func (s *ReceiptService) computeReceipt(ctx context.Context, orderID string, input ReceiveInput) (*receiptComputation, error) {
	tenantID, _, _ := tenantActor(ctx)
	filter := scope.FromActor(ctx, tenantID)
	order, err := s.orders.Get(ctx, filter, tenantID, orderID)
	if err != nil {
		return nil, err
	}
	if !order.Status.CanReceive() {
		return nil, domain.ErrInvalidStatus
	}
	if len(input.Lines) == 0 {
		return nil, domain.ErrInvalidInput
	}

	lineByID := make(map[string]*domain.OrderLine, len(order.Lines))
	for _, line := range order.Lines {
		lineByID[line.ID] = line
	}

	requested := make(map[string]*requestedReceiptLine, len(input.Lines))
	for _, inputLine := range input.Lines {
		if !inputLine.Quantity.IsPositive() {
			return nil, domain.ErrInvalidInput
		}
		if _, ok := lineByID[inputLine.OrderLineID]; !ok {
			return nil, domain.ErrInvalidInput
		}
		entry, ok := requested[inputLine.OrderLineID]
		if !ok {
			entry = &requestedReceiptLine{}
			requested[inputLine.OrderLineID] = entry
		}
		batchNo := strings.TrimSpace(inputLine.BatchNo)
		if entry.batchNo != "" && batchNo != "" && entry.batchNo != batchNo {
			return nil, lottrack.ErrBatchInvalid
		}
		if entry.batchNo == "" {
			entry.batchNo = batchNo
		}
		merged, ok := mergeOptionalDate(entry.productionDate, inputLine.ProductionDate)
		if !ok {
			return nil, lottrack.ErrBatchInvalid
		}
		entry.productionDate = merged
		merged, ok = mergeOptionalDate(entry.expiryDate, inputLine.ExpiryDate)
		if !ok {
			return nil, lottrack.ErrBatchInvalid
		}
		entry.expiryDate = merged
		if len(inputLine.Serials) > 0 {
			entry.serials = append(entry.serials, inputLine.Serials...)
		}
		entry.quantity = entry.quantity.Add(inputLine.Quantity)
	}

	lineIDs := make([]string, 0, len(requested))
	for lineID := range requested {
		lineIDs = append(lineIDs, lineID)
	}
	sort.Strings(lineIDs)

	receiptDate := input.ReceiptDate
	if receiptDate.IsZero() {
		receiptDate = time.Now()
	}
	exchangeRate, err := fx.Resolve(ctx, s.rates, tenantID, order.Currency, receiptDate, input.ExchangeRate)
	if err != nil {
		return nil, err
	}

	comp := &receiptComputation{
		order:        order,
		receiptDate:  receiptDate,
		exchangeRate: exchangeRate,
		remark:       strings.TrimSpace(input.Remark),
		lines:        make([]computedReceiptLine, 0, len(lineIDs)),
	}
	for _, lineID := range lineIDs {
		requestedLine := requested[lineID]
		orderLine := lineByID[lineID]
		quantity := requestedLine.quantity
		if quantity.GreaterThan(orderLine.Remaining()) {
			return nil, domain.ErrOverReceive
		}
		result, err := taxcalc.Calculate(quantity, orderLine.UnitPrice, orderLine.TaxRate, order.PriceIncludesTax)
		if err != nil {
			return nil, domain.ErrInvalidInput
		}
		baseNet := result.Net.Mul(exchangeRate).Round(4)
		baseGross := result.Gross.Mul(exchangeRate).Round(4)
		baseTax := baseGross.Sub(baseNet).Round(4)
		comp.netTotal = comp.netTotal.Add(result.Net)
		comp.taxTotal = comp.taxTotal.Add(result.Tax)
		comp.grossTotal = comp.grossTotal.Add(result.Gross)
		comp.baseNetTotal = comp.baseNetTotal.Add(baseNet)
		comp.baseTaxTotal = comp.baseTaxTotal.Add(baseTax)
		comp.baseGrossTotal = comp.baseGrossTotal.Add(baseGross)
		comp.lines = append(comp.lines, computedReceiptLine{
			orderLine:       orderLine,
			quantity:        quantity,
			amount:          result.Net,
			taxAmount:       result.Tax,
			grossAmount:     result.Gross,
			baseAmount:      baseNet,
			baseTaxAmount:   baseTax,
			baseGrossAmount: baseGross,
			batchNo:         requestedLine.batchNo,
			productionDate:  requestedLine.productionDate,
			expiryDate:      requestedLine.expiryDate,
			serials:         append([]string(nil), requestedLine.serials...),
		})
	}
	return comp, nil
}

// mergeOptionalDate merges duplicate order-line inputs: both nil/empty is fine,
// one nil takes the other, and two non-nil dates must be the same calendar day.
func mergeOptionalDate(current, incoming *time.Time) (*time.Time, bool) {
	if incoming == nil || incoming.IsZero() {
		return current, true
	}
	if current == nil || current.IsZero() {
		return incoming, true
	}
	if current.Format("2006-01-02") != incoming.Format("2006-01-02") {
		return current, false
	}
	return current, true
}

func (s *ReceiptService) PrepareReceiptApproval(ctx context.Context, orderID string, input ReceiveInput) (*ReceiptApprovalDraft, error) {
	comp, err := s.computeReceipt(ctx, orderID, input)
	if err != nil {
		return nil, err
	}
	payloadLines := make([]receiptApprovalLine, 0, len(comp.lines))
	for _, line := range comp.lines {
		payloadLine := receiptApprovalLine{
			OrderLineID: line.orderLine.ID,
			Quantity:    line.quantity.String(),
			BatchNo:     line.batchNo,
		}
		if len(line.serials) > 0 {
			payloadLine.Serials = append([]string(nil), line.serials...)
		}
		if line.productionDate != nil && !line.productionDate.IsZero() {
			payloadLine.ProductionDate = line.productionDate.Format("2006-01-02")
		}
		if line.expiryDate != nil && !line.expiryDate.IsZero() {
			payloadLine.ExpiryDate = line.expiryDate.Format("2006-01-02")
		}
		payloadLines = append(payloadLines, payloadLine)
	}
	payload, err := json.Marshal(receiptApprovalPayload{
		OrderID:      comp.order.ID,
		ReceiptDate:  comp.receiptDate.Format("2006-01-02"),
		ExchangeRate: comp.exchangeRate.String(),
		Remark:       comp.remark,
		Lines:        payloadLines,
	})
	if err != nil {
		return nil, err
	}
	return &ReceiptApprovalDraft{
		OrgID:               comp.order.OrgID,
		SourceID:            comp.order.ID,
		DocumentCode:        comp.order.Code,
		Currency:            comp.order.Currency,
		RequestedAmount:     comp.grossTotal.Round(4),
		RequestedBaseAmount: comp.baseGrossTotal.Round(4),
		Reason:              "",
		Payload:             payload,
	}, nil
}

func (s *ReceiptService) Receive(ctx context.Context, orderID string, input ReceiveInput) (*domain.Receipt, error) {
	return s.receive(ctx, orderID, input, "")
}

func (s *ReceiptService) ReceiveForApproval(ctx context.Context, orderID string, input ReceiveInput, intentID string) (*domain.Receipt, error) {
	return s.receive(ctx, orderID, input, intentID)
}

func (s *ReceiptService) receive(
	ctx context.Context,
	orderID string,
	input ReceiveInput,
	approvalRequestID string,
) (*domain.Receipt, error) {
	tenantID, _, userID := tenantActor(ctx)
	comp, err := s.computeReceipt(ctx, orderID, input)
	if err != nil {
		return nil, err
	}
	order := comp.order

	receiptID := uuid.NewString()
	receiptLines := make([]*domain.ReceiptLine, 0, len(comp.lines))
	for _, line := range comp.lines {
		receiptLines = append(receiptLines, &domain.ReceiptLine{
			ID:              uuid.NewString(),
			TenantID:        tenantID,
			ReceiptID:       receiptID,
			OrderLineID:     line.orderLine.ID,
			MaterialID:      line.orderLine.MaterialID,
			MaterialName:    line.orderLine.MaterialName,
			Quantity:        line.quantity,
			UnitPrice:       line.orderLine.UnitPrice,
			TaxRateID:       line.orderLine.TaxRateID,
			TaxRate:         line.orderLine.TaxRate,
			Amount:          line.amount,
			TaxAmount:       line.taxAmount,
			GrossAmount:     line.grossAmount,
			BaseAmount:      line.baseAmount,
			BaseTaxAmount:   line.baseTaxAmount,
			BaseGrossAmount: line.baseGrossAmount,
			BatchNo:         line.batchNo,
			ProductionDate:  line.productionDate,
			ExpiryDate:      line.expiryDate,
			Serials:         append([]string(nil), line.serials...),
		})
	}

	code, err := s.codes.Next(ctx, tenantID, "purchase_receipt")
	if err != nil {
		return nil, err
	}
	payableCode, err := s.codes.Next(ctx, tenantID, "purchase_payable")
	if err != nil {
		return nil, err
	}
	voucherCode, err := s.codes.Next(ctx, tenantID, "gl_voucher")
	if err != nil {
		return nil, err
	}
	receipt := &domain.Receipt{
		ID:                receiptID,
		TenantID:          tenantID,
		OrgID:             order.OrgID,
		Code:              code,
		OrderID:           order.ID,
		OrderCode:         order.Code,
		Currency:          order.Currency,
		SupplierName:      order.SupplierName,
		WarehouseID:       order.WarehouseID,
		WarehouseName:     order.WarehouseName,
		ReceiptDate:       comp.receiptDate,
		Status:            "posted",
		PriceIncludesTax:  order.PriceIncludesTax,
		ExchangeRate:      comp.exchangeRate,
		NetAmount:         comp.netTotal.Round(4),
		TaxAmount:         comp.taxTotal.Round(4),
		GrossAmount:       comp.grossTotal.Round(4),
		BaseNetAmount:     comp.baseNetTotal.Round(4),
		BaseTaxAmount:     comp.baseTaxTotal.Round(4),
		BaseTotalAmount:   comp.baseGrossTotal.Round(4),
		Remark:            comp.remark,
		CreatedBy:         userID,
		CreatedAt:         time.Now(),
		PayableID:         uuid.NewString(),
		PayableCode:       payableCode,
		PayableDueDate:    comp.receiptDate.AddDate(0, 0, 30),
		VoucherCode:       voucherCode,
		ApprovalRequestID: approvalRequestID,
		Lines:             receiptLines,
	}

	if err := s.orders.Receive(ctx, scope.FromActor(ctx, tenantID), receipt); err != nil {
		return nil, err
	}
	return receipt, nil
}

func (s *ReceiptService) List(ctx context.Context, orderID string, page, pageSize int) ([]*domain.Receipt, int, error) {
	tenantID, _, _ := tenantActor(ctx)
	page, pageSize = normalizePage(page, pageSize)
	return s.orders.ListReceipts(ctx, scope.FromActor(ctx, tenantID), tenantID, orderID, (page-1)*pageSize, pageSize)
}
