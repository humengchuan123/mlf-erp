package postgres

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/shopspring/decimal"
)

func TestBuildReconciliationBalanced(t *testing.T) {
	asOf := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	got := buildReconciliation(
		asOf,
		map[string]decimal.Decimal{"org-1": costDecimal("100.0000")},
		map[string]decimal.Decimal{"org-1": costDecimal("100.0000")},
		map[string]string{"org-1": "总部"},
		0,
	)

	if !got.AsOf.Equal(asOf) {
		t.Fatalf("AsOf = %v, want %v", got.AsOf, asOf)
	}
	if !got.InventoryValue.Equal(costDecimal("100")) {
		t.Fatalf("InventoryValue = %s, want 100", got.InventoryValue)
	}
	if !got.GLBalance.Equal(costDecimal("100")) {
		t.Fatalf("GLBalance = %s, want 100", got.GLBalance)
	}
	if !got.Difference.IsZero() {
		t.Fatalf("Difference = %s, want 0", got.Difference)
	}
	if !got.Tolerance.Equal(costDecimal("0.01")) {
		t.Fatalf("Tolerance = %s, want 0.01", got.Tolerance)
	}
	if !got.Balanced {
		t.Fatal("Balanced = false, want true")
	}
	if got.NegativeBalances != 0 {
		t.Fatalf("NegativeBalances = %d, want 0", got.NegativeBalances)
	}
	if len(got.Items) != 1 {
		t.Fatalf("item count = %d, want 1", len(got.Items))
	}

	item := got.Items[0]
	if item.OrgID != "org-1" || item.OrgName != "总部" {
		t.Fatalf("item org = %q/%q, want org-1/总部", item.OrgID, item.OrgName)
	}
	if !item.InventoryValue.Equal(costDecimal("100")) || !item.GLBalance.Equal(costDecimal("100")) {
		t.Fatalf("item values = %s/%s, want 100/100", item.InventoryValue, item.GLBalance)
	}
	if !item.Difference.IsZero() || !item.Balanced {
		t.Fatalf("item difference/balanced = %s/%t, want 0/true", item.Difference, item.Balanced)
	}
}

func TestBuildReconciliationDifferences(t *testing.T) {
	tests := []struct {
		name           string
		inventoryValue string
		glBalance      string
		wantDifference string
	}{
		{name: "positive", inventoryValue: "105.2500", glBalance: "100.0000", wantDifference: "5.2500"},
		{name: "negative", inventoryValue: "94.7500", glBalance: "100.0000", wantDifference: "-5.2500"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildReconciliation(
				time.Time{},
				map[string]decimal.Decimal{"org-1": costDecimal(tt.inventoryValue)},
				map[string]decimal.Decimal{"org-1": costDecimal(tt.glBalance)},
				map[string]string{"org-1": "组织一"},
				0,
			)
			if got.Balanced {
				t.Fatal("Balanced = true, want false")
			}
			if !got.Difference.Equal(costDecimal(tt.wantDifference)) {
				t.Fatalf("Difference = %s, want %s", got.Difference, tt.wantDifference)
			}
			if len(got.Items) != 1 {
				t.Fatalf("item count = %d, want 1", len(got.Items))
			}
			if !got.Items[0].Difference.Equal(costDecimal(tt.wantDifference)) || got.Items[0].Balanced {
				t.Fatalf("item difference/balanced = %s/%t, want %s/false",
					got.Items[0].Difference, got.Items[0].Balanced, tt.wantDifference)
			}
		})
	}
}

