package app

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/fieldperm"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
)

const (
	dashPermSales     = "sales.order.read"
	dashPermPurchase  = "purchase.order.read"
	dashPermInventory = "inventory.balance.read"
	dashPermAlert     = "inventory.alert.read"
	dashPermInvoice   = "finance.invoice.read"
	dashPermPayment   = "finance.payment.read"
)

type fakeDashboardRepo struct {
	calls    int
	filter   scope.Filter
	tenantID string
	query    domain.DashboardQuery
	now      time.Time
	metrics  *domain.DashboardMetrics
	err      error
}

func (f *fakeDashboardRepo) DashboardMetrics(_ context.Context, filter scope.Filter, tenantID string, query domain.DashboardQuery, now time.Time) (*domain.DashboardMetrics, error) {
	f.calls++
	f.filter, f.tenantID, f.query, f.now = filter, tenantID, query, now
	if f.err != nil {
		return nil, f.err
	}
	if f.metrics != nil {
		return f.metrics, nil
	}
	return &domain.DashboardMetrics{}, nil
}

func dashboardFixedNow() time.Time {
	zone := time.FixedZone("UTC+8", 8*60*60)
	return time.Date(2027, 1, 1, 0, 30, 0, 0, zone)
}

func dashboardFixedNowUTC() time.Time {
	return time.Date(2026, 12, 31, 16, 30, 0, 0, time.UTC)
}

func dashboardMetricsFixture() *domain.DashboardMetrics {
	return &domain.DashboardMetrics{
		SalesOrderCount:        3,
		SalesOrderBaseTotal:    "1200.0000",
		PurchaseOrderCount:     2,
		PurchaseOrderBaseTotal: "800.0000",
		InventoryMaterialCount: 12,
		InventoryTotalValue:    "4321.5000",
		AlertOpenCount:         2,
		AROutstanding:          "1234.0000",
		APOutstanding:          "5678.0000",
		ReceiptCount:           4,
		ReceiptsBase:           "900.0000",
		PaymentCount:           2,
		PaymentsBase:           "560.0000",
	}
}

func newDashboardService(repo *fakeDashboardRepo, now time.Time) *DashboardService {
	service := NewDashboardService(repo)
	service.now = func() time.Time { return now }
	return service
}

func dashboardContext(actor auth.Actor, access *fieldperm.Access) context.Context {
	ctx := auth.WithActor(context.Background(), actor)
	if access != nil {
		ctx = fieldperm.WithAccess(ctx, *access)
	}
	return ctx
}

func dashboardAccess(modes ...[3]string) fieldperm.Access {
	policies := make([]fieldperm.Policy, 0, len(modes))
	for _, mode := range modes {
		policies = append(policies, fieldperm.Policy{
			SubjectType: fieldperm.SubjectRole,
			SubjectID:   "r1",
			Resource:    mode[0],
			Field:       mode[1],
			ReadMode:    mode[2],
		})
	}
	return fieldperm.BuildAccess(policies, fieldperm.Subject{UserID: "u1", RoleIDs: []string{"r1"}})
}

func dashboardAccessPtr(modes ...[3]string) *fieldperm.Access {
	access := dashboardAccess(modes...)
	return &access
}

func dashboardStringPtr(v string) *string { return &v }

func assertDashboardStringPtr(t *testing.T, name string, got *string, want string) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s = nil, want %q", name, want)
	}
	if *got != want {
		t.Fatalf("%s = %q, want %q", name, *got, want)
	}
}

func assertDashboardIntPtr(t *testing.T, name string, got *int, want int) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s = nil, want %d", name, want)
	}
	if *got != want {
		t.Fatalf("%s = %d, want %d", name, *got, want)
	}
}

func assertOnlyDashboardSections(t *testing.T, summary *domain.DashboardSummary, allowed ...string) {
	t.Helper()
	set := make(map[string]bool, len(allowed))
	for _, name := range allowed {
		set[name] = true
	}
	if !set["sales_orders"] && summary.SalesOrders != nil {
		t.Errorf("sales_orders = %+v, want nil", summary.SalesOrders)
	}
	if !set["purchase_orders"] && summary.PurchaseOrders != nil {
		t.Errorf("purchase_orders = %+v, want nil", summary.PurchaseOrders)
	}
	if !set["inventory"] && summary.Inventory != nil {
		t.Errorf("inventory = %+v, want nil", summary.Inventory)
	}
	if !set["inventory_alerts"] && summary.InventoryAlerts != nil {
		t.Errorf("inventory_alerts = %+v, want nil", summary.InventoryAlerts)
	}
	if !set["finance"] && summary.Finance != nil {
		t.Errorf("finance = %+v, want nil", summary.Finance)
	}
}

