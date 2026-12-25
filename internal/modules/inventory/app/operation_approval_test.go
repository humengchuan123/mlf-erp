package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	approvalapp "github.com/mlf-erp/mlf-erp/internal/modules/approval/app"
	approvaldomain "github.com/mlf-erp/mlf-erp/internal/modules/approval/domain"
	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/tenant"
)

type inventoryOperationFakeIntentRepo struct {
	intents map[string]*approvaldomain.OperationIntent
}

func newInventoryOperationFakeIntentRepo() *inventoryOperationFakeIntentRepo {
	return &inventoryOperationFakeIntentRepo{intents: make(map[string]*approvaldomain.OperationIntent)}
}

func (f *inventoryOperationFakeIntentRepo) CreateOperationIntent(_ context.Context, intent *approvaldomain.OperationIntent) error {
	f.intents[intent.ID] = intent
	return nil
}

func (f *inventoryOperationFakeIntentRepo) GetOperationIntent(_ context.Context, _, id string) (*approvaldomain.OperationIntent, error) {
	intent, ok := f.intents[id]
	if !ok {
		return nil, approvaldomain.ErrNotFound
	}
	copied := *intent
	copied.Payload = append([]byte(nil), intent.Payload...)
	return &copied, nil
}

func (f *inventoryOperationFakeIntentRepo) MarkOperationIntentStatus(context.Context, string, string, string, string) error {
	return nil
}

func (f *inventoryOperationFakeIntentRepo) HasPendingOperationIntent(context.Context, string, approvaldomain.DocumentType, string, string) (bool, error) {
	return false, nil
}

