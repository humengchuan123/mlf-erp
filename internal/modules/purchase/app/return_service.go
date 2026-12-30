package app

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mlf-erp/mlf-erp/internal/modules/purchase/domain"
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

type purchaseReturnApprovalPayload struct {
	ReceiptID  string                       `json:"receipt_id"`
	ReturnDate string                       `json:"return_date"`
	Reason     string                       `json:"reason"`
	Remark     string                       `json:"remark"`
	Lines      []purchaseReturnApprovalLine `json:"lines"`
}

type purchaseReturnApprovalLine struct {
	ReceiptLineID string   `json:"receipt_line_id"`
	Quantity      string   `json:"quantity"`
	Serials       []string `json:"serials,omitempty"`
}

func (s *ReturnService) Create(ctx context.Context, receiptID string, input ReturnInput) (*domain.PurchaseReturn, error) {
	return s.create(ctx, receiptID, input, "")
}

func (s *ReturnService) CreateForApproval(
	ctx context.Context,
	receiptID string,
	input ReturnInput,
	intentID string,
) (*domain.PurchaseReturn, error) {
	return s.create(ctx, receiptID, input, intentID)
}

func (s *ReturnService) create(
	ctx context.Context,
	receiptID string,
	input ReturnInput,
	approvalRequestID string,
) (*domain.PurchaseReturn, error) {
	tenantID, _, userID := tenantActor(ctx)
	receiptID = strings.TrimSpace(receiptID)
	if receiptID == "" {
		return nil, domain.ErrInvalidInput
	}
	if _, err := uuid.Parse(receiptID); err != nil {
		return nil, domain.ErrInvalidInput
	}

	returnCode, err := s.codes.Next(ctx, tenantID, "purchase_return")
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
		ReceiptID:         receiptID,
		ReturnDate:        returnDate,
		Reason:            strings.TrimSpace(input.Reason),
		Remark:            strings.TrimSpace(input.Remark),
		Lines:             input.Lines,
		ReturnCode:        returnCode,
		CreditNoteCode:    creditNoteCode,
		VoucherCode:       voucherCode,
		ApprovalRequestID: approvalRequestID,
	})
}

func (s *ReturnService) PrepareReturnApproval(
	ctx context.Context,
	receiptID string,
	input ReturnInput,
) (*ReturnApprovalDraft, error) {
	tenantID, _, _ := tenantActor(ctx)
	receiptID = strings.TrimSpace(receiptID)
	if receiptID == "" {
		return nil, domain.ErrInvalidInput
	}
	if _, err := uuid.Parse(receiptID); err != nil {
		return nil, domain.ErrInvalidInput
	}

	returnDate := input.ReturnDate
	if returnDate.IsZero() {
		returnDate = time.Now()
	}
	receipt, err := s.returns.Prepare(ctx, scope.FromActor(ctx, tenantID), tenantID, receiptID, returnDate)
	if err != nil {
		return nil, err
	}
	if receipt == nil {
		return nil, domain.ErrNotFound
	}
	if receipt.Status != "posted" {
		return nil, domain.ErrInvalidStatus
	}
	if returnDate.Format("2006-01-02") < receipt.ReceiptDate.Format("2006-01-02") {
		return nil, domain.ErrInvalidInput
	}
	lines, err := domain.BuildReturnLines(receipt, input.Lines)
	if err != nil {
		return nil, err
	}

	preview := &domain.PurchaseReturn{Lines: lines}
	preview.RecalculateTotals()
	reason := strings.TrimSpace(input.Reason)
	remark := strings.TrimSpace(input.Remark)
	payloadLines := make([]purchaseReturnApprovalLine, 0, len(lines))
	for _, line := range lines {
		payloadLine := purchaseReturnApprovalLine{
			ReceiptLineID: line.ReceiptLineID,
			Quantity:      line.Quantity.String(),
		}
		if len(line.Serials) > 0 {
			payloadLine.Serials = append([]string(nil), line.Serials...)
		}
		payloadLines = append(payloadLines, payloadLine)
	}
	payload, err := json.Marshal(purchaseReturnApprovalPayload{
		ReceiptID:  receipt.ID,
		ReturnDate: returnDate.Format("2006-01-02"),
		Reason:     reason,
		Remark:     remark,
		Lines:      payloadLines,
	})
	if err != nil {
		return nil, err
	}
	return &ReturnApprovalDraft{
		OrgID:               receipt.OrgID,
		SourceID:            receipt.ID,
		DocumentCode:        receipt.Code,
		Currency:            receipt.Currency,
		RequestedAmount:     preview.TotalAmount,
		RequestedBaseAmount: preview.BaseTotalAmount,
		Reason:              reason,
		Payload:             payload,
	}, nil
}

func (s *ReturnService) List(
	ctx context.Context,
	receiptID, supplierID, keyword string,
	startDate, endDate time.Time,
	page, pageSize int,
) ([]*domain.PurchaseReturn, int, error) {
	tenantID, _, _ := tenantActor(ctx)
	page, pageSize = normalizePage(page, pageSize)
	receiptID = strings.TrimSpace(receiptID)
	supplierID = strings.TrimSpace(supplierID)
	if receiptID != "" {
		if _, err := uuid.Parse(receiptID); err != nil {
			return nil, 0, domain.ErrInvalidInput
		}
	}
	if supplierID != "" {
		if _, err := uuid.Parse(supplierID); err != nil {
			return nil, 0, domain.ErrInvalidInput
		}
	}
	return s.returns.List(
		ctx,
		scope.FromActor(ctx, tenantID),
		tenantID,
		receiptID,
		supplierID,
		strings.TrimSpace(keyword),
		startDate,
		endDate,
		(page-1)*pageSize,
		pageSize,
	)
}

func (s *ReturnService) Get(ctx context.Context, id string) (*domain.PurchaseReturn, error) {
	tenantID, _, _ := tenantActor(ctx)
	id = strings.TrimSpace(id)
	if _, err := uuid.Parse(id); err != nil {
		return nil, domain.ErrInvalidInput
	}
	return s.returns.Get(ctx, scope.FromActor(ctx, tenantID), tenantID, id)
}
