package app

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/modules/finance/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/shopspring/decimal"
)

// PrepareUnallocate validates an unallocation request, computes the selected
// allocation totals from the scoped payment detail and creates a pending
// approval intent under the repository payment lock.
func (s *PaymentService) PrepareUnallocate(
	ctx context.Context,
	id string,
	input domain.UnallocateInput,
) (*domain.PaymentUnallocationRequest, *domain.Payment, error) {
	tenantID, _, userID := tenantActor(ctx)
	paymentID, err := canonicalUUID(id)
	if err != nil {
		return nil, nil, domain.ErrInvalidInput
	}
	reason := strings.TrimSpace(input.Reason)
	if reason == "" {
		return nil, nil, domain.ErrReasonRequired
	}
	if len(input.InvoiceIDs) == 0 {
		return nil, nil, domain.ErrInvalidInput
	}

	seen := make(map[string]struct{}, len(input.InvoiceIDs))
	invoiceIDs := make([]string, 0, len(input.InvoiceIDs))
	for _, raw := range input.InvoiceIDs {
		invoiceID, parseErr := canonicalUUID(raw)
		if parseErr != nil {
			return nil, nil, domain.ErrInvalidInput
		}
		if _, exists := seen[invoiceID]; exists {
			return nil, nil, domain.ErrDuplicateInvoice
		}
		seen[invoiceID] = struct{}{}
		invoiceIDs = append(invoiceIDs, invoiceID)
	}
	sort.Strings(invoiceIDs)

	reversalDate := input.ReversalDate
	if reversalDate.IsZero() {
		reversalDate = time.Now()
	}
	reversalDate = normalizePaymentDate(reversalDate)

	detail, err := s.GetDetail(ctx, paymentID)
	if err != nil {
		return nil, nil, err
	}
	payment := detail.Payment
	if reversalDate.Before(normalizePaymentDate(payment.PaymentDate)) {
		return nil, nil, domain.ErrInvalidInput
	}

	byInvoice := make(map[string]*domain.PaymentAllocation, len(detail.Allocations))
	for _, allocation := range detail.Allocations {
		byInvoice[allocation.InvoiceID] = allocation
	}
	amount := decimal.Zero
	base := decimal.Zero
	for _, invoiceID := range invoiceIDs {
		if allocation, ok := byInvoice[invoiceID]; ok {
			amount = amount.Add(allocation.Amount)
			base = base.Add(allocation.BaseAmount)
		}
	}
	amount = amount.Round(4)
	base = base.Round(4)

	request, err := s.payments.CreateUnallocationRequest(
		ctx,
		scope.FromActor(ctx, tenantID),
		tenantID,
		paymentID,
		userID,
		domain.UnallocateInput{
			InvoiceIDs:   invoiceIDs,
			ReversalDate: reversalDate,
			Reason:       reason,
		},
		amount,
		base,
	)
	if err != nil {
		return nil, nil, err
	}
	return request, payment, nil
}

// ExecuteUnallocateRequest applies a pending unallocation intent through the
// existing reversal transaction and records it as executed. Executed intents
// are idempotent. If the reversal reports missing allocations and none of the
// selected invoices still carry an allocation, the intent is recorded as
// executed defensively (recovery after a partial failure between commit and
// status update).
func (s *PaymentService) ExecuteUnallocateRequest(ctx context.Context, requestID string) error {
	tenantID, _, userID := tenantActor(ctx)
	parsedID, err := canonicalUUID(requestID)
	if err != nil {
		return domain.ErrInvalidInput
	}
	request, err := s.payments.GetUnallocationRequest(ctx, tenantID, parsedID)
	if err != nil {
		return err
	}
	switch request.Status {
	case domain.PaymentUnallocationStatusExecuted:
		return nil
	case domain.PaymentUnallocationStatusPendingApproval:
	default:
		return domain.ErrUnallocateNotPending
	}

	allFilter := scope.Filter{TenantID: tenantID, DataScope: "all"}
	_, err = s.payments.Unallocate(ctx, allFilter, tenantID, request.PaymentID, userID, domain.UnallocateInput{
		InvoiceIDs:        request.InvoiceIDs,
		ReversalDate:      request.ReversalDate,
		Reason:            request.Reason,
		ApprovalRequestID: request.ID,
	})
	if err != nil {
		if errors.Is(err, domain.ErrAllocationNotFound) || errors.Is(err, domain.ErrPaymentNotAllocated) {
			recovered, recoverErr := s.recoverExecutedUnallocate(ctx, tenantID, userID, request, allFilter)
			if recoverErr != nil {
				return recoverErr
			}
			if recovered {
				return nil
			}
		}
		return err
	}
	// The reversal transaction marked the intent executed atomically; there is
	// no post-commit status update that could report a committed execution as
	// failed.
	return nil
}