func TestCostPeriodServicePrepareReopen(t *testing.T) {
	closed := &domain.CostPeriod{ID: "period-1", Status: domain.CostPeriodStatusClosed}
	repo := &fakeCostPeriodRepository{getItem: closed}
	service := NewCostPeriodService(repo)

	item, err := service.PrepareReopen(costTestContext(), " period-1 ", "  fix  ")
	if err != nil {
		t.Fatalf("PrepareReopen() error = %v", err)
	}
	if item == nil || item.ID != "period-1" {
		t.Fatalf("PrepareReopen() = %#v", item)
	}
	if repo.getTenant != "tenant-1" || repo.getID != "period-1" {
		t.Fatalf("Get() args = %q/%q", repo.getTenant, repo.getID)
	}
	if repo.reopenCalls != 0 {
		t.Fatalf("PrepareReopen() called Reopen %d times, want 0", repo.reopenCalls)
	}

	repo.getItem = &domain.CostPeriod{ID: "period-1", Status: domain.CostPeriodStatusOpen}
	if _, err := service.PrepareReopen(costTestContext(), "period-1", "fix"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("PrepareReopen() open period error = %v, want ErrConflict", err)
	}

	repo.getItem = nil
	repo.getErr = domain.ErrNotFound
	if _, err := service.PrepareReopen(costTestContext(), "missing", "fix"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("PrepareReopen() missing period error = %v, want ErrNotFound", err)
	}

	repo.getErr = nil
	tests := []struct {
		name   string
		id     string
		reason string
		want   error
	}{
		{name: "missing id", id: " ", reason: "fix", want: domain.ErrInvalidInput},
		{name: "missing reason", id: "period-1", reason: " ", want: domain.ErrReasonRequired},
		{name: "long reason", id: "period-1", reason: strings.Repeat("x", maxReasonLength+1), want: domain.ErrInvalidInput},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := service.PrepareReopen(costTestContext(), tt.id, tt.reason); !errors.Is(err, tt.want) {
				t.Fatalf("PrepareReopen() error = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestCostPeriodServiceReopenForApproval(t *testing.T) {
	repo := &fakeCostPeriodRepository{
		reopenItem: &domain.CostPeriod{ID: "period-1", Status: domain.CostPeriodStatusOpen},
	}
	service := NewCostPeriodService(repo)

	if err := service.ReopenForApproval(
		costTestContext(), " period-1 ", "  fix snapshot  ", " intent-1 ",
	); err != nil {
		t.Fatalf("ReopenForApproval() error = %v", err)
	}
	if repo.reopenCalls != 1 {
		t.Fatalf("repo.Reopen() calls = %d, want 1", repo.reopenCalls)
	}
	if repo.reopenID != "period-1" || repo.reopenReason != "fix snapshot" ||
		repo.reopenApprovalID != "intent-1" || repo.reopenUser != "user-1" {
		t.Fatalf("Reopen() args = %q/%q/%q/%q",
			repo.reopenID, repo.reopenReason, repo.reopenApprovalID, repo.reopenUser)
	}

	repo.reopenCalls = 0
	if err := service.ReopenForApproval(costTestContext(), "period-1", "fix", " "); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("ReopenForApproval() empty intent error = %v, want ErrInvalidInput", err)
	}
	if repo.reopenCalls != 0 {
		t.Fatalf("repo.Reopen() calls = %d, want 0", repo.reopenCalls)
	}
}

func TestInventoryCostPeriodOperationApprovalServiceExecuteReopen(t *testing.T) {
	seed := func(status string, documentType approvaldomain.DocumentType, payload string) *inventoryOperationFakeIntentRepo {
		repo := newInventoryOperationFakeIntentRepo()
		repo.intents["intent-1"] = &approvaldomain.OperationIntent{
			ID:           "intent-1",
			TenantID:     "tenant-2",
			OrgID:        "org-2",
			DocumentType: documentType,
			SourceID:     "period-2",
			Status:       status,
			CreatedBy:    "requester-9",
			Payload:      []byte(payload),
		}
		return repo
	}

	t.Run("pending executes with requester context", func(t *testing.T) {
		intentRepo := seed(
			approvaldomain.OperationIntentStatusPendingApproval,
			approvaldomain.DocumentCostPeriodReopen,
			`{"period_id":"period-2","reason":"fix snapshot"}`,
		)
		periodRepo := &fakeCostPeriodRepository{
			reopenItem: &domain.CostPeriod{ID: "period-2", Status: domain.CostPeriodStatusOpen},
		}
		service := NewOperationApprovalService(
			approvalapp.NewIntentService(intentRepo),
			NewCostPeriodService(periodRepo),
		)

		if err := service.ExecuteReopen(costTestContext(), "intent-1"); err != nil {
			t.Fatalf("ExecuteReopen() error = %v", err)
		}
		if periodRepo.reopenCalls != 1 {
			t.Fatalf("Reopen() calls = %d, want 1", periodRepo.reopenCalls)
		}
		if periodRepo.reopenTenant != "tenant-2" || periodRepo.reopenID != "period-2" ||
			periodRepo.reopenUser != "requester-9" || periodRepo.reopenReason != "fix snapshot" ||
			periodRepo.reopenApprovalID != "intent-1" {
			t.Fatalf("Reopen() args = tenant %q id %q user %q reason %q approval %q",
				periodRepo.reopenTenant, periodRepo.reopenID, periodRepo.reopenUser,
				periodRepo.reopenReason, periodRepo.reopenApprovalID)
		}
		if periodRepo.reopenFilter.OrgID != "org-2" || periodRepo.reopenFilter.DataScope != "all" ||
			periodRepo.reopenFilter.UserID != "requester-9" {
			t.Fatalf("Reopen() filter = %#v", periodRepo.reopenFilter)
		}
		info, _ := tenant.From(periodRepo.reopenCtx)
		actor, _ := auth.ActorFrom(periodRepo.reopenCtx)
		if info.ID != "tenant-2" || info.OrgID != "org-2" ||
			actor.UserID != "requester-9" || actor.OrgID != "org-2" || actor.DataScope != "all" {
			t.Fatalf("Reopen() context = tenant %+v actor %+v", info, actor)
		}
	})

	t.Run("executed is idempotent", func(t *testing.T) {
		intentRepo := seed(
			approvaldomain.OperationIntentStatusExecuted,
			approvaldomain.DocumentCostPeriodReopen,
			`{"period_id":"period-2","reason":"fix"}`,
		)
		periodRepo := &fakeCostPeriodRepository{}
		service := NewOperationApprovalService(
			approvalapp.NewIntentService(intentRepo),
			NewCostPeriodService(periodRepo),
		)
		if err := service.ExecuteReopen(costTestContext(), "intent-1"); err != nil {
			t.Fatalf("ExecuteReopen() error = %v", err)
		}
		if periodRepo.reopenCalls != 0 {
			t.Fatalf("Reopen() calls = %d, want 0", periodRepo.reopenCalls)
		}
	})

	t.Run("non pending, wrong type and invalid payload rejected", func(t *testing.T) {
		tests := []struct {
			name         string
			status       string
			documentType approvaldomain.DocumentType
			payload      string
			wantErr      error
		}{
			{
				name: "rejected", status: approvaldomain.OperationIntentStatusRejected,
				documentType: approvaldomain.DocumentCostPeriodReopen,
				payload:      `{"period_id":"period-2","reason":"fix"}`,
				wantErr:      approvaldomain.ErrOperationNotPending,
			},
			{
				name: "wrong type", status: approvaldomain.OperationIntentStatusPendingApproval,
				documentType: approvaldomain.DocumentGLPeriodReopen,
				payload:      `{"period_id":"period-2","reason":"fix"}`,
				wantErr:      approvaldomain.ErrOperationNotPending,
			},
			{
				name: "invalid payload", status: approvaldomain.OperationIntentStatusPendingApproval,
				documentType: approvaldomain.DocumentCostPeriodReopen, payload: `{`,
				wantErr: domain.ErrInvalidInput,
			},
			{
				name: "missing period", status: approvaldomain.OperationIntentStatusPendingApproval,
				documentType: approvaldomain.DocumentCostPeriodReopen, payload: `{"reason":"fix"}`,
				wantErr: domain.ErrInvalidInput,
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				intentRepo := seed(tt.status, tt.documentType, tt.payload)
				periodRepo := &fakeCostPeriodRepository{}
				service := NewOperationApprovalService(
					approvalapp.NewIntentService(intentRepo),
					NewCostPeriodService(periodRepo),
				)
				if err := service.ExecuteReopen(costTestContext(), "intent-1"); !errors.Is(err, tt.wantErr) {
					t.Fatalf("ExecuteReopen() error = %v, want %v", err, tt.wantErr)
				}
				if periodRepo.reopenCalls != 0 {
					t.Fatalf("Reopen() calls = %d, want 0", periodRepo.reopenCalls)
				}
			})
		}
	})
}
