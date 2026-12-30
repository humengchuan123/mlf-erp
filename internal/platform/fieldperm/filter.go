package fieldperm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// WriteForbiddenError reports a protected field write without permission.
type WriteForbiddenError struct {
	Resource string
	Field    string
}

func (e *WriteForbiddenError) Error() string {
	return fmt.Sprintf("field write forbidden: %s.%s", e.Resource, e.Field)
}

// CheckWriteRequest enforces field write permissions for mutating requests.
// Routes that replace/update full payloads require write access to every
// protected field the endpoint writes, so hidden fields cannot be overwritten
// or cleared by omission.
func CheckWriteRequest(access Access, method, path string) error {
	if access.super {
		return nil
	}
	method = strings.ToUpper(strings.TrimSpace(method))
	if method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions {
		return nil
	}
	for _, field := range WriteRequirements(method, path) {
		if !access.WriteAllowed(field.Resource, field.Field) {
			return &WriteForbiddenError{Resource: field.Resource, Field: field.Field}
		}
	}
	return nil
}

type fieldRef struct {
	resource string
	field    string
}

// salesPurchaseScopedKeys mirrors the protected fields exposed by sales
// shipment/return and purchase return payloads without treating the rest of
// those documents (e.g. sales total_amount) as finance/inventory resources.
var salesPurchaseScopedKeys = map[string]fieldRef{
	"unit_cost":                    {resource: "inventory.transaction", field: "unit_cost"},
	"cost_amount":                  {resource: "inventory.transaction", field: "amount"},
	"total_cost":                   {resource: "inventory.transaction", field: "amount"},
	"credit_note_amount":           {resource: "finance.invoice", field: "total_amount"},
	"credit_note_applied_amount":   {resource: "finance.invoice", field: "total_amount"},
	"credit_note_remaining_amount": {resource: "finance.invoice", field: "total_amount"},
}

// approvalAmountFields maps approval document types to the protected field
// that owns their request amount/base_amount.
var approvalAmountFields = map[string]fieldRef{
	"credit_note_refund": {resource: "finance.invoice", field: "total_amount"},
	"payment_unallocate": {resource: "finance.payment", field: "amount"},
}

type filterSpec struct {
	resource        string
	scopedKeys      map[string]fieldRef
	approvalAmounts bool
}

func (s filterSpec) restricted(access Access) bool {
	if access.super {
		return false
	}
	if s.resource != "" {
		return access.hasRestrictedRead(s.resource)
	}
	if s.approvalAmounts {
		return access.ReadMode("finance.invoice", "total_amount") != ReadAllow ||
			access.ReadMode("finance.payment", "amount") != ReadAllow
	}
	for _, ref := range s.scopedKeys {
		if access.ReadMode(ref.resource, ref.field) != ReadAllow {
			return true
		}
	}
	return false
}

func isSalesPurchaseDocumentPath(path string) bool {
	if hasPathPrefix(path, "/sales/shipments") ||
		hasPathPrefix(path, "/sales/returns") ||
		hasPathPrefix(path, "/purchase/returns") {
		return true
	}
	segments := strings.Split(strings.Trim(path, "/"), "/")
	if len(segments) != 4 {
		return false
	}
	if segments[0] == "sales" && segments[1] == "orders" && segments[3] == "ship" {
		return true
	}
	return segments[0] == "purchase" && segments[1] == "receipts" && segments[3] == "returns"
}

func filterSpecForPath(path string) (filterSpec, bool) {
	normalized := normalizePath(path)
	if isSalesPurchaseDocumentPath(normalized) {
		return filterSpec{scopedKeys: salesPurchaseScopedKeys}, true
	}
	if hasPathPrefix(normalized, "/approvals") {
		return filterSpec{approvalAmounts: true}, true
	}
	resource := ResourceForPath(path)
	if resource == "" {
		return filterSpec{}, false
	}
	return filterSpec{resource: resource}, true
}

// FilterEnvelope filters the "data" payload of a standard API JSON envelope
// according to the effective access for the request path. It returns the
// original body with changed=false when no filtering applies.
func FilterEnvelope(access Access, path string, body []byte) ([]byte, bool) {
	if access.super {
		return body, false
	}
	normalized := normalizePath(path)
	if normalized == "/system/audit-logs" || strings.HasPrefix(normalized, "/system/audit-logs/") {
		return filterAuditEnvelope(access, body)
	}
	spec, ok := filterSpecForPath(path)
	if !ok || !spec.restricted(access) {
		return body, false
	}

	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(body, &envelope); err != nil {
		return body, false
	}
	rawData, ok := envelope["data"]
	if !ok || len(rawData) == 0 || bytes.Equal(bytes.TrimSpace(rawData), []byte("null")) {
		return body, false
	}

	var data any
	decoder := json.NewDecoder(bytes.NewReader(rawData))
	decoder.UseNumber()
	if err := decoder.Decode(&data); err != nil {
		return body, false
	}

	filtered, changed := filterPayload(spec, data, access)
	if !changed {
		return body, false
	}
	encodedData, err := json.Marshal(filtered)
	if err != nil {
		return body, false
	}
	envelope["data"] = encodedData
	filteredBody, err := json.Marshal(envelope)
	if err != nil {
		return body, false
	}
	return filteredBody, true
}

