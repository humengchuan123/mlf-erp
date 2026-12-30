package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mlf-erp/mlf-erp/internal/modules/system/domain"
)

type PermissionRepository struct {
	db *pgxpool.Pool
}

func NewPermissionRepository(db *pgxpool.Pool) *PermissionRepository {
	return &PermissionRepository{db: db}
}

func scanPermission(row rowScanner) (*domain.Permission, error) {
	permission := &domain.Permission{}
	err := row.Scan(
		&permission.Code, &permission.Name, &permission.Module,
		&permission.Type, &permission.Description, &permission.IsSystem,
		&permission.OwnerTenantID,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan permission: %w", err)
	}
	return permission, nil
}

func (r *PermissionRepository) List(ctx context.Context, tenantID string) ([]*domain.Permission, error) {
	rows, err := r.db.Query(ctx, `
		SELECT code, name, module, type, description, is_system, COALESCE(owner_tenant_id::text, '')
		FROM erp.permissions
		WHERE owner_tenant_id IS NULL OR owner_tenant_id = NULLIF($1, '')::uuid
		ORDER BY module, code`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("list permissions: %w", err)
	}
	defer rows.Close()

	result := make([]*domain.Permission, 0)
	for rows.Next() {
		permission, scanErr := scanPermission(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		result = append(result, permission)
	}
	return result, rows.Err()
}

func (r *PermissionRepository) FindByCode(ctx context.Context, tenantID, code string) (*domain.Permission, error) {
	row := r.db.QueryRow(ctx, `
		SELECT code, name, module, type, description, is_system, COALESCE(owner_tenant_id::text, '')
		FROM erp.permissions
		WHERE code = $1
		  AND (owner_tenant_id IS NULL OR owner_tenant_id = NULLIF($2, '')::uuid)`, code, tenantID)
	return scanPermission(row)
}

func (r *PermissionRepository) Create(ctx context.Context, permission *domain.Permission) error {
	_, err := r.db.Exec(ctx, `
		INSERT INTO erp.permissions (code, name, module, type, description, is_system, owner_tenant_id)
		VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, '')::uuid)`,
		permission.Code, permission.Name, permission.Module,
		permission.Type, permission.Description, permission.IsSystem,
		permission.OwnerTenantID,
	)
	if err != nil {
		return fmt.Errorf("create permission: %w", mapDBError(err))
	}
	return nil
}

func (r *PermissionRepository) Update(ctx context.Context, tenantID string, permission *domain.Permission) error {
	tag, err := r.db.Exec(ctx, `
		UPDATE erp.permissions
		SET name = $3, module = $4, type = $5, description = $6
		WHERE code = $1 AND is_system = false AND owner_tenant_id = NULLIF($2, '')::uuid`,
		permission.Code, tenantID, permission.Name, permission.Module,
		permission.Type, permission.Description,
	)
	if err != nil {
		return fmt.Errorf("update permission: %w", mapDBError(err))
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *PermissionRepository) Delete(ctx context.Context, tenantID, code string) error {
	tag, err := r.db.Exec(ctx, `
		DELETE FROM erp.permissions
		WHERE code = $1 AND is_system = false AND owner_tenant_id = NULLIF($2, '')::uuid`,
		code, tenantID)
	if err != nil {
		return fmt.Errorf("delete permission: %w", mapDBError(err))
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *PermissionRepository) AssignedRoleCount(ctx context.Context, tenantID, code string) (int, error) {
	var count int
	if err := r.db.QueryRow(ctx, `
		SELECT count(*) FROM erp.role_permissions
		WHERE tenant_id = $1::uuid AND permission_code = $2`, tenantID, code).Scan(&count); err != nil {
		return 0, fmt.Errorf("count permission roles: %w", err)
	}
	return count, nil
}

func (r *PermissionRepository) GetVersion(ctx context.Context, tenantID string) (int64, error) {
	var version int64
	err := r.db.QueryRow(ctx, `
		SELECT permission_version FROM erp.tenants WHERE id = $1`, tenantID).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, domain.ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("get permission version: %w", err)
	}
	return version, nil
}

func (r *PermissionRepository) BumpVersion(ctx context.Context, tenantID string) (int64, error) {
	var version int64
	err := r.db.QueryRow(ctx, `
		UPDATE erp.tenants
		SET permission_version = permission_version + 1, updated_at = now()
		WHERE id = $1
		RETURNING permission_version`, tenantID).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, domain.ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("bump permission version: %w", err)
	}
	return version, nil
}
