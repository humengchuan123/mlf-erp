package app

import (
	"context"
	"errors"
	"testing"
	"time"

	approvalapp "github.com/mlf-erp/mlf-erp/internal/modules/approval/app"
	approvaldomain "github.com/mlf-erp/mlf-erp/internal/modules/approval/domain"
	"github.com/mlf-erp/mlf-erp/internal/modules/gl/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/tenant"
)

type glReopenFakePeriodRepository struct {
	getTenant string
	getID     string
	getItem   *domain.Period
	getErr    error

	reopenCalls      int
	reopenTenant     string
	reopenOrg        string
	reopenID         string
	reopenUser       string
	reopenCodes      [3]string
	reopenApprovalID string
	reopenErr        error
}

func (f *glReopenFakePeriodRepository) List(context.Context, string, int) ([]*domain.Period, error) {
	return nil, nil
}

func (f *glReopenFakePeriodRepository) Get(_ context.Context, tenantID, id string) (*domain.Period, error) {
	f.getTenant = tenantID
	f.getID = id
	return f.getItem, f.getErr
}

func (f *glReopenFakePeriodRepository) Ensure(context.Context, string, time.Time) (*domain.Period, error) {
	return nil, nil
}

func (f *glReopenFakePeriodRepository) EnsureYear(context.Context, string, int) error {
	return nil
}

func (f *glReopenFakePeriodRepository) Close(context.Context, string, string, string, string, string, string, string) error {
	return nil
}

func (f *glReopenFakePeriodRepository) Reopen(_ context.Context, tenantID, orgID, id, userID, reversalCode, fxReopenCode, fxReversalReopenCode, approvalRequestID string) error {
	f.reopenCalls++
	f.reopenTenant = tenantID
	f.reopenOrg = orgID
	f.reopenID = id
	f.reopenUser = userID
	f.reopenCodes = [3]string{reversalCode, fxReopenCode, fxReversalReopenCode}
	f.reopenApprovalID = approvalRequestID
	return f.reopenErr
}

func (f *glReopenFakePeriodRepository) CloseYear(context.Context, string, string, int, string, string) error {
	return nil
}

func (f *glReopenFakePeriodRepository) YearCloseStatus(context.Context, string, int) (*domain.YearClose, error) {
	return nil, nil
}

type glReopenFakeCodes struct {
	calls int
}

func (f *glReopenFakeCodes) Next(_ context.Context, _, _ string) (string, error) {
	f.calls++
	return "V-" + string(rune('0'+f.calls)), nil
}

type glReopenFakeIntentRepository struct {
	intents map[string]*approvaldomain.OperationIntent
}

func newGLReopenFakeIntentRepository() *glReopenFakeIntentRepository {
	return &glReopenFakeIntentRepository{intents: make(map[string]*approvaldomain.OperationIntent)}
}

func (f *glReopenFakeIntentRepository) CreateOperationIntent(_ context.Context, intent *approvaldomain.OperationIntent) error {
	f.intents[intent.ID] = intent
	return nil
}

func (f *glReopenFakeIntentRepository) GetOperationIntent(_ context.Context, _, id string) (*approvaldomain.OperationIntent, error) {
	intent, ok := f.intents[id]
	if !ok {
		return nil, approvaldomain.ErrNotFound
	}
	copied := *intent
	copied.Payload = append([]byte(nil), intent.Payload...)
	return &copied, nil
}

func (f *glReopenFakeIntentRepository) MarkOperationIntentStatus(context.Context, string, string, string, string) error {
	return nil
}

func (f *glReopenFakeIntentRepository) HasPendingOperationIntent(context.Context, string, approvaldomain.DocumentType, string, string) (bool, error) {
	return false, nil
}

func glOperationTestContext() context.Context {
	ctx := tenant.With(context.Background(), tenant.Info{ID: "tenant-1", OrgID: "org-1"})
	return auth.WithActor(ctx, auth.Actor{
		UserID: "requester-1", TenantID: "tenant-1", OrgID: "org-1", DataScope: "self",
	})
}

func TestPeriodServicePrepareReopenDoesNotConsumeCodes(t *testing.T) {
	repo := &glReopenFakePeriodRepository{
		getItem: &domain.Period{ID: "period-1", Status: domain.PeriodStatusClosed},
	}
	codes := &glReopenFakeCodes{}
	service := NewPeriodService(repo, codes)

	period, err := service.PrepareReopen(glOperationTestContext(), " period-1 ")
	if err != nil {
		t.Fatalf("PrepareReopen() error = %v", err)
	}
	if period == nil || period.ID != "period-1" {
		t.Fatalf("PrepareReopen() = %#v, want period-1", period)
	}
	if repo.getTenant != "tenant-1" || repo.getID != "period-1" {
		t.Fatalf("Get() args = %q/%q", repo.getTenant, repo.getID)
	}
	if codes.calls != 0 {
		t.Fatalf("PrepareReopen() consumed %d codes, want 0", codes.calls)
	}

	repo.getErr = domain.ErrNotFound
	if _, err := service.PrepareReopen(glOperationTestContext(), "missing"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("PrepareReopen() missing error = %v, want ErrNotFound", err)
	}
}

