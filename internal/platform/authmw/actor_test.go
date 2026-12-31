package authmw

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mlf-erp/mlf-erp/internal/modules/system/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/fieldperm"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpx"
	"github.com/mlf-erp/mlf-erp/internal/platform/security"
	"github.com/mlf-erp/mlf-erp/internal/platform/tenant"
)

type fakeUserRepo struct {
	domain.UserRepository
	user           *domain.User
	findErr        error
	findCalls      int
	gotTenantID    string
	gotUserID      string
	roleIDs        []string
	roleIDsErr     error
	dataScope      string
	dataScopeErr   error
	dataScopeCalls int
}

func (f *fakeUserRepo) FindByID(_ context.Context, tenantID, id string) (*domain.User, error) {
	f.findCalls++
	f.gotTenantID = tenantID
	f.gotUserID = id
	if f.findErr != nil {
		return nil, f.findErr
	}
	return f.user, nil
}

func (f *fakeUserRepo) GetRoleIDs(_ context.Context, _, _ string) ([]string, error) {
	if f.roleIDsErr != nil {
		return nil, f.roleIDsErr
	}
	return f.roleIDs, nil
}

func (f *fakeUserRepo) DataScopeByUserID(_ context.Context, _, _, _ string) (string, error) {
	f.dataScopeCalls++
	if f.dataScopeErr != nil {
		return "", f.dataScopeErr
	}
	return f.dataScope, nil
}

type fakeRoleRepo struct {
	domain.RoleRepository
	roleCodes      []string
	roleCodesErr   error
	roleCodeCalls  int
	permissions    []string
	permissionsErr error
	permCalls      int
}

func (f *fakeRoleRepo) RoleCodesByUserID(_ context.Context, _, _ string) ([]string, error) {
	f.roleCodeCalls++
	if f.roleCodesErr != nil {
		return nil, f.roleCodesErr
	}
	return f.roleCodes, nil
}

func (f *fakeRoleRepo) PermissionCodesByUserID(_ context.Context, _, _ string) ([]string, error) {
	f.permCalls++
	if f.permissionsErr != nil {
		return nil, f.permissionsErr
	}
	return f.permissions, nil
}

type fakeOrgRepo struct {
	domain.OrgRepository
	org              *domain.Org
	orgErr           error
	orgCalls         int
	ancestor         *domain.Org
	ancestorErr      error
	ancestorCalls    int
	ancestorOrgType  string
	ancestorTenantID string
}

func (f *fakeOrgRepo) FindByID(_ context.Context, _, _ string) (*domain.Org, error) {
	f.orgCalls++
	if f.orgErr != nil {
		return nil, f.orgErr
	}
	if f.org == nil {
		return nil, domain.ErrNotFound
	}
	return f.org, nil
}

func (f *fakeOrgRepo) AncestorByType(_ context.Context, tenantID, _, orgType string) (*domain.Org, error) {
	f.ancestorCalls++
	f.ancestorTenantID = tenantID
	f.ancestorOrgType = orgType
	if f.ancestorErr != nil {
		return nil, f.ancestorErr
	}
	if f.ancestor == nil {
		return nil, domain.ErrNotFound
	}
	return f.ancestor, nil
}

type fakeDataScopeResolver struct {
	resolution      domain.DataScopeResolution
	err             error
	calls           int
	gotTenantID     string
	gotUserID       string
	gotOrgID        string
	gotRoleIDs      []string
	gotIsSuperAdmin bool
}

func (f *fakeDataScopeResolver) Resolve(
	_ context.Context, tenantID, userID, orgID string, roleIDs []string, isSuperAdmin bool,
) (domain.DataScopeResolution, error) {
	f.calls++
	f.gotTenantID = tenantID
	f.gotUserID = userID
	f.gotOrgID = orgID
	f.gotRoleIDs = roleIDs
	f.gotIsSuperAdmin = isSuperAdmin
	if f.err != nil {
		return domain.DataScopeResolution{}, f.err
	}
	return f.resolution, nil
}

type fakeFieldLoader struct {
	access       fieldperm.Access
	accessErr    error
	accessCalls  int
	version      int64
	versionErr   error
	versionCalls int
	gotTenantID  string
	gotUserID    string
	gotOrgID     string
	gotRoleIDs   []string
	gotSuper     bool
}

func (f *fakeFieldLoader) EffectiveFieldAccess(
	_ context.Context, tenantID, userID, orgID string, roleIDs []string, isSuperAdmin bool,
) (fieldperm.Access, error) {
	f.accessCalls++
	f.gotTenantID = tenantID
	f.gotUserID = userID
	f.gotOrgID = orgID
	f.gotRoleIDs = roleIDs
	f.gotSuper = isSuperAdmin
	if f.accessErr != nil {
		return fieldperm.Access{}, f.accessErr
	}
	return f.access, nil
}

func (f *fakeFieldLoader) PermissionVersion(_ context.Context, tenantID string) (int64, error) {
	f.versionCalls++
	f.gotTenantID = tenantID
	if f.versionErr != nil {
		return 0, f.versionErr
	}
	return f.version, nil
}

func activeUser() *domain.User {
	return &domain.User{
		ID:           "u1",
		TenantID:     "t1",
		OrgID:        "o1",
		Username:     "alice",
		DisplayName:  "Alice",
		Status:       domain.UserStatusActive,
		IsSuperAdmin: false,
	}
}

type testContextKey struct{}

