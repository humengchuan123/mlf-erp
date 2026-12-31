package app

import (
	"context"
	"reflect"
	"testing"

	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/fieldperm"
)

func TestVisibleColumnsAndFiltering(t *testing.T) {
	denyAll := fieldperm.BuildAccess(nil, fieldperm.Subject{UserID: "u1"})
	def, _ := domain.Lookup("sales-detail")
	deniedColumns := visibleColumns(denyAll, def)
	for _, col := range deniedColumns {
		if col.Key == "unit_cost" || col.Key == "cost_amount" {
			t.Fatalf("deny-all columns still contain %s", col.Key)
		}
	}
	if len(deniedColumns) == 0 {
		t.Fatal("deny-all should keep unprotected columns")
	}

	access := fieldperm.BuildAccess([]fieldperm.Policy{
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "inventory.transaction", Field: "unit_cost", ReadMode: fieldperm.ReadMask},
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "inventory.transaction", Field: "amount", ReadMode: fieldperm.ReadDeny},
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "inventory.balance", Field: "avg_cost", ReadMode: fieldperm.ReadMask},
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "finance.invoice", Field: "total_amount", ReadMode: fieldperm.ReadMask},
	}, fieldperm.Subject{UserID: "u1", RoleIDs: []string{"r1"}})

	columns := visibleColumns(access, def)
	var hasUnitCost, hasCostAmount bool
	for _, col := range columns {
		switch col.Key {
		case "unit_cost":
			hasUnitCost = true
		case "cost_amount":
			hasCostAmount = true
		}
	}
	if !hasUnitCost || hasCostAmount {
		t.Fatalf("mixed columns unit_cost=%v cost_amount=%v", hasUnitCost, hasCostAmount)
	}

	row := domain.ReportRow{Values: map[string]any{
		"date": "2026-12-31", "doc_code": "SO-1", "unit_cost": "5.0000", "cost_amount": "10.0000",
	}}
	item := buildItem(access, columns, row)
	if item["doc_code"] != "SO-1" || item["unit_cost"] != fieldperm.MaskedValue {
		t.Fatalf("filtered item = %v", item)
	}
	if _, ok := item["cost_amount"]; ok {
		t.Fatalf("denied cost_amount still present: %v", item)
	}

	// buildItem still enforces cell permissions when handed unfiltered columns.
	item = buildItem(access, def.Columns, row)
	if item["unit_cost"] != fieldperm.MaskedValue {
		t.Fatalf("unfiltered-columns masked item = %v", item)
	}
	if _, ok := item["cost_amount"]; ok {
		t.Fatalf("unfiltered-columns denied cost_amount still present: %v", item)
	}

	reconDef, _ := domain.Lookup("subledger-gl-reconciliation")
	reconColumns := visibleColumns(access, reconDef)
	if len(reconColumns) != len(reconDef.Columns) {
		t.Fatalf("reconciliation visible columns = %d, want %d", len(reconColumns), len(reconDef.Columns))
	}
	reconRow := domain.ReportRow{Values: map[string]any{
		"account": "ar", "account_code": "1122", "account_name": "应收账款",
		"subledger_amount": "100.0000", "gl_amount": "100.0000", "difference": "0.0000", "status": "balanced",
	}}
	reconItem := buildItem(access, reconColumns, reconRow)
	if reconItem["subledger_amount"] != fieldperm.MaskedValue || reconItem["status"] != fieldperm.MaskedValue {
		t.Fatalf("masked reconciliation item = %v", reconItem)
	}
	inventoryRow := domain.ReportRow{Values: map[string]any{
		"account": "inventory", "account_code": "1405", "account_name": "库存商品",
		"subledger_amount": "100.0000", "gl_amount": "100.0000", "difference": "0.0000", "status": "balanced",
	}}
	inventoryItem := buildItem(access, reconColumns, inventoryRow)
	if inventoryItem["subledger_amount"] != fieldperm.MaskedValue || inventoryItem["status"] != fieldperm.MaskedValue {
		t.Fatalf("masked inventory reconciliation item = %v", inventoryItem)
	}

	totals := filterTotals(access, columns, map[string]any{
		"quantity": "2.000000", "base_net": "20.0000", "cost_amount": "10.0000", "unit_price": "10.0000",
	})
	if totals["quantity"] != "2.000000" || totals["base_net"] != "20.0000" {
		t.Fatalf("allowed totals = %v", totals)
	}
	if _, ok := totals["cost_amount"]; ok {
		t.Fatalf("denied cost_amount total still present: %v", totals)
	}
	if _, ok := totals["unit_price"]; ok {
		t.Fatalf("non-summable unit_price total present: %v", totals)
	}
}

