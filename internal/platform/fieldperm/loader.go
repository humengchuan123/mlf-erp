package fieldperm

import "context"

// AccessLoader loads effective field access and the tenant permission version
// for a request. It is implemented by the system module's postgres repository.
type AccessLoader interface {
	EffectiveFieldAccess(ctx context.Context, tenantID, userID, orgID string, roleIDs []string, isSuperAdmin bool) (Access, error)
	PermissionVersion(ctx context.Context, tenantID string) (int64, error)
}
