package app

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
)

func TestValidateStoredParams(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	summary, ok := domain.Lookup("sales-summary")
	if !ok {
		t.Fatal("sales-summary missing from catalog")
	}
	detail, _ := domain.Lookup("sales-detail")
	purchaseDetail, _ := domain.Lookup("purchase-detail")
	aging, _ := domain.Lookup("ar-aging")
	transactions, _ := domain.Lookup("inventory-transactions")
	upper := "AAAAAAAA-BBBB-CCCC-DDDD-EEEEEEEEEEEE"
	lower := strings.ToLower(upper)

	t.Run("nil and empty inputs return non-nil empty map", func(t *testing.T) {
		for _, raw := range []map[string]string{nil, {}} {
			got, err := validateStoredParams(summary, raw, now)
			if err != nil {
				t.Fatalf("validateStoredParams(%v) error = %v", raw, err)
			}
			if got == nil || len(got) != 0 {
				t.Fatalf("validateStoredParams(%v) = %#v, want non-nil empty map", raw, got)
			}
		}
	})

	t.Run("whitespace-only declared values are omitted", func(t *testing.T) {
		raw := map[string]string{
			"start_date":   "   ",
			"end_date":     "\t",
			"customer_id":  " ",
			"warehouse_id": " ",
			"material_id":  "\n",
			"doc_type":     "   ",
			"keyword":      " ",
		}
		got, err := validateStoredParams(detail, raw, now)
		if err != nil {
			t.Fatalf("validateStoredParams error = %v", err)
		}
		if got == nil || len(got) != 0 {
			t.Fatalf("validateStoredParams = %#v, want non-nil empty map", got)
		}
	})

	t.Run("normalizes supplied values and drops empty ones", func(t *testing.T) {
		raw := map[string]string{
			"start_date":   " 2026-01-02 ",
			"end_date":     "2026-01-31",
			"customer_id":  " " + upper + " ",
			"warehouse_id": "   ",
			"material_id":  "",
			"doc_type":     " shipment ",
			"keyword":      "  SO-1  ",
		}
		got, err := validateStoredParams(detail, raw, now)
		if err != nil {
			t.Fatalf("validateStoredParams error = %v", err)
		}
		want := map[string]string{
			"start_date":  "2026-01-02",
			"end_date":    "2026-01-31",
			"customer_id": lower,
			"doc_type":    "shipment",
			"keyword":     "SO-1",
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("validateStoredParams = %v, want %v", got, want)
		}
		if raw["keyword"] != "  SO-1  " || raw["customer_id"] != " "+upper+" " {
			t.Fatalf("raw input map mutated: %v", raw)
		}
	})

	t.Run("summary defaults are not persisted", func(t *testing.T) {
		got, err := validateStoredParams(summary, map[string]string{"customer_id": " " + upper + " "}, now)
		if err != nil {
			t.Fatalf("validateStoredParams error = %v", err)
		}
		want := map[string]string{"customer_id": lower}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("validateStoredParams = %v, want %v", got, want)
		}
	})

	t.Run("as_of default is not persisted", func(t *testing.T) {
		got, err := validateStoredParams(aging, nil, now)
		if err != nil || got == nil || len(got) != 0 {
			t.Fatalf("aging nil params = %#v, err=%v; want non-nil empty map", got, err)
		}
		got, err = validateStoredParams(aging, map[string]string{"partner_id": " " + upper + " "}, now)
		if err != nil {
			t.Fatalf("aging partner params error = %v", err)
		}
		want := map[string]string{"partner_id": lower}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("aging partner params = %v, want %v", got, want)
		}
		got, err = validateStoredParams(aging, map[string]string{"as_of": " 2026-06-30 ", "partner_id": upper}, now)
		if err != nil {
			t.Fatalf("aging explicit as_of error = %v", err)
		}
		want = map[string]string{"as_of": "2026-06-30", "partner_id": lower}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("aging explicit as_of = %v, want %v", got, want)
		}
	})

	t.Run("non-summary reports allow partial explicit date ranges", func(t *testing.T) {
		cases := []struct {
			name string
			def  domain.ReportDefinition
			raw  map[string]string
			want map[string]string
		}{
			{"detail start only", detail, map[string]string{"start_date": " 2026-12-05 "}, map[string]string{"start_date": "2026-12-05"}},
			{"detail end only", detail, map[string]string{"end_date": "2026-12-10"}, map[string]string{"end_date": "2026-12-10"}},
			{"detail both", detail, map[string]string{"start_date": "2026-12-05", "end_date": "2026-12-10"}, map[string]string{"start_date": "2026-12-05", "end_date": "2026-12-10"}},
			{"transactions start only", transactions, map[string]string{"start_date": "2026-12-05"}, map[string]string{"start_date": "2026-12-05"}},
			{"transactions end only", transactions, map[string]string{"end_date": "2026-12-10"}, map[string]string{"end_date": "2026-12-10"}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got, err := validateStoredParams(tc.def, tc.raw, now)
				if err != nil {
					t.Fatalf("validateStoredParams error = %v", err)
				}
				if !reflect.DeepEqual(got, tc.want) {
					t.Fatalf("validateStoredParams = %v, want %v", got, tc.want)
				}
			})
		}
	})

	t.Run("rolling summary reports require both date bounds", func(t *testing.T) {
		for _, key := range []string{"sales-summary", "sales-gross-profit", "purchase-summary"} {
			def, ok := domain.Lookup(key)
			if !ok {
				t.Fatalf("report %q missing from catalog", key)
			}
			t.Run(key, func(t *testing.T) {
				rejected := []struct {
					name string
					raw  map[string]string
				}{
					{"start only", map[string]string{"start_date": " 2026-12-05 "}},
					{"end only", map[string]string{"end_date": "2026-12-10"}},
					{"start with blank end", map[string]string{"start_date": "2026-12-05", "end_date": "   "}},
					{"end with blank start", map[string]string{"start_date": "", "end_date": "2026-12-10"}},
				}
				for _, tc := range rejected {
					t.Run(tc.name, func(t *testing.T) {
						got, err := validateStoredParams(def, tc.raw, now)
						if !errors.Is(err, domain.ErrInvalidInput) {
							t.Fatalf("validateStoredParams error = %v, want ErrInvalidInput", err)
						}
						for _, want := range []string{"start_date", "end_date"} {
							if !strings.Contains(err.Error(), want) {
								t.Fatalf("validateStoredParams error = %q, want mention of %q", err.Error(), want)
							}
						}
						if got != nil {
							t.Fatalf("validateStoredParams result = %v, want nil on error", got)
						}
					})
				}

				t.Run("both accepted", func(t *testing.T) {
					got, err := validateStoredParams(def, map[string]string{"start_date": " 2026-12-05 ", "end_date": "2026-12-10"}, now)
					if err != nil {
						t.Fatalf("validateStoredParams error = %v", err)
					}
					want := map[string]string{"start_date": "2026-12-05", "end_date": "2026-12-10"}
					if !reflect.DeepEqual(got, want) {
						t.Fatalf("validateStoredParams = %v, want %v", got, want)
					}
				})

				t.Run("none accepted", func(t *testing.T) {
					for _, raw := range []map[string]string{nil, {}, {"start_date": "  ", "end_date": "\t"}} {
						got, err := validateStoredParams(def, raw, now)
						if err != nil {
							t.Fatalf("validateStoredParams(%v) error = %v", raw, err)
						}
						if got == nil || len(got) != 0 {
							t.Fatalf("validateStoredParams(%v) = %#v, want non-nil empty map", raw, got)
						}
					}
				})
			})
		}
	})

	t.Run("keyword max length boundary after trimming", func(t *testing.T) {
		keyword := strings.Repeat("中", 100)
		got, err := validateStoredParams(detail, map[string]string{"keyword": " " + keyword + " "}, now)
		if err != nil {
			t.Fatalf("validateStoredParams max keyword error = %v", err)
		}
		want := map[string]string{"keyword": keyword}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("validateStoredParams max keyword = %v, want %v", got, want)
		}
	})

	errorCases := []struct {
		name string
		def  domain.ReportDefinition
		raw  map[string]string
		want string
	}{
		{"unknown key", summary, map[string]string{"unknown": "x"}, "unknown"},
		{"unknown key with empty value", summary, map[string]string{"unknown": " "}, "unknown"},
		{"case sensitive key", summary, map[string]string{"Customer_ID": upper}, "Customer_ID"},
		{"page rejected", summary, map[string]string{"page": "1"}, "page"},
		{"page_size rejected", summary, map[string]string{"page_size": "20"}, "page_size"},
		{"page_size zero rejected", summary, map[string]string{"page_size": "0"}, "page_size"},
		{"invalid uuid", summary, map[string]string{"customer_id": "not-a-uuid"}, "customer_id"},
		{"invalid start date", summary, map[string]string{"start_date": "2026/12/31", "end_date": "2026-12-31"}, "start_date"},
		{"invalid end date", summary, map[string]string{"start_date": "2026-12-01", "end_date": "2026-02-30"}, "end_date"},
		{"reversed dates", summary, map[string]string{"start_date": "2026-12-31", "end_date": "2026-12-01"}, "start_date"},
		{"invalid enum", detail, map[string]string{"doc_type": "receipt"}, "doc_type"},
		{"invalid direction", transactions, map[string]string{"direction": "sideways"}, "direction"},
		{"overlong keyword", detail, map[string]string{"keyword": strings.Repeat("中", 101)}, "keyword"},
		{"overlong biz_type", transactions, map[string]string{"biz_type": strings.Repeat("a", 101)}, "biz_type"},
		{"invalid as_of", aging, map[string]string{"as_of": "not-a-date"}, "as_of"},
		{"purchase detail wrong enum", purchaseDetail, map[string]string{"doc_type": "shipment"}, "doc_type"},
	}
	for _, tc := range errorCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := validateStoredParams(tc.def, tc.raw, now)
			if err == nil {
				t.Fatal("validateStoredParams error = nil, want ErrInvalidInput")
			}
			if !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("validateStoredParams error = %v, want wrapping ErrInvalidInput", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("validateStoredParams error = %q, want mention of %q", err.Error(), tc.want)
			}
		})
	}
}