func TestRequestAccessDefaultsToDenyAndUsesContext(t *testing.T) {
	fallback := requestAccess(context.Background())
	if fallback.Super() {
		t.Fatal("missing fieldperm context must not yield super access")
	}
	for _, item := range fieldperm.Catalog() {
		if mode := fallback.ReadMode(item.Resource, item.Field); mode != fieldperm.ReadDeny {
			t.Fatalf("missing context %s.%s mode = %q, want deny", item.Resource, item.Field, mode)
		}
	}

	detail, _ := domain.Lookup("sales-detail")
	columns := visibleColumns(fallback, detail)
	for _, col := range columns {
		if col.Key == "unit_cost" || col.Key == "cost_amount" {
			t.Fatalf("fallback columns contain protected column %s", col.Key)
		}
	}
	if len(columns) == 0 {
		t.Fatal("fallback should keep unprotected columns")
	}

	row := domain.ReportRow{Values: map[string]any{
		"doc_code": "SO-1", "unit_cost": "5.0000", "cost_amount": "10.0000",
	}}
	item := buildItem(fallback, detail.Columns, row)
	if item["doc_code"] != "SO-1" {
		t.Fatalf("fallback item = %v", item)
	}
	if _, ok := item["unit_cost"]; ok {
		t.Fatalf("fallback leaked unit_cost: %v", item)
	}
	if _, ok := item["cost_amount"]; ok {
		t.Fatalf("fallback leaked cost_amount: %v", item)
	}

	totals := filterTotals(fallback, detail.Columns, map[string]any{
		"quantity": "2.000000", "cost_amount": "10.0000",
	})
	if totals["quantity"] != "2.000000" {
		t.Fatalf("fallback totals = %v", totals)
	}
	if _, ok := totals["cost_amount"]; ok {
		t.Fatalf("fallback leaked cost_amount total: %v", totals)
	}

	ctx := fieldperm.WithAccess(context.Background(), fieldperm.AllowAll())
	allowed := requestAccess(ctx)
	if !allowed.Super() {
		t.Fatal("requestAccess did not return the context access")
	}
	if mode := allowed.ReadMode("inventory.transaction", "amount"); mode != fieldperm.ReadAllow {
		t.Fatalf("context access mode = %q, want allow", mode)
	}
}

