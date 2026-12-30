package app

import (
	"context"
	"errors"
	"testing"

	"github.com/mlf-erp/mlf-erp/internal/modules/system/domain"
)

type fakeOrgRepo struct {
	orgs map[string]*domain.Org
}

func newFakeOrgRepo() *fakeOrgRepo {
	return &fakeOrgRepo{orgs: make(map[string]*domain.Org)}
}

func (r *fakeOrgRepo) Create(_ context.Context, org *domain.Org) error {
	copied := *org
	r.orgs[org.ID] = &copied
	return nil
}

func (r *fakeOrgRepo) Update(_ context.Context, org *domain.Org) error {
	copied := *org
	r.orgs[org.ID] = &copied
	return nil
}

func (r *fakeOrgRepo) Delete(_ context.Context, _, id string) error {
	delete(r.orgs, id)
	return nil
}

func (r *fakeOrgRepo) FindByID(_ context.Context, _, id string) (*domain.Org, error) {
	org, ok := r.orgs[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	copied := *org
	return &copied, nil
}

func (r *fakeOrgRepo) AncestorByType(_ context.Context, _, orgID, orgType string) (*domain.Org, error) {
	org, ok := r.orgs[orgID]
	if !ok {
		return nil, domain.ErrNotFound
	}
	current := org
	for current != nil {
		if current.Type == orgType {
			copied := *current
			return &copied, nil
		}
		current = r.orgs[current.ParentID]
	}
	return nil, domain.ErrNotFound
}

func (r *fakeOrgRepo) List(_ context.Context, tenantID string) ([]*domain.Org, error) {
	result := make([]*domain.Org, 0)
	for _, org := range r.orgs {
		if org.TenantID == tenantID {
			copied := *org
			result = append(result, &copied)
		}
	}
	return result, nil
}

type fakeFieldPolicyRepo struct {
	policies map[string]*domain.FieldPolicy
}

func newFakeFieldPolicyRepo() *fakeFieldPolicyRepo {
	return &fakeFieldPolicyRepo{policies: make(map[string]*domain.FieldPolicy)}
}

func fieldPolicyKey(tenantID, subjectType, subjectID, resource, field string) string {
	return tenantID + "|" + subjectType + "|" + subjectID + "|" + resource + "|" + field
}

func (r *fakeFieldPolicyRepo) List(_ context.Context, tenantID string) ([]*domain.FieldPolicy, error) {
	result := make([]*domain.FieldPolicy, 0)
	for _, policy := range r.policies {
		if policy.TenantID == tenantID {
			copied := *policy
			result = append(result, &copied)
		}
	}
	return result, nil
}

func (r *fakeFieldPolicyRepo) FindByID(_ context.Context, tenantID, id string) (*domain.FieldPolicy, error) {
	for _, policy := range r.policies {
		if policy.TenantID == tenantID && policy.ID == id {
			copied := *policy
			return &copied, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (r *fakeFieldPolicyRepo) FindBySubjectField(
	_ context.Context, tenantID, subjectType, subjectID, resource, field string,
) (*domain.FieldPolicy, error) {
	policy, ok := r.policies[fieldPolicyKey(tenantID, subjectType, subjectID, resource, field)]
	if !ok {
		return nil, domain.ErrNotFound
	}
	copied := *policy
	return &copied, nil
}

func (r *fakeFieldPolicyRepo) Upsert(_ context.Context, policy *domain.FieldPolicy) (*domain.FieldPolicy, error) {
	key := fieldPolicyKey(policy.TenantID, policy.SubjectType, policy.SubjectID, policy.Resource, policy.Field)
	if existing, ok := r.policies[key]; ok {
		copied := *policy
		copied.ID = existing.ID
		r.policies[key] = &copied
		return &copied, nil
	}
	copied := *policy
	r.policies[key] = &copied
	return &copied, nil
}

func (r *fakeFieldPolicyRepo) Delete(_ context.Context, tenantID, id string) error {
	for key, policy := range r.policies {
		if policy.TenantID == tenantID && policy.ID == id {
			delete(r.policies, key)
			return nil
		}
	}
	return domain.ErrNotFound
}

type fakeDataScopeRepo struct {
	rules  map[string]*domain.DataScopeRule
	inputs map[string]domain.DataScopeInputs
	users  map[string][]*domain.User
}

func newFakeDataScopeRepo() *fakeDataScopeRepo {
	return &fakeDataScopeRepo{
		rules:  make(map[string]*domain.DataScopeRule),
		inputs: make(map[string]domain.DataScopeInputs),
		users:  make(map[string][]*domain.User),
	}
}

func ruleKey(tenantID, subjectType, subjectID string) string {
	return tenantID + "|" + subjectType + "|" + subjectID
}

func (r *fakeDataScopeRepo) LoadInputs(_ context.Context, _, userID, _ string, _ []string) (domain.DataScopeInputs, error) {
	return r.inputs[userID], nil
}

func (r *fakeDataScopeRepo) Resolve(ctx context.Context, tenantID, userID, orgID string, roleIDs []string, isSuperAdmin bool) (domain.DataScopeResolution, error) {
	inputs, err := r.LoadInputs(ctx, tenantID, userID, orgID, roleIDs)
	if err != nil {
		return domain.DataScopeResolution{}, err
	}
	return domain.ResolveDataScope(inputs, isSuperAdmin), nil
}

func (r *fakeDataScopeRepo) ListRules(_ context.Context, tenantID string) ([]*domain.DataScopeRule, error) {
	result := make([]*domain.DataScopeRule, 0)
	for _, rule := range r.rules {
		if rule.TenantID == tenantID {
			copied := *rule
			result = append(result, &copied)
		}
	}
	return result, nil
}

func (r *fakeDataScopeRepo) FindRule(_ context.Context, tenantID, subjectType, subjectID string) (*domain.DataScopeRule, error) {
	rule, ok := r.rules[ruleKey(tenantID, subjectType, subjectID)]
	if !ok {
		return nil, domain.ErrNotFound
	}
	copied := *rule
	return &copied, nil
}

func (r *fakeDataScopeRepo) UpsertRule(_ context.Context, rule *domain.DataScopeRule) (*domain.DataScopeRule, error) {
	copied := *rule
	r.rules[ruleKey(rule.TenantID, rule.SubjectType, rule.SubjectID)] = &copied
	return &copied, nil
}

func (r *fakeDataScopeRepo) DeleteRule(_ context.Context, tenantID, subjectType, subjectID string) error {
	key := ruleKey(tenantID, subjectType, subjectID)
	if _, ok := r.rules[key]; !ok {
		return domain.ErrNotFound
	}
	delete(r.rules, key)
	return nil
}

func (r *fakeDataScopeRepo) UsersForSubject(_ context.Context, tenantID, subjectType, subjectID string) ([]*domain.User, error) {
	return r.users[ruleKey(tenantID, subjectType, subjectID)], nil
}

func TestPermissionServiceCRUDAndGuards(t *testing.T) {
	repo := newFakePermissionRepo()
	repo.seedPermission(&domain.Permission{Code: "system.role.read", Name: "Read roles", Module: "system", Type: "api", IsSystem: true})
	service := NewPermissionService(repo)

	created, err := service.Create(context.Background(), "t1", PermissionInput{
		Code: "custom.report.read", Name: "Read reports", Module: "custom", Type: "api",
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.IsSystem || repo.bumpCount != 1 {
		t.Fatalf("created = %+v, bumpCount = %d; want custom permission and one bump", created, repo.bumpCount)
	}
	if _, err := service.Create(context.Background(), "t1", PermissionInput{
		Code: "Bad Code!", Name: "Bad", Module: "custom",
	}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("invalid code error = %v, want ErrInvalidInput", err)
	}
	if _, err := service.Create(context.Background(), "t1", PermissionInput{
		Code: "custom.report.read", Name: "Dup", Module: "custom",
	}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("duplicate code error = %v, want ErrConflict", err)
	}

	if _, _, err := service.Update(context.Background(), "t1", "system.role.read", PermissionInput{
		Name: "Hacked", Module: "system",
	}); !errors.Is(err, domain.ErrSystemPermission) {
		t.Fatalf("system permission update error = %v, want ErrSystemPermission", err)
	}
	before, after, err := service.Update(context.Background(), "t1", "custom.report.read", PermissionInput{
		Name: "Read reports v2", Module: "custom", Type: "menu", Description: "updated",
	})
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if before.Name != "Read reports" || after.Name != "Read reports v2" || after.Type != "menu" {
		t.Fatalf("Update() before/after = %+v / %+v", before, after)
	}
	before, after, err = service.Update(context.Background(), "t1", "custom.report.read", PermissionInput{
		Name: "Read reports v3", Module: "custom",
	})
	if err != nil {
		t.Fatalf("Update() without type error = %v", err)
	}
	if before.Type != "menu" || after.Type != "menu" || after.Name != "Read reports v3" {
		t.Fatalf("Update() without type changed type: before=%+v after=%+v", before, after)
	}

	repo.assigned["t1|custom.report.read"] = 1
	if _, err := service.Delete(context.Background(), "t1", "custom.report.read"); !errors.Is(err, domain.ErrPermissionInUse) {
		t.Fatalf("in-use delete error = %v, want ErrPermissionInUse", err)
	}
	if _, err := service.Delete(context.Background(), "t1", "system.role.read"); !errors.Is(err, domain.ErrSystemPermission) {
		t.Fatalf("system delete error = %v, want ErrSystemPermission", err)
	}
	repo.assigned["t1|custom.report.read"] = 0
	removed, err := service.Delete(context.Background(), "t1", "custom.report.read")
	if err != nil || removed.Code != "custom.report.read" {
		t.Fatalf("Delete() = %+v, %v; want deleted permission", removed, err)
	}
	if repo.bumpCount != 4 {
		t.Fatalf("bumpCount = %d, want 4", repo.bumpCount)
	}

	// Custom permissions are visible and mutable only in their owner tenant.
	if _, err := service.Create(context.Background(), "t1", PermissionInput{
		Code: "custom.tenant.only", Name: "Tenant only", Module: "custom",
	}); err != nil {
		t.Fatalf("Create() tenant permission error = %v", err)
	}
	t1List, err := service.List(context.Background(), "t1")
	if err != nil || findPermission(t1List, "custom.tenant.only") == nil {
		t.Fatalf("List(t1) = %v, %v; want tenant permission", t1List, err)
	}
	t2List, err := service.List(context.Background(), "t2")
	if err != nil || findPermission(t2List, "custom.tenant.only") != nil {
		t.Fatalf("List(t2) = %v, %v; want tenant permission hidden", t2List, err)
	}
	if _, _, err := service.Update(context.Background(), "t2", "custom.tenant.only", PermissionInput{
		Name: "Hijack", Module: "custom",
	}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("cross-tenant Update() error = %v, want ErrNotFound", err)
	}
	if _, err := service.Delete(context.Background(), "t2", "custom.tenant.only"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("cross-tenant Delete() error = %v, want ErrNotFound", err)
	}
	if _, err := service.Create(context.Background(), "t2", PermissionInput{
		Code: "custom.tenant.only", Name: "Duplicate", Module: "custom",
	}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("cross-tenant duplicate Create() error = %v, want ErrConflict", err)
	}
}

func findPermission(items []*domain.Permission, code string) *domain.Permission {
	for _, item := range items {
		if item.Code == code {
			return item
		}
	}
	return nil
}

func TestFieldPolicyServiceValidationAndUpsert(t *testing.T) {
	const (
		userID = "33333333-3333-3333-3333-333333333333"
		roleID = "11111111-1111-1111-1111-111111111111"
		orgID  = "22222222-2222-2222-2222-222222222222"
	)
	users := newFakeUserRepo()
	users.users[testKey("t1", userID)] = &domain.User{ID: userID, TenantID: "t1", Username: "target", Status: domain.UserStatusActive}
	roles := newFakeRoleRepo()
	roles.roles[roleID] = &domain.Role{ID: roleID, TenantID: "t1", Code: "viewer", Name: "Viewer"}
	orgs := newFakeOrgRepo()
	orgs.orgs[orgID] = &domain.Org{ID: orgID, TenantID: "t1", Code: "HQ", Name: "HQ", Type: domain.OrgTypeCompany}
	repo := newFakeFieldPolicyRepo()
	permissions := newFakePermissionRepo()
	service := NewFieldPolicyService(repo, users, roles, orgs, permissions)

	before, after, err := service.Upsert(context.Background(), UpsertFieldPolicyInput{
		TenantID: "t1", SubjectType: domain.SubjectTypeRole, SubjectID: roleID,
		Resource: "masterdata.partner", Field: "phone", ReadMode: domain.FieldReadAllow,
		WriteAllowed: true, ActorID: "admin",
	})
	if err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}
	if before != nil {
		t.Fatalf("first upsert before = %+v, want nil", before)
	}
	if after.Resource != "masterdata.partner" || after.Field != "phone" || after.ReadMode != domain.FieldReadAllow || !after.WriteAllowed {
		t.Fatalf("first upsert after = %+v", after)
	}
	if permissions.bumpCount != 1 {
		t.Fatalf("bumpCount = %d, want 1", permissions.bumpCount)
	}

	before, after, err = service.Upsert(context.Background(), UpsertFieldPolicyInput{
		TenantID: "t1", SubjectType: domain.SubjectTypeRole, SubjectID: roleID,
		Resource: "masterdata.partner", Field: "phone", ReadMode: domain.FieldReadMask,
		WriteAllowed: false, ActorID: "admin",
	})
	if err != nil {
		t.Fatalf("second Upsert() error = %v", err)
	}
	if before == nil || before.ReadMode != domain.FieldReadAllow || after.ReadMode != domain.FieldReadMask || after.WriteAllowed {
		t.Fatalf("second upsert before/after = %+v / %+v", before, after)
	}

	cases := []struct {
		name  string
		input UpsertFieldPolicyInput
		want  error
	}{
		{
			name: "unknown field",
			input: UpsertFieldPolicyInput{TenantID: "t1", SubjectType: domain.SubjectTypeRole, SubjectID: roleID,
				Resource: "masterdata.partner", Field: "unknown", ReadMode: domain.FieldReadAllow},
			want: domain.ErrInvalidInput,
		},
		{
			name: "invalid read mode",
			input: UpsertFieldPolicyInput{TenantID: "t1", SubjectType: domain.SubjectTypeRole, SubjectID: roleID,
				Resource: "masterdata.partner", Field: "email", ReadMode: "owner"},
			want: domain.ErrInvalidInput,
		},
		{
			name: "invalid subject id",
			input: UpsertFieldPolicyInput{TenantID: "t1", SubjectType: domain.SubjectTypeUser, SubjectID: "not-a-uuid",
				Resource: "masterdata.partner", Field: "email", ReadMode: domain.FieldReadAllow},
			want: domain.ErrInvalidInput,
		},
		{
			name: "missing subject",
			input: UpsertFieldPolicyInput{TenantID: "t1", SubjectType: domain.SubjectTypeUser, SubjectID: "11111111-1111-1111-1111-111111111111",
				Resource: "masterdata.partner", Field: "email", ReadMode: domain.FieldReadAllow},
			want: domain.ErrNotFound,
		},
	}
	for _, tc := range cases {
		if _, _, err := service.Upsert(context.Background(), tc.input); !errors.Is(err, tc.want) {
			t.Errorf("%s: error = %v, want %v", tc.name, err, tc.want)
		}
	}

	deleted, err := service.Delete(context.Background(), "t1", after.ID, "admin")
	if err != nil || deleted.ID != after.ID {
		t.Fatalf("Delete() = %+v, %v", deleted, err)
	}
	if permissions.bumpCount != 3 {
		t.Fatalf("bumpCount = %d, want 3", permissions.bumpCount)
	}
}

func TestDataScopeServicePreviewAndEffective(t *testing.T) {
	const (
		roleID = "11111111-1111-1111-1111-111111111111"
		userID = "22222222-2222-2222-2222-222222222222"
	)
	users := newFakeUserRepo()
	users.users[testKey("t1", userID)] = &domain.User{
		ID: userID, TenantID: "t1", OrgID: "dept", Username: "alice", DisplayName: "Alice", Status: domain.UserStatusActive,
	}
	users.userRoles[testKey("t1", userID)] = []string{roleID}
	roles := newFakeRoleRepo()
	roles.roles[roleID] = &domain.Role{ID: roleID, TenantID: "t1", Code: "viewer", Name: "Viewer"}
	roles.userRoles[testKey("t1", userID)] = []string{roleID}
	orgs := newFakeOrgRepo()
	orgs.orgs["hq"] = &domain.Org{ID: "hq", TenantID: "t1", Type: domain.OrgTypeCompany, Code: "HQ", Name: "HQ", Path: "/hq"}
	orgs.orgs["dept"] = &domain.Org{ID: "dept", TenantID: "t1", ParentID: "hq", Type: domain.OrgTypeDept, Code: "EAST", Name: "East", Path: "/hq/east"}
	orgs.orgs["south"] = &domain.Org{ID: "south", TenantID: "t1", ParentID: "hq", Type: domain.OrgTypeDept, Code: "SOUTH", Name: "South", Path: "/hq/south"}
	repo := newFakeDataScopeRepo()
	repo.inputs[userID] = domain.DataScopeInputs{RoleRules: map[string]string{}}
	repo.users[ruleKey("t1", domain.SubjectTypeRole, roleID)] = []*domain.User{users.users[testKey("t1", userID)]}
	permissions := newFakePermissionRepo()
	service := NewDataScopeService(repo, users, roles, orgs, permissions)

	preview, err := service.Preview(context.Background(), "t1", domain.SubjectTypeRole, roleID, domain.DataScopeCompany)
	if err != nil {
		t.Fatalf("Preview() error = %v", err)
	}
	if preview.Total != 1 || len(preview.AffectedUsers) != 1 {
		t.Fatalf("preview = %+v, want one affected user", preview)
	}
	row := preview.AffectedUsers[0]
	if row.Username != "alice" || row.CurrentScope != domain.DataScopeSelf || row.PreviewScope != domain.DataScopeCompany || row.PreviewSource != domain.DataScopeSourceRole {
		t.Fatalf("preview row = %+v", row)
	}

	before, after, err := service.UpsertRule(context.Background(), UpsertDataScopeRuleInput{
		TenantID: "t1", SubjectType: domain.SubjectTypeRole, SubjectID: roleID, DataScope: domain.DataScopeDept, ActorID: "admin",
	})
	if err != nil || before != nil || after.DataScope != domain.DataScopeDept {
		t.Fatalf("UpsertRule() before=%+v after=%+v err=%v", before, after, err)
	}
	if permissions.bumpCount != 1 {
		t.Fatalf("bumpCount = %d, want 1", permissions.bumpCount)
	}
	repo.inputs[userID] = domain.DataScopeInputs{RoleRules: map[string]string{roleID: domain.DataScopeDept}}
	if _, _, err := service.UpsertRule(context.Background(), UpsertDataScopeRuleInput{
		TenantID: "t1", SubjectType: domain.SubjectTypeRole, SubjectID: roleID, DataScope: "team",
	}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("invalid scope error = %v, want ErrInvalidInput", err)
	}

	effective, err := service.EffectiveForUser(context.Background(), "t1", userID)
	if err != nil {
		t.Fatalf("EffectiveForUser() error = %v", err)
	}
	if effective.EffectiveScope != domain.DataScopeDept || effective.EffectiveSource != domain.DataScopeSourceRole {
		t.Fatalf("effective = %+v, want dept/role", effective)
	}
	if len(effective.Roles) != 1 || effective.Roles[0] != "viewer" || effective.PrimaryOrgID != "dept" || effective.PrimaryOrg == nil {
		t.Fatalf("effective metadata = roles=%v primaryOrgID=%q primaryOrg=%+v", effective.Roles, effective.PrimaryOrgID, effective.PrimaryOrg)
	}
	if len(effective.AccessibleOrganizations) != 1 || effective.AccessibleOrganizations[0].ID != "dept" {
		t.Fatalf("dept accessible orgs = %+v, want dept only", effective.AccessibleOrganizations)
	}

	if _, err := service.DeleteRule(context.Background(), "t1", domain.SubjectTypeRole, roleID); err != nil {
		t.Fatalf("DeleteRule() error = %v", err)
	}
	repo.inputs[userID] = domain.DataScopeInputs{RoleRules: map[string]string{}}
	if permissions.bumpCount != 2 {
		t.Fatalf("bumpCount = %d, want 2", permissions.bumpCount)
	}
	if _, err := service.EffectiveForUser(context.Background(), "t1", "not-a-uuid"); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("malformed user ID error = %v, want ErrInvalidInput", err)
	}
}

func TestDataScopeServiceOrgFallbackMatchesEnforcement(t *testing.T) {
	const (
		roleID     = "11111111-1111-1111-1111-111111111111"
		userNoOrg  = "22222222-2222-2222-2222-222222222221"
		userOrphan = "22222222-2222-2222-2222-222222222222"
	)
	users := newFakeUserRepo()
	users.users[testKey("t1", userNoOrg)] = &domain.User{
		ID: userNoOrg, TenantID: "t1", OrgID: "", Username: "noorg", DisplayName: "No Org", Status: domain.UserStatusActive,
	}
	users.users[testKey("t1", userOrphan)] = &domain.User{
		ID: userOrphan, TenantID: "t1", OrgID: "orphan-dept", Username: "orphan", DisplayName: "Orphan", Status: domain.UserStatusActive,
	}
	users.userRoles[testKey("t1", userNoOrg)] = []string{roleID}
	users.userRoles[testKey("t1", userOrphan)] = []string{roleID}
	roles := newFakeRoleRepo()
	roles.roles[roleID] = &domain.Role{ID: roleID, TenantID: "t1", Code: "viewer", Name: "Viewer"}
	roles.userRoles[testKey("t1", userNoOrg)] = []string{roleID}
	roles.userRoles[testKey("t1", userOrphan)] = []string{roleID}
	orgs := newFakeOrgRepo()
	orgs.orgs["orphan-dept"] = &domain.Org{
		ID: "orphan-dept", TenantID: "t1", Type: domain.OrgTypeDept, Code: "ORPHAN", Name: "Orphan", Path: "/orphan",
	}
	repo := newFakeDataScopeRepo()
	repo.inputs[userNoOrg] = domain.DataScopeInputs{RoleRules: map[string]string{roleID: domain.DataScopeCompany}}
	repo.inputs[userOrphan] = domain.DataScopeInputs{RoleRules: map[string]string{roleID: domain.DataScopeCompany}}
	repo.users[ruleKey("t1", domain.SubjectTypeRole, roleID)] = []*domain.User{
		users.users[testKey("t1", userNoOrg)],
		users.users[testKey("t1", userOrphan)],
	}
	service := NewDataScopeService(repo, users, roles, orgs, newFakePermissionRepo())

	preview, err := service.Preview(context.Background(), "t1", domain.SubjectTypeRole, roleID, domain.DataScopeDept)
	if err != nil {
		t.Fatalf("Preview() error = %v", err)
	}
	if len(preview.AffectedUsers) != 2 {
		t.Fatalf("preview affected users = %d, want 2", len(preview.AffectedUsers))
	}
	for _, row := range preview.AffectedUsers {
		switch row.Username {
		case "noorg":
			if row.CurrentScope != domain.DataScopeSelf || row.PreviewScope != domain.DataScopeSelf {
				t.Fatalf("preview row for noorg = %+v, want self -> self fallback", row)
			}
		case "orphan":
			if row.CurrentScope != domain.DataScopeSelf || row.PreviewScope != domain.DataScopeDept ||
				row.PreviewSource != domain.DataScopeSourceRole {
				t.Fatalf("preview row for orphan = %+v, want self -> dept (org exists)", row)
			}
		default:
			t.Fatalf("unexpected preview row %+v", row)
		}
	}

	effectiveNoOrg, err := service.EffectiveForUser(context.Background(), "t1", userNoOrg)
	if err != nil {
		t.Fatalf("EffectiveForUser(no org) error = %v", err)
	}
	if effectiveNoOrg.EffectiveScope != domain.DataScopeSelf || len(effectiveNoOrg.AccessibleOrganizations) != 0 {
		t.Fatalf("no-org effective = %+v, want self with no accessible orgs", effectiveNoOrg)
	}
	effectiveOrphan, err := service.EffectiveForUser(context.Background(), "t1", userOrphan)
	if err != nil {
		t.Fatalf("EffectiveForUser(orphan) error = %v", err)
	}
	if effectiveOrphan.EffectiveScope != domain.DataScopeSelf || len(effectiveOrphan.AccessibleOrganizations) != 1 ||
		effectiveOrphan.AccessibleOrganizations[0].ID != "orphan-dept" {
		t.Fatalf("orphan company effective = %+v, want self limited to primary org", effectiveOrphan)
	}
	// Explicit all still wins when there is no primary organization.
	repo.inputs[userNoOrg] = domain.DataScopeInputs{RoleRules: map[string]string{roleID: domain.DataScopeAll}}
	effectiveAll, err := service.EffectiveForUser(context.Background(), "t1", userNoOrg)
	if err != nil {
		t.Fatalf("EffectiveForUser(all) error = %v", err)
	}
	if effectiveAll.EffectiveScope != domain.DataScopeAll {
		t.Fatalf("no-org all effective = %+v, want all", effectiveAll)
	}
	// Dept only needs the primary org to exist.
	repo.inputs[userOrphan] = domain.DataScopeInputs{RoleRules: map[string]string{roleID: domain.DataScopeDept}}
	effectiveDept, err := service.EffectiveForUser(context.Background(), "t1", userOrphan)
	if err != nil {
		t.Fatalf("EffectiveForUser(dept) error = %v", err)
	}
	if effectiveDept.EffectiveScope != domain.DataScopeDept {
		t.Fatalf("orphan dept effective = %+v, want dept", effectiveDept)
	}
}

func TestAccessibleOrganizationsByScope(t *testing.T) {
	orgs := []*domain.Org{
		{ID: "hq", Type: domain.OrgTypeCompany, Code: "HQ", Path: "/hq"},
		{ID: "east", ParentID: "hq", Type: domain.OrgTypeDept, Code: "EAST", Path: "/hq/east"},
		{ID: "east-1", ParentID: "east", Type: domain.OrgTypeDept, Code: "EAST-1", Path: "/hq/east/team"},
		{ID: "south", ParentID: "hq", Type: domain.OrgTypeDept, Code: "SOUTH", Path: "/hq/south"},
	}
	cases := []struct {
		scope string
		orgID string
		want  []string
	}{
		{domain.DataScopeAll, "", []string{"hq", "east", "east-1", "south"}},
		{domain.DataScopeSelf, "east", []string{"east"}},
		{domain.DataScopeDept, "east", []string{"east", "east-1"}},
		{domain.DataScopeCompany, "east-1", []string{"hq", "east", "east-1", "south"}},
		{domain.DataScopeDept, "", nil},
	}
	for _, tc := range cases {
		got := accessibleOrganizations(orgs, tc.orgID, tc.scope)
		ids := make([]string, 0, len(got))
		for _, org := range got {
			ids = append(ids, org.ID)
		}
		if len(ids) != len(tc.want) {
			t.Errorf("accessibleOrganizations(%s, %s) = %v, want %v", tc.scope, tc.orgID, ids, tc.want)
			continue
		}
		for i := range ids {
			if ids[i] != tc.want[i] {
				t.Errorf("accessibleOrganizations(%s, %s) = %v, want %v", tc.scope, tc.orgID, ids, tc.want)
				break
			}
		}
	}
}
