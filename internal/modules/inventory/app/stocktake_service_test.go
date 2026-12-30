package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/shopspring/decimal"
)

type stubStocktakeRepo struct {
	last       *domain.Stocktake
	lastCounts []domain.StocktakeCountInput
	lastCode   string
	lastUser   string
	err        error
	items      []*domain.Stocktake
}

func (r *stubStocktakeRepo) CreateStocktake(_ context.Context, _ scope.Filter, _, userID string, stocktake *domain.Stocktake) error {
	r.last = stocktake
	r.lastUser = userID
	return r.err
}

func (r *stubStocktakeRepo) GetStocktake(context.Context, scope.Filter, string, string) (*domain.Stocktake, error) {
	if len(r.items) > 0 {
		return r.items[0], nil
	}
	return nil, domain.ErrNotFound
}

func (r *stubStocktakeRepo) ListStocktakes(context.Context, scope.Filter, string, string, string, string, time.Time, time.Time, int, int) ([]*domain.Stocktake, int, error) {
	return r.items, len(r.items), nil
}

func (r *stubStocktakeRepo) PostStocktake(_ context.Context, _ scope.Filter, _, userID, _ string, counts []domain.StocktakeCountInput, voucherCode string) (*domain.Stocktake, error) {
	r.lastCounts = counts
	r.lastCode = voucherCode
	r.lastUser = userID
	if r.err != nil {
		return nil, r.err
	}
	return &domain.Stocktake{ID: "st-1", Status: domain.StocktakeStatusPosted, VoucherCode: voucherCode}, nil
}

func (r *stubStocktakeRepo) CancelStocktake(context.Context, scope.Filter, string, string, string) (*domain.Stocktake, error) {
	if r.err != nil {
		return nil, r.err
	}
	return &domain.Stocktake{ID: "st-1", Status: domain.StocktakeStatusCancelled}, nil
}

type sequenceCodeGen struct {
	entities []string
	nextCode string
}

func (g *sequenceCodeGen) Next(_ context.Context, _ string, entity string) (string, error) {
	g.entities = append(g.entities, entity)
	return g.nextCode, nil
}

func TestStocktakeServiceCreateValidation(t *testing.T) {
	repo := &stubStocktakeRepo{}
	codes := &sequenceCodeGen{nextCode: "ST-1"}
	svc := NewStocktakeService(repo, codes)
	svc.now = func() time.Time { return time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC) }

	if _, err := svc.Create(inventoryOpsTestContext(), domain.StocktakeInput{
		WarehouseID:   "wh-1",
		StocktakeDate: time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC),
	}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("future date error = %v, want ErrInvalidInput", err)
	}
	if _, err := svc.Create(inventoryOpsTestContext(), domain.StocktakeInput{
		WarehouseID:   " ",
		StocktakeDate: time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC),
	}); !errors.Is(err, domain.ErrStocktakeInvalid) {
		t.Fatalf("empty warehouse error = %v, want ErrStocktakeInvalid", err)
	}
	stocktake, err := svc.Create(inventoryOpsTestContext(), domain.StocktakeInput{
		WarehouseID:   " wh-1 ",
		StocktakeDate: time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC),
		Remark:        " cycle ",
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if len(codes.entities) != 1 || codes.entities[0] != "inventory_stocktake" {
		t.Fatalf("code entities = %v", codes.entities)
	}
	if stocktake.Code != "ST-1" || stocktake.WarehouseID != "wh-1" || stocktake.Status != domain.StocktakeStatusCounting ||
		stocktake.Remark != "cycle" || stocktake.ID == "" || repo.lastUser != "user-1" {
		t.Fatalf("stocktake = %+v", stocktake)
	}
}

func TestStocktakeServicePostValidation(t *testing.T) {
	repo := &stubStocktakeRepo{}
	codes := &sequenceCodeGen{nextCode: "GL-1"}
	svc := NewStocktakeService(repo, codes)
	ctx := inventoryOpsTestContext()

	if _, err := svc.Post(ctx, "st-1", domain.PostStocktakeInput{Lines: []domain.StocktakeCountInput{
		{MaterialID: "mat-1", CountedQty: decimal.RequireFromString("-1")},
	}}); !errors.Is(err, domain.ErrStocktakeInvalid) {
		t.Fatalf("negative count error = %v, want ErrStocktakeInvalid", err)
	}
	if _, err := svc.Post(ctx, "st-1", domain.PostStocktakeInput{Lines: []domain.StocktakeCountInput{
		{MaterialID: "mat-1", CountedQty: decimal.RequireFromString("1.1234567")},
	}}); !errors.Is(err, domain.ErrStocktakeInvalid) {
		t.Fatalf("precision error = %v, want ErrStocktakeInvalid", err)
	}
	if _, err := svc.Post(ctx, "st-1", domain.PostStocktakeInput{Lines: []domain.StocktakeCountInput{
		{MaterialID: "mat-1", CountedQty: decimal.NewFromInt(1)},
		{MaterialID: "mat-1", CountedQty: decimal.NewFromInt(2)},
	}}); !errors.Is(err, domain.ErrStocktakeInvalid) {
		t.Fatalf("duplicate material error = %v, want ErrStocktakeInvalid", err)
	}
	if len(codes.entities) != 0 {
		t.Fatalf("code generator should not run on validation failures: %v", codes.entities)
	}

	result, err := svc.Post(ctx, "st-1", domain.PostStocktakeInput{Lines: []domain.StocktakeCountInput{
		{MaterialID: " mat-1 ", CountedQty: decimal.NewFromInt(3)},
	}})
	if err != nil {
		t.Fatalf("Post() error = %v", err)
	}
	if len(codes.entities) != 1 || codes.entities[0] != "gl_voucher" {
		t.Fatalf("code entities = %v", codes.entities)
	}
	if repo.lastCode != "GL-1" || repo.lastUser != "user-1" || len(repo.lastCounts) != 1 || repo.lastCounts[0].MaterialID != "mat-1" {
		t.Fatalf("repo call = %+v", repo)
	}
	if result.Status != domain.StocktakeStatusPosted || result.VoucherCode != "GL-1" {
		t.Fatalf("result = %+v", result)
	}
}

func TestStocktakeServiceListValidation(t *testing.T) {
	svc := NewStocktakeService(&stubStocktakeRepo{}, &sequenceCodeGen{})
	if _, _, err := svc.List(inventoryOpsTestContext(), "", "bogus", "", time.Time{}, time.Time{}, 1, 20); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("List() status error = %v, want ErrInvalidInput", err)
	}
	from := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	if _, _, err := svc.List(inventoryOpsTestContext(), "", "", "", from, to, 1, 20); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("List() date error = %v, want ErrInvalidInput", err)
	}
}
