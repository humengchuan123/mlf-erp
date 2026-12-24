package postgres

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mlf-erp/mlf-erp/internal/modules/finance/domain"
)

func TestMapUnallocationPendingError(t *testing.T) {
	t.Run("pending unallocation unique index maps to approval pending", func(t *testing.T) {
		err := mapUnallocationPendingError(&pgconn.PgError{
			Code:           "23505",
			ConstraintName: "finance_payment_unallocation_requests_pending_idx",
		})
		if !errors.Is(err, domain.ErrUnallocateApprovalPending) {
			t.Fatalf("mapUnallocationPendingError() = %v, want ErrUnallocateApprovalPending", err)
		}
	})

	t.Run("pending index detected from message", func(t *testing.T) {
		err := mapUnallocationPendingError(&pgconn.PgError{
			Code:    "23505",
			Message: `duplicate key value violates unique constraint "finance_payment_unallocation_requests_pending_idx"`,
		})
		if !errors.Is(err, domain.ErrUnallocateApprovalPending) {
			t.Fatalf("mapUnallocationPendingError() = %v, want ErrUnallocateApprovalPending", err)
		}
	})

	t.Run("other unique violation maps to conflict", func(t *testing.T) {
		err := mapUnallocationPendingError(&pgconn.PgError{
			Code:           "23505",
			ConstraintName: "finance_payment_unallocation_requests_tenant_id_key",
		})
		if !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("mapUnallocationPendingError() = %v, want ErrConflict", err)
		}
	})

	t.Run("check violation maps to invalid input", func(t *testing.T) {
		err := mapUnallocationPendingError(&pgconn.PgError{Code: "23514"})
		if !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("mapUnallocationPendingError() = %v, want ErrInvalidInput", err)
		}
	})

	t.Run("plain error passes through", func(t *testing.T) {
		original := errors.New("boom")
		if err := mapUnallocationPendingError(original); !errors.Is(err, original) {
			t.Fatalf("mapUnallocationPendingError() = %v, want original error", err)
		}
	})
}
