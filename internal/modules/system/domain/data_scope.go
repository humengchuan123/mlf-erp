package domain

import "time"

const (
	DataScopeAll     = "all"
	DataScopeCompany = "company"
	DataScopeDept    = "dept"
	DataScopeSelf    = "self"

	DataScopeSourceSuperAdmin = "super_admin"
	DataScopeSourceUser       = "user"
	DataScopeSourceRole       = "role"
	DataScopeSourceOrg        = "org"
	DataScopeSourceMembership = "membership"
	DataScopeSourceDefault    = "default"
)

func ValidDataScope(value string) bool {
	switch value {
	case DataScopeAll, DataScopeCompany, DataScopeDept, DataScopeSelf:
		return true
	default:
		return false
	}
}

func dataScopeRank(value string) int {
	switch value {
	case DataScopeAll:
		return 4
	case DataScopeCompany:
		return 3
	case DataScopeDept:
		return 2
	case DataScopeSelf:
		return 1
	default:
		return 0
	}
}

func widerDataScope(a, b string) string {
	if dataScopeRank(b) > dataScopeRank(a) {
		return b
	}
	return a
}

type DataScopeResolution struct {
	DataScope string
	Source    string
}

// DataScopeInputs holds the persisted scope signals for one user.
type DataScopeInputs struct {
	UserRule   *string
	RoleRules  map[string]string // roleID -> data_scope
	OrgRule    *string
	Membership string
}

// ResolveDataScope applies the precedence super admin > user rule > widest
// role rule > primary org rule > membership fallback > self.
func ResolveDataScope(inputs DataScopeInputs, isSuperAdmin bool) DataScopeResolution {
	if isSuperAdmin {
		return DataScopeResolution{DataScope: DataScopeAll, Source: DataScopeSourceSuperAdmin}
	}
	if inputs.UserRule != nil && ValidDataScope(*inputs.UserRule) {
		return DataScopeResolution{DataScope: *inputs.UserRule, Source: DataScopeSourceUser}
	}
	widest := ""
	for _, value := range inputs.RoleRules {
		if ValidDataScope(value) {
			widest = widerDataScope(widest, value)
		}
	}
	if widest != "" {
		return DataScopeResolution{DataScope: widest, Source: DataScopeSourceRole}
	}
	if inputs.OrgRule != nil && ValidDataScope(*inputs.OrgRule) {
		return DataScopeResolution{DataScope: *inputs.OrgRule, Source: DataScopeSourceOrg}
	}
	if ValidDataScope(inputs.Membership) {
		return DataScopeResolution{DataScope: inputs.Membership, Source: DataScopeSourceMembership}
	}
	return DataScopeResolution{DataScope: DataScopeSelf, Source: DataScopeSourceDefault}
}

type DataScopeRule struct {
	TenantID    string
	SubjectType string
	SubjectID   string
	SubjectCode string
	SubjectName string
	DataScope   string
	UpdatedBy   string
	UpdatedAt   time.Time
}
