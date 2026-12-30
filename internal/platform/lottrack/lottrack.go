// Package lottrack holds shared batch/serial validation helpers and errors
// for inventory lot tracking (Stage 4D-2).
package lottrack

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

var (
	ErrBatchInvalid               = errors.New("invalid batch information")
	ErrBatchConflict              = errors.New("batch information conflicts with existing batch")
	ErrBatchExpired               = errors.New("cannot ship expired batch stock")
	ErrSerialInvalid              = errors.New("invalid serial number information")
	ErrSerialExists               = errors.New("serial number already exists")
	ErrSerialUnavailable          = errors.New("serial number is not available")
	ErrInsufficientBatchStock     = errors.New("insufficient batch stock")
	ErrTrackedMaterialUnsupported = errors.New("operation is not supported for batch or serial tracked material")
)

// ResolveBatchDates normalizes dates to UTC calendar days, computes expiry
// from production date + shelf-life days when needed, and validates the range.
func ResolveBatchDates(productionDate, expiryDate *time.Time, shelfLifeDays int) (*time.Time, *time.Time, error) {
	if shelfLifeDays < 0 {
		return nil, nil, ErrBatchInvalid
	}
	prod := normalizeDate(productionDate)
	exp := normalizeDate(expiryDate)
	if prod != nil && exp == nil && shelfLifeDays > 0 {
		computed := prod.AddDate(0, 0, shelfLifeDays)
		exp = &computed
	}
	if shelfLifeDays > 0 && exp == nil {
		return nil, nil, ErrBatchInvalid
	}
	if prod != nil && exp != nil && exp.Before(*prod) {
		return nil, nil, ErrBatchInvalid
	}
	return prod, exp, nil
}

func normalizeDate(value *time.Time) *time.Time {
	if value == nil || value.IsZero() {
		return nil
	}
	normalized := time.Date(value.Year(), value.Month(), value.Day(), 0, 0, 0, 0, time.UTC)
	return &normalized
}

// NormalizeSerials trims serial numbers, rejects empty or duplicate entries,
// and preserves first-seen order.
func NormalizeSerials(values []string) ([]string, error) {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, raw := range values {
		value := strings.TrimSpace(raw)
		if value == "" {
			return nil, ErrSerialInvalid
		}
		if _, exists := seen[value]; exists {
			return nil, ErrSerialInvalid
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result, nil
}

// QuantityMatchesSerialCount reports whether quantity is a non-negative whole
// number equal to the number of serial numbers provided.
func QuantityMatchesSerialCount(quantity decimal.Decimal, serialCount int) bool {
	if quantity.IsNegative() || !quantity.Equal(quantity.Round(0)) {
		return false
	}
	return quantity.Equal(decimal.NewFromInt(int64(serialCount)))
}

// IsIntegerQuantity reports whether a positive or zero quantity is a whole
// number (used when serial-managed items require unit-level tracking).
func IsIntegerQuantity(quantity decimal.Decimal) bool {
	return !quantity.IsNegative() && quantity.Equal(quantity.Round(0))
}

// MapError classifies lot tracking errors into HTTP status, error code and
// message. ok is false when err is not a lot tracking error.
func MapError(err error) (status int, code, message string, ok bool) {
	switch {
	case errors.Is(err, ErrBatchInvalid):
		return http.StatusBadRequest, "BATCH_INVALID", "invalid batch information", true
	case errors.Is(err, ErrSerialInvalid):
		return http.StatusBadRequest, "SERIAL_INVALID", "invalid serial number information", true
	case errors.Is(err, ErrBatchConflict):
		return http.StatusConflict, "BATCH_CONFLICT", "batch information conflicts with existing batch", true
	case errors.Is(err, ErrBatchExpired):
		return http.StatusConflict, "BATCH_EXPIRED", "cannot ship expired batch stock", true
	case errors.Is(err, ErrSerialExists):
		return http.StatusConflict, "SERIAL_EXISTS", "serial number already exists", true
	case errors.Is(err, ErrSerialUnavailable):
		return http.StatusConflict, "SERIAL_UNAVAILABLE", "serial number is not available", true
	case errors.Is(err, ErrInsufficientBatchStock):
		return http.StatusConflict, "INSUFFICIENT_BATCH_STOCK", "insufficient batch stock", true
	case errors.Is(err, ErrTrackedMaterialUnsupported):
		return http.StatusConflict, "TRACKED_MATERIAL_UNSUPPORTED", "operation is not supported for batch or serial tracked material", true
	default:
		return 0, "", "", false
	}
}
