package app

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/fieldperm"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
)

func reportTestContext(access fieldperm.Access, permissions ...string) context.Context {
	ctx := auth.WithActor(context.Background(), auth.Actor{
		UserID: "u1", TenantID: "t1", Permissions: permissions,
	})
	return fieldperm.WithAccess(ctx, access)
}

func newTestService(repo *fakeReportRepo, now time.Time) *ReportService {
	service := NewReportService(repo)
	service.now = func() time.Time { return now }
	return service
}

func parseCSVRecords(t *testing.T, body []byte) [][]string {
	t.Helper()
	if !bytes.HasPrefix(body, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatalf("CSV missing UTF-8 BOM: %x", body[:min(len(body), 3)])
	}
	records, err := csv.NewReader(bytes.NewReader(body[3:])).ReadAll()
	if err != nil {
		t.Fatalf("parse CSV: %v", err)
	}
	return records
}

func xlsxSheetXML(t *testing.T, body []byte) string {
	t.Helper()
	archive, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("open xlsx zip: %v", err)
	}
	for _, file := range archive.File {
		if file.Name != "xl/worksheets/sheet1.xml" {
			continue
		}
		reader, err := file.Open()
		if err != nil {
			t.Fatalf("open sheet1.xml: %v", err)
		}
		raw, err := io.ReadAll(reader)
		reader.Close()
		if err != nil {
			t.Fatalf("read sheet1.xml: %v", err)
		}
		return string(raw)
	}
	t.Fatal("xlsx missing xl/worksheets/sheet1.xml")
	return ""
}

func TestServiceCatalog(t *testing.T) {
	service := NewReportService(&fakeReportRepo{})
	items := service.Catalog()
	defs := domain.Catalog()
	if len(items) != 11 || len(items) != len(defs) {
		t.Fatalf("Catalog() len = %d, want 11", len(items))
	}
	for i, def := range defs {
		want := CatalogItem{Key: def.Key, Title: def.Title, Category: def.Category, Description: def.Description}
		if items[i] != want {
			t.Fatalf("Catalog()[%d] = %+v, want %+v", i, items[i], want)
		}
	}
}

func TestServiceMetadataDefaultsPermissionsAndColumns(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	service := newTestService(&fakeReportRepo{}, now)
	denyInvoice := fieldperm.BuildAccess([]fieldperm.Policy{
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "finance.invoice", Field: "total_amount", ReadMode: fieldperm.ReadDeny},
	}, fieldperm.Subject{UserID: "u1", RoleIDs: []string{"r1"}})

	t.Run("denied columns and no export permission", func(t *testing.T) {
		meta, err := service.Metadata(reportTestContext(denyInvoice, "report.read"), "ar-aging")
		if err != nil {
			t.Fatalf("Metadata error = %v", err)
		}
		if meta.Exportable {
			t.Fatal("Metadata.Exportable = true without report.export")
		}
		if meta.Key != "ar-aging" || len(meta.Params) != 2 || len(meta.Columns) != 3 {
			t.Fatalf("Metadata = %+v", meta)
		}
		if meta.Params[0].Name != "as_of" || meta.Params[0].DefaultValue != "2026-12-31" {
			t.Fatalf("as_of param = %+v", meta.Params[0])
		}
		if meta.Params[1].Name != "partner_id" || meta.Params[1].DefaultValue != "" {
			t.Fatalf("partner_id param = %+v", meta.Params[1])
		}
		wantColumns := []string{"partner_code", "partner_name", "invoice_count"}
		for i, want := range wantColumns {
			if meta.Columns[i].Key != want {
				t.Fatalf("metadata column[%d] = %q, want %q", i, meta.Columns[i].Key, want)
			}
		}
	})

	t.Run("params defaults are copied and catalog is not mutated", func(t *testing.T) {
		ctx := reportTestContext(fieldperm.AllowAll(), "report.read", "report.export")
		meta, err := service.Metadata(ctx, "sales-summary")
		if err != nil {
			t.Fatalf("Metadata error = %v", err)
		}
		if !meta.Exportable {
			t.Fatal("Metadata.Exportable = false with report.export")
		}
		if len(meta.Params) != 3 {
			t.Fatalf("sales-summary params = %+v", meta.Params)
		}
		if meta.Params[0].Name != "start_date" || meta.Params[0].DefaultValue != "2026-12-01" ||
			meta.Params[1].Name != "end_date" || meta.Params[1].DefaultValue != "2026-12-31" ||
			meta.Params[2].Name != "customer_id" || meta.Params[2].DefaultValue != "" {
			t.Fatalf("sales-summary metadata params = %+v", meta.Params)
		}
		meta.Params[0].DefaultValue = "mutated"
		meta.Params[1].Label = "mutated"
		def, _ := domain.Lookup("sales-summary")
		if def.Params[0].DefaultValue != "" || def.Params[1].Label != "结束日期" {
			t.Fatalf("domain catalog mutated: %+v", def.Params)
		}
		again, err := service.Metadata(ctx, "sales-summary")
		if err != nil {
			t.Fatalf("Metadata second call error = %v", err)
		}
		if again.Params[0].DefaultValue != "2026-12-01" || again.Params[1].Label != "结束日期" {
			t.Fatalf("metadata second call params = %+v", again.Params)
		}
	})

	t.Run("enum options preserved", func(t *testing.T) {
		meta, err := service.Metadata(reportTestContext(fieldperm.AllowAll(), "report.read"), "sales-detail")
		if err != nil {
			t.Fatalf("Metadata error = %v", err)
		}
		var docType *domain.ReportParam
		for i := range meta.Params {
			if meta.Params[i].Name == "doc_type" {
				docType = &meta.Params[i]
			}
		}
		if docType == nil || len(docType.Options) != 2 ||
			docType.Options[0].Value != "shipment" || docType.Options[1].Value != "return" {
			t.Fatalf("doc_type param = %+v", docType)
		}
	})

	t.Run("super admin is exportable", func(t *testing.T) {
		ctx := auth.WithActor(context.Background(), auth.Actor{UserID: "root", TenantID: "t1", IsSuperAdmin: true})
		ctx = fieldperm.WithAccess(ctx, fieldperm.AllowAll())
		meta, err := service.Metadata(ctx, "inventory-balance")
		if err != nil {
			t.Fatalf("Metadata error = %v", err)
		}
		if !meta.Exportable {
			t.Fatal("Metadata.Exportable = false for super admin")
		}
	})

	t.Run("unknown report", func(t *testing.T) {
		_, err := service.Metadata(reportTestContext(fieldperm.AllowAll(), "report.read"), "unknown")
		if !errors.Is(err, domain.ErrReportNotFound) {
			t.Fatalf("Metadata unknown error = %v, want ErrReportNotFound", err)
		}
	})

	t.Run("missing actor or tenant", func(t *testing.T) {
		if _, err := service.Metadata(context.Background(), "sales-summary"); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("Metadata missing actor error = %v, want ErrInvalidInput", err)
		}
		tenantless := auth.WithActor(context.Background(), auth.Actor{UserID: "u1"})
		if _, err := service.Metadata(tenantless, "sales-summary"); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("Metadata missing tenant error = %v, want ErrInvalidInput", err)
		}
	})
}

