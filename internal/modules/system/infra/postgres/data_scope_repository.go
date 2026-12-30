package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mlf-erp/mlf-erp/internal/modules/system/domain"
)

type DataScopeRepository struct {
	db *pgxpool.Pool
}

func NewDataScopeRepository(db *pgxpool.Pool) *DataScopeRepository {
	return &DataScopeRepository{db: db}
}

func (r *DataScopeRepository) LoadInputs(
	ctx context.Context, tenantID, userID, orgID string, roleIDs []string,
) (domain.DataScopeInputs, error) {
	inputs := domain.DataScopeInputs{RoleRules: make(map[string]string)}

	var userRule string
	err := r.db.QueryRow(ctx, `
		SELECT data_scope
		FROM erp.data_scope_rules
		WHERE tenant_id = $1 AND subject_type = 'user' AND subject_id::text = $2`,
		tenantID, userID).Scan(&userRule)
	if err == nil {
		inputs.UserRule = &userRule
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return domain.DataScopeInputs{}, fmt.Errorf("load user data scope rule: %w", err)
	}

	if len(roleIDs) > 0 {
		roleSet := make(map[string]struct{}, len(roleIDs))
		for _, roleID := range roleIDs {
			roleSet[roleID] = struct{}{}
		}
		rows, err := r.db.Query(ctx, `
			SELECT subject_id::text, data_scope
			FROM erp.data_scope_rules
			WHERE tenant_id = $1 AND subject_type = 'role'`, tenantID)
		if err != nil {
			return domain.DataScopeInputs{}, fmt.Errorf("load role data scope rules: %w", err)
		}
		for rows.Next() {
			var roleID, scope string
			if err := rows.Scan(&roleID, &scope); err != nil {
				rows.Close()
				return domain.DataScopeInputs{}, fmt.Errorf("scan role data scope rule: %w", err)
			}
			if _, ok := roleSet[roleID]; ok {
				inputs.RoleRules[roleID] = scope
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return domain.DataScopeInputs{}, fmt.Errorf("iterate role data scope rules: %w", err)
		}
		rows.Close()
	}

	if orgID != "" {
		var orgRule string
		err := r.db.QueryRow(ctx, `
			SELECT data_scope
			FROM erp.data_scope_rules
			WHERE tenant_id = $1 AND subject_type = 'org' AND subject_id::text = $2`,
			tenantID, orgID).Scan(&orgRule)
		if err == nil {
			inputs.OrgRule = &orgRule
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return domain.DataScopeInputs{}, fmt.Errorf("load org data scope rule: %w", err)
		}
	}

	if orgID != "" {
		var membershipScope string
		err := r.db.QueryRow(ctx, `
			SELECT data_scope
			FROM erp.org_memberships
			WHERE tenant_id = $1 AND user_id::text = $2 AND org_id::text = $3
			ORDER BY created_at
			LIMIT 1`,
			tenantID, userID, orgID).Scan(&membershipScope)
		if err == nil {
			inputs.Membership = membershipScope
		} else if errors.Is(err, pgx.ErrNoRows) {
			// Fall back to any membership of the user (legacy behavior).
			err = r.db.QueryRow(ctx, `
				SELECT data_scope
				FROM erp.org_memberships
				WHERE tenant_id = $1 AND user_id::text = $2
				ORDER BY created_at, org_id
				LIMIT 1`,
				tenantID, userID).Scan(&membershipScope)
			if err == nil {
				inputs.Membership = membershipScope
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return domain.DataScopeInputs{}, fmt.Errorf("load membership data scope: %w", err)
			}
		} else {
			return domain.DataScopeInputs{}, fmt.Errorf("load membership data scope: %w", err)
		}
	}

	return inputs, nil
}

func (r *DataScopeRepository) Resolve(
	ctx context.Context, tenantID, userID, orgID string, roleIDs []string, isSuperAdmin bool,
) (domain.DataScopeResolution, error) {
	inputs, err := r.LoadInputs(ctx, tenantID, userID, orgID, roleIDs)
	if err != nil {
		return domain.DataScopeResolution{}, err
	}
	return domain.ResolveDataScope(inputs, isSuperAdmin), nil
}

const dataScopeRuleSelect = `
	SELECT r.tenant_id::text, r.subject_type, r.subject_id::text,
	       COALESCE(role.code, u.username, o.code, '') AS subject_code,
	       COALESCE(role.name, u.display_name, o.name, '') AS subject_name,
	       r.data_scope, COALESCE(r.updated_by::text, ''), r.updated_at
	FROM erp.data_scope_rules r
	LEFT JOIN erp.roles role
	       ON r.subject_type = 'role' AND role.tenant_id = r.tenant_id AND role.id = r.subject_id
	LEFT JOIN erp.users u
	       ON r.subject_type = 'user' AND u.tenant_id = r.tenant_id AND u.id = r.subject_id
	LEFT JOIN erp.organizations o
	       ON r.subject_type = 'org' AND o.tenant_id = r.tenant_id AND o.id = r.subject_id`

func scanDataScopeRule(row rowScanner) (*domain.DataScopeRule, error) {
	rule := &domain.DataScopeRule{}
	err := row.Scan(
		&rule.TenantID, &rule.SubjectType, &rule.SubjectID,
		&rule.SubjectCode, &rule.SubjectName, &rule.DataScope,
		&rule.UpdatedBy, &rule.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan data scope rule: %w", err)
	}
	return rule, nil
}

func (r *DataScopeRepository) ListRules(ctx context.Context, tenantID string) ([]*domain.DataScopeRule, error) {
	rows, err := r.db.Query(ctx, dataScopeRuleSelect+`
		WHERE r.tenant_id = $1
		ORDER BY r.subject_type, subject_code`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("list data scope rules: %w", err)
	}
	defer rows.Close()

	result := make([]*domain.DataScopeRule, 0)
	for rows.Next() {
		rule, scanErr := scanDataScopeRule(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		result = append(result, rule)
	}
	return result, rows.Err()
}

func (r *DataScopeRepository) FindRule(ctx context.Context, tenantID, subjectType, subjectID string) (*domain.DataScopeRule, error) {
	row := r.db.QueryRow(ctx, dataScopeRuleSelect+`
		WHERE r.tenant_id = $1 AND r.subject_type = $2 AND r.subject_id::text = $3`,
		tenantID, subjectType, subjectID)
	return scanDataScopeRule(row)
}

func (r *DataScopeRepository) UpsertRule(ctx context.Context, rule *domain.DataScopeRule) (*domain.DataScopeRule, error) {
	_, err := r.db.Exec(ctx, `
		INSERT INTO erp.data_scope_rules (
			tenant_id, subject_type, subject_id, data_scope, updated_by, created_at, updated_at
		) VALUES ($1, $2, $3, $4, NULLIF($5, '')::uuid, now(), now())
		ON CONFLICT (tenant_id, subject_type, subject_id) DO UPDATE
		SET data_scope = EXCLUDED.data_scope,
		    updated_by = EXCLUDED.updated_by,
		    updated_at = now()`,
		rule.TenantID, rule.SubjectType, rule.SubjectID, rule.DataScope, rule.UpdatedBy)
	if err != nil {
		return nil, fmt.Errorf("upsert data scope rule: %w", mapDBError(err))
	}
	return r.FindRule(ctx, rule.TenantID, rule.SubjectType, rule.SubjectID)
}

func (r *DataScopeRepository) DeleteRule(ctx context.Context, tenantID, subjectType, subjectID string) error {
	tag, err := r.db.Exec(ctx, `
		DELETE FROM erp.data_scope_rules
		WHERE tenant_id = $1 AND subject_type = $2 AND subject_id::text = $3`,
		tenantID, subjectType, subjectID)
	if err != nil {
		return fmt.Errorf("delete data scope rule: %w", mapDBError(err))
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *DataScopeRepository) UsersForSubject(ctx context.Context, tenantID, subjectType, subjectID string) ([]*domain.User, error) {
	base := `
		SELECT u.id::text, u.tenant_id::text, COALESCE(u.primary_org_id::text, ''),
		       u.username, u.display_name, COALESCE(u.email, ''), u.password_hash,
		       u.status, u.is_super_admin, u.last_login_at, u.created_at, u.updated_at
		FROM erp.users u`
	var (
		rows pgx.Rows
		err  error
	)
	switch subjectType {
	case domain.SubjectTypeUser:
		rows, err = r.db.Query(ctx, base+`
			WHERE u.tenant_id = $1 AND u.id::text = $2`, tenantID, subjectID)
	case domain.SubjectTypeRole:
		rows, err = r.db.Query(ctx, base+`
			JOIN erp.user_roles ur
			  ON ur.tenant_id = u.tenant_id AND ur.user_id = u.id
			WHERE u.tenant_id = $1 AND ur.role_id::text = $2
			ORDER BY u.username`, tenantID, subjectID)
	case domain.SubjectTypeOrg:
		rows, err = r.db.Query(ctx, base+`
			WHERE u.tenant_id = $1 AND u.primary_org_id::text = $2
			ORDER BY u.username`, tenantID, subjectID)
	default:
		return nil, domain.ErrInvalidInput
	}
	if err != nil {
		return nil, fmt.Errorf("list data scope subject users: %w", err)
	}
	defer rows.Close()

	users := make([]*domain.User, 0)
	for rows.Next() {
		user, scanErr := scanUser(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		users = append(users, user)
	}
	return users, rows.Err()
}
