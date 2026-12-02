// Package costperiod prevents inventory writes into closed cost periods.
package costperiod

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrClosed is returned when the inventory cost period containing the write
// date has been closed.
var ErrClosed = errors.New("cost period is closed")

// Querier is the subset of pgx used by EnsureOpen. Both a pool and a
// transaction satisfy it.
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// EnsureOpen reports ErrClosed when the tenant's cost period for the year and
// month of date is closed. A zero date means the current time.
func EnsureOpen(ctx context.Context, q Querier, tenantID string, date time.Time) error {
	if date.IsZero() {
		date = time.Now()
	}
	var closed bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM erp.inventory_cost_periods
			WHERE tenant_id = $1 AND year = $2 AND month = $3 AND status = 'closed'
		)`, tenantID, date.Year(), int(date.Month())).Scan(&closed)
	if err != nil {
		return err
	}
	if closed {
		return ErrClosed
	}
	return nil
}