func TestDashboardServiceNoPermissions(t *testing.T) {
	now := dashboardFixedNow()
	repo := &fakeDashboardRepo{metrics: dashboardMetricsFixture()}
	actor := auth.Actor{UserID: "u1", TenantID: "t1"}
	summary, err := newDashboardService(repo, now).Summary(dashboardContext(actor, nil))
	if err != nil {
		t.Fatalf("Summary error = %v", err)
	}
	if repo.calls != 0 {
		t.Fatalf("repo calls = %d, want 0 when actor has no module permissions", repo.calls)
	}
	if summary == nil {
		t.Fatal("summary = nil, want empty summary")
	}
	if summary.GeneratedAt.Location() != time.UTC || !summary.GeneratedAt.Equal(dashboardFixedNowUTC()) {
		t.Fatalf("generated_at = %v, want %v UTC", summary.GeneratedAt, dashboardFixedNowUTC())
	}
	if summary.Month != "2026-12" {
		t.Fatalf("month = %q, want 2026-12", summary.Month)
	}
	assertOnlyDashboardSections(t, summary)

	encoded, err := json.Marshal(summary)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	for _, key := range []string{"sales_orders", "purchase_orders", "inventory", "inventory_alerts", "finance"} {
		if !strings.Contains(string(encoded), `"`+key+`":null`) {
			t.Fatalf("summary JSON = %s, want %s null", encoded, key)
		}
	}
}

func TestDashboardServiceSectionsByModulePermission(t *testing.T) {
	now := dashboardFixedNow()
	nowUTC := dashboardFixedNowUTC()
	wantFilter := scope.Filter{TenantID: "t1", UserID: "u1", DataScope: "self"}

	cases := []struct {
		name  string
		perms []string
		query domain.DashboardQuery
		check func(t *testing.T, summary *domain.DashboardSummary)
	}{
		{
			name:  "sales only",
			perms: []string{dashPermSales},
			query: domain.DashboardQuery{SalesOrders: true},
			check: func(t *testing.T, summary *domain.DashboardSummary) {
				if summary.SalesOrders == nil || summary.SalesOrders.Count != 3 || summary.SalesOrders.BaseTotal != "1200.0000" {
					t.Fatalf("sales_orders = %+v, want count 3 base_total 1200.0000", summary.SalesOrders)
				}
				assertOnlyDashboardSections(t, summary, "sales_orders")
			},
		},
		{
			name:  "purchase only",
			perms: []string{dashPermPurchase},
			query: domain.DashboardQuery{PurchaseOrders: true},
			check: func(t *testing.T, summary *domain.DashboardSummary) {
				if summary.PurchaseOrders == nil || summary.PurchaseOrders.Count != 2 || summary.PurchaseOrders.BaseTotal != "800.0000" {
					t.Fatalf("purchase_orders = %+v, want count 2 base_total 800.0000", summary.PurchaseOrders)
				}
				assertOnlyDashboardSections(t, summary, "purchase_orders")
			},
		},
		{
			name:  "inventory only",
			perms: []string{dashPermInventory},
			query: domain.DashboardQuery{Inventory: true},
			check: func(t *testing.T, summary *domain.DashboardSummary) {
				if summary.Inventory == nil || summary.Inventory.MaterialCount != 12 {
					t.Fatalf("inventory = %+v, want material_count 12", summary.Inventory)
				}
				assertDashboardStringPtr(t, "inventory.total_value", summary.Inventory.TotalValue, "4321.5000")
				assertOnlyDashboardSections(t, summary, "inventory")
			},
		},
		{
			name:  "inventory alerts only",
			perms: []string{dashPermAlert},
			query: domain.DashboardQuery{InventoryAlerts: true},
			check: func(t *testing.T, summary *domain.DashboardSummary) {
				if summary.InventoryAlerts == nil || summary.InventoryAlerts.OpenCount != 2 {
					t.Fatalf("inventory_alerts = %+v, want open_count 2", summary.InventoryAlerts)
				}
				assertOnlyDashboardSections(t, summary, "inventory_alerts")
			},
		},
		{
			name:  "invoice only",
			perms: []string{dashPermInvoice},
			query: domain.DashboardQuery{Invoices: true},
			check: func(t *testing.T, summary *domain.DashboardSummary) {
				if summary.Finance == nil {
					t.Fatal("finance = nil, want invoice fields")
				}
				assertDashboardStringPtr(t, "finance.ar_outstanding", summary.Finance.AROutstanding, "1234.0000")
				assertDashboardStringPtr(t, "finance.ap_outstanding", summary.Finance.APOutstanding, "5678.0000")
				if summary.Finance.ReceiptCount != nil || summary.Finance.ReceiptsBase != nil ||
					summary.Finance.PaymentCount != nil || summary.Finance.PaymentsBase != nil {
					t.Fatalf("finance payment fields = %+v, want nil for invoice-only actor", summary.Finance)
				}
				assertOnlyDashboardSections(t, summary, "finance")
			},
		},
		{
			name:  "payment only",
			perms: []string{dashPermPayment},
			query: domain.DashboardQuery{Payments: true},
			check: func(t *testing.T, summary *domain.DashboardSummary) {
				if summary.Finance == nil {
					t.Fatal("finance = nil, want payment fields")
				}
				if summary.Finance.AROutstanding != nil || summary.Finance.APOutstanding != nil {
					t.Fatalf("finance invoice fields = %+v, want nil for payment-only actor", summary.Finance)
				}
				assertDashboardIntPtr(t, "finance.receipt_count", summary.Finance.ReceiptCount, 4)
				assertDashboardStringPtr(t, "finance.receipts_base", summary.Finance.ReceiptsBase, "900.0000")
				assertDashboardIntPtr(t, "finance.payment_count", summary.Finance.PaymentCount, 2)
				assertDashboardStringPtr(t, "finance.payments_base", summary.Finance.PaymentsBase, "560.0000")
				assertOnlyDashboardSections(t, summary, "finance")
			},
		},
		{
			name:  "both finance modules",
			perms: []string{dashPermInvoice, dashPermPayment},
			query: domain.DashboardQuery{Invoices: true, Payments: true},
			check: func(t *testing.T, summary *domain.DashboardSummary) {
				if summary.Finance == nil {
					t.Fatal("finance = nil, want all finance fields")
				}
				assertDashboardStringPtr(t, "finance.ar_outstanding", summary.Finance.AROutstanding, "1234.0000")
				assertDashboardStringPtr(t, "finance.ap_outstanding", summary.Finance.APOutstanding, "5678.0000")
				assertDashboardIntPtr(t, "finance.receipt_count", summary.Finance.ReceiptCount, 4)
				assertDashboardStringPtr(t, "finance.receipts_base", summary.Finance.ReceiptsBase, "900.0000")
				assertDashboardIntPtr(t, "finance.payment_count", summary.Finance.PaymentCount, 2)
				assertDashboardStringPtr(t, "finance.payments_base", summary.Finance.PaymentsBase, "560.0000")
				assertOnlyDashboardSections(t, summary, "finance")
			},
		},
		{
			name:  "multiple modules",
			perms: []string{dashPermSales, dashPermAlert},
			query: domain.DashboardQuery{SalesOrders: true, InventoryAlerts: true},
			check: func(t *testing.T, summary *domain.DashboardSummary) {
				if summary.SalesOrders == nil || summary.InventoryAlerts == nil {
					t.Fatalf("summary = %+v, want sales_orders and inventory_alerts", summary)
				}
				assertOnlyDashboardSections(t, summary, "sales_orders", "inventory_alerts")
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeDashboardRepo{metrics: dashboardMetricsFixture()}
			actor := auth.Actor{UserID: "u1", TenantID: "t1", Permissions: tc.perms}
			access := fieldperm.AllowAll()
			summary, err := newDashboardService(repo, now).Summary(dashboardContext(actor, &access))
			if err != nil {
				t.Fatalf("Summary error = %v", err)
			}
			if repo.calls != 1 {
				t.Fatalf("repo calls = %d, want 1", repo.calls)
			}
			if repo.query != tc.query {
				t.Fatalf("repo query = %+v, want %+v", repo.query, tc.query)
			}
			if repo.tenantID != "t1" {
				t.Fatalf("repo tenantID = %q, want t1", repo.tenantID)
			}
			if repo.filter != wantFilter {
				t.Fatalf("repo filter = %+v, want %+v", repo.filter, wantFilter)
			}
			if repo.now.Location() != time.UTC || !repo.now.Equal(nowUTC) {
				t.Fatalf("repo now = %v, want %v UTC", repo.now, nowUTC)
			}
			if summary.GeneratedAt.Location() != time.UTC || !summary.GeneratedAt.Equal(nowUTC) {
				t.Fatalf("generated_at = %v, want %v UTC", summary.GeneratedAt, nowUTC)
			}
			if summary.Month != "2026-12" {
				t.Fatalf("month = %q, want 2026-12", summary.Month)
			}
			tc.check(t, summary)
		})
	}
}

