package stockfreeze

import (
	"context"
	"errors"
	"strings"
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
	sqls  []string
	args  []any
	keys  []string
}

func (q *fakeQuerier) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	q.calls++
	q.sqls = append(q.sqls, sql)
	q.args = args
	if len(args) > 0 {
		if key, ok := args[0].(string); ok {
			q.keys = append(q.keys, key)
		}
	}
	return q.row
}

type fakeTx struct {
	pgx.Tx
	q *fakeQuerier
}

func (t fakeTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	return t.q.QueryRow(ctx, sql, args...)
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
			err := EnsureUnfrozen(context.Background(), fakeTx{q: q}, testTenantID, testWarehouseID)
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
				if len(q.keys) == 0 || q.keys[0] != warehouseLockKey(testTenantID, testWarehouseID) {
					t.Fatalf("EnsureUnfrozen() lock keys = %v", q.keys)
				}
			}
			if len(q.sqls) == 0 || q.sqls[len(q.sqls)-1] == "" {
				t.Fatal("EnsureUnfrozen() did not query the stocktakes table")
			}
		})
	}
}

func TestEnsureUnfrozenSkipsEmptyIdentifiers(t *testing.T) {
	q := &fakeQuerier{row: fakeRow{frozen: true}}
	if err := EnsureUnfrozen(context.Background(), fakeTx{q: q}, "", testWarehouseID); err != nil {
		t.Fatalf("EnsureUnfrozen() empty tenant error = %v", err)
	}
	if err := EnsureUnfrozen(context.Background(), fakeTx{q: q}, testTenantID, ""); err != nil {
		t.Fatalf("EnsureUnfrozen() empty warehouse error = %v", err)
	}
	if q.calls != 0 {
		t.Fatal("EnsureUnfrozen() queried with empty identifiers")
	}
}

func TestEnsureUnfrozenSkipsMalformedIdentifiers(t *testing.T) {
	q := &fakeQuerier{row: fakeRow{frozen: true}}
	if err := EnsureUnfrozen(context.Background(), fakeTx{q: q}, testTenantID, "not-a-uuid"); err != nil {
		t.Fatalf("EnsureUnfrozen() malformed warehouse error = %v", err)
	}
	if err := EnsureUnfrozen(context.Background(), fakeTx{q: q}, "not-a-uuid", testWarehouseID); err != nil {
		t.Fatalf("EnsureUnfrozen() malformed tenant error = %v", err)
	}
	if q.calls != 0 {
		t.Fatal("EnsureUnfrozen() queried with malformed identifiers")
	}
}

func TestLockWarehouseForStocktake(t *testing.T) {
	q := &fakeQuerier{row: fakeRow{}}
	if err := LockWarehouseForStocktake(context.Background(), fakeTx{q: q}, testTenantID, testWarehouseID); err != nil {
		t.Fatalf("LockWarehouseForStocktake() error = %v", err)
	}
	if q.calls != 1 || len(q.sqls) == 0 || q.sqls[0] == "" {
		t.Fatalf("LockWarehouseForStocktake() calls = %d, sqls = %v", q.calls, q.sqls)
	}
	queryErr := errors.New("lock failed")
	q = &fakeQuerier{row: fakeRow{err: queryErr}}
	if err := LockWarehouseForStocktake(context.Background(), fakeTx{q: q}, testTenantID, testWarehouseID); !errors.Is(err, queryErr) {
		t.Fatalf("LockWarehouseForStocktake() error = %v, want %v", err, queryErr)
	}
	q = &fakeQuerier{row: fakeRow{}}
	if err := LockWarehouseForStocktake(context.Background(), fakeTx{q: q}, testTenantID, "bad"); err != nil {
		t.Fatalf("LockWarehouseForStocktake() malformed error = %v", err)
	}
	if q.calls != 0 {
		t.Fatal("LockWarehouseForStocktake() queried with malformed identifiers")
	}
}

func TestWarehouseLockKeyCanonicalizesUUIDs(t *testing.T) {
	upperTenant := strings.ToUpper(testTenantID)
	upperWarehouse := strings.ToUpper(testWarehouseID)
	if got, want := warehouseLockKey(upperTenant, upperWarehouse), warehouseLockKey(testTenantID, testWarehouseID); got != want {
		t.Fatalf("warehouseLockKey(upper) = %q, want %q", got, want)
	}
	q := &fakeQuerier{row: fakeRow{}}
	if err := EnsureUnfrozen(context.Background(), fakeTx{q: q}, upperTenant, upperWarehouse); err != nil {
		t.Fatalf("EnsureUnfrozen() uppercase error = %v", err)
	}
	if len(q.keys) == 0 || q.keys[0] != warehouseLockKey(testTenantID, testWarehouseID) {
		t.Fatalf("EnsureUnfrozen() uppercase lock key = %v", q.keys)
	}
}