func TestServiceDataAppliesPermissionsAndPagination(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	repo := &fakeReportRepo{data: &domain.ReportData{
		Rows: []domain.ReportRow{{
			Values: map[string]any{
				"date": "2026-12-31", "doc_type": "shipment", "doc_code": "DN-1", "order_code": "SO-1",
				"customer_code": "CUS", "customer_name": "客户", "warehouse_code": "WH", "warehouse_name": "主仓",
				"material_code": "MAT", "material_name": "物料", "quantity": "2.000000", "unit_price": "10.0000",
				"base_net": "20.0000", "base_tax": "2.6000", "base_gross": "22.6000",
				"unit_cost": "5.0000", "cost_amount": "10.0000",
			},
		}},
		Total: 1,
		Totals: map[string]any{
			"quantity": "2.000000", "base_net": "20.0000", "base_tax": "2.6000",
			"base_gross": "22.6000", "cost_amount": "10.0000", "unit_price": "10.0000",
		},
	}}
	service := newTestService(repo, now)
	access := fieldperm.BuildAccess([]fieldperm.Policy{
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "inventory.transaction", Field: "unit_cost", ReadMode: fieldperm.ReadMask},
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "inventory.transaction", Field: "amount", ReadMode: fieldperm.ReadDeny},
	}, fieldperm.Subject{UserID: "u1", RoleIDs: []string{"r1"}})
	ctx := auth.WithActor(context.Background(), auth.Actor{
		UserID: "u1", TenantID: "t1", OrgID: "org-1", OrgPath: "/root/east", DataScope: "dept",
		Permissions: []string{"report.read", "report.export"},
	})
	ctx = fieldperm.WithAccess(ctx, access)

	response, err := service.Data(ctx, "sales-detail", map[string]string{"page": "2", "page_size": "2"})
	if err != nil {
		t.Fatalf("Data error = %v", err)
	}
	if repo.lastKey != "sales-detail" || repo.lastLim != 2 || repo.lastOff != 2 {
		t.Fatalf("repo call key=%s limit=%d offset=%d", repo.lastKey, repo.lastLim, repo.lastOff)
	}
	if repo.lastTenant != "t1" {
		t.Fatalf("repo tenant = %q, want t1", repo.lastTenant)
	}
	wantFilter := scope.Filter{
		TenantID: "t1", OrgID: "org-1", DataScope: "dept", UserID: "u1", OrgPath: "/root/east",
	}
	if repo.lastFilter != wantFilter {
		t.Fatalf("repo filter = %+v, want %+v", repo.lastFilter, wantFilter)
	}
	if response.ReportKey != "sales-detail" || response.Total != 1 || response.Page != 2 || response.PageSize != 2 {
		t.Fatalf("response pagination = %+v", response)
	}
	if !response.GeneratedAt.Equal(now) || response.GeneratedAt.Location() != time.UTC {
		t.Fatalf("GeneratedAt = %v, want %v UTC", response.GeneratedAt, now)
	}
	if len(response.Items) != 1 || response.Items[0]["unit_cost"] != "***" {
		t.Fatalf("items = %v", response.Items)
	}
	if _, ok := response.Items[0]["cost_amount"]; ok {
		t.Fatalf("denied cost_amount present: %v", response.Items[0])
	}
	if _, ok := response.Totals["cost_amount"]; ok {
		t.Fatalf("denied cost total present: %v", response.Totals)
	}
	if response.Totals["quantity"] != "2.000000" {
		t.Fatalf("quantity total = %v", response.Totals)
	}
	if _, ok := response.Totals["unit_price"]; ok {
		t.Fatalf("non-summable unit_price total present: %v", response.Totals)
	}
	var hasUnitCost, hasCostAmount bool
	for _, col := range response.Columns {
		switch col.Key {
		case "unit_cost":
			hasUnitCost = true
		case "cost_amount":
			hasCostAmount = true
		}
	}
	if !hasUnitCost || hasCostAmount {
		t.Fatalf("columns unit_cost=%v cost_amount=%v: %+v", hasUnitCost, hasCostAmount, response.Columns)
	}
	encoded, err := json.Marshal(response)
	if err != nil {
		t.Fatalf("marshal response: %v", err)
	}
	if strings.Contains(string(encoded), "cost_amount") {
		t.Fatalf("response JSON leaked denied column key: %s", encoded)
	}
}