func TestDashboardServiceInventoryTotalValueFieldModes(t *testing.T) {
	now := dashboardFixedNow()
	actor := auth.Actor{UserID: "u1", TenantID: "t1", Permissions: []string{dashPermInventory}}
	cases := []struct {
		name      string
		access    *fieldperm.Access
		wantValue *string
	}{
		{
			name:      "allow",
			access:    dashboardAccessPtr([3]string{"inventory.balance", "avg_cost", fieldperm.ReadAllow}),
			wantValue: dashboardStringPtr("4321.5000"),
		},
		{
			name:      "mask",
			access:    dashboardAccessPtr([3]string{"inventory.balance", "avg_cost", fieldperm.ReadMask}),
			wantValue: dashboardStringPtr(fieldperm.MaskedValue),
		},
		{
			name:      "explicit deny",
			access:    dashboardAccessPtr([3]string{"inventory.balance", "avg_cost", fieldperm.ReadDeny}),
			wantValue: nil,
		},
		{
			name:      "no policy defaults to deny",
			access:    dashboardAccessPtr(),
			wantValue: nil,
		},
		{
			name:      "missing field access context defaults to deny",
			access:    nil,
			wantValue: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeDashboardRepo{metrics: dashboardMetricsFixture()}
			summary, err := newDashboardService(repo, now).Summary(dashboardContext(actor, tc.access))
			if err != nil {
				t.Fatalf("Summary error = %v", err)
			}
			if summary.Inventory == nil {
				t.Fatal("inventory = nil, want metric")
			}
			if summary.Inventory.MaterialCount != 12 {
				t.Fatalf("inventory.material_count = %d, want 12", summary.Inventory.MaterialCount)
			}
			if (summary.Inventory.TotalValue == nil) != (tc.wantValue == nil) {
				t.Fatalf("inventory.total_value = %v, want %v", summary.Inventory.TotalValue, tc.wantValue)
			}
			if tc.wantValue != nil && *summary.Inventory.TotalValue != *tc.wantValue {
				t.Fatalf("inventory.total_value = %q, want %q", *summary.Inventory.TotalValue, *tc.wantValue)
			}
			encoded, err := json.Marshal(summary.Inventory)
			if err != nil {
				t.Fatalf("json.Marshal(inventory): %v", err)
			}
			if tc.wantValue == nil {
				if strings.Contains(string(encoded), "total_value") {
					t.Fatalf("inventory JSON = %s, want total_value omitted", encoded)
				}
			} else if !strings.Contains(string(encoded), `"total_value":"`+*tc.wantValue+`"`) {
				t.Fatalf("inventory JSON = %s, want total_value %q", encoded, *tc.wantValue)
			}
			assertOnlyDashboardSections(t, summary, "inventory")
		})
	}
}

