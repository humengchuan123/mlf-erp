// Package approvalintent provides transaction-scoped guards for generic
// operation approval intents.
package approvalintent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrNotFound        = errors.New("operation approval intent not found")
	ErrAlreadyExecuted = errors.New("operation approval intent already executed")
	ErrNotPending      = errors.New("operation approval intent is not pending")
)

type executorContextKey struct{}

// WithExecutor records the approval executor (approver) so business
// transactions can mark the intent executed_by with the approver identity
// while still writing business rows with the requester's identity.
func WithExecutor(ctx context.Context, userID string) context.Context {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return ctx
	}
	return context.WithValue(ctx, executorContextKey{}, userID)
}

// ExecutorFrom returns the approval executor recorded by WithExecutor.
func ExecutorFrom(ctx context.Context) string {
	userID, _ := ctx.Value(executorContextKey{}).(string)
	return userID
}

// Querier is the subset of pgx used by HasPending. Both a pool and a
// transaction satisfy it.
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

type execQuerier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// LockPending locks the intent row and verifies it is still pending and tied
// to the expected document type and source document.
func LockPending(ctx context.Context, tx pgx.Tx, tenantID, intentID, documentType, sourceID string) error {
	return lockPending(ctx, tx, tenantID, intentID, documentType, sourceID)
}

func lockPending(ctx context.Context, q rowQuerier, tenantID, intentID, documentType, sourceID string) error {
	var status string
	err := q.QueryRow(ctx, `
		SELECT status
		FROM erp.approval_operation_requests
		WHERE tenant_id = $1 AND id = $2 AND document_type = $3 AND source_id = $4
		FOR UPDATE`, tenantID, intentID, documentType, sourceID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lock approval operation intent: %w", err)
	}
	switch status {
	case "pending_approval":
		return nil
	case "executed":
		return ErrAlreadyExecuted
	default:
		return ErrNotPending
	}
}

// MarkExecuted marks a pending intent executed inside the business transaction.
func MarkExecuted(ctx context.Context, tx pgx.Tx, tenantID, intentID, userID string) error {
	return markExecuted(ctx, tx, tenantID, intentID, userID)
}

func markExecuted(ctx context.Context, q execQuerier, tenantID, intentID, userID string) error {
	if executor := ExecutorFrom(ctx); executor != "" {
		userID = executor
	}
	var executedBy any
	if strings.TrimSpace(userID) != "" {
		executedBy = userID
	}
	tag, err := q.Exec(ctx, `
		UPDATE erp.approval_operation_requests
		SET status = 'executed', executed_at = now(), executed_by = $3, updated_at = now()
		WHERE tenant_id = $1 AND id = $2 AND status = 'pending_approval'`,
		tenantID, intentID, executedBy)
	if err != nil {
		return fmt.Errorf("mark approval operation intent executed: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrNotPending
	}
	return nil
}

// HasPending reports whether another pending intent exists for the same
// document type and source document.
func HasPending(ctx context.Context, q Querier, tenantID, documentType, sourceID, excludeIntentID string) (bool, error) {
	args := []any{tenantID, documentType, sourceID}
	query := `
		SELECT EXISTS (
			SELECT 1
			FROM erp.approval_operation_requests
			WHERE tenant_id = $1
			  AND document_type = $2
			  AND source_id = $3
			  AND status = 'pending_approval'`
	if strings.TrimSpace(excludeIntentID) != "" {
		args = append(args, excludeIntentID)
		query += ` AND id <> $4`
	}
	query += `)`

	var exists bool
	if err := q.QueryRow(ctx, query, args...).Scan(&exists); err != nil {
		return false, fmt.Errorf("check pending approval operation intent: %w", err)
	}
	return exists, nil
}
