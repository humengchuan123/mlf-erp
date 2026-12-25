package app

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mlf-erp/mlf-erp/internal/modules/finance/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/fx"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
)

type CreditNoteService struct {
	notes domain.CreditNoteRepository
	codes CodeGenerator
	rates fx.RateReader
}

func NewCreditNoteService(notes domain.CreditNoteRepository, codes CodeGenerator, rates fx.RateReader) *CreditNoteService {
	return &CreditNoteService{notes: notes, codes: codes, rates: rates}
}

func (s *CreditNoteService) List(
	ctx context.Context,
	creditType, status, partnerID, keyword string,
	page, pageSize int,
) ([]*domain.CreditNote, int, error) {
	tenantID, _, _ := tenantActor(ctx)
	page, pageSize = normalizePage(page, pageSize)
	creditType = normalizeString(creditType)
	if creditType != "" &&
		creditType != domain.CreditNoteTypeSalesReturn &&
		creditType != domain.CreditNoteTypePurchaseReturn {
		return nil, 0, domain.ErrInvalidInput
	}
	status = normalizeString(status)
	if status != "" && status != domain.CreditNoteStatusOpen && status != domain.CreditNoteStatusApplied {
		return nil, 0, domain.ErrInvalidInput
	}
	partnerID = normalizeString(partnerID)
	if partnerID != "" {
		if _, err := uuid.Parse(partnerID); err != nil {
			return nil, 0, domain.ErrInvalidInput
		}
	}
	return s.notes.List(
		ctx,
		scope.FromActor(ctx, tenantID),
		tenantID,
		creditType,
		status,
		partnerID,
		strings.TrimSpace(keyword),
		(page-1)*pageSize,
		pageSize,
	)
}

func (s *CreditNoteService) Get(ctx context.Context, id string) (*domain.CreditNote, error) {
	tenantID, _, _ := tenantActor(ctx)
	parsed, err := uuid.Parse(strings.TrimSpace(id))
	if err != nil {
		return nil, domain.ErrInvalidInput
	}
	return s.notes.Get(ctx, scope.FromActor(ctx, tenantID), tenantID, parsed.String())
}

func (s *CreditNoteService) Allocate(
	ctx context.Context,
	id string,
	allocationDate time.Time,
	allocations []domain.AllocationInput,
) (*domain.CreditNote, error) {
	tenantID, _, userID := tenantActor(ctx)
	noteID, err := uuid.Parse(strings.TrimSpace(id))
	if err != nil {
		return nil, domain.ErrInvalidInput
	}
	if len(allocations) == 0 {
		return nil, domain.ErrInvalidInput
	}
	if allocationDate.IsZero() {
		allocationDate = time.Now()
	}

	seen := make(map[string]struct{}, len(allocations))
	inputs := make([]*domain.AllocationInput, 0, len(allocations))
	for _, item := range allocations {
		invoiceID := strings.TrimSpace(item.InvoiceID)
		amount := item.Amount.Round(4)
		if invoiceID == "" || !amount.IsPositive() {
			return nil, domain.ErrInvalidInput
		}
		parsed, err := uuid.Parse(invoiceID)
		if err != nil {
			return nil, domain.ErrInvalidInput
		}
		invoiceID = parsed.String()
		if _, exists := seen[invoiceID]; exists {
			return nil, domain.ErrInvalidInput
		}
		seen[invoiceID] = struct{}{}
		inputs = append(inputs, &domain.AllocationInput{
			InvoiceID: invoiceID,
			Amount:    amount,
		})
	}

	return s.notes.Allocate(
		ctx,
		scope.FromActor(ctx, tenantID),
		tenantID,
		noteID.String(),
		userID,
		allocationDate,
		inputs,
	)
}

func (s *CreditNoteService) AllocationCandidates(ctx context.Context, id string) ([]*domain.Invoice, error) {
	tenantID, _, _ := tenantActor(ctx)
	parsed, err := uuid.Parse(strings.TrimSpace(id))
	if err != nil {
		return nil, domain.ErrInvalidInput
	}
	return s.notes.AllocationCandidates(ctx, scope.FromActor(ctx, tenantID), tenantID, parsed.String())
}

func (s *CreditNoteService) Refund(ctx context.Context, id string, input domain.RefundInput) (*domain.CreditNote, error) {
	tenantID, _, userID := tenantActor(ctx)
	noteID, err := uuid.Parse(strings.TrimSpace(id))
	if err != nil {
		return nil, domain.ErrInvalidInput
	}

	amount := input.Amount.Round(4)
	if !amount.IsPositive() {
		return nil, domain.ErrInvalidInput
	}
	method := strings.ToLower(strings.TrimSpace(input.Method))
	if method == "" {
		method = "bank"
	}
	if method != "bank" && method != "cash" {
		return nil, domain.ErrInvalidInput
	}
	refundDate := input.RefundDate
	if refundDate.IsZero() {
		refundDate = time.Now()
	}

	filter := scope.FromActor(ctx, tenantID)
	note, err := s.notes.Get(ctx, filter, tenantID, noteID.String())
	if err != nil {
		return nil, err
	}
	if note.Status != domain.CreditNoteStatusOpen || !note.RemainingAmount.IsPositive() {
		return nil, domain.ErrCreditNoteClosed
	}
	rate, err := fx.Resolve(ctx, s.rates, tenantID, note.Currency, refundDate, input.ExchangeRate)
	if err != nil {
		return nil, err
	}
	if !domain.CashBase(amount, rate).IsPositive() {
		return nil, domain.ErrRefundAmountTooSmall
	}

	code, err := s.codes.Next(ctx, tenantID, "credit_note_refund")
	if err != nil {
		return nil, err
	}
	voucherCode, err := s.codes.Next(ctx, tenantID, "gl_voucher")
	if err != nil {
		return nil, err
	}

	return s.notes.Refund(
		ctx,
		filter,
		tenantID,
		noteID.String(),
		userID,
		domain.RefundInput{
			RefundDate:   refundDate,
			Amount:       amount,
			ExchangeRate: rate,
			Method:       method,
			Reference:    strings.TrimSpace(input.Reference),
			Remark:       strings.TrimSpace(input.Remark),
		},
		code,
		voucherCode,
	)
}

