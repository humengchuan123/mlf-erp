package domain

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func TestCatalogKeysAndDefinitions(t *testing.T) {
	items := Catalog()
	if len(items) != 11 {
		t.Fatalf("Catalog() len = %d, want 11", len(items))
	}
	want := []string{
		"sales-detail", "sales-gross-profit", "sales-summary",
		"purchase-detail", "purchase-summary",
		"inventory-aging", "inventory-balance", "inventory-transactions",
		"ap-aging", "ar-aging", "subledger-gl-reconciliation",
	}
	for i, key := range want {
		if items[i].Key != key {
			t.Fatalf("catalog[%d].Key = %q, want %q", i, items[i].Key, key)
		}
		def, ok := Lookup(key)
		if !ok || def.Key != key || len(def.Columns) == 0 {
			t.Fatalf("Lookup(%q) = %+v, %v", key, def, ok)
		}
	}
	if _, ok := Lookup("unknown"); ok {
		t.Fatal("Lookup(unknown) unexpectedly found")
	}
}

func mustLookupReport(t *testing.T, key string) ReportDefinition {
	t.Helper()
	def, ok := Lookup(key)
	if !ok {
		t.Fatalf("Lookup(%q) not found", key)
	}
	return def
}

func mustLookupColumn(t *testing.T, reportKey, columnKey string) ColumnDef {
	t.Helper()
	def := mustLookupReport(t, reportKey)
	for _, col := range def.Columns {
		if col.Key == columnKey {
			return col
		}
	}
	t.Fatalf("%s column %q missing", reportKey, columnKey)
	return ColumnDef{}
}

