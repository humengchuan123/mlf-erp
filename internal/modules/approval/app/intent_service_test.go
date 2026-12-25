package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/mlf-erp/mlf-erp/internal/modules/approval/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/tenant"
	"github.com/shopspring/decimal"
)

type markIntentCall struct {
	tenantID string
	id       string
	status   string
	userID   string
}

type fakeOperationIntentRepo struct {
	intents map[string]*domain.OperationIntent

	createErr     error
	getErr        error
	markErr       error
	hasPendingErr error

	createCalls   int
	markCalls     []markIntentCall
	lastGetTenant string

	hasPendingCalls   int
	hasPendingTenant  string
	hasPendingType    domain.DocumentType
	hasPendingSource  string
	hasPendingExclude string
	hasPendingResult  bool
}

func newFakeOperationIntentRepo() *fakeOperationIntentRepo {
	return &fakeOperationIntentRepo{intents: make(map[string]*domain.OperationIntent)}
}

func intentKey(tenantID, id string) string {
	return tenantID + "/" + id
}

func cloneIntent(intent *domain.OperationIntent) *domain.OperationIntent {
	if intent == nil {
		return nil
	}
	copied := *intent
	copied.Payload = append([]byte(nil), intent.Payload...)
	return &copied
}

func (r *fakeOperationIntentRepo) CreateOperationIntent(_ context.Context, intent *domain.OperationIntent) error {
	r.createCalls++
	if r.createErr != nil {
		return r.createErr
	}
	if intent.Status == domain.OperationIntentStatusPendingApproval {
		for _, existing := range r.intents {
			if existing.TenantID == intent.TenantID &&
				existing.DocumentType == intent.DocumentType &&
				existing.SourceID == intent.SourceID &&
				existing.Status == domain.OperationIntentStatusPendingApproval {
				return domain.ErrOperationPending
			}
		}
	}
	r.intents[intentKey(intent.TenantID, intent.ID)] = cloneIntent(intent)
	return nil
}

func (r *fakeOperationIntentRepo) GetOperationIntent(_ context.Context, tenantID, id string) (*domain.OperationIntent, error) {
	r.lastGetTenant = tenantID
	if r.getErr != nil {
		return nil, r.getErr
	}
	intent, ok := r.intents[intentKey(tenantID, id)]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return cloneIntent(intent), nil
}

func (r *fakeOperationIntentRepo) MarkOperationIntentStatus(_ context.Context, tenantID, id, status, userID string) error {
	r.markCalls = append(r.markCalls, markIntentCall{
		tenantID: tenantID, id: id, status: status, userID: userID,
	})
	if r.markErr != nil {
		return r.markErr
	}
	switch status {
	case domain.OperationIntentStatusExecuted,
		domain.OperationIntentStatusRejected,
		domain.OperationIntentStatusCancelled:
	default:
		return domain.ErrInvalidStatus
	}
	intent, ok := r.intents[intentKey(tenantID, id)]
	if !ok {
		return domain.ErrNotFound
	}
	if intent.Status == status {
		return nil
	}
	if intent.Status != domain.OperationIntentStatusPendingApproval {
		return domain.ErrOperationNotPending
	}
	intent.Status = status
	if status == domain.OperationIntentStatusExecuted {
		now := time.Now()
		intent.ExecutedAt = &now
		intent.ExecutedBy = userID
	}
	return nil
}

func (r *fakeOperationIntentRepo) HasPendingOperationIntent(_ context.Context, tenantID string, documentType domain.DocumentType, sourceID, excludeIntentID string) (bool, error) {
	r.hasPendingCalls++
	r.hasPendingTenant = tenantID
	r.hasPendingType = documentType
	r.hasPendingSource = sourceID
	r.hasPendingExclude = excludeIntentID
	if r.hasPendingErr != nil {
		return false, r.hasPendingErr
	}
	return r.hasPendingResult, nil
}

