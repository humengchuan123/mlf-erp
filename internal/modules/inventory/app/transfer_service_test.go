package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/mlf-erp/mlf-erp/internal/platform/tenant"
	"github.com/shopspring/decimal"
)

func TestNormalizeNotFutureDate(t *testing.T) {
	now := time.Date(2026, 12, 30, 15, 0, 0, 0, time.UTC)
	sameDay := time.Date(2026, 12, 30, 23, 59, 0, 0, time.FixedZone("X", 8*3600))
	got, ok := normalizeNotFutureDate(sameDay, now)
	if !ok {
		t.Fatal("same UTC day should be accepted")
	}
	if got.Location() != time.UTC || got.Hour() != 0 || got.Year() != 2026 || got.Month() != 12 || got.Day() != 30 {
		t.Fatalf("normalized date = %v", got)
	}
	if _, ok := normalizeNotFutureDate(time.Time{}, now); ok {
		t.Fatal("zero date should be rejected")
	}
	if _, ok := normalizeNotFutureDate(now.AddDate(0, 0, 1), now); ok {
		t.Fatal("future date should be rejected")
	}
}

type stubCodeGen struct {
	entity string
	code   string
	err    error
	calls  int
}

func (g *stubCodeGen) Next(_ context.Context, _ string, entity string) (string, error) {
	g.calls++
	g.entity = entity
	if g.err != nil {
		return "", g.err
	}
	return g.code, nil
}

type stubTransferRepo struct {
	last       *domain.Transfer
	lastFilter scope.Filter
	lastTenant string
	lastUser   string
	err        error
	items      []*domain.Transfer
	total      int
}

func (r *stubTransferRepo) CreateTransfer(_ context.Context, filter scope.Filter, tenantID, userID string, transfer *domain.Transfer) error {
	r.last = transfer
	r.lastFilter = filter
	r.lastTenant = tenantID
	r.lastUser = userID
	return r.err
}

func (r *stubTransferRepo) GetTransfer(context.Context, scope.Filter, string, string) (*domain.Transfer, error) {
	if len(r.items) > 0 {
		return r.items[0], nil
	}
	return nil, domain.ErrNotFound
}

func (r *stubTransferRepo) ListTransfers(context.Context, scope.Filter, string, string, string, string, time.Time, time.Time, int, int) ([]*domain.Transfer, int, error) {
	return r.items, r.total, nil
}

func inventoryOpsTestContext() context.Context {
	ctx := tenant.With(context.Background(), tenant.Info{ID: "tenant-1", OrgID: "org-1"})
	return auth.WithActor(ctx, auth.Actor{UserID: "user-1", TenantID: "tenant-1", OrgID: "org-1", DataScope: "all"})
}

