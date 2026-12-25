package approvalintent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type fakeRow struct {
	status string
	err    error
}

func (r fakeRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	target, ok := dest[0].(*string)
	if !ok {
		return errors.New("unexpected scan target")
	}
	*target = r.status
	return nil
}

type fakeRowQuerier struct {
	row  pgx.Row
	sql  string
	args []any
}

func (q *fakeRowQuerier) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	q.sql = sql
	q.args = args
	return q.row
}

type fakeExecQuerier struct {
	tag  pgconn.CommandTag
	err  error
	sql  string
	args []any
}

func (q *fakeExecQuerier) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	q.sql = sql
	q.args = args
	return q.tag, q.err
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

func (q *fakeQuerier) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, errors.New("unexpected exec")
}

func TestLockPending(t *testing.T) {
	queryErr := errors.New("query failed")
	tests := []struct {
		name    string
		row     fakeRow
		wantErr error
	}{
		{name: "pending", row: fakeRow{status: "pending_approval"}},
		{name: "executed", row: fakeRow{status: "executed"}, wantErr: ErrAlreadyExecuted},
		{name: "rejected", row: fakeRow{status: "rejected"}, wantErr: ErrNotPending},
		{name: "cancelled", row: fakeRow{status: "cancelled"}, wantErr: ErrNotPending},
		{name: "not found", row: fakeRow{err: pgx.ErrNoRows}, wantErr: ErrNotFound},
		{name: "query error", row: fakeRow{err: queryErr}, wantErr: queryErr},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := &fakeRowQuerier{row: tt.row}
			err := lockPending(context.Background(), q, "tenant-1", "intent-1", "sales_shipment", "source-1")
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("lockPending() error = %v, want %v", err, tt.wantErr)
			}
			if len(q.args) != 4 {
				t.Fatalf("lockPending() args = %v, want tenant, intent, type, source", q.args)
			}
			if q.args[0] != "tenant-1" || q.args[1] != "intent-1" ||
				q.args[2] != "sales_shipment" || q.args[3] != "source-1" {
				t.Fatalf("lockPending() args = %v", q.args)
			}
			if !strings.Contains(q.sql, "erp.approval_operation_requests") || !strings.Contains(q.sql, "FOR UPDATE") {
				t.Fatalf("lockPending() SQL = %q, want table lock", q.sql)
			}
		})
	}
}

func TestMarkExecuted(t *testing.T) {
	execErr := errors.New("exec failed")
	tests := []struct {
		name    string
		tag     pgconn.CommandTag
		err     error
		userID  string
		wantErr error
	}{
		{name: "updated", tag: pgconn.NewCommandTag("UPDATE 1"), userID: "user-1"},
		{name: "not pending", tag: pgconn.NewCommandTag("UPDATE 0"), userID: "user-1", wantErr: ErrNotPending},
		{name: "empty user", tag: pgconn.NewCommandTag("UPDATE 1"), userID: ""},
		{name: "exec error", err: execErr, userID: "user-1", wantErr: execErr},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := &fakeExecQuerier{tag: tt.tag, err: tt.err}
			err := markExecuted(context.Background(), q, "tenant-1", "intent-1", tt.userID)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("markExecuted() error = %v, want %v", err, tt.wantErr)
			}
			if len(q.args) != 3 {
				t.Fatalf("markExecuted() args = %v, want tenant, intent, user", q.args)
			}
			if q.args[0] != "tenant-1" || q.args[1] != "intent-1" {
				t.Fatalf("markExecuted() args = %v", q.args)
			}
			if tt.userID == "" {
				if q.args[2] != nil {
					t.Fatalf("markExecuted() executed_by = %v, want nil", q.args[2])
				}
			} else if q.args[2] != tt.userID {
				t.Fatalf("markExecuted() executed_by = %v, want %s", q.args[2], tt.userID)
			}
			if !strings.Contains(q.sql, "status = 'executed'") ||
				!strings.Contains(q.sql, "status = 'pending_approval'") ||
				!strings.Contains(q.sql, "executed_at = now()") ||
				!strings.Contains(q.sql, "executed_by") {
				t.Fatalf("markExecuted() SQL = %q, want conditional executed update", q.sql)
			}
		})
	}
}