func TestColumnProtectionMetadata(t *testing.T) {
	invUnitCost := FieldRef{Resource: "inventory.transaction", Field: "unit_cost"}
	invAmount := FieldRef{Resource: "inventory.transaction", Field: "amount"}
	invBalance := FieldRef{Resource: "inventory.balance", Field: "avg_cost"}
	invoiceAmount := FieldRef{Resource: "finance.invoice", Field: "total_amount"}

	// expectedProtected lists every column protected via ColumnDef.ProtectedBy.
	expectedProtected := map[string]map[string]FieldRef{
		"sales-detail": {
			"unit_cost": invUnitCost, "cost_amount": invAmount,
		},
		"purchase-detail": {
			"unit_cost": invUnitCost, "cost_amount": invAmount,
		},
		"sales-gross-profit": {
			"cost_base": invAmount, "gross_profit_base": invAmount, "gross_margin_pct": invAmount,
		},
		"inventory-balance": {
			"avg_cost": invBalance, "inventory_value": invBalance,
		},
		"inventory-aging": {
			"avg_cost": invBalance, "inventory_value": invBalance,
		},
		"inventory-transactions": {
			"unit_cost": invUnitCost, "amount": invAmount,
		},
		"ar-aging": {
			"current": invoiceAmount, "days_1_30": invoiceAmount, "days_31_60": invoiceAmount,
			"days_61_90": invoiceAmount, "days_90_plus": invoiceAmount, "total_outstanding": invoiceAmount,
		},
		"ap-aging": {
			"current": invoiceAmount, "days_1_30": invoiceAmount, "days_31_60": invoiceAmount,
			"days_61_90": invoiceAmount, "days_90_plus": invoiceAmount, "total_outstanding": invoiceAmount,
		},
	}

	// reconColumns lists reconciliation columns protected per row key.
	reconColumns := []string{"subledger_amount", "gl_amount", "difference", "status"}
	expectedRowFields := map[string]FieldRef{
		"ar":        invoiceAmount,
		"ap":        invoiceAmount,
		"inventory": invBalance,
	}
	rowProtected := map[string]map[string]bool{
		"subledger-gl-reconciliation": {
			"subledger_amount": true, "gl_amount": true, "difference": true, "status": true,
		},
	}

	// columns expected to exist with no protection metadata at all.
	explicitlyUnprotected := map[string][]string{
		"sales-detail":                {"unit_price", "base_net", "base_tax", "base_gross"},
		"purchase-detail":             {"unit_price", "base_net", "base_tax", "base_gross"},
		"sales-gross-profit":          {"net_revenue_base"},
		"ar-aging":                    {"invoice_count"},
		"ap-aging":                    {"invoice_count"},
		"subledger-gl-reconciliation": {"account", "account_code", "account_name"},
	}

	// Every column not listed as protected must be completely unprotected.
	for _, def := range Catalog() {
		protected := expectedProtected[def.Key]
		rowProtectedColumns := rowProtected[def.Key]
		for _, col := range def.Columns {
			if want, ok := protected[col.Key]; ok {
				if col.ProtectedBy == nil || *col.ProtectedBy != want {
					t.Fatalf("%s.%s ProtectedBy = %+v, want %+v", def.Key, col.Key, col.ProtectedBy, want)
				}
				if len(col.RowFields) != 0 {
					t.Fatalf("%s.%s RowFields = %+v, want empty", def.Key, col.Key, col.RowFields)
				}
				continue
			}
			if rowProtectedColumns[col.Key] {
				if col.ProtectedBy != nil {
					t.Fatalf("%s.%s ProtectedBy = %+v, want nil (row-level protection only)", def.Key, col.Key, *col.ProtectedBy)
				}
				if len(col.RowFields) != len(expectedRowFields) {
					t.Fatalf("%s.%s RowFields = %+v, want %d entries", def.Key, col.Key, col.RowFields, len(expectedRowFields))
				}
				for rowKey, want := range expectedRowFields {
					got, ok := col.RowFields[rowKey]
					if !ok || got != want {
						t.Fatalf("%s.%s RowFields[%q] = %+v (present=%v), want %+v", def.Key, col.Key, rowKey, got, ok, want)
					}
				}
				continue
			}
			if col.ProtectedBy != nil || len(col.RowFields) != 0 {
				t.Fatalf("%s.%s unexpected protection: ProtectedBy=%+v RowFields=%+v", def.Key, col.Key, col.ProtectedBy, col.RowFields)
			}
		}
	}

	// Every expected protected column must exist on its report.
	for reportKey, columns := range expectedProtected {
		for colKey := range columns {
			col := mustLookupColumn(t, reportKey, colKey)
			want := columns[colKey]
			if col.ProtectedBy == nil || *col.ProtectedBy != want {
				t.Fatalf("%s.%s ProtectedBy = %+v, want %+v", reportKey, colKey, col.ProtectedBy, want)
			}
		}
	}
	for _, colKey := range reconColumns {
		col := mustLookupColumn(t, "subledger-gl-reconciliation", colKey)
		if col.ProtectedBy != nil {
			t.Fatalf("subledger-gl-reconciliation.%s ProtectedBy = %+v, want nil", colKey, *col.ProtectedBy)
		}
		if len(col.RowFields) != len(expectedRowFields) {
			t.Fatalf("subledger-gl-reconciliation.%s RowFields = %+v, want %d entries", colKey, col.RowFields, len(expectedRowFields))
		}
		for rowKey, want := range expectedRowFields {
			if got, ok := col.RowFields[rowKey]; !ok || got != want {
				t.Fatalf("subledger-gl-reconciliation.%s RowFields[%q] = %+v (present=%v), want %+v", colKey, rowKey, got, ok, want)
			}
		}
	}
	for reportKey, columns := range explicitlyUnprotected {
		for _, colKey := range columns {
			col := mustLookupColumn(t, reportKey, colKey)
			if col.ProtectedBy != nil || len(col.RowFields) != 0 {
				t.Fatalf("%s.%s unexpected protection: ProtectedBy=%+v RowFields=%+v", reportKey, colKey, col.ProtectedBy, col.RowFields)
			}
		}
	}
}

