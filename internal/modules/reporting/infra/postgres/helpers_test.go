package postgres

import (
	"reflect"
	"testing"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
)

func TestMonthRange(t *testing.T) {
	cases := []struct {
		name  string
		month string
		start string
		end   string
		ok    bool
	}{
		{name: "january", month: "2026-01", start: "2026-01-01", end: "2026-01-31", ok: true},
		{name: "non-leap february", month: "2026-02", start: "2026-02-01", end: "2026-02-28", ok: true},
		{name: "leap february", month: "2024-02", start: "2024-02-01", end: "2024-02-29", ok: true},
		{name: "century leap february", month: "2000-02", start: "2000-02-01", end: "2000-02-29", ok: true},
		{name: "century non-leap february", month: "1900-02", start: "1900-02-01", end: "1900-02-28", ok: true},
		{name: "april", month: "2026-04", start: "2026-04-01", end: "2026-04-30", ok: true},
		{name: "december rollover", month: "2026-12", start: "2026-12-01", end: "2026-12-31", ok: true},
		{name: "empty", month: "", ok: false},
		{name: "month zero", month: "2026-00", ok: false},
		{name: "month thirteen", month: "2026-13", ok: false},
		{name: "missing month", month: "2026", ok: false},
		{name: "full date rejected", month: "2026-12-01", ok: false},
		{name: "non numeric", month: "abcd-ef", ok: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			start, end, ok := monthRange(tc.month)
			if ok != tc.ok || start != tc.start || end != tc.end {
				t.Fatalf("monthRange(%q) = %q, %q, %v; want %q, %q, %v",
					tc.month, start, end, ok, tc.start, tc.end, tc.ok)
			}
		})
	}
}

func TestAppendOrgScope(t *testing.T) {
	const deptConditionForB = " AND EXISTS (SELECT 1 FROM erp.organizations so WHERE so.tenant_id = b.tenant_id AND so.id = b.org_id AND (so.path = $2 OR so.path LIKE $2 || '/%'))"
	const companyConditionForV = " AND EXISTS (SELECT 1 FROM erp.organizations so WHERE so.tenant_id = v.tenant_id AND so.id = v.org_id AND (so.path = $2 OR so.path LIKE $2 || '/%'))"

	cases := []struct {
		name      string
		baseWhere string
		baseArgs  []any
		alias     string
		filter    scope.Filter
		wantWhere string
		wantArgs  []any
	}{
		{
			name:      "all leaves query and args unchanged",
			baseWhere: "b.tenant_id = $1",
			baseArgs:  []any{"tenant-1"},
			alias:     "b",
			filter:    scope.Filter{DataScope: "all", OrgID: "org-1", OrgPath: "", CompanyPath: ""},
			wantWhere: "b.tenant_id = $1",
			wantArgs:  []any{"tenant-1"},
		},
		{
			name:      "self constrains to caller org",
			baseWhere: "b.tenant_id = $1",
			baseArgs:  []any{"tenant-1"},
			alias:     "b",
			filter:    scope.Filter{DataScope: "self", OrgID: "org-1"},
			wantWhere: "b.tenant_id = $1 AND b.org_id = $2",
			wantArgs:  []any{"tenant-1", "org-1"},
		},
		{
			name:      "empty data scope defaults to self",
			baseWhere: "b.tenant_id = $1",
			baseArgs:  []any{"tenant-1"},
			alias:     "b",
			filter:    scope.Filter{OrgID: "org-1"},
			wantWhere: "b.tenant_id = $1 AND b.org_id = $2",
			wantArgs:  []any{"tenant-1", "org-1"},
		},
		{
			name:      "self without org returns empty set",
			baseWhere: "b.tenant_id = $1",
			baseArgs:  []any{"tenant-1"},
			alias:     "b",
			filter:    scope.Filter{DataScope: "self"},
			wantWhere: "b.tenant_id = $1 AND 1 = 0",
			wantArgs:  []any{"tenant-1"},
		},
		{
			name:      "placeholder numbering continues after existing args",
			baseWhere: "b.tenant_id = $1 AND b.status = 'active'",
			baseArgs:  []any{"tenant-1", "unused"},
			alias:     "b",
			filter:    scope.Filter{DataScope: "self", OrgID: "org-1"},
			wantWhere: "b.tenant_id = $1 AND b.status = 'active' AND b.org_id = $3",
			wantArgs:  []any{"tenant-1", "unused", "org-1"},
		},
		{
			name:      "dept uses org path prefix",
			baseWhere: "b.tenant_id = $1",
			baseArgs:  []any{"tenant-1"},
			alias:     "b",
			filter:    scope.Filter{DataScope: "dept", OrgID: "org-1", OrgPath: "/root/east", CompanyPath: "/root"},
			wantWhere: "b.tenant_id = $1" + deptConditionForB,
			wantArgs:  []any{"tenant-1", "/root/east"},
		},
		{
			name:      "dept without org path returns empty set",
			baseWhere: "b.tenant_id = $1",
			baseArgs:  []any{"tenant-1"},
			alias:     "b",
			filter:    scope.Filter{DataScope: "dept", OrgID: "org-1", CompanyPath: "/root"},
			wantWhere: "b.tenant_id = $1 AND 1 = 0",
			wantArgs:  []any{"tenant-1"},
		},
		{
			name:      "company uses company path instead of org path",
			baseWhere: "v.tenant_id = $1",
			baseArgs:  []any{"tenant-1"},
			alias:     "v",
			filter:    scope.Filter{DataScope: "company", OrgID: "org-1", OrgPath: "/root/east", CompanyPath: "/root"},
			wantWhere: "v.tenant_id = $1" + companyConditionForV,
			wantArgs:  []any{"tenant-1", "/root"},
		},
		{
			name:      "company without company path returns empty set",
			baseWhere: "v.tenant_id = $1",
			baseArgs:  []any{"tenant-1"},
			alias:     "v",
			filter:    scope.Filter{DataScope: "company", OrgID: "org-1", OrgPath: "/root/east"},
			wantWhere: "v.tenant_id = $1 AND 1 = 0",
			wantArgs:  []any{"tenant-1"},
		},
		{
			name:      "unknown data scope returns empty set",
			baseWhere: "b.tenant_id = $1",
			baseArgs:  []any{"tenant-1"},
			alias:     "b",
			filter:    scope.Filter{DataScope: "team", OrgID: "org-1", OrgPath: "/root", CompanyPath: "/root"},
			wantWhere: "b.tenant_id = $1 AND 1 = 0",
			wantArgs:  []any{"tenant-1"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			where, args := appendOrgScope(tc.baseWhere, tc.baseArgs, tc.alias, tc.filter)
			if where != tc.wantWhere {
				t.Fatalf("where = %q, want %q", where, tc.wantWhere)
			}
			if !reflect.DeepEqual(args, tc.wantArgs) {
				t.Fatalf("args = %#v, want %#v", args, tc.wantArgs)
			}
		})
	}
}