func (s *PaymentService) recoverExecutedUnallocate(
	ctx context.Context,
	tenantID, userID string,
	request *domain.PaymentUnallocationRequest,
	allFilter scope.Filter,
) (bool, error) {
	if _, err := s.payments.Get(ctx, allFilter, tenantID, request.PaymentID); err != nil {
		return false, nil
	}
	allocations, err := s.payments.ListAllocations(ctx, allFilter, tenantID, request.PaymentID)
	if err != nil {
		return false, nil
	}
	selected := make(map[string]struct{}, len(request.InvoiceIDs))
	for _, invoiceID := range request.InvoiceIDs {
		selected[invoiceID] = struct{}{}
	}
	for _, allocation := range allocations {
		if _, ok := selected[allocation.InvoiceID]; ok {
			return false, nil
		}
	}
	if err := s.payments.MarkUnallocationStatus(ctx, tenantID, request.ID, domain.PaymentUnallocationStatusExecuted, userID); err != nil {
		return false, err
	}
	return true, nil
}

// ValidateCancelUnallocateRequest rejects cancellation before the approval
// request transitions when the intent was already executed or rejected.
func (s *PaymentService) ValidateCancelUnallocateRequest(ctx context.Context, requestID string) error {
	tenantID, _, _ := tenantActor(ctx)
	parsedID, err := canonicalUUID(requestID)
	if err != nil {
		return domain.ErrInvalidInput
	}
	request, err := s.payments.GetUnallocationRequest(ctx, tenantID, parsedID)
	if err != nil {
		return err
	}
	switch request.Status {
	case domain.PaymentUnallocationStatusPendingApproval,
		domain.PaymentUnallocationStatusCancelled:
		return nil
	case domain.PaymentUnallocationStatusExecuted,
		domain.PaymentUnallocationStatusRejected:
		return domain.ErrUnallocateNotPending
	default:
		return domain.ErrInvalidInput
	}
}

func (s *PaymentService) RejectUnallocateRequest(ctx context.Context, requestID string) error {
	return s.setUnallocationStatus(ctx, requestID, domain.PaymentUnallocationStatusRejected)
}

func (s *PaymentService) CancelUnallocateRequest(ctx context.Context, requestID string) error {
	return s.setUnallocationStatus(ctx, requestID, domain.PaymentUnallocationStatusCancelled)
}

func (s *PaymentService) setUnallocationStatus(ctx context.Context, requestID, status string) error {
	tenantID, _, userID := tenantActor(ctx)
	parsedID, err := canonicalUUID(requestID)
	if err != nil {
		return domain.ErrInvalidInput
	}
	return s.payments.MarkUnallocationStatus(ctx, tenantID, parsedID, status, userID)
}

func (s *PaymentService) ExecuteUnallocateForApproval(ctx context.Context, requestID string) error {
	return s.ExecuteUnallocateRequest(ctx, requestID)
}

func (s *PaymentService) RejectUnallocateForApproval(ctx context.Context, requestID string) error {
	return s.RejectUnallocateRequest(ctx, requestID)
}
