package fieldperm

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestCatalogAndRouteMapping(t *testing.T) {
	items := Catalog()
	expected := []string{
		"masterdata.partner.phone", "masterdata.partner.email", "masterdata.partner.tax_no",
		"masterdata.material.barcode",
		"finance.invoice.net_amount", "finance.invoice.tax_amount", "finance.invoice.total_amount",
		"finance.invoice.vat_invoice_no", "finance.invoice.buyer_tax_no", "finance.invoice.seller_tax_no",
		"finance.payment.amount", "finance.payment.reference",
		"inventory.balance.avg_cost",
		"inventory.transaction.unit_cost", "inventory.transaction.amount",
		"inventory.cost_adjustment.total_amount",
		"system.user.email",
	}
	if len(items) != len(expected) {
		t.Fatalf("catalog size = %d, want %d", len(items), len(expected))
	}
	for i, key := range expected {
		got := items[i].Resource + "." + items[i].Field
		if got != key {
			t.Fatalf("catalog[%d] = %q, want %q", i, got, key)
		}
		if items[i].DefaultReadMode != ReadDeny || items[i].DefaultWriteAllowed {
			t.Fatalf("catalog[%d] defaults = %+v, want default deny", i, items[i])
		}
	}
	if _, ok := Lookup("masterdata.partner", "phone"); !ok {
		t.Fatal("Lookup(partner.phone) not found")
	}
	if _, ok := Lookup("masterdata.partner", "missing"); ok {
		t.Fatal("Lookup(partner.missing) unexpectedly found")
	}

	cases := []struct {
		path string
		want string
	}{
		{"/api/v1/masterdata/partners/CUS-1", "masterdata.partner"},
		{"/masterdata/partners?keyword=x", "masterdata.partner"},
		{"/api/v1/masterdata/materials/1", "masterdata.material"},
		{"/api/v1/finance/invoices/1/issue", "finance.invoice"},
		{"/api/v1/finance/credit-notes", "finance.invoice"},
		{"/api/v1/finance/credit-notes/abc/allocation-candidates", "finance.invoice"},
		{"/api/v1/finance/payments/1/allocate", "finance.payment"},
		{"/api/v1/inventory/balances", "inventory.balance"},
		{"/api/v1/inventory/valuation", "inventory.balance"},
		{"/api/v1/inventory/transactions?page=1", "inventory.transaction"},
		{"/api/v1/inventory/cogs", "inventory.transaction"},
		{"/api/v1/inventory/cost-adjustments/1", "inventory.cost_adjustment"},
		{"/api/v1/inventory/reconciliation", "inventory.cost_adjustment"},
		{"/api/v1/inventory/cost-periods", "inventory.cost_adjustment"},
		{"/api/v1/inventory/transfers", "inventory.transaction"},
		{"/api/v1/inventory/stocktakes/1", "inventory.transaction"},
		{"/api/v1/system/users/1/roles", "system.user"},
		{"/api/v1/masterdata/partners-extra", ""},
		{"/api/v1/sales/orders", ""},
	}
	for _, tc := range cases {
		if got := ResourceForPath(tc.path); got != tc.want {
			t.Errorf("ResourceForPath(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}

	reqs := WriteRequirements("POST", "/api/v1/masterdata/partners")
	if len(reqs) != 3 {
		t.Fatalf("partner POST write requirements = %d, want 3", len(reqs))
	}
	if got := WriteRequirements("PUT", "/api/v1/system/users/u1"); len(got) != 1 || got[0].Field != "email" {
		t.Fatalf("user PUT write requirements = %+v, want email", got)
	}
	if got := WriteRequirements("POST", "/api/v1/system/users/u1/roles"); len(got) != 0 {
		t.Fatalf("user roles write requirements = %+v, want none", got)
	}
	if got := WriteRequirements("POST", "/api/v1/finance/invoices/inv-1/issue"); len(got) != 3 {
		t.Fatalf("invoice issue write requirements = %d, want 3", len(got))
	}
	paymentWrites := WriteRequirements("POST", "/api/v1/finance/payments")
	if len(paymentWrites) != 2 || paymentWrites[0].Field != "amount" || paymentWrites[1].Field != "reference" {
		t.Fatalf("payment POST write requirements = %+v, want amount + reference", paymentWrites)
	}
}

func TestBuildAccessPrecedence(t *testing.T) {
	// Default deny for every protected field when there are no policies.
	access := BuildAccess(nil, Subject{UserID: "u1", OrgID: "org1", RoleIDs: []string{"r1"}})
	for _, item := range Catalog() {
		if mode := access.ReadMode(item.Resource, item.Field); mode != ReadDeny {
			t.Fatalf("default %s.%s read = %q, want deny", item.Resource, item.Field, mode)
		}
		if access.WriteAllowed(item.Resource, item.Field) {
			t.Fatalf("default %s.%s write = true, want false", item.Resource, item.Field)
		}
	}

	// Super admin bypasses everything.
	super := BuildAccess(nil, Subject{UserID: "u0", IsSuperAdmin: true})
	if !super.Super() || super.ReadMode("masterdata.partner", "phone") != ReadAllow || !super.WriteAllowed("masterdata.partner", "phone") {
		t.Fatal("super admin access is not allow-all")
	}
	for _, entry := range super.List() {
		if entry.ReadMode != ReadAllow || !entry.WriteAllowed {
			t.Fatalf("super admin list entry = %+v, want allow/true", entry)
		}
	}

	// Role union takes the widest read and any write=true.
	roleAccess := BuildAccess([]Policy{
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "masterdata.partner", Field: "email", ReadMode: ReadDeny, WriteAllowed: false},
		{SubjectType: SubjectRole, SubjectID: "r2", Resource: "masterdata.partner", Field: "email", ReadMode: ReadMask, WriteAllowed: false},
		{SubjectType: SubjectRole, SubjectID: "r2", Resource: "masterdata.partner", Field: "phone", ReadMode: ReadAllow, WriteAllowed: true},
		{SubjectType: SubjectRole, SubjectID: "r3", Resource: "masterdata.partner", Field: "phone", ReadMode: ReadMask, WriteAllowed: false},
		// Policy for an unrelated role must not apply.
		{SubjectType: SubjectRole, SubjectID: "r9", Resource: "masterdata.partner", Field: "tax_no", ReadMode: ReadAllow, WriteAllowed: true},
	}, Subject{UserID: "u1", OrgID: "org1", RoleIDs: []string{"r1", "r2"}})
	if got := roleAccess.ReadMode("masterdata.partner", "email"); got != ReadMask {
		t.Fatalf("role email read = %q, want mask", got)
	}
	if roleAccess.WriteAllowed("masterdata.partner", "email") {
		t.Fatal("role email write = true, want false")
	}
	if got := roleAccess.ReadMode("masterdata.partner", "phone"); got != ReadAllow {
		t.Fatalf("role phone read = %q, want allow", got)
	}
	if !roleAccess.WriteAllowed("masterdata.partner", "phone") {
		t.Fatal("role phone write = false, want true")
	}
	if got := roleAccess.ReadMode("masterdata.partner", "tax_no"); got != ReadDeny {
		t.Fatalf("unrelated role tax_no read = %q, want deny", got)
	}

	// User policy overrides roles and org.
	userAccess := BuildAccess([]Policy{
		{SubjectType: SubjectOrg, SubjectID: "org1", Resource: "finance.invoice", Field: "total_amount", ReadMode: ReadMask, WriteAllowed: false},
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "finance.invoice", Field: "total_amount", ReadMode: ReadAllow, WriteAllowed: true},
		{SubjectType: SubjectUser, SubjectID: "u1", Resource: "finance.invoice", Field: "total_amount", ReadMode: ReadDeny, WriteAllowed: false},
	}, Subject{UserID: "u1", OrgID: "org1", RoleIDs: []string{"r1"}})
	if got := userAccess.ReadMode("finance.invoice", "total_amount"); got != ReadDeny {
		t.Fatalf("user override read = %q, want deny", got)
	}
	if userAccess.WriteAllowed("finance.invoice", "total_amount") {
		t.Fatal("user override write = true, want false")
	}
	// Fields without user/role policy fall back to org.
	if got := userAccess.ReadMode("inventory.balance", "avg_cost"); got != ReadDeny {
		t.Fatalf("no policy avg_cost = %q, want deny", got)
	}
	orgOnly := BuildAccess([]Policy{
		{SubjectType: SubjectOrg, SubjectID: "org1", Resource: "inventory.balance", Field: "avg_cost", ReadMode: ReadMask, WriteAllowed: false},
		{SubjectType: SubjectOrg, SubjectID: "org2", Resource: "inventory.balance", Field: "avg_cost", ReadMode: ReadAllow, WriteAllowed: true},
	}, Subject{UserID: "u1", OrgID: "org1", RoleIDs: []string{"r1"}})
	if got := orgOnly.ReadMode("inventory.balance", "avg_cost"); got != ReadMask {
		t.Fatalf("org read = %q, want mask", got)
	}
	if orgOnly.WriteAllowed("inventory.balance", "avg_cost") {
		t.Fatal("org write = true, want false")
	}
}

func TestFilterEnvelope(t *testing.T) {
	access := BuildAccess([]Policy{
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "masterdata.partner", Field: "phone", ReadMode: ReadAllow, WriteAllowed: false},
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "masterdata.partner", Field: "email", ReadMode: ReadMask, WriteAllowed: false},
		// tax_no intentionally missing -> deny.
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "finance.invoice", Field: "total_amount", ReadMode: ReadMask, WriteAllowed: false},
	}, Subject{UserID: "u1", OrgID: "org1", RoleIDs: []string{"r1"}})

	body := []byte(`{"code":"OK","message":"ok","data":{"items":[{"id":"p1","code":"C1","phone":"13800000000","email":"a@example.com","tax_no":"TAX-1","nested":{"email":"inner@example.com","keep":true}}],"total":1},"request_id":"req-1"}`)
	filtered, changed := FilterEnvelope(access, "/api/v1/masterdata/partners?page=1", body)
	if !changed {
		t.Fatal("FilterEnvelope() changed = false, want true")
	}
	var envelope struct {
		Code      string `json:"code"`
		Message   string `json:"message"`
		RequestID string `json:"request_id"`
		Data      struct {
			Items []map[string]any `json:"items"`
			Total int              `json:"total"`
		} `json:"data"`
	}
	if err := json.Unmarshal(filtered, &envelope); err != nil {
		t.Fatalf("decode filtered envelope: %v", err)
	}
	if envelope.Code != "OK" || envelope.Message != "ok" || envelope.RequestID != "req-1" || envelope.Data.Total != 1 {
		t.Fatalf("envelope metadata changed: %+v", envelope)
	}
	item := envelope.Data.Items[0]
	if got := item["phone"]; got != "13800000000" {
		t.Fatalf("phone = %v, want allowed value", got)
	}
	if got := item["email"]; got != MaskedValue {
		t.Fatalf("email = %v, want %q", got, MaskedValue)
	}
	if _, ok := item["tax_no"]; ok {
		t.Fatalf("tax_no still present: %v", item["tax_no"])
	}
	nested, ok := item["nested"].(map[string]any)
	if !ok {
		t.Fatalf("nested = %T, want object", item["nested"])
	}
	if got := nested["email"]; got != MaskedValue {
		t.Fatalf("nested email = %v, want %q", got, MaskedValue)
	}
	if nested["keep"] != true {
		t.Fatalf("nested keep = %v, want true", nested["keep"])
	}

	// Unmapped path and super admin pass through untouched.
	if out, changed := FilterEnvelope(access, "/api/v1/sales/orders", body); changed || string(out) != string(body) {
		t.Fatal("unmapped path was filtered")
	}
	super := BuildAccess(nil, Subject{IsSuperAdmin: true})
	if out, changed := FilterEnvelope(super, "/api/v1/masterdata/partners", body); changed || string(out) != string(body) {
		t.Fatal("super admin response was filtered")
	}

	// Finance invoice masking only affects invoice fields.
	invoiceBody := []byte(`{"code":"OK","message":"ok","data":{"items":[{"total_amount":"120.00","tax_amount":"20.00","net_amount":"100.00"}],"total":1}}`)
	invoiceFiltered, changed := FilterEnvelope(access, "/api/v1/finance/invoices", invoiceBody)
	if !changed {
		t.Fatal("invoice filter did not change response")
	}
	if !strings.Contains(string(invoiceFiltered), `"total_amount":"***"`) {
		t.Fatalf("invoice total_amount not masked: %s", invoiceFiltered)
	}
	if strings.Contains(string(invoiceFiltered), `"tax_amount"`) || strings.Contains(string(invoiceFiltered), `"net_amount"`) {
		t.Fatalf("denied invoice fields still present: %s", invoiceFiltered)
	}

	// Invalid/non-object payloads are returned unchanged.
	if out, changed := FilterEnvelope(access, "/api/v1/masterdata/partners", []byte(`not json`)); changed || string(out) != "not json" {
		t.Fatal("invalid JSON was modified")
	}
	if out, changed := FilterEnvelope(access, "/api/v1/masterdata/partners", []byte(`{"code":"OK","message":"ok","data":null}`)); changed || !strings.Contains(string(out), "null") {
		t.Fatal("null data was modified")
	}
}

