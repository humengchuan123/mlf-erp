package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mlf-erp/mlf-erp/internal/modules/approval/domain"
	"github.com/shopspring/decimal"
)

type OperationIntentRepository struct {
	db *pgxpool.Pool
}

func NewOperationIntentRepository(db *pgxpool.Pool) *OperationIntentRepository {
	return &OperationIntentRepository{db: db}
}

func (r *OperationIntentRepository) CreateOperationIntent(ctx context.Context, intent *domain.OperationIntent) error {
	if intent.CreatedAt.IsZero() {
		intent.CreatedAt = time.Now()
	}
	payload := intent.Payload
	if len(payload) == 0 {
		payload = []byte("{}")
	}

	err := r.db.QueryRow(ctx, `
		INSERT INTO erp.approval_operation_requests (
			id, tenant_id, org_id, document_type, source_id, document_code,
			currency, requested_amount, requested_base_amount, reason, payload,
			status, created_by, created_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11::jsonb,$12,$13,$14)
		RETURNING created_at`,
		intent.ID, intent.TenantID, intent.OrgID, string(intent.DocumentType),
		intent.SourceID, intent.DocumentCode, intent.Currency,
		intent.RequestedAmount.String(), intent.RequestedBaseAmount.String(),
		intent.Reason, payload, intent.Status, intent.CreatedBy, intent.CreatedAt,
	).Scan(&intent.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert approval operation intent: %w", mapOperationIntentCreateError(err))
	}
	return nil
}

func (r *OperationIntentRepository) GetOperationIntent(ctx context.Context, tenantID, id string) (*domain.OperationIntent, error) {
	parsed, err := uuid.Parse(strings.TrimSpace(id))
	if err != nil {
		return nil, domain.ErrNotFound
	}
	return scanOperationIntent(r.db.QueryRow(ctx, operationIntentSelectSQL+`
		WHERE tenant_id = $1 AND id = $2`, tenantID, parsed.String()))
}

func (r *OperationIntentRepository) MarkOperationIntentStatus(ctx context.Context, tenantID, id, status, userID string) error {
	switch status {
	case domain.OperationIntentStatusExecuted,
		domain.OperationIntentStatusRejected,
		domain.OperationIntentStatusCancelled:
	default:
		return domain.ErrInvalidStatus
	}
	parsed, err := uuid.Parse(strings.TrimSpace(id))
	if err != nil {
		return domain.ErrNotFound
	}
	id = parsed.String()

	var tag pgconn.CommandTag
	if status == domain.OperationIntentStatusExecuted {
		tag, err = r.db.Exec(ctx, `
			UPDATE erp.approval_operation_requests
			SET status = $3, executed_at = now(), executed_by = $4, updated_at = now()
			WHERE tenant_id = $1 AND id = $2 AND status = 'pending_approval'`,
			tenantID, id, status, nullableUUID(userID))
	} else {
		tag, err = r.db.Exec(ctx, `
			UPDATE erp.approval_operation_requests
			SET status = $3, updated_at = now()
			WHERE tenant_id = $1 AND id = $2 AND status = 'pending_approval'`,
			tenantID, id, status)
	}
	if err != nil {
		return fmt.Errorf("mark approval operation intent status: %w", err)
	}
	if tag.RowsAffected() == 1 {
		return nil
	}

	var current string
	err = r.db.QueryRow(ctx, `
		SELECT status FROM erp.approval_operation_requests
		WHERE tenant_id = $1 AND id = $2`, tenantID, id).Scan(&current)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("load approval operation intent status: %w", err)
	}
	if current == status {
		return nil
	}
	return domain.ErrOperationNotPending
}

func (r *OperationIntentRepository) HasPendingOperationIntent(ctx context.Context, tenantID string, documentType domain.DocumentType, sourceID, excludeIntentID string) (bool, error) {
	args := []any{tenantID, string(documentType), sourceID}
	query := `
		SELECT EXISTS (
			SELECT 1
			FROM erp.approval_operation_requests
			WHERE tenant_id = $1
			  AND document_type = $2
			  AND source_id = $3
			  AND status = 'pending_approval'`
	if excludeIntentID != "" {
		args = append(args, excludeIntentID)
		query += ` AND id <> $4`
	}
	query += `)`

	var exists bool
	if err := r.db.QueryRow(ctx, query, args...).Scan(&exists); err != nil {
		return false, fmt.Errorf("check pending approval operation intent: %w", err)
	}
	return exists, nil
}

const operationIntentSelectSQL = `
	SELECT id::text, tenant_id::text, org_id::text, document_type, source_id::text,
	       document_code, currency, requested_amount::text, requested_base_amount::text,
	       reason, payload, status, created_by::text, created_at, executed_at,
	       COALESCE(executed_by::text, '')
	FROM erp.approval_operation_requests`

func scanOperationIntent(row rowScanner) (*domain.OperationIntent, error) {
	var intent domain.OperationIntent
	var documentType, requestedAmount, requestedBaseAmount string
	var executedAt *time.Time

	err := row.Scan(
		&intent.ID, &intent.TenantID, &intent.OrgID, &documentType,
		&intent.SourceID, &intent.DocumentCode, &intent.Currency,
		&requestedAmount, &requestedBaseAmount, &intent.Reason,
		&intent.Payload, &intent.Status, &intent.CreatedBy,
		&intent.CreatedAt, &executedAt, &intent.ExecutedBy,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan approval operation intent: %w", err)
	}
	intent.DocumentType = domain.DocumentType(documentType)
	intent.RequestedAmount = decimal.RequireFromString(requestedAmount)
	intent.RequestedBaseAmount = decimal.RequireFromString(requestedBaseAmount)
	intent.ExecutedAt = executedAt
	return &intent, nil
}

func mapOperationIntentCreateError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" &&
		(pgErr.ConstraintName == "approval_operation_requests_pending_idx" ||
			strings.Contains(pgErr.Message, "approval_operation_requests_pending_idx")) {
		return domain.ErrOperationPending
	}
	return err
}