func TestResolveActorContextBuildsActorAndContext(t *testing.T) {
	user := activeUser()
	users := &fakeUserRepo{user: user, roleIDs: []string{"r1", "r2"}, dataScope: domain.DataScopeDept}
	roles := &fakeRoleRepo{
		roleCodes:   []string{"sales", "viewer"},
		permissions: []string{"report.read", "sales.order.read"},
	}
	orgs := &fakeOrgRepo{org: &domain.Org{ID: "o1", Path: "/root/company/dept"}}
	baseCtx := context.WithValue(context.Background(), testContextKey{}, "kept")

	ctx, actor, err := ResolveActorContext(baseCtx, ActorDeps{Users: users, Roles: roles, Orgs: orgs}, user)
	if err != nil {
		t.Fatalf("ResolveActorContext() error = %v", err)
	}

	want := auth.Actor{
		UserID:       "u1",
		UserName:     "Alice",
		TenantID:     "t1",
		OrgID:        "o1",
		OrgPath:      "/root/company/dept",
		CompanyPath:  "",
		DataScope:    domain.DataScopeDept,
		Roles:        []string{"sales", "viewer"},
		RoleIDs:      []string{"r1", "r2"},
		Permissions:  []string{"report.read", "sales.order.read"},
		IsSuperAdmin: false,
	}
	if !reflect.DeepEqual(actor, want) {
		t.Fatalf("actor = %+v, want %+v", actor, want)
	}
	if !actor.HasPermission("report.read") || actor.HasPermission("report.export") {
		t.Fatalf("actor permissions = %v, want report.read only", actor.Permissions)
	}

	if ctx.Value(testContextKey{}) != "kept" {
		t.Fatal("ResolveActorContext dropped existing context values")
	}
	info, ok := tenant.From(ctx)
	if !ok || info.ID != "t1" || info.OrgID != "o1" {
		t.Fatalf("tenant.From(ctx) = %+v, %v; want t1/o1", info, ok)
	}
	ctxActor, ok := auth.ActorFrom(ctx)
	if !ok || !reflect.DeepEqual(ctxActor, want) {
		t.Fatalf("auth.ActorFrom(ctx) = %+v, %v; want %+v", ctxActor, ok, want)
	}
	access, ok := fieldperm.AccessFrom(ctx)
	if !ok {
		t.Fatal("fieldperm.AccessFrom(ctx) missing access context")
	}
	if access.Super() {
		t.Fatal("access without field loader must not be super")
	}
	if access.ReadMode("inventory.balance", "avg_cost") != fieldperm.ReadDeny {
		t.Fatalf("access without field loader must default deny, got %q", access.ReadMode("inventory.balance", "avg_cost"))
	}

	if users.dataScopeCalls != 1 {
		t.Fatalf("DataScopeByUserID calls = %d, want 1", users.dataScopeCalls)
	}
	if roles.roleCodeCalls != 1 || roles.permCalls != 1 {
		t.Fatalf("role calls = (%d, %d), want (1, 1)", roles.roleCodeCalls, roles.permCalls)
	}
	if orgs.orgCalls != 1 || orgs.ancestorCalls != 0 {
		t.Fatalf("org calls = (%d, %d), want (1, 0)", orgs.orgCalls, orgs.ancestorCalls)
	}
}

func TestResolveActorContextUsesDataScopeResolverAndFieldAccess(t *testing.T) {
	user := activeUser()
	users := &fakeUserRepo{user: user, roleIDs: []string{"r1"}}
	roles := &fakeRoleRepo{roleCodes: []string{"warehouse"}, permissions: []string{"report.read", "inventory.balance.read"}}
	orgs := &fakeOrgRepo{
		org:      &domain.Org{ID: "o1", Path: "/root/company/dept"},
		ancestor: &domain.Org{ID: "c1", Path: "/root/company"},
	}
	resolver := &fakeDataScopeResolver{
		resolution: domain.DataScopeResolution{DataScope: domain.DataScopeCompany, Source: domain.DataScopeSourceRole},
	}
	access := fieldperm.BuildAccess([]fieldperm.Policy{
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "inventory.balance", Field: "avg_cost", ReadMode: fieldperm.ReadMask},
	}, fieldperm.Subject{UserID: "u1", OrgID: "o1", RoleIDs: []string{"r1"}})
	fields := &fakeFieldLoader{access: access, version: 23}
	deps := ActorDeps{Users: users, Roles: roles, Orgs: orgs, DataScopes: resolver, Fields: fields}

	ctx, actor, err := ResolveActorContext(context.Background(), deps, user)
	if err != nil {
		t.Fatalf("ResolveActorContext() error = %v", err)
	}

	if actor.DataScope != domain.DataScopeCompany {
		t.Fatalf("DataScope = %q, want company", actor.DataScope)
	}
	if actor.OrgPath != "/root/company/dept" || actor.CompanyPath != "/root/company" {
		t.Fatalf("paths = (%q, %q), want (/root/company/dept, /root/company)", actor.OrgPath, actor.CompanyPath)
	}
	if actor.PermissionVersion != 23 {
		t.Fatalf("PermissionVersion = %d, want 23", actor.PermissionVersion)
	}
	if resolver.calls != 1 || users.dataScopeCalls != 0 {
		t.Fatalf("scope calls resolver=%d legacy=%d, want 1/0", resolver.calls, users.dataScopeCalls)
	}
	if resolver.gotTenantID != "t1" || resolver.gotUserID != "u1" || resolver.gotOrgID != "o1" ||
		!slices.Equal(resolver.gotRoleIDs, []string{"r1"}) || resolver.gotIsSuperAdmin {
		t.Fatalf("resolver args = (%q, %q, %q, %v, %v)", resolver.gotTenantID, resolver.gotUserID, resolver.gotOrgID, resolver.gotRoleIDs, resolver.gotIsSuperAdmin)
	}
	if orgs.orgCalls != 1 || orgs.ancestorCalls != 1 {
		t.Fatalf("org calls = (%d, %d), want (1, 1)", orgs.orgCalls, orgs.ancestorCalls)
	}
	if orgs.ancestorOrgType != domain.OrgTypeCompany || orgs.ancestorTenantID != "t1" {
		t.Fatalf("ancestor args = tenant %q type %q, want t1/company", orgs.ancestorTenantID, orgs.ancestorOrgType)
	}
	if fields.versionCalls != 1 || fields.accessCalls != 1 {
		t.Fatalf("field loader calls = version %d access %d, want 1/1", fields.versionCalls, fields.accessCalls)
	}
	if fields.gotTenantID != "t1" || fields.gotUserID != "u1" || fields.gotOrgID != "o1" ||
		!slices.Equal(fields.gotRoleIDs, []string{"r1"}) || fields.gotSuper {
		t.Fatalf("field access args = (%q, %q, %q, %v, %v)", fields.gotTenantID, fields.gotUserID, fields.gotOrgID, fields.gotRoleIDs, fields.gotSuper)
	}

	ctxAccess, ok := fieldperm.AccessFrom(ctx)
	if !ok {
		t.Fatal("fieldperm.AccessFrom(ctx) missing access context")
	}
	if got := ctxAccess.ReadMode("inventory.balance", "avg_cost"); got != fieldperm.ReadMask {
		t.Fatalf("avg_cost read mode = %q, want mask", got)
	}
	if got := ctxAccess.ReadMode("finance.payment", "amount"); got != fieldperm.ReadDeny {
		t.Fatalf("unset field read mode = %q, want deny", got)
	}
}