func TestServiceDataEmptyAndNilTotalsShape(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		repo *fakeReportRepo
	}{
		{"nil data", &fakeReportRepo{}},
		{"nil rows and totals", &fakeReportRepo{data: &domain.ReportData{}}},
		{"empty rows and nil totals", &fakeReportRepo{data: &domain.ReportData{Rows: []domain.ReportRow{}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			service := newTestService(tc.repo, now)
			response, err := service.Data(reportTestContext(fieldperm.AllowAll(), "report.read"), "inventory-balance", nil)
			if err != nil {
				t.Fatalf("Data error = %v", err)
			}
			if response.Items == nil || len(response.Items) != 0 {
				t.Fatalf("Items = %#v, want non-nil empty slice", response.Items)
			}
			if response.Totals == nil || len(response.Totals) != 0 {
				t.Fatalf("Totals = %#v, want non-nil empty map", response.Totals)
			}
			if response.Total != 0 || response.Page != 1 || response.PageSize != 20 {
				t.Fatalf("response pagination = %+v", response)
			}
			if len(response.Columns) != 9 {
				t.Fatalf("columns len = %d, want 9", len(response.Columns))
			}
			if !response.GeneratedAt.Equal(now) || response.GeneratedAt.Location() != time.UTC {
				t.Fatalf("GeneratedAt = %v, want %v UTC", response.GeneratedAt, now)
			}
			encoded, err := json.Marshal(response)
			if err != nil {
				t.Fatalf("marshal response: %v", err)
			}
			if !strings.Contains(string(encoded), `"items":[]`) || !strings.Contains(string(encoded), `"totals":{}`) {
				t.Fatalf("empty response JSON = %s", encoded)
			}
		})
	}
}

func TestServiceDataValidationAndAuth(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	repo := &fakeReportRepo{}
	service := newTestService(repo, now)
	ctx := reportTestContext(fieldperm.AllowAll(), "report.read")

	if _, err := service.Data(context.Background(), "sales-detail", nil); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("Data missing actor error = %v, want ErrInvalidInput", err)
	}
	tenantless := auth.WithActor(context.Background(), auth.Actor{UserID: "u1"})
	if _, err := service.Data(tenantless, "sales-detail", nil); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("Data missing tenant error = %v, want ErrInvalidInput", err)
	}
	if _, err := service.Data(ctx, "unknown", nil); !errors.Is(err, domain.ErrReportNotFound) {
		t.Fatalf("Data unknown report error = %v, want ErrReportNotFound", err)
	}
	if _, err := service.Data(ctx, "sales-detail", map[string]string{"start_date": "bad"}); !errors.Is(err, domain.ErrInvalidInput) || !strings.Contains(err.Error(), "start_date") {
		t.Fatalf("Data invalid date error = %v, want ErrInvalidInput naming start_date", err)
	}
	if _, err := service.Data(ctx, "sales-detail", map[string]string{"page": "9223372036854775807", "page_size": "20"}); !errors.Is(err, domain.ErrInvalidInput) || !strings.Contains(err.Error(), "page") {
		t.Fatalf("Data huge page error = %v, want ErrInvalidInput naming page", err)
	}
	if repo.lastKey != "" || repo.lastLim != 0 || repo.lastOff != 0 {
		t.Fatalf("repo called for invalid Data request: key=%q lim=%d off=%d", repo.lastKey, repo.lastLim, repo.lastOff)
	}
}

