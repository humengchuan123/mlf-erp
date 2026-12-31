package postgres

import (
	"fmt"

	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
)

// appendOrgScope filters rows by the caller's data scope using org_id only.
// It matches the semantics used by inventory and other reporting sources:
// empty scope is treated as self, missing org/path yields an empty result.
func appendOrgScope(where string, args []any, alias string, filter scope.Filter) (string, []any) {
	if filter.DataScope == "all" {
		return where, args
	}
	if filter.DataScope == "" {
		filter.DataScope = "self"
	}

	switch filter.DataScope {
	case "self":
		if filter.OrgID == "" {
			return where + " AND 1 = 0", args
		}
		args = append(args, filter.OrgID)
		where += fmt.Sprintf(" AND %s.org_id = $%d", alias, len(args))
	case "dept", "company":
		path := filter.OrgPath
		if filter.DataScope == "company" {
			path = filter.CompanyPath
		}
		if path == "" {
			return where + " AND 1 = 0", args
		}
		args = append(args, path)
		where += fmt.Sprintf(
			" AND EXISTS (SELECT 1 FROM erp.organizations so WHERE so.tenant_id = %s.tenant_id AND so.id = %s.org_id AND (so.path = $%d OR so.path LIKE $%d || '/%%'))",
			alias, alias, len(args), len(args),
		)
	default:
		return where + " AND 1 = 0", args
	}
	return where, args
}
