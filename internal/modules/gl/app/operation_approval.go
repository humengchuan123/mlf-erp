package app

import (
	"context"
	"encoding/json"
	"strings"

	approvalapp "github.com/mlf-erp/mlf-erp/internal/modules/approval/app"
	approvaldomain "github.com/mlf-erp/mlf-erp/internal/modules/approval/domain"
	"github.com/mlf-erp/mlf-erp/internal/modules/gl/domain"
)

// OperationApprovalService executes approved GL period reopen intents by
// replaying the stored request under the requester's identity.
type OperationApprovalService struct {
	intents *approvalapp.IntentService
	periods *PeriodService
}

func NewOperationApprovalService(intents *approvalapp.IntentService, periods *PeriodService) *OperationApprovalService {
	return &OperationApprovalService{intents: intents, periods: periods}
}

type periodReopenPayload struct {
	PeriodID string `json:"period_id"`
}

func (s *OperationApprovalService) ExecuteReopen(ctx context.Context, intentID string) error {
	intent, err := s.intents.Get(ctx, intentID)
	if err != nil {
		return err
	}
	if intent.DocumentType != approvaldomain.DocumentGLPeriodReopen {
		return approvaldomain.ErrOperationNotPending
	}
	switch intent.Status {
	case approvaldomain.OperationIntentStatusExecuted:
		return nil
	case approvaldomain.OperationIntentStatusPendingApproval:
	default:
		return approvaldomain.ErrOperationNotPending
	}

	var payload periodReopenPayload
	if err := json.Unmarshal(intent.Payload, &payload); err != nil {
		return domain.ErrInvalidInput
	}
	periodID := strings.TrimSpace(payload.PeriodID)
	if periodID == "" {
		return domain.ErrInvalidInput
	}
	execCtx := approvalapp.RequesterContext(ctx, intent)
	return s.periods.ReopenForApproval(execCtx, periodID, intent.ID)
}
