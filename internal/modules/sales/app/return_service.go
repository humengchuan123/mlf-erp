package app

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mlf-erp/mlf-erp/internal/modules/sales/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/shopspring/decimal"
)

type ReturnService struct {
	returns domain.ReturnRepository
	codes   CodeGenerator
}

func NewReturnService(returns domain.ReturnRepository, codes CodeGenerator) *ReturnService {
	return &ReturnService{returns: returns, codes: codes}
}

type ReturnInput struct {
	ReturnDate time.Time
	Reason     string
	Remark     string
	Lines      []domain.ReturnLineInput
}

// ReturnApprovalDraft carries the normalized, read-only result of preparing a
// sales return request for approval.
type ReturnApprovalDraft struct {
	OrgID               string
	SourceID            string
	DocumentCode        string
	Currency            string
	RequestedAmount     decimal.Decimal
	RequestedBaseAmount decimal.Decimal
	Reason              string
	Payload             []byte
}

func (s *ReturnService) Create(ctx context.Context, shipmentID string, input ReturnInput) (*domain.SalesReturn, error) {
	return s.create(ctx, shipmentID, input, "")
}

// CreateForApproval creates a sales return authorized by the pending operation
// approval intent intentID. The repository locks and marks the intent in the
// same transaction as the return write.
func (s *ReturnService) CreateForApproval(ctx context.Context, shipmentID string, input ReturnInput, intentID string) (*domain.SalesReturn, error) {
	return s.create(ctx, shipmentID, input, intentID)
}

func (s *ReturnService) create(ctx context.Context, shipmentID string, input ReturnInput, intentID string) (*domain.SalesReturn, error) {
	tenantID, _, userID := tenantActor(ctx)
	shipmentID = strings.TrimSpace(shipmentID)
	if shipmentID == "" {
		return nil, domain.ErrInvalidInput
	}
	if _, err := uuid.Parse(shipmentID); err != nil {
		return nil, domain.ErrInvalidInput
	}

	returnCode, err := s.codes.Next(ctx, tenantID, "sales_return")
	if err != nil {
		return nil, err
	}
	creditNoteCode, err := s.codes.Next(ctx, tenantID, "finance_credit_note")
	if err != nil {
		return nil, err
	}
	voucherCode, err := s.codes.Next(ctx, tenantID, "gl_voucher")
	if err != nil {
		return nil, err
	}

	returnDate := input.ReturnDate
	if returnDate.IsZero() {
		returnDate = time.Now()
	}

	return s.returns.Create(ctx, scope.FromActor(ctx, tenantID), tenantID, userID, domain.ReturnCreateParams{
		ShipmentID:        shipmentID,
		ReturnDate:        returnDate,
		Reason:            strings.TrimSpace(input.Reason),
		Remark:            strings.TrimSpace(input.Remark),
		Lines:             input.Lines,
		ReturnCode:        returnCode,
		CreditNoteCode:    creditNoteCode,
		VoucherCode:       voucherCode,
		ApprovalRequestID: intentID,
	})
}