func seedIntent(repo *fakeOperationIntentRepo, tenantID, id, status string) *domain.OperationIntent {
	intent := &domain.OperationIntent{
		ID:                  id,
		TenantID:            tenantID,
		OrgID:               "org-1",
		DocumentType:        domain.DocumentSalesShipment,
		SourceID:            "source-1",
		DocumentCode:        "SO-001",
		Currency:            "CNY",
		RequestedAmount:     decimal.RequireFromString("100.0000"),
		RequestedBaseAmount: decimal.RequireFromString("100.0000"),
		Payload:             []byte(`{"order_id":"source-1"}`),
		Status:              status,
		CreatedBy:           "requester-1",
		CreatedAt:           time.Unix(1700000000, 0),
	}
	repo.intents[intentKey(tenantID, id)] = intent
	return intent
}

func validCreateIntentInput() CreateIntentInput {
	return CreateIntentInput{
		TenantID:            "tenant-1",
		RequestedBy:         "requester-1",
		OrgID:               "org-1",
		DocumentType:        domain.DocumentSalesShipment,
		SourceID:            "source-1",
		DocumentCode:        "SO-001",
		Currency:            "CNY",
		RequestedAmount:     decimal.RequireFromString("125.5000"),
		RequestedBaseAmount: decimal.RequireFromString("100.2500"),
		Reason:              "urgent shipment",
		Payload:             []byte(`{"order_id":"source-1","lines":[]}`),
	}
}

func TestIntentServiceCreate(t *testing.T) {
	repo := newFakeOperationIntentRepo()
	service := NewIntentService(repo)
	input := validCreateIntentInput()

	intent, err := service.Create(testContext(), input)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if _, err := uuid.Parse(intent.ID); err != nil {
		t.Fatalf("Create() ID = %q, want UUID: %v", intent.ID, err)
	}
	if intent.TenantID != "tenant-1" || intent.OrgID != "org-1" || intent.CreatedBy != "requester-1" {
		t.Fatalf("Create() tenant/org/creator = %q/%q/%q", intent.TenantID, intent.OrgID, intent.CreatedBy)
	}
	if intent.DocumentType != domain.DocumentSalesShipment || intent.SourceID != "source-1" || intent.DocumentCode != "SO-001" {
		t.Fatalf("Create() document fields = %+v", intent)
	}
	if intent.Currency != "CNY" || !intent.RequestedAmount.Equal(decimal.RequireFromString("125.5000")) ||
		!intent.RequestedBaseAmount.Equal(decimal.RequireFromString("100.2500")) {
		t.Fatalf("Create() amount fields = %s %s %s", intent.Currency, intent.RequestedAmount, intent.RequestedBaseAmount)
	}
	if intent.Reason != "urgent shipment" || string(intent.Payload) != `{"order_id":"source-1","lines":[]}` {
		t.Fatalf("Create() reason/payload = %q/%s", intent.Reason, intent.Payload)
	}
	if intent.Status != domain.OperationIntentStatusPendingApproval {
		t.Fatalf("Create() status = %q, want pending_approval", intent.Status)
	}
	if intent.CreatedAt.IsZero() {
		t.Fatal("Create() did not set CreatedAt")
	}
	if intent.ExecutedAt != nil || intent.ExecutedBy != "" {
		t.Fatalf("Create() execution fields = %v/%q, want empty", intent.ExecutedAt, intent.ExecutedBy)
	}
	if repo.createCalls != 1 {
		t.Fatalf("CreateOperationIntent() calls = %d, want 1", repo.createCalls)
	}
	stored := repo.intents[intentKey("tenant-1", intent.ID)]
	if stored == nil {
		t.Fatal("intent was not stored")
	}

	input.Payload[0] = 'X'
	if intent.Payload[0] == 'X' {
		t.Fatal("Create() did not copy payload")
	}
}