func (s *CreditNoteService) PrepareRefund(
	ctx context.Context,
	id string,
	input domain.RefundInput,
) (*domain.CreditNoteRefund, *domain.CreditNote, error) {
	tenantID, _, userID := tenantActor(ctx)
	noteID, err := uuid.Parse(strings.TrimSpace(id))
	if err != nil {
		return nil, nil, domain.ErrInvalidInput
	}

	amount := input.Amount.Round(4)
	if !amount.IsPositive() {
		return nil, nil, domain.ErrInvalidInput
	}
	method := strings.ToLower(strings.TrimSpace(input.Method))
	if method == "" {
		method = "bank"
	}
	if method != "bank" && method != "cash" {
		return nil, nil, domain.ErrInvalidInput
	}
	refundDate := input.RefundDate
	if refundDate.IsZero() {
		refundDate = time.Now()
	}

	filter := scope.FromActor(ctx, tenantID)
	note, err := s.notes.Get(ctx, filter, tenantID, noteID.String())
	if err != nil {
		return nil, nil, err
	}
	if note.Status != domain.CreditNoteStatusOpen || !note.RemainingAmount.IsPositive() {
		return nil, nil, domain.ErrCreditNoteClosed
	}
	rate, err := fx.Resolve(ctx, s.rates, tenantID, note.Currency, refundDate, input.ExchangeRate)
	if err != nil {
		return nil, nil, err
	}
	if !domain.CashBase(amount, rate).IsPositive() {
		return nil, nil, domain.ErrRefundAmountTooSmall
	}

	code, err := s.codes.Next(ctx, tenantID, "credit_note_refund")
	if err != nil {
		return nil, nil, err
	}
	refund, err := s.notes.PrepareRefund(
		ctx,
		filter,
		tenantID,
		noteID.String(),
		userID,
		domain.RefundInput{
			RefundDate:   refundDate,
			Amount:       amount,
			ExchangeRate: rate,
			Method:       method,
			Reference:    strings.TrimSpace(input.Reference),
			Remark:       strings.TrimSpace(input.Remark),
		},
		code,
	)
	if err != nil {
		return nil, nil, err
	}
	return refund, note, nil
}

func (s *CreditNoteService) ExecuteRefund(ctx context.Context, refundID string) (*domain.CreditNoteRefund, error) {
	tenantID, _, userID := tenantActor(ctx)
	parsed, err := uuid.Parse(strings.TrimSpace(refundID))
	if err != nil {
		return nil, domain.ErrInvalidInput
	}
	voucherCode, err := s.codes.Next(ctx, tenantID, "gl_voucher")
	if err != nil {
		return nil, err
	}
	return s.notes.ExecutePendingRefund(ctx, tenantID, parsed.String(), userID, voucherCode)
}

func (s *CreditNoteService) ExecuteRefundForApproval(ctx context.Context, refundID string) error {
	_, err := s.ExecuteRefund(ctx, refundID)
	return err
}

func (s *CreditNoteService) RejectRefundForApproval(ctx context.Context, refundID string) error {
	return s.setRefundStatus(ctx, refundID, domain.CreditNoteRefundStatusRejected)
}

func (s *CreditNoteService) CancelRefund(ctx context.Context, refundID string) error {
	return s.setRefundStatus(ctx, refundID, domain.CreditNoteRefundStatusCancelled)
}

// ValidateCancelRefund rejects cancellation before the approval request
// transitions when the refund was already posted or rejected.
func (s *CreditNoteService) ValidateCancelRefund(ctx context.Context, refundID string) error {
	tenantID, _, _ := tenantActor(ctx)
	parsed, err := uuid.Parse(strings.TrimSpace(refundID))
	if err != nil {
		return domain.ErrInvalidInput
	}
	status, err := s.notes.GetRefundStatus(ctx, tenantID, parsed.String())
	if err != nil {
		return err
	}
	switch status {
	case domain.CreditNoteRefundStatusPendingApproval,
		domain.CreditNoteRefundStatusCancelled:
		return nil
	case domain.CreditNoteRefundStatusPosted,
		domain.CreditNoteRefundStatusRejected:
		return domain.ErrRefundNotPending
	default:
		return domain.ErrInvalidInput
	}
}

func (s *CreditNoteService) setRefundStatus(ctx context.Context, refundID, status string) error {
	tenantID, _, _ := tenantActor(ctx)
	parsed, err := uuid.Parse(strings.TrimSpace(refundID))
	if err != nil {
		return domain.ErrInvalidInput
	}
	return s.notes.SetRefundStatus(ctx, tenantID, parsed.String(), status)
}