func TestDashboardServiceInvoiceAmountFieldModes(t *testing.T) {
	now := dashboardFixedNow()
	actor := auth.Actor{UserID: "u1", TenantID: "t1", Permissions: []string{dashPermInvoice}}
	cases := []struct {
		name         string
		access       *fieldperm.Access
		wantAR       *string
		wantAP       *string
		wantInObject bool
	}{
		{
			name:         "allow",
			access:       dashboardAccessPtr([3]string{"finance.invoice", "total_amount", fieldperm.ReadAllow}),
			wantAR:       dashboardStringPtr("1234.0000"),
			wantAP:       dashboardStringPtr("5678.0000"),
			wantInObject: true,
		},
		{
			name:         "mask",
			access:       dashboardAccessPtr([3]string{"finance.invoice", "total_amount", fieldperm.ReadMask}),
			wantAR:       dashboardStringPtr(fieldperm.MaskedValue),
			wantAP:       dashboardStringPtr(fieldperm.MaskedValue),
			wantInObject: true,
		},
		{
			name:   "explicit deny",
			access: dashboardAccessPtr([3]string{"finance.invoice", "total_amount", fieldperm.ReadDeny}),
		},
		{
			name:   "no policy defaults to deny",
			access: dashboardAccessPtr(),
		},
		{
			name:   "missing field access context defaults to deny",
			access: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeDashboardRepo{metrics: dashboardMetricsFixture()}
			summary, err := newDashboardService(repo, now).Summary(dashboardContext(actor, tc.access))
			if err != nil {
				t.Fatalf("Summary error = %v", err)
			}
			if summary.Finance == nil {
				t.Fatal("finance = nil, want non-nil object for invoice reader")
			}
			finance := summary.Finance
			if (finance.AROutstanding == nil) != (tc.wantAR == nil) {
				t.Fatalf("finance.ar_outstanding = %v, want %v", finance.AROutstanding, tc.wantAR)
			}
			if (finance.APOutstanding == nil) != (tc.wantAP == nil) {
				t.Fatalf("finance.ap_outstanding = %v, want %v", finance.APOutstanding, tc.wantAP)
			}
			if tc.wantAR != nil && *finance.AROutstanding != *tc.wantAR {
				t.Fatalf("finance.ar_outstanding = %q, want %q", *finance.AROutstanding, *tc.wantAR)
			}
			if tc.wantAP != nil && *finance.APOutstanding != *tc.wantAP {
				t.Fatalf("finance.ap_outstanding = %q, want %q", *finance.APOutstanding, *tc.wantAP)
			}
			if finance.ReceiptCount != nil || finance.ReceiptsBase != nil ||
				finance.PaymentCount != nil || finance.PaymentsBase != nil {
				t.Fatalf("finance payment fields = %+v, want nil for invoice-only actor", finance)
			}
			encoded, err := json.Marshal(finance)
			if err != nil {
				t.Fatalf("json.Marshal(finance): %v", err)
			}
			if !tc.wantInObject {
				if string(encoded) != "{}" {
					t.Fatalf("finance JSON = %s, want empty object when invoice amounts denied", encoded)
				}
			} else {
				for _, fragment := range []string{
					`"ar_outstanding":"` + *tc.wantAR + `"`,
					`"ap_outstanding":"` + *tc.wantAP + `"`,
				} {
					if !strings.Contains(string(encoded), fragment) {
						t.Fatalf("finance JSON = %s, want %s", encoded, fragment)
					}
				}
			}
			assertOnlyDashboardSections(t, summary, "finance")
		})
	}
}