func TestResolveActorContextDataScopeAndPathFallbacks(t *testing.T) {
	tests := []struct {
		name               string
		userOrgID          string
		isSuperAdmin       bool
		useResolver        bool
		resolverScope      string
		resolverErr        bool
		legacyScope        string
		legacyErr          bool
		orgErr             bool
		orgPath            string
		ancestorErr        bool
		ancestorPath       string
		wantScope          string
		wantOrgPath        string
		wantCompanyPath    string
		wantOrgCalls       int
		wantAncestorCalls  int
		wantDataScopeCalls int
	}{
		{
			name: "resolver error falls back to self", userOrgID: "o1", useResolver: true, resolverErr: true,
			orgPath: "/root/o1", wantScope: domain.DataScopeSelf, wantOrgPath: "/root/o1", wantOrgCalls: 1,
		},
		{
			name: "resolver empty scope falls back to self", userOrgID: "o1", useResolver: true, resolverScope: "",
			orgPath: "/root/o1", wantScope: domain.DataScopeSelf, wantOrgPath: "/root/o1", wantOrgCalls: 1,
		},
		{
			name: "legacy scope error falls back to self", userOrgID: "o1", legacyErr: true,
			orgPath: "/root/o1", wantScope: domain.DataScopeSelf, wantOrgPath: "/root/o1",
			wantOrgCalls: 1, wantDataScopeCalls: 1,
		},
		{
			name: "legacy empty scope falls back to self", userOrgID: "o1", legacyScope: "",
			orgPath: "/root/o1", wantScope: domain.DataScopeSelf, wantOrgPath: "/root/o1",
			wantOrgCalls: 1, wantDataScopeCalls: 1,
		},
		{
			name: "legacy super admin forces all despite legacy self and missing org", userOrgID: "o1", isSuperAdmin: true,
			legacyScope: domain.DataScopeSelf, orgErr: true, wantScope: domain.DataScopeAll, wantOrgCalls: 1,
			wantDataScopeCalls: 1,
		},
		{
			name: "resolver super admin uses resolved all and keeps all when org lookup fails", userOrgID: "o1", isSuperAdmin: true,
			useResolver: true, resolverScope: domain.DataScopeAll, orgErr: true, wantScope: domain.DataScopeAll,
			wantOrgCalls: 1,
		},
		{
			name: "missing org id degrades non all scope to self", userOrgID: "", legacyScope: domain.DataScopeDept,
			wantScope: domain.DataScopeSelf, wantDataScopeCalls: 1,
		},
		{
			name: "missing org id keeps all scope", userOrgID: "", isSuperAdmin: true, legacyScope: domain.DataScopeSelf,
			wantScope: domain.DataScopeAll, wantDataScopeCalls: 1,
		},
		{
			name: "org lookup failure degrades company scope to self", userOrgID: "o1", useResolver: true,
			resolverScope: domain.DataScopeCompany, orgErr: true, wantScope: domain.DataScopeSelf, wantOrgCalls: 1,
		},
		{
			name: "company ancestor failure degrades to self while keeping org path", userOrgID: "o1", useResolver: true,
			resolverScope: domain.DataScopeCompany, orgPath: "/root/company/dept", ancestorErr: true,
			wantScope: domain.DataScopeSelf, wantOrgPath: "/root/company/dept",
			wantOrgCalls: 1, wantAncestorCalls: 1,
		},
		{
			name: "company ancestor success sets both paths", userOrgID: "o1", useResolver: true,
			resolverScope: domain.DataScopeCompany, orgPath: "/root/company/dept", ancestorPath: "/root/company",
			wantScope: domain.DataScopeCompany, wantOrgPath: "/root/company/dept", wantCompanyPath: "/root/company",
			wantOrgCalls: 1, wantAncestorCalls: 1,
		},
		{
			name: "dept scope keeps org path without company lookup", userOrgID: "o1", legacyScope: domain.DataScopeDept,
			orgPath: "/root/company/dept", wantScope: domain.DataScopeDept, wantOrgPath: "/root/company/dept",
			wantOrgCalls: 1, wantDataScopeCalls: 1,
		},
		{
			name: "all scope keeps org path", userOrgID: "o1", useResolver: true, resolverScope: domain.DataScopeAll,
			orgPath: "/root", wantScope: domain.DataScopeAll, wantOrgPath: "/root", wantOrgCalls: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			user := activeUser()
			user.OrgID = tt.userOrgID
			user.IsSuperAdmin = tt.isSuperAdmin

			users := &fakeUserRepo{user: user, roleIDs: []string{"r1"}, dataScope: tt.legacyScope}
			if tt.legacyErr {
				users.dataScopeErr = errors.New("legacy scope failed")
			}
			roles := &fakeRoleRepo{roleCodes: []string{"role"}, permissions: []string{"report.read"}}
			orgs := &fakeOrgRepo{
				org:         &domain.Org{ID: "o1", Path: tt.orgPath},
				ancestor:    &domain.Org{ID: "c1", Path: tt.ancestorPath},
				ancestorErr: nil,
			}
			if tt.orgErr {
				orgs.orgErr = errors.New("org lookup failed")
				orgs.org = nil
			}
			if tt.ancestorErr {
				orgs.ancestorErr = errors.New("ancestor lookup failed")
				orgs.ancestor = nil
			}
			deps := ActorDeps{Users: users, Roles: roles, Orgs: orgs}
			var resolver *fakeDataScopeResolver
			if tt.useResolver {
				resolver = &fakeDataScopeResolver{
					resolution: domain.DataScopeResolution{DataScope: tt.resolverScope},
				}
				if tt.resolverErr {
					resolver.err = errors.New("resolve failed")
				}
				deps.DataScopes = resolver
			}

			_, actor, err := ResolveActorContext(context.Background(), deps, user)
			if err != nil {
				t.Fatalf("ResolveActorContext() error = %v", err)
			}
			if actor.DataScope != tt.wantScope {
				t.Fatalf("DataScope = %q, want %q", actor.DataScope, tt.wantScope)
			}
			if actor.OrgPath != tt.wantOrgPath {
				t.Fatalf("OrgPath = %q, want %q", actor.OrgPath, tt.wantOrgPath)
			}
			if actor.CompanyPath != tt.wantCompanyPath {
				t.Fatalf("CompanyPath = %q, want %q", actor.CompanyPath, tt.wantCompanyPath)
			}
			if orgs.orgCalls != tt.wantOrgCalls {
				t.Fatalf("org FindByID calls = %d, want %d", orgs.orgCalls, tt.wantOrgCalls)
			}
			if orgs.ancestorCalls != tt.wantAncestorCalls {
				t.Fatalf("ancestor calls = %d, want %d", orgs.ancestorCalls, tt.wantAncestorCalls)
			}
			if users.dataScopeCalls != tt.wantDataScopeCalls {
				t.Fatalf("DataScopeByUserID calls = %d, want %d", users.dataScopeCalls, tt.wantDataScopeCalls)
			}
			if tt.useResolver {
				if resolver.calls != 1 {
					t.Fatalf("resolver calls = %d, want 1", resolver.calls)
				}
				if resolver.gotRoleIDs == nil || !slices.Equal(resolver.gotRoleIDs, []string{"r1"}) {
					t.Fatalf("resolver role IDs = %v, want [r1]", resolver.gotRoleIDs)
				}
				if resolver.gotIsSuperAdmin != tt.isSuperAdmin {
					t.Fatalf("resolver isSuperAdmin = %v, want %v", resolver.gotIsSuperAdmin, tt.isSuperAdmin)
				}
			}
		})
	}
}

