package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
)

func TestResolveParamsDefaultsAndValidation(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	def, _ := domain.Lookup("sales-summary")
	params, query, err := resolveParams(def, nil, now)
	if err != nil {
		t.Fatalf("resolveParams error = %v", err)
	}
	if params["start_date"] != "2026-12-01" || params["end_date"] != "2026-12-31" {
		t.Fatalf("default params = %v", params)
	}
	if query.Page != 1 || query.PageSize != 20 || query.StartDate == nil || query.EndDate == nil {
		t.Fatalf("default query = %+v", query)
	}

	if _, _, err := resolveParams(def, map[string]string{"start_date": "2026-12-31", "end_date": "2026-12-01"}, now); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("reversed range error = %v, want ErrInvalidInput", err)
	}
	if _, _, err := resolveParams(def, map[string]string{"start_date": "bad"}, now); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("bad date error = %v, want ErrInvalidInput", err)
	}
	if _, _, err := resolveParams(def, map[string]string{"customer_id": "not-a-uuid"}, now); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("bad uuid error = %v, want ErrInvalidInput", err)
	}
	if _, _, err := resolveParams(def, map[string]string{"page_size": "201"}, now); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("bad page_size error = %v, want ErrInvalidInput", err)
	}
	upper := "11111111-2222-3333-4444-555555555555"
	params, query, err = resolveParams(def, map[string]string{"customer_id": " 11111111-2222-3333-4444-555555555555 "}, now)
	if err != nil || params["customer_id"] != upper || query.CustomerID != upper {
		t.Fatalf("uuid normalize params=%v query=%+v err=%v", params, query, err)
	}
}

func TestResolveParamsEnumsAndOptionalDates(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	detail, _ := domain.Lookup("sales-detail")
	_, query, err := resolveParams(detail, map[string]string{"doc_type": "shipment"}, now)
	if err != nil || query.DocType != "shipment" || query.StartDate != nil || query.EndDate != nil {
		t.Fatalf("sales detail query=%+v err=%v", query, err)
	}
	if _, _, err := resolveParams(detail, map[string]string{"doc_type": "receipt"}, now); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("invalid sales doc_type error = %v", err)
	}
	purchaseDetail, _ := domain.Lookup("purchase-detail")
	_, query, err = resolveParams(purchaseDetail, map[string]string{"doc_type": "receipt", "direction": "in"}, now)
	if err != nil || query.DocType != "receipt" {
		t.Fatalf("purchase detail query=%+v err=%v", query, err)
	}
	transactions, _ := domain.Lookup("inventory-transactions")
	if _, _, err := resolveParams(transactions, map[string]string{"direction": "sideways"}, now); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("invalid direction error = %v", err)
	}
	aging, _ := domain.Lookup("ar-aging")
	params, query, err := resolveParams(aging, nil, now)
	if err != nil || params["as_of"] != "2026-12-31" || query.AsOf == nil {
		t.Fatalf("aging defaults params=%v query=%+v err=%v", params, query, err)
	}
}