func TestFilterDerivedFieldsAuditAndSearch(t *testing.T) {
	access := BuildAccess([]Policy{
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "masterdata.partner", Field: "phone", ReadMode: ReadAllow, WriteAllowed: false},
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "masterdata.partner", Field: "email", ReadMode: ReadMask, WriteAllowed: false},
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "finance.invoice", Field: "total_amount", ReadMode: ReadDeny, WriteAllowed: false},
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "finance.payment", Field: "amount", ReadMode: ReadMask, WriteAllowed: false},
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "finance.payment", Field: "reference", ReadMode: ReadAllow, WriteAllowed: false},
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "inventory.cost_adjustment", Field: "total_amount", ReadMode: ReadDeny, WriteAllowed: false},
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "inventory.balance", Field: "avg_cost", ReadMode: ReadMask, WriteAllowed: false},
	}, Subject{UserID: "u1", OrgID: "org1", RoleIDs: []string{"r1"}})

	invoiceBody := []byte(`{"code":"OK","message":"ok","data":{"items":[{"total_amount":"120.00","base_total_amount":"120.00","base_net_amount":"100.00","paid_amount":"20.00","outstanding_amount":"100.00","credited_amount":"0.00","exchange_rate":"1.00","status":"open","allocations":[{"amount":"20.00","base_amount":"20.00"}]}]}}`)
	filtered, changed := FilterEnvelope(access, "/api/v1/finance/invoices", invoiceBody)
	if !changed {
		t.Fatal("invoice derived field filter did not change response")
	}
	for _, key := range []string{"total_amount", "base_total_amount", "base_net_amount", "paid_amount", "outstanding_amount", "credited_amount", "exchange_rate", "amount", "base_amount"} {
		if strings.Contains(string(filtered), `"`+key+`"`) {
			t.Fatalf("invoice derived key %s still present: %s", key, filtered)
		}
	}
	if !strings.Contains(string(filtered), `"status":"open"`) {
		t.Fatalf("invoice non-protected field missing: %s", filtered)
	}

	creditBody := []byte(`{"code":"OK","message":"ok","data":{"items":[{"code":"CN-1","status":"open","amount":"50.00","base_amount":"50.00","applied_amount":"10.00","applied_base_amount":"10.00","refunded_amount":"0.00","refunded_base_amount":"0.00","remaining_amount":"40.00","remaining_base_amount":"40.00","exchange_rate":"1.00"}],"total":1}}`)
	creditFiltered, changed := FilterEnvelope(access, "/api/v1/finance/credit-notes", creditBody)
	if !changed {
		t.Fatal("credit note amount filter did not change response")
	}
	for _, key := range []string{"amount", "base_amount", "applied_amount", "applied_base_amount", "refunded_amount", "refunded_base_amount", "remaining_amount", "remaining_base_amount", "exchange_rate"} {
		if strings.Contains(string(creditFiltered), `"`+key+`"`) {
			t.Fatalf("credit note key %s still present: %s", key, creditFiltered)
		}
	}
	if !strings.Contains(string(creditFiltered), `"code":"CN-1"`) || !strings.Contains(string(creditFiltered), `"status":"open"`) {
		t.Fatalf("credit note non-protected fields missing: %s", creditFiltered)
	}

	candidateBody := []byte(`{"code":"OK","message":"ok","data":[{"id":"inv-1","status":"open","total_amount":"120.00","net_amount":"100.00","tax_amount":"20.00","paid_amount":"20.00","outstanding_amount":"100.00","vat_invoice_no":"VAT-1","buyer_tax_no":"BUY-1","seller_tax_no":"SELL-1"}]}`)
	candidateFiltered, changed := FilterEnvelope(access, "/api/v1/finance/credit-notes/cn-1/allocation-candidates", candidateBody)
	if !changed {
		t.Fatal("credit note allocation candidate filter did not change response")
	}
	for _, key := range []string{"total_amount", "net_amount", "tax_amount", "paid_amount", "outstanding_amount", "vat_invoice_no", "buyer_tax_no", "seller_tax_no"} {
		if strings.Contains(string(candidateFiltered), `"`+key+`"`) {
			t.Fatalf("allocation candidate key %s still present: %s", key, candidateFiltered)
		}
	}
	if !strings.Contains(string(candidateFiltered), `"id":"inv-1"`) || !strings.Contains(string(candidateFiltered), `"status":"open"`) {
		t.Fatalf("allocation candidate non-protected fields missing: %s", candidateFiltered)
	}

	paymentBody := []byte(`{"code":"OK","message":"ok","data":{"amount":"50.00","base_amount":"50.00","allocated_amount":"10.00","unallocated_amount":"40.00","exchange_rate":"1.00","reference":"REF-1"}}`)
	paymentFiltered, changed := FilterEnvelope(access, "/api/v1/finance/payments/p1", paymentBody)
	if !changed {
		t.Fatal("payment derived field filter did not change response")
	}
	for _, key := range []string{"amount", "base_amount", "allocated_amount", "unallocated_amount", "exchange_rate"} {
		if !strings.Contains(string(paymentFiltered), `"`+key+`":"***"`) {
			t.Fatalf("payment masked key %s missing: %s", key, paymentFiltered)
		}
	}
	if !strings.Contains(string(paymentFiltered), `"reference":"REF-1"`) {
		t.Fatalf("payment reference should remain allowed: %s", paymentFiltered)
	}

	costBody := []byte(`{"code":"OK","message":"ok","data":{"total_amount":"30.00","lines":[{"old_avg_cost":"10.00","new_avg_cost":"11.00","old_value":"100.00","new_value":"110.00","amount":"10.00","remark":"keep"}]}}`)
	costFiltered, changed := FilterEnvelope(access, "/api/v1/inventory/cost-adjustments/c1", costBody)
	if !changed {
		t.Fatal("cost adjustment line filter did not change response")
	}
	for _, key := range []string{"total_amount", "old_avg_cost", "new_avg_cost", "old_value", "new_value", "amount"} {
		if strings.Contains(string(costFiltered), `"`+key+`"`) {
			t.Fatalf("cost adjustment derived key %s still present: %s", key, costFiltered)
		}
	}
	if !strings.Contains(string(costFiltered), `"remark":"keep"`) {
		t.Fatalf("cost adjustment remark missing: %s", costFiltered)
	}

	valuationBody := []byte(`{"code":"OK","message":"ok","data":{"items":[{"avg_cost":"10.00","value":"100.00","on_hand":"10.00"}],"total_value":"100.00"}}`)
	valuationFiltered, changed := FilterEnvelope(access, "/api/v1/inventory/valuation", valuationBody)
	if !changed || !strings.Contains(string(valuationFiltered), `"avg_cost":"***"`) ||
		!strings.Contains(string(valuationFiltered), `"value":"***"`) ||
		!strings.Contains(string(valuationFiltered), `"total_value":"***"`) {
		t.Fatalf("valuation derived keys not masked: changed=%v body=%s", changed, valuationFiltered)
	}
	if strings.Contains(string(valuationFiltered), "100.00") {
		t.Fatalf("valuation leaked original values: %s", valuationFiltered)
	}

	auditBody := []byte(`{"code":"OK","message":"ok","data":{"items":[` +
		`{"resource_type":"partner","before_data":{"name":"Old","phone":"13800001111","email":"old@example.com","tax_no":"TAX-1"},"after_data":{"name":"New","phone":"13800002222","email":"new@example.com","tax_no":"TAX-2"}},` +
		`{"resource_type":"finance_invoice","before_data":{"total_amount":"120.00","base_total_amount":"120.00","status":"paid","allocations":[{"amount":"20.00"}]},"after_data":{"total_amount":"100.00","status":"open"}},` +
		`{"resource_type":"finance_credit_note","before_data":{"amount":"50.00","remaining_amount":"40.00","status":"open"},"after_data":{"amount":"30.00","remaining_amount":"30.00","status":"open"}},` +
		`{"resource_type":"role","before_data":{"name":"viewer"},"after_data":{"name":"viewer"}}` +
		`],"total":4}}`)
	auditFiltered, changed := FilterEnvelope(access, "/api/v1/system/audit-logs", auditBody)
	if !changed {
		t.Fatal("audit log filter did not change response")
	}
	textBody := string(auditFiltered)
	if !strings.Contains(textBody, `"phone":"13800001111"`) || !strings.Contains(textBody, `"email":"***"`) ||
		strings.Contains(textBody, `"tax_no"`) {
		t.Fatalf("partner audit snapshot not filtered correctly: %s", auditFiltered)
	}
	if strings.Contains(textBody, `"total_amount"`) || strings.Contains(textBody, `"base_total_amount"`) ||
		strings.Contains(textBody, `"amount"`) || strings.Contains(textBody, `"remaining_amount"`) {
		t.Fatalf("invoice/credit note audit snapshot leaked protected amounts: %s", auditFiltered)
	}
	if !strings.Contains(textBody, `"status":"paid"`) || !strings.Contains(textBody, `"name":"viewer"`) {
		t.Fatalf("audit non-protected fields missing: %s", auditFiltered)
	}

	ctxAllow := WithAccess(context.Background(), BuildAccess([]Policy{
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "masterdata.partner", Field: "phone", ReadMode: ReadAllow},
	}, Subject{UserID: "u1", RoleIDs: []string{"r1"}}))
	if !SearchColumnAllowed(ctxAllow, "masterdata.partner", "phone") {
		t.Fatal("allow-mode phone should be searchable")
	}
	if !SearchColumnAllowed(ctxAllow, "masterdata.partner", "name") {
		t.Fatal("non-protected search column should be searchable")
	}
	ctxMask := WithAccess(context.Background(), BuildAccess([]Policy{
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "masterdata.partner", Field: "phone", ReadMode: ReadMask},
	}, Subject{UserID: "u1", RoleIDs: []string{"r1"}}))
	if SearchColumnAllowed(ctxMask, "masterdata.partner", "phone") {
		t.Fatal("mask-mode phone must not be searchable")
	}
	columns := FilterSearchColumns(ctxMask, "masterdata.partner", []string{"code", "name", "contact", "phone"})
	if len(columns) != 3 || columns[0] != "code" || columns[1] != "name" || columns[2] != "contact" {
		t.Fatalf("FilterSearchColumns() = %v, want code/name/contact", columns)
	}
	if SearchColumnAllowed(context.Background(), "masterdata.partner", "phone") != true {
		t.Fatal("trusted internal context without field access should preserve search")
	}
}