func TestDashboardServicePaymentAmountFieldModes(t *testing.T) {
	now := dashboardFixedNow()
	actor := auth.Actor{UserID: "u1", TenantID: "t1", Permissions: []string{dashPermPayment}}
	cases := []struct {
		name         string
		access       *fieldperm.Access
		wantReceipts *string
		wantPayments *string
		wantInObject bool
	}{
		{
			name:         "allow",
			access:       dashboardAccessPtr([3]string{"finance.payment", "amount", fieldperm.ReadAllow}),
			wantReceipts: dashboardStringPtr("900.0000"),
			wantPayments: dashboardStringPtr("560.0000"),
			wantInObject: true,
		},
		{
			name:         "mask",
			access:       dashboardAccessPtr([3]string{"finance.payment", "amount", fieldperm.ReadMask}),
			wantReceipts: dashboardStringPtr(fieldperm.MaskedValue),
			wantPayments: dashboardStringPtr(fieldperm.MaskedValue),
			wantInObject: true,
		},
		{
			name:   "explicit deny",
			access: dashboardAccessPtr([3]string{"finance.payment", "amount", fieldperm.ReadDeny}),
		},
		{
			name:   "no policy defaults to deny",
			access: dashboardAccessPtr(),
		},
		{
			name:   "missing field access context defaults to deny",
			access: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeDashboardRepo{metrics: dashboardMetricsFixture()}
			summary, err := newDashboardService(repo, now).Summary(dashboardContext(actor, tc.access))
			if err != nil {
				t.Fatalf("Summary error = %v", err)
			}
			if summary.Finance == nil {
				t.Fatal("finance = nil, want non-nil object for payment reader")
			}
			finance := summary.Finance
			if finance.AROutstanding != nil || finance.APOutstanding != nil {
				t.Fatalf("finance invoice fields = %+v, want nil for payment-only actor", finance)
			}
			assertDashboardIntPtr(t, "finance.receipt_count", finance.ReceiptCount, 4)
			assertDashboardIntPtr(t, "finance.payment_count", finance.PaymentCount, 2)
			if (finance.ReceiptsBase == nil) != (tc.wantReceipts == nil) {
				t.Fatalf("finance.receipts_base = %v, want %v", finance.ReceiptsBase, tc.wantReceipts)
			}
			if (finance.PaymentsBase == nil) != (tc.wantPayments == nil) {
				t.Fatalf("finance.payments_base = %v, want %v", finance.PaymentsBase, tc.wantPayments)
			}
			if tc.wantReceipts != nil && *finance.ReceiptsBase != *tc.wantReceipts {
				t.Fatalf("finance.receipts_base = %q, want %q", *finance.ReceiptsBase, *tc.wantReceipts)
			}
			if tc.wantPayments != nil && *finance.PaymentsBase != *tc.wantPayments {
				t.Fatalf("finance.payments_base = %q, want %q", *finance.PaymentsBase, *tc.wantPayments)
			}
			encoded, err := json.Marshal(finance)
			if err != nil {
				t.Fatalf("json.Marshal(finance): %v", err)
			}
			for _, fragment := range []string{`"receipt_count":4`, `"payment_count":2`} {
				if !strings.Contains(string(encoded), fragment) {
					t.Fatalf("finance JSON = %s, want %s unaffected by field access", encoded, fragment)
				}
			}
			if !tc.wantInObject {
				if strings.Contains(string(encoded), "receipts_base") || strings.Contains(string(encoded), "payments_base") {
					t.Fatalf("finance JSON = %s, want payment amounts omitted", encoded)
				}
			} else {
				for _, fragment := range []string{
					`"receipts_base":"` + *tc.wantReceipts + `"`,
					`"payments_base":"` + *tc.wantPayments + `"`,
				} {
					if !strings.Contains(string(encoded), fragment) {
						t.Fatalf("finance JSON = %s, want %s", encoded, fragment)
					}
				}
			}
			assertOnlyDashboardSections(t, summary, "finance")
		})
	}
}

func TestDashboardServicePaymentZeroCountsAlwaysSerialized(t *testing.T) {
	now := dashboardFixedNow()
	actor := auth.Actor{UserID: "u1", TenantID: "t1", Permissions: []string{dashPermPayment}}
	cases := []struct {
		name       string
		access     *fieldperm.Access
		wantAmount bool
	}{
		{
			name:       "allow",
			access:     dashboardAccessPtr([3]string{"finance.payment", "amount", fieldperm.ReadAllow}),
			wantAmount: true,
		},
		{
			name:       "deny",
			access:     nil,
			wantAmount: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			metrics := dashboardMetricsFixture()
			metrics.ReceiptCount = 0
			metrics.PaymentCount = 0
			metrics.ReceiptsBase = "0.0000"
			metrics.PaymentsBase = "0.0000"
			repo := &fakeDashboardRepo{metrics: metrics}
			summary, err := newDashboardService(repo, now).Summary(dashboardContext(actor, tc.access))
			if err != nil {
				t.Fatalf("Summary error = %v", err)
			}
			if summary.Finance == nil {
				t.Fatal("finance = nil, want counts object")
			}
			encoded, err := json.Marshal(summary)
			if err != nil {
				t.Fatalf("json.Marshal(summary): %v", err)
			}
			text := string(encoded)
			for _, fragment := range []string{`"receipt_count":0`, `"payment_count":0`} {
				if !strings.Contains(text, fragment) {
					t.Fatalf("summary JSON = %s, want %s even when zero", text, fragment)
				}
			}
			if tc.wantAmount {
				for _, fragment := range []string{`"receipts_base":"0.0000"`, `"payments_base":"0.0000"`} {
					if !strings.Contains(text, fragment) {
						t.Fatalf("summary JSON = %s, want %s", text, fragment)
					}
				}
			} else {
				if strings.Contains(text, "receipts_base") || strings.Contains(text, "payments_base") {
					t.Fatalf("summary JSON = %s, want payment amounts omitted", text)
				}
			}
		})
	}
}