type paramContract struct {
	name    string
	typ     ParamType
	options []string
}

type reportContract struct {
	params  []paramContract
	columns []string
}

func TestReportMetadataContract(t *testing.T) {
	date := func(name string) paramContract {
		return paramContract{name: name, typ: ParamTypeDate}
	}
	uuid := func(name string) paramContract {
		return paramContract{name: name, typ: ParamTypeUUID}
	}
	str := func(name string) paramContract {
		return paramContract{name: name, typ: ParamTypeString}
	}
	enum := func(name string, options ...string) paramContract {
		return paramContract{name: name, typ: ParamTypeEnum, options: options}
	}

	agingColumns := []string{
		"partner_code", "partner_name", "invoice_count",
		"current", "days_1_30", "days_31_60", "days_61_90", "days_90_plus", "total_outstanding",
	}
	detailColumns := func(partnerCode, partnerName string) []string {
		return []string{
			"date", "doc_type", "doc_code", "order_code",
			partnerCode, partnerName,
			"warehouse_code", "warehouse_name", "material_code", "material_name",
			"quantity", "unit_price", "base_net", "base_tax", "base_gross", "unit_cost", "cost_amount",
		}
	}

	contracts := map[string]reportContract{
		"sales-summary": {
			params: []paramContract{date("start_date"), date("end_date"), uuid("customer_id")},
			columns: []string{
				"month", "customer_code", "customer_name", "shipment_count",
				"shipment_base_net", "shipment_base_tax", "shipment_base_total",
				"return_count", "return_base_net", "return_base_tax", "return_base_total",
				"net_sales_base",
			},
		},
		"sales-detail": {
			params: []paramContract{
				date("start_date"), date("end_date"),
				uuid("customer_id"), uuid("warehouse_id"), uuid("material_id"),
				enum("doc_type", "shipment", "return"), str("keyword"),
			},
			columns: detailColumns("customer_code", "customer_name"),
		},
		"sales-gross-profit": {
			params: []paramContract{date("start_date"), date("end_date"), uuid("customer_id"), uuid("material_id")},
			columns: []string{
				"month", "customer_code", "customer_name", "material_code", "material_name",
				"net_revenue_base", "cost_base", "gross_profit_base", "gross_margin_pct",
			},
		},
		"purchase-summary": {
			params: []paramContract{date("start_date"), date("end_date"), uuid("supplier_id")},
			columns: []string{
				"month", "supplier_code", "supplier_name", "receipt_count",
				"receipt_base_net", "receipt_base_tax", "receipt_base_total",
				"return_count", "return_base_net", "return_base_tax", "return_base_total",
				"net_purchase_base",
			},
		},
		"purchase-detail": {
			params: []paramContract{
				date("start_date"), date("end_date"),
				uuid("supplier_id"), uuid("warehouse_id"), uuid("material_id"),
				enum("doc_type", "receipt", "return"), str("keyword"),
			},
			columns: detailColumns("supplier_code", "supplier_name"),
		},
		"inventory-balance": {
			params: []paramContract{uuid("warehouse_id"), uuid("material_id"), str("keyword")},
			columns: []string{
				"warehouse_code", "warehouse_name", "material_code", "material_name",
				"on_hand", "reserved", "available", "avg_cost", "inventory_value",
			},
		},
		"inventory-transactions": {
			params: []paramContract{
				date("start_date"), date("end_date"),
				uuid("warehouse_id"), uuid("material_id"), str("biz_type"),
				enum("direction", "in", "out"), str("keyword"),
			},
			columns: []string{
				"date", "biz_type", "biz_code", "direction",
				"warehouse_code", "warehouse_name", "material_code", "material_name",
				"quantity", "unit_cost", "amount",
			},
		},
		"inventory-aging": {
			params: []paramContract{date("as_of"), uuid("warehouse_id"), uuid("material_id"), str("keyword")},
			columns: []string{
				"warehouse_code", "warehouse_name", "material_code", "material_name",
				"batch_no", "receipt_date", "age_days", "bucket",
				"on_hand", "avg_cost", "inventory_value",
			},
		},
		"ar-aging": {
			params:  []paramContract{date("as_of"), uuid("partner_id")},
			columns: agingColumns,
		},
		"ap-aging": {
			params:  []paramContract{date("as_of"), uuid("partner_id")},
			columns: agingColumns,
		},
		"subledger-gl-reconciliation": {
			params: []paramContract{date("as_of")},
			columns: []string{
				"account", "account_code", "account_name",
				"subledger_amount", "gl_amount", "difference", "status",
			},
		},
	}

	defs := Catalog()
	if len(defs) != len(contracts) {
		t.Fatalf("Catalog() len = %d, contract len = %d", len(defs), len(contracts))
	}
	for _, def := range defs {
		want, ok := contracts[def.Key]
		if !ok {
			t.Fatalf("catalog contains report %q missing from contract", def.Key)
		}
		if len(def.Params) != len(want.params) {
			t.Fatalf("%s params len = %d, want %d: %+v", def.Key, len(def.Params), len(want.params), def.Params)
		}
		for i, expected := range want.params {
			param := def.Params[i]
			if param.Name != expected.name || param.Type != expected.typ {
				t.Fatalf("%s param[%d] = %q(%s), want %q(%s)", def.Key, i, param.Name, param.Type, expected.name, expected.typ)
			}
			if param.Label == "" {
				t.Fatalf("%s param %q missing label", def.Key, param.Name)
			}
			if expected.typ != ParamTypeEnum {
				if len(param.Options) != 0 {
					t.Fatalf("%s param %q options = %+v, want none", def.Key, param.Name, param.Options)
				}
				continue
			}
			if len(param.Options) != len(expected.options) {
				t.Fatalf("%s param %q options = %+v, want values %v", def.Key, param.Name, param.Options, expected.options)
			}
			for j, value := range expected.options {
				if param.Options[j].Value != value {
					t.Fatalf("%s param %q option[%d] = %q, want %q", def.Key, param.Name, j, param.Options[j].Value, value)
				}
			}
		}
		if len(def.Columns) != len(want.columns) {
			t.Fatalf("%s columns len = %d, want %d: %+v", def.Key, len(def.Columns), len(want.columns), def.Columns)
		}
		seen := make(map[string]bool, len(def.Columns))
		for i, col := range def.Columns {
			if col.Key != want.columns[i] {
				t.Fatalf("%s columns[%d].Key = %q, want %q", def.Key, i, col.Key, want.columns[i])
			}
			if col.Title == "" {
				t.Fatalf("%s column %q missing title", def.Key, col.Key)
			}
			if seen[col.Key] {
				t.Fatalf("%s duplicate column key %q", def.Key, col.Key)
			}
			seen[col.Key] = true
		}
	}
}