func TestPeriodServiceReopenForApprovalPassesIntentAndRequester(t *testing.T) {
	repo := &glReopenFakePeriodRepository{}
	codes := &glReopenFakeCodes{}
	service := NewPeriodService(repo, codes)

	ctx := glOperationTestContext()
	if err := service.Reopen(ctx, "period-1"); err != nil {
		t.Fatalf("Reopen() error = %v", err)
	}
	if repo.reopenApprovalID != "" {
		t.Fatalf("legacy Reopen() approval ID = %q, want empty", repo.reopenApprovalID)
	}
	if codes.calls != 3 {
		t.Fatalf("legacy Reopen() code calls = %d, want 3", codes.calls)
	}

	repo.reopenCalls = 0
	execCtx := auth.WithActor(
		tenant.With(context.Background(), tenant.Info{ID: "tenant-2", OrgID: "org-2"}),
		auth.Actor{UserID: "requester-9", TenantID: "tenant-2", OrgID: "org-2", DataScope: "all"},
	)
	if err := service.ReopenForApproval(execCtx, " period-2 ", "intent-1"); err != nil {
		t.Fatalf("ReopenForApproval() error = %v", err)
	}
	if repo.reopenCalls != 1 || repo.reopenApprovalID != "intent-1" {
		t.Fatalf("ReopenForApproval() calls/approval = %d/%q", repo.reopenCalls, repo.reopenApprovalID)
	}
	if repo.reopenTenant != "tenant-2" || repo.reopenOrg != "org-2" ||
		repo.reopenID != "period-2" || repo.reopenUser != "requester-9" {
		t.Fatalf("ReopenForApproval() args = %q/%q/%q/%q",
			repo.reopenTenant, repo.reopenOrg, repo.reopenID, repo.reopenUser)
	}

	if err := service.ReopenForApproval(execCtx, "period-2", " "); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("ReopenForApproval() empty intent error = %v, want ErrInvalidInput", err)
	}
}

func TestGLPeriodOperationApprovalServiceExecuteReopen(t *testing.T) {
	seed := func(status string, documentType approvaldomain.DocumentType, payload string) *glReopenFakeIntentRepository {
		repo := newGLReopenFakeIntentRepository()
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
			approvaldomain.DocumentGLPeriodReopen,
			`{"period_id":"period-2","reason":"ignored"}`,
		)
		periodRepo := &glReopenFakePeriodRepository{}
		codes := &glReopenFakeCodes{}
		service := NewOperationApprovalService(
			approvalapp.NewIntentService(intentRepo),
			NewPeriodService(periodRepo, codes),
		)

		if err := service.ExecuteReopen(glOperationTestContext(), "intent-1"); err != nil {
			t.Fatalf("ExecuteReopen() error = %v", err)
		}
		if periodRepo.reopenCalls != 1 || periodRepo.reopenApprovalID != "intent-1" {
			t.Fatalf("Reopen() calls/approval = %d/%q", periodRepo.reopenCalls, periodRepo.reopenApprovalID)
		}
		if periodRepo.reopenTenant != "tenant-2" || periodRepo.reopenOrg != "org-2" ||
			periodRepo.reopenID != "period-2" || periodRepo.reopenUser != "requester-9" {
			t.Fatalf("Reopen() args = %q/%q/%q/%q",
				periodRepo.reopenTenant, periodRepo.reopenOrg, periodRepo.reopenID, periodRepo.reopenUser)
		}
	})

	t.Run("executed is idempotent", func(t *testing.T) {
		intentRepo := seed(
			approvaldomain.OperationIntentStatusExecuted,
			approvaldomain.DocumentGLPeriodReopen,
			`{"period_id":"period-2"}`,
		)
		periodRepo := &glReopenFakePeriodRepository{}
		service := NewOperationApprovalService(
			approvalapp.NewIntentService(intentRepo),
			NewPeriodService(periodRepo, &glReopenFakeCodes{}),
		)
		if err := service.ExecuteReopen(glOperationTestContext(), "intent-1"); err != nil {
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
				documentType: approvaldomain.DocumentGLPeriodReopen, payload: `{"period_id":"period-2"}`,
				wantErr: approvaldomain.ErrOperationNotPending,
			},
			{
				name: "wrong type", status: approvaldomain.OperationIntentStatusPendingApproval,
				documentType: approvaldomain.DocumentCostPeriodReopen, payload: `{"period_id":"period-2"}`,
				wantErr: approvaldomain.ErrOperationNotPending,
			},
			{
				name: "invalid payload", status: approvaldomain.OperationIntentStatusPendingApproval,
				documentType: approvaldomain.DocumentGLPeriodReopen, payload: `{`,
				wantErr: domain.ErrInvalidInput,
			},
			{
				name: "missing period", status: approvaldomain.OperationIntentStatusPendingApproval,
				documentType: approvaldomain.DocumentGLPeriodReopen, payload: `{}`,
				wantErr: domain.ErrInvalidInput,
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				intentRepo := seed(tt.status, tt.documentType, tt.payload)
				periodRepo := &glReopenFakePeriodRepository{}
				service := NewOperationApprovalService(
					approvalapp.NewIntentService(intentRepo),
					NewPeriodService(periodRepo, &glReopenFakeCodes{}),
				)
				if err := service.ExecuteReopen(glOperationTestContext(), "intent-1"); !errors.Is(err, tt.wantErr) {
					t.Fatalf("ExecuteReopen() error = %v, want %v", err, tt.wantErr)
				}
				if periodRepo.reopenCalls != 0 {
					t.Fatalf("Reopen() calls = %d, want 0", periodRepo.reopenCalls)
				}
			})
		}
	})
}
