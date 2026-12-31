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

func TestColumnProtectionMetadata(t *testing.T) {
	salesDetail, _ := Lookup("sales-detail")
	protections := map[string]FieldRef{}
	for _, col := range salesDetail.Columns {
		if col.ProtectedBy != nil {
			protections[col.Key] = *col.ProtectedBy
		}
	}
	if protections["unit_cost"] != (FieldRef{Resource: "inventory.transaction", Field: "unit_cost"}) {
		t.Fatalf("unit_cost protection = %+v", protections["unit_cost"])
	}
	if protections["cost_amount"] != (FieldRef{Resource: "inventory.transaction", Field: "amount"}) {
		t.Fatalf("cost_amount protection = %+v", protections["cost_amount"])
	}
	recon, _ := Lookup("subledger-gl-reconciliation")
	for _, col := range recon.Columns {
		if col.Key == "subledger_amount" {
			if len(col.RowFields) != 3 {
				t.Fatalf("reconciliation row fields = %+v", col.RowFields)
			}
			if col.RowFields["ar"] != (FieldRef{Resource: "finance.invoice", Field: "total_amount"}) ||
				col.RowFields["inventory"] != (FieldRef{Resource: "inventory.balance", Field: "avg_cost"}) {
				t.Fatalf("reconciliation row fields = %+v", col.RowFields)
			}
			return
		}
	}
	t.Fatal("reconciliation subledger_amount column missing")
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
		def, ok := Lookup(key)
		if !ok {
			t.Fatalf("Lookup(%q) not found", key)
		}
		columns := make(map[string]ColumnDef, len(def.Columns))
		for _, col := range def.Columns {
			columns[col.Key] = col
		}
		for _, colKey := range keys {
			col, ok := columns[colKey]
			if !ok {
				t.Fatalf("%s column %q missing", key, colKey)
			}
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
		def, _ := Lookup(key)
		columns := make(map[string]ColumnDef, len(def.Columns))
		for _, col := range def.Columns {
			columns[col.Key] = col
		}
		for _, colKey := range keys {
			if !columns[colKey].Summable {
				t.Fatalf("%s column %q should be summable", key, colKey)
			}
		}
	}
}

func TestPureCalculations(t *testing.T) {
	asOf := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		date   string
		days   int
		bucket string
	}{
		{"2027-01-05", 0, "0-30"},
		{"2026-12-01", 30, "0-30"},
		{"2026-11-30", 31, "31-60"},
		{"2026-11-01", 60, "31-60"},
		{"2026-10-31", 61, "61-90"},
		{"2026-10-02", 90, "61-90"},
		{"2026-10-01", 91, "90+"},
	}
	for _, tc := range cases {
		date, _ := time.Parse("2006-01-02", tc.date)
		days, bucket := AgeBucket(asOf, date)
		if days != tc.days || bucket != tc.bucket {
			t.Fatalf("AgeBucket(%s) = %d/%s, want %d/%s", tc.date, days, bucket, tc.days, tc.bucket)
		}
	}
	if got := MarginPercent(decimal.RequireFromString("100"), decimal.RequireFromString("25")); got != "25.00" {
		t.Fatalf("MarginPercent = %q, want 25.00", got)
	}
	if got := MarginPercent(decimal.Zero, decimal.RequireFromString("25")); got != "0.00" {
		t.Fatalf("MarginPercent zero revenue = %q, want 0.00", got)
	}
	if got := MarginPercent(decimal.RequireFromString("-100"), decimal.RequireFromString("-25")); got != "25.00" {
		t.Fatalf("MarginPercent negative = %q, want 25.00", got)
	}
	if ReconciliationStatus(decimal.RequireFromString("0.01")) != "balanced" {
		t.Fatal("0.01 difference should be balanced")
	}
	if ReconciliationStatus(decimal.RequireFromString("-0.02")) != "mismatch" {
		t.Fatal("-0.02 difference should be mismatch")
	}
}