func TestResolveActorContextLoadErrors(t *testing.T) {
	sentinel := errors.New("boom")
	okOrg := &domain.Org{ID: "o1", Path: "/root/o1"}

	tests := []struct {
		name            string
		configure       func(*fakeUserRepo, *fakeRoleRepo, *fakeOrgRepo, *fakeFieldLoader)
		nilUser         bool
		wantMessage     string
		wantErrIs       error
		wantUnavailable bool
	}{
		{
			name: "role codes error",
			configure: func(_ *fakeUserRepo, r *fakeRoleRepo, _ *fakeOrgRepo, _ *fakeFieldLoader) {
				r.roleCodesErr = sentinel
			},
			wantMessage: "failed to load roles",
			wantErrIs:   sentinel,
		},
		{
			name: "role ids error",
			configure: func(u *fakeUserRepo, _ *fakeRoleRepo, _ *fakeOrgRepo, _ *fakeFieldLoader) {
				u.roleIDsErr = sentinel
			},
			wantMessage: "failed to load role ids",
			wantErrIs:   sentinel,
		},
		{
			name: "permissions error",
			configure: func(_ *fakeUserRepo, r *fakeRoleRepo, _ *fakeOrgRepo, _ *fakeFieldLoader) {
				r.permissionsErr = sentinel
			},
			wantMessage: "failed to load permissions",
			wantErrIs:   sentinel,
		},
		{
			name: "permission version error",
			configure: func(_ *fakeUserRepo, _ *fakeRoleRepo, _ *fakeOrgRepo, f *fakeFieldLoader) {
				f.versionErr = sentinel
			},
			wantMessage: "failed to load permission version",
			wantErrIs:   sentinel,
		},
		{
			name: "field access error",
			configure: func(_ *fakeUserRepo, _ *fakeRoleRepo, _ *fakeOrgRepo, f *fakeFieldLoader) {
				f.version = 4
				f.accessErr = sentinel
			},
			wantMessage: "failed to load field permissions",
			wantErrIs:   sentinel,
		},
		{
			name:            "nil user",
			nilUser:         true,
			wantMessage:     "failed to load actor context",
			wantErrIs:       ErrActorUnavailable,
			wantUnavailable: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			user := activeUser()
			if tt.nilUser {
				user = nil
			}
			users := &fakeUserRepo{user: activeUser(), roleIDs: []string{"r1"}}
			roles := &fakeRoleRepo{roleCodes: []string{"role"}, permissions: []string{"report.read"}}
			orgs := &fakeOrgRepo{org: okOrg}
			fields := &fakeFieldLoader{version: 1}
			if tt.configure != nil {
				tt.configure(users, roles, orgs, fields)
			}
			deps := ActorDeps{Users: users, Roles: roles, Orgs: orgs, Fields: fields}

			_, _, err := ResolveActorContext(context.Background(), deps, user)
			if err == nil {
				t.Fatal("ResolveActorContext() returned nil error")
			}
			if !errors.Is(err, tt.wantErrIs) {
				t.Fatalf("error = %v, want errors.Is(%v)", err, tt.wantErrIs)
			}
			if got := actorErrorMessage(err); got != tt.wantMessage {
				t.Fatalf("actorErrorMessage(err) = %q, want %q", got, tt.wantMessage)
			}
			if errors.Is(err, ErrActorUnavailable) != tt.wantUnavailable {
				t.Fatalf("errors.Is(err, ErrActorUnavailable) = %v, want %v; err=%v", errors.Is(err, ErrActorUnavailable), tt.wantUnavailable, err)
			}
			if tt.name == "permission version error" && fields.accessCalls != 0 {
				t.Fatalf("EffectiveFieldAccess calls = %d after version error, want 0", fields.accessCalls)
			}
			if tt.name == "role codes error" && (roles.permCalls != 0 || users.dataScopeCalls != 0) {
				t.Fatalf("load continued after role error: perm=%d scope=%d", roles.permCalls, users.dataScopeCalls)
			}
		})
	}
}