func TestServiceDataWithoutFieldPermContextDefaultsDeny(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	repo := &fakeReportRepo{data: &domain.ReportData{
		Rows: []domain.ReportRow{{
			Values: map[string]any{
				"date": "2026-12-31", "doc_code": "DN-1", "doc_type": "shipment",
				"unit_cost": "5.000000", "cost_amount": "10.0000",
			},
		}},
		Total:  1,
		Totals: map[string]any{"quantity": "1.000000", "cost_amount": "10.0000"},
	}}
	service := newTestService(repo, now)
	ctx := auth.WithActor(context.Background(), auth.Actor{
		UserID: "u1", TenantID: "t1", Permissions: []string{"report.read"},
	})

	response, err := service.Data(ctx, "sales-detail", nil)
	if err != nil {
		t.Fatalf("Data error = %v", err)
	}
	if len(response.Items) != 1 || response.Items[0]["doc_code"] != "DN-1" {
		t.Fatalf("items = %v", response.Items)
	}
	for _, key := range []string{"unit_cost", "cost_amount"} {
		if _, ok := response.Items[0][key]; ok {
			t.Fatalf("missing fieldperm context leaked row %q: %v", key, response.Items[0])
		}
		if _, ok := response.Totals[key]; ok {
			t.Fatalf("missing fieldperm context leaked total %q: %v", key, response.Totals)
		}
	}
	if response.Totals["quantity"] != "1.000000" {
		t.Fatalf("quantity total = %v", response.Totals)
	}
	for _, col := range response.Columns {
		if col.Key == "unit_cost" || col.Key == "cost_amount" {
			t.Fatalf("missing fieldperm context leaked column %q", col.Key)
		}
	}
}