func TestDashboardServiceBothFinanceModulesFieldModes(t *testing.T) {
	now := dashboardFixedNow()
	actor := auth.Actor{
		UserID: "u1", TenantID: "t1",
		Permissions: []string{dashPermInvoice, dashPermPayment},
	}
	cases := []struct {
		name         string
		access       *fieldperm.Access
		wantAR       *string
		wantAP       *string
		wantReceipts *string
		wantPayments *string
	}{
		{
			name: "invoice allow payment mask",
			access: dashboardAccessPtr(
				[3]string{"finance.invoice", "total_amount", fieldperm.ReadAllow},
				[3]string{"finance.payment", "amount", fieldperm.ReadMask},
			),
			wantAR:       dashboardStringPtr("1234.0000"),
			wantAP:       dashboardStringPtr("5678.0000"),
			wantReceipts: dashboardStringPtr(fieldperm.MaskedValue),
			wantPayments: dashboardStringPtr(fieldperm.MaskedValue),
		},
		{
			name: "invoice mask payment allow",
			access: dashboardAccessPtr(
				[3]string{"finance.invoice", "total_amount", fieldperm.ReadMask},
				[3]string{"finance.payment", "amount", fieldperm.ReadAllow},
			),
			wantAR:       dashboardStringPtr(fieldperm.MaskedValue),
			wantAP:       dashboardStringPtr(fieldperm.MaskedValue),
			wantReceipts: dashboardStringPtr("900.0000"),
			wantPayments: dashboardStringPtr("560.0000"),
		},
		{
			name: "both denied keeps counts",
			access: dashboardAccessPtr(
				[3]string{"finance.invoice", "total_amount", fieldperm.ReadDeny},
				[3]string{"finance.payment", "amount", fieldperm.ReadDeny},
			),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeDashboardRepo{metrics: dashboardMetricsFixture()}
			summary, err := newDashboardService(repo, now).Summary(dashboardContext(actor, tc.access))
			if err != nil {
				t.Fatalf("Summary error = %v", err)
			}
			if summary.Finance == nil {
				t.Fatal("finance = nil, want object")
			}
			finance := summary.Finance
			if (finance.AROutstanding == nil) != (tc.wantAR == nil) || (finance.APOutstanding == nil) != (tc.wantAP == nil) {
				t.Fatalf("finance invoice fields = %+v, want AR=%v AP=%v", finance, tc.wantAR, tc.wantAP)
			}
			if tc.wantAR != nil && (*finance.AROutstanding != *tc.wantAR || *finance.APOutstanding != *tc.wantAP) {
				t.Fatalf("finance AR/AP = %q/%q, want %q/%q", *finance.AROutstanding, *finance.APOutstanding, *tc.wantAR, *tc.wantAP)
			}
			if (finance.ReceiptsBase == nil) != (tc.wantReceipts == nil) || (finance.PaymentsBase == nil) != (tc.wantPayments == nil) {
				t.Fatalf("finance payment amounts = %+v, want receipts=%v payments=%v", finance, tc.wantReceipts, tc.wantPayments)
			}
			if tc.wantReceipts != nil && (*finance.ReceiptsBase != *tc.wantReceipts || *finance.PaymentsBase != *tc.wantPayments) {
				t.Fatalf("finance receipts/payments = %q/%q, want %q/%q", *finance.ReceiptsBase, *finance.PaymentsBase, *tc.wantReceipts, *tc.wantPayments)
			}
			assertDashboardIntPtr(t, "finance.receipt_count", finance.ReceiptCount, 4)
			assertDashboardIntPtr(t, "finance.payment_count", finance.PaymentCount, 2)
		})
	}
}