func TestTransferServiceCreateValidation(t *testing.T) {
	repo := &stubTransferRepo{}
	codes := &stubCodeGen{code: "TR-20261230-0001"}
	svc := NewTransferService(repo, codes)
	svc.now = func() time.Time { return time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC) }
	validLine := domain.TransferLineInput{MaterialID: "mat-1", Quantity: decimal.RequireFromString("2.5")}
	base := domain.TransferInput{
		TransferDate:    time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC),
		FromWarehouseID: "wh-1",
		ToWarehouseID:   "wh-2",
		Reason:          "rebalance",
		Lines:           []domain.TransferLineInput{validLine},
	}

	tests := []struct {
		name    string
		mutate  func(*domain.TransferInput)
		wantErr error
	}{
		{name: "reason empty", mutate: func(in *domain.TransferInput) { in.Reason = "  " }, wantErr: domain.ErrReasonRequired},
		{name: "reason too long", mutate: func(in *domain.TransferInput) {
			in.Reason = string(make([]rune, 501))
		}, wantErr: domain.ErrInvalidInput},
		{name: "future date", mutate: func(in *domain.TransferInput) { in.TransferDate = in.TransferDate.AddDate(0, 0, 1) }, wantErr: domain.ErrInvalidInput},
		{name: "zero date", mutate: func(in *domain.TransferInput) { in.TransferDate = time.Time{} }, wantErr: domain.ErrInvalidInput},
		{name: "same warehouse", mutate: func(in *domain.TransferInput) { in.ToWarehouseID = in.FromWarehouseID }, wantErr: domain.ErrTransferInvalid},
		{name: "no lines", mutate: func(in *domain.TransferInput) { in.Lines = nil }, wantErr: domain.ErrTransferInvalid},
		{name: "too many lines", mutate: func(in *domain.TransferInput) {
			lines := make([]domain.TransferLineInput, 101)
			for i := range lines {
				lines[i] = domain.TransferLineInput{MaterialID: string(rune('a' + i)), Quantity: decimal.NewFromInt(1)}
			}
			in.Lines = lines
		}, wantErr: domain.ErrTransferInvalid},
		{name: "zero quantity", mutate: func(in *domain.TransferInput) { in.Lines[0].Quantity = decimal.Zero }, wantErr: domain.ErrTransferInvalid},
		{name: "negative quantity", mutate: func(in *domain.TransferInput) { in.Lines[0].Quantity = decimal.NewFromInt(-1) }, wantErr: domain.ErrTransferInvalid},
		{name: "too many decimals", mutate: func(in *domain.TransferInput) { in.Lines[0].Quantity = decimal.RequireFromString("1.1234567") }, wantErr: domain.ErrTransferInvalid},
		{name: "empty material", mutate: func(in *domain.TransferInput) { in.Lines[0].MaterialID = " " }, wantErr: domain.ErrTransferInvalid},
		{name: "duplicate material", mutate: func(in *domain.TransferInput) { in.Lines = append(in.Lines, validLine) }, wantErr: domain.ErrTransferInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := base
			in.Lines = append([]domain.TransferLineInput(nil), base.Lines...)
			tt.mutate(&in)
			_, err := svc.Create(inventoryOpsTestContext(), in)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Create() error = %v, want %v", err, tt.wantErr)
			}
		})
	}
	if repo.last != nil {
		t.Fatal("repo should not be called on validation failures")
	}
}

func TestTransferServiceCreateSuccess(t *testing.T) {
	repo := &stubTransferRepo{}
	codes := &stubCodeGen{code: "TR-20261230-0001"}
	svc := NewTransferService(repo, codes)
	svc.now = func() time.Time { return time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC) }

	transfer, err := svc.Create(inventoryOpsTestContext(), domain.TransferInput{
		TransferDate:    time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC),
		FromWarehouseID: " wh-1 ",
		ToWarehouseID:   "wh-2",
		Reason:          " rebalance ",
		Remark:          " note ",
		Lines: []domain.TransferLineInput{
			{MaterialID: "mat-1", Quantity: decimal.RequireFromString("2.5")},
			{MaterialID: "mat-2", Quantity: decimal.RequireFromString("1")},
		},
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if codes.entity != "inventory_transfer" || codes.calls != 1 {
		t.Fatalf("code generator = %+v", codes)
	}
	if repo.last != transfer || repo.lastTenant != "tenant-1" || repo.lastUser != "user-1" {
		t.Fatalf("repo args = %+v", repo)
	}
	if repo.lastFilter.DataScope != "all" {
		t.Fatalf("filter = %+v", repo.lastFilter)
	}
	if transfer.Code != "TR-20261230-0001" || transfer.FromWarehouseID != "wh-1" ||
		transfer.Reason != "rebalance" || transfer.Remark != "note" ||
		transfer.Status != domain.TransferStatusPosted || transfer.LineCount != 2 ||
		transfer.ID == "" || len(transfer.Lines) != 2 || transfer.Lines[1].LineNo != 2 {
		t.Fatalf("transfer = %+v", transfer)
	}
}

func TestTransferServiceListRejectsInvertedRange(t *testing.T) {
	svc := NewTransferService(&stubTransferRepo{}, &stubCodeGen{})
	from := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	if _, _, err := svc.List(inventoryOpsTestContext(), "", "", "", from, to, 1, 20); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("List() error = %v, want ErrInvalidInput", err)
	}
}

func TestTransferServiceRequiresActor(t *testing.T) {
	svc := NewTransferService(&stubTransferRepo{}, &stubCodeGen{})
	if _, err := svc.Create(context.Background(), domain.TransferInput{}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("Create() error = %v, want ErrInvalidInput", err)
	}
}
