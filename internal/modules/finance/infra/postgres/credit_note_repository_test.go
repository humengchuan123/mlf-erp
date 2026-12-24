package postgres

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mlf-erp/mlf-erp/internal/modules/finance/domain"
)

func TestMapRefundPendingError(t *testing.T) {
	t.Run("pending refund unique index maps to approval pending", func(t *testing.T) {
		err := mapRefundPendingError(&pgconn.PgError{
			Code:           "23505",
			ConstraintName: "finance_credit_note_refunds_pending_idx",
		})
		if !errors.Is(err, domain.ErrRefundApprovalPending) {
			t.Fatalf("mapRefundPendingError() = %v, want ErrRefundApprovalPending", err)
		}
	})

	t.Run("pending index detected from message", func(t *testing.T) {
		err := mapRefundPendingError(&pgconn.PgError{
			Code:    "23505",
			Message: `duplicate key value violates unique constraint "finance_credit_note_refunds_pending_idx"`,
		})
		if !errors.Is(err, domain.ErrRefundApprovalPending) {
			t.Fatalf("mapRefundPendingError() = %v, want ErrRefundApprovalPending", err)
		}
	})

	t.Run("other unique violation maps to conflict", func(t *testing.T) {
		err := mapRefundPendingError(&pgconn.PgError{
			Code:           "23505",
			ConstraintName: "finance_credit_note_refunds_tenant_code_key",
		})
		if !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("mapRefundPendingError() = %v, want ErrConflict", err)
		}
	})

	t.Run("check violation maps to invalid input", func(t *testing.T) {
		err := mapRefundPendingError(&pgconn.PgError{Code: "23514"})
		if !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("mapRefundPendingError() = %v, want ErrInvalidInput", err)
		}
	})

	t.Run("plain error passes through", func(t *testing.T) {
		original := errors.New("boom")
		if err := mapRefundPendingError(original); !errors.Is(err, original) {
			t.Fatalf("mapRefundPendingError() = %v, want original error", err)
		}
	})
}