func TestServiceMetadataAndExport(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	repo := &fakeReportRepo{data: &domain.ReportData{
		Rows: []domain.ReportRow{{
			Values: map[string]any{
				"warehouse_code": "WH", "warehouse_name": "主仓", "material_code": "MAT", "material_name": "物料",
				"on_hand": "10.000000", "reserved": "0.000000", "available": "10.000000",
				"avg_cost": "12.500000", "inventory_value": "125.0000",
			},
		}},
		Total: 1,
		Totals: map[string]any{
			"on_hand": "10.000000", "reserved": "0.000000", "available": "10.000000", "inventory_value": "125.0000",
		},
	}}
	service := newTestService(repo, now)
	access := fieldperm.BuildAccess([]fieldperm.Policy{
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "inventory.balance", Field: "avg_cost", ReadMode: fieldperm.ReadMask},
	}, fieldperm.Subject{UserID: "u1", RoleIDs: []string{"r1"}})
	ctx := reportTestContext(access, "report.read", "report.export")

	meta, err := service.Metadata(ctx, "inventory-balance")
	if err != nil || !meta.Exportable {
		t.Fatalf("Metadata = %+v, err=%v", meta, err)
	}
	if len(meta.Columns) != 9 {
		t.Fatalf("metadata columns = %+v", meta.Columns)
	}
	var hasAvgCost, hasInventoryValue bool
	for _, col := range meta.Columns {
		switch col.Key {
		case "avg_cost":
			hasAvgCost = true
		case "inventory_value":
			hasInventoryValue = true
		}
	}
	if !hasAvgCost || !hasInventoryValue {
		t.Fatalf("masked avg_cost/inventory_value columns missing: %+v", meta.Columns)
	}

	file, err := service.Export(ctx, "inventory-balance", "csv", nil)
	if err != nil {
		t.Fatalf("Export csv error = %v", err)
	}
	body := string(file.Body)
	if !strings.Contains(body, "库存价值") || !strings.Contains(body, "***") || strings.Contains(body, "125.0000") {
		t.Fatalf("masked CSV body = %s", body)
	}
	if file.RowCount != 1 || file.ContentType != ContentTypeCSV ||
		file.Filename != "report-inventory-balance-20261231-100000.csv" || file.Format != "csv" {
		t.Fatalf("export file = %+v", file)
	}
	wantParams := map[string]string{"warehouse_id": "", "material_id": "", "keyword": ""}
	if !reflect.DeepEqual(file.Params, wantParams) {
		t.Fatalf("export params = %v, want %v", file.Params, wantParams)
	}
	records := parseCSVRecords(t, file.Body)
	if len(records) != 3 {
		t.Fatalf("CSV records = %d, want 3: %v", len(records), records)
	}
	wantHeaders := []string{"仓库编码", "仓库名称", "物料编码", "物料名称", "在库数量", "预留数量", "可用数量", "平均成本", "库存价值"}
	if !reflect.DeepEqual(records[0], wantHeaders) {
		t.Fatalf("CSV headers = %v, want %v", records[0], wantHeaders)
	}
	wantRow := []string{"WH", "主仓", "MAT", "物料", "10.000000", "0.000000", "10.000000", "***", "***"}
	if !reflect.DeepEqual(records[1], wantRow) {
		t.Fatalf("CSV data row = %v, want %v", records[1], wantRow)
	}
	wantTotals := []string{"合计", "", "", "", "10.000000", "0.000000", "10.000000", "", "***"}
	if !reflect.DeepEqual(records[2], wantTotals) {
		t.Fatalf("CSV totals row = %v, want %v", records[2], wantTotals)
	}

	xlsx, err := service.Export(ctx, "inventory-balance", "xlsx", nil)
	if err != nil {
		t.Fatalf("Export xlsx error = %v", err)
	}
	if len(xlsx.Body) < 4 || !bytes.Equal(xlsx.Body[:2], []byte("PK")) {
		t.Fatalf("Export xlsx len=%d body=%x", len(xlsx.Body), xlsx.Body[:min(len(xlsx.Body), 4)])
	}
	if xlsx.ContentType != ContentTypeXLSX || xlsx.Filename != "report-inventory-balance-20261231-100000.xlsx" || xlsx.Format != "xlsx" || xlsx.RowCount != 1 {
		t.Fatalf("xlsx export file = %+v", xlsx)
	}
	sheet := xlsxSheetXML(t, xlsx.Body)
	if !strings.Contains(sheet, "库存价值") || !strings.Contains(sheet, "合计") ||
		!strings.Contains(sheet, "***") || strings.Contains(sheet, "125.0000") {
		t.Fatalf("masked xlsx sheet = %s", sheet)
	}

	if _, err := service.Export(ctx, "inventory-balance", "pdf", nil); !errors.Is(err, domain.ErrInvalidInput) || !strings.Contains(err.Error(), "format") {
		t.Fatalf("invalid format error = %v, want ErrInvalidInput naming format", err)
	}
}

func TestServiceExportParamsExcludePaginationAndUndeclared(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	repo := &fakeReportRepo{data: &domain.ReportData{
		Rows: []domain.ReportRow{{
			Values: map[string]any{
				"date": "2026-12-31", "doc_type": "shipment", "doc_code": "DN-1",
				"quantity": "2.000000", "base_net": "20.0000", "cost_amount": "10.0000",
			},
		}},
		Total:  1,
		Totals: map[string]any{"quantity": "2.000000", "base_net": "20.0000", "cost_amount": "10.0000", "unit_price": "10.0000"},
	}}
	service := newTestService(repo, now)
	ctx := reportTestContext(fieldperm.AllowAll(), "report.read", "report.export")
	upper := "AAAAAAAA-BBBB-CCCC-DDDD-EEEEEEEEEEEE"
	raw := map[string]string{
		"page":        "3",
		"page_size":   "5",
		"start_date":  " 2026-12-01 ",
		"end_date":    "2026-12-31",
		"customer_id": " " + upper + " ",
		"doc_type":    " shipment ",
		"keyword":     " SO-1 ",
		"extra":       "ignored",
	}

	file, err := service.Export(ctx, "sales-detail", " CSV ", raw)
	if err != nil {
		t.Fatalf("Export error = %v", err)
	}
	wantParams := map[string]string{
		"start_date":   "2026-12-01",
		"end_date":     "2026-12-31",
		"customer_id":  strings.ToLower(upper),
		"warehouse_id": "",
		"material_id":  "",
		"doc_type":     "shipment",
		"keyword":      "SO-1",
	}
	if !reflect.DeepEqual(file.Params, wantParams) {
		t.Fatalf("export params = %v, want %v", file.Params, wantParams)
	}
	for _, key := range []string{"page", "page_size", "extra"} {
		if _, ok := file.Params[key]; ok {
			t.Fatalf("export params leaked %q: %v", key, file.Params)
		}
	}
	if file.Format != "csv" || file.ContentType != ContentTypeCSV ||
		file.Filename != "report-sales-detail-20261231-100000.csv" || file.RowCount != 1 {
		t.Fatalf("export file = %+v", file)
	}
	if repo.lastKey != "sales-detail" || repo.lastLim != domain.ExportRowLimit+1 || repo.lastOff != 0 {
		t.Fatalf("export repo call key=%q limit=%d offset=%d", repo.lastKey, repo.lastLim, repo.lastOff)
	}
	if repo.lastQ.Page != 3 || repo.lastQ.PageSize != 5 {
		t.Fatalf("export query pagination = %+v", repo.lastQ)
	}

	// Uppercase/trimmed format normalizes and declared default params are kept.
	repo2 := &fakeReportRepo{data: &domain.ReportData{Total: 0}}
	service2 := newTestService(repo2, now)
	upperFile, err := service2.Export(ctx, "sales-summary", "  XLSX  ", nil)
	if err != nil {
		t.Fatalf("Export uppercase xlsx error = %v", err)
	}
	if upperFile.Format != "xlsx" || upperFile.ContentType != ContentTypeXLSX ||
		upperFile.Filename != "report-sales-summary-20261231-100000.xlsx" || upperFile.RowCount != 0 {
		t.Fatalf("uppercase export file = %+v", upperFile)
	}
	wantSummaryParams := map[string]string{"start_date": "2026-12-01", "end_date": "2026-12-31", "customer_id": ""}
	if !reflect.DeepEqual(upperFile.Params, wantSummaryParams) {
		t.Fatalf("summary export params = %v, want %v", upperFile.Params, wantSummaryParams)
	}
}