func TestCreditNoteReferenceUsesPaymentReferencePolicy(t *testing.T) {
	invoiceAllowPolicies := []Policy{
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "finance.invoice", Field: "net_amount", ReadMode: ReadAllow},
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "finance.invoice", Field: "tax_amount", ReadMode: ReadAllow},
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "finance.invoice", Field: "total_amount", ReadMode: ReadAllow},
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "finance.invoice", Field: "vat_invoice_no", ReadMode: ReadAllow},
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "finance.invoice", Field: "buyer_tax_no", ReadMode: ReadAllow},
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "finance.invoice", Field: "seller_tax_no", ReadMode: ReadAllow},
	}
	allowInvoiceDenyReference := BuildAccess(append(append([]Policy{}, invoiceAllowPolicies...),
		Policy{SubjectType: SubjectRole, SubjectID: "r1", Resource: "finance.payment", Field: "reference", ReadMode: ReadDeny},
	), Subject{UserID: "u1", RoleIDs: []string{"r1"}})
	body := []byte(`{"code":"OK","message":"ok","data":{"code":"CN-1","amount":"50.00","refunds":[{"amount":"10.00","reference":"REF-SECRET","method":"bank"}]}}`)
	filtered, changed := FilterEnvelope(allowInvoiceDenyReference, "/api/v1/finance/credit-notes/cn-1", body)
	if !changed {
		t.Fatal("credit note refund reference filter did not change response")
	}
	if strings.Contains(string(filtered), "REF-SECRET") || strings.Contains(string(filtered), `"reference"`) {
		t.Fatalf("credit note refund reference leaked: %s", filtered)
	}
	if !strings.Contains(string(filtered), `"amount":"50.00"`) || !strings.Contains(string(filtered), `"method":"bank"`) {
		t.Fatalf("credit note allowed fields missing: %s", filtered)
	}

	allowInvoiceMaskReference := BuildAccess(append(append([]Policy{}, invoiceAllowPolicies...),
		Policy{SubjectType: SubjectRole, SubjectID: "r1", Resource: "finance.payment", Field: "reference", ReadMode: ReadMask},
	), Subject{UserID: "u1", RoleIDs: []string{"r1"}})
	masked, changed := FilterEnvelope(allowInvoiceMaskReference, "/api/v1/finance/credit-notes/cn-1", body)
	if !changed || !strings.Contains(string(masked), `"reference":"***"`) || strings.Contains(string(masked), "REF-SECRET") {
		t.Fatalf("credit note refund reference not masked: changed=%v body=%s", changed, masked)
	}

	auditBody := []byte(`{"code":"OK","message":"ok","data":{"items":[{"resource_type":"finance_credit_note","before_data":{"amount":"50.00","refunds":[{"amount":"10.00","reference":"REF-SECRET"}]},"after_data":{"remaining_amount":"40.00"}}],"total":1}}`)
	auditFiltered, changed := FilterEnvelope(allowInvoiceDenyReference, "/api/v1/system/audit-logs", auditBody)
	if !changed || strings.Contains(string(auditFiltered), "REF-SECRET") || strings.Contains(string(auditFiltered), `"reference"`) {
		t.Fatalf("credit note audit refund reference leaked: changed=%v body=%s", changed, auditFiltered)
	}
}

