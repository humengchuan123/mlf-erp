package authmw

import (
	"context"
	"errors"
	"fmt"

	"github.com/mlf-erp/mlf-erp/internal/modules/system/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/fieldperm"
	"github.com/mlf-erp/mlf-erp/internal/platform/tenant"
)

// ActorDeps groups the repositories required to resolve the effective actor
// context shared by HTTP authentication and background workers.
type ActorDeps struct {
	Users      domain.UserRepository
	Roles      domain.RoleRepository
	Orgs       domain.OrgRepository
	DataScopes DataScopeResolver
	Fields     fieldperm.AccessLoader
}

// ErrActorUnavailable reports that the actor's user is missing or inactive.
var ErrActorUnavailable = errors.New("actor unavailable")

const (
	actorStepRoles             = "roles"
	actorStepRoleIDs           = "role ids"
	actorStepPermissions       = "permissions"
	actorStepFieldAccess       = "field access"
	actorStepPermissionVersion = "permission version"
)

type actorLoadError struct {
	step string
	err  error
}

func (e *actorLoadError) Error() string {
	return fmt.Sprintf("authmw: load %s: %v", e.step, e.err)
}

func (e *actorLoadError) Unwrap() error {
	return e.err
}

func loadActorPart(step string, err error) error {
	return &actorLoadError{step: step, err: err}
}

// actorErrorMessage maps actor loading failures to the messages returned by the
// HTTP authentication middleware.
func actorErrorMessage(err error) string {
	var loadErr *actorLoadError
	if errors.As(err, &loadErr) {
		switch loadErr.step {
		case actorStepRoles:
			return "failed to load roles"
		case actorStepRoleIDs:
			return "failed to load role ids"
		case actorStepPermissions:
			return "failed to load permissions"
		case actorStepFieldAccess:
			return "failed to load field permissions"
		case actorStepPermissionVersion:
			return "failed to load permission version"
		}
	}
	return "failed to load actor context"
}

