package app

import (
	"strings"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
)

// validateStoredParams validates and normalizes saved view/schedule params.
// Only parameters declared by def.Params are accepted (page/page_size and
// unknown keys are rejected). Values are trimmed; empty values are ignored.
// Validation reuses resolveParams, but the returned map contains only the
// explicitly supplied non-empty declared parameters, so report defaults are
// never persisted and are recomputed when the query or export actually runs.
func validateStoredParams(def domain.ReportDefinition, raw map[string]string, now time.Time) (map[string]string, error) {
	declaredNames := make(map[string]bool, len(def.Params))
	for _, param := range def.Params {
		declaredNames[param.Name] = true
	}

	declared := make(map[string]string, len(def.Params))
	for key, value := range raw {
		if !declaredNames[key] {
			return nil, invalidInput(key)
		}
		if strings.TrimSpace(value) == "" {
			continue
		}
		declared[key] = value
	}

	normalized, _, err := resolveParams(def, declared, now)
	if err != nil {
		return nil, err
	}

	result := make(map[string]string, len(declared))
	for _, param := range def.Params {
		if _, ok := declared[param.Name]; !ok {
			continue
		}
		result[param.Name] = normalized[param.Name]
	}
	return result, nil
}