func TestServiceExportDenyOmitsColumnsRowsAndTotals(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	repo := &fakeReportRepo{data: &domain.ReportData{
		Rows: []domain.ReportRow{{
			Values: map[string]any{
				"date": "2026-12-31", "doc_type": "shipment", "doc_code": "DN-1",
				"quantity": "2.000000", "unit_price": "9.9900",
				"base_net": "19.9800", "base_tax": "2.5974", "base_gross": "22.5774",
				"unit_cost": "5.000000", "cost_amount": "37.0000",
			},
		}},
		Total: 1,
		Totals: map[string]any{
			"quantity": "2.000000", "base_net": "19.9800", "base_tax": "2.5974",
			"base_gross": "22.5774", "cost_amount": "37.0000", "unit_price": "9.9900",
		},
	}}
	service := newTestService(repo, now)
	access := fieldperm.BuildAccess([]fieldperm.Policy{
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "inventory.transaction", Field: "unit_cost", ReadMode: fieldperm.ReadMask},
		{SubjectType: fieldperm.SubjectRole, SubjectID: "r1", Resource: "inventory.transaction", Field: "amount", ReadMode: fieldperm.ReadDeny},
	}, fieldperm.Subject{UserID: "u1", RoleIDs: []string{"r1"}})
	ctx := reportTestContext(access, "report.read", "report.export")

	file, err := service.Export(ctx, "sales-detail", "csv", nil)
	if err != nil {
		t.Fatalf("Export error = %v", err)
	}
	if strings.Contains(string(file.Body), "成本金额") || strings.Contains(string(file.Body), "37.0000") {
		t.Fatalf("denied column leaked into CSV: %s", file.Body)
	}
	records := parseCSVRecords(t, file.Body)
	if len(records) != 3 || len(records[0]) != 16 {
		t.Fatalf("CSV shape rows=%d cols=%d, want 3 rows and 16 columns", len(records), len(records[0]))
	}
	index := make(map[string]int, len(records[0]))
	for i, header := range records[0] {
		index[header] = i
	}
	if _, ok := index["成本金额"]; ok {
		t.Fatalf("denied header present: %v", records[0])
	}
	for _, header := range []string{"日期", "单位成本", "数量", "不含税金额"} {
		if _, ok := index[header]; !ok {
			t.Fatalf("expected header %q missing: %v", header, records[0])
		}
	}
	dataRow := records[1]
	if len(dataRow) != 16 || dataRow[index["单据号"]] != "DN-1" ||
		dataRow[index["单位成本"]] != "***" || dataRow[index["数量"]] != "2.000000" ||
		dataRow[index["不含税金额"]] != "19.9800" {
		t.Fatalf("data row = %v", dataRow)
	}
	totalsRow := records[2]
	if len(totalsRow) != 16 || totalsRow[0] != "合计" ||
		totalsRow[index["数量"]] != "2.000000" || totalsRow[index["不含税金额"]] != "19.9800" ||
		totalsRow[index["单位成本"]] != "" || totalsRow[index["单价"]] != "" {
		t.Fatalf("totals row = %v", totalsRow)
	}

	t.Run("aging deny omits protected columns", func(t *testing.T) {
		agingRepo := &fakeReportRepo{data: &domain.ReportData{
			Rows: []domain.ReportRow{{
				Values: map[string]any{
					"partner_code": "CUS", "partner_name": "客户", "invoice_count": 2,
					"current": "100.0000", "total_outstanding": "100.0000",
				},
			}},
			Total:  1,
			Totals: map[string]any{"invoice_count": 2, "current": "100.0000", "total_outstanding": "100.0000"},
		}}
		agingService := newTestService(agingRepo, now)
		denyAccess := fieldperm.BuildAccess(nil, fieldperm.Subject{UserID: "u1"})
		agingFile, err := agingService.Export(reportTestContext(denyAccess, "report.read", "report.export"), "ar-aging", "csv", nil)
		if err != nil {
			t.Fatalf("ar-aging Export error = %v", err)
		}
		if strings.Contains(string(agingFile.Body), "合计未结") || strings.Contains(string(agingFile.Body), "100.0000") {
			t.Fatalf("denied aging amount leaked: %s", agingFile.Body)
		}
		agingRecords := parseCSVRecords(t, agingFile.Body)
		if len(agingRecords) != 3 || !reflect.DeepEqual(agingRecords[0], []string{"客户编码", "客户名称", "发票数"}) {
			t.Fatalf("aging records = %v", agingRecords)
		}
		if !reflect.DeepEqual(agingRecords[1], []string{"CUS", "客户", "2"}) {
			t.Fatalf("aging data row = %v", agingRecords[1])
		}
		if !reflect.DeepEqual(agingRecords[2], []string{"合计", "", "2"}) {
			t.Fatalf("aging totals row = %v", agingRecords[2])
		}
	})
}