func TestLoadOwnerContext(t *testing.T) {
	user := activeUser()
	users := &fakeUserRepo{user: user, roleIDs: []string{"r1"}, dataScope: domain.DataScopeDept}
	roles := &fakeRoleRepo{roleCodes: []string{"sales"}, permissions: []string{"report.read", "report.export"}}
	orgs := &fakeOrgRepo{org: &domain.Org{ID: "o1", Path: "/root/company/dept"}}
	access := fieldperm.BuildAccess([]fieldperm.Policy{
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "inventory.balance", Field: "avg_cost", ReadMode: fieldperm.ReadAllow},
	}, fieldperm.Subject{UserID: "u1", OrgID: "o1", RoleIDs: []string{"r1"}})
	fields := &fakeFieldLoader{access: access, version: 31}
	deps := ActorDeps{Users: users, Roles: roles, Orgs: orgs, Fields: fields}

	ctx, actor, err := LoadOwnerContext(context.Background(), deps, "t1", "u1")
	if err != nil {
		t.Fatalf("LoadOwnerContext() error = %v", err)
	}
	if users.gotTenantID != "t1" || users.gotUserID != "u1" {
		t.Fatalf("FindByID args = (%q, %q), want (t1, u1)", users.gotTenantID, users.gotUserID)
	}
	if actor.UserID != "u1" || actor.TenantID != "t1" || actor.DataScope != domain.DataScopeDept || actor.PermissionVersion != 31 {
		t.Fatalf("actor = %+v", actor)
	}
	if !actor.HasPermission("report.export") {
		t.Fatalf("actor missing report.export: %v", actor.Permissions)
	}
	if got, ok := auth.ActorFrom(ctx); !ok || got.UserID != "u1" {
		t.Fatalf("auth.ActorFrom(ctx) = %+v, %v", got, ok)
	}
	if info, ok := tenant.From(ctx); !ok || info.ID != "t1" || info.OrgID != "o1" {
		t.Fatalf("tenant.From(ctx) = %+v, %v", info, ok)
	}
	if ctxAccess, ok := fieldperm.AccessFrom(ctx); !ok || ctxAccess.ReadMode("inventory.balance", "avg_cost") != fieldperm.ReadAllow {
		t.Fatalf("fieldperm.AccessFrom(ctx) = %v, %v; want allow", ctxAccess.ReadMode("inventory.balance", "avg_cost"), ok)
	}
}

func TestLoadOwnerContextErrors(t *testing.T) {
	repoErr := errors.New("database down")
	roleErr := errors.New("role query failed")
	fieldErr := errors.New("permission version failed")

	tests := []struct {
		name            string
		mutate          func(*fakeUserRepo, *fakeRoleRepo, *fakeFieldLoader)
		wantUnavailable bool
		wantErrIs       error
	}{
		{
			name: "user not found",
			mutate: func(u *fakeUserRepo, _ *fakeRoleRepo, _ *fakeFieldLoader) {
				u.user = nil
				u.findErr = domain.ErrNotFound
			},
			wantUnavailable: true,
			wantErrIs:       domain.ErrNotFound,
		},
		{
			name: "wrapped user not found",
			mutate: func(u *fakeUserRepo, _ *fakeRoleRepo, _ *fakeFieldLoader) {
				u.user = nil
				u.findErr = fmt.Errorf("query user: %w", domain.ErrNotFound)
			},
			wantUnavailable: true,
			wantErrIs:       domain.ErrNotFound,
		},
		{
			name: "user repository error is not unavailable",
			mutate: func(u *fakeUserRepo, _ *fakeRoleRepo, _ *fakeFieldLoader) {
				u.findErr = repoErr
			},
			wantUnavailable: false,
			wantErrIs:       repoErr,
		},
		{
			name: "context canceled repository error is not unavailable",
			mutate: func(u *fakeUserRepo, _ *fakeRoleRepo, _ *fakeFieldLoader) {
				u.findErr = context.Canceled
			},
			wantUnavailable: false,
			wantErrIs:       context.Canceled,
		},
		{
			name: "context deadline exceeded repository error is not unavailable",
			mutate: func(u *fakeUserRepo, _ *fakeRoleRepo, _ *fakeFieldLoader) {
				u.findErr = fmt.Errorf("query user: %w", context.DeadlineExceeded)
			},
			wantUnavailable: false,
			wantErrIs:       context.DeadlineExceeded,
		},
		{
			name: "nil user without error",
			mutate: func(u *fakeUserRepo, _ *fakeRoleRepo, _ *fakeFieldLoader) {
				u.user = nil
				u.findErr = nil
			},
			wantUnavailable: true,
		},
		{
			name: "disabled user",
			mutate: func(u *fakeUserRepo, _ *fakeRoleRepo, _ *fakeFieldLoader) {
				u.user = activeUser()
				u.user.Status = domain.UserStatusDisabled
			},
			wantUnavailable: true,
		},
		{
			name: "role load failure is not unavailable",
			mutate: func(_ *fakeUserRepo, r *fakeRoleRepo, _ *fakeFieldLoader) {
				r.roleCodesErr = roleErr
			},
			wantUnavailable: false,
			wantErrIs:       roleErr,
		},
		{
			name: "field load failure is not unavailable",
			mutate: func(_ *fakeUserRepo, _ *fakeRoleRepo, f *fakeFieldLoader) {
				f.versionErr = fieldErr
			},
			wantUnavailable: false,
			wantErrIs:       fieldErr,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			users := &fakeUserRepo{user: activeUser(), roleIDs: []string{"r1"}, dataScope: domain.DataScopeSelf}
			roles := &fakeRoleRepo{roleCodes: []string{"sales"}, permissions: []string{"report.read"}}
			fields := &fakeFieldLoader{version: 1}
			if tt.mutate != nil {
				tt.mutate(users, roles, fields)
			}
			deps := ActorDeps{
				Users:  users,
				Roles:  roles,
				Orgs:   &fakeOrgRepo{org: &domain.Org{ID: "o1", Path: "/root/o1"}},
				Fields: fields,
			}
			baseCtx := context.WithValue(context.Background(), testContextKey{}, "base")
			ctx, _, err := LoadOwnerContext(baseCtx, deps, "t1", "u1")
			if err == nil {
				t.Fatal("LoadOwnerContext() returned nil error")
			}
			if errors.Is(err, ErrActorUnavailable) != tt.wantUnavailable {
				t.Fatalf("errors.Is(err, ErrActorUnavailable) = %v, want %v; err=%v", errors.Is(err, ErrActorUnavailable), tt.wantUnavailable, err)
			}
			if tt.wantErrIs != nil && !errors.Is(err, tt.wantErrIs) {
				t.Fatalf("error = %v, want errors.Is(%v)", err, tt.wantErrIs)
			}
			if tt.wantUnavailable && !strings.Contains(err.Error(), "u1") {
				t.Fatalf("unavailable error = %q, want it to include user id u1", err.Error())
			}
			if ctx == nil || ctx.Value(testContextKey{}) != "base" {
				t.Fatal("LoadOwnerContext error must return the input context")
			}
			if _, ok := auth.ActorFrom(ctx); ok {
				t.Fatal("failed LoadOwnerContext must not attach an actor")
			}
		})
	}
}