func TestBuildReconciliationToleranceBoundary(t *testing.T) {
	tests := []struct {
		name           string
		inventoryValue string
		wantDifference string
		wantBalanced   bool
	}{
		{name: "positive boundary", inventoryValue: "100.0100", wantDifference: "0.0100", wantBalanced: true},
		{name: "negative boundary", inventoryValue: "99.9900", wantDifference: "-0.0100", wantBalanced: true},
		{name: "positive outside", inventoryValue: "100.0101", wantDifference: "0.0101", wantBalanced: false},
		{name: "negative outside", inventoryValue: "99.9899", wantDifference: "-0.0101", wantBalanced: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildReconciliation(
				time.Time{},
				map[string]decimal.Decimal{"org-1": costDecimal(tt.inventoryValue)},
				map[string]decimal.Decimal{"org-1": costDecimal("100.0000")},
				map[string]string{"org-1": "组织一"},
				0,
			)
			if !got.Difference.Equal(costDecimal(tt.wantDifference)) {
				t.Fatalf("Difference = %s, want %s", got.Difference, tt.wantDifference)
			}
			if got.Balanced != tt.wantBalanced {
				t.Fatalf("Balanced = %t, want %t", got.Balanced, tt.wantBalanced)
			}
			if got.Items[0].Balanced != tt.wantBalanced {
				t.Fatalf("item Balanced = %t, want %t", got.Items[0].Balanced, tt.wantBalanced)
			}
		})
	}
}

func TestBuildReconciliationNegativeBalancesMarkUnbalanced(t *testing.T) {
	got := buildReconciliation(
		time.Time{},
		map[string]decimal.Decimal{"org-1": costDecimal("100")},
		map[string]decimal.Decimal{"org-1": costDecimal("100")},
		map[string]string{"org-1": "组织一"},
		2,
	)

	if got.Balanced {
		t.Fatal("Balanced = true, want false when negative balances exist")
	}
	if got.NegativeBalances != 2 {
		t.Fatalf("NegativeBalances = %d, want 2", got.NegativeBalances)
	}
	if !got.Items[0].Balanced {
		t.Fatal("item Balanced = false, want true (value difference is zero)")
	}
}

func TestBuildReconciliationMissingOrganizations(t *testing.T) {
	got := buildReconciliation(
		time.Time{},
		map[string]decimal.Decimal{"org-inventory": costDecimal("42.0000")},
		map[string]decimal.Decimal{"org-gl": costDecimal("17.0000")},
		map[string]string{"org-inventory": "库存组织", "org-gl": "总账组织"},
		0,
	)

	if len(got.Items) != 2 {
		t.Fatalf("item count = %d, want 2", len(got.Items))
	}
	items := make(map[string]*domain.OrganizationReconciliation, len(got.Items))
	for _, item := range got.Items {
		items[item.OrgID] = item
	}

	inventoryOnly, ok := items["org-inventory"]
	if !ok {
		t.Fatal("missing inventory-only organization item")
	}
	if !inventoryOnly.InventoryValue.Equal(costDecimal("42")) ||
		!inventoryOnly.GLBalance.IsZero() ||
		!inventoryOnly.Difference.Equal(costDecimal("42")) ||
		inventoryOnly.Balanced {
		t.Fatalf("inventory-only item = %+v, want 42/0/42/unbalanced", inventoryOnly)
	}

	glOnly, ok := items["org-gl"]
	if !ok {
		t.Fatal("missing GL-only organization item")
	}
	if !glOnly.InventoryValue.IsZero() ||
		!glOnly.GLBalance.Equal(costDecimal("17")) ||
		!glOnly.Difference.Equal(costDecimal("-17")) ||
		glOnly.Balanced {
		t.Fatalf("GL-only item = %+v, want 0/17/-17/unbalanced", glOnly)
	}

	if !got.InventoryValue.Equal(costDecimal("42")) ||
		!got.GLBalance.Equal(costDecimal("17")) ||
		!got.Difference.Equal(costDecimal("25")) ||
		got.Balanced {
		t.Fatalf("totals = %s/%s/%s balanced=%t, want 42/17/25/false",
			got.InventoryValue, got.GLBalance, got.Difference, got.Balanced)
	}
}

