package costperiod

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

type fakeRow struct {
	closed bool
	err    error
}

func (r fakeRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	target, ok := dest[0].(*bool)
	if !ok {
		return errors.New("unexpected scan target")
	}
	*target = r.closed
	return nil
}

type fakeQuerier struct {
	row  pgx.Row
	sql  string
	args []any
}

func (q *fakeQuerier) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	q.sql = sql
	q.args = args
	return q.row
}

func TestEnsureOpen(t *testing.T) {
	queryErr := errors.New("query failed")
	date := time.Date(2026, time.December, 15, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name    string
		row     fakeRow
		wantErr error
	}{
		{name: "open", row: fakeRow{closed: false}},
		{name: "closed", row: fakeRow{closed: true}, wantErr: ErrClosed},
		{name: "query error", row: fakeRow{err: queryErr}, wantErr: queryErr},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := &fakeQuerier{row: tt.row}
			err := EnsureOpen(context.Background(), q, "tenant-1", date)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("EnsureOpen() error = %v, want %v", err, tt.wantErr)
			}
			if len(q.args) != 3 {
				t.Fatalf("EnsureOpen() args = %v, want tenant, year, month", q.args)
			}
			if q.args[0] != "tenant-1" || q.args[1] != 2026 || q.args[2] != 12 {
				t.Fatalf("EnsureOpen() args = %v, want tenant-1, 2026, 12", q.args)
			}
			if q.sql == "" {
				t.Fatal("EnsureOpen() did not query the cost period table")
			}
		})
	}
}
