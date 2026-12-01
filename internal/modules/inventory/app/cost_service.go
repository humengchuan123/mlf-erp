package app

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/mlf-erp/mlf-erp/internal/platform/tenant"
	"github.com/shopspring/decimal"
)

type CodeGenerator interface {
	Next(ctx context.Context, tenantID, entity string) (string, error)
}

type CostService struct {
	repo  domain.CostRepository
	codes CodeGenerator
}

func NewCostService(repo domain.CostRepository, codes CodeGenerator) *CostService {
	return &CostService{repo: repo, codes: codes}
}

func (s *CostService) Create(ctx context.Context, input domain.CostAdjustmentInput) (*domain.CostAdjustment, error) {
	tenantID, _, userID := tenantActor(ctx)
	if tenantID == "" || userID == "" {
		return nil, domain.ErrInvalidInput
	}
	reason := strings.TrimSpace(input.Reason)
	if reason == "" {
		return nil, domain.ErrReasonRequired
	}
	if input.AdjustmentDate.IsZero() || len(input.Lines) == 0 {
		return nil, domain.ErrAdjustmentInvalid
	}

	seen := make(map[string]struct{}, len(input.Lines))
	lines := make([]*domain.CostAdjustmentLine, 0, len(input.Lines))
	for i, item := range input.Lines {
		if item.WarehouseID == "" || item.MaterialID == "" || item.NewAvgCost.IsNegative() {
			return nil, domain.ErrAdjustmentInvalid
		}
		if !item.NewAvgCost.Equal(item.NewAvgCost.Round(6)) {
			return nil, domain.ErrAdjustmentInvalid
		}
		key := item.WarehouseID + ":" + item.MaterialID
		if _, exists := seen[key]; exists {
			return nil, domain.ErrAdjustmentInvalid
		}
		seen[key] = struct{}{}
		lines = append(lines, &domain.CostAdjustmentLine{
			LineNo:      i + 1,
			WarehouseID: item.WarehouseID,
			MaterialID:  item.MaterialID,
			NewAvgCost:  item.NewAvgCost,
			Remark:      strings.TrimSpace(item.Remark),
		})
	}

	code, err := s.codes.Next(ctx, tenantID, "cost_adjustment")
	if err != nil {
		return nil, err
	}
	voucherCode, err := s.codes.Next(ctx, tenantID, "gl_voucher")
	if err != nil {
		return nil, err
	}

	adjustment := &domain.CostAdjustment{
		ID:             uuid.NewString(),
		TenantID:       tenantID,
		Code:           code,
		AdjustmentDate: input.AdjustmentDate,
		Reason:         reason,
		CreatedBy:      userID,
		Lines:          lines,
	}
	filter := scope.FromActor(ctx, tenantID)
	if err := s.repo.CreateCostAdjustment(ctx, filter, tenantID, userID, adjustment, voucherCode); err != nil {
		return nil, err
	}
	return s.repo.GetCostAdjustment(ctx, filter, tenantID, adjustment.ID)
}

func (s *CostService) Get(ctx context.Context, id string) (*domain.CostAdjustment, error) {
	if strings.TrimSpace(id) == "" {
		return nil, domain.ErrNotFound
	}
	tenantID := tenantIDFrom(ctx)
	return s.repo.GetCostAdjustment(ctx, scope.FromActor(ctx, tenantID), tenantID, id)
}

func (s *CostService) List(ctx context.Context, dateFrom, dateTo time.Time, keyword string, page, pageSize int) ([]*domain.CostAdjustment, int, error) {
	tenantID := tenantIDFrom(ctx)
	page, pageSize = normalizePage(page, pageSize)
	return s.repo.ListCostAdjustments(ctx, scope.FromActor(ctx, tenantID), tenantID, dateFrom, dateTo, keyword, (page-1)*pageSize, pageSize)
}

func (s *CostService) Valuation(ctx context.Context, warehouseID, materialID, keyword string, page, pageSize int) ([]*domain.ValuationRow, int, decimal.Decimal, error) {
	tenantID := tenantIDFrom(ctx)
	page, pageSize = normalizePage(page, pageSize)
	return s.repo.ListValuation(ctx, scope.FromActor(ctx, tenantID), tenantID, warehouseID, materialID, keyword, (page-1)*pageSize, pageSize)
}

func (s *CostService) COGS(ctx context.Context, dateFrom, dateTo time.Time, warehouseID, materialID, keyword string, page, pageSize int) ([]*domain.COGSRow, int, decimal.Decimal, error) {
	tenantID := tenantIDFrom(ctx)
	page, pageSize = normalizePage(page, pageSize)
	return s.repo.ListCOGS(ctx, scope.FromActor(ctx, tenantID), tenantID, dateFrom, dateTo, warehouseID, materialID, keyword, (page-1)*pageSize, pageSize)
}

func (s *CostService) Reconciliation(ctx context.Context) (*domain.Reconciliation, error) {
	tenantID := tenantIDFrom(ctx)
	return s.repo.Reconciliation(ctx, scope.FromActor(ctx, tenantID), tenantID, time.Now())
}

func tenantActor(ctx context.Context) (tenantID, orgID, userID string) {
	if info, ok := tenant.From(ctx); ok {
		tenantID = info.ID
		orgID = info.OrgID
	}
	if actor, ok := auth.ActorFrom(ctx); ok {
		userID = actor.UserID
		if orgID == "" {
			orgID = actor.OrgID
		}
	}
	return tenantID, orgID, userID
}
