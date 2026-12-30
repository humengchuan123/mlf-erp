package app

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mlf-erp/mlf-erp/internal/modules/sales/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/fx"
	"github.com/mlf-erp/mlf-erp/internal/platform/lottrack"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/mlf-erp/mlf-erp/internal/platform/taxcalc"
	"github.com/shopspring/decimal"
)

type ShipmentService struct {
	orders domain.OrderRepository
	codes  CodeGenerator
	rates  fx.RateReader
}

func NewShipmentService(orders domain.OrderRepository, codes CodeGenerator, rates fx.RateReader) *ShipmentService {
	return &ShipmentService{orders: orders, codes: codes, rates: rates}
}

type ShipLineInput struct {
	OrderLineID string
	Quantity    decimal.Decimal
	Serials     []string
}

type ShipInput struct {
	ShipmentDate time.Time
	ExchangeRate decimal.Decimal
	Remark       string
	Lines        []ShipLineInput
}

// ShipmentApprovalDraft carries the normalized, read-only result of preparing
// a shipment request for approval.
type ShipmentApprovalDraft struct {
	OrgID               string
	SourceID            string
	DocumentCode        string
	Currency            string
	RequestedAmount     decimal.Decimal
	RequestedBaseAmount decimal.Decimal
	Reason              string
	Payload             []byte
}

type shipmentPlan struct {
	order          *domain.Order
	shipmentDate   time.Time
	exchangeRate   decimal.Decimal
	remark         string
	lines          []*domain.ShipmentLine
	netTotal       decimal.Decimal
	taxTotal       decimal.Decimal
	grossTotal     decimal.Decimal
	baseNetTotal   decimal.Decimal
	baseTaxTotal   decimal.Decimal
	baseGrossTotal decimal.Decimal
}

// PrepareShipmentApproval performs the same order, line, remaining quantity,
// FX, tax and base currency validation as Ship without writing anything.
func (s *ShipmentService) PrepareShipmentApproval(ctx context.Context, orderID string, input ShipInput) (*ShipmentApprovalDraft, error) {
	plan, err := s.prepare(ctx, orderID, input)
	if err != nil {
		return nil, err
	}
	lines := make([]shipmentApprovalLinePayload, 0, len(plan.lines))
	for _, line := range plan.lines {
		payloadLine := shipmentApprovalLinePayload{
			OrderLineID: line.OrderLineID,
			Quantity:    line.Quantity.String(),
		}
		if len(line.Serials) > 0 {
			payloadLine.Serials = append([]string(nil), line.Serials...)
		}
		lines = append(lines, payloadLine)
	}
	payload, err := json.Marshal(shipmentApprovalPayload{
		OrderID:      plan.order.ID,
		ShipmentDate: plan.shipmentDate.Format("2006-01-02"),
		ExchangeRate: plan.exchangeRate.String(),
		Remark:       plan.remark,
		Lines:        lines,
	})
	if err != nil {
		return nil, err
	}
	return &ShipmentApprovalDraft{
		OrgID:               plan.order.OrgID,
		SourceID:            plan.order.ID,
		DocumentCode:        plan.order.Code,
		Currency:            plan.order.Currency,
		RequestedAmount:     plan.grossTotal.Round(4),
		RequestedBaseAmount: plan.baseGrossTotal.Round(4),
		Reason:              "",
		Payload:             payload,
	}, nil
}

func (s *ShipmentService) Ship(ctx context.Context, orderID string, input ShipInput) (*domain.Shipment, error) {
	return s.ship(ctx, orderID, input, "")
}

// ShipForApproval creates a shipment that is authorized by the pending
// operation approval intent intentID. The repository locks and marks the
// intent in the same transaction as the shipment write.
func (s *ShipmentService) ShipForApproval(ctx context.Context, orderID string, input ShipInput, intentID string) (*domain.Shipment, error) {
	return s.ship(ctx, orderID, input, intentID)
}

func (s *ShipmentService) ship(ctx context.Context, orderID string, input ShipInput, intentID string) (*domain.Shipment, error) {
	tenantID, _, userID := tenantActor(ctx)
	filter := scope.FromActor(ctx, tenantID)
	plan, err := s.prepare(ctx, orderID, input)
	if err != nil {
		return nil, err
	}

	shipmentID := uuid.NewString()
	for _, line := range plan.lines {
		line.ID = uuid.NewString()
		line.ShipmentID = shipmentID
	}

	code, err := s.codes.Next(ctx, tenantID, "sales_shipment")
	if err != nil {
		return nil, err
	}
	invoiceCode, err := s.codes.Next(ctx, tenantID, "sales_receivable")
	if err != nil {
		return nil, err
	}
	voucherCode, err := s.codes.Next(ctx, tenantID, "gl_voucher")
	if err != nil {
		return nil, err
	}
	shipment := &domain.Shipment{
		ID:                shipmentID,
		TenantID:          tenantID,
		OrgID:             plan.order.OrgID,
		Code:              code,
		OrderID:           plan.order.ID,
		OrderCode:         plan.order.Code,
		CustomerID:        plan.order.CustomerID,
		CustomerName:      plan.order.CustomerName,
		WarehouseID:       plan.order.WarehouseID,
		WarehouseName:     plan.order.WarehouseName,
		ShipmentDate:      plan.shipmentDate,
		Status:            "posted",
		PriceIncludesTax:  plan.order.PriceIncludesTax,
		ExchangeRate:      plan.exchangeRate,
		NetAmount:         plan.netTotal.Round(4),
		TaxAmount:         plan.taxTotal.Round(4),
		GrossAmount:       plan.grossTotal.Round(4),
		BaseNetAmount:     plan.baseNetTotal.Round(4),
		BaseTaxAmount:     plan.baseTaxTotal.Round(4),
		BaseTotalAmount:   plan.baseGrossTotal.Round(4),
		Remark:            plan.remark,
		CreatedBy:         userID,
		CreatedAt:         time.Now(),
		InvoiceID:         uuid.NewString(),
		InvoiceCode:       invoiceCode,
		InvoiceDueDate:    plan.shipmentDate.AddDate(0, 0, 30),
		VoucherCode:       voucherCode,
		Lines:             plan.lines,
		ApprovalRequestID: intentID,
	}

	if err := s.orders.Ship(ctx, filter, shipment); err != nil {
		return nil, err
	}
	return shipment, nil
}

