package app

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/mlf-erp/mlf-erp/internal/modules/approval/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/tenant"
	"github.com/shopspring/decimal"
)

type IntentService struct {
	intents domain.OperationIntentRepository
}

func NewIntentService(intents domain.OperationIntentRepository) *IntentService {
	return &IntentService{intents: intents}
}

type CreateIntentInput struct {
	TenantID            string
	RequestedBy         string
	OrgID               string
	DocumentType        domain.DocumentType
	SourceID            string
	DocumentCode        string
	Currency            string
	RequestedAmount     decimal.Decimal
	RequestedBaseAmount decimal.Decimal
	Reason              string
	Payload             []byte
}

// Create stores a new pending operation approval intent. TenantID and
// RequestedBy fall back to the request context when omitted.
func (s *IntentService) Create(ctx context.Context, input CreateIntentInput) (*domain.OperationIntent, error) {
	tenantID := input.TenantID
	if tenantID == "" {
		tenantID = currentTenantID(ctx)
	}
	requestedBy := input.RequestedBy
	if requestedBy == "" {
		requestedBy = currentUserID(ctx)
	}
	payload := append([]byte(nil), input.Payload...)
	if len(payload) == 0 {
		payload = []byte("{}")
	}

	now := time.Now()
	intent := &domain.OperationIntent{
		ID:                  uuid.NewString(),
		TenantID:            tenantID,
		OrgID:               input.OrgID,
		DocumentType:        input.DocumentType,
		SourceID:            input.SourceID,
		DocumentCode:        input.DocumentCode,
		Currency:            input.Currency,
		RequestedAmount:     input.RequestedAmount,
		RequestedBaseAmount: input.RequestedBaseAmount,
		Reason:              input.Reason,
		Payload:             payload,
		Status:              domain.OperationIntentStatusPendingApproval,
		CreatedBy:           requestedBy,
		CreatedAt:           now,
	}
	if err := s.intents.CreateOperationIntent(ctx, intent); err != nil {
		return nil, err
	}
	return intent, nil
}

func (s *IntentService) Get(ctx context.Context, id string) (*domain.OperationIntent, error) {
	return s.intents.GetOperationIntent(ctx, currentTenantID(ctx), id)
}

// MarkStatus transitions a pending intent to executed, rejected or cancelled
// for the current tenant and records the acting user.
func (s *IntentService) MarkStatus(ctx context.Context, id, status string) error {
	return s.intents.MarkOperationIntentStatus(ctx, currentTenantID(ctx), id, status, currentUserID(ctx))
}

func (s *IntentService) Reject(ctx context.Context, id string) error {
	return s.MarkStatus(ctx, id, domain.OperationIntentStatusRejected)
}

func (s *IntentService) Cancel(ctx context.Context, id string) error {
	return s.MarkStatus(ctx, id, domain.OperationIntentStatusCancelled)
}

// ValidateCancel rejects cancellation before the approval request transitions
// when the intent was already executed or rejected.
func (s *IntentService) ValidateCancel(ctx context.Context, id string) error {
	intent, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	switch intent.Status {
	case domain.OperationIntentStatusPendingApproval, domain.OperationIntentStatusCancelled:
		return nil
	case domain.OperationIntentStatusExecuted, domain.OperationIntentStatusRejected:
		return domain.ErrInvalidStatus
	default:
		return domain.ErrInvalidStatus
	}
}

func (s *IntentService) HasPending(ctx context.Context, documentType domain.DocumentType, sourceID, excludeIntentID string) (bool, error) {
	return s.intents.HasPendingOperationIntent(ctx, currentTenantID(ctx), documentType, sourceID, excludeIntentID)
}

// RequesterContext returns a context that carries the requester's tenant,
// organization and an all-scope actor identity so approved operations execute
// with the applicant's identity instead of the approver's.
func RequesterContext(ctx context.Context, intent *domain.OperationIntent) context.Context {
	ctx = tenant.With(ctx, tenant.Info{ID: intent.TenantID, OrgID: intent.OrgID})
	return auth.WithActor(ctx, auth.Actor{
		UserID:    intent.CreatedBy,
		TenantID:  intent.TenantID,
		OrgID:     intent.OrgID,
		DataScope: "all",
	})
}

func (s *IntentService) RequesterContext(ctx context.Context, intent *domain.OperationIntent) context.Context {
	return RequesterContext(ctx, intent)
}