func TestIntentServiceCreateDefaultsPayloadAndContextIdentity(t *testing.T) {
	repo := newFakeOperationIntentRepo()
	service := NewIntentService(repo)
	input := validCreateIntentInput()
	input.TenantID = ""
	input.RequestedBy = ""
	input.Payload = nil

	intent, err := service.Create(testContext(), input)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if intent.TenantID != "tenant-1" || intent.CreatedBy != "actor-1" {
		t.Fatalf("Create() fallback tenant/creator = %q/%q, want tenant-1/actor-1", intent.TenantID, intent.CreatedBy)
	}
	if string(intent.Payload) != "{}" {
		t.Fatalf("Create() default payload = %s, want {}", intent.Payload)
	}
}

func TestIntentServiceCreatePendingExists(t *testing.T) {
	repo := newFakeOperationIntentRepo()
	service := NewIntentService(repo)
	input := validCreateIntentInput()

	if _, err := service.Create(testContext(), input); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if _, err := service.Create(testContext(), input); !errors.Is(err, domain.ErrOperationPending) {
		t.Fatalf("second Create() error = %v, want ErrOperationPending", err)
	}

	repo.createErr = domain.ErrOperationPending
	input.SourceID = "source-2"
	if _, err := service.Create(testContext(), input); !errors.Is(err, domain.ErrOperationPending) {
		t.Fatalf("Create() repository error = %v, want ErrOperationPending", err)
	}
}

func TestIntentServiceCreatePropagatesRepositoryError(t *testing.T) {
	repo := newFakeOperationIntentRepo()
	repo.createErr = errors.New("insert failed")
	service := NewIntentService(repo)

	if _, err := service.Create(testContext(), validCreateIntentInput()); !errors.Is(err, repo.createErr) {
		t.Fatalf("Create() error = %v, want repository error", err)
	}
}

func TestIntentServiceGet(t *testing.T) {
	repo := newFakeOperationIntentRepo()
	seedIntent(repo, "tenant-1", "intent-1", domain.OperationIntentStatusPendingApproval)
	service := NewIntentService(repo)

	intent, err := service.Get(testContext(), "intent-1")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if intent.ID != "intent-1" || intent.TenantID != "tenant-1" {
		t.Fatalf("Get() = %+v, want intent-1/tenant-1", intent)
	}
	if repo.lastGetTenant != "tenant-1" {
		t.Fatalf("GetOperationIntent() tenant = %q, want tenant-1", repo.lastGetTenant)
	}

	if _, err := service.Get(testContext(), "missing"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("Get() missing error = %v, want ErrNotFound", err)
	}

	getErr := errors.New("get failed")
	repo.getErr = getErr
	if _, err := service.Get(testContext(), "intent-1"); !errors.Is(err, getErr) {
		t.Fatalf("Get() repository error = %v, want %v", err, getErr)
	}
}

