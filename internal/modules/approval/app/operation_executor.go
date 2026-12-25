package app

import (
	"context"

	"github.com/mlf-erp/mlf-erp/internal/modules/approval/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/approvalintent"
)

// OperationExecutor applies a generic operation approval intent by delegating
// to the owning business module. The execute callback receives the intent ID
// and replays the stored payload, marking the intent executed in the same
// business transaction.
type OperationExecutor struct {
	intents *IntentService
	execute func(ctx context.Context, intentID string) error
}

var (
	_ Executor       = (*OperationExecutor)(nil)
	_ CancelExecutor = (*OperationExecutor)(nil)
	_ CancelGuard    = (*OperationExecutor)(nil)
)

func NewOperationExecutor(intents *IntentService, execute func(ctx context.Context, intentID string) error) *OperationExecutor {
	return &OperationExecutor{intents: intents, execute: execute}
}

func (e *OperationExecutor) ExecuteApproved(ctx context.Context, documentID, requestID string) error {
	intent, err := e.intents.Get(ctx, documentID)
	if err != nil {
		return err
	}
	switch intent.Status {
	case domain.OperationIntentStatusExecuted:
		return nil
	case domain.OperationIntentStatusPendingApproval:
	default:
		return domain.ErrOperationNotPending
	}
	if e.execute == nil {
		return nil
	}
	ctx = approvalintent.WithExecutor(ctx, currentUserID(ctx))
	return e.execute(ctx, documentID)
}

func (e *OperationExecutor) ExecuteRejected(ctx context.Context, documentID, requestID string) error {
	return e.intents.Reject(ctx, documentID)
}

func (e *OperationExecutor) ExecuteCancelled(ctx context.Context, documentID, requestID string) error {
	return e.intents.Cancel(ctx, documentID)
}

func (e *OperationExecutor) ValidateCancel(ctx context.Context, documentID, requestID string) error {
	return e.intents.ValidateCancel(ctx, documentID)
}