func (s *ShipmentService) prepare(ctx context.Context, orderID string, input ShipInput) (*shipmentPlan, error) {
	tenantID, _, _ := tenantActor(ctx)
	filter := scope.FromActor(ctx, tenantID)
	order, err := s.orders.Get(ctx, filter, tenantID, orderID)
	if err != nil {
		return nil, err
	}
	if !order.Status.CanShip() {
		return nil, domain.ErrInvalidStatus
	}
	if len(input.Lines) == 0 {
		return nil, domain.ErrInvalidInput
	}

	lineByID := make(map[string]*domain.OrderLine, len(order.Lines))
	for _, line := range order.Lines {
		lineByID[line.ID] = line
	}

	requested := make(map[string]decimal.Decimal, len(input.Lines))
	requestedSerials := make(map[string][]string, len(input.Lines))
	for _, inputLine := range input.Lines {
		if !inputLine.Quantity.IsPositive() {
			return nil, domain.ErrInvalidInput
		}
		if _, ok := lineByID[inputLine.OrderLineID]; !ok {
			return nil, domain.ErrInvalidInput
		}
		requested[inputLine.OrderLineID] = requested[inputLine.OrderLineID].Add(inputLine.Quantity)
		if len(inputLine.Serials) > 0 {
			requestedSerials[inputLine.OrderLineID] = append(requestedSerials[inputLine.OrderLineID], inputLine.Serials...)
		}
	}

	lineIDs := make([]string, 0, len(requested))
	for lineID := range requested {
		lineIDs = append(lineIDs, lineID)
	}
	sort.Strings(lineIDs)

	shipmentDate := input.ShipmentDate
	if shipmentDate.IsZero() {
		shipmentDate = time.Now()
	}
	exchangeRate, err := fx.Resolve(ctx, s.rates, tenantID, order.Currency, shipmentDate, input.ExchangeRate)
	if err != nil {
		return nil, err
	}

	plan := &shipmentPlan{
		order:        order,
		shipmentDate: shipmentDate,
		exchangeRate: exchangeRate,
		remark:       strings.TrimSpace(input.Remark),
		lines:        make([]*domain.ShipmentLine, 0, len(lineIDs)),
	}
	for _, lineID := range lineIDs {
		orderLine := lineByID[lineID]
		quantity := requested[lineID]
		if quantity.GreaterThan(orderLine.Remaining()) {
			return nil, domain.ErrOverShipment
		}
		result, err := taxcalc.Calculate(quantity, orderLine.UnitPrice, orderLine.TaxRate, order.PriceIncludesTax)
		if err != nil {
			return nil, domain.ErrInvalidInput
		}
		baseNet := result.Net.Mul(exchangeRate).Round(4)
		baseGross := result.Gross.Mul(exchangeRate).Round(4)
		baseTax := baseGross.Sub(baseNet).Round(4)
		var serials []string
		if rawSerials := requestedSerials[lineID]; len(rawSerials) > 0 {
			serials, err = lottrack.NormalizeSerials(rawSerials)
			if err != nil {
				return nil, err
			}
		}
		plan.netTotal = plan.netTotal.Add(result.Net)
		plan.taxTotal = plan.taxTotal.Add(result.Tax)
		plan.grossTotal = plan.grossTotal.Add(result.Gross)
		plan.baseNetTotal = plan.baseNetTotal.Add(baseNet)
		plan.baseTaxTotal = plan.baseTaxTotal.Add(baseTax)
		plan.baseGrossTotal = plan.baseGrossTotal.Add(baseGross)
		plan.lines = append(plan.lines, &domain.ShipmentLine{
			TenantID:        tenantID,
			OrderLineID:     orderLine.ID,
			MaterialID:      orderLine.MaterialID,
			MaterialName:    orderLine.MaterialName,
			Quantity:        quantity,
			UnitPrice:       orderLine.UnitPrice,
			TaxRateID:       orderLine.TaxRateID,
			TaxRate:         orderLine.TaxRate,
			Amount:          result.Net,
			TaxAmount:       result.Tax,
			GrossAmount:     result.Gross,
			BaseAmount:      baseNet,
			BaseTaxAmount:   baseTax,
			BaseGrossAmount: baseGross,
			Serials:         serials,
		})
	}
	return plan, nil
}

func (s *ShipmentService) List(ctx context.Context, orderID string, page, pageSize int) ([]*domain.Shipment, int, error) {
	tenantID, _, _ := tenantActor(ctx)
	page, pageSize = normalizePage(page, pageSize)
	return s.orders.ListShipments(ctx, scope.FromActor(ctx, tenantID), tenantID, orderID, (page-1)*pageSize, pageSize)
}