func TestLoadOwnerContextCanceledContextPreservesContextError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	users := &fakeUserRepo{user: activeUser(), roleIDs: []string{"r1"}, findErr: errors.New("should not be reached")}
	deps := ActorDeps{
		Users: users,
		Roles: &fakeRoleRepo{roleCodes: []string{"sales"}, permissions: []string{"report.read"}},
		Orgs:  &fakeOrgRepo{org: &domain.Org{ID: "o1", Path: "/root/o1"}},
	}

	_, _, err := LoadOwnerContext(ctx, deps, "t1", "u1")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want errors.Is(context.Canceled)", err)
	}
	if errors.Is(err, ErrActorUnavailable) {
		t.Fatalf("canceled context error = %v, must not be ErrActorUnavailable", err)
	}
	if users.findCalls != 0 {
		t.Fatalf("FindByID calls = %d, want 0 for canceled context", users.findCalls)
	}
}

func TestLoadOwnerContextRejectsMissingUsersRepository(t *testing.T) {
	_, _, err := LoadOwnerContext(context.Background(), ActorDeps{}, "t1", "u1")
	if err == nil {
		t.Fatal("LoadOwnerContext() with nil Users returned nil error")
	}
	if errors.Is(err, ErrActorUnavailable) {
		t.Fatalf("missing Users repository must not be reported as ErrActorUnavailable: %v", err)
	}
}

type ownerContextLoader interface {
	LoadOwnerContext(ctx context.Context, tenantID, userID string) (context.Context, error)
}

var _ ownerContextLoader = (*ContextLoader)(nil)