func TestFilterSalesPurchaseScopedKeys(t *testing.T) {
	access := BuildAccess([]Policy{
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "inventory.transaction", Field: "unit_cost", ReadMode: ReadMask},
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "inventory.transaction", Field: "amount", ReadMode: ReadDeny},
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "finance.invoice", Field: "total_amount", ReadMode: ReadMask},
	}, Subject{UserID: "u1", RoleIDs: []string{"r1"}})

	shipmentBody := []byte(`{"code":"OK","message":"ok","data":{"items":[{"code":"SH-1","total_amount":"113.0000","total_cost":"50.0000","lines":[{"unit_cost":"50.0000","cost_amount":"50.0000","unit_price":"113.0000"}]}],"total":1}}`)
	filtered, changed := FilterEnvelope(access, "/api/v1/sales/shipments", shipmentBody)
	if !changed {
		t.Fatal("shipment filter did not change response")
	}
	text := string(filtered)
	if !strings.Contains(text, `"total_amount":"113.0000"`) || !strings.Contains(text, `"unit_price":"113.0000"`) {
		t.Fatalf("sales document amounts were over-filtered: %s", text)
	}
	if strings.Contains(text, `"total_cost"`) || strings.Contains(text, `"cost_amount"`) || strings.Contains(text, `"unit_cost":"50.0000"`) {
		t.Fatalf("shipment cost fields not filtered: %s", text)
	}
	if !strings.Contains(text, `"unit_cost":"***"`) {
		t.Fatalf("shipment unit_cost not masked: %s", text)
	}
	orderShipFiltered, changed := FilterEnvelope(access, "/api/v1/sales/orders/order-1/ship", shipmentBody)
	if !changed || string(orderShipFiltered) != text {
		t.Fatalf("order ship response filter = %s, want %s", orderShipFiltered, text)
	}

	salesReturnBody := []byte(`{"code":"OK","message":"ok","data":{"id":"SR-1","total_amount":"113.0000","cost_amount":"50.0000","credit_note_amount":"113.0000","credit_note_applied_amount":"0.0000","credit_note_remaining_amount":"113.0000","credit_note_status":"open","lines":[{"unit_cost":"50.0000","cost_amount":"50.0000"}]}}`)
	filtered, changed = FilterEnvelope(access, "/api/v1/sales/returns/SR-1", salesReturnBody)
	if !changed {
		t.Fatal("sales return filter did not change response")
	}
	text = string(filtered)
	if !strings.Contains(text, `"total_amount":"113.0000"`) || !strings.Contains(text, `"credit_note_status":"open"`) {
		t.Fatalf("sales return non-protected fields missing: %s", text)
	}
	if strings.Contains(text, `"cost_amount"`) ||
		strings.Contains(text, `"credit_note_amount":"113.0000"`) ||
		strings.Contains(text, `"credit_note_applied_amount":"0.0000"`) ||
		strings.Contains(text, `"credit_note_remaining_amount":"113.0000"`) ||
		strings.Contains(text, `"unit_cost":"50.0000"`) {
		t.Fatalf("sales return protected fields not filtered: %s", text)
	}
	if !strings.Contains(text, `"unit_cost":"***"`) ||
		!strings.Contains(text, `"credit_note_amount":"***"`) ||
		!strings.Contains(text, `"credit_note_applied_amount":"***"`) ||
		!strings.Contains(text, `"credit_note_remaining_amount":"***"`) {
		t.Fatalf("sales return masked fields missing: %s", text)
	}

	purchaseReturnBody := []byte(`{"code":"OK","message":"ok","data":{"id":"PR-1","total_amount":"113.0000","cost_amount":"50.0000","credit_note_amount":"113.0000","lines":[{"unit_cost":"50.0000","cost_amount":"50.0000"}]}}`)
	filtered, changed = FilterEnvelope(access, "/api/v1/purchase/receipts/rc-1/returns", purchaseReturnBody)
	if !changed {
		t.Fatal("purchase return filter did not change response")
	}
	text = string(filtered)
	if !strings.Contains(text, `"total_amount":"113.0000"`) {
		t.Fatalf("purchase return sales amount over-filtered: %s", text)
	}
	if strings.Contains(text, `"cost_amount"`) || strings.Contains(text, `"credit_note_amount":"113.0000"`) || strings.Contains(text, `"unit_cost":"50.0000"`) {
		t.Fatalf("purchase return protected fields not filtered: %s", text)
	}
	purchaseReturnListFiltered, changed := FilterEnvelope(access, "/api/v1/purchase/returns/PR-1", purchaseReturnBody)
	if !changed || string(purchaseReturnListFiltered) != text {
		t.Fatalf("purchase return detail filter = %s, want %s", purchaseReturnListFiltered, text)
	}

	// When all scoped fields are readable, other resources remain untouched.
	allowAccess := BuildAccess([]Policy{
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "inventory.transaction", Field: "unit_cost", ReadMode: ReadAllow},
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "inventory.transaction", Field: "amount", ReadMode: ReadAllow},
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "finance.invoice", Field: "total_amount", ReadMode: ReadAllow},
	}, Subject{UserID: "u1", RoleIDs: []string{"r1"}})
	if out, changed := FilterEnvelope(allowAccess, "/api/v1/sales/shipments", shipmentBody); changed || string(out) != string(shipmentBody) {
		t.Fatalf("fully allowed shipment response was filtered: %s", out)
	}
}

