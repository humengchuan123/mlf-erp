package domain

import "testing"

func stringPtr(value string) *string { return &value }

func TestResolveDataScopePrecedence(t *testing.T) {
	inputs := DataScopeInputs{
		UserRule:   stringPtr(DataScopeDept),
		RoleRules:  map[string]string{"r1": DataScopeCompany, "r2": DataScopeAll},
		OrgRule:    stringPtr(DataScopeSelf),
		Membership: DataScopeCompany,
	}

	if got := ResolveDataScope(inputs, true); got.DataScope != DataScopeAll || got.Source != DataScopeSourceSuperAdmin {
		t.Fatalf("super admin resolution = %+v, want all/super_admin", got)
	}
	if got := ResolveDataScope(inputs, false); got.DataScope != DataScopeDept || got.Source != DataScopeSourceUser {
		t.Fatalf("user rule resolution = %+v, want dept/user", got)
	}

	inputs.UserRule = nil
	if got := ResolveDataScope(inputs, false); got.DataScope != DataScopeAll || got.Source != DataScopeSourceRole {
		t.Fatalf("role union resolution = %+v, want all/role", got)
	}
	inputs.RoleRules = map[string]string{"r1": DataScopeDept, "r2": DataScopeCompany}
	if got := ResolveDataScope(inputs, false); got.DataScope != DataScopeCompany || got.Source != DataScopeSourceRole {
		t.Fatalf("widest role resolution = %+v, want company/role", got)
	}

	inputs.RoleRules = nil
	if got := ResolveDataScope(inputs, false); got.DataScope != DataScopeSelf || got.Source != DataScopeSourceOrg {
		t.Fatalf("org resolution = %+v, want self/org", got)
	}

	inputs.OrgRule = nil
	if got := ResolveDataScope(inputs, false); got.DataScope != DataScopeCompany || got.Source != DataScopeSourceMembership {
		t.Fatalf("membership resolution = %+v, want company/membership", got)
	}

	inputs.Membership = ""
	if got := ResolveDataScope(inputs, false); got.DataScope != DataScopeSelf || got.Source != DataScopeSourceDefault {
		t.Fatalf("default resolution = %+v, want self/default", got)
	}

	// Invalid persisted values fall through to the next tier.
	inputs.UserRule = stringPtr("invalid")
	inputs.RoleRules = map[string]string{"r1": "invalid"}
	inputs.OrgRule = stringPtr(DataScopeAll)
	if got := ResolveDataScope(inputs, false); got.DataScope != DataScopeAll || got.Source != DataScopeSourceOrg {
		t.Fatalf("invalid rule fallback = %+v, want all/org", got)
	}
}

func TestValidDataScopeAndSubjectType(t *testing.T) {
	for _, scope := range []string{DataScopeAll, DataScopeCompany, DataScopeDept, DataScopeSelf} {
		if !ValidDataScope(scope) {
			t.Fatalf("ValidDataScope(%q) = false, want true", scope)
		}
	}
	if ValidDataScope("team") || ValidDataScope("") {
		t.Fatal("invalid data scope accepted")
	}
	for _, subject := range []string{SubjectTypeRole, SubjectTypeUser, SubjectTypeOrg} {
		if !ValidSubjectType(subject) {
			t.Fatalf("ValidSubjectType(%q) = false, want true", subject)
		}
	}
	if ValidSubjectType("group") {
		t.Fatal("invalid subject type accepted")
	}
}