// PrepareReturnApproval performs the same shipment, status, date, line and
// amount validation as Create without writing anything.
func (s *ReturnService) PrepareReturnApproval(ctx context.Context, shipmentID string, input ReturnInput) (*ReturnApprovalDraft, error) {
	tenantID, _, _ := tenantActor(ctx)
	shipmentID = strings.TrimSpace(shipmentID)
	if shipmentID == "" {
		return nil, domain.ErrInvalidInput
	}
	if _, err := uuid.Parse(shipmentID); err != nil {
		return nil, domain.ErrInvalidInput
	}

	source, err := s.returns.Prepare(ctx, scope.FromActor(ctx, tenantID), tenantID, shipmentID)
	if err != nil {
		return nil, err
	}
	if source == nil || source.Shipment == nil {
		return nil, domain.ErrNotFound
	}
	if source.Shipment.Status != "posted" {
		return nil, domain.ErrInvalidStatus
	}

	returnDate := input.ReturnDate
	if returnDate.IsZero() {
		returnDate = time.Now()
	}
	if returnDate.Format("2006-01-02") < source.Shipment.ShipmentDate.Format("2006-01-02") {
		return nil, domain.ErrInvalidInput
	}

	lines, err := domain.BuildReturnLines(source.Shipment, input.Lines)
	if err != nil {
		return nil, err
	}
	reason := strings.TrimSpace(input.Reason)
	remark := strings.TrimSpace(input.Remark)
	returnDraft := &domain.SalesReturn{
		TenantID:         tenantID,
		OrgID:            source.Shipment.OrgID,
		ShipmentID:       source.Shipment.ID,
		ShipmentCode:     source.Shipment.Code,
		OrderID:          source.Shipment.OrderID,
		OrderCode:        source.Shipment.OrderCode,
		CustomerID:       source.Shipment.CustomerID,
		WarehouseID:      source.Shipment.WarehouseID,
		ReturnDate:       returnDate,
		Status:           "posted",
		Currency:         source.Currency,
		ExchangeRate:     source.Shipment.ExchangeRate,
		PriceIncludesTax: source.Shipment.PriceIncludesTax,
		Reason:           reason,
		Remark:           remark,
		Lines:            lines,
	}
	returnDraft.RecalculateTotals()

	payloadLines := make([]returnApprovalLinePayload, 0, len(lines))
	for _, line := range lines {
		payloadLine := returnApprovalLinePayload{
			ShipmentLineID: line.ShipmentLineID,
			Quantity:       line.Quantity.String(),
		}
		if len(line.Serials) > 0 {
			payloadLine.Serials = append([]string(nil), line.Serials...)
		}
		payloadLines = append(payloadLines, payloadLine)
	}
	payload, err := json.Marshal(returnApprovalPayload{
		ShipmentID: source.Shipment.ID,
		ReturnDate: returnDate.Format("2006-01-02"),
		Reason:     reason,
		Remark:     remark,
		Lines:      payloadLines,
	})
	if err != nil {
		return nil, err
	}
	return &ReturnApprovalDraft{
		OrgID:               source.Shipment.OrgID,
		SourceID:            source.Shipment.ID,
		DocumentCode:        source.Shipment.Code,
		Currency:            source.Currency,
		RequestedAmount:     returnDraft.TotalAmount,
		RequestedBaseAmount: returnDraft.BaseTotalAmount,
		Reason:              reason,
		Payload:             payload,
	}, nil
}

func (s *ReturnService) List(
	ctx context.Context,
	shipmentID, customerID, keyword string,
	startDate, endDate time.Time,
	page, pageSize int,
) ([]*domain.SalesReturn, int, error) {
	tenantID, _, _ := tenantActor(ctx)
	page, pageSize = normalizePage(page, pageSize)
	shipmentID = strings.TrimSpace(shipmentID)
	customerID = strings.TrimSpace(customerID)
	if shipmentID != "" {
		if _, err := uuid.Parse(shipmentID); err != nil {
			return nil, 0, domain.ErrInvalidInput
		}
	}
	if customerID != "" {
		if _, err := uuid.Parse(customerID); err != nil {
			return nil, 0, domain.ErrInvalidInput
		}
	}
	return s.returns.List(
		ctx,
		scope.FromActor(ctx, tenantID),
		tenantID,
		shipmentID,
		customerID,
		strings.TrimSpace(keyword),
		startDate,
		endDate,
		(page-1)*pageSize,
		pageSize,
	)
}

func (s *ReturnService) Get(ctx context.Context, id string) (*domain.SalesReturn, error) {
	tenantID, _, _ := tenantActor(ctx)
	id = strings.TrimSpace(id)
	if _, err := uuid.Parse(id); err != nil {
		return nil, domain.ErrInvalidInput
	}
	return s.returns.Get(ctx, scope.FromActor(ctx, tenantID), tenantID, id)
}