func TestRowLevelReconciliationPermissions(t *testing.T) {
	reconDef, _ := domain.Lookup("subledger-gl-reconciliation")
	protectedKeys := []string{"subledger_amount", "gl_amount", "difference", "status"}
	rowFor := func(account string) domain.ReportRow {
		return domain.ReportRow{Values: map[string]any{
			"account": account, "account_code": "code-" + account, "account_name": "name-" + account,
			"subledger_amount": "100.0000", "gl_amount": "90.0000", "difference": "10.0000", "status": "mismatch",
		}}
	}
	makeAccess := func(financeMode, inventoryMode string) fieldperm.Access {
		return fieldperm.BuildAccess([]fieldperm.Policy{
			{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "finance.invoice", Field: "total_amount", ReadMode: financeMode},
			{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "inventory.balance", Field: "avg_cost", ReadMode: inventoryMode},
		}, fieldperm.Subject{UserID: "u1", RoleIDs: []string{"r1"}})
	}

	t.Run("ar/ap denied and inventory masked keeps columns", func(t *testing.T) {
		access := makeAccess(fieldperm.ReadDeny, fieldperm.ReadMask)
		columns := visibleColumns(access, reconDef)
		if len(columns) != len(reconDef.Columns) {
			t.Fatalf("visible columns = %d, want %d", len(columns), len(reconDef.Columns))
		}
		for _, account := range []string{"ar", "ap"} {
			item := buildItem(access, columns, rowFor(account))
			if item["account"] != account || item["account_code"] != "code-"+account || item["account_name"] != "name-"+account {
				t.Fatalf("%s account fields = %v", account, item)
			}
			for _, key := range protectedKeys {
				if _, ok := item[key]; ok {
					t.Fatalf("%s row leaked %s: %v", account, key, item)
				}
			}
		}
		for _, account := range []string{"inventory"} {
			item := buildItem(access, columns, rowFor(account))
			if item["account"] != account {
				t.Fatalf("%s account = %v", account, item)
			}
			for _, key := range protectedKeys {
				if item[key] != fieldperm.MaskedValue {
					t.Fatalf("%s row %s = %v, want %q", account, key, item[key], fieldperm.MaskedValue)
				}
			}
		}
	})

	t.Run("ar/ap allowed and inventory denied keeps columns", func(t *testing.T) {
		access := makeAccess(fieldperm.ReadAllow, fieldperm.ReadDeny)
		columns := visibleColumns(access, reconDef)
		if len(columns) != len(reconDef.Columns) {
			t.Fatalf("visible columns = %d, want %d", len(columns), len(reconDef.Columns))
		}
		item := buildItem(access, columns, rowFor("ar"))
		if item["subledger_amount"] != "100.0000" || item["gl_amount"] != "90.0000" ||
			item["difference"] != "10.0000" || item["status"] != "mismatch" {
			t.Fatalf("ar allowed item = %v", item)
		}
		inventoryItem := buildItem(access, columns, rowFor("inventory"))
		if inventoryItem["account"] != "inventory" || inventoryItem["account_code"] != "code-inventory" {
			t.Fatalf("inventory account fields = %v", inventoryItem)
		}
		for _, key := range protectedKeys {
			if _, ok := inventoryItem[key]; ok {
				t.Fatalf("inventory row leaked %s: %v", key, inventoryItem)
			}
		}
	})

	t.Run("both denied removes protected columns", func(t *testing.T) {
		access := makeAccess(fieldperm.ReadDeny, fieldperm.ReadDeny)
		columns := visibleColumns(access, reconDef)
		if len(columns) != 3 {
			t.Fatalf("visible columns = %d, want 3: %+v", len(columns), columns)
		}
		for i, want := range []string{"account", "account_code", "account_name"} {
			if columns[i].Key != want {
				t.Fatalf("visible column[%d] = %q, want %q", i, columns[i].Key, want)
			}
		}
		for _, account := range []string{"ar", "ap", "inventory"} {
			item := buildItem(access, reconDef.Columns, rowFor(account))
			for _, key := range protectedKeys {
				if _, ok := item[key]; ok {
					t.Fatalf("%s row leaked %s even with unfiltered columns: %v", account, key, item)
				}
			}
		}
	})

	t.Run("both allowed keeps raw values", func(t *testing.T) {
		access := makeAccess(fieldperm.ReadAllow, fieldperm.ReadAllow)
		columns := visibleColumns(access, reconDef)
		if len(columns) != len(reconDef.Columns) {
			t.Fatalf("visible columns = %d, want %d", len(columns), len(reconDef.Columns))
		}
		for _, account := range []string{"ar", "ap", "inventory"} {
			item := buildItem(access, columns, rowFor(account))
			if item["subledger_amount"] != "100.0000" || item["gl_amount"] != "90.0000" ||
				item["difference"] != "10.0000" || item["status"] != "mismatch" {
				t.Fatalf("%s allowed item = %v", account, item)
			}
		}
	})

	t.Run("unknown account denied by default", func(t *testing.T) {
		access := makeAccess(fieldperm.ReadAllow, fieldperm.ReadAllow)
		item := buildItem(access, reconDef.Columns, rowFor("other"))
		if item["account"] != "other" || item["account_code"] != "code-other" {
			t.Fatalf("unknown account fields = %v", item)
		}
		for _, key := range protectedKeys {
			if _, ok := item[key]; ok {
				t.Fatalf("unknown account row leaked %s: %v", key, item)
			}
		}
	})
}

