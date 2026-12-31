package authmw

import (
	"context"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/mlf-erp/mlf-erp/internal/modules/system/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpx"
	"github.com/mlf-erp/mlf-erp/internal/platform/security"
)

// DataScopeResolver resolves the effective data scope for a user, including
// user/role/org rules and legacy membership fallback.
type DataScopeResolver interface {
	Resolve(ctx context.Context, tenantID, userID, orgID string, roleIDs []string, isSuperAdmin bool) (domain.DataScopeResolution, error)
}

func Auth(
	tokenService *security.TokenService,
	users domain.UserRepository,
	roles domain.RoleRepository,
	orgs domain.OrgRepository,
	dataScopes DataScopeResolver,
) gin.HandlerFunc {
	deps := ActorDeps{
		Users:      users,
		Roles:      roles,
		Orgs:       orgs,
		DataScopes: dataScopes,
	}
	return func(c *gin.Context) {
		header := c.GetHeader("Authorization")
		if !strings.HasPrefix(header, "Bearer ") {
			httpx.Error(c, http.StatusUnauthorized, httpx.CodeUnauthorized, "missing bearer token")
			c.Abort()
			return
		}

		rawToken := strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
		claims, err := tokenService.ParseAccessToken(rawToken)
		if err != nil {
			httpx.Error(c, http.StatusUnauthorized, httpx.CodeUnauthorized, "invalid or expired token")
			c.Abort()
			return
		}

		user, err := users.FindByID(c.Request.Context(), claims.TenantID, claims.UserID)
		if err != nil || user == nil || !user.IsActive() {
			httpx.Error(c, http.StatusUnauthorized, httpx.CodeUnauthorized, "user not found or disabled")
			c.Abort()
			return
		}

		ctx, _, err := ResolveActorContext(c.Request.Context(), deps, user)
		if err != nil {
			httpx.Error(c, http.StatusInternalServerError, httpx.CodeInternal, actorErrorMessage(err))
			c.Abort()
			return
		}
		c.Request = c.Request.WithContext(ctx)

		c.Next()
	}
}

func RequirePermission(code string) gin.HandlerFunc {
	return func(c *gin.Context) {
		actor, ok := auth.ActorFrom(c.Request.Context())
		if !ok {
			httpx.Error(c, http.StatusUnauthorized, httpx.CodeUnauthorized, "authentication required")
			c.Abort()
			return
		}
		if !actor.HasPermission(code) {
			httpx.Error(c, http.StatusForbidden, httpx.CodeForbidden, "permission denied: "+code)
			c.Abort()
			return
		}
		c.Next()
	}
}

func RequireAnyPermission(codes ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		actor, ok := auth.ActorFrom(c.Request.Context())
		if !ok {
			httpx.Error(c, http.StatusUnauthorized, httpx.CodeUnauthorized, "authentication required")
			c.Abort()
			return
		}
		for _, code := range codes {
			if actor.HasPermission(code) {
				c.Next()
				return
			}
		}
		httpx.Error(c, http.StatusForbidden, httpx.CodeForbidden, "permission denied: "+strings.Join(codes, " or "))
		c.Abort()
	}
}