func TestContextLoaderAdapter(t *testing.T) {
	t.Run("success returns actor context", func(t *testing.T) {
		users := &fakeUserRepo{user: activeUser(), roleIDs: []string{"r1"}, dataScope: domain.DataScopeSelf}
		roles := &fakeRoleRepo{roleCodes: []string{"sales"}, permissions: []string{"report.read", "report.export"}}
		orgs := &fakeOrgRepo{org: &domain.Org{ID: "o1", Path: "/root/o1"}}
		fields := &fakeFieldLoader{version: 12}
		loader := &ContextLoader{Deps: ActorDeps{Users: users, Roles: roles, Orgs: orgs, Fields: fields}}

		ctx, err := loader.LoadOwnerContext(context.Background(), "t1", "u1")
		if err != nil {
			t.Fatalf("LoadOwnerContext() error = %v", err)
		}
		actor, ok := auth.ActorFrom(ctx)
		if !ok {
			t.Fatal("returned context missing actor")
		}
		if actor.UserID != "u1" || actor.PermissionVersion != 12 || !actor.HasPermission("report.export") {
			t.Fatalf("actor = %+v", actor)
		}
		if _, ok := fieldperm.AccessFrom(ctx); !ok {
			t.Fatal("returned context missing field access")
		}
	})

	t.Run("unavailable user preserves sentinel", func(t *testing.T) {
		cases := []struct {
			name      string
			configure func(*fakeUserRepo)
		}{
			{
				name: "not found error",
				configure: func(u *fakeUserRepo) {
					u.user = nil
					u.findErr = domain.ErrNotFound
				},
			},
			{
				name: "nil user without error",
				configure: func(u *fakeUserRepo) {
					u.user = nil
					u.findErr = nil
				},
			},
			{
				name: "disabled user",
				configure: func(u *fakeUserRepo) {
					u.user = activeUser()
					u.user.Status = domain.UserStatusDisabled
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				users := &fakeUserRepo{user: activeUser(), roleIDs: []string{"r1"}}
				tc.configure(users)
				loader := &ContextLoader{Deps: ActorDeps{
					Users: users,
					Roles: &fakeRoleRepo{},
					Orgs:  &fakeOrgRepo{org: &domain.Org{ID: "o1", Path: "/root/o1"}},
				}}
				ctx, err := loader.LoadOwnerContext(context.Background(), "t1", "u1")
				if !errors.Is(err, ErrActorUnavailable) {
					t.Fatalf("error = %v, want ErrActorUnavailable", err)
				}
				if !strings.Contains(err.Error(), "u1") {
					t.Fatalf("error = %q, want it to include user id u1", err.Error())
				}
				if ctx == nil {
					t.Fatal("LoadOwnerContext returned nil context on error")
				}
				if _, ok := auth.ActorFrom(ctx); ok {
					t.Fatal("failed LoadOwnerContext must not attach an actor")
				}
			})
		}
	})

	t.Run("repository failure is propagated without unavailable sentinel", func(t *testing.T) {
		repoErr := errors.New("database down")
		users := &fakeUserRepo{findErr: repoErr}
		loader := &ContextLoader{Deps: ActorDeps{
			Users: users,
			Roles: &fakeRoleRepo{},
			Orgs:  &fakeOrgRepo{org: &domain.Org{ID: "o1", Path: "/root/o1"}},
		}}
		ctx, err := loader.LoadOwnerContext(context.Background(), "t1", "u1")
		if !errors.Is(err, repoErr) {
			t.Fatalf("error = %v, want errors.Is(%v)", err, repoErr)
		}
		if errors.Is(err, ErrActorUnavailable) {
			t.Fatalf("repository error = %v, must not be ErrActorUnavailable", err)
		}
		if ctx == nil {
			t.Fatal("LoadOwnerContext returned nil context on error")
		}
	})

	t.Run("canceled context is propagated without unavailable sentinel", func(t *testing.T) {
		users := &fakeUserRepo{findErr: fmt.Errorf("query owner: %w", context.Canceled)}
		loader := &ContextLoader{Deps: ActorDeps{
			Users: users,
			Roles: &fakeRoleRepo{},
			Orgs:  &fakeOrgRepo{org: &domain.Org{ID: "o1", Path: "/root/o1"}},
		}}
		_, err := loader.LoadOwnerContext(context.Background(), "t1", "u1")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want errors.Is(context.Canceled)", err)
		}
		if errors.Is(err, ErrActorUnavailable) {
			t.Fatalf("canceled error = %v, must not be ErrActorUnavailable", err)
		}
	})

	t.Run("permission load failure is propagated", func(t *testing.T) {
		sentinel := errors.New("role query failed")
		users := &fakeUserRepo{user: activeUser(), roleIDs: []string{"r1"}}
		roles := &fakeRoleRepo{roleCodesErr: sentinel}
		loader := &ContextLoader{Deps: ActorDeps{
			Users: users,
			Roles: roles,
			Orgs:  &fakeOrgRepo{org: &domain.Org{ID: "o1", Path: "/root/o1"}},
		}}
		_, err := loader.LoadOwnerContext(context.Background(), "t1", "u1")
		if !errors.Is(err, sentinel) {
			t.Fatalf("error = %v, want sentinel", err)
		}
		if errors.Is(err, ErrActorUnavailable) {
			t.Fatalf("permission error = %v, must not be ErrActorUnavailable", err)
		}
	})
}