func TestIntentServiceMarkStatusStateMachine(t *testing.T) {
	repo := newFakeOperationIntentRepo()
	seedIntent(repo, "tenant-1", "intent-1", domain.OperationIntentStatusPendingApproval)
	service := NewIntentService(repo)

	if err := service.MarkStatus(testContext(), "intent-1", domain.OperationIntentStatusExecuted); err != nil {
		t.Fatalf("MarkStatus() error = %v", err)
	}
	if len(repo.markCalls) != 1 {
		t.Fatalf("MarkOperationIntentStatus() calls = %d, want 1", len(repo.markCalls))
	}
	call := repo.markCalls[0]
	if call.tenantID != "tenant-1" || call.id != "intent-1" || call.status != domain.OperationIntentStatusExecuted || call.userID != "actor-1" {
		t.Fatalf("MarkOperationIntentStatus() call = %+v", call)
	}
	stored := repo.intents[intentKey("tenant-1", "intent-1")]
	if stored.Status != domain.OperationIntentStatusExecuted || stored.ExecutedAt == nil || stored.ExecutedBy != "actor-1" {
		t.Fatalf("stored intent = %+v, want executed with audit fields", stored)
	}

	if err := service.MarkStatus(testContext(), "intent-1", domain.OperationIntentStatusExecuted); err != nil {
		t.Fatalf("idempotent MarkStatus() error = %v", err)
	}
	if err := service.MarkStatus(testContext(), "intent-1", domain.OperationIntentStatusRejected); !errors.Is(err, domain.ErrOperationNotPending) {
		t.Fatalf("MarkStatus() after executed error = %v, want ErrOperationNotPending", err)
	}
	if err := service.MarkStatus(testContext(), "missing", domain.OperationIntentStatusCancelled); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("MarkStatus() missing error = %v, want ErrNotFound", err)
	}
	if err := service.MarkStatus(testContext(), "intent-1", "bogus"); !errors.Is(err, domain.ErrInvalidStatus) {
		t.Fatalf("MarkStatus() invalid status error = %v, want ErrInvalidStatus", err)
	}

	markErr := errors.New("mark failed")
	repo.markErr = markErr
	if err := service.MarkStatus(testContext(), "intent-1", domain.OperationIntentStatusExecuted); !errors.Is(err, markErr) {
		t.Fatalf("MarkStatus() repository error = %v, want %v", err, markErr)
	}
}

func TestIntentServiceRejectAndCancel(t *testing.T) {
	repo := newFakeOperationIntentRepo()
	seedIntent(repo, "tenant-1", "intent-reject", domain.OperationIntentStatusPendingApproval)
	seedIntent(repo, "tenant-1", "intent-cancel", domain.OperationIntentStatusPendingApproval)
	seedIntent(repo, "tenant-1", "intent-executed", domain.OperationIntentStatusExecuted)
	service := NewIntentService(repo)

	if err := service.Reject(testContext(), "intent-reject"); err != nil {
		t.Fatalf("Reject() error = %v", err)
	}
	if got := repo.intents[intentKey("tenant-1", "intent-reject")].Status; got != domain.OperationIntentStatusRejected {
		t.Fatalf("rejected status = %q, want rejected", got)
	}
	if err := service.Reject(testContext(), "intent-reject"); err != nil {
		t.Fatalf("idempotent Reject() error = %v", err)
	}

	if err := service.Cancel(testContext(), "intent-cancel"); err != nil {
		t.Fatalf("Cancel() error = %v", err)
	}
	if got := repo.intents[intentKey("tenant-1", "intent-cancel")].Status; got != domain.OperationIntentStatusCancelled {
		t.Fatalf("cancelled status = %q, want cancelled", got)
	}
	if err := service.Cancel(testContext(), "intent-cancel"); err != nil {
		t.Fatalf("idempotent Cancel() error = %v", err)
	}

	if err := service.Reject(testContext(), "intent-executed"); !errors.Is(err, domain.ErrOperationNotPending) {
		t.Fatalf("Reject() executed error = %v, want ErrOperationNotPending", err)
	}
	if err := service.Cancel(testContext(), "intent-executed"); !errors.Is(err, domain.ErrOperationNotPending) {
		t.Fatalf("Cancel() executed error = %v, want ErrOperationNotPending", err)
	}

	for _, call := range repo.markCalls[:2] {
		if call.userID != "actor-1" || call.tenantID != "tenant-1" {
			t.Fatalf("Reject/Cancel call = %+v, want actor-1/tenant-1", call)
		}
	}
}

