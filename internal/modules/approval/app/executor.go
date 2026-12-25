package app

import (
	"context"

	"github.com/mlf-erp/mlf-erp/internal/modules/approval/domain"
)

// Executor applies the post-approval side effects for a document type.
type Executor interface {
	ExecuteApproved(ctx context.Context, documentID, requestID string) error
	ExecuteRejected(ctx context.Context, documentID, requestID string) error
}

// CancelExecutor is an optional extension for executors that need distinct
// cancellation behaviour. When an executor does not implement it, generic
// cancellation falls back to ExecuteRejected.
type CancelExecutor interface {
	ExecuteCancelled(ctx context.Context, documentID, requestID string) error
}

// CancelGuard is an optional preflight for executors that must refuse
// cancellation before the request transitions (for example when the linked
// finance intent was already executed). The handler runs it under the
// per-request action lock before CancelByID.
type CancelGuard interface {
	ValidateCancel(ctx context.Context, documentID, requestID string) error
}

// ExecutorRegistry maps approval document types to their executors. Types not
// present in the registry (for example orders) cannot use generic approval
// actions and keep their dedicated endpoints.
type ExecutorRegistry map[domain.DocumentType]Executor

func NewExecutorRegistry() ExecutorRegistry {
	return make(ExecutorRegistry)
}

func (r ExecutorRegistry) Register(documentType domain.DocumentType, executor Executor) {
	if r == nil || executor == nil {
		return
	}
	r[documentType] = executor
}

func (r ExecutorRegistry) Get(documentType domain.DocumentType) (Executor, bool) {
	if r == nil {
		return nil, false
	}
	executor, ok := r[documentType]
	if !ok || executor == nil {
		return nil, false
	}
	return executor, true
}