func TestWithExecutor(t *testing.T) {
	if got := ExecutorFrom(context.Background()); got != "" {
		t.Fatalf("ExecutorFrom(background) = %q, want empty", got)
	}
	ctx := WithExecutor(context.Background(), " approver-1 ")
	if got := ExecutorFrom(ctx); got != "approver-1" {
		t.Fatalf("ExecutorFrom() = %q, want approver-1", got)
	}
	if got := ExecutorFrom(WithExecutor(context.Background(), "   ")); got != "" {
		t.Fatalf("ExecutorFrom(blank) = %q, want empty", got)
	}
}

func TestMarkExecutedUsesApprovalExecutor(t *testing.T) {
	q := &fakeExecQuerier{tag: pgconn.NewCommandTag("UPDATE 1")}
	ctx := WithExecutor(context.Background(), "approver-1")
	if err := markExecuted(ctx, q, "tenant-1", "intent-1", "requester-1"); err != nil {
		t.Fatalf("markExecuted() error = %v", err)
	}
	if len(q.args) != 3 || q.args[2] != "approver-1" {
		t.Fatalf("markExecuted() executed_by = %v, want approver-1", q.args)
	}
}

func TestHasPending(t *testing.T) {
	queryErr := errors.New("query failed")
	tests := []struct {
		name        string
		exists      bool
		rowErr      error
		excludeID   string
		wantExists  bool
		wantErr     error
		wantArgsLen int
	}{
		{name: "pending exists", exists: true, wantExists: true, wantArgsLen: 3},
		{name: "none pending", exists: false, wantExists: false, wantArgsLen: 3},
		{name: "exclude intent", exists: false, excludeID: "exclude-1", wantArgsLen: 4},
		{name: "query error", rowErr: queryErr, wantErr: queryErr, wantArgsLen: 3},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := &fakeQuerier{row: fakeBoolRow{value: tt.exists, err: tt.rowErr}}
			exists, err := HasPending(context.Background(), q, "tenant-1", "sales_shipment", "source-1", tt.excludeID)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("HasPending() error = %v, want %v", err, tt.wantErr)
			}
			if exists != tt.wantExists {
				t.Fatalf("HasPending() = %v, want %v", exists, tt.wantExists)
			}
			if len(q.args) != tt.wantArgsLen {
				t.Fatalf("HasPending() args = %v, want %d args", q.args, tt.wantArgsLen)
			}
			if q.args[0] != "tenant-1" || q.args[1] != "sales_shipment" || q.args[2] != "source-1" {
				t.Fatalf("HasPending() args = %v", q.args)
			}
			if tt.excludeID != "" {
				if q.args[3] != tt.excludeID {
					t.Fatalf("HasPending() exclude arg = %v, want %s", q.args[3], tt.excludeID)
				}
				if !strings.Contains(q.sql, "id <> $4") {
					t.Fatalf("HasPending() SQL = %q, want exclusion predicate", q.sql)
				}
			} else if strings.Contains(q.sql, "id <>") {
				t.Fatalf("HasPending() SQL = %q, must not exclude an intent", q.sql)
			}
			if !strings.Contains(q.sql, "status = 'pending_approval'") ||
				!strings.Contains(q.sql, "erp.approval_operation_requests") {
				t.Fatalf("HasPending() SQL = %q, want pending query", q.sql)
			}
		})
	}
}

type fakeBoolRow struct {
	value bool
	err   error
}

func (r fakeBoolRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	target, ok := dest[0].(*bool)
	if !ok {
		return errors.New("unexpected scan target")
	}
	*target = r.value
	return nil
}