func TestIntentServiceValidateCancel(t *testing.T) {
	tests := []struct {
		name    string
		status  string
		wantErr error
	}{
		{name: "pending", status: domain.OperationIntentStatusPendingApproval},
		{name: "cancelled", status: domain.OperationIntentStatusCancelled},
		{name: "executed", status: domain.OperationIntentStatusExecuted, wantErr: domain.ErrInvalidStatus},
		{name: "rejected", status: domain.OperationIntentStatusRejected, wantErr: domain.ErrInvalidStatus},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeOperationIntentRepo()
			seedIntent(repo, "tenant-1", "intent-1", tt.status)
			service := NewIntentService(repo)

			err := service.ValidateCancel(testContext(), "intent-1")
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("ValidateCancel() error = %v, want %v", err, tt.wantErr)
			}
			if len(repo.markCalls) != 0 {
				t.Fatalf("ValidateCancel() wrote status calls = %d, want 0", len(repo.markCalls))
			}
		})
	}

	t.Run("not found", func(t *testing.T) {
		service := NewIntentService(newFakeOperationIntentRepo())
		if err := service.ValidateCancel(testContext(), "missing"); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("ValidateCancel() error = %v, want ErrNotFound", err)
		}
	})
}

func TestIntentServiceHasPending(t *testing.T) {
	repo := newFakeOperationIntentRepo()
	repo.hasPendingResult = true
	service := NewIntentService(repo)

	pending, err := service.HasPending(testContext(), domain.DocumentSalesShipment, "source-1", "exclude-1")
	if err != nil {
		t.Fatalf("HasPending() error = %v", err)
	}
	if !pending {
		t.Fatal("HasPending() = false, want true")
	}
	if repo.hasPendingCalls != 1 {
		t.Fatalf("HasPendingOperationIntent() calls = %d, want 1", repo.hasPendingCalls)
	}
	if repo.hasPendingTenant != "tenant-1" ||
		repo.hasPendingType != domain.DocumentSalesShipment ||
		repo.hasPendingSource != "source-1" ||
		repo.hasPendingExclude != "exclude-1" {
		t.Fatalf("HasPendingOperationIntent() args = tenant %q type %q source %q exclude %q",
			repo.hasPendingTenant, repo.hasPendingType, repo.hasPendingSource, repo.hasPendingExclude)
	}

	hasErr := errors.New("has pending failed")
	repo.hasPendingErr = hasErr
	if _, err := service.HasPending(testContext(), domain.DocumentSalesShipment, "source-1", ""); !errors.Is(err, hasErr) {
		t.Fatalf("HasPending() repository error = %v, want %v", err, hasErr)
	}
}

func TestRequesterContext(t *testing.T) {
	intent := &domain.OperationIntent{
		ID:        "intent-1",
		TenantID:  "tenant-2",
		OrgID:     "org-2",
		CreatedBy: "requester-9",
	}
	base := testContext()

	check := func(t *testing.T, ctx context.Context) {
		t.Helper()
		info, ok := tenant.From(ctx)
		if !ok || info.ID != "tenant-2" || info.OrgID != "org-2" {
			t.Fatalf("tenant.From() = %+v, %v, want tenant-2/org-2", info, ok)
		}
		actor, ok := auth.ActorFrom(ctx)
		if !ok {
			t.Fatal("auth.ActorFrom() missing actor")
		}
		if actor.UserID != "requester-9" || actor.TenantID != "tenant-2" ||
			actor.OrgID != "org-2" || actor.DataScope != "all" {
			t.Fatalf("auth.ActorFrom() = %+v, want requester identity with all scope", actor)
		}
	}

	t.Run("package function", func(t *testing.T) {
		check(t, RequesterContext(base, intent))
	})
	t.Run("service method", func(t *testing.T) {
		service := NewIntentService(newFakeOperationIntentRepo())
		check(t, service.RequesterContext(base, intent))
	})
	t.Run("original context is unchanged", func(t *testing.T) {
		_ = RequesterContext(base, intent)
		info, _ := tenant.From(base)
		actor, _ := auth.ActorFrom(base)
		if info.ID != "tenant-1" || actor.UserID != "actor-1" {
			t.Fatalf("base context mutated: tenant=%+v actor=%+v", info, actor)
		}
	})
}
