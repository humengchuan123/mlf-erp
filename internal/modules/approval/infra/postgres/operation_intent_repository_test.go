package postgres

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mlf-erp/mlf-erp/internal/modules/approval/domain"
)

func TestMapOperationIntentCreateError(t *testing.T) {
	t.Run("pending intent unique index maps to operation pending", func(t *testing.T) {
		err := mapOperationIntentCreateError(&pgconn.PgError{
			Code:           "23505",
			ConstraintName: "approval_operation_requests_pending_idx",
		})
		if !errors.Is(err, domain.ErrOperationPending) {
			t.Fatalf("mapOperationIntentCreateError() = %v, want ErrOperationPending", err)
		}
	})

	t.Run("pending index detected from message", func(t *testing.T) {
		err := mapOperationIntentCreateError(&pgconn.PgError{
			Code:    "23505",
			Message: `duplicate key value violates unique constraint "approval_operation_requests_pending_idx"`,
		})
		if !errors.Is(err, domain.ErrOperationPending) {
			t.Fatalf("mapOperationIntentCreateError() = %v, want ErrOperationPending", err)
		}
	})

	t.Run("other unique violation passes through", func(t *testing.T) {
		original := &pgconn.PgError{
			Code:           "23505",
			ConstraintName: "approval_operation_requests_tenant_id_key",
		}
		err := mapOperationIntentCreateError(original)
		if errors.Is(err, domain.ErrOperationPending) {
			t.Fatalf("mapOperationIntentCreateError() = %v, must not map to ErrOperationPending", err)
		}
		if !errors.Is(err, original) {
			t.Fatalf("mapOperationIntentCreateError() = %v, want original error", err)
		}
	})

	t.Run("plain error passes through", func(t *testing.T) {
		original := errors.New("boom")
		if err := mapOperationIntentCreateError(original); !errors.Is(err, original) {
			t.Fatalf("mapOperationIntentCreateError() = %v, want original error", err)
		}
	})
}