func TestFilterApprovalAmountsByDocumentType(t *testing.T) {
	access := BuildAccess([]Policy{
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "finance.invoice", Field: "total_amount", ReadMode: ReadMask},
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "finance.payment", Field: "amount", ReadMode: ReadDeny},
	}, Subject{UserID: "u1", RoleIDs: []string{"r1"}})

	body := []byte(`{"code":"OK","message":"ok","data":{"items":[` +
		`{"id":"req-refund","document_type":"credit_note_refund","amount":"10.0000","base_amount":"10.0000","status":"pending"},` +
		`{"id":"req-unalloc","document_type":"payment_unallocate","amount":"100.0000","base_amount":"100.0000","status":"pending"},` +
		`{"id":"req-ship","document_type":"sales_shipment","amount":"88.0000","base_amount":"88.0000","status":"pending"}` +
		`],"total":3}}`)
	filtered, changed := FilterEnvelope(access, "/api/v1/approvals/requests", body)
	if !changed {
		t.Fatal("approval filter did not change response")
	}
	var approvalDoc struct {
		Data struct {
			Items []map[string]any `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(filtered, &approvalDoc); err != nil {
		t.Fatalf("decode filtered approvals: %v; body=%s", err, filtered)
	}
	byRequestID := make(map[string]map[string]any, len(approvalDoc.Data.Items))
	for _, item := range approvalDoc.Data.Items {
		id, _ := item["id"].(string)
		byRequestID[id] = item
	}
	refundRequest := byRequestID["req-refund"]
	if refundRequest == nil || refundRequest["amount"] != MaskedValue || refundRequest["base_amount"] != MaskedValue {
		t.Fatalf("credit_note_refund request = %v, want masked amount/base_amount", refundRequest)
	}
	unallocRequest := byRequestID["req-unalloc"]
	if unallocRequest == nil {
		t.Fatalf("payment_unallocate request missing: %v", byRequestID)
	}
	if _, ok := unallocRequest["amount"]; ok {
		t.Fatalf("payment_unallocate amount not removed: %v", unallocRequest)
	}
	if _, ok := unallocRequest["base_amount"]; ok {
		t.Fatalf("payment_unallocate base_amount not removed: %v", unallocRequest)
	}
	if unallocRequest["status"] != "pending" {
		t.Fatalf("payment_unallocate non-protected fields missing: %v", unallocRequest)
	}
	shipRequest := byRequestID["req-ship"]
	if shipRequest == nil || shipRequest["amount"] != "88.0000" || shipRequest["base_amount"] != "88.0000" {
		t.Fatalf("other approval document amounts were over-filtered: %v", shipRequest)
	}

	// Make payment amount allowed while invoice total remains masked: the
	// mapping must be independent per document type.
	mixed := BuildAccess([]Policy{
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "finance.invoice", Field: "total_amount", ReadMode: ReadMask},
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "finance.payment", Field: "amount", ReadMode: ReadAllow},
	}, Subject{UserID: "u1", RoleIDs: []string{"r1"}})
	filtered, changed = FilterEnvelope(mixed, "/api/v1/approvals/requests/req-unalloc", []byte(`{"code":"OK","message":"ok","data":{"id":"req-unalloc","document_type":"payment_unallocate","amount":"100.0000","base_amount":"100.0000"}}`))
	if changed {
		t.Fatalf("allowed payment_unallocate request was filtered: %s", filtered)
	}

	auditBody := []byte(`{"code":"OK","message":"ok","data":{"items":[` +
		`{"resource_type":"approval_request","resource_id":"req-refund","before_data":{"document_type":"credit_note_refund","amount":"10.0000","base_amount":"10.0000"},"after_data":{"document_type":"credit_note_refund","amount":"10.0000","base_amount":"10.0000"}},` +
		`{"resource_type":"approval_request","resource_id":"req-unalloc","before_data":{"document_type":"payment_unallocate","amount":"100.0000","base_amount":"100.0000"},"after_data":null}` +
		`],"total":2}}`)
	auditFiltered, changed := FilterEnvelope(access, "/api/v1/system/audit-logs", auditBody)
	if !changed {
		t.Fatal("approval audit filter did not change response")
	}
	if strings.Contains(string(auditFiltered), `"amount":"10.0000"`) || strings.Contains(string(auditFiltered), `"amount":"100.0000"`) {
		t.Fatalf("approval audit amount leaked: %s", auditFiltered)
	}
	var auditDoc struct {
		Data struct {
			Items []struct {
				ResourceID string         `json:"resource_id"`
				BeforeData map[string]any `json:"before_data"`
				AfterData  map[string]any `json:"after_data"`
			} `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(auditFiltered, &auditDoc); err != nil {
		t.Fatalf("decode filtered approval audit: %v; body=%s", err, auditFiltered)
	}
	for _, item := range auditDoc.Data.Items {
		switch item.ResourceID {
		case "req-refund":
			for _, payload := range []map[string]any{item.BeforeData, item.AfterData} {
				if payload["amount"] != MaskedValue || payload["base_amount"] != MaskedValue {
					t.Fatalf("approval audit refund payload = %v, want masked amounts", payload)
				}
			}
		case "req-unalloc":
			if _, ok := item.BeforeData["amount"]; ok {
				t.Fatalf("approval audit unallocate amount leaked: %v", item.BeforeData)
			}
			if _, ok := item.BeforeData["base_amount"]; ok {
				t.Fatalf("approval audit unallocate base_amount leaked: %v", item.BeforeData)
			}
		}
	}

	scopedAuditBody := []byte(`{"code":"OK","message":"ok","data":{"items":[` +
		`{"resource_type":"sales_return","before_data":null,"after_data":{"id":"SR-1","total_amount":"113.0000","cost_amount":"50.0000","credit_note_amount":"113.0000","credit_note_remaining_amount":"113.0000","lines":[{"unit_cost":"50.0000"}]}},` +
		`{"resource_type":"purchase_return","before_data":null,"after_data":{"id":"PR-1","total_amount":"113.0000","cost_amount":"50.0000","lines":[{"unit_cost":"50.0000"}]}}` +
		`],"total":2}}`)
	scopedAccess := BuildAccess([]Policy{
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "inventory.transaction", Field: "unit_cost", ReadMode: ReadMask},
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "inventory.transaction", Field: "amount", ReadMode: ReadDeny},
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "finance.invoice", Field: "total_amount", ReadMode: ReadMask},
	}, Subject{UserID: "u1", RoleIDs: []string{"r1"}})
	scopedFiltered, changed := FilterEnvelope(scopedAccess, "/api/v1/system/audit-logs", scopedAuditBody)
	if !changed {
		t.Fatal("sales/purchase audit filter did not change response")
	}
	scopedText := string(scopedFiltered)
	if strings.Contains(scopedText, `"cost_amount"`) ||
		strings.Contains(scopedText, `"credit_note_amount":"113.0000"`) ||
		strings.Contains(scopedText, `"credit_note_remaining_amount":"113.0000"`) ||
		strings.Contains(scopedText, `"unit_cost":"50.0000"`) {
		t.Fatalf("sales/purchase return audit protected fields leaked: %s", scopedText)
	}
	if !strings.Contains(scopedText, `"total_amount":"113.0000"`) || !strings.Contains(scopedText, `"unit_cost":"***"`) ||
		!strings.Contains(scopedText, `"credit_note_amount":"***"`) {
		t.Fatalf("sales/purchase return audit filter result = %s", scopedText)
	}
}

