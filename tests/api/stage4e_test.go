//go:build integration

package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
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
	status, envelope, headers := stage4ERaw(t, c, method, path, body)
	if status != wantStatus {
		t.Fatalf("%s %s status = %d, want %d, code=%s message=%s", method, path, status, wantStatus, envelope.Code, envelope.Message)
	}
	if wantCode != "" && envelope.Code != wantCode {
		t.Fatalf("%s %s code = %q, want %q", method, path, envelope.Code, wantCode)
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
		"inventory.balance.read",
		"inventory.transaction.read",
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

	t.Run("initial data scope and field catalog validation", func(t *testing.T) {
		effective, _ := stage4EMustDo(t, admin, http.MethodGet, "/system/data-scope/users/"+userID, nil, http.StatusOK)
		if text(effective, "effective_scope") != "self" || text(effective, "effective_source") != "default" {
			t.Fatalf("initial effective scope = %v, want self/default", effective)
		}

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
			"finance.invoice.vat_invoice_no", "finance.invoice.buyer_tax_no",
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
		rule, _ := stage4EMustDo(t, admin, http.MethodPut, "/system/data-scope/rules", map[string]any{
			"subject_type": "role", "subject_id": roleID, "data_scope": "all",
		}, http.StatusOK)
		if text(rule, "data_scope") != "all" || text(rule, "subject_code") != roleCode {
			t.Fatalf("upserted role rule = %v", rule)
		}
		listed := listItems(custom, "/masterdata/partners?keyword="+url.QueryEscape(partnerCode)+"&page_size=20", http.StatusOK)
		if findItem(listed, "id", partnerID) == nil {
			t.Fatalf("custom user cannot see admin-created partner after role all scope: %v", listed)
		}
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
		stage4ERequirePresent(t, adminInvoice, "net_amount", "tax_amount", "total_amount", "vat_invoice_no", "buyer_tax_no")
		stage4ERequirePresent(t, adminBalances[0], "avg_cost")
		stage4ERequirePresent(t, adminTransactions[0], "unit_cost", "amount")

		customPartner := findItem(listItems(custom, "/masterdata/partners?keyword="+url.QueryEscape(partnerCode)+"&page_size=20", http.StatusOK), "id", partnerID)
		if customPartner == nil {
			t.Fatal("custom user partner list missing partner")
		}
		stage4ERequireAbsent(t, customPartner, "phone", "email", "tax_no")
		customPartnerDetail := custom.mustGet("/masterdata/partners/"+partnerID, http.StatusOK)
		stage4ERequireAbsent(t, customPartnerDetail, "phone", "email", "tax_no")

		customMaterial := findItem(listItems(custom, "/masterdata/materials?keyword=MAT-DEMO-004&page_size=20", http.StatusOK), "code", "MAT-DEMO-004")
		if customMaterial == nil {
			t.Fatal("custom user material list missing MAT-DEMO-004")
		}
		stage4ERequireAbsent(t, customMaterial, "barcode")

		customInvoices := listItems(custom, "/finance/invoices?page_size=20", http.StatusOK)
		if len(customInvoices) == 0 {
			t.Fatal("custom user invoice list is empty after role all scope")
		}
		stage4ERequireAbsent(t, customInvoices[0], "net_amount", "tax_amount", "total_amount", "vat_invoice_no", "buyer_tax_no")
		customInvoiceDetail := custom.mustGet("/finance/invoices/"+adminInvoiceID, http.StatusOK)
		stage4ERequireAbsent(t, customInvoiceDetail, "net_amount", "tax_amount", "total_amount", "vat_invoice_no", "buyer_tax_no")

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

		access := stage4EFieldAccess(t, custom, "masterdata.partner", "phone")
		if text(access, "read_mode") != "deny" || stage4BBool(t, access, "write_allowed") {
			t.Fatalf("default field access = %v, want deny/false", access)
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
			stage4EUpsertPolicy(t, admin, "role", roleID, "inventory.balance", "avg_cost", "mask", false),
			stage4EUpsertPolicy(t, admin, "role", roleID, "inventory.transaction", "unit_cost", "mask", false),
			stage4EUpsertPolicy(t, admin, "role", roleID, "inventory.transaction", "amount", "deny", false),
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
		stage4ERequireAbsent(t, customInvoiceDetail, "tax_amount", "net_amount")
		stage4ERequirePresent(t, customInvoiceDetail, "vat_invoice_no", "buyer_tax_no")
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
			"contact": "Field Tester", "phone": "13800001111", "email": "field@example.com",
			"address": "Stage 4E Address", "tax_no": "TAX4E001",
		}
		stage4EExpectError(t, custom, http.MethodPut, "/masterdata/partners/"+partnerID, updateBody, http.StatusForbidden, "FIELD_WRITE_FORBIDDEN")
		issueBody := map[string]any{
			"vat_invoice_no": "4E-NO-1", "vat_invoice_type": "special",
			"vat_invoice_date": time.Now().UTC().Format("2006-01-02"),
			"buyer_tax_no":     "BUYER4E", "seller_tax_no": "SELLER4E",
		}
		stage4EExpectError(t, custom, http.MethodPost, "/finance/invoices/00000000-0000-0000-0000-000000000000/issue",
			issueBody, http.StatusForbidden, "FIELD_WRITE_FORBIDDEN")

		// Grant write on partner fields and invoice issue fields.
		stage4EUpsertPolicy(t, admin, "role", roleID, "masterdata.partner", "phone", "allow", true)
		stage4EUpsertPolicy(t, admin, "role", roleID, "masterdata.partner", "email", "mask", true)
		stage4EUpsertPolicy(t, admin, "role", roleID, "masterdata.partner", "tax_no", "deny", true)
		stage4EUpsertPolicy(t, admin, "role", roleID, "finance.invoice", "vat_invoice_no", "allow", true)
		stage4EUpsertPolicy(t, admin, "role", roleID, "finance.invoice", "buyer_tax_no", "allow", true)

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

		// Passing the write gate reaches the handler (fake ID -> 404, not 403).
		stage4EExpectError(t, custom, http.MethodPost, "/finance/invoices/00000000-0000-0000-0000-000000000000/issue",
			issueBody, http.StatusNotFound, "NOT_FOUND")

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
			"subject_type": "role", "subject_id": roleID, "data_scope": "company",
		}, http.StatusOK)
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
			"subject_type": "role", "subject_id": roleID, "data_scope": "company",
		}, http.StatusOK)
		if text(result, "data_scope") != "company" {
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
			"subject_type": "user", "subject_id": userID, "data_scope": "dept",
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

		stage4EMustDo(t, admin, http.MethodDelete, "/system/data-scope/rules/user/"+userID, nil, http.StatusOK)
		visibleAgain := findItem(listItems(custom, "/masterdata/partners?keyword="+url.QueryEscape(partnerCode)+"&page_size=20", http.StatusOK), "id", partnerID)
		if visibleAgain == nil {
			t.Fatal("partner should be visible again after deleting user rule (role company)")
		}

		// Remove role rule; org rule applies by primary org; delete falls back to default self.
		stage4EMustDo(t, admin, http.MethodDelete, "/system/data-scope/rules/role/"+roleID, nil, http.StatusOK)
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