func TestResolveParamsErrorMessages(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	summary, _ := domain.Lookup("sales-summary")
	detail, _ := domain.Lookup("sales-detail")
	purchaseDetail, _ := domain.Lookup("purchase-detail")
	transactions, _ := domain.Lookup("inventory-transactions")
	aging, _ := domain.Lookup("ar-aging")

	cases := []struct {
		name     string
		def      domain.ReportDefinition
		raw      map[string]string
		contains []string
	}{
		{"page non-numeric", summary, map[string]string{"page": "abc"}, []string{"page"}},
		{"page zero", summary, map[string]string{"page": "0"}, []string{"page"}},
		{"page negative", summary, map[string]string{"page": "-1"}, []string{"page"}},
		{"page_size non-numeric", summary, map[string]string{"page_size": "x"}, []string{"page_size"}},
		{"page_size zero", summary, map[string]string{"page_size": "0"}, []string{"page_size"}},
		{"page_size over max", summary, map[string]string{"page_size": "201"}, []string{"page_size"}},
		{"start_date invalid", summary, map[string]string{"start_date": "2026/12/31"}, []string{"start_date"}},
		{"end_date invalid", summary, map[string]string{"end_date": "2026-02-30"}, []string{"end_date"}},
		{"reversed range", summary, map[string]string{"start_date": "2026-12-31", "end_date": "2026-12-01"}, []string{"start_date", "end_date"}},
		{"customer_id invalid", summary, map[string]string{"customer_id": "bad"}, []string{"customer_id"}},
		{"supplier_id invalid", purchaseDetail, map[string]string{"supplier_id": "bad"}, []string{"supplier_id"}},
		{"partner_id invalid", aging, map[string]string{"partner_id": "bad"}, []string{"partner_id"}},
		{"warehouse_id invalid", detail, map[string]string{"warehouse_id": "bad"}, []string{"warehouse_id"}},
		{"material_id invalid", detail, map[string]string{"material_id": "bad"}, []string{"material_id"}},
		{"sales doc_type invalid", detail, map[string]string{"doc_type": "receipt"}, []string{"doc_type"}},
		{"purchase doc_type invalid", purchaseDetail, map[string]string{"doc_type": "shipment"}, []string{"doc_type"}},
		{"direction invalid", transactions, map[string]string{"direction": "sideways"}, []string{"direction"}},
		{"keyword too long", detail, map[string]string{"keyword": strings.Repeat("中", 101)}, []string{"keyword"}},
		{"biz_type too long", transactions, map[string]string{"biz_type": strings.Repeat("a", 101)}, []string{"biz_type"}},
		{"as_of invalid", aging, map[string]string{"as_of": "not-a-date"}, []string{"as_of"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := resolveParams(tc.def, tc.raw, now)
			if err == nil {
				t.Fatal("resolveParams error = nil, want ErrInvalidInput")
			}
			if !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("resolveParams error = %v, want wrapping ErrInvalidInput", err)
			}
			prefix := domain.ErrInvalidInput.Error() + ": "
			if !strings.HasPrefix(err.Error(), prefix) {
				t.Fatalf("resolveParams error = %q, want prefix %q", err.Error(), prefix)
			}
			for _, want := range tc.contains {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("resolveParams error = %q, want mention of %q", err.Error(), want)
				}
			}
		})
	}
}

func TestResolveParamsRejectsPageOffsetOverflow(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	summary, _ := domain.Lookup("sales-summary")
	_, _, err := resolveParams(summary, map[string]string{
		"page":      "9223372036854775807",
		"page_size": "20",
	}, now)
	if !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("huge page error = %v, want ErrInvalidInput", err)
	}
	if !strings.Contains(err.Error(), "page") {
		t.Fatalf("huge page error = %q, want mention of page", err.Error())
	}
}

func TestResolveParamsDateDefaultsByReport(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)

	for _, key := range []string{"sales-summary", "sales-gross-profit", "purchase-summary"} {
		def, ok := domain.Lookup(key)
		if !ok {
			t.Fatalf("Lookup(%q) not found", key)
		}
		params, query, err := resolveParams(def, nil, now)
		if err != nil {
			t.Fatalf("%s resolveParams error = %v", key, err)
		}
		if params["start_date"] != "2026-12-01" || params["end_date"] != "2026-12-31" {
			t.Fatalf("%s defaults = %v", key, params)
		}
		if query.StartDate == nil || query.EndDate == nil ||
			query.StartDate.Format("2006-01-02") != "2026-12-01" ||
			query.EndDate.Format("2006-01-02") != "2026-12-31" {
			t.Fatalf("%s query dates = %+v", key, query)
		}
		if query.AsOf != nil {
			t.Fatalf("%s AsOf = %v, want nil", key, query.AsOf)
		}
	}

	for _, key := range []string{"sales-detail", "purchase-detail", "inventory-transactions"} {
		def, _ := domain.Lookup(key)
		params, query, err := resolveParams(def, nil, now)
		if err != nil {
			t.Fatalf("%s resolveParams error = %v", key, err)
		}
		if params["start_date"] != "" || params["end_date"] != "" {
			t.Fatalf("%s optional date defaults = %v", key, params)
		}
		if query.StartDate != nil || query.EndDate != nil || query.AsOf != nil {
			t.Fatalf("%s query dates = %+v, want nil", key, query)
		}
		if _, ok := params["as_of"]; ok {
			t.Fatalf("%s params unexpectedly contain as_of: %v", key, params)
		}
	}

	balance, _ := domain.Lookup("inventory-balance")
	params, query, err := resolveParams(balance, nil, now)
	if err != nil {
		t.Fatalf("inventory-balance resolveParams error = %v", err)
	}
	if query.StartDate != nil || query.EndDate != nil || query.AsOf != nil {
		t.Fatalf("inventory-balance query dates = %+v", query)
	}
	if _, ok := params["as_of"]; ok {
		t.Fatalf("inventory-balance params unexpectedly contain as_of: %v", params)
	}

	for _, key := range []string{"inventory-aging", "ar-aging", "ap-aging", "subledger-gl-reconciliation"} {
		def, _ := domain.Lookup(key)
		params, query, err := resolveParams(def, nil, now)
		if err != nil {
			t.Fatalf("%s resolveParams error = %v", key, err)
		}
		if params["as_of"] != "2026-12-31" || query.AsOf == nil || query.AsOf.Format("2006-01-02") != "2026-12-31" {
			t.Fatalf("%s as_of defaults params=%v query=%+v", key, params, query)
		}
		if query.StartDate != nil || query.EndDate != nil {
			t.Fatalf("%s query date range = %+v, want nil", key, query)
		}
	}
}

