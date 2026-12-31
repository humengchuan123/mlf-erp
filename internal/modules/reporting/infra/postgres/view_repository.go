package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
)

type rowScanner interface {
	Scan(dest ...any) error
}

// normalizeUTCTime converts PostgreSQL timestamptz values (which pgx decodes
// into the process local zone) back to UTC so reporting operations APIs always
// emit RFC3339 UTC timestamps as required by the design spec.
func normalizeUTCTime(value time.Time) time.Time {
	return value.UTC()
}

func normalizeUTCTimePtr(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	converted := value.UTC()
	return &converted
}

func normalizeParams(params map[string]string) map[string]string {
	if params == nil {
		return map[string]string{}
	}
	return params
}

func encodeParams(params map[string]string) (string, error) {
	raw, err := json.Marshal(normalizeParams(params))
	if err != nil {
		return "", fmt.Errorf("encode params: %w", err)
	}
	return string(raw), nil
}

func decodeParams(raw string) (map[string]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "null" {
		return map[string]string{}, nil
	}
	var params map[string]string
	if err := json.Unmarshal([]byte(trimmed), &params); err != nil {
		return nil, fmt.Errorf("decode params: %w", err)
	}
	return normalizeParams(params), nil
}

// mapUniqueViolation maps PostgreSQL unique violations to domain.ErrConflict
// with a safe, stable detail. Other errors are returned unchanged.
func mapUniqueViolation(err error, detail string) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return fmt.Errorf("%w: %s", domain.ErrConflict, detail)
	}
	return err
}

type ViewRepository struct {
	db *pgxpool.Pool
}

var _ domain.ViewRepository = (*ViewRepository)(nil)

func NewViewRepository(db *pgxpool.Pool) *ViewRepository {
	return &ViewRepository{db: db}
}

const viewSelectSQL = `
SELECT v.id::text, v.tenant_id::text, v.owner_id::text, v.name, v.report_key,
       v.params::text, v.is_shared, v.created_at, v.updated_at,
       COALESCE(u.display_name, '') AS owner_name
FROM erp.report_views v
LEFT JOIN erp.users u ON u.tenant_id = v.tenant_id AND u.id = v.owner_id`

func scanView(row rowScanner) (*domain.ReportView, error) {
	var view domain.ReportView
	var paramsRaw string
	if err := row.Scan(
		&view.ID,
		&view.TenantID,
		&view.OwnerID,
		&view.Name,
		&view.ReportKey,
		&paramsRaw,
		&view.IsShared,
		&view.CreatedAt,
		&view.UpdatedAt,
		&view.OwnerName,
	); err != nil {
		return nil, err
	}
	params, err := decodeParams(paramsRaw)
	if err != nil {
		return nil, err
	}
	view.CreatedAt = normalizeUTCTime(view.CreatedAt)
	view.UpdatedAt = normalizeUTCTime(view.UpdatedAt)
	view.Params = params
	return &view, nil
}

func (r *ViewRepository) ListAccessible(ctx context.Context, tenantID, actorUserID string, isSuperAdmin bool, reportKey string) ([]*domain.ReportView, error) {
	args := []any{tenantID, actorUserID, isSuperAdmin}
	where := "v.tenant_id = $1 AND (v.owner_id = $2 OR v.is_shared = true OR $3::boolean)"
	if reportKey != "" {
		args = append(args, reportKey)
		where += fmt.Sprintf(" AND v.report_key = $%d", len(args))
	}
	query := viewSelectSQL + " WHERE " + where +
		" ORDER BY v.report_key ASC, (v.owner_id = $2) DESC, v.name ASC, v.id ASC"

	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list accessible report views: %w", err)
	}
	defer rows.Close()

	views := make([]*domain.ReportView, 0)
	for rows.Next() {
		view, err := scanView(rows)
		if err != nil {
			return nil, fmt.Errorf("scan report view: %w", err)
		}
		view.IsOwner = view.OwnerID == actorUserID
		views = append(views, view)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate report views: %w", err)
	}
	return views, nil
}

func (r *ViewRepository) FindByID(ctx context.Context, tenantID, id string) (*domain.ReportView, error) {
	view, err := scanView(r.db.QueryRow(ctx, viewSelectSQL+" WHERE v.tenant_id = $1 AND v.id = $2", tenantID, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find report view: %w", err)
	}
	return view, nil
}

func (r *ViewRepository) Create(ctx context.Context, view *domain.ReportView) (*domain.ReportView, error) {
	paramsRaw, err := encodeParams(view.Params)
	if err != nil {
		return nil, err
	}
	_, err = r.db.Exec(ctx, `
INSERT INTO erp.report_views (
    id, tenant_id, owner_id, name, report_key, params, is_shared, created_at, updated_at
) VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7, $8, $9)`,
		view.ID, view.TenantID, view.OwnerID, view.Name, view.ReportKey,
		paramsRaw, view.IsShared, view.CreatedAt, view.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("create report view: %w", mapUniqueViolation(err, "duplicate name"))
	}
	return r.FindByID(ctx, view.TenantID, view.ID)
}

func (r *ViewRepository) Update(ctx context.Context, view *domain.ReportView) (*domain.ReportView, error) {
	paramsRaw, err := encodeParams(view.Params)
	if err != nil {
		return nil, err
	}
	tag, err := r.db.Exec(ctx, `
UPDATE erp.report_views
SET name = $3, report_key = $4, params = $5::jsonb, is_shared = $6, updated_at = $7
WHERE tenant_id = $1 AND id = $2`,
		view.TenantID, view.ID, view.Name, view.ReportKey, paramsRaw, view.IsShared, view.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("update report view: %w", mapUniqueViolation(err, "duplicate name"))
	}
	if tag.RowsAffected() == 0 {
		return nil, domain.ErrNotFound
	}
	return r.FindByID(ctx, view.TenantID, view.ID)
}

func (r *ViewRepository) Delete(ctx context.Context, tenantID, id string) error {
	tag, err := r.db.Exec(ctx, `DELETE FROM erp.report_views WHERE tenant_id = $1 AND id = $2`, tenantID, id)
	if err != nil {
		return fmt.Errorf("delete report view: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}