func TestAppendTimestampPredicates(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)

	t.Run("lower appends parameterized date bound", func(t *testing.T) {
		where, args := appendTimestampLower("t.tenant_id = $1", []any{"tenant-1"}, "t.occurred_at", &start)
		wantWhere := "t.tenant_id = $1 AND t.occurred_at >= $2::date"
		if where != wantWhere {
			t.Fatalf("where = %q, want %q", where, wantWhere)
		}
		wantArgs := []any{"tenant-1", "2026-12-01"}
		if !reflect.DeepEqual(args, wantArgs) {
			t.Fatalf("args = %#v, want %#v", args, wantArgs)
		}
	})

	t.Run("upper uses exclusive next day boundary", func(t *testing.T) {
		lowerWhere, lowerArgs := appendTimestampLower("t.tenant_id = $1", []any{"tenant-1"}, "t.occurred_at", &start)
		where, args := appendTimestampUpper(lowerWhere, lowerArgs, "t.occurred_at", &end)
		wantWhere := "t.tenant_id = $1 AND t.occurred_at >= $2::date AND t.occurred_at < ($3::date + 1)"
		if where != wantWhere {
			t.Fatalf("where = %q, want %q", where, wantWhere)
		}
		wantArgs := []any{"tenant-1", "2026-12-01", "2026-12-31"}
		if !reflect.DeepEqual(args, wantArgs) {
			t.Fatalf("args = %#v, want %#v", args, wantArgs)
		}
	})

	t.Run("nil dates leave query and args unchanged", func(t *testing.T) {
		const baseWhere = "t.tenant_id = $1"
		baseArgs := []any{"tenant-1"}

		where, args := appendTimestampLower(baseWhere, baseArgs, "t.occurred_at", nil)
		if where != baseWhere || !reflect.DeepEqual(args, baseArgs) {
			t.Fatalf("lower nil: where = %q args = %#v", where, args)
		}
		where, args = appendTimestampUpper(where, args, "t.occurred_at", nil)
		if where != baseWhere || !reflect.DeepEqual(args, baseArgs) {
			t.Fatalf("upper nil: where = %q args = %#v", where, args)
		}
	})
}

func TestSliceRows(t *testing.T) {
	rows := []domain.ReportRow{
		{Values: map[string]any{"account": "ap"}},
		{Values: map[string]any{"account": "ar"}},
		{Values: map[string]any{"account": "inventory"}},
	}
	maxInt := int(^uint(0) >> 1)
	cases := []struct {
		name   string
		limit  int
		offset int
		want   []string
	}{
		{name: "first page", limit: 2, offset: 0, want: []string{"ap", "ar"}},
		{name: "partial final page", limit: 2, offset: 2, want: []string{"inventory"}},
		{name: "limit larger than rows", limit: 20, offset: 0, want: []string{"ap", "ar", "inventory"}},
		{name: "offset at end", limit: 2, offset: 3, want: []string{}},
		{name: "offset past end", limit: 2, offset: 10, want: []string{}},
		{name: "zero limit", limit: 0, offset: 0, want: []string{}},
		{name: "negative limit", limit: -1, offset: 0, want: []string{}},
		{name: "negative offset starts at first row", limit: 2, offset: -3, want: []string{"ap", "ar"}},
		{name: "huge limit does not overflow", limit: maxInt, offset: 1, want: []string{"ar", "inventory"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := sliceRows(rows, tc.limit, tc.offset)
			if got == nil {
				t.Fatal("sliceRows returned nil slice")
			}
			gotAccounts := make([]string, len(got))
			for i, row := range got {
				gotAccounts[i], _ = row.Values["account"].(string)
			}
			if !reflect.DeepEqual(gotAccounts, tc.want) {
				t.Fatalf("accounts = %#v, want %#v", gotAccounts, tc.want)
			}
		})
	}
}

