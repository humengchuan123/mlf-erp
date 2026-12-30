package fieldperm

import (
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
		"finance.invoice.vat_invoice_no", "finance.invoice.buyer_tax_no",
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
		{"/api/v1/finance/payments/1/allocate", "finance.payment"},
		{"/api/v1/inventory/balances", "inventory.balance"},
		{"/api/v1/inventory/transactions?page=1", "inventory.transaction"},
		{"/api/v1/inventory/cost-adjustments/1", "inventory.cost_adjustment"},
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
	if got := WriteRequirements("POST", "/api/v1/finance/invoices/inv-1/issue"); len(got) != 2 {
		t.Fatalf("invoice issue write requirements = %d, want 2", len(got))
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
		t.Fatal("payment POST without reference write unexpectedly allowed")
	} else if !strings.Contains(err.Error(), "finance.payment.reference") {
		t.Fatalf("payment write error = %v, want reference", err)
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
