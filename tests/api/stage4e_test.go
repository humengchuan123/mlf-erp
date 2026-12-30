//go:build integration

package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

type stage4EEnvelope struct {
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func stage4ERaw(t *testing.T, c *client, method, path string, body any) (int, stage4EEnvelope, http.Header) {
	t.Helper()
	return stage4ERawWithHeaders(t, c, method, path, body, nil)
}

func stage4ERawWithHeaders(
	t *testing.T, c *client, method, path string, body any, extra http.Header,
) (int, stage4EEnvelope, http.Header) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal %s %s: %v", method, path, err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, c.baseURL+apiPrefix+path, reader)
	if err != nil {
		t.Fatalf("build request %s %s: %v", method, path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	for key, values := range extra {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var envelope stage4EEnvelope
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &envelope); err != nil {
			t.Fatalf("%s %s returned non-JSON body: %s", method, path, string(raw))
		}
	}
	return resp.StatusCode, envelope, resp.Header
}

func stage4EMap(t *testing.T, envelope stage4EEnvelope) map[string]any {
	t.Helper()
	if len(envelope.Data) == 0 || string(envelope.Data) == "null" {
		t.Fatalf("response data is empty: %+v", envelope)
	}
	var data map[string]any
	if err := json.Unmarshal(envelope.Data, &data); err != nil {
		t.Fatalf("decode response data object: %v; raw=%s", err, string(envelope.Data))
	}
	return data
}

func stage4EObjects(t *testing.T, raw json.RawMessage) []map[string]any {
	t.Helper()
	var items []map[string]any
	if err := json.Unmarshal(raw, &items); err != nil {
		t.Fatalf("decode response data array: %v; raw=%s", err, string(raw))
	}
	return items
}

func stage4EArrayField(t *testing.T, m map[string]any, key string) []map[string]any {
	t.Helper()
	raw, ok := m[key]
	if !ok {
		t.Fatalf("field %s missing in %v", key, m)
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal field %s: %v", key, err)
	}
	return stage4EObjects(t, encoded)
}

func stage4EMustDo(t *testing.T, c *client, method, path string, body any, wantStatus int) (map[string]any, http.Header) {
	t.Helper()
	status, envelope, headers := stage4ERaw(t, c, method, path, body)
	if status != wantStatus {
		t.Fatalf("%s %s status = %d, want %d, code=%s message=%s data=%s",
			method, path, status, wantStatus, envelope.Code, envelope.Message, string(envelope.Data))
	}
	return stage4EMap(t, envelope), headers
}

func stage4EMustArray(t *testing.T, c *client, method, path string, body any, wantStatus int) ([]map[string]any, http.Header) {
	t.Helper()
	status, envelope, headers := stage4ERaw(t, c, method, path, body)
	if status != wantStatus {
		t.Fatalf("%s %s status = %d, want %d, code=%s message=%s data=%s",
			method, path, status, wantStatus, envelope.Code, envelope.Message, string(envelope.Data))
	}
	return stage4EObjects(t, envelope.Data), headers
}

func stage4EExpectError(t *testing.T, c *client, method, path string, body any, wantStatus int, wantCode string) http.Header {
	t.Helper()
	return stage4EExpectErrorMention(t, c, method, path, body, wantStatus, wantCode, "")
}

func stage4EExpectErrorMention(t *testing.T, c *client, method, path string, body any, wantStatus int, wantCode, messagePart string) http.Header {
	t.Helper()
	status, envelope, headers := stage4ERaw(t, c, method, path, body)
	if status != wantStatus {
		t.Fatalf("%s %s status = %d, want %d, code=%s message=%s", method, path, status, wantStatus, envelope.Code, envelope.Message)
	}
	if wantCode != "" && envelope.Code != wantCode {
		t.Fatalf("%s %s code = %q, want %q", method, path, envelope.Code, wantCode)
	}
	if messagePart != "" && !strings.Contains(envelope.Message, messagePart) {
		t.Fatalf("%s %s message = %q, want containing %q", method, path, envelope.Message, messagePart)
	}
	return headers
}

func stage4ERequireAbsent(t *testing.T, m map[string]any, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if value, ok := m[key]; ok {
			t.Fatalf("field %s should be absent, got %v", key, value)
		}
	}
}

func stage4ERequirePresent(t *testing.T, m map[string]any, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if _, ok := m[key]; !ok {
			t.Fatalf("field %s missing in %v", key, m)
		}
	}
}

func stage4EVersion(t *testing.T, c *client) int64 {
	t.Helper()
	status, envelope, headers := stage4ERaw(t, c, http.MethodGet, "/auth/me", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /auth/me as version check status = %d, code=%s message=%s", status, envelope.Code, envelope.Message)
	}
	headerVersion := headers.Get("X-Permission-Version")
	if headerVersion == "" {
		t.Fatal("X-Permission-Version header is missing on /auth/me")
	}
	parsed, err := strconv.ParseInt(headerVersion, 10, 64)
	if err != nil || parsed <= 0 {
		t.Fatalf("X-Permission-Version = %q, want positive integer", headerVersion)
	}
	data := stage4EMap(t, envelope)
	bodyVersion, ok := data["permission_version"].(float64)
	if !ok {
		t.Fatalf("permission_version = %v, want number", data["permission_version"])
	}
	if int64(bodyVersion) != parsed {
		t.Fatalf("permission_version body = %d, header = %d", int64(bodyVersion), parsed)
	}
	return parsed
}

func stage4EFieldAccess(t *testing.T, c *client, resource, field string) map[string]any {
	t.Helper()
	status, envelope, _ := stage4ERaw(t, c, http.MethodGet, "/auth/me", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /auth/me field access status = %d", status)
	}
	data := stage4EMap(t, envelope)
	entries := stage4EArrayField(t, data, "field_access")
	for _, entry := range entries {
		if text(entry, "resource") == resource && text(entry, "field") == field {
			return entry
		}
	}
	t.Fatalf("field_access missing %s.%s", resource, field)
	return nil
}

func stage4EFindOrgByCode(orgs []map[string]any, code string) map[string]any {
	for _, org := range orgs {
		if text(org, "code") == code {
			return org
		}
		if rawChildren, ok := org["children"].([]any); ok {
			children := make([]map[string]any, 0, len(rawChildren))
			for _, child := range rawChildren {
				if mapped, ok := child.(map[string]any); ok {
					children = append(children, mapped)
				}
			}
			if found := stage4EFindOrgByCode(children, code); found != nil {
				return found
			}
		}
	}
	return nil
}

func stage4EEnsureRole(t *testing.T, admin *client, code, name string) string {
	t.Helper()
	if role := findItem(getArray(admin, "/system/roles", http.StatusOK), "code", code); role != nil {
		return text(role, "id")
	}
	role := admin.mustPost("/system/roles", map[string]any{"code": code, "name": name}, http.StatusCreated)
	return text(role, "id")
}

func stage4ESetRolePermissions(t *testing.T, admin *client, roleID string, codes []string) {
	t.Helper()
	stage4EMustDo(t, admin, http.MethodPut, "/system/roles/"+roleID+"/permissions",
		map[string]any{"permission_codes": codes}, http.StatusOK)
}

func stage4EEnsureUser(t *testing.T, admin *client, username, displayName, orgID string, roleIDs []string, password string) string {
	t.Helper()
	users := listItems(admin, "/system/users?keyword="+url.QueryEscape(username)+"&page_size=20", http.StatusOK)
	if user := findItem(users, "username", username); user != nil {
		userID := text(user, "id")
		stage4EMustDo(t, admin, http.MethodPut, "/system/users/"+userID, map[string]any{
			"display_name":   displayName,
			"org_id":         orgID,
			"status":         "active",
			"password":       password,
			"is_super_admin": false,
		}, http.StatusOK)
		stage4EMustDo(t, admin, http.MethodPost, "/system/users/"+userID+"/roles",
			map[string]any{"role_ids": roleIDs}, http.StatusOK)
		return userID
	}
	user := admin.mustPost("/system/users", map[string]any{
		"username":       username,
		"display_name":   displayName,
		"password":       password,
		"org_id":         orgID,
		"is_super_admin": false,
		"role_ids":       roleIDs,
	}, http.StatusCreated)
	return text(user, "id")
}

func stage4EUpsertPolicy(t *testing.T, admin *client, subjectType, subjectID, resource, field, readMode string, writeAllowed bool) map[string]any {
	t.Helper()
	policy, _ := stage4EMustDo(t, admin, http.MethodPut, "/system/field-policies", map[string]any{
		"subject_type":  subjectType,
		"subject_id":    subjectID,
		"resource":      resource,
		"field":         field,
		"read_mode":     readMode,
		"write_allowed": writeAllowed,
	}, http.StatusOK)
	return policy
}

func stage4EListPolicies(t *testing.T, admin *client) []map[string]any {
	t.Helper()
	items, _ := stage4EMustArray(t, admin, http.MethodGet, "/system/field-policies", nil, http.StatusOK)
	return items
}

func stage4EDeletePolicy(t *testing.T, admin *client, id string) {
	t.Helper()
	stage4EMustDo(t, admin, http.MethodDelete, "/system/field-policies/"+id, nil, http.StatusOK)
}

func stage4EAuditLogs(t *testing.T, admin *client) []map[string]any {
	t.Helper()
	result := make([]map[string]any, 0)
	for page := 1; page <= 50; page++ {
		items := listItems(admin, "/system/audit-logs?page="+strconv.Itoa(page)+"&page_size=200", http.StatusOK)
		if len(items) == 0 {
			break
		}
		result = append(result, items...)
		if len(items) < 200 {
			break
		}
	}
	return result
}

func stage4EFindAudit(t *testing.T, admin *client, action, resourceID string) map[string]any {
	t.Helper()
	for _, item := range stage4EAuditLogs(t, admin) {
		if text(item, "action") == action && text(item, "resource_id") == resourceID {
			return item
		}
	}
	return nil
}