func TestServiceExportTooLarge(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	ctx := reportTestContext(fieldperm.AllowAll(), "report.read", "report.export")

	t.Run("total over limit", func(t *testing.T) {
		repo := &fakeReportRepo{data: &domain.ReportData{Total: domain.ExportRowLimit + 1}}
		service := newTestService(repo, now)
		_, err := service.Export(ctx, "sales-detail", "csv", nil)
		if !errors.Is(err, domain.ErrExportTooLarge) {
			t.Fatalf("Export over limit error = %v, want ErrExportTooLarge", err)
		}
		if repo.lastLim != domain.ExportRowLimit+1 || repo.lastOff != 0 {
			t.Fatalf("export repo call limit=%d offset=%d", repo.lastLim, repo.lastOff)
		}
	})

	t.Run("rows over limit", func(t *testing.T) {
		rows := make([]domain.ReportRow, domain.ExportRowLimit+1)
		repo := &fakeReportRepo{data: &domain.ReportData{Rows: rows, Total: 1}}
		service := newTestService(repo, now)
		_, err := service.Export(ctx, "sales-detail", "csv", nil)
		if !errors.Is(err, domain.ErrExportTooLarge) {
			t.Fatalf("Export rows over limit error = %v, want ErrExportTooLarge", err)
		}
	})

	t.Run("limit boundary accepted", func(t *testing.T) {
		repo := &fakeReportRepo{data: &domain.ReportData{
			Rows:  []domain.ReportRow{{Values: map[string]any{"date": "2026-12-31", "doc_code": "DN-1"}}},
			Total: domain.ExportRowLimit,
		}}
		service := newTestService(repo, now)
		file, err := service.Export(ctx, "sales-detail", "csv", nil)
		if err != nil {
			t.Fatalf("Export at limit error = %v", err)
		}
		if file.RowCount != 1 {
			t.Fatalf("RowCount = %d, want 1", file.RowCount)
		}
	})
}

func TestServiceExportValidationAndAuth(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	repo := &fakeReportRepo{}
	service := newTestService(repo, now)
	ctx := reportTestContext(fieldperm.AllowAll(), "report.read", "report.export")

	if _, err := service.Export(ctx, "unknown", "csv", nil); !errors.Is(err, domain.ErrReportNotFound) {
		t.Fatalf("Export unknown report error = %v, want ErrReportNotFound", err)
	}
	if _, err := service.Export(context.Background(), "sales-detail", "csv", nil); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("Export missing actor error = %v, want ErrInvalidInput", err)
	}
	tenantless := auth.WithActor(context.Background(), auth.Actor{UserID: "u1"})
	if _, err := service.Export(tenantless, "sales-detail", "csv", nil); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("Export missing tenant error = %v, want ErrInvalidInput", err)
	}
	for _, formatValue := range []string{"", "pdf", "csvx"} {
		if _, err := service.Export(ctx, "sales-detail", formatValue, nil); !errors.Is(err, domain.ErrInvalidInput) || !strings.Contains(err.Error(), "format") {
			t.Fatalf("Export format %q error = %v, want ErrInvalidInput naming format", formatValue, err)
		}
	}
	if repo.lastKey != "" {
		t.Fatalf("repo called for invalid Export request: key=%q", repo.lastKey)
	}
}