func TestAuthMiddlewarePreservesBehavior(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tokenService := security.NewTokenService("test-secret", "mlf-erp", time.Minute)

	newRouter := func(deps ActorDeps, dataScopes DataScopeResolver, captured *auth.Actor, capturedTenant *tenant.Info, called *bool) *gin.Engine {
		router := gin.New()
		router.Use(Auth(tokenService, deps.Users, deps.Roles, deps.Orgs, dataScopes))
		router.GET("/whoami", func(c *gin.Context) {
			*called = true
			if actor, ok := auth.ActorFrom(c.Request.Context()); ok {
				*captured = actor
			}
			if info, ok := tenant.From(c.Request.Context()); ok {
				*capturedTenant = info
			}
			c.Status(http.StatusNoContent)
		})
		return router
	}

	validToken := func(t *testing.T, user *domain.User) string {
		t.Helper()
		token, _, err := tokenService.GenerateAccessToken(user.ID, user.TenantID, user.OrgID, user.Username)
		if err != nil {
			t.Fatalf("GenerateAccessToken() error = %v", err)
		}
		return token
	}

	decodeError := func(t *testing.T, body []byte) (string, string) {
		t.Helper()
		var payload struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("decode response %s: %v", string(body), err)
		}
		return payload.Code, payload.Message
	}

	t.Run("authenticates and builds actor context", func(t *testing.T) {
		user := activeUser()
		users := &fakeUserRepo{user: user, roleIDs: []string{"r1"}, dataScope: domain.DataScopeDept}
		roles := &fakeRoleRepo{roleCodes: []string{"sales"}, permissions: []string{"report.read"}}
		orgs := &fakeOrgRepo{org: &domain.Org{ID: "o1", Path: "/root/company/dept"}}
		captured := auth.Actor{}
		capturedInfo := tenant.Info{}
		called := false
		router := newRouter(ActorDeps{Users: users, Roles: roles, Orgs: orgs}, nil, &captured, &capturedInfo, &called)

		request := httptest.NewRequest(http.MethodGet, "/whoami", nil)
		request.Header.Set("Authorization", "Bearer "+validToken(t, user))
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)

		if recorder.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204; body=%s", recorder.Code, recorder.Body.String())
		}
		if !called {
			t.Fatal("handler was not called")
		}
		if captured.UserID != "u1" || captured.TenantID != "t1" || captured.UserName != "Alice" ||
			captured.OrgPath != "/root/company/dept" || captured.DataScope != domain.DataScopeDept ||
			captured.PermissionVersion != 0 {
			t.Fatalf("captured actor = %+v", captured)
		}
		if !slices.Equal(captured.Roles, []string{"sales"}) || !slices.Equal(captured.RoleIDs, []string{"r1"}) ||
			!slices.Equal(captured.Permissions, []string{"report.read"}) {
			t.Fatalf("captured actor grants = %+v", captured)
		}
		if capturedInfo.ID != "t1" || capturedInfo.OrgID != "o1" {
			t.Fatalf("captured tenant = %+v", capturedInfo)
		}
	})

	errorCases := []struct {
		name       string
		authHeader func(*testing.T, *domain.User) string
		users      func(*domain.User) *fakeUserRepo
		roles      func() *fakeRoleRepo
		wantStatus int
		wantCode   string
		wantMsg    string
	}{
		{
			name:       "missing bearer token",
			authHeader: func(*testing.T, *domain.User) string { return "" },
			users:      func(u *domain.User) *fakeUserRepo { return &fakeUserRepo{user: u, roleIDs: []string{"r1"}} },
			roles: func() *fakeRoleRepo {
				return &fakeRoleRepo{roleCodes: []string{"sales"}, permissions: []string{"report.read"}}
			},
			wantStatus: http.StatusUnauthorized,
			wantCode:   httpx.CodeUnauthorized,
			wantMsg:    "missing bearer token",
		},
		{
			name:       "invalid token",
			authHeader: func(*testing.T, *domain.User) string { return "Bearer not-a-token" },
			users:      func(u *domain.User) *fakeUserRepo { return &fakeUserRepo{user: u, roleIDs: []string{"r1"}} },
			roles: func() *fakeRoleRepo {
				return &fakeRoleRepo{roleCodes: []string{"sales"}, permissions: []string{"report.read"}}
			},
			wantStatus: http.StatusUnauthorized,
			wantCode:   httpx.CodeUnauthorized,
			wantMsg:    "invalid or expired token",
		},
		{
			name:       "user not found",
			authHeader: func(t *testing.T, u *domain.User) string { return "Bearer " + validToken(t, u) },
			users: func(*domain.User) *fakeUserRepo {
				return &fakeUserRepo{findErr: domain.ErrNotFound, roleIDs: []string{"r1"}}
			},
			roles: func() *fakeRoleRepo {
				return &fakeRoleRepo{roleCodes: []string{"sales"}, permissions: []string{"report.read"}}
			},
			wantStatus: http.StatusUnauthorized,
			wantCode:   httpx.CodeUnauthorized,
			wantMsg:    "user not found or disabled",
		},
		{
			name:       "user disabled",
			authHeader: func(t *testing.T, u *domain.User) string { return "Bearer " + validToken(t, u) },
			users: func(u *domain.User) *fakeUserRepo {
				disabled := *u
				disabled.Status = domain.UserStatusDisabled
				return &fakeUserRepo{user: &disabled, roleIDs: []string{"r1"}}
			},
			roles: func() *fakeRoleRepo {
				return &fakeRoleRepo{roleCodes: []string{"sales"}, permissions: []string{"report.read"}}
			},
			wantStatus: http.StatusUnauthorized,
			wantCode:   httpx.CodeUnauthorized,
			wantMsg:    "user not found or disabled",
		},
		{
			name:       "role codes failure",
			authHeader: func(t *testing.T, u *domain.User) string { return "Bearer " + validToken(t, u) },
			users:      func(u *domain.User) *fakeUserRepo { return &fakeUserRepo{user: u, roleIDs: []string{"r1"}} },
			roles: func() *fakeRoleRepo {
				return &fakeRoleRepo{roleCodesErr: errors.New("boom")}
			},
			wantStatus: http.StatusInternalServerError,
			wantCode:   httpx.CodeInternal,
			wantMsg:    "failed to load roles",
		},
		{
			name:       "role ids failure",
			authHeader: func(t *testing.T, u *domain.User) string { return "Bearer " + validToken(t, u) },
			users: func(u *domain.User) *fakeUserRepo {
				return &fakeUserRepo{user: u, roleIDsErr: errors.New("boom")}
			},
			roles: func() *fakeRoleRepo {
				return &fakeRoleRepo{roleCodes: []string{"sales"}, permissions: []string{"report.read"}}
			},
			wantStatus: http.StatusInternalServerError,
			wantCode:   httpx.CodeInternal,
			wantMsg:    "failed to load role ids",
		},
		{
			name:       "permissions failure",
			authHeader: func(t *testing.T, u *domain.User) string { return "Bearer " + validToken(t, u) },
			users:      func(u *domain.User) *fakeUserRepo { return &fakeUserRepo{user: u, roleIDs: []string{"r1"}} },
			roles: func() *fakeRoleRepo {
				return &fakeRoleRepo{roleCodes: []string{"sales"}, permissionsErr: errors.New("boom")}
			},
			wantStatus: http.StatusInternalServerError,
			wantCode:   httpx.CodeInternal,
			wantMsg:    "failed to load permissions",
		},
	}

	for _, tc := range errorCases {
		t.Run(tc.name, func(t *testing.T) {
			user := activeUser()
			captured := auth.Actor{}
			capturedInfo := tenant.Info{}
			called := false
			router := newRouter(
				ActorDeps{
					Users: tc.users(user),
					Roles: tc.roles(),
					Orgs:  &fakeOrgRepo{org: &domain.Org{ID: "o1", Path: "/root/o1"}},
				},
				nil,
				&captured,
				&capturedInfo,
				&called,
			)

			request := httptest.NewRequest(http.MethodGet, "/whoami", nil)
			if header := tc.authHeader(t, user); header != "" {
				request.Header.Set("Authorization", header)
			}
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)

			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, tc.wantStatus, recorder.Body.String())
			}
			code, message := decodeError(t, recorder.Body.Bytes())
			if code != tc.wantCode || message != tc.wantMsg {
				t.Fatalf("error = (%q, %q), want (%q, %q)", code, message, tc.wantCode, tc.wantMsg)
			}
			if called {
				t.Fatal("handler must not be called on authentication failure")
			}
		})
	}
}
