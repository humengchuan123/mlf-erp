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

// FilterEnvelope filters the "data" payload of a standard API JSON envelope
// according to the effective access for the request path. It returns the
// original body with changed=false when no filtering applies.
func FilterEnvelope(access Access, path string, body []byte) ([]byte, bool) {
	resource := ResourceForPath(path)
	if resource == "" || !access.hasRestrictedRead(resource) {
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

	filtered, changed := filterValue(resource, data, access)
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

func filterValue(resource string, value any, access Access) (any, bool) {
	switch typed := value.(type) {
	case map[string]any:
		changed := false
		keyIndex := readKeyIndex[resource]
		for key, child := range typed {
			if field, ok := keyIndex[key]; ok {
				switch access.ReadMode(field.Resource, field.Field) {
				case ReadDeny:
					delete(typed, key)
					changed = true
					continue
				case ReadMask:
					typed[key] = MaskedValue
					changed = true
					continue
				}
			}
			if next, childChanged := filterValue(resource, child, access); childChanged {
				typed[key] = next
				changed = true
			}
		}
		return typed, changed
	case []any:
		changed := false
		for i, item := range typed {
			if next, childChanged := filterValue(resource, item, access); childChanged {
				typed[i] = next
				changed = true
			}
		}
		return typed, changed
	default:
		return value, false
	}
}
