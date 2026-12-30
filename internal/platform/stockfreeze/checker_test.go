package stockfreeze

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
)

const (
	testTenantID    = "11111111-1111-4111-8111-111111111111"
	testWarehouseID = "22222222-2222-4222-8222-222222222222"
)

type fakeRow struct {
	frozen bool
	err    error
}

func (r fakeRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	switch target := dest[0].(type) {
	case *bool:
		*target = r.frozen
	case *int:
		*target = 1
	default:
		return errors.New("unexpected scan target")
	}
	return nil
}

type fakeQuerier struct {
	row   pgx.Row
	calls int
	sql   string
	args  []any
}

func (q *fakeQuerier) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	q.calls++
	q.sql = sql
	q.args = args
	return q.row
}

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
			if errors.Is(tt.wantErr, queryErr) {
				if q.calls != 1 || len(q.args) != 1 {
					t.Fatalf("EnsureUnfrozen() query error calls = %d, args = %v", q.calls, q.args)
				}
			} else {
				if q.calls != 2 {
					t.Fatalf("EnsureUnfrozen() query calls = %d, want lock + frozen check", q.calls)
				}
				if len(q.args) != 2 || q.args[0] != testTenantID || q.args[1] != testWarehouseID {
					t.Fatalf("EnsureUnfrozen() args = %v", q.args)
				}
			}
			if q.sql == "" {
				t.Fatal("EnsureUnfrozen() did not query the stocktakes table")
			}
		})
	}
}

func TestEnsureUnfrozenSkipsEmptyIdentifiers(t *testing.T) {
	q := &fakeQuerier{row: fakeRow{frozen: true}}
	if err := EnsureUnfrozen(context.Background(), q, "", testWarehouseID); err != nil {
		t.Fatalf("EnsureUnfrozen() empty tenant error = %v", err)
	}
	if err := EnsureUnfrozen(context.Background(), q, testTenantID, ""); err != nil {
		t.Fatalf("EnsureUnfrozen() empty warehouse error = %v", err)
	}
	if q.calls != 0 {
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
	if q.calls != 0 {
		t.Fatal("EnsureUnfrozen() queried with malformed identifiers")
	}
}

func TestLockWarehouseForStocktake(t *testing.T) {
	q := &fakeQuerier{row: fakeRow{}}
	if err := LockWarehouseForStocktake(context.Background(), q, testTenantID, testWarehouseID); err != nil {
		t.Fatalf("LockWarehouseForStocktake() error = %v", err)
	}
	if q.calls != 1 || q.sql == "" {
		t.Fatalf("LockWarehouseForStocktake() calls = %d, sql = %q", q.calls, q.sql)
	}
	queryErr := errors.New("lock failed")
	q = &fakeQuerier{row: fakeRow{err: queryErr}}
	if err := LockWarehouseForStocktake(context.Background(), q, testTenantID, testWarehouseID); !errors.Is(err, queryErr) {
		t.Fatalf("LockWarehouseForStocktake() error = %v, want %v", err, queryErr)
	}
	q = &fakeQuerier{row: fakeRow{}}
	if err := LockWarehouseForStocktake(context.Background(), q, testTenantID, "bad"); err != nil {
		t.Fatalf("LockWarehouseForStocktake() malformed error = %v", err)
	}
	if q.calls != 0 {
		t.Fatal("LockWarehouseForStocktake() queried with malformed identifiers")
	}
}