// ResolveActorContext builds the tenant, actor and field access context for a
// user using the same permission, data-scope, organization-path and field
// access semantics as the HTTP authentication middleware. When Fields is nil
// no field access or permission version is loaded and the context carries a
// default-deny field access snapshot.
func ResolveActorContext(ctx context.Context, deps ActorDeps, user *domain.User) (context.Context, auth.Actor, error) {
	if user == nil || !user.IsActive() {
		return ctx, auth.Actor{}, fmt.Errorf("%w: user is missing or inactive", ErrActorUnavailable)
	}
	if deps.Users == nil || deps.Roles == nil {
		return ctx, auth.Actor{}, errors.New("authmw: users and roles repositories are required")
	}

	roleCodes, err := deps.Roles.RoleCodesByUserID(ctx, user.TenantID, user.ID)
	if err != nil {
		return ctx, auth.Actor{}, loadActorPart(actorStepRoles, err)
	}
	roleIDs, err := deps.Users.GetRoleIDs(ctx, user.TenantID, user.ID)
	if err != nil {
		return ctx, auth.Actor{}, loadActorPart(actorStepRoleIDs, err)
	}
	permissions, err := deps.Roles.PermissionCodesByUserID(ctx, user.TenantID, user.ID)
	if err != nil {
		return ctx, auth.Actor{}, loadActorPart(actorStepPermissions, err)
	}

	var dataScope string
	if deps.DataScopes != nil {
		resolved, resolveErr := deps.DataScopes.Resolve(ctx, user.TenantID, user.ID, user.OrgID, roleIDs, user.IsSuperAdmin)
		if resolveErr != nil {
			dataScope = domain.DataScopeSelf
		} else {
			dataScope = resolved.DataScope
		}
	} else {
		dataScope, err = deps.Users.DataScopeByUserID(ctx, user.TenantID, user.ID, user.OrgID)
		if err != nil {
			dataScope = domain.DataScopeSelf
		}
		if user.IsSuperAdmin {
			dataScope = domain.DataScopeAll
		}
	}
	if dataScope == "" {
		dataScope = domain.DataScopeSelf
	}

	var orgPath, companyPath string
	if user.OrgID == "" {
		if dataScope != domain.DataScopeAll {
			dataScope = domain.DataScopeSelf
		}
	} else {
		var orgErr error
		if deps.Orgs == nil {
			orgErr = errors.New("authmw: orgs repository is required")
		} else {
			org, findErr := deps.Orgs.FindByID(ctx, user.TenantID, user.OrgID)
			if findErr != nil {
				orgErr = findErr
			} else if org == nil {
				orgErr = errors.New("authmw: org not found")
			} else {
				orgPath = org.Path
			}
		}
		if orgErr != nil {
			if dataScope != domain.DataScopeAll {
				dataScope = domain.DataScopeSelf
			}
		} else if dataScope == domain.DataScopeCompany {
			company, companyErr := deps.Orgs.AncestorByType(ctx, user.TenantID, user.OrgID, domain.OrgTypeCompany)
			if companyErr != nil || company == nil {
				dataScope = domain.DataScopeSelf
			} else {
				companyPath = company.Path
			}
		}
	}

	var access fieldperm.Access
	var permissionVersion int64
	if deps.Fields != nil {
		permissionVersion, err = deps.Fields.PermissionVersion(ctx, user.TenantID)
		if err != nil {
			return ctx, auth.Actor{}, loadActorPart(actorStepPermissionVersion, err)
		}
		access, err = deps.Fields.EffectiveFieldAccess(
			ctx, user.TenantID, user.ID, user.OrgID, roleIDs, user.IsSuperAdmin,
		)
		if err != nil {
			return ctx, auth.Actor{}, loadActorPart(actorStepFieldAccess, err)
		}
	}

	actor := auth.Actor{
		UserID:            user.ID,
		UserName:          user.DisplayName,
		TenantID:          user.TenantID,
		OrgID:             user.OrgID,
		OrgPath:           orgPath,
		CompanyPath:       companyPath,
		DataScope:         dataScope,
		Roles:             roleCodes,
		RoleIDs:           roleIDs,
		Permissions:       permissions,
		IsSuperAdmin:      user.IsSuperAdmin,
		PermissionVersion: permissionVersion,
	}

	ctx = tenant.With(ctx, tenant.Info{ID: user.TenantID, OrgID: user.OrgID})
	ctx = auth.WithActor(ctx, actor)
	ctx = fieldperm.WithAccess(ctx, access)
	return ctx, actor, nil
}

// LoadOwnerContext loads the user and resolves the actor context for a
// background worker. Only a missing user (ErrNotFound or nil) or an inactive
// user returns ErrActorUnavailable; other repository errors are returned as
// regular wrapped errors preserving the underlying error chain.
func LoadOwnerContext(ctx context.Context, deps ActorDeps, tenantID, userID string) (context.Context, auth.Actor, error) {
	if deps.Users == nil {
		return ctx, auth.Actor{}, errors.New("authmw: users repository is required")
	}
	if err := ctx.Err(); err != nil {
		return ctx, auth.Actor{}, fmt.Errorf("authmw: load owner user %s: %w", userID, err)
	}
	user, err := deps.Users.FindByID(ctx, tenantID, userID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return ctx, auth.Actor{}, fmt.Errorf("%w: user %s not found: %w", ErrActorUnavailable, userID, err)
		}
		return ctx, auth.Actor{}, fmt.Errorf("authmw: load owner user %s: %w", userID, err)
	}
	if user == nil {
		return ctx, auth.Actor{}, fmt.Errorf("%w: user %s not found", ErrActorUnavailable, userID)
	}
	if !user.IsActive() {
		return ctx, auth.Actor{}, fmt.Errorf("%w: user %s is inactive", ErrActorUnavailable, userID)
	}
	return ResolveActorContext(ctx, deps, user)
}

// ContextLoader adapts ActorDeps to the reporting worker's owner context
// loader interface, which only needs the resolved context.
type ContextLoader struct {
	Deps ActorDeps
}

// LoadOwnerContext resolves the actor context for tenantID/userID.
func (l *ContextLoader) LoadOwnerContext(ctx context.Context, tenantID, userID string) (context.Context, error) {
	actorCtx, _, err := LoadOwnerContext(ctx, l.Deps, tenantID, userID)
	return actorCtx, err
}