func TestBuildReconciliationTotalsAndSorting(t *testing.T) {
	got := buildReconciliation(
		time.Time{},
		map[string]decimal.Decimal{
			"org-1": costDecimal("100.0000"),
			"org-2": costDecimal("50.5000"),
		},
		map[string]decimal.Decimal{
			"org-1": costDecimal("90.0000"),
			"org-2": costDecimal("50.5000"),
			"org-3": costDecimal("10.5000"),
		},
		map[string]string{
			"org-1": "Alpha",
			"org-2": "Beta",
			"org-3": "Gamma",
		},
		0,
	)

	if !got.InventoryValue.Equal(costDecimal("150.5")) {
		t.Fatalf("InventoryValue = %s, want 150.5", got.InventoryValue)
	}
	if !got.GLBalance.Equal(costDecimal("151")) {
		t.Fatalf("GLBalance = %s, want 151", got.GLBalance)
	}
	if !got.Difference.Equal(costDecimal("-0.5")) {
		t.Fatalf("Difference = %s, want -0.5", got.Difference)
	}
	if got.Balanced {
		t.Fatal("Balanced = true, want false")
	}
	if len(got.Items) != 3 {
		t.Fatalf("item count = %d, want 3", len(got.Items))
	}
	wantOrder := []string{"Alpha", "Beta", "Gamma"}
	for i, name := range wantOrder {
		if got.Items[i].OrgName != name {
			t.Fatalf("item %d name = %q, want %q", i, got.Items[i].OrgName, name)
		}
	}

	byOrg := make(map[string]*domain.OrganizationReconciliation, len(got.Items))
	for _, item := range got.Items {
		byOrg[item.OrgID] = item
	}
	if !byOrg["org-1"].Difference.Equal(costDecimal("10")) || byOrg["org-1"].Balanced {
		t.Fatalf("org-1 difference/balanced = %s/%t, want 10/false", byOrg["org-1"].Difference, byOrg["org-1"].Balanced)
	}
	if !byOrg["org-2"].Difference.IsZero() || !byOrg["org-2"].Balanced {
		t.Fatalf("org-2 difference/balanced = %s/%t, want 0/true", byOrg["org-2"].Difference, byOrg["org-2"].Balanced)
	}
	if !byOrg["org-3"].Difference.Equal(costDecimal("-10.5")) || byOrg["org-3"].Balanced {
		t.Fatalf("org-3 difference/balanced = %s/%t, want -10.5/false", byOrg["org-3"].Difference, byOrg["org-3"].Balanced)
	}
}

func TestBuildReconciliationEmpty(t *testing.T) {
	got := buildReconciliation(time.Time{}, nil, nil, nil, 0)
	if got.Items == nil {
		t.Fatal("Items = nil, want empty slice")
	}
	if len(got.Items) != 0 {
		t.Fatalf("item count = %d, want 0", len(got.Items))
	}
	if !got.InventoryValue.IsZero() || !got.GLBalance.IsZero() || !got.Difference.IsZero() {
		t.Fatalf("totals = %s/%s/%s, want all zero", got.InventoryValue, got.GLBalance, got.Difference)
	}
	if !got.Balanced {
		t.Fatal("Balanced = false, want true")
	}
}