func auditResource(resourceType string) string {
	switch strings.ToLower(strings.TrimSpace(resourceType)) {
	case "partner", "masterdata.partner":
		return "masterdata.partner"
	case "material", "masterdata.material":
		return "masterdata.material"
	case "invoice", "finance_invoice", "finance.invoice",
		"finance_credit_note", "credit_note", "finance.credit_note":
		return "finance.invoice"
	case "payment", "finance_payment", "finance.payment":
		return "finance.payment"
	case "inventory_cost_adjustment", "cost_adjustment", "inventory.cost_adjustment",
		"inventory_cost_period", "cost_period", "inventory.cost_period":
		return "inventory.cost_adjustment"
	case "inventory_transaction", "inventory_transfer", "inventory_stocktake", "inventory.transaction":
		return "inventory.transaction"
	case "user", "system.user":
		return "system.user"
	default:
		return ""
	}
}

func auditFilterSpec(resourceType string) (filterSpec, bool) {
	switch strings.ToLower(strings.TrimSpace(resourceType)) {
	case "sales_shipment", "sales_return", "purchase_return":
		return filterSpec{scopedKeys: salesPurchaseScopedKeys}, true
	case "approval_request":
		return filterSpec{approvalAmounts: true}, true
	}
	resource := auditResource(resourceType)
	if resource == "" {
		return filterSpec{}, false
	}
	return filterSpec{resource: resource}, true
}

func filterAuditEnvelope(access Access, body []byte) ([]byte, bool) {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(body, &envelope); err != nil {
		return body, false
	}
	rawData, ok := envelope["data"]
	if !ok || len(rawData) == 0 || bytes.Equal(bytes.TrimSpace(rawData), []byte("null")) {
		return body, false
	}

	var data any
	decoder := json.NewDecoder(bytes.NewReader(rawData))
	decoder.UseNumber()
	if err := decoder.Decode(&data); err != nil {
		return body, false
	}
	root, ok := data.(map[string]any)
	if !ok {
		return body, false
	}
	items, ok := root["items"].([]any)
	if !ok {
		return body, false
	}

	changed := false
	for _, rawItem := range items {
		item, ok := rawItem.(map[string]any)
		if !ok {
			continue
		}
		resourceType, _ := item["resource_type"].(string)
		spec, ok := auditFilterSpec(resourceType)
		if !ok || !spec.restricted(access) {
			continue
		}
		for _, key := range []string{"before_data", "after_data"} {
			value, exists := item[key]
			if !exists || value == nil {
				continue
			}
			if filtered, itemChanged := filterPayload(spec, value, access); itemChanged {
				item[key] = filtered
				changed = true
			}
		}
	}
	if !changed {
		return body, false
	}
	encodedData, err := json.Marshal(root)
	if err != nil {
		return body, false
	}
	envelope["data"] = encodedData
	filteredBody, err := json.Marshal(envelope)
	if err != nil {
		return body, false
	}
	return filteredBody, true
}

func filterPayload(spec filterSpec, value any, access Access) (any, bool) {
	switch typed := value.(type) {
	case map[string]any:
		changed := false
		keyIndex := readKeyIndex[spec.resource]
		var approvalRef fieldRef
		hasApprovalRef := false
		if spec.approvalAmounts {
			if documentType, ok := typed["document_type"].(string); ok {
				if ref, ok := approvalAmountFields[documentType]; ok {
					approvalRef = ref
					hasApprovalRef = true
				}
			}
		}
		for key, child := range typed {
			if spec.resource != "" {
				if field, ok := keyIndex[key]; ok {
					if applyReadMode(typed, key, access.ReadMode(field.Resource, field.Field)) {
						changed = true
						continue
					}
				}
				// Credit-note refunds carry a bank reference that shares the
				// finance.payment.reference sensitivity.
				if spec.resource == "finance.invoice" && key == "reference" {
					if applyReadMode(typed, key, access.ReadMode("finance.payment", "reference")) {
						changed = true
						continue
					}
				}
			}
			if spec.scopedKeys != nil {
				if ref, ok := spec.scopedKeys[key]; ok {
					if applyReadMode(typed, key, access.ReadMode(ref.resource, ref.field)) {
						changed = true
						continue
					}
				}
			}
			if hasApprovalRef && (key == "amount" || key == "base_amount") {
				if applyReadMode(typed, key, access.ReadMode(approvalRef.resource, approvalRef.field)) {
					changed = true
					continue
				}
			}
			if next, childChanged := filterPayload(spec, child, access); childChanged {
				typed[key] = next
				changed = true
			}
		}
		return typed, changed
	case []any:
		changed := false
		for i, item := range typed {
			if next, childChanged := filterPayload(spec, item, access); childChanged {
				typed[i] = next
				changed = true
			}
		}
		return typed, changed
	default:
		return value, false
	}
}

// applyReadMode removes (deny) or masks (mask) a key and reports whether the
// value changed. Allow leaves the value untouched for recursive handling.
func applyReadMode(target map[string]any, key, mode string) bool {
	switch mode {
	case ReadDeny:
		delete(target, key)
		return true
	case ReadMask:
		target[key] = MaskedValue
		return true
	default:
		return false
	}
}
