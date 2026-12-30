package app

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
)

type StocktakeService struct {
	repo  domain.StocktakeRepository
	codes CodeGenerator
	now   func() time.Time
}

func NewStocktakeService(repo domain.StocktakeRepository, codes CodeGenerator) *StocktakeService {
	return &StocktakeService{repo: repo, codes: codes, now: time.Now}
}

func (s *StocktakeService) Create(ctx context.Context, input domain.StocktakeInput) (*domain.Stocktake, error) {
	tenantID, _, userID := tenantActor(ctx)
	if tenantID == "" || userID == "" {
		return nil, domain.ErrInvalidInput
	}
	stocktakeDate, ok := normalizeNotFutureDate(input.StocktakeDate, s.nowFn())
	if !ok {
		return nil, domain.ErrInvalidInput
	}
	warehouseID := strings.TrimSpace(input.WarehouseID)
	if warehouseID == "" {
		return nil, domain.ErrStocktakeInvalid
	}
	remark := strings.TrimSpace(input.Remark)
	if utf8.RuneCountInString(remark) > maxReasonLength {
		return nil, domain.ErrInvalidInput
	}
	code, err := s.codes.Next(ctx, tenantID, "inventory_stocktake")
	if err != nil {
		return nil, err
	}
	stocktake := &domain.Stocktake{
		ID:            uuid.NewString(),
		TenantID:      tenantID,
		Code:          code,
		WarehouseID:   warehouseID,
		StocktakeDate: stocktakeDate,
		Status:        domain.StocktakeStatusCounting,
		Remark:        remark,
		CreatedBy:     userID,
	}
	if err := s.repo.CreateStocktake(ctx, scope.FromActor(ctx, tenantID), tenantID, userID, stocktake); err != nil {
		return nil, err
	}
	return stocktake, nil
}

func (s *StocktakeService) Get(ctx context.Context, id string) (*domain.Stocktake, error) {
	tenantID, err := requireTenant(ctx)
	if err != nil {
		return nil, err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, domain.ErrInvalidInput
	}
	return s.repo.GetStocktake(ctx, scope.FromActor(ctx, tenantID), tenantID, id)
}

func (s *StocktakeService) List(
	ctx context.Context,
	warehouseID, status, keyword string,
	dateFrom, dateTo time.Time,
	page, pageSize int,
) ([]*domain.Stocktake, int, error) {
	tenantID, err := requireTenant(ctx)
	if err != nil {
		return nil, 0, err
	}
	status = strings.TrimSpace(status)
	if status != "" && status != domain.StocktakeStatusCounting &&
		status != domain.StocktakeStatusPosted && status != domain.StocktakeStatusCancelled {
		return nil, 0, domain.ErrInvalidInput
	}
	if !dateFrom.IsZero() && !dateTo.IsZero() && dateFrom.After(dateTo) {
		return nil, 0, domain.ErrInvalidInput
	}
	page, pageSize = normalizePage(page, pageSize)
	return s.repo.ListStocktakes(
		ctx, scope.FromActor(ctx, tenantID), tenantID,
		strings.TrimSpace(warehouseID), status, strings.TrimSpace(keyword),
		dateFrom, dateTo, (page-1)*pageSize, pageSize,
	)
}

func (s *StocktakeService) Post(ctx context.Context, id string, input domain.PostStocktakeInput) (*domain.Stocktake, error) {
	tenantID, _, userID := tenantActor(ctx)
	if tenantID == "" || userID == "" {
		return nil, domain.ErrInvalidInput
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, domain.ErrInvalidInput
	}
	seen := make(map[string]struct{}, len(input.Lines))
	counts := make([]domain.StocktakeCountInput, 0, len(input.Lines))
	for _, item := range input.Lines {
		materialID := strings.TrimSpace(item.MaterialID)
		if materialID == "" || item.CountedQty.IsNegative() ||
			!item.CountedQty.Equal(item.CountedQty.Round(6)) {
			return nil, domain.ErrStocktakeInvalid
		}
		if _, exists := seen[materialID]; exists {
			return nil, domain.ErrStocktakeInvalid
		}
		seen[materialID] = struct{}{}
		counts = append(counts, domain.StocktakeCountInput{MaterialID: materialID, CountedQty: item.CountedQty})
	}
	voucherCode, err := s.codes.Next(ctx, tenantID, "gl_voucher")
	if err != nil {
		return nil, err
	}
	return s.repo.PostStocktake(ctx, scope.FromActor(ctx, tenantID), tenantID, userID, id, counts, voucherCode)
}

func (s *StocktakeService) Cancel(ctx context.Context, id string) (*domain.Stocktake, error) {
	tenantID, _, userID := tenantActor(ctx)
	if tenantID == "" || userID == "" {
		return nil, domain.ErrInvalidInput
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, domain.ErrInvalidInput
	}
	return s.repo.CancelStocktake(ctx, scope.FromActor(ctx, tenantID), tenantID, userID, id)
}

func (s *StocktakeService) nowFn() time.Time {
	if s.now != nil {
		return s.now().UTC()
	}
	return time.Now().UTC()
}