func TestDashboardServiceJSONShape(t *testing.T) {
	now := dashboardFixedNow()
	access := dashboardAccess(
		[3]string{"inventory.balance", "avg_cost", fieldperm.ReadMask},
		[3]string{"finance.invoice", "total_amount", fieldperm.ReadDeny},
		[3]string{"finance.payment", "amount", fieldperm.ReadMask},
	)
	actor := auth.Actor{
		UserID: "u1", TenantID: "t1",
		Permissions: []string{dashPermSales, dashPermPurchase, dashPermInventory, dashPermAlert, dashPermInvoice, dashPermPayment},
	}
	repo := &fakeDashboardRepo{metrics: dashboardMetricsFixture()}
	summary, err := newDashboardService(repo, now).Summary(dashboardContext(actor, &access))
	if err != nil {
		t.Fatalf("Summary error = %v", err)
	}
	raw, err := json.Marshal(summary)
	if err != nil {
		t.Fatalf("json.Marshal(summary): %v", err)
	}
	text := string(raw)
	if !strings.Contains(text, `"generated_at":"2026-12-31T16:30:00Z"`) {
		t.Fatalf("summary JSON = %s, want UTC RFC3339 generated_at", text)
	}
	if !strings.Contains(text, `"month":"2026-12"`) {
		t.Fatalf("summary JSON = %s, want month 2026-12", text)
	}
	for _, key := range []string{"ar_outstanding", "ap_outstanding"} {
		if strings.Contains(text, key) {
			t.Fatalf("summary JSON = %s, denied key %q must be omitted", text, key)
		}
	}
	for _, leaked := range []string{"4321.5000", "1234.0000", "5678.0000", "900.0000", "560.0000"} {
		if strings.Contains(text, leaked) {
			t.Fatalf("summary JSON = %s, protected amount %q leaked", text, leaked)
		}
	}

	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	wantTopKeys := []string{"generated_at", "month", "sales_orders", "purchase_orders", "inventory", "inventory_alerts", "finance"}
	if len(decoded) != len(wantTopKeys) {
		t.Fatalf("top-level keys = %v, want %v", decoded, wantTopKeys)
	}
	for _, key := range wantTopKeys {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("top-level key %q missing in %v", key, decoded)
		}
	}

	inventory, ok := decoded["inventory"].(map[string]any)
	if !ok {
		t.Fatalf("inventory = %T, want object", decoded["inventory"])
	}
	if inventory["material_count"] != float64(12) || inventory["total_value"] != fieldperm.MaskedValue {
		t.Fatalf("inventory = %v, want material_count 12 and masked total_value", inventory)
	}

	finance, ok := decoded["finance"].(map[string]any)
	if !ok {
		t.Fatalf("finance = %T, want object", decoded["finance"])
	}
	wantFinanceKeys := map[string]any{
		"receipt_count": float64(4),
		"receipts_base": fieldperm.MaskedValue,
		"payment_count": float64(2),
		"payments_base": fieldperm.MaskedValue,
	}
	if !reflect.DeepEqual(finance, wantFinanceKeys) {
		t.Fatalf("finance = %v, want %v", finance, wantFinanceKeys)
	}

	sales, ok := decoded["sales_orders"].(map[string]any)
	if !ok || sales["count"] != float64(3) || sales["base_total"] != "1200.0000" {
		t.Fatalf("sales_orders = %v", decoded["sales_orders"])
	}
	purchase, ok := decoded["purchase_orders"].(map[string]any)
	if !ok || purchase["count"] != float64(2) || purchase["base_total"] != "800.0000" {
		t.Fatalf("purchase_orders = %v", decoded["purchase_orders"])
	}
	alerts, ok := decoded["inventory_alerts"].(map[string]any)
	if !ok || alerts["open_count"] != float64(2) {
		t.Fatalf("inventory_alerts = %v", decoded["inventory_alerts"])
	}
}

func TestDashboardServiceRequiresActor(t *testing.T) {
	now := dashboardFixedNow()
	cases := []struct {
		name string
		ctx  context.Context
	}{
		{"no actor", context.Background()},
		{"empty actor", auth.WithActor(context.Background(), auth.Actor{})},
		{"missing user", auth.WithActor(context.Background(), auth.Actor{TenantID: "t1"})},
		{"missing tenant", auth.WithActor(context.Background(), auth.Actor{UserID: "u1"})},
		{"blank tenant", auth.WithActor(context.Background(), auth.Actor{UserID: "u1", TenantID: "   "})},
		{"blank user", auth.WithActor(context.Background(), auth.Actor{UserID: " ", TenantID: "t1"})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeDashboardRepo{metrics: dashboardMetricsFixture()}
			summary, err := newDashboardService(repo, now).Summary(tc.ctx)
			if !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("Summary error = %v, want ErrInvalidInput", err)
			}
			if summary != nil {
				t.Fatalf("summary = %+v, want nil", summary)
			}
			if repo.calls != 0 {
				t.Fatalf("repo calls = %d, want 0", repo.calls)
			}
		})
	}
}

