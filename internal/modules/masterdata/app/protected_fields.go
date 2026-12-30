package app

import (
	"context"
	"strings"

	"github.com/mlf-erp/mlf-erp/internal/platform/fieldperm"
)

// preserveProtectedInput keeps an existing protected value when the caller
// cannot read it in allow mode (mask/deny) and the submitted value is empty or
// the masking sentinel. This prevents full-replace update handlers from
// clearing or corrupting fields that the client could not observe.
func preserveProtectedInput(ctx context.Context, resource, field, submitted, existing string) string {
	value := strings.TrimSpace(submitted)
	access, ok := fieldperm.AccessFrom(ctx)
	if !ok || access.ReadMode(resource, field) == fieldperm.ReadAllow {
		return value
	}
	if value == "" || value == fieldperm.MaskedValue {
		return existing
	}
	return value
}