func TestVisibleColumnsDoesNotMutateDefinition(t *testing.T) {
	def, _ := domain.Lookup("sales-detail")
	beforeKeys := make([]string, len(def.Columns))
	beforeTitles := make([]string, len(def.Columns))
	for i, col := range def.Columns {
		beforeKeys[i] = col.Key
		beforeTitles[i] = col.Title
	}
	access := fieldperm.BuildAccess([]fieldperm.Policy{
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "inventory.transaction", Field: "unit_cost", ReadMode: fieldperm.ReadMask},
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "inventory.transaction", Field: "amount", ReadMode: fieldperm.ReadDeny},
	}, fieldperm.Subject{UserID: "u1", RoleIDs: []string{"r1"}})

	columns := visibleColumns(access, def)
	if len(columns) != len(def.Columns)-1 {
		t.Fatalf("visible columns = %d, want %d", len(columns), len(def.Columns)-1)
	}
	columns[0].Key = "mutated"
	columns[0].Title = "mutated"
	if len(def.Columns) != len(beforeKeys) {
		t.Fatalf("definition column count mutated: %d, want %d", len(def.Columns), len(beforeKeys))
	}
	for i, col := range def.Columns {
		if col.Key != beforeKeys[i] || col.Title != beforeTitles[i] {
			t.Fatalf("definition column[%d] mutated: %+v", i, col)
		}
	}
	withDenied := visibleColumns(access, def)
	for _, col := range withDenied {
		if col.Key == "cost_amount" {
			t.Fatalf("visibleColumns mutation leaked into later call: %+v", withDenied)
		}
	}
}

func TestBuildItemDrilldownAndMissingValues(t *testing.T) {
	def, _ := domain.Lookup("sales-detail")
	access := fieldperm.AllowAll()
	columns := visibleColumns(access, def)
	values := map[string]any{
		"date": "2026-12-31", "doc_code": "SO-1", "quantity": "2.000000",
	}
	row := domain.ReportRow{Values: values}
	item := buildItem(access, columns, row)
	if item["doc_code"] != "SO-1" || item["quantity"] != "2.000000" || item["date"] != "2026-12-31" {
		t.Fatalf("item = %v", item)
	}
	if _, ok := item["unit_price"]; ok {
		t.Fatalf("missing unit_price included: %v", item)
	}
	if _, ok := item["drilldown"]; ok {
		t.Fatalf("nil drilldown included: %v", item)
	}
	if _, ok := values["drilldown"]; ok {
		t.Fatalf("buildItem mutated row values: %v", values)
	}

	drilldown := &domain.Drilldown{
		ReportKey: "sales-detail",
		Params:    map[string]string{"start_date": "2026-12-01", "end_date": "2026-12-31"},
	}
	row.Drilldown = drilldown
	item = buildItem(access, columns, row)
	got, ok := item["drilldown"].(*domain.Drilldown)
	if !ok || !reflect.DeepEqual(got, drilldown) {
		t.Fatalf("item drilldown = %#v, want %#v", item["drilldown"], drilldown)
	}
}