func TestCheckWriteRequest(t *testing.T) {
	access := BuildAccess([]Policy{
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "masterdata.partner", Field: "phone", ReadMode: ReadAllow, WriteAllowed: true},
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "masterdata.partner", Field: "email", ReadMode: ReadMask, WriteAllowed: false},
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "masterdata.partner", Field: "tax_no", ReadMode: ReadDeny, WriteAllowed: true},
	}, Subject{UserID: "u1", RoleIDs: []string{"r1"}})

	// GET is never blocked.
	if err := CheckWriteRequest(access, "GET", "/api/v1/masterdata/partners/p1"); err != nil {
		t.Fatalf("GET write check error = %v", err)
	}
	// Partner PUT requires all three protected writable fields; email is denied.
	err := CheckWriteRequest(access, "PUT", "/api/v1/masterdata/partners/p1")
	var forbidden *WriteForbiddenError
	if !errors.As(err, &forbidden) {
		t.Fatalf("PUT partner error = %v, want WriteForbiddenError", err)
	}
	if forbidden.Resource != "masterdata.partner" || forbidden.Field != "email" {
		t.Fatalf("forbidden = %+v, want partner.email", forbidden)
	}

	// Unrelated write endpoints are not affected by partner field grants.
	if err := CheckWriteRequest(access, "POST", "/api/v1/system/users/u1/roles"); err != nil {
		t.Fatalf("user roles write check error = %v", err)
	}
	if err := CheckWriteRequest(access, "POST", "/api/v1/finance/payments"); err == nil {
		t.Fatal("payment POST without amount write unexpectedly allowed")
	} else if !strings.Contains(err.Error(), "finance.payment.amount") {
		t.Fatalf("payment write error = %v, want amount", err)
	}

	// Once all partner write fields are allowed, updates pass.
	full := BuildAccess([]Policy{
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "masterdata.partner", Field: "phone", ReadMode: ReadAllow, WriteAllowed: true},
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "masterdata.partner", Field: "email", ReadMode: ReadMask, WriteAllowed: true},
		{SubjectType: SubjectRole, SubjectID: "r1", Resource: "masterdata.partner", Field: "tax_no", ReadMode: ReadDeny, WriteAllowed: true},
	}, Subject{UserID: "u1", RoleIDs: []string{"r1"}})
	if err := CheckWriteRequest(full, "PUT", "/api/v1/masterdata/partners/p1"); err != nil {
		t.Fatalf("fully granted partner PUT error = %v", err)
	}

	// Super admin bypasses all write checks.
	super := BuildAccess(nil, Subject{IsSuperAdmin: true})
	if err := CheckWriteRequest(super, "POST", "/api/v1/finance/payments"); err != nil {
		t.Fatalf("super admin write check error = %v", err)
	}
}
