package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mlf-erp/mlf-erp/internal/modules/system/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/fieldperm"
)

type FieldPolicyRepository struct {
	db *pgxpool.Pool
}

func NewFieldPolicyRepository(db *pgxpool.Pool) *FieldPolicyRepository {
	return &FieldPolicyRepository{db: db}
}

const fieldPolicySelect = `
	SELECT fp.id::text, fp.tenant_id::text, fp.subject_type, fp.subject_id::text,
	       COALESCE(r.code, u.username, o.code, '') AS subject_code,
	       COALESCE(r.name, u.display_name, o.name, '') AS subject_name,
	       fp.resource, fp.field_key, fp.read_mode, fp.write_allowed,
	       COALESCE(fp.updated_by::text, ''), fp.updated_at
	FROM erp.field_permissions fp
	LEFT JOIN erp.roles r
	       ON fp.subject_type = 'role' AND r.tenant_id = fp.tenant_id AND r.id = fp.subject_id
	LEFT JOIN erp.users u
	       ON fp.subject_type = 'user' AND u.tenant_id = fp.tenant_id AND u.id = fp.subject_id
	LEFT JOIN erp.organizations o
	       ON fp.subject_type = 'org' AND o.tenant_id = fp.tenant_id AND o.id = fp.subject_id`

func scanFieldPolicy(row rowScanner) (*domain.FieldPolicy, error) {
	policy := &domain.FieldPolicy{}
	err := row.Scan(
		&policy.ID, &policy.TenantID, &policy.SubjectType, &policy.SubjectID,
		&policy.SubjectCode, &policy.SubjectName, &policy.Resource, &policy.Field,
		&policy.ReadMode, &policy.WriteAllowed, &policy.UpdatedBy, &policy.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan field policy: %w", err)
	}
	return policy, nil
}

func (r *FieldPolicyRepository) List(ctx context.Context, tenantID string) ([]*domain.FieldPolicy, error) {
	rows, err := r.db.Query(ctx, fieldPolicySelect+`
		WHERE fp.tenant_id = $1
		ORDER BY fp.subject_type, subject_code, fp.resource, fp.field_key`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("list field policies: %w", err)
	}
	defer rows.Close()

	result := make([]*domain.FieldPolicy, 0)
	for rows.Next() {
		policy, scanErr := scanFieldPolicy(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		result = append(result, policy)
	}
	return result, rows.Err()
}

func (r *FieldPolicyRepository) FindByID(ctx context.Context, tenantID, id string) (*domain.FieldPolicy, error) {
	row := r.db.QueryRow(ctx, fieldPolicySelect+`
		WHERE fp.tenant_id = $1 AND fp.id = $2::uuid`, tenantID, id)
	return scanFieldPolicy(row)
}

func (r *FieldPolicyRepository) FindBySubjectField(
	ctx context.Context, tenantID, subjectType, subjectID, resource, field string,
) (*domain.FieldPolicy, error) {
	row := r.db.QueryRow(ctx, fieldPolicySelect+`
		WHERE fp.tenant_id = $1
		  AND fp.subject_type = $2
		  AND fp.subject_id = $3::uuid
		  AND fp.resource = $4
		  AND fp.field_key = $5`, tenantID, subjectType, subjectID, resource, field)
	return scanFieldPolicy(row)
}

func (r *FieldPolicyRepository) Upsert(ctx context.Context, policy *domain.FieldPolicy) (*domain.FieldPolicy, error) {
	var id string
	err := r.db.QueryRow(ctx, `
		INSERT INTO erp.field_permissions (
			id, tenant_id, subject_type, subject_id, resource, field_key,
			read_mode, write_allowed, updated_by, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4::uuid, $5, $6, $7, $8, NULLIF($9, '')::uuid, now(), now()
		)
		ON CONFLICT (tenant_id, subject_type, subject_id, resource, field_key) DO UPDATE
		SET read_mode = EXCLUDED.read_mode,
		    write_allowed = EXCLUDED.write_allowed,
		    updated_by = EXCLUDED.updated_by,
		    updated_at = now()
		RETURNING id::text`,
		policy.ID, policy.TenantID, policy.SubjectType, policy.SubjectID,
		policy.Resource, policy.Field, policy.ReadMode, policy.WriteAllowed, policy.UpdatedBy,
	).Scan(&id)
	if err != nil {
		return nil, fmt.Errorf("upsert field policy: %w", mapDBError(err))
	}
	return r.FindByID(ctx, policy.TenantID, id)
}

func (r *FieldPolicyRepository) Delete(ctx context.Context, tenantID, id string) error {
	tag, err := r.db.Exec(ctx, `
		DELETE FROM erp.field_permissions
		WHERE tenant_id = $1 AND id = $2::uuid`, tenantID, id)
	if err != nil {
		return fmt.Errorf("delete field policy: %w", mapDBError(err))
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// EffectiveFieldAccess loads tenant field policies and resolves effective
// per-field access for the request subject.
func (r *FieldPolicyRepository) EffectiveFieldAccess(
	ctx context.Context, tenantID, userID, orgID string, roleIDs []string, isSuperAdmin bool,
) (fieldperm.Access, error) {
	if isSuperAdmin {
		return fieldperm.AllowAll(), nil
	}

	rows, err := r.db.Query(ctx, `
		SELECT subject_type, subject_id::text, resource, field_key, read_mode, write_allowed
		FROM erp.field_permissions
		WHERE tenant_id = $1`, tenantID)
	if err != nil {
		return fieldperm.Access{}, fmt.Errorf("load field policies: %w", err)
	}
	defer rows.Close()

	policies := make([]fieldperm.Policy, 0)
	for rows.Next() {
		var policy fieldperm.Policy
		if err := rows.Scan(
			&policy.SubjectType, &policy.SubjectID, &policy.Resource,
			&policy.Field, &policy.ReadMode, &policy.WriteAllowed,
		); err != nil {
			return fieldperm.Access{}, fmt.Errorf("scan field policy: %w", err)
		}
		policies = append(policies, policy)
	}
	if err := rows.Err(); err != nil {
		return fieldperm.Access{}, fmt.Errorf("iterate field policies: %w", err)
	}

	return fieldperm.BuildAccess(policies, fieldperm.Subject{
		UserID:       userID,
		OrgID:        orgID,
		RoleIDs:      roleIDs,
		IsSuperAdmin: isSuperAdmin,
	}), nil
}

// PermissionVersion implements fieldperm.AccessLoader.
func (r *FieldPolicyRepository) PermissionVersion(ctx context.Context, tenantID string) (int64, error) {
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