func TestColumnSummableMetadata(t *testing.T) {
	nonSummable := map[string][]string{
		"sales-detail":           {"unit_price", "unit_cost"},
		"purchase-detail":        {"unit_price", "unit_cost"},
		"inventory-balance":      {"avg_cost"},
		"inventory-aging":        {"age_days", "avg_cost"},
		"inventory-transactions": {"unit_cost"},
	}
	for key, keys := range nonSummable {
		for _, colKey := range keys {
			col := mustLookupColumn(t, key, colKey)
			if col.Summable {
				t.Fatalf("%s column %q unexpectedly summable", key, colKey)
			}
		}
	}
	summable := map[string][]string{
		"sales-detail":           {"quantity", "base_net", "cost_amount"},
		"sales-gross-profit":     {"net_revenue_base", "cost_base", "gross_profit_base", "gross_margin_pct"},
		"inventory-balance":      {"on_hand", "inventory_value"},
		"inventory-aging":        {"on_hand", "inventory_value"},
		"inventory-transactions": {"quantity", "amount"},
		"ar-aging":               {"current", "total_outstanding"},
	}
	for key, keys := range summable {
		for _, colKey := range keys {
			col := mustLookupColumn(t, key, colKey)
			if !col.Summable {
				t.Fatalf("%s column %q should be summable", key, colKey)
			}
		}
	}
}

