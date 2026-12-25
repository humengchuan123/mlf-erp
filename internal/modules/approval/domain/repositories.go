package domain

import (
	"context"

	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/shopspring/decimal"
)

type FlowRepository interface {
	List(ctx context.Context, tenantID string, documentType DocumentType, active *bool) ([]*Flow, error)
	Get(ctx context.Context, tenantID, id string) (*Flow, error)
	Create(ctx context.Context, flow *Flow) error
	Update(ctx context.Context, flow *Flow) error
	Delete(ctx context.Context, tenantID, id string) error
	SetActive(ctx context.Context, tenantID, id string, active bool, updatedBy string) error
	FindMatching(ctx context.Context, tenantID, orgID string, documentType DocumentType, baseAmount decimal.Decimal) (*Flow, error)
	HasRequests(ctx context.Context, tenantID, flowID string) (bool, error)
}

type RequestRepository interface {
	Create(ctx context.Context, request *Request) error
	Get(ctx context.Context, filter scope.Filter, tenantID, id string) (*Request, error)
	List(ctx context.Context, filter scope.Filter, tenantID string, documentType DocumentType, documentID, status string, page, pageSize int) ([]*Request, int, error)
	ListPending(ctx context.Context, filter scope.Filter, tenantID string, actor Actor) ([]*Request, error)
	GetPendingByDocument(ctx context.Context, tenantID string, documentType DocumentType, documentID string) (*Request, error)
	Approve(ctx context.Context, tenantID, requestID string, actor Actor, comment string) (bool, error)
	Reject(ctx context.Context, tenantID, requestID string, actor Actor, comment string) error
	CancelByDocument(ctx context.Context, tenantID string, documentType DocumentType, documentID, actorID, reason string) error
	CancelByID(ctx context.Context, tenantID, requestID, actorID, reason string) error
	MarkExecution(ctx context.Context, tenantID, requestID, status, errMsg, actorID string) error
	WithActionLock(ctx context.Context, tenantID, requestID string, fn func() error) error
}

type OperationIntentRepository interface {
	CreateOperationIntent(ctx context.Context, intent *OperationIntent) error
	GetOperationIntent(ctx context.Context, tenantID, id string) (*OperationIntent, error)
	MarkOperationIntentStatus(ctx context.Context, tenantID, id, status, userID string) error
	HasPendingOperationIntent(ctx context.Context, tenantID string, documentType DocumentType, sourceID, excludeIntentID string) (bool, error)
}

type ApproverValidator interface {
	RoleExists(ctx context.Context, tenantID, roleID string) (bool, error)
	UserExists(ctx context.Context, tenantID, userID string) (bool, error)
}