func TestResolveParamsNormalizesInputsAndPagination(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)

	summary, _ := domain.Lookup("sales-summary")
	params, query, err := resolveParams(summary, map[string]string{"page": " 2 ", "page_size": " 200 "}, now)
	if err != nil {
		t.Fatalf("pagination resolveParams error = %v", err)
	}
	if query.Page != 2 || query.PageSize != 200 || params["page"] != "2" || params["page_size"] != "200" {
		t.Fatalf("pagination params=%v query=%+v", params, query)
	}
	params, query, err = resolveParams(summary, map[string]string{"page": "1", "page_size": "1"}, now)
	if err != nil || query.Page != 1 || query.PageSize != 1 || params["page"] != "1" || params["page_size"] != "1" {
		t.Fatalf("min pagination params=%v query=%+v err=%v", params, query, err)
	}

	detail, _ := domain.Lookup("sales-detail")
	detailParams, detailQuery, err := resolveParams(detail, map[string]string{
		"start_date":   " 2026-01-02 ",
		"end_date":     "2026-01-31",
		"customer_id":  " 11111111-2222-3333-4444-555555555555 ",
		"warehouse_id": "AAAAAAAA-BBBB-CCCC-DDDD-EEEEEEEEEEEE",
		"material_id":  "11111111222233334444555555555555",
		"doc_type":     " return ",
		"keyword":      "  SO-1  ",
	}, now)
	if err != nil {
		t.Fatalf("detail resolveParams error = %v", err)
	}
	wantWarehouse := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	wantMaterial := "11111111-2222-3333-4444-555555555555"
	if detailParams["start_date"] != "2026-01-02" || detailParams["end_date"] != "2026-01-31" ||
		detailParams["customer_id"] != wantMaterial || detailParams["warehouse_id"] != wantWarehouse ||
		detailParams["material_id"] != wantMaterial || detailParams["doc_type"] != "return" ||
		detailParams["keyword"] != "SO-1" {
		t.Fatalf("detail normalized params = %v", detailParams)
	}
	if detailQuery.StartDate == nil || detailQuery.StartDate.Format("2006-01-02") != "2026-01-02" ||
		detailQuery.EndDate == nil || detailQuery.EndDate.Format("2006-01-02") != "2026-01-31" ||
		detailQuery.CustomerID != wantMaterial || detailQuery.WarehouseID != wantWarehouse ||
		detailQuery.MaterialID != wantMaterial || detailQuery.DocType != "return" ||
		detailQuery.Keyword != "SO-1" {
		t.Fatalf("detail query = %+v", detailQuery)
	}

	purchaseDetail, _ := domain.Lookup("purchase-detail")
	supplierUpper := "AAAAAAAA-BBBB-CCCC-DDDD-EEEEEEEEEEEE"
	purchaseParams, purchaseQuery, err := resolveParams(purchaseDetail, map[string]string{
		"supplier_id": " " + supplierUpper + " ",
		"doc_type":    " return ",
	}, now)
	if err != nil {
		t.Fatalf("purchase detail resolveParams error = %v", err)
	}
	if purchaseQuery.SupplierID != wantWarehouse || purchaseParams["supplier_id"] != wantWarehouse ||
		purchaseQuery.DocType != "return" || purchaseQuery.StartDate != nil || purchaseQuery.EndDate != nil {
		t.Fatalf("purchase detail params=%v query=%+v", purchaseParams, purchaseQuery)
	}

	aging, _ := domain.Lookup("ar-aging")
	agingParams, agingQuery, err := resolveParams(aging, map[string]string{
		"as_of":      " 2026-06-30 ",
		"partner_id": "AAAAAAAA-BBBB-CCCC-DDDD-EEEEEEEEEEEE",
	}, now)
	if err != nil {
		t.Fatalf("aging resolveParams error = %v", err)
	}
	if agingParams["as_of"] != "2026-06-30" || agingQuery.AsOf == nil ||
		agingQuery.AsOf.Format("2006-01-02") != "2026-06-30" ||
		agingQuery.PartnerID != wantWarehouse || agingParams["partner_id"] != wantWarehouse {
		t.Fatalf("aging params=%v query=%+v", agingParams, agingQuery)
	}

	transactions, _ := domain.Lookup("inventory-transactions")
	longKeyword := strings.Repeat("中", 100)
	longBizType := strings.Repeat("a", 100)
	transactionParams, transactionQuery, err := resolveParams(transactions, map[string]string{
		"direction": " out ",
		"biz_type":  " " + longBizType + " ",
		"keyword":   longKeyword,
	}, now)
	if err != nil {
		t.Fatalf("transactions resolveParams error = %v", err)
	}
	if transactionQuery.Direction != "out" || transactionParams["direction"] != "out" ||
		transactionQuery.BizType != longBizType || transactionParams["biz_type"] != longBizType ||
		transactionQuery.Keyword != longKeyword || transactionParams["keyword"] != longKeyword {
		t.Fatalf("transactions params=%v query=%+v", transactionParams, transactionQuery)
	}
}