func TestAgeBucketBoundaries(t *testing.T) {
	asOf := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		name   string
		date   string
		days   int
		bucket string
	}{
		{"same day", "2026-12-31", 0, "0-30"},
		{"one day", "2026-12-30", 1, "0-30"},
		{"0-30 upper edge", "2026-12-01", 30, "0-30"},
		{"31-60 lower edge", "2026-11-30", 31, "31-60"},
		{"31-60 upper edge", "2026-11-01", 60, "31-60"},
		{"61-90 lower edge", "2026-10-31", 61, "61-90"},
		{"61-90 upper edge", "2026-10-02", 90, "61-90"},
		{"90+ lower edge", "2026-10-01", 91, "90+"},
		{"future date clamps to zero", "2027-01-05", 0, "0-30"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			date, err := time.Parse("2006-01-02", tc.date)
			if err != nil {
				t.Fatalf("parse %s: %v", tc.date, err)
			}
			days, bucket := AgeBucket(asOf, date)
			if days != tc.days || bucket != tc.bucket {
				t.Fatalf("AgeBucket(%s) = %d/%s, want %d/%s", tc.date, days, bucket, tc.days, tc.bucket)
			}
		})
	}

	// Non-midnight timestamps compare by calendar date in their own location.
	date := time.Date(2026, 12, 1, 23, 59, 0, 0, time.FixedZone("UTC+8", 8*3600))
	days, bucket := AgeBucket(time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC), date)
	if days != 30 || bucket != "0-30" {
		t.Fatalf("AgeBucket calendar-date comparison = %d/%s, want 30/0-30", days, bucket)
	}
}

func TestMarginPercent(t *testing.T) {
	cases := []struct {
		name    string
		revenue string
		profit  string
		want    string
	}{
		{"basic", "100", "25", "25.00"},
		{"positive revenue negative profit", "100", "-25", "-25.00"},
		{"zero revenue", "0", "25", "0.00"},
		{"zero revenue negative profit", "0", "-25", "0.00"},
		{"zero profit", "100", "0", "0.00"},
		{"non-terminating rounds down", "3", "1", "33.33"},
		{"non-terminating rounds up", "3", "2", "66.67"},
		{"negative non-terminating", "3", "-1", "-33.33"},
		{"both negative", "-100", "-25", "25.00"},
		{"fractional percent", "200", "1", "0.50"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := MarginPercent(decimal.RequireFromString(tc.revenue), decimal.RequireFromString(tc.profit))
			if got != tc.want {
				t.Fatalf("MarginPercent(%s, %s) = %q, want %q", tc.revenue, tc.profit, got, tc.want)
			}
		})
	}
}

func TestReconciliationStatus(t *testing.T) {
	cases := []struct {
		difference string
		want       string
	}{
		{"0", "balanced"},
		{"0.01", "balanced"},
		{"-0.01", "balanced"},
		{"0.011", "mismatch"},
		{"-0.011", "mismatch"},
		{"0.02", "mismatch"},
		{"-0.02", "mismatch"},
		{"100.01", "mismatch"},
	}
	for _, tc := range cases {
		t.Run(tc.difference, func(t *testing.T) {
			got := ReconciliationStatus(decimal.RequireFromString(tc.difference))
			if got != tc.want {
				t.Fatalf("ReconciliationStatus(%s) = %q, want %q", tc.difference, got, tc.want)
			}
		})
	}
}
