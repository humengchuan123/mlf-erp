package app

import (
	"context"
	"errors"
	"testing"

	"github.com/mlf-erp/mlf-erp/internal/modules/approval/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/approvalintent"
)

func TestOperationExecutorExecuteApprovedPending(t *testing.T) {
	repo := newFakeOperationIntentRepo()
	seedIntent(repo, "tenant-1", "intent-1", domain.OperationIntentStatusPendingApproval)
	service := NewIntentService(repo)

	calls := 0
	gotID := ""
	executorUser := ""
	executor := NewOperationExecutor(service, func(ctx context.Context, intentID string) error {
		calls++
		gotID = intentID
		executorUser = approvalintent.ExecutorFrom(ctx)
		return service.MarkStatus(ctx, intentID, domain.OperationIntentStatusExecuted)
	})

	if err := executor.ExecuteApproved(testContext(), "intent-1", "req-1"); err != nil {
		t.Fatalf("ExecuteApproved() error = %v", err)
	}
	if calls != 1 {
		t.Fatalf("execute callback calls = %d, want 1", calls)
	}
	if gotID != "intent-1" {
		t.Fatalf("execute callback intent ID = %q, want intent-1", gotID)
	}
	if executorUser != "actor-1" {
		t.Fatalf("execute callback executor = %q, want actor-1", executorUser)
	}
	stored := repo.intents[intentKey("tenant-1", "intent-1")]
	if stored.Status != domain.OperationIntentStatusExecuted || stored.ExecutedBy != "actor-1" {
		t.Fatalf("stored intent = %+v, want executed by actor-1", stored)
	}

	// A second execution of the already executed intent is idempotent.
	if err := executor.ExecuteApproved(testContext(), "intent-1", "req-1"); err != nil {
		t.Fatalf("second ExecuteApproved() error = %v", err)
	}
	if calls != 1 {
		t.Fatalf("execute callback calls after executed = %d, want 1", calls)
	}
}

func TestOperationExecutorExecuteApprovedRejectsNonPending(t *testing.T) {
	for _, status := range []string{
		domain.OperationIntentStatusRejected,
		domain.OperationIntentStatusCancelled,
	} {
		t.Run(status, func(t *testing.T) {
			repo := newFakeOperationIntentRepo()
			seedIntent(repo, "tenant-1", "intent-1", status)
			service := NewIntentService(repo)
			calls := 0
			executor := NewOperationExecutor(service, func(context.Context, string) error {
				calls++
				return nil
			})

			err := executor.ExecuteApproved(testContext(), "intent-1", "req-1")
			if !errors.Is(err, domain.ErrOperationNotPending) {
				t.Fatalf("ExecuteApproved() error = %v, want ErrOperationNotPending", err)
			}
			if calls != 0 {
				t.Fatalf("execute callback calls = %d, want 0", calls)
			}
		})
	}
}

func TestOperationExecutorExecuteApprovedPropagatesErrors(t *testing.T) {
	t.Run("missing intent", func(t *testing.T) {
		repo := newFakeOperationIntentRepo()
		service := NewIntentService(repo)
		calls := 0
		executor := NewOperationExecutor(service, func(context.Context, string) error {
			calls++
			return nil
		})

		if err := executor.ExecuteApproved(testContext(), "missing", "req-1"); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("ExecuteApproved() error = %v, want ErrNotFound", err)
		}
		if calls != 0 {
			t.Fatalf("execute callback calls = %d, want 0", calls)
		}
	})

	t.Run("callback error", func(t *testing.T) {
		repo := newFakeOperationIntentRepo()
		seedIntent(repo, "tenant-1", "intent-1", domain.OperationIntentStatusPendingApproval)
		service := NewIntentService(repo)
		boom := errors.New("business failed")
		calls := 0
		executor := NewOperationExecutor(service, func(context.Context, string) error {
			calls++
			return boom
		})

		if err := executor.ExecuteApproved(testContext(), "intent-1", "req-1"); !errors.Is(err, boom) {
			t.Fatalf("ExecuteApproved() error = %v, want %v", err, boom)
		}
		if calls != 1 {
			t.Fatalf("execute callback calls = %d, want 1", calls)
		}
	})
}

func TestOperationExecutorRejectAndCancel(t *testing.T) {
	repo := newFakeOperationIntentRepo()
	seedIntent(repo, "tenant-1", "intent-reject", domain.OperationIntentStatusPendingApproval)
	seedIntent(repo, "tenant-1", "intent-cancel", domain.OperationIntentStatusPendingApproval)
	seedIntent(repo, "tenant-1", "intent-executed", domain.OperationIntentStatusExecuted)
	service := NewIntentService(repo)
	executor := NewOperationExecutor(service, nil)

	if err := executor.ExecuteRejected(testContext(), "intent-reject", "req-1"); err != nil {
		t.Fatalf("ExecuteRejected() error = %v", err)
	}
	if got := repo.intents[intentKey("tenant-1", "intent-reject")].Status; got != domain.OperationIntentStatusRejected {
		t.Fatalf("intent status = %q, want rejected", got)
	}
	if err := executor.ExecuteRejected(testContext(), "intent-reject", "req-1"); err != nil {
		t.Fatalf("idempotent ExecuteRejected() error = %v", err)
	}

	if err := executor.ExecuteCancelled(testContext(), "intent-cancel", "req-1"); err != nil {
		t.Fatalf("ExecuteCancelled() error = %v", err)
	}
	if got := repo.intents[intentKey("tenant-1", "intent-cancel")].Status; got != domain.OperationIntentStatusCancelled {
		t.Fatalf("intent status = %q, want cancelled", got)
	}
	if err := executor.ExecuteCancelled(testContext(), "intent-cancel", "req-1"); err != nil {
		t.Fatalf("idempotent ExecuteCancelled() error = %v", err)
	}

	if err := executor.ExecuteRejected(testContext(), "intent-executed", "req-1"); !errors.Is(err, domain.ErrOperationNotPending) {
		t.Fatalf("ExecuteRejected() executed error = %v, want ErrOperationNotPending", err)
	}
	if err := executor.ExecuteCancelled(testContext(), "intent-executed", "req-1"); !errors.Is(err, domain.ErrOperationNotPending) {
		t.Fatalf("ExecuteCancelled() executed error = %v, want ErrOperationNotPending", err)
	}
}

func TestOperationExecutorValidateCancel(t *testing.T) {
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
			executor := NewOperationExecutor(service, nil)

			err := executor.ValidateCancel(testContext(), "intent-1", "req-1")
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("ValidateCancel() error = %v, want %v", err, tt.wantErr)
			}
		})
	}

	t.Run("not found", func(t *testing.T) {
		executor := NewOperationExecutor(NewIntentService(newFakeOperationIntentRepo()), nil)
		if err := executor.ValidateCancel(testContext(), "missing", "req-1"); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("ValidateCancel() error = %v, want ErrNotFound", err)
		}
	})
}