func TestResolveParamsIgnoresUnknownParams(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	summary, _ := domain.Lookup("sales-summary")
	upper := "AAAAAAAA-BBBB-CCCC-DDDD-EEEEEEEEEEEE"
	raw := map[string]string{
		"page":        "2",
		"page_size":   "10",
		"customer_id": " " + upper + " ",
		"supplier_id": "not-a-uuid",
		"extra":       "value",
	}
	params, query, err := resolveParams(summary, raw, now)
	if err != nil {
		t.Fatalf("resolveParams error = %v", err)
	}
	lower := strings.ToLower(upper)
	if params["customer_id"] != lower || query.CustomerID != lower {
		t.Fatalf("customer_id params=%v query=%+v", params, query)
	}
	if _, ok := params["supplier_id"]; ok {
		t.Fatalf("undeclared supplier_id normalized: %v", params)
	}
	if _, ok := params["extra"]; ok {
		t.Fatalf("unknown extra normalized: %v", params)
	}
	if query.SupplierID != "" {
		t.Fatalf("undeclared supplier_id set on query: %+v", query)
	}
	if raw["customer_id"] != " "+upper+" " || raw["extra"] != "value" {
		t.Fatalf("raw input map mutated: %v", raw)
	}
}

func TestResolveParamsUsesUTCDateDefaults(t *testing.T) {
	zone := time.FixedZone("UTC+8", 8*60*60)
	// 2027-01-01 01:30 UTC+8 is 2026-12-31 17:30 UTC.
	now := time.Date(2027, 1, 1, 1, 30, 0, 0, zone)

	summary, _ := domain.Lookup("sales-summary")
	params, _, err := resolveParams(summary, nil, now)
	if err != nil {
		t.Fatalf("summary resolveParams error = %v", err)
	}
	if params["start_date"] != "2026-12-01" || params["end_date"] != "2026-12-31" {
		t.Fatalf("summary UTC defaults = %v", params)
	}

	aging, _ := domain.Lookup("ar-aging")
	agingParams, _, err := resolveParams(aging, nil, now)
	if err != nil {
		t.Fatalf("aging resolveParams error = %v", err)
	}
	if agingParams["as_of"] != "2026-12-31" {
		t.Fatalf("aging UTC default = %v", agingParams)
	}
}

func TestParseOptionalDate(t *testing.T) {
	for _, value := range []string{"", "   "} {
		parsed, err := parseOptionalDate(value)
		if err != nil || parsed != nil {
			t.Fatalf("parseOptionalDate(%q) = %v, %v; want nil, nil", value, parsed, err)
		}
	}
	parsed, err := parseOptionalDate("2026-12-31")
	if err != nil || parsed == nil || parsed.Format("2006-01-02") != "2026-12-31" {
		t.Fatalf("parseOptionalDate valid = %v, %v", parsed, err)
	}
	if _, err := parseOptionalDate("2026-13-01"); err == nil {
		t.Fatal("parseOptionalDate invalid error = nil")
	}
}