func TestDashboardServicePropagatesRepositoryError(t *testing.T) {
	boom := errors.New("database unavailable")
	repo := &fakeDashboardRepo{err: boom}
	actor := auth.Actor{UserID: "u1", TenantID: "t1", Permissions: []string{dashPermSales}}
	summary, err := newDashboardService(repo, dashboardFixedNow()).Summary(dashboardContext(actor, nil))
	if summary != nil {
		t.Fatalf("summary = %+v, want nil on repository error", summary)
	}
	if !errors.Is(err, boom) {
		t.Fatalf("Summary error = %v, want wrapped repository error", err)
	}
	if !strings.Contains(err.Error(), "dashboard") {
		t.Fatalf("Summary error = %q, want dashboard context", err.Error())
	}
	if repo.calls != 1 {
		t.Fatalf("repo calls = %d, want 1", repo.calls)
	}
}

func TestDashboardServiceSuperAdminUsesAllPermissionsAndScope(t *testing.T) {
	now := dashboardFixedNow()
	nowUTC := dashboardFixedNowUTC()
	actor := auth.Actor{
		UserID: "root", TenantID: "t2", OrgID: "org-1", OrgPath: "/root/org-1",
		CompanyPath: "/root", DataScope: "all", IsSuperAdmin: true,
	}
	access := fieldperm.AllowAll()
	repo := &fakeDashboardRepo{metrics: dashboardMetricsFixture()}
	summary, err := newDashboardService(repo, now).Summary(dashboardContext(actor, &access))
	if err != nil {
		t.Fatalf("Summary error = %v", err)
	}
	wantQuery := domain.DashboardQuery{
		SalesOrders: true, PurchaseOrders: true, Inventory: true,
		InventoryAlerts: true, Invoices: true, Payments: true,
	}
	if repo.calls != 1 || repo.query != wantQuery {
		t.Fatalf("repo calls=%d query=%+v, want 1/%+v", repo.calls, repo.query, wantQuery)
	}
	if repo.tenantID != "t2" {
		t.Fatalf("repo tenantID = %q, want t2", repo.tenantID)
	}
	wantFilter := scope.Filter{
		TenantID: "t2", OrgID: "org-1", DataScope: "all",
		UserID: "root", OrgPath: "/root/org-1", CompanyPath: "/root",
	}
	if repo.filter != wantFilter {
		t.Fatalf("repo filter = %+v, want %+v", repo.filter, wantFilter)
	}
	if repo.now.Location() != time.UTC || !repo.now.Equal(nowUTC) {
		t.Fatalf("repo now = %v, want %v UTC", repo.now, nowUTC)
	}
	if summary.GeneratedAt.Location() != time.UTC || !summary.GeneratedAt.Equal(nowUTC) {
		t.Fatalf("generated_at = %v, want %v UTC", summary.GeneratedAt, nowUTC)
	}
	if summary.Month != "2026-12" {
		t.Fatalf("month = %q, want 2026-12", summary.Month)
	}
	if summary.SalesOrders == nil || summary.PurchaseOrders == nil || summary.Inventory == nil ||
		summary.InventoryAlerts == nil || summary.Finance == nil {
		t.Fatalf("summary sections = %+v, want all non-nil for superadmin", summary)
	}
	if summary.Inventory.TotalValue == nil || *summary.Inventory.TotalValue != "4321.5000" {
		t.Fatalf("inventory.total_value = %v, want 4321.5000", summary.Inventory.TotalValue)
	}
	assertDashboardStringPtr(t, "finance.ar_outstanding", summary.Finance.AROutstanding, "1234.0000")
	assertDashboardStringPtr(t, "finance.ap_outstanding", summary.Finance.APOutstanding, "5678.0000")
	assertDashboardStringPtr(t, "finance.receipts_base", summary.Finance.ReceiptsBase, "900.0000")
	assertDashboardStringPtr(t, "finance.payments_base", summary.Finance.PaymentsBase, "560.0000")
	assertDashboardIntPtr(t, "finance.receipt_count", summary.Finance.ReceiptCount, 4)
	assertDashboardIntPtr(t, "finance.payment_count", summary.Finance.PaymentCount, 2)
}

func TestDashboardServiceSuperAdminRespectsFieldAccessContext(t *testing.T) {
	actor := auth.Actor{UserID: "root", TenantID: "t2", IsSuperAdmin: true}
	access := dashboardAccessPtr()
	repo := &fakeDashboardRepo{metrics: dashboardMetricsFixture()}
	summary, err := newDashboardService(repo, dashboardFixedNow()).Summary(dashboardContext(actor, access))
	if err != nil {
		t.Fatalf("Summary error = %v", err)
	}
	if summary.Inventory == nil || summary.Inventory.TotalValue != nil {
		t.Fatalf("inventory = %+v, want total_value omitted when field access context denies", summary.Inventory)
	}
	if summary.Finance == nil || summary.Finance.AROutstanding != nil || summary.Finance.APOutstanding != nil ||
		summary.Finance.ReceiptsBase != nil || summary.Finance.PaymentsBase != nil {
		t.Fatalf("finance = %+v, want amounts omitted when field access context denies", summary.Finance)
	}
	assertDashboardIntPtr(t, "finance.receipt_count", summary.Finance.ReceiptCount, 4)
	assertDashboardIntPtr(t, "finance.payment_count", summary.Finance.PaymentCount, 2)
}