// TestStage4E exercises field-level permissions, data scope rules, permission
// versions, permission catalog CRUD, the role-permission matrix and audit logs.
func TestStage4E(t *testing.T) {
	admin := newClient(t).login(
		env("TEST_ADMIN_USERNAME", "admin"),
		env("TEST_ADMIN_PASSWORD", "Admin@123456"),
	)

	now := time.Now().UTC()
	ensureTestYear(t, admin, now.Year())
	stage4D1EnsureGLPeriodOpen(t, admin, now.Year(), int(now.Month()))
	stage4C2EnsurePeriodOpen(t, admin, now.Year(), int(now.Month()))
	stage4B2ADeactivateActiveFlows(t, admin)

	// Build a real credit-note fixture (open credit with a bank refund and an
	// open candidate invoice) so credit-note API filtering is exercised end to end.
	customer := findItem(listItems(admin, "/masterdata/partners?keyword=CUS-DEMO-001&page_size=20", http.StatusOK), "code", "CUS-DEMO-001")
	supplier := findItem(listItems(admin, "/masterdata/partners?keyword=SUP-DEMO-001&page_size=20", http.StatusOK), "code", "SUP-DEMO-001")
	creditWarehouse := findItem(listItems(admin, "/masterdata/warehouses?keyword=WH-SH&page_size=20", http.StatusOK), "code", "WH-SH")
	creditMaterial := findItem(listItems(admin, "/masterdata/materials?keyword=MAT-DEMO-004&page_size=20", http.StatusOK), "code", "MAT-DEMO-004")
	creditTaxRates := listItems(admin, "/masterdata/tax-rates?page_size=100", http.StatusOK)
	creditTax := findItem(creditTaxRates, "code", "VAT13")
	creditZeroTax := findItem(creditTaxRates, "code", "VAT0")
	if customer == nil || supplier == nil || creditWarehouse == nil || creditMaterial == nil || creditTax == nil || creditZeroTax == nil {
		t.Fatal("demo data for credit-note fixture not found")
	}
	customerID := text(customer, "id")
	supplierID := text(supplier, "id")
	creditWarehouseID := text(creditWarehouse, "id")
	creditMaterialID := text(creditMaterial, "id")
	creditTaxID := text(creditTax, "id")
	creditZeroTaxID := text(creditZeroTax, "id")
	ensureStage3HStock(t, admin, supplierID, creditWarehouseID, creditMaterialID, todayUTC())
	_, creditShipmentID, creditShipmentLineID, creditInvoiceID, _ := createShippedOrder(
		t, admin, customerID, creditWarehouseID, creditMaterialID, creditTaxID,
		"1", "113.00", true, "stage4e-credit-note",
	)
	settlePayment := admin.mustPost("/finance/payments", map[string]any{
		"payment_type": "receipt",
		"partner_id":   customerID,
		"payment_date": todayUTC(),
		"currency":     "CNY",
		"amount":       "113.00",
		"method":       "bank",
		"reference":    "4E-CREDIT-SETTLE",
		"remark":       "stage4e credit note fixture",
	}, http.StatusCreated)
	admin.mustPost("/finance/payments/"+text(settlePayment, "id")+"/allocate", map[string]any{
		"allocations": []map[string]any{{"invoice_id": creditInvoiceID, "amount": "113.00"}},
	}, http.StatusOK)
	creditReturn := postReturn(t, admin, creditShipmentID, creditShipmentLineID, "1", todayUTC(), "stage4e-credit-note-return")
	creditReturnID := text(creditReturn, "id")
	creditNoteID := text(creditReturn, "credit_note_id")
	if creditReturnID == "" || creditNoteID == "" {
		t.Fatalf("credit-note fixture return missing id/credit_note_id: %v", creditReturn)
	}
	_, _, _, candidateInvoiceID, _ := createShippedOrder(
		t, admin, customerID, creditWarehouseID, creditMaterialID, creditTaxID,
		"1", "113.00", true, "stage4e-credit-candidate",
	)
	admin.mustPost("/finance/credit-notes/"+creditNoteID+"/refunds", map[string]any{
		"refund_date": todayUTC(),
		"amount":      "10.00",
		"method":      "bank",
		"reference":   "4E-REFUND-REF",
		"remark":      "stage4e credit note refund fixture",
	}, http.StatusOK)

	// Purchase return fixture so /purchase/returns and scoped audit filtering
	// are exercised as well.
	purchaseReceiptID, purchaseReceiptLineID, _, _, _ := stage3ICreatePurchaseReceipt(
		t, admin, supplierID, creditWarehouseID, creditMaterialID, creditTaxID,
		"1", "113.00", true, "CNY", "", todayUTC(), todayUTC(), "stage4e-purchase-return",
	)
	purchaseReturn := stage3IPostPurchaseReturn(
		t, admin, purchaseReceiptID, purchaseReceiptLineID, "1", todayUTC(),
		"stage4e purchase return", "stage4e-purchase-return",
	)
	purchaseReturnID := text(purchaseReturn, "id")
	if purchaseReturnID == "" {
		t.Fatalf("purchase return fixture missing id: %v", purchaseReturn)
	}

	orgs := getArray(admin, "/system/orgs", http.StatusOK)
	hq := stage4EFindOrgByCode(orgs, "HQ")
	east := stage4EFindOrgByCode(orgs, "DEPT-EAST")
	if hq == nil || east == nil {
		t.Fatal("demo organizations HQ / DEPT-EAST not found")
	}
	eastID := text(east, "id")

	const (
		roleCode     = "stage4e_field_role"
		username     = "stage4e_field_user"
		userPassword = "Demo@123456"
	)
	roleID := stage4EEnsureRole(t, admin, roleCode, "Stage 4E field role")
	userID := stage4EEnsureUser(t, admin, username, "Stage 4E Field User", eastID, []string{roleID}, userPassword)

	basePermissions := []string{
		"masterdata.partner.read",
		"masterdata.partner.write",
		"masterdata.material.read",
		"finance.invoice.read",
		"finance.invoice.write",
		"finance.payment.read",
		"finance.payment.write",
		"finance.credit_note.apply",
		"inventory.balance.read",
		"inventory.transaction.read",
		"inventory.cost.read",
		"sales.shipment.read",
		"sales.return.read",
		"purchase.return.read",
		"system.user.read",
		"system.user.write",
		"system.audit.read",
	}
	stage4ESetRolePermissions(t, admin, roleID, basePermissions)

	// Remove any stale policies/rules left by a previous run on the same DB.
	for _, policy := range stage4EListPolicies(t, admin) {
		subjectType := text(policy, "subject_type")
		subjectID := text(policy, "subject_id")
		if (subjectType == "role" && subjectID == roleID) || (subjectType == "user" && subjectID == userID) ||
			(subjectType == "org" && subjectID == eastID) {
			stage4EDeletePolicy(t, admin, text(policy, "id"))
		}
	}
	for _, rule := range stage4EObjects(t, mustRawArray(t, admin, "/system/data-scope/rules")) {
		subjectType := text(rule, "subject_type")
		subjectID := text(rule, "subject_id")
		if (subjectType == "role" && subjectID == roleID) || (subjectType == "user" && subjectID == userID) ||
			(subjectType == "org" && subjectID == eastID) {
			stage4EMustDo(t, admin, http.MethodDelete,
				"/system/data-scope/rules/"+subjectType+"/"+subjectID, nil, http.StatusOK)
		}
	}

	custom := newClient(t).login(username, userPassword)

	partnerCode := stage4BUnique("4E-PARTNER")
	partner := admin.mustPost("/masterdata/partners", map[string]any{
		"code": partnerCode, "name": "Stage 4E Partner", "type": "customer", "category": "test",
		"contact": "Field Tester", "phone": "13800001111", "email": "field@example.com",
		"address": "Stage 4E Address", "tax_no": "TAX4E001",
	}, http.StatusCreated)
	partnerID := text(partner, "id")

	demoDept := findItem(listItems(admin, "/system/users?keyword=demo_dept&page_size=20", http.StatusOK), "username", "demo_dept")
	demoCompany := findItem(listItems(admin, "/system/users?keyword=demo_company&page_size=20", http.StatusOK), "username", "demo_company")
	if demoDept == nil || demoCompany == nil {
		t.Fatal("demo users demo_dept / demo_company not found")
	}
	demoDeptID := text(demoDept, "id")
	demoCompanyID := text(demoCompany, "id")

	// Create a cost adjustment as admin so line-level cost filtering can be asserted.
	demoBalances := listItems(admin, "/inventory/balances?page_size=20", http.StatusOK)
	if len(demoBalances) == 0 {
		t.Fatal("demo inventory balances not found for cost adjustment setup")
	}
	adjustment := stage4CPostAdjustment(t, admin, stage4CAdjustmentBody(
		text(demoBalances[0], "warehouse_id"), text(demoBalances[0], "material_id"),
		todayUTC(), stage4BUnique("stage4e-cost"),
		stage4COffset(t, text(demoBalances[0], "avg_cost"), 0.01),
	), "")
	adjustmentID := text(adjustment, "id")

	payments := listItems(admin, "/finance/payments?page_size=20", http.StatusOK)
	if len(payments) == 0 {
		t.Fatal("demo payments not found")
	}
	paymentID := text(payments[0], "id")

	t.Run("initial data scope and field catalog validation", func(t *testing.T) {
		effective, _ := stage4EMustDo(t, admin, http.MethodGet, "/system/data-scope/users/"+userID, nil, http.StatusOK)
		if text(effective, "effective_scope") != "self" || text(effective, "effective_source") != "default" {
			t.Fatalf("initial effective scope = %v, want self/default", effective)
		}
		if text(effective, "primary_org_id") != eastID || !stage4EContainsString(stage4CStringArray(t, effective, "roles"), roleCode) {
			t.Fatalf("initial effective metadata = %v, want primary_org_id east and role %s", effective, roleCode)
		}
		primaryOrg, ok := effective["primary_org"].(map[string]any)
		if !ok || text(primaryOrg, "code") != "DEPT-EAST" {
			t.Fatalf("initial primary_org = %v, want DEPT-EAST", effective["primary_org"])
		}
		stage4EExpectError(t, admin, http.MethodGet, "/system/data-scope/users/not-a-uuid", nil, http.StatusBadRequest, "BAD_REQUEST")
		stage4EExpectError(t, admin, http.MethodGet, "/system/users/not-a-uuid/roles", nil, http.StatusBadRequest, "BAD_REQUEST")
		stage4EExpectError(t, admin, http.MethodPut, "/system/roles/not-a-uuid", map[string]any{
			"code": "bad-id", "name": "Bad ID",
		}, http.StatusBadRequest, "BAD_REQUEST")
		stage4EExpectError(t, admin, http.MethodDelete, "/system/field-policies/not-a-uuid", nil, http.StatusBadRequest, "BAD_REQUEST")

		demoCompanyEffective, _ := stage4EMustDo(t, admin, http.MethodGet, "/system/data-scope/users/"+demoCompanyID, nil, http.StatusOK)
		if text(demoCompanyEffective, "effective_scope") != "company" || text(demoCompanyEffective, "effective_source") != "membership" {
			t.Fatalf("demo_company effective scope = %v, want company/membership", demoCompanyEffective)
		}

		subjects, _ := stage4EMustDo(t, admin, http.MethodGet, "/system/permission-subjects", nil, http.StatusOK)
		if len(stage4EArrayField(t, subjects, "roles")) == 0 || len(stage4EArrayField(t, subjects, "users")) == 0 ||
			len(stage4EArrayField(t, subjects, "organizations")) == 0 {
			t.Fatalf("permission-subjects empty: %v", subjects)
		}
		stage4EExpectError(t, custom, http.MethodGet, "/system/permission-subjects", nil, http.StatusForbidden, "FORBIDDEN")

		items, _ := stage4EMustArray(t, admin, http.MethodGet, "/system/field-policies/catalog", nil, http.StatusOK)
		byKey := make(map[string]map[string]any, len(items))
		for _, item := range items {
			key := text(item, "resource") + "." + text(item, "field")
			byKey[key] = item
			if text(item, "default_read_mode") != "deny" || stage4BBool(t, item, "default_write_allowed") {
				t.Fatalf("catalog defaults for %s = %v, want deny/false", key, item)
			}
		}
		for _, key := range []string{
			"masterdata.partner.phone", "masterdata.partner.email", "masterdata.partner.tax_no",
			"masterdata.material.barcode",
			"finance.invoice.net_amount", "finance.invoice.tax_amount", "finance.invoice.total_amount",
			"finance.invoice.vat_invoice_no", "finance.invoice.buyer_tax_no", "finance.invoice.seller_tax_no",
			"finance.payment.amount", "finance.payment.reference",
			"inventory.balance.avg_cost", "inventory.transaction.unit_cost", "inventory.transaction.amount",
			"inventory.cost_adjustment.total_amount", "system.user.email",
		} {
			if byKey[key] == nil {
				t.Fatalf("field catalog missing %s", key)
			}
		}

		stage4EExpectError(t, custom, http.MethodGet, "/system/field-policies/catalog", nil, http.StatusForbidden, "FORBIDDEN")
		stage4EExpectError(t, custom, http.MethodGet, "/system/field-policies", nil, http.StatusForbidden, "FORBIDDEN")
		stage4EExpectError(t, custom, http.MethodPut, "/system/field-policies", map[string]any{
			"subject_type": "role", "subject_id": roleID, "resource": "masterdata.partner",
			"field": "phone", "read_mode": "allow", "write_allowed": true,
		}, http.StatusForbidden, "FORBIDDEN")

		stage4EExpectError(t, admin, http.MethodPut, "/system/field-policies", map[string]any{
			"subject_type": "role", "subject_id": roleID, "resource": "masterdata.partner",
			"field": "unknown", "read_mode": "allow", "write_allowed": false,
		}, http.StatusBadRequest, "BAD_REQUEST")
		stage4EExpectError(t, admin, http.MethodPut, "/system/field-policies", map[string]any{
			"subject_type": "role", "subject_id": roleID, "resource": "masterdata.partner",
			"field": "phone", "read_mode": "owner", "write_allowed": false,
		}, http.StatusBadRequest, "BAD_REQUEST")
		stage4EExpectError(t, admin, http.MethodPut, "/system/field-policies", map[string]any{
			"subject_type": "team", "subject_id": roleID, "resource": "masterdata.partner",
			"field": "phone", "read_mode": "allow", "write_allowed": false,
		}, http.StatusBadRequest, "BAD_REQUEST")
		stage4EExpectError(t, admin, http.MethodPut, "/system/field-policies", map[string]any{
			"subject_type": "user", "subject_id": "not-a-uuid", "resource": "masterdata.partner",
			"field": "phone", "read_mode": "allow", "write_allowed": false,
		}, http.StatusBadRequest, "BAD_REQUEST")
		stage4EExpectError(t, admin, http.MethodPut, "/system/field-policies", map[string]any{
			"subject_type": "user", "subject_id": "11111111-1111-1111-1111-111111111111",
			"resource": "masterdata.partner", "field": "phone", "read_mode": "allow", "write_allowed": false,
		}, http.StatusNotFound, "NOT_FOUND")

		loginData, _ := stage4EMustDo(t, newClient(t), http.MethodPost, "/auth/login", map[string]any{
			"username": username, "password": userPassword,
		}, http.StatusOK)
		if loginData["permission_version"] == nil {
			t.Fatalf("login response missing permission_version: %v", loginData)
		}
		if len(stage4EArrayField(t, loginData, "field_access")) != len(items) {
			t.Fatalf("login field_access len = %d, want %d", len(stage4EArrayField(t, loginData, "field_access")), len(items))
		}
		refreshData, _ := stage4EMustDo(t, newClient(t), http.MethodPost, "/auth/refresh", map[string]any{
			"refresh_token": text(loginData, "refresh_token"),
		}, http.StatusOK)
		if refreshData["permission_version"] == nil || len(stage4EArrayField(t, refreshData, "field_access")) != len(items) {
			t.Fatalf("refresh response missing permission metadata: %v", refreshData)
		}
		stage4EVersion(t, custom)

		// Data scope role all: effective on next request without re-login.
		// Uppercase UUID input must canonicalize to the stored role ID.
		rule, _ := stage4EMustDo(t, admin, http.MethodPut, "/system/data-scope/rules", map[string]any{
			"subject_type": "role", "subject_id": strings.ToUpper(roleID), "data_scope": "all",
		}, http.StatusOK)
		if text(rule, "data_scope") != "all" || text(rule, "subject_code") != roleCode || text(rule, "subject_id") != roleID {
			t.Fatalf("upserted role rule = %v", rule)
		}
		listed := listItems(custom, "/masterdata/partners?keyword="+url.QueryEscape(partnerCode)+"&page_size=20", http.StatusOK)
		if findItem(listed, "id", partnerID) == nil {
			t.Fatalf("custom user cannot see admin-created partner after role all scope: %v", listed)
		}
	})

	t.Run("management subject options decoupled from unrelated read permissions", func(t *testing.T) {
		scopeRoleID := stage4EEnsureRole(t, admin, "stage4e_scope_reader", "Stage 4E scope reader")
		stage4ESetRolePermissions(t, admin, scopeRoleID, []string{"system.data_scope.read"})
		_ = stage4EEnsureUser(t, admin, "stage4e_scope_reader", "Stage 4E Scope Reader", eastID, []string{scopeRoleID}, userPassword)
		scopeClient := newClient(t).login("stage4e_scope_reader", userPassword)

		subjects, _ := stage4EMustDo(t, scopeClient, http.MethodGet, "/system/permission-subjects", nil, http.StatusOK)
		if len(stage4EArrayField(t, subjects, "roles")) == 0 || len(stage4EArrayField(t, subjects, "users")) == 0 ||
			len(stage4EArrayField(t, subjects, "organizations")) == 0 {
			t.Fatalf("data-scope reader subjects = %v", subjects)
		}
		stage4EMustArray(t, scopeClient, http.MethodGet, "/system/data-scope/rules", nil, http.StatusOK)
		stage4EExpectError(t, scopeClient, http.MethodGet, "/system/users", nil, http.StatusForbidden, "FORBIDDEN")
		stage4EExpectError(t, scopeClient, http.MethodGet, "/system/roles", nil, http.StatusForbidden, "FORBIDDEN")
		stage4EExpectError(t, scopeClient, http.MethodGet, "/system/field-policies/catalog", nil, http.StatusForbidden, "FORBIDDEN")
	})

	// Reload admin views used by field checks.
	adminPartner := admin.mustGet("/masterdata/partners/"+partnerID, http.StatusOK)
	adminMaterial := findItem(listItems(admin, "/masterdata/materials?keyword=MAT-DEMO-004&page_size=20", http.StatusOK), "code", "MAT-DEMO-004")
	if adminMaterial == nil {
		t.Fatal("demo material MAT-DEMO-004 not found")
	}
	adminInvoices := listItems(admin, "/finance/invoices?page_size=20", http.StatusOK)
	if len(adminInvoices) == 0 {
		t.Fatal("demo invoices not found")
	}
	adminInvoice := adminInvoices[0]
	adminInvoiceID := text(adminInvoice, "id")
	adminBalances := listItems(admin, "/inventory/balances?page_size=20", http.StatusOK)
	if len(adminBalances) == 0 {
		t.Fatal("demo inventory balances not found")
	}
	adminTransactions := listItems(admin, "/inventory/transactions?page_size=20", http.StatusOK)
	if len(adminTransactions) == 0 {
		t.Fatal("demo inventory transactions not found")
	}

	t.Run("default deny hides fields from API responses", func(t *testing.T) {
		stage4ERequirePresent(t, adminPartner, "phone", "email", "tax_no")
		stage4ERequirePresent(t, adminMaterial, "barcode")
		stage4ERequirePresent(t, adminInvoice, "net_amount", "tax_amount", "total_amount", "vat_invoice_no", "buyer_tax_no", "seller_tax_no", "base_total_amount", "exchange_rate")
		stage4ERequirePresent(t, adminBalances[0], "avg_cost")
		stage4ERequirePresent(t, adminTransactions[0], "unit_cost", "amount")

		customPartner := findItem(listItems(custom, "/masterdata/partners?keyword="+url.QueryEscape(partnerCode)+"&page_size=20", http.StatusOK), "id", partnerID)
		if customPartner == nil {
			t.Fatal("custom user partner list missing partner")
		}
		stage4ERequireAbsent(t, customPartner, "phone", "email", "tax_no")
		customPartnerDetail := custom.mustGet("/masterdata/partners/"+partnerID, http.StatusOK)
		stage4ERequireAbsent(t, customPartnerDetail, "phone", "email", "tax_no")

		// Keyword search must not become a match/no-match oracle for protected columns.
		if found := findItem(listItems(admin, "/masterdata/partners?keyword=13800001111&page_size=20", http.StatusOK), "id", partnerID); found == nil {
			t.Fatal("admin phone keyword search should find partner")
		}
		if found := findItem(listItems(custom, "/masterdata/partners?keyword=13800001111&page_size=20", http.StatusOK), "id", partnerID); found != nil {
			t.Fatal("phone keyword search leaked protected partner phone to denied user")
		}

		customMaterial := findItem(listItems(custom, "/masterdata/materials?keyword=MAT-DEMO-004&page_size=20", http.StatusOK), "code", "MAT-DEMO-004")
		if customMaterial == nil {
			t.Fatal("custom user material list missing MAT-DEMO-004")
		}
		stage4ERequireAbsent(t, customMaterial, "barcode")

		customInvoices := listItems(custom, "/finance/invoices?page_size=20", http.StatusOK)
		if len(customInvoices) == 0 {
			t.Fatal("custom user invoice list is empty after role all scope")
		}
		stage4ERequireAbsent(t, customInvoices[0], "net_amount", "tax_amount", "total_amount", "base_net_amount",
			"base_tax_amount", "base_total_amount", "paid_amount", "outstanding_amount", "credited_amount",
			"exchange_rate", "vat_invoice_no", "buyer_tax_no", "seller_tax_no")
		customInvoiceDetail := custom.mustGet("/finance/invoices/"+adminInvoiceID, http.StatusOK)
		stage4ERequireAbsent(t, customInvoiceDetail, "net_amount", "tax_amount", "total_amount", "base_total_amount",
			"paid_amount", "outstanding_amount", "credited_amount", "exchange_rate", "vat_invoice_no", "buyer_tax_no", "seller_tax_no")

		customBalances := listItems(custom, "/inventory/balances?page_size=20", http.StatusOK)
		if len(customBalances) == 0 {
			t.Fatal("custom user balance list is empty after role all scope")
		}
		stage4ERequireAbsent(t, customBalances[0], "avg_cost")

		customTransactions := listItems(custom, "/inventory/transactions?page_size=20", http.StatusOK)
		if len(customTransactions) == 0 {
			t.Fatal("custom user transaction list is empty after role all scope")
		}
		stage4ERequireAbsent(t, customTransactions[0], "unit_cost", "amount")

		// Sales shipment/return and purchase return cost/credit-note fields are
		// filtered with scoped keys; sales document amounts stay visible.
		adminShipment := findItem(listItems(admin, "/sales/shipments?page_size=200", http.StatusOK), "id", creditShipmentID)
		if adminShipment == nil {
			t.Fatal("admin shipment list missing fixture shipment")
		}
		stage4ERequirePresent(t, adminShipment, "total_cost")
		adminShipmentLines := stage4EArrayField(t, adminShipment, "lines")
		if len(adminShipmentLines) == 0 {
			t.Fatal("admin fixture shipment has no lines")
		}
		stage4ERequirePresent(t, adminShipmentLines[0], "unit_cost", "cost_amount")

		customShipment := findItem(listItems(custom, "/sales/shipments?page_size=200", http.StatusOK), "id", creditShipmentID)
		if customShipment == nil {
			t.Fatal("custom user shipment list missing fixture shipment")
		}
		stage4ERequireAbsent(t, customShipment, "total_cost")
		stage4ERequirePresent(t, customShipment, "total_amount")
		customShipmentLines := stage4EArrayField(t, customShipment, "lines")
		if len(customShipmentLines) == 0 {
			t.Fatal("custom fixture shipment has no lines")
		}
		stage4ERequireAbsent(t, customShipmentLines[0], "unit_cost", "cost_amount")

		adminSalesReturn := admin.mustGet("/sales/returns/"+creditReturnID, http.StatusOK)
		stage4ERequirePresent(t, adminSalesReturn, "cost_amount", "credit_note_amount", "credit_note_applied_amount", "credit_note_remaining_amount")
		customSalesReturn := custom.mustGet("/sales/returns/"+creditReturnID, http.StatusOK)
		stage4ERequireAbsent(t, customSalesReturn, "cost_amount", "credit_note_amount", "credit_note_applied_amount", "credit_note_remaining_amount")
		stage4ERequirePresent(t, customSalesReturn, "total_amount", "credit_note_status")
		customSalesReturnLines := stage4EArrayField(t, customSalesReturn, "lines")
		if len(customSalesReturnLines) == 0 {
			t.Fatal("custom sales return detail has no lines")
		}
		stage4ERequireAbsent(t, customSalesReturnLines[0], "unit_cost", "cost_amount")

		adminPurchaseReturn := admin.mustGet("/purchase/returns/"+purchaseReturnID, http.StatusOK)
		stage4ERequirePresent(t, adminPurchaseReturn, "cost_amount", "credit_note_amount", "credit_note_applied_amount", "credit_note_remaining_amount")
		customPurchaseReturn := custom.mustGet("/purchase/returns/"+purchaseReturnID, http.StatusOK)
		stage4ERequireAbsent(t, customPurchaseReturn, "cost_amount", "credit_note_amount", "credit_note_applied_amount", "credit_note_remaining_amount")
		stage4ERequirePresent(t, customPurchaseReturn, "total_amount", "credit_note_status")
		customPurchaseReturnLines := stage4EArrayField(t, customPurchaseReturn, "lines")
		if len(customPurchaseReturnLines) == 0 {
			t.Fatal("custom purchase return detail has no lines")
		}
		stage4ERequireAbsent(t, customPurchaseReturnLines[0], "unit_cost", "cost_amount")

		adminValuation := admin.mustGet("/inventory/valuation?page_size=20", http.StatusOK)
		if len(stage4CItems(t, adminValuation, "items")) == 0 {
			t.Fatal("demo inventory valuation is empty")
		}
		customValuation := custom.mustGet("/inventory/valuation?page_size=20", http.StatusOK)
		valuationItems := stage4CItems(t, customValuation, "items")
		if len(valuationItems) == 0 {
			t.Fatal("custom user valuation is empty")
		}
		stage4ERequireAbsent(t, valuationItems[0], "avg_cost", "value")
		stage4ERequireAbsent(t, customValuation, "total_value")

		adminPayment := admin.mustGet("/finance/payments/"+paymentID, http.StatusOK)
		stage4ERequirePresent(t, adminPayment, "amount", "base_amount", "allocated_amount", "base_allocated_amount",
			"unallocated_amount", "exchange_rate", "reference")
		customPayments := listItems(custom, "/finance/payments?page_size=20", http.StatusOK)
		if len(customPayments) == 0 {
			t.Fatal("custom user payment list is empty after role all scope")
		}
		stage4ERequireAbsent(t, customPayments[0], "amount", "base_amount", "allocated_amount", "base_allocated_amount",
			"unallocated_amount", "exchange_rate", "reference")
		customPayment := custom.mustGet("/finance/payments/"+paymentID, http.StatusOK)
		stage4ERequireAbsent(t, customPayment, "amount", "base_amount", "allocated_amount", "base_allocated_amount",
			"unallocated_amount", "exchange_rate", "reference")

		adminCreditNote := admin.mustGet("/finance/credit-notes/"+creditNoteID, http.StatusOK)
		stage4ERequirePresent(t, adminCreditNote, "amount", "base_amount", "remaining_amount", "exchange_rate")
		adminCreditRefunds := stage4EArrayField(t, adminCreditNote, "refunds")
		if len(adminCreditRefunds) == 0 || text(adminCreditRefunds[0], "reference") != "4E-REFUND-REF" || text(adminCreditRefunds[0], "amount") != "10.0000" {
			t.Fatalf("admin credit note refunds = %v, want reference and amount", adminCreditRefunds)
		}
		adminCandidates, _ := stage4EMustArray(t, admin, http.MethodGet, "/finance/credit-notes/"+creditNoteID+"/allocation-candidates", nil, http.StatusOK)
		if findItem(adminCandidates, "id", candidateInvoiceID) == nil {
			t.Fatalf("admin credit note candidates missing open invoice %s: %v", candidateInvoiceID, adminCandidates)
		}
		customCreditNote := findItem(listItems(custom, "/finance/credit-notes?partner_id="+customerID+"&page_size=200", http.StatusOK), "id", creditNoteID)
		if customCreditNote == nil {
			t.Fatal("custom user credit note list missing fixture credit note")
		}
		stage4ERequireAbsent(t, customCreditNote, "amount", "base_amount", "applied_amount", "applied_base_amount",
			"refunded_amount", "refunded_base_amount", "remaining_amount", "remaining_base_amount", "exchange_rate")
		customCreditDetail := custom.mustGet("/finance/credit-notes/"+creditNoteID, http.StatusOK)
		stage4ERequireAbsent(t, customCreditDetail, "amount", "base_amount", "applied_amount", "applied_base_amount",
			"refunded_amount", "refunded_base_amount", "remaining_amount", "remaining_base_amount", "exchange_rate")
		customCreditRefunds := stage4EArrayField(t, customCreditDetail, "refunds")
		if len(customCreditRefunds) == 0 {
			t.Fatal("custom credit note detail missing refund rows")
		}
		stage4ERequireAbsent(t, customCreditRefunds[0], "amount", "base_amount", "cash_base_amount", "fx_adjustment", "reference")
		customCandidates, _ := stage4EMustArray(t, custom, http.MethodGet, "/finance/credit-notes/"+creditNoteID+"/allocation-candidates", nil, http.StatusOK)
		if len(customCandidates) == 0 {
			t.Fatal("custom credit note candidates empty after role all scope")
		}
		for _, candidate := range customCandidates {
			stage4ERequireAbsent(t, candidate, "net_amount", "tax_amount", "total_amount", "base_total_amount",
				"paid_amount", "outstanding_amount", "exchange_rate", "vat_invoice_no", "buyer_tax_no", "seller_tax_no")
		}
		customRefundAudit := stage4EFindAudit(t, custom, "finance.credit_note.refund", creditNoteID)
		if customRefundAudit == nil {
			t.Fatal("finance.credit_note.refund audit log not found for custom user")
		}
		filteredRefundAfter := stage4EDecodeJSONField(t, customRefundAudit, "after_data")
		stage4ERequireAbsent(t, filteredRefundAfter, "amount", "remaining_amount", "exchange_rate")
		rawFilteredRefunds, ok := filteredRefundAfter["refunds"].([]any)
		if !ok || len(rawFilteredRefunds) == 0 {
			t.Fatalf("filtered credit note audit refunds = %v, want one row", filteredRefundAfter["refunds"])
		}
		filteredRefundMap, ok := rawFilteredRefunds[0].(map[string]any)
		if !ok {
			t.Fatalf("filtered credit note audit refund row = %T", rawFilteredRefunds[0])
		}
		stage4ERequireAbsent(t, filteredRefundMap, "amount", "base_amount", "reference")

		adminAdjustment := admin.mustGet("/inventory/cost-adjustments/"+adjustmentID, http.StatusOK)
		stage4ERequirePresent(t, adminAdjustment, "total_amount")
		adminAdjustmentLines := stage4EArrayField(t, adminAdjustment, "lines")
		if len(adminAdjustmentLines) == 0 {
			t.Fatal("admin cost adjustment has no lines")
		}
		stage4ERequirePresent(t, adminAdjustmentLines[0], "old_avg_cost", "new_avg_cost", "old_value", "new_value", "amount")
		customAdjustment := custom.mustGet("/inventory/cost-adjustments/"+adjustmentID, http.StatusOK)
		stage4ERequireAbsent(t, customAdjustment, "total_amount")
		customAdjustmentLines := stage4EArrayField(t, customAdjustment, "lines")
		if len(customAdjustmentLines) == 0 {
			t.Fatal("custom cost adjustment has no lines")
		}
		stage4ERequireAbsent(t, customAdjustmentLines[0], "old_avg_cost", "new_avg_cost", "old_value", "new_value", "amount")
		stage4ERequirePresent(t, customAdjustmentLines[0], "remark")

		customUsers := listItems(custom, "/system/users?keyword="+url.QueryEscape(username)+"&page_size=20", http.StatusOK)
		customUser := findItem(customUsers, "username", username)
		if customUser == nil {
			t.Fatal("custom user list missing self")
		}
		stage4ERequireAbsent(t, customUser, "email")
		if found := findItem(listItems(admin, "/system/users?keyword="+url.QueryEscape("demo-dept@example.com")+"&page_size=20", http.StatusOK), "id", demoDeptID); found == nil {
			t.Fatal("admin email keyword search should find demo_dept")
		}
		if found := findItem(listItems(custom, "/system/users?keyword="+url.QueryEscape("demo-dept@example.com")+"&page_size=20", http.StatusOK), "id", demoDeptID); found != nil {
			t.Fatal("email keyword search leaked protected user email to denied user")
		}

		// Audit snapshots are filtered per resource type.
		adminAudit := stage4EFindAudit(t, admin, "partner.create", partnerID)
		if adminAudit == nil {
			t.Fatal("partner.create audit log not found for admin")
		}
		adminAuditAfter := stage4EDecodeJSONField(t, adminAudit, "after_data")
		stage4ERequirePresent(t, adminAuditAfter, "phone", "email", "tax_no")
		customAudit := stage4EFindAudit(t, custom, "partner.create", partnerID)
		if customAudit == nil {
			t.Fatal("partner.create audit log not found for custom user")
		}
		customAuditAfter := stage4EDecodeJSONField(t, customAudit, "after_data")
		stage4ERequireAbsent(t, customAuditAfter, "phone", "email", "tax_no")
		stage4ERequirePresent(t, customAuditAfter, "code", "name")

		// Sales/purchase document audit snapshots use the same scoped keys.
		customShipmentAudit := stage4EFindAudit(t, custom, "sales.shipment.create", creditShipmentID)
		if customShipmentAudit == nil {
			t.Fatal("sales.shipment.create audit log not found for custom user")
		}
		customShipmentAfter := stage4EDecodeJSONField(t, customShipmentAudit, "after_data")
		stage4ERequireAbsent(t, customShipmentAfter, "total_cost")
		stage4ERequirePresent(t, customShipmentAfter, "total_amount")
		customShipmentAuditLines := stage4EArrayField(t, customShipmentAfter, "lines")
		if len(customShipmentAuditLines) == 0 {
			t.Fatal("sales shipment audit snapshot has no lines")
		}
		stage4ERequireAbsent(t, customShipmentAuditLines[0], "unit_cost", "cost_amount")

		customReturnAudit := stage4EFindAudit(t, custom, "sales.return.create", creditReturnID)
		if customReturnAudit == nil {
			t.Fatal("sales.return.create audit log not found for custom user")
		}
		customReturnAfter := stage4EDecodeJSONField(t, customReturnAudit, "after_data")
		stage4ERequireAbsent(t, customReturnAfter, "cost_amount", "credit_note_amount", "credit_note_applied_amount", "credit_note_remaining_amount")
		stage4ERequirePresent(t, customReturnAfter, "total_amount", "credit_note_status")

		customPurchaseReturnAudit := stage4EFindAudit(t, custom, "purchase.return.create", purchaseReturnID)
		if customPurchaseReturnAudit == nil {
			t.Fatal("purchase.return.create audit log not found for custom user")
		}
		customPurchaseReturnAfter := stage4EDecodeJSONField(t, customPurchaseReturnAudit, "after_data")
		stage4ERequireAbsent(t, customPurchaseReturnAfter, "cost_amount", "credit_note_amount", "credit_note_applied_amount", "credit_note_remaining_amount")
		stage4ERequirePresent(t, customPurchaseReturnAfter, "total_amount", "credit_note_status")

		access := stage4EFieldAccess(t, custom, "masterdata.partner", "phone")
		if text(access, "read_mode") != "deny" || stage4BBool(t, access, "write_allowed") || !stage4BBool(t, access, "write_protected") {
			t.Fatalf("default field access = %v, want deny/false/write_protected", access)
		}
		readOnlyAccess := stage4EFieldAccess(t, custom, "inventory.balance", "avg_cost")
		if stage4BBool(t, readOnlyAccess, "write_protected") {
			t.Fatalf("avg_cost write_protected = true, want false: %v", readOnlyAccess)
		}
	})

	t.Run("allow mask deny and write enforcement", func(t *testing.T) {
		versionBefore := stage4EVersion(t, custom)

		policies := []map[string]any{
			stage4EUpsertPolicy(t, admin, "role", roleID, "masterdata.partner", "phone", "allow", false),
			stage4EUpsertPolicy(t, admin, "role", roleID, "masterdata.partner", "email", "mask", false),
			stage4EUpsertPolicy(t, admin, "role", roleID, "masterdata.partner", "tax_no", "deny", false),
			stage4EUpsertPolicy(t, admin, "role", roleID, "masterdata.material", "barcode", "mask", false),
			stage4EUpsertPolicy(t, admin, "role", roleID, "finance.invoice", "total_amount", "mask", false),
			stage4EUpsertPolicy(t, admin, "role", roleID, "finance.invoice", "tax_amount", "deny", false),
			stage4EUpsertPolicy(t, admin, "role", roleID, "finance.invoice", "vat_invoice_no", "allow", false),
			stage4EUpsertPolicy(t, admin, "role", roleID, "finance.invoice", "buyer_tax_no", "allow", false),
			stage4EUpsertPolicy(t, admin, "role", roleID, "finance.invoice", "seller_tax_no", "allow", false),
			stage4EUpsertPolicy(t, admin, "role", roleID, "finance.payment", "amount", "mask", false),
			stage4EUpsertPolicy(t, admin, "role", roleID, "finance.payment", "reference", "mask", false),
			stage4EUpsertPolicy(t, admin, "role", roleID, "inventory.balance", "avg_cost", "mask", false),
			stage4EUpsertPolicy(t, admin, "role", roleID, "inventory.transaction", "unit_cost", "mask", false),
			stage4EUpsertPolicy(t, admin, "role", roleID, "inventory.transaction", "amount", "deny", false),
			stage4EUpsertPolicy(t, admin, "role", roleID, "inventory.cost_adjustment", "total_amount", "mask", false),
			stage4EUpsertPolicy(t, admin, "role", roleID, "system.user", "email", "mask", false),
		}
		for _, policy := range policies {
			if text(policy, "subject_code") != roleCode {
				t.Fatalf("policy response subject_code = %q, want %q: %v", text(policy, "subject_code"), roleCode, policy)
			}
		}

		versionAfter := stage4EVersion(t, custom)
		if versionAfter <= versionBefore {
			t.Fatalf("permission_version did not increase after field policy upsert: before=%d after=%d", versionBefore, versionAfter)
		}

		if access := stage4EFieldAccess(t, custom, "masterdata.partner", "phone"); text(access, "read_mode") != "allow" {
			t.Fatalf("phone field access = %v, want allow", access)
		}
		if access := stage4EFieldAccess(t, custom, "masterdata.partner", "email"); text(access, "read_mode") != "mask" {
			t.Fatalf("email field access = %v, want mask", access)
		}
		if access := stage4EFieldAccess(t, custom, "masterdata.partner", "tax_no"); text(access, "read_mode") != "deny" {
			t.Fatalf("tax_no field access = %v, want deny", access)
		}
		if access := stage4EFieldAccess(t, custom, "finance.invoice", "total_amount"); text(access, "read_mode") != "mask" {
			t.Fatalf("invoice total_amount field access = %v, want mask", access)
		}

		customPartner := findItem(listItems(custom, "/masterdata/partners?keyword="+url.QueryEscape(partnerCode)+"&page_size=20", http.StatusOK), "id", partnerID)
		if customPartner == nil {
			t.Fatal("custom partner missing after policy update")
		}
		if text(customPartner, "phone") != "13800001111" {
			t.Fatalf("allowed phone = %q, want real value", text(customPartner, "phone"))
		}
		if text(customPartner, "email") != "***" {
			t.Fatalf("masked email = %q, want ***", text(customPartner, "email"))
		}
		stage4ERequireAbsent(t, customPartner, "tax_no")

		customMaterial := findItem(listItems(custom, "/masterdata/materials?keyword=MAT-DEMO-004&page_size=20", http.StatusOK), "code", "MAT-DEMO-004")
		if text(customMaterial, "barcode") != "***" {
			t.Fatalf("masked material barcode = %q, want ***", text(customMaterial, "barcode"))
		}

		customInvoiceDetail := custom.mustGet("/finance/invoices/"+adminInvoiceID, http.StatusOK)
		if text(customInvoiceDetail, "total_amount") != "***" {
			t.Fatalf("masked invoice total_amount = %q, want ***", text(customInvoiceDetail, "total_amount"))
		}
		for _, key := range []string{"base_total_amount", "paid_amount", "outstanding_amount", "credited_amount", "exchange_rate"} {
			if text(customInvoiceDetail, key) != "***" {
				t.Fatalf("masked invoice derived %s = %q, want ***", key, text(customInvoiceDetail, key))
			}
		}
		stage4ERequireAbsent(t, customInvoiceDetail, "tax_amount", "net_amount", "base_net_amount", "base_tax_amount")
		stage4ERequirePresent(t, customInvoiceDetail, "vat_invoice_no", "buyer_tax_no", "seller_tax_no")
		if text(customInvoiceDetail, "vat_invoice_no") != text(admin.mustGet("/finance/invoices/"+adminInvoiceID, http.StatusOK), "vat_invoice_no") {
			t.Fatal("allowed vat_invoice_no does not match admin value")
		}

		customBalances := listItems(custom, "/inventory/balances?page_size=20", http.StatusOK)
		if text(customBalances[0], "avg_cost") != "***" {
			t.Fatalf("masked balance avg_cost = %q, want ***", text(customBalances[0], "avg_cost"))
		}
		customTransactions := listItems(custom, "/inventory/transactions?page_size=20", http.StatusOK)
		if text(customTransactions[0], "unit_cost") != "***" {
			t.Fatalf("masked transaction unit_cost = %q, want ***", text(customTransactions[0], "unit_cost"))
		}
		stage4ERequireAbsent(t, customTransactions[0], "amount")

		customPayment := custom.mustGet("/finance/payments/"+paymentID, http.StatusOK)
		for _, key := range []string{"amount", "base_amount", "allocated_amount", "base_allocated_amount", "unallocated_amount", "exchange_rate", "reference"} {
			if text(customPayment, key) != "***" {
				t.Fatalf("masked payment %s = %q, want ***", key, text(customPayment, key))
			}
		}
		customPaymentList := listItems(custom, "/finance/payments?page_size=20", http.StatusOK)
		if len(customPaymentList) == 0 || text(customPaymentList[0], "amount") != "***" || text(customPaymentList[0], "reference") != "***" {
			t.Fatalf("masked payment list = %v", customPaymentList)
		}

		maskedCreditNote := custom.mustGet("/finance/credit-notes/"+creditNoteID, http.StatusOK)
		for _, key := range []string{"amount", "base_amount", "applied_amount", "refunded_amount", "remaining_amount", "exchange_rate"} {
			if text(maskedCreditNote, key) != "***" {
				t.Fatalf("masked credit note %s = %q, want ***", key, text(maskedCreditNote, key))
			}
		}
		maskedRefunds := stage4EArrayField(t, maskedCreditNote, "refunds")
		if len(maskedRefunds) == 0 || text(maskedRefunds[0], "reference") != "***" || text(maskedRefunds[0], "amount") != "***" || text(maskedRefunds[0], "base_amount") != "***" {
			t.Fatalf("masked credit note refunds = %v", maskedRefunds)
		}
		maskedCandidates, _ := stage4EMustArray(t, custom, http.MethodGet, "/finance/credit-notes/"+creditNoteID+"/allocation-candidates", nil, http.StatusOK)
		if len(maskedCandidates) == 0 || text(maskedCandidates[0], "total_amount") != "***" || text(maskedCandidates[0], "vat_invoice_no") == "***" {
			t.Fatalf("masked credit note candidates = %v", maskedCandidates)
		}
		stage4ERequireAbsent(t, maskedCandidates[0], "net_amount", "tax_amount")
		maskedRefundAudit := stage4EFindAudit(t, custom, "finance.credit_note.refund", creditNoteID)
		if maskedRefundAudit == nil {
			t.Fatal("finance.credit_note.refund audit log not found for masked custom user")
		}
		maskedAuditAfter := stage4EDecodeJSONField(t, maskedRefundAudit, "after_data")
		if text(maskedAuditAfter, "remaining_amount") != "***" {
			t.Fatalf("masked credit note audit remaining_amount = %q, want ***", text(maskedAuditAfter, "remaining_amount"))
		}
		maskedAuditRefunds, ok := maskedAuditAfter["refunds"].([]any)
		if !ok || len(maskedAuditRefunds) == 0 {
			t.Fatalf("masked credit note audit refunds = %v", maskedAuditAfter["refunds"])
		}
		maskedAuditRefund, ok := maskedAuditRefunds[0].(map[string]any)
		if !ok || text(maskedAuditRefund, "reference") != "***" || text(maskedAuditRefund, "amount") != "***" {
			t.Fatalf("masked credit note audit refund = %v", maskedAuditRefunds[0])
		}

		maskedShipment := findItem(listItems(custom, "/sales/shipments?page_size=200", http.StatusOK), "id", creditShipmentID)
		if maskedShipment == nil {
			t.Fatal("masked custom shipment missing")
		}
		stage4ERequireAbsent(t, maskedShipment, "total_cost")
		stage4ERequirePresent(t, maskedShipment, "total_amount")
		maskedShipmentLines := stage4EArrayField(t, maskedShipment, "lines")
		if len(maskedShipmentLines) == 0 || text(maskedShipmentLines[0], "unit_cost") != "***" {
			t.Fatalf("masked shipment lines = %v", maskedShipmentLines)
		}
		stage4ERequireAbsent(t, maskedShipmentLines[0], "cost_amount")

		maskedSalesReturn := custom.mustGet("/sales/returns/"+creditReturnID, http.StatusOK)
		stage4ERequireAbsent(t, maskedSalesReturn, "cost_amount")
		stage4ERequirePresent(t, maskedSalesReturn, "total_amount", "credit_note_status")
		for _, key := range []string{"credit_note_amount", "credit_note_applied_amount", "credit_note_remaining_amount"} {
			if text(maskedSalesReturn, key) != "***" {
				t.Fatalf("masked sales return %s = %q, want ***", key, text(maskedSalesReturn, key))
			}
		}
		maskedSalesReturnLines := stage4EArrayField(t, maskedSalesReturn, "lines")
		if len(maskedSalesReturnLines) == 0 || text(maskedSalesReturnLines[0], "unit_cost") != "***" {
			t.Fatalf("masked sales return lines = %v", maskedSalesReturnLines)
		}
		stage4ERequireAbsent(t, maskedSalesReturnLines[0], "cost_amount")

		maskedPurchaseReturn := custom.mustGet("/purchase/returns/"+purchaseReturnID, http.StatusOK)
		stage4ERequireAbsent(t, maskedPurchaseReturn, "cost_amount")
		stage4ERequirePresent(t, maskedPurchaseReturn, "total_amount", "credit_note_status")
		for _, key := range []string{"credit_note_amount", "credit_note_applied_amount", "credit_note_remaining_amount"} {
			if text(maskedPurchaseReturn, key) != "***" {
				t.Fatalf("masked purchase return %s = %q, want ***", key, text(maskedPurchaseReturn, key))
			}
		}
		maskedPurchaseReturnLines := stage4EArrayField(t, maskedPurchaseReturn, "lines")
		if len(maskedPurchaseReturnLines) == 0 || text(maskedPurchaseReturnLines[0], "unit_cost") != "***" {
			t.Fatalf("masked purchase return lines = %v", maskedPurchaseReturnLines)
		}
		stage4ERequireAbsent(t, maskedPurchaseReturnLines[0], "cost_amount")

		maskedReturnAudit := stage4EFindAudit(t, custom, "sales.return.create", creditReturnID)
		if maskedReturnAudit == nil {
			t.Fatal("sales.return.create audit log not found for masked custom user")
		}
		maskedReturnAuditAfter := stage4EDecodeJSONField(t, maskedReturnAudit, "after_data")
		stage4ERequireAbsent(t, maskedReturnAuditAfter, "cost_amount")
		if text(maskedReturnAuditAfter, "credit_note_amount") != "***" || text(maskedReturnAuditAfter, "credit_note_remaining_amount") != "***" {
			t.Fatalf("masked sales return audit = %v", maskedReturnAuditAfter)
		}
		stage4ERequirePresent(t, maskedReturnAuditAfter, "total_amount")

		maskedPurchaseReturnAudit := stage4EFindAudit(t, custom, "purchase.return.create", purchaseReturnID)
		if maskedPurchaseReturnAudit == nil {
			t.Fatal("purchase.return.create audit log not found for masked custom user")
		}
		maskedPurchaseReturnAuditAfter := stage4EDecodeJSONField(t, maskedPurchaseReturnAudit, "after_data")
		stage4ERequireAbsent(t, maskedPurchaseReturnAuditAfter, "cost_amount")
		if text(maskedPurchaseReturnAuditAfter, "credit_note_amount") != "***" || text(maskedPurchaseReturnAuditAfter, "credit_note_applied_amount") != "***" {
			t.Fatalf("masked purchase return audit = %v", maskedPurchaseReturnAuditAfter)
		}
		stage4ERequirePresent(t, maskedPurchaseReturnAuditAfter, "total_amount")

		customAdjustment := custom.mustGet("/inventory/cost-adjustments/"+adjustmentID, http.StatusOK)
		if text(customAdjustment, "total_amount") != "***" {
			t.Fatalf("masked cost adjustment total_amount = %q, want ***", text(customAdjustment, "total_amount"))
		}
		customAdjustmentLines := stage4EArrayField(t, customAdjustment, "lines")
		if len(customAdjustmentLines) == 0 {
			t.Fatal("custom cost adjustment lines missing")
		}
		for _, key := range []string{"old_avg_cost", "new_avg_cost", "old_value", "new_value", "amount"} {
			if text(customAdjustmentLines[0], key) != "***" {
				t.Fatalf("masked cost adjustment line %s = %q, want ***", key, text(customAdjustmentLines[0], key))
			}
		}

		customValuation := custom.mustGet("/inventory/valuation?page_size=20", http.StatusOK)
		valuationItems := stage4CItems(t, customValuation, "items")
		if len(valuationItems) == 0 || text(valuationItems[0], "avg_cost") != "***" || text(valuationItems[0], "value") != "***" ||
			text(customValuation, "total_value") != "***" {
			t.Fatalf("masked valuation = %v", customValuation)
		}

		adminCogs := admin.mustGet("/inventory/cogs?page_size=20", http.StatusOK)
		cogsItems := stage4CItems(t, adminCogs, "items")
		if len(cogsItems) > 0 {
			customCogs := custom.mustGet("/inventory/cogs?page_size=20", http.StatusOK)
			customCogsItems := stage4CItems(t, customCogs, "items")
			if len(customCogsItems) == 0 || text(customCogsItems[0], "unit_cost") != "***" {
				t.Fatalf("masked cogs = %v", customCogs)
			}
			stage4ERequireAbsent(t, customCogsItems[0], "cost_amount")
			stage4ERequireAbsent(t, customCogs, "total_cost")
		}
		customReconciliation := custom.mustGet("/inventory/reconciliation", http.StatusOK)
		if text(customReconciliation, "inventory_value") != "***" || text(customReconciliation, "gl_balance") != "***" ||
			text(customReconciliation, "difference") != "***" {
			t.Fatalf("masked reconciliation = %v", customReconciliation)
		}

		customUsers := listItems(custom, "/system/users?keyword="+url.QueryEscape(username)+"&page_size=20", http.StatusOK)
		customUser := findItem(customUsers, "username", username)
		if customUser == nil || text(customUser, "email") != "***" {
			t.Fatalf("masked user email = %v", customUser)
		}
		// Masked read (not allow) must also not be searchable.
		if found := findItem(listItems(custom, "/system/users?keyword="+url.QueryEscape("demo-dept@example.com")+"&page_size=20", http.StatusOK), "id", demoDeptID); found != nil {
			t.Fatal("masked email keyword search leaked protected user email")
		}
		stage4EUpsertPolicy(t, admin, "role", roleID, "system.user", "email", "allow", false)
		if found := findItem(listItems(custom, "/system/users?keyword="+url.QueryEscape("demo-dept@example.com")+"&page_size=20", http.StatusOK), "id", demoDeptID); found == nil {
			t.Fatal("allow-mode email keyword search should find demo_dept")
		}
		stage4EUpsertPolicy(t, admin, "role", roleID, "system.user", "email", "mask", false)
		// Allowed phone search works after granting allow mode.
		if found := findItem(listItems(custom, "/masterdata/partners?keyword=13800001111&page_size=20", http.StatusOK), "id", partnerID); found == nil {
			t.Fatal("allowed phone keyword search should find partner")
		}

		// User policy overrides the role policy (mask -> allow), then reverts.
		userOverride := stage4EUpsertPolicy(t, admin, "user", userID, "masterdata.partner", "email", "allow", false)
		detail := custom.mustGet("/masterdata/partners/"+partnerID, http.StatusOK)
		if text(detail, "email") != "field@example.com" {
			t.Fatalf("user override email = %q, want real email", text(detail, "email"))
		}
		stage4EDeletePolicy(t, admin, text(userOverride, "id"))
		detail = custom.mustGet("/masterdata/partners/"+partnerID, http.StatusOK)
		if text(detail, "email") != "***" {
			t.Fatalf("email after deleting user override = %q, want ***", text(detail, "email"))
		}

		// Org policy applies when role has no policy for the field.
		orgPolicy := stage4EUpsertPolicy(t, admin, "org", eastID, "finance.invoice", "net_amount", "mask", false)
		invoice := custom.mustGet("/finance/invoices/"+adminInvoiceID, http.StatusOK)
		if text(invoice, "net_amount") != "***" {
			t.Fatalf("org policy net_amount = %q, want ***", text(invoice, "net_amount"))
		}
		stage4EDeletePolicy(t, admin, text(orgPolicy, "id"))
		invoice = custom.mustGet("/finance/invoices/"+adminInvoiceID, http.StatusOK)
		stage4ERequireAbsent(t, invoice, "net_amount")

		// Write checks: protected fields require write_allowed on the route.
		updateBody := map[string]any{
			"code": partnerCode, "name": "Stage 4E Partner", "type": "customer", "category": "test",
			"contact": "Field Tester", "phone": "13800001111", "email": "***",
			"address": "Stage 4E Address", "tax_no": "",
		}
		stage4EExpectError(t, custom, http.MethodPut, "/masterdata/partners/"+partnerID, updateBody, http.StatusForbidden, "FIELD_WRITE_FORBIDDEN")
		issueBody := map[string]any{
			"vat_invoice_no": "4E-NO-1", "vat_invoice_type": "special",
			"vat_invoice_date": time.Now().UTC().Format("2006-01-02"),
			"buyer_tax_no":     "BUYER4E", "seller_tax_no": "SELLER4E",
		}
		stage4EExpectError(t, custom, http.MethodPost, "/finance/invoices/00000000-0000-0000-0000-000000000000/issue",
			issueBody, http.StatusForbidden, "FIELD_WRITE_FORBIDDEN")

		// User update write gate + masked/empty preservation.
		userUpdateBody := map[string]any{
			"display_name": "Stage 4E Target", "email": "", "org_id": eastID,
			"status": "active", "is_super_admin": false,
		}
		stage4EExpectError(t, custom, http.MethodPut, "/system/users/"+demoDeptID, userUpdateBody, http.StatusForbidden, "FIELD_WRITE_FORBIDDEN")
		stage4EUpsertPolicy(t, admin, "role", roleID, "system.user", "email", "mask", true)
		updatedUser, _ := stage4EMustDo(t, custom, http.MethodPut, "/system/users/"+demoDeptID, userUpdateBody, http.StatusOK)
		if text(updatedUser, "email") != "***" || text(updatedUser, "display_name") != "Stage 4E Target" {
			t.Fatalf("updated user response = %v, want masked email and new display name", updatedUser)
		}
		adminTarget := findItem(listItems(admin, "/system/users?keyword=demo_dept&page_size=20", http.StatusOK), "id", demoDeptID)
		if adminTarget == nil || text(adminTarget, "email") != "demo-dept@example.com" {
			t.Fatalf("admin target user after masked update = %v, want email preserved", adminTarget)
		}

		// Payment create requires write permission on both amount and reference.
		stage4EExpectErrorMention(t, custom, http.MethodPost, "/finance/payments", map[string]any{}, http.StatusForbidden, "FIELD_WRITE_FORBIDDEN", "finance.payment.amount")
		stage4EUpsertPolicy(t, admin, "role", roleID, "finance.payment", "reference", "allow", true)
		stage4EExpectErrorMention(t, custom, http.MethodPost, "/finance/payments", map[string]any{}, http.StatusForbidden, "FIELD_WRITE_FORBIDDEN", "finance.payment.amount")
		stage4EUpsertPolicy(t, admin, "role", roleID, "finance.payment", "amount", "mask", true)
		stage4EExpectError(t, custom, http.MethodPost, "/finance/payments", map[string]any{}, http.StatusBadRequest, "BAD_REQUEST")

		// Idempotency replay must be filtered using the current field policies.
		idempotencyKey := stage4BUnique("stage4e-idem")
		idempotencyHeaders := http.Header{"Idempotency-Key": []string{idempotencyKey}}
		paymentReq := map[string]any{
			"payment_type": text(payments[0], "payment_type"),
			"partner_id":   text(payments[0], "partner_id"),
			"payment_date": todayUTC(),
			"currency":     text(payments[0], "currency"),
			"amount":       "12.3400",
			"method":       "bank",
			"reference":    stage4BUnique("4E-IDEM-REF"),
			"remark":       "stage4e idempotency replay",
		}
		if rate := text(payments[0], "exchange_rate"); rate != "" {
			paymentReq["exchange_rate"] = rate
		}
		firstStatus, firstEnvelope, _ := stage4ERawWithHeaders(
			t, custom, http.MethodPost, "/finance/payments", paymentReq, idempotencyHeaders,
		)
		if firstStatus != http.StatusCreated {
			t.Fatalf("idempotent payment create status = %d, want 201, code=%s message=%s",
				firstStatus, firstEnvelope.Code, firstEnvelope.Message)
		}
		firstPayment := stage4EMap(t, firstEnvelope)
		if text(firstPayment, "amount") != "***" || text(firstPayment, "reference") != paymentReq["reference"] {
			t.Fatalf("first idempotent payment response = %v, want masked amount and allowed reference", firstPayment)
		}
		stage4EUpsertPolicy(t, admin, "role", roleID, "finance.payment", "amount", "deny", true)
		stage4EUpsertPolicy(t, admin, "role", roleID, "finance.payment", "reference", "deny", true)
		replayStatus, replayEnvelope, replayHeaders := stage4ERawWithHeaders(
			t, custom, http.MethodPost, "/finance/payments", paymentReq, idempotencyHeaders,
		)
		if replayStatus != http.StatusCreated {
			t.Fatalf("idempotent payment replay status = %d, want 201, code=%s message=%s",
				replayStatus, replayEnvelope.Code, replayEnvelope.Message)
		}
		replayed := stage4EMap(t, replayEnvelope)
		if text(replayed, "id") != text(firstPayment, "id") {
			t.Fatalf("replayed payment id = %q, want %q", text(replayed, "id"), text(firstPayment, "id"))
		}
		stage4ERequireAbsent(t, replayed, "amount", "base_amount", "allocated_amount", "unallocated_amount", "exchange_rate", "reference")
		if replayHeaders.Get("Idempotency-Replayed") != "true" {
			t.Fatalf("Idempotency-Replayed = %q, want true", replayHeaders.Get("Idempotency-Replayed"))
		}
		if replayHeaders.Get("X-Permission-Version") == "" {
			t.Fatal("X-Permission-Version header missing on idempotent replay")
		}

		// Grant write on partner fields and invoice issue fields.
		stage4EUpsertPolicy(t, admin, "role", roleID, "masterdata.partner", "phone", "allow", true)
		stage4EUpsertPolicy(t, admin, "role", roleID, "masterdata.partner", "email", "mask", true)
		stage4EUpsertPolicy(t, admin, "role", roleID, "masterdata.partner", "tax_no", "deny", true)
		stage4EUpsertPolicy(t, admin, "role", roleID, "finance.invoice", "vat_invoice_no", "allow", true)
		stage4EUpsertPolicy(t, admin, "role", roleID, "finance.invoice", "buyer_tax_no", "allow", true)
		stage4EUpsertPolicy(t, admin, "role", roleID, "finance.invoice", "seller_tax_no", "allow", true)

		updateBody["phone"] = "13900002222"
		updated, _ := stage4EMustDo(t, custom, http.MethodPut, "/masterdata/partners/"+partnerID, updateBody, http.StatusOK)
		if text(updated, "phone") != "13900002222" || text(updated, "email") != "***" {
			t.Fatalf("updated partner response = %v, want phone and masked email", updated)
		}
		stage4ERequireAbsent(t, updated, "tax_no")
		adminAfter := admin.mustGet("/masterdata/partners/"+partnerID, http.StatusOK)
		if text(adminAfter, "phone") != "13900002222" {
			t.Fatalf("admin sees partner phone = %q, want 13900002222", text(adminAfter, "phone"))
		}
		if text(adminAfter, "email") != "field@example.com" || text(adminAfter, "tax_no") != "TAX4E001" {
			t.Fatalf("masked/empty protected fields were overwritten: %v", adminAfter)
		}

		// Passing the write gate reaches the handler (fake ID -> 404, not 403).
		stage4EExpectError(t, custom, http.MethodPost, "/finance/invoices/00000000-0000-0000-0000-000000000000/issue",
			issueBody, http.StatusNotFound, "NOT_FOUND")

		// Uppercase UUID inputs canonicalize for field policy upsert/delete.
		sellerPolicy := stage4EUpsertPolicy(t, admin, "role", strings.ToUpper(roleID), "finance.invoice", "seller_tax_no", "allow", false)
		if text(sellerPolicy, "subject_id") != roleID {
			t.Fatalf("uppercase field policy subject_id = %q, want %q", text(sellerPolicy, "subject_id"), roleID)
		}
		stage4EMustDo(t, admin, http.MethodDelete, "/system/field-policies/"+strings.ToUpper(text(sellerPolicy, "id")), nil, http.StatusOK)

		// Revoking one partner write field blocks the whole full-replace update again.
		stage4EUpsertPolicy(t, admin, "role", roleID, "masterdata.partner", "phone", "allow", false)
		stage4EExpectError(t, custom, http.MethodPut, "/masterdata/partners/"+partnerID, updateBody, http.StatusForbidden, "FIELD_WRITE_FORBIDDEN")

		audit := stage4EFindAudit(t, admin, "field_policy.upsert", text(policies[0], "id"))
		if audit == nil {
			t.Fatal("field_policy.upsert audit log not found")
		}
		if text(audit, "resource_type") != "field_policy" {
			t.Fatalf("field policy audit resource_type = %q", text(audit, "resource_type"))
		}
		if stage4EFindAudit(t, admin, "field_policy.delete", text(userOverride, "id")) == nil {
			t.Fatal("field_policy.delete audit log not found")
		}
	})

	t.Run("credit note reference follows payment reference policy even when all invoice fields are allowed", func(t *testing.T) {
		for _, field := range []string{"net_amount", "tax_amount", "total_amount", "vat_invoice_no", "buyer_tax_no", "seller_tax_no"} {
			stage4EUpsertPolicy(t, admin, "role", roleID, "finance.invoice", field, "allow", false)
		}
		stage4EUpsertPolicy(t, admin, "role", roleID, "finance.payment", "reference", "deny", false)

		deniedNote := custom.mustGet("/finance/credit-notes/"+creditNoteID, http.StatusOK)
		stage4ERequirePresent(t, deniedNote, "amount", "remaining_amount", "exchange_rate")
		if text(deniedNote, "amount") != "113.0000" || text(deniedNote, "remaining_amount") != "103.0000" {
			t.Fatalf("allowed credit note amounts = %v, want amount 113 and remaining 103", deniedNote)
		}
		deniedRefunds := stage4EArrayField(t, deniedNote, "refunds")
		if len(deniedRefunds) == 0 || text(deniedRefunds[0], "amount") != "10.0000" {
			t.Fatalf("allowed credit note refunds = %v", deniedRefunds)
		}
		stage4ERequireAbsent(t, deniedRefunds[0], "reference")
		deniedAudit := stage4EFindAudit(t, custom, "finance.credit_note.refund", creditNoteID)
		if deniedAudit == nil {
			t.Fatal("finance.credit_note.refund audit log not found")
		}
		deniedAuditAfter := stage4EDecodeJSONField(t, deniedAudit, "after_data")
		deniedAuditRefunds, ok := deniedAuditAfter["refunds"].([]any)
		if !ok || len(deniedAuditRefunds) == 0 {
			t.Fatalf("allowed credit note audit refunds = %v", deniedAuditAfter["refunds"])
		}
		deniedAuditRefund, ok := deniedAuditRefunds[0].(map[string]any)
		if !ok || text(deniedAuditRefund, "amount") != "10.0000" {
			t.Fatalf("allowed credit note audit refund = %v", deniedAuditRefunds[0])
		}
		stage4ERequireAbsent(t, deniedAuditRefund, "reference")

		stage4EUpsertPolicy(t, admin, "role", roleID, "finance.payment", "reference", "mask", false)
		maskedNote := custom.mustGet("/finance/credit-notes/"+creditNoteID, http.StatusOK)
		maskedRefunds := stage4EArrayField(t, maskedNote, "refunds")
		if len(maskedRefunds) == 0 || text(maskedRefunds[0], "reference") != "***" || text(maskedRefunds[0], "amount") != "10.0000" {
			t.Fatalf("masked credit note refunds = %v", maskedRefunds)
		}
		maskedAudit := stage4EFindAudit(t, custom, "finance.credit_note.refund", creditNoteID)
		if maskedAudit == nil {
			t.Fatal("finance.credit_note.refund audit log not found for mask check")
		}
		maskedAuditAfter := stage4EDecodeJSONField(t, maskedAudit, "after_data")
		maskedAuditRefunds, ok := maskedAuditAfter["refunds"].([]any)
		if !ok || len(maskedAuditRefunds) == 0 {
			t.Fatalf("masked credit note audit refunds = %v", maskedAuditAfter["refunds"])
		}
		maskedAuditRefund, ok := maskedAuditRefunds[0].(map[string]any)
		if !ok || text(maskedAuditRefund, "reference") != "***" || text(maskedAuditRefund, "amount") != "10.0000" {
			t.Fatalf("masked credit note audit refund = %v", maskedAuditRefunds[0])
		}
	})

	t.Run("permission crud matrix and immediate permission change", func(t *testing.T) {
		permissionVersionBefore := stage4EVersion(t, admin)
		matrix, _ := stage4EMustDo(t, admin, http.MethodGet, "/system/role-permission-matrix", nil, http.StatusOK)
		matrixRoles := stage4EArrayField(t, matrix, "roles")
		matrixPermissions := stage4EArrayField(t, matrix, "permissions")
		if len(matrixRoles) == 0 || len(matrixPermissions) == 0 {
			t.Fatalf("matrix empty: roles=%d permissions=%d", len(matrixRoles), len(matrixPermissions))
		}
		if findItem(matrixRoles, "code", roleCode) == nil || findItem(matrixRoles, "code", "admin") == nil {
			t.Fatal("matrix missing expected roles")
		}
		systemPerm := findItem(matrixPermissions, "code", "system.role.read")
		if systemPerm == nil || !stage4BBool(t, systemPerm, "is_system") {
			t.Fatalf("matrix system permission is_system = %v", systemPerm)
		}
		adminRole := findItem(matrixRoles, "code", "admin")
		for _, code := range []string{"system.permission.write", "system.field_policy.write", "system.data_scope.write"} {
			if !stage4EContainsString(stage4CStringArray(t, adminRole, "permissions"), code) {
				t.Fatalf("admin role missing new permission %s", code)
			}
		}
		stage4EExpectError(t, custom, http.MethodGet, "/system/role-permission-matrix", nil, http.StatusForbidden, "FORBIDDEN")

		customPermCode := "custom.stage4e.matrix"
		created, _ := stage4EMustDo(t, admin, http.MethodPost, "/system/permissions", map[string]any{
			"code": customPermCode, "name": "Stage 4E Matrix", "module": "custom", "type": "api", "description": "test",
		}, http.StatusCreated)
		if stage4BBool(t, created, "is_system") {
			t.Fatalf("created custom permission is_system = true: %v", created)
		}
		stage4EExpectError(t, admin, http.MethodPost, "/system/permissions", map[string]any{
			"code": customPermCode, "name": "Dup", "module": "custom",
		}, http.StatusConflict, "CONFLICT")
		stage4EExpectError(t, admin, http.MethodPost, "/system/permissions", map[string]any{
			"code": "Bad Code!", "name": "Bad", "module": "custom",
		}, http.StatusBadRequest, "BAD_REQUEST")
		stage4EExpectError(t, admin, http.MethodPost, "/system/permissions", map[string]any{
			"code": "custom.stage4e.badtype", "name": "Bad", "module": "custom", "type": "invalid",
		}, http.StatusBadRequest, "BAD_REQUEST")
		updated, _ := stage4EMustDo(t, admin, http.MethodPut, "/system/permissions/"+customPermCode, map[string]any{
			"name": "Stage 4E Matrix Updated", "module": "custom", "type": "menu", "description": "updated",
		}, http.StatusOK)
		if text(updated, "name") != "Stage 4E Matrix Updated" || text(updated, "type") != "menu" {
			t.Fatalf("updated permission = %v", updated)
		}
		updatedWithoutType, _ := stage4EMustDo(t, admin, http.MethodPut, "/system/permissions/"+customPermCode, map[string]any{
			"name": "Stage 4E Matrix Updated 2", "module": "custom", "description": "updated without type",
		}, http.StatusOK)
		if text(updatedWithoutType, "name") != "Stage 4E Matrix Updated 2" || text(updatedWithoutType, "type") != "menu" {
			t.Fatalf("updated permission without type = %v, want preserved type menu", updatedWithoutType)
		}
		stage4EExpectError(t, admin, http.MethodPut, "/system/permissions/system.role.read", map[string]any{
			"name": "Hack", "module": "system",
		}, http.StatusConflict, "SYSTEM_PERMISSION")
		stage4EExpectError(t, admin, http.MethodDelete, "/system/permissions/system.role.read", nil, http.StatusConflict, "SYSTEM_PERMISSION")

		withCustom := append(append([]string{}, basePermissions...), customPermCode)
		stage4ESetRolePermissions(t, admin, roleID, withCustom)
		stage4EExpectError(t, admin, http.MethodDelete, "/system/permissions/"+customPermCode, nil, http.StatusConflict, "PERMISSION_IN_USE")
		stage4ESetRolePermissions(t, admin, roleID, basePermissions)
		stage4EMustDo(t, admin, http.MethodDelete, "/system/permissions/"+customPermCode, nil, http.StatusOK)
		if permissionVersionAfter := stage4EVersion(t, admin); permissionVersionAfter <= permissionVersionBefore {
			t.Fatalf("permission_version did not increase after permission CRUD: %d <= %d", permissionVersionAfter, permissionVersionBefore)
		}

		// Invalid codes are rejected and leave the existing role permissions intact.
		stage4EExpectError(t, admin, http.MethodPut, "/system/roles/"+roleID+"/permissions", map[string]any{
			"permission_codes": []string{"no.such.permission"},
		}, http.StatusBadRequest, "BAD_REQUEST")
		currentRole := findItem(getArray(admin, "/system/roles", http.StatusOK), "id", roleID)
		if currentRole == nil || len(stage4CStringArray(t, currentRole, "permissions")) != len(basePermissions) {
			t.Fatalf("role permissions changed after invalid SetPermissions: %v", currentRole)
		}

		// Permission change takes effect immediately for the existing token.
		versionBefore := stage4EVersion(t, custom)
		withoutPartnerRead := make([]string, 0, len(basePermissions))
		for _, code := range basePermissions {
			if code != "masterdata.partner.read" {
				withoutPartnerRead = append(withoutPartnerRead, code)
			}
		}
		stage4ESetRolePermissions(t, admin, roleID, withoutPartnerRead)
		stage4EExpectError(t, custom, http.MethodGet, "/masterdata/partners?page_size=20", nil, http.StatusForbidden, "FORBIDDEN")
		versionDenied := stage4EVersion(t, custom)
		if versionDenied <= versionBefore {
			t.Fatalf("permission_version did not increase after role permission change: %d <= %d", versionDenied, versionBefore)
		}
		me, _ := stage4EMustDo(t, custom, http.MethodGet, "/auth/me", nil, http.StatusOK)
		if stage4EContainsString(stage4CStringArray(t, me, "permissions"), "masterdata.partner.read") {
			t.Fatal("stale permission still present in /auth/me after role change")
		}
		stage4ESetRolePermissions(t, admin, roleID, basePermissions)
		listItems(custom, "/masterdata/partners?page_size=20", http.StatusOK)
	})

	t.Run("data scope rules preview audit and immediate effect", func(t *testing.T) {
		versionBefore := stage4EVersion(t, custom)

		preview, _ := stage4EMustDo(t, admin, http.MethodPost, "/system/data-scope/preview", map[string]any{
			"subject_type": "role", "subject_id": strings.ToUpper(roleID), "data_scope": "company",
		}, http.StatusOK)
		if text(preview, "subject_id") != roleID {
			t.Fatalf("preview subject_id = %q, want canonical %q", text(preview, "subject_id"), roleID)
		}
		affected := stage4EArrayField(t, preview, "affected_users")
		row := findItem(affected, "username", username)
		if row == nil {
			t.Fatalf("preview affected users missing %s: %v", username, affected)
		}
		if text(row, "current_scope") != "all" || text(row, "preview_scope") != "company" || text(row, "preview_source") != "role" {
			t.Fatalf("preview row = %v, want current all -> preview company/role", row)
		}
		if stage4BInt(t, preview, "total") != len(affected) {
			t.Fatalf("preview total = %v, affected = %d", preview["total"], len(affected))
		}

		result, _ := stage4EMustDo(t, admin, http.MethodPut, "/system/data-scope/rules", map[string]any{
			"subject_type": "role", "subject_id": strings.ToUpper(roleID), "data_scope": "company",
		}, http.StatusOK)
		if text(result, "data_scope") != "company" || text(result, "subject_id") != roleID {
			t.Fatalf("role company rule = %v", result)
		}
		versionAfter := stage4EVersion(t, custom)
		if versionAfter <= versionBefore {
			t.Fatalf("permission_version did not increase after data scope change: %d <= %d", versionAfter, versionBefore)
		}
		effective, _ := stage4EMustDo(t, admin, http.MethodGet, "/system/data-scope/users/"+userID, nil, http.StatusOK)
		if text(effective, "effective_scope") != "company" || text(effective, "effective_source") != "role" {
			t.Fatalf("effective scope after company rule = %v", effective)
		}
		if !stage4EContainsString(stage4CStringArray(t, effective, "roles"), roleCode) ||
			text(effective, "primary_org_id") != eastID || text(effective, "org_id") != eastID {
			t.Fatalf("effective metadata after company rule = %v", effective)
		}
		accessible := stage4EArrayField(t, effective, "accessible_organizations")
		if findItem(accessible, "code", "HQ") == nil || findItem(accessible, "code", "DEPT-EAST") == nil {
			t.Fatalf("company accessible orgs missing HQ/DEPT-EAST: %v", accessible)
		}
		partnerVisible := findItem(listItems(custom, "/masterdata/partners?keyword="+url.QueryEscape(partnerCode)+"&page_size=20", http.StatusOK), "id", partnerID)
		if partnerVisible == nil {
			t.Fatal("partner not visible under role company scope (HQ company covers DEPT-EAST)")
		}

		// User rule overrides role rule; preview reflects the user override.
		stage4EMustDo(t, admin, http.MethodPut, "/system/data-scope/rules", map[string]any{
			"subject_type": "user", "subject_id": strings.ToUpper(userID), "data_scope": "dept",
		}, http.StatusOK)
		effective, _ = stage4EMustDo(t, admin, http.MethodGet, "/system/data-scope/users/"+userID, nil, http.StatusOK)
		if text(effective, "effective_scope") != "dept" || text(effective, "effective_source") != "user" {
			t.Fatalf("effective scope after user rule = %v", effective)
		}
		hidden := findItem(listItems(custom, "/masterdata/partners?keyword="+url.QueryEscape(partnerCode)+"&page_size=20", http.StatusOK), "id", partnerID)
		if hidden != nil {
			t.Fatal("HQ partner should be hidden under DEPT-EAST dept scope")
		}
		previewOverride, _ := stage4EMustDo(t, admin, http.MethodPost, "/system/data-scope/preview", map[string]any{
			"subject_type": "role", "subject_id": roleID, "data_scope": "all",
		}, http.StatusOK)
		row = findItem(stage4EArrayField(t, previewOverride, "affected_users"), "username", username)
		if row == nil || text(row, "preview_scope") != "dept" || text(row, "preview_source") != "user" {
			t.Fatalf("preview should honor user override: %v", row)
		}

		stage4EMustDo(t, admin, http.MethodDelete, "/system/data-scope/rules/user/"+strings.ToUpper(userID), nil, http.StatusOK)
		visibleAgain := findItem(listItems(custom, "/masterdata/partners?keyword="+url.QueryEscape(partnerCode)+"&page_size=20", http.StatusOK), "id", partnerID)
		if visibleAgain == nil {
			t.Fatal("partner should be visible again after deleting user rule (role company)")
		}

		// Remove role rule; org rule applies by primary org; delete falls back to default self.
		stage4EMustDo(t, admin, http.MethodDelete, "/system/data-scope/rules/role/"+strings.ToUpper(roleID), nil, http.StatusOK)
		effective, _ = stage4EMustDo(t, admin, http.MethodGet, "/system/data-scope/users/"+userID, nil, http.StatusOK)
		if text(effective, "effective_scope") != "self" || text(effective, "effective_source") != "default" {
			t.Fatalf("fallback effective scope = %v, want self/default", effective)
		}
		orgPreview, _ := stage4EMustDo(t, admin, http.MethodPost, "/system/data-scope/preview", map[string]any{
			"subject_type": "org", "subject_id": eastID, "data_scope": "all",
		}, http.StatusOK)
		orgPreviewRow := findItem(stage4EArrayField(t, orgPreview, "affected_users"), "username", username)
		if orgPreviewRow == nil || text(orgPreviewRow, "preview_scope") != "all" || text(orgPreviewRow, "preview_source") != "org" ||
			text(orgPreviewRow, "current_scope") != "self" {
			t.Fatalf("org preview row = %v, want current self -> preview all/org", orgPreviewRow)
		}
		stage4EMustDo(t, admin, http.MethodPut, "/system/data-scope/rules", map[string]any{
			"subject_type": "org", "subject_id": eastID, "data_scope": "all",
		}, http.StatusOK)
		effective, _ = stage4EMustDo(t, admin, http.MethodGet, "/system/data-scope/users/"+userID, nil, http.StatusOK)
		if text(effective, "effective_scope") != "all" || text(effective, "effective_source") != "org" {
			t.Fatalf("org rule effective scope = %v, want all/org", effective)
		}
		visibleOrg := findItem(listItems(custom, "/masterdata/partners?keyword="+url.QueryEscape(partnerCode)+"&page_size=20", http.StatusOK), "id", partnerID)
		if visibleOrg == nil {
			t.Fatal("partner should be visible under org all scope")
		}
		stage4EMustDo(t, admin, http.MethodDelete, "/system/data-scope/rules/org/"+eastID, nil, http.StatusOK)
		hiddenDefault := findItem(listItems(custom, "/masterdata/partners?keyword="+url.QueryEscape(partnerCode)+"&page_size=20", http.StatusOK), "id", partnerID)
		if hiddenDefault != nil {
			t.Fatal("partner should be hidden under default self scope")
		}

		// Validation and authorization.
		stage4EExpectError(t, admin, http.MethodPut, "/system/data-scope/rules", map[string]any{
			"subject_type": "role", "subject_id": roleID, "data_scope": "team",
		}, http.StatusBadRequest, "BAD_REQUEST")
		stage4EExpectError(t, admin, http.MethodPut, "/system/data-scope/rules", map[string]any{
			"subject_type": "user", "subject_id": "not-a-uuid", "data_scope": "all",
		}, http.StatusBadRequest, "BAD_REQUEST")
		stage4EExpectError(t, admin, http.MethodPut, "/system/data-scope/rules", map[string]any{
			"subject_type": "org", "subject_id": "11111111-1111-1111-1111-111111111111", "data_scope": "all",
		}, http.StatusNotFound, "NOT_FOUND")
		stage4EExpectError(t, custom, http.MethodPut, "/system/data-scope/rules", map[string]any{
			"subject_type": "role", "subject_id": roleID, "data_scope": "all",
		}, http.StatusForbidden, "FORBIDDEN")
		stage4EExpectError(t, custom, http.MethodGet, "/system/data-scope/rules", nil, http.StatusForbidden, "FORBIDDEN")
		stage4EExpectError(t, custom, http.MethodPost, "/system/data-scope/preview", map[string]any{
			"subject_type": "role", "subject_id": roleID, "data_scope": "all",
		}, http.StatusForbidden, "FORBIDDEN")

		// Audit logs contain upsert and delete events with before/after data.
		auditItems := stage4EAuditLogs(t, admin)
		var upsertAudit, deleteAudit map[string]any
		for _, item := range auditItems {
			if text(item, "resource_type") != "data_scope_rule" {
				continue
			}
			if text(item, "action") == "data_scope.rule.upsert" && text(item, "resource_id") == "role:"+roleID {
				after := stage4EDecodeJSONField(t, item, "after_data")
				if text(after, "data_scope") == "company" {
					upsertAudit = item
				}
			}
			if text(item, "action") == "data_scope.rule.delete" && text(item, "resource_id") == "org:"+eastID {
				deleteAudit = item
			}
		}
		if upsertAudit == nil {
			t.Fatal("data_scope.rule.upsert audit log for role company not found")
		}
		before := stage4EDecodeJSONField(t, upsertAudit, "before_data")
		if text(before, "data_scope") != "all" {
			t.Fatalf("data scope upsert audit before_data = %v, want previous scope all", before)
		}
		if deleteAudit == nil {
			t.Fatal("data_scope.rule.delete audit log for org not found")
		}
		afterDelete := stage4EDecodeJSONField(t, deleteAudit, "after_data")
		if len(afterDelete) != 0 {
			t.Fatalf("data scope delete audit after_data = %v, want empty", afterDelete)
		}
	})

	t.Run("approval requests and audit snapshots filter finance amounts by document type", func(t *testing.T) {
		me, _ := stage4EMustDo(t, admin, http.MethodGet, "/auth/me", nil, http.StatusOK)
		adminUser, _ := me["user"].(map[string]any)
		if text(adminUser, "id") == "" {
			t.Fatal("admin user id missing")
		}

		const approvalReaderUsername = "stage4e_approval_reader"
		approvalRoleID := stage4EEnsureRole(t, admin, approvalReaderUsername, "Stage 4E approval reader")
		stage4ESetRolePermissions(t, admin, approvalRoleID, []string{"system.approval.read", "system.approval.act"})
		stage4EEnsureUser(t, admin, approvalReaderUsername, "Stage 4E Approval Reader", eastID, []string{approvalRoleID}, userPassword)
		approvalReader := newClient(t).login(approvalReaderUsername, userPassword)

		auditRoleID := stage4EEnsureRole(t, admin, "stage4e_audit_reader", "Stage 4E audit reader")
		stage4ESetRolePermissions(t, admin, auditRoleID, []string{"system.audit.read"})
		stage4EEnsureUser(t, admin, "stage4e_audit_reader", "Stage 4E Audit Reader", eastID, []string{auditRoleID}, userPassword)
		auditReader := newClient(t).login("stage4e_audit_reader", userPassword)

		for _, role := range []string{approvalRoleID, auditRoleID} {
			for _, policy := range stage4EListPolicies(t, admin) {
				if text(policy, "subject_type") == "role" && text(policy, "subject_id") == role {
					stage4EDeletePolicy(t, admin, text(policy, "id"))
				}
			}
		}

		steps := []map[string]any{stage4BRoleStep(1, "Stage 4E approval reader", approvalRoleID)}
		refundFlow := stage4B2ACreateFlow(
			t, admin, "stage4e-refund-approval-flow", "credit_note_refund", "always", "0", 5900, steps,
		)
		unallocateFlow := stage4BCreateFlow(
			t, admin, stage4BFlowBody("stage4e-unallocate-approval-flow", "payment_unallocate", "0", 5900, steps),
		)
		refundFlowID := text(refundFlow, "id")
		unallocateFlowID := text(unallocateFlow, "id")
		t.Cleanup(func() {
			_, _ = admin.post("/system/approval-flows/"+refundFlowID+"/active", map[string]any{"active": false})
			_, _ = admin.post("/system/approval-flows/"+unallocateFlowID+"/active", map[string]any{"active": false})
		})

		pendingRefund := stage4B2APendingRefund(
			t, admin, creditNoteID, todayUTC(), "5.00", "bank", "4E-APPROVAL-REF",
		)
		refundID := text(pendingRefund, "refund_id")
		refundRequests := stage4BRequests(t, admin, "credit_note_refund", refundID)
		if len(refundRequests) != 1 {
			t.Fatalf("pending credit_note_refund requests = %d, want 1", len(refundRequests))
		}
		refundRequestID := text(refundRequests[0], "id")

		allocated := stage4B2BCreateAllocatedPayment(
			t, admin, supplierID, customerID, creditWarehouseID, creditMaterialID, creditZeroTaxID,
			todayUTC(), "stage4e-approval-unallocate", "100.00",
		)
		pendingUnallocate := stage4B2BPendingUnallocate(
			t, admin, allocated.PaymentID, todayUTC(), "stage4e approval unallocate", allocated.InvoiceID,
		)
		intentID := stage4B2BExpectPendingUnallocate(
			t, pendingUnallocate, allocated.PaymentID, allocated.PaymentCode, "100.0000", "CNY",
		)
		unallocateRequest := stage4B2BApprovalRequestForIntent(t, admin, intentID)
		unallocateRequestID := text(unallocateRequest, "id")

		// Default deny: both approval readers see request metadata but no amounts.
		for _, pair := range []struct{ name, id string }{
			{"credit_note_refund", refundRequestID},
			{"payment_unallocate", unallocateRequestID},
		} {
			detail, _ := stage4EMustDo(t, approvalReader, http.MethodGet, "/approvals/requests/"+pair.id, nil, http.StatusOK)
			if text(detail, "document_type") != pair.name {
				t.Fatalf("approval detail document_type = %q, want %s", text(detail, "document_type"), pair.name)
			}
			stage4ERequireAbsent(t, detail, "amount", "base_amount")
		}
		readerRequests := listItems(approvalReader, "/approvals/requests?page_size=200", http.StatusOK)
		readerPending := listItems(approvalReader, "/approvals/pending", http.StatusOK)
		for _, pair := range []struct{ name, id string }{
			{"credit_note_refund", refundRequestID},
			{"payment_unallocate", unallocateRequestID},
		} {
			listed := findItem(readerRequests, "id", pair.id)
			if listed == nil {
				t.Fatalf("approval reader list missing %s: %v", pair.name, readerRequests)
			}
			stage4ERequireAbsent(t, listed, "amount", "base_amount")
			pendingItem := findItem(readerPending, "id", pair.id)
			if pendingItem == nil {
				t.Fatalf("approval reader pending list missing %s: %v", pair.name, readerPending)
			}
			stage4ERequireAbsent(t, pendingItem, "amount", "base_amount")
		}

		// Invoice total allow + payment amount deny: only credit_note_refund keeps amounts.
		stage4EUpsertPolicy(t, admin, "role", approvalRoleID, "finance.invoice", "total_amount", "allow", false)
		stage4EUpsertPolicy(t, admin, "role", approvalRoleID, "finance.payment", "amount", "deny", false)
		allowedRefund := approvalReader.mustGet("/approvals/requests/"+refundRequestID, http.StatusOK)
		if text(allowedRefund, "amount") != "5.0000" || text(allowedRefund, "base_amount") != "5.0000" {
			t.Fatalf("allowed credit_note_refund amounts = %v", allowedRefund)
		}
		deniedUnallocate := approvalReader.mustGet("/approvals/requests/"+unallocateRequestID, http.StatusOK)
		stage4ERequireAbsent(t, deniedUnallocate, "amount", "base_amount")
		stage4ERequirePresent(t, deniedUnallocate, "document_type", "document_code")

		// Mask both fields: all approval responses and audit snapshots mask amounts.
		stage4EUpsertPolicy(t, admin, "role", approvalRoleID, "finance.invoice", "total_amount", "mask", false)
		stage4EUpsertPolicy(t, admin, "role", approvalRoleID, "finance.payment", "amount", "mask", false)
		for _, pair := range []struct{ name, id string }{
			{"credit_note_refund", refundRequestID},
			{"payment_unallocate", unallocateRequestID},
		} {
			detail := approvalReader.mustGet("/approvals/requests/"+pair.id, http.StatusOK)
			if text(detail, "amount") != "***" || text(detail, "base_amount") != "***" {
				t.Fatalf("masked approval %s detail = %v", pair.name, detail)
			}
		}

		// Action responses (reject) are filtered with the same mapping.
		rejectedRefund := approvalReader.mustPost(
			"/approvals/requests/"+refundRequestID+"/reject",
			map[string]any{"comment": "stage4e approval cleanup"}, http.StatusOK,
		)
		if text(rejectedRefund, "status") != "rejected" || text(rejectedRefund, "amount") != "***" || text(rejectedRefund, "base_amount") != "***" {
			t.Fatalf("rejected credit_note_refund response = %v", rejectedRefund)
		}
		rejectedUnallocate := approvalReader.mustPost(
			"/approvals/requests/"+unallocateRequestID+"/reject",
			map[string]any{"comment": "stage4e approval cleanup"}, http.StatusOK,
		)
		if text(rejectedUnallocate, "status") != "rejected" || text(rejectedUnallocate, "amount") != "***" || text(rejectedUnallocate, "base_amount") != "***" {
			t.Fatalf("rejected payment_unallocate response = %v", rejectedUnallocate)
		}

		// Audit-only role: approval_request snapshots are filtered by document_type.
		for _, pair := range []struct{ name, id string }{
			{"credit_note_refund", refundRequestID},
			{"payment_unallocate", unallocateRequestID},
		} {
			auditItem := stage4EFindAudit(t, auditReader, "approval.request.reject", pair.id)
			if auditItem == nil {
				t.Fatalf("approval.request.reject audit missing for %s", pair.name)
			}
			for _, key := range []string{"before_data", "after_data"} {
				payload := stage4EDecodeJSONField(t, auditItem, key)
				if text(payload, "document_type") != pair.name {
					t.Fatalf("approval audit %s document_type = %q, want %s", key, text(payload, "document_type"), pair.name)
				}
				stage4ERequireAbsent(t, payload, "amount", "base_amount")
			}
		}

		stage4EUpsertPolicy(t, admin, "role", auditRoleID, "finance.invoice", "total_amount", "mask", false)
		stage4EUpsertPolicy(t, admin, "role", auditRoleID, "finance.payment", "amount", "mask", false)
		for _, pair := range []struct{ name, id string }{
			{"credit_note_refund", refundRequestID},
			{"payment_unallocate", unallocateRequestID},
		} {
			auditItem := stage4EFindAudit(t, auditReader, "approval.request.reject", pair.id)
			if auditItem == nil {
				t.Fatalf("masked approval.request.reject audit missing for %s", pair.name)
			}
			for _, key := range []string{"before_data", "after_data"} {
				payload := stage4EDecodeJSONField(t, auditItem, key)
				if text(payload, "amount") != "***" || text(payload, "base_amount") != "***" {
					t.Fatalf("masked approval audit %s for %s = %v", key, pair.name, payload)
				}
			}
		}
	})

	// Final version header/body consistency after all mutations.
	stage4EVersion(t, custom)
}

func mustRawArray(t *testing.T, c *client, path string) json.RawMessage {
	t.Helper()
	status, envelope, _ := stage4ERaw(t, c, http.MethodGet, path, nil)
	if status != http.StatusOK {
		t.Fatalf("GET %s status = %d, code=%s message=%s", path, status, envelope.Code, envelope.Message)
	}
	return envelope.Data
}

func stage4EContainsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func stage4EDecodeJSONField(t *testing.T, m map[string]any, key string) map[string]any {
	t.Helper()
	value, ok := m[key]
	if !ok || value == nil {
		return map[string]any{}
	}
	if mapped, ok := value.(map[string]any); ok {
		return mapped
	}
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal field %s: %v", key, err)
	}
	var result map[string]any
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("decode field %s (%s): %v", key, string(raw), err)
	}
	return result
}