func TestAppendOrgScope(t *testing.T) {
	const baseWhere = "w.tenant_id = $1"
	baseArgs := []any{"tenant-1"}

	tests := []struct {
		name      string
		filter    scope.Filter
		wantWhere string
		wantArgs  []any
	}{
		{
			name:      "all",
			filter:    scope.Filter{DataScope: "all"},
			wantWhere: baseWhere,
			wantArgs:  []any{"tenant-1"},
		},
		{
			name:      "self",
			filter:    scope.Filter{DataScope: "self", OrgID: "org-1"},
			wantWhere: baseWhere + " AND w.org_id = $2",
			wantArgs:  []any{"tenant-1", "org-1"},
		},
		{
			name:      "self without org",
			filter:    scope.Filter{DataScope: "self"},
			wantWhere: baseWhere + " AND 1 = 0",
			wantArgs:  []any{"tenant-1"},
		},
		{
			name:      "empty scope defaults to self",
			filter:    scope.Filter{OrgID: "org-1"},
			wantWhere: baseWhere + " AND w.org_id = $2",
			wantArgs:  []any{"tenant-1", "org-1"},
		},
		{
			name:   "dept",
			filter: scope.Filter{DataScope: "dept", OrgPath: "/hq/east"},
			wantWhere: baseWhere +
				" AND EXISTS (SELECT 1 FROM erp.organizations so WHERE so.tenant_id = w.tenant_id AND so.id = w.org_id AND (so.path = $2 OR so.path LIKE $2 || '/%'))",
			wantArgs: []any{"tenant-1", "/hq/east"},
		},
		{
			name:   "company",
			filter: scope.Filter{DataScope: "company", CompanyPath: "/hq"},
			wantWhere: baseWhere +
				" AND EXISTS (SELECT 1 FROM erp.organizations so WHERE so.tenant_id = w.tenant_id AND so.id = w.org_id AND (so.path = $2 OR so.path LIKE $2 || '/%'))",
			wantArgs: []any{"tenant-1", "/hq"},
		},
		{
			name:      "unknown scope denies",
			filter:    scope.Filter{DataScope: "team", OrgID: "org-1"},
			wantWhere: baseWhere + " AND 1 = 0",
			wantArgs:  []any{"tenant-1"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotWhere, gotArgs := appendOrgScope(baseWhere, append([]any{}, baseArgs...), "w", tt.filter)
			if gotWhere != tt.wantWhere {
				t.Fatalf("where = %q, want %q", gotWhere, tt.wantWhere)
			}
			if !reflect.DeepEqual(gotArgs, tt.wantArgs) {
				t.Fatalf("args = %#v, want %#v", gotArgs, tt.wantArgs)
			}
		})
	}
}

func TestBuildReconciliationOffsettingOrganizationsRemainUnbalanced(t *testing.T) {
	got := buildReconciliation(
		time.Time{},
		map[string]decimal.Decimal{
			"org-a": costDecimal("110.0000"),
			"org-b": costDecimal("90.0000"),
		},
		map[string]decimal.Decimal{
			"org-a": costDecimal("100.0000"),
			"org-b": costDecimal("100.0000"),
		},
		map[string]string{"org-a": "组织甲", "org-b": "组织乙"},
		0,
	)

	if !got.Difference.IsZero() {
		t.Fatalf("Difference = %s, want 0 from offsetting orgs", got.Difference)
	}
	if got.Balanced {
		t.Fatal("Balanced = true, want false when individual organizations are unbalanced")
	}
	if len(got.Items) != 2 {
		t.Fatalf("item count = %d, want 2", len(got.Items))
	}
	for _, item := range got.Items {
		if item.Balanced {
			t.Fatalf("item %s Balanced = true, want false", item.OrgID)
		}
		if !item.Difference.Abs().Equal(costDecimal("10")) {
			t.Fatalf("item %s Difference = %s, want +/-10", item.OrgID, item.Difference)
		}
	}
}

func TestMapCostDBError(t *testing.T) {
	boom := errors.New("boom")
	tests := []struct {
		name string
		err  error
		want error
	}{
		{
			name: "header code unique",
			err:  &pgconn.PgError{Code: "23505", ConstraintName: "inventory_cost_adjustments_code_key"},
			want: domain.ErrConflict,
		},
		{
			name: "header tenant id unique",
			err:  &pgconn.PgError{Code: "23505", ConstraintName: "inventory_cost_adjustments_tenant_id_key"},
			want: domain.ErrConflict,
		},
		{
			name: "line unique",
			err:  &pgconn.PgError{Code: "23505", ConstraintName: "inventory_cost_adjustment_lines_line_key"},
			want: domain.ErrAdjustmentInvalid,
		},
		{
			name: "foreign key",
			err:  &pgconn.PgError{Code: "23503"},
			want: domain.ErrAdjustmentInvalid,
		},
		{
			name: "invalid uuid",
			err:  &pgconn.PgError{Code: "22P02"},
			want: domain.ErrAdjustmentInvalid,
		},
		{
			name: "other error",
			err:  boom,
			want: boom,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mapCostDBError(tt.err)
			if !errors.Is(got, tt.want) {
				t.Fatalf("mapCostDBError() = %v, want %v", got, tt.want)
			}
		})
	}
}

func costDecimal(value string) decimal.Decimal {
	return decimal.RequireFromString(value)
}