func TestServicePropagatesRepositoryErrors(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	boom := errors.New("repository failure")
	ctx := reportTestContext(fieldperm.AllowAll(), "report.read", "report.export")

	repo := &fakeReportRepo{queryErr: boom}
	service := newTestService(repo, now)
	if _, err := service.Data(ctx, "inventory-balance", nil); !errors.Is(err, boom) {
		t.Fatalf("Data error = %v, want repository failure", err)
	}
	if _, err := service.Export(ctx, "inventory-balance", "csv", nil); !errors.Is(err, boom) {
		t.Fatalf("Export error = %v, want repository failure", err)
	}

	optionsBoom := errors.New("options failure")
	optionsRepo := &fakeReportRepo{optionsErr: optionsBoom}
	optionsService := newTestService(optionsRepo, now)
	if _, err := optionsService.Options(ctx, ""); !errors.Is(err, optionsBoom) {
		t.Fatalf("Options error = %v, want options failure", err)
	}
}

func TestServiceOptions(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	options := &domain.ReportOptions{
		Customers:  []domain.OptionItem{{ID: "c1", Code: "C1", Name: "客户一"}},
		Suppliers:  []domain.OptionItem{{ID: "s1", Code: "S1", Name: "供应商一"}},
		Warehouses: []domain.OptionItem{{ID: "w1", Code: "W1", Name: "主仓"}},
		Materials:  []domain.OptionItem{{ID: "m1", Code: "M1", Name: "物料一"}},
	}
	repo := &fakeReportRepo{options: options}
	service := newTestService(repo, now)
	ctx := reportTestContext(fieldperm.AllowAll(), "report.read")

	got, err := service.Options(ctx, "  W1  ")
	if err != nil {
		t.Fatalf("Options error = %v", err)
	}
	if !reflect.DeepEqual(got, options) {
		t.Fatalf("Options = %+v, want %+v", got, options)
	}
	if repo.optionsCalls != 1 || repo.lastOptionsTenant != "t1" || repo.lastOptionsKeyword != "W1" {
		t.Fatalf("repo options call calls=%d tenant=%q keyword=%q", repo.optionsCalls, repo.lastOptionsTenant, repo.lastOptionsKeyword)
	}

	emptyRepo := &fakeReportRepo{}
	emptyService := newTestService(emptyRepo, now)
	empty, err := emptyService.Options(ctx, "   ")
	if err != nil || empty == nil || len(empty.Customers) != 0 {
		t.Fatalf("empty Options = %+v, err=%v", empty, err)
	}
	if emptyRepo.lastOptionsKeyword != "" {
		t.Fatalf("empty keyword = %q, want trimmed empty", emptyRepo.lastOptionsKeyword)
	}

	for _, tc := range []struct {
		name string
		ctx  context.Context
	}{
		{"missing actor", context.Background()},
		{"missing tenant", auth.WithActor(context.Background(), auth.Actor{UserID: "u1"})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeReportRepo{}
			service := newTestService(repo, now)
			if _, err := service.Options(tc.ctx, "x"); !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("Options error = %v, want ErrInvalidInput", err)
			}
			if repo.optionsCalls != 0 {
				t.Fatalf("Options repo called %d times for invalid context", repo.optionsCalls)
			}
		})
	}
}

func TestServiceUsesUTCForGeneratedAtAndFilename(t *testing.T) {
	zone := time.FixedZone("UTC+8", 8*60*60)
	// 2027-01-01 01:30 UTC+8 is 2026-12-31 17:30 UTC.
	now := time.Date(2027, 1, 1, 1, 30, 0, 0, zone)
	repo := &fakeReportRepo{}
	service := newTestService(repo, now)
	ctx := reportTestContext(fieldperm.AllowAll(), "report.read", "report.export")

	response, err := service.Data(ctx, "inventory-balance", nil)
	if err != nil {
		t.Fatalf("Data error = %v", err)
	}
	wantTime := time.Date(2026, 12, 31, 17, 30, 0, 0, time.UTC)
	if !response.GeneratedAt.Equal(wantTime) || response.GeneratedAt.Location() != time.UTC {
		t.Fatalf("GeneratedAt = %v, want %v UTC", response.GeneratedAt, wantTime)
	}

	file, err := service.Export(ctx, "inventory-balance", "csv", nil)
	if err != nil {
		t.Fatalf("Export error = %v", err)
	}
	if file.Filename != "report-inventory-balance-20261231-173000.csv" {
		t.Fatalf("Filename = %q, want UTC timestamp", file.Filename)
	}
}