func TestFilterTotalsMasking(t *testing.T) {
	balanceDef, _ := domain.Lookup("inventory-balance")
	access := fieldperm.BuildAccess([]fieldperm.Policy{
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "inventory.balance", Field: "avg_cost", ReadMode: fieldperm.ReadMask},
	}, fieldperm.Subject{UserID: "u1", RoleIDs: []string{"r1"}})
	columns := visibleColumns(access, balanceDef)
	totals := filterTotals(access, columns, map[string]any{
		"on_hand": "10.000000", "reserved": "1.000000", "available": "9.000000",
		"avg_cost": "12.500000", "inventory_value": "125.0000",
	})
	if totals["on_hand"] != "10.000000" || totals["reserved"] != "1.000000" || totals["available"] != "9.000000" {
		t.Fatalf("allowed balance totals = %v", totals)
	}
	if totals["inventory_value"] != fieldperm.MaskedValue {
		t.Fatalf("masked inventory_value total = %v", totals["inventory_value"])
	}
	if _, ok := totals["avg_cost"]; ok {
		t.Fatalf("non-summable avg_cost total present: %v", totals)
	}

	agingDef, _ := domain.Lookup("ar-aging")
	agingAccess := fieldperm.BuildAccess([]fieldperm.Policy{
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "finance.invoice", Field: "total_amount", ReadMode: fieldperm.ReadAllow},
	}, fieldperm.Subject{UserID: "u1", RoleIDs: []string{"r1"}})
	agingColumns := visibleColumns(agingAccess, agingDef)
	agingTotals := filterTotals(agingAccess, agingColumns, map[string]any{
		"invoice_count": 3, "current": "100.0000", "days_1_30": "20.0000",
		"days_31_60": "0.0000", "days_61_90": "0.0000", "days_90_plus": "0.0000",
		"total_outstanding": "120.0000",
	})
	if agingTotals["invoice_count"] != 3 || agingTotals["total_outstanding"] != "120.0000" {
		t.Fatalf("allowed aging totals = %v", agingTotals)
	}

	denyAccess := fieldperm.BuildAccess(nil, fieldperm.Subject{UserID: "u1"})
	denyColumns := visibleColumns(denyAccess, agingDef)
	deniedTotals := filterTotals(denyAccess, denyColumns, map[string]any{
		"invoice_count": 3, "current": "100.0000", "total_outstanding": "120.0000",
	})
	if deniedTotals["invoice_count"] != 3 {
		t.Fatalf("allowed invoice_count total = %v", deniedTotals)
	}
	for _, key := range []string{"current", "total_outstanding"} {
		if _, ok := deniedTotals[key]; ok {
			t.Fatalf("denied aging total %q present: %v", key, deniedTotals)
		}
	}
}

func TestFilterTotalsRowFields(t *testing.T) {
	rowDef, _ := domain.Lookup("subledger-gl-reconciliation")
	rowCol := domain.ColumnDef{
		Key:       "row_total",
		Summable:  true,
		RowFields: rowDef.Columns[3].RowFields,
	}
	columns := []domain.ColumnDef{rowCol}
	totals := map[string]any{"row_total": "100.0000"}

	makeAccess := func(financeMode, inventoryMode string) fieldperm.Access {
		return fieldperm.BuildAccess([]fieldperm.Policy{
			{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "finance.invoice", Field: "total_amount", ReadMode: financeMode},
			{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "inventory.balance", Field: "avg_cost", ReadMode: inventoryMode},
		}, fieldperm.Subject{UserID: "u1", RoleIDs: []string{"r1"}})
	}

	got := filterTotals(makeAccess(fieldperm.ReadAllow, fieldperm.ReadDeny), columns, totals)
	if _, ok := got["row_total"]; ok {
		t.Fatalf("row_total present with a denied row field: %v", got)
	}
	if got := filterTotals(makeAccess(fieldperm.ReadMask, fieldperm.ReadAllow), columns, totals); got["row_total"] != fieldperm.MaskedValue {
		t.Fatalf("row_total = %v, want %q", got["row_total"], fieldperm.MaskedValue)
	}
	if got := filterTotals(makeAccess(fieldperm.ReadAllow, fieldperm.ReadAllow), columns, totals); got["row_total"] != "100.0000" {
		t.Fatalf("row_total = %v, want raw value", got["row_total"])
	}

	empty := filterTotals(fieldperm.AllowAll(), nil, nil)
	if empty == nil || len(empty) != 0 {
		t.Fatalf("filterTotals(nil, nil) = %#v, want non-nil empty map", empty)
	}
}