func TestAsOfDate(t *testing.T) {
	value := time.Date(2026, 12, 31, 23, 30, 0, 0, time.FixedZone("UTC+8", 8*3600))
	if got := asOfDate(&value); got != "2026-12-31" {
		t.Fatalf("asOfDate = %q, want 2026-12-31", got)
	}
	before := time.Now().UTC().Format("2006-01-02")
	got := asOfDate(nil)
	after := time.Now().UTC().Format("2006-01-02")
	if got != before && got != after {
		t.Fatalf("asOfDate(nil) = %q, want between %q and %q", got, before, after)
	}
}

func TestParseDecimal(t *testing.T) {
	value, err := parseDecimal("123.4500")
	if err != nil {
		t.Fatalf("parseDecimal error = %v", err)
	}
	if value.StringFixed(4) != "123.4500" {
		t.Fatalf("parseDecimal = %q, want 123.4500", value.StringFixed(4))
	}
	if _, err := parseDecimal("not-a-number"); err == nil {
		t.Fatal("parseDecimal accepted invalid input")
	}
}

func TestBuildReconciliationRow(t *testing.T) {
	row, err := buildReconciliationRow(
		"ar",
		glAccountMapping{accountCode: "1122", accountName: "应收账款"},
		"100.005", "100.00", "2026-12-31",
	)
	if err != nil {
		t.Fatalf("buildReconciliationRow error = %v", err)
	}
	want := map[string]any{
		"account":          "ar",
		"account_code":     "1122",
		"account_name":     "应收账款",
		"subledger_amount": "100.0050",
		"gl_amount":        "100.0000",
		"difference":       "0.0050",
		"status":           "balanced",
	}
	if !reflect.DeepEqual(row.Values, want) {
		t.Fatalf("values = %#v, want %#v", row.Values, want)
	}
	if row.Drilldown == nil || row.Drilldown.ReportKey != "ar-aging" || row.Drilldown.Params["as_of"] != "2026-12-31" {
		t.Fatalf("drilldown = %+v", row.Drilldown)
	}

	mismatch, err := buildReconciliationRow(
		"inventory",
		glAccountMapping{accountCode: "1405", accountName: "库存商品"},
		"100.00", "100.02", "2026-12-31",
	)
	if err != nil {
		t.Fatalf("buildReconciliationRow mismatch error = %v", err)
	}
	if mismatch.Values["difference"] != "-0.0200" || mismatch.Values["status"] != "mismatch" {
		t.Fatalf("mismatch values = %#v", mismatch.Values)
	}

	missing, err := buildReconciliationRow("ap", glAccountMapping{}, "0", "0", "2026-12-31")
	if err != nil {
		t.Fatalf("buildReconciliationRow missing mapping error = %v", err)
	}
	if missing.Values["account_code"] != "" || missing.Values["account_name"] != "" ||
		missing.Values["subledger_amount"] != "0.0000" || missing.Values["gl_amount"] != "0.0000" ||
		missing.Values["status"] != "balanced" {
		t.Fatalf("missing mapping values = %#v", missing.Values)
	}
}

func TestReconciliationDrilldown(t *testing.T) {
	cases := []struct {
		account   string
		reportKey string
		params    map[string]string
	}{
		{account: "ar", reportKey: "ar-aging", params: map[string]string{"as_of": "2026-12-31"}},
		{account: "ap", reportKey: "ap-aging", params: map[string]string{"as_of": "2026-12-31"}},
		{account: "inventory", reportKey: "inventory-balance", params: map[string]string{}},
	}
	for _, tc := range cases {
		drilldown := reconciliationDrilldown(tc.account, "2026-12-31")
		if drilldown == nil || drilldown.ReportKey != tc.reportKey {
			t.Fatalf("drilldown(%q) = %+v", tc.account, drilldown)
		}
		if drilldown.Params == nil || !reflect.DeepEqual(drilldown.Params, tc.params) {
			t.Fatalf("drilldown(%q) params = %#v, want %#v", tc.account, drilldown.Params, tc.params)
		}
	}
	if drilldown := reconciliationDrilldown("unknown", "2026-12-31"); drilldown != nil {
		t.Fatalf("drilldown(unknown) = %+v, want nil", drilldown)
	}
}
