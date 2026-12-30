package stockfreeze

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
)

type fakeRow struct {
	frozen bool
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
	*target = r.frozen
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

const (
	testTenantID    = "11111111-1111-4111-8111-111111111111"
	testWarehouseID = "22222222-2222-4222-8222-222222222222"
)

func TestEnsureUnfrozen(t *testing.T) {
	queryErr := errors.New("query failed")
	tests := []struct {
		name    string
		row     fakeRow
		wantErr error
	}{
		{name: "unfrozen", row: fakeRow{frozen: false}},
		{name: "frozen", row: fakeRow{frozen: true}, wantErr: ErrFrozen},
		{name: "query error", row: fakeRow{err: queryErr}, wantErr: queryErr},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := &fakeQuerier{row: tt.row}
			err := EnsureUnfrozen(context.Background(), q, testTenantID, testWarehouseID)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("EnsureUnfrozen() error = %v, want %v", err, tt.wantErr)
			}
			if len(q.args) != 2 || q.args[0] != testTenantID || q.args[1] != testWarehouseID {
				t.Fatalf("EnsureUnfrozen() args = %v", q.args)
			}
			if q.sql == "" {
				t.Fatal("EnsureUnfrozen() did not query the stocktakes table")
			}
		})
	}
}

func TestEnsureUnfrozenSkipsEmptyIdentifiers(t *testing.T) {
	q := &fakeQuerier{row: fakeRow{frozen: true}}
	if err := EnsureUnfrozen(context.Background(), q, "", "warehouse-1"); err != nil {
		t.Fatalf("EnsureUnfrozen() empty tenant error = %v", err)
	}
	if err := EnsureUnfrozen(context.Background(), q, "tenant-1", ""); err != nil {
		t.Fatalf("EnsureUnfrozen() empty warehouse error = %v", err)
	}
	if q.sql != "" {
		t.Fatal("EnsureUnfrozen() queried with empty identifiers")
	}
}

func TestEnsureUnfrozenSkipsMalformedIdentifiers(t *testing.T) {
	q := &fakeQuerier{row: fakeRow{frozen: true}}
	if err := EnsureUnfrozen(context.Background(), q, testTenantID, "not-a-uuid"); err != nil {
		t.Fatalf("EnsureUnfrozen() malformed warehouse error = %v", err)
	}
	if err := EnsureUnfrozen(context.Background(), q, "not-a-uuid", testWarehouseID); err != nil {
		t.Fatalf("EnsureUnfrozen() malformed tenant error = %v", err)
	}
	if q.sql != "" {
		t.Fatal("EnsureUnfrozen() queried with malformed identifiers")
	}
}
