package app

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/mlf-erp/mlf-erp/internal/platform/tenant"
	"github.com/shopspring/decimal"
)

const (
	maxReasonLength = 500
	maxLineCount    = 100
)

type CodeGenerator interface {
	Next(ctx context.Context, tenantID, entity string) (string, error)
}

type CostService struct {
	repo  domain.CostRepository
	codes CodeGenerator
	now   func() time.Time
}

func NewCostService(repo domain.CostRepository, codes CodeGenerator) *CostService {
	return &CostService{repo: repo, codes: codes, now: time.Now}
}

func (s *CostService) Create(ctx context.Context, input domain.CostAdjustmentInput) (*domain.CostAdjustment, error) {
	tenantID, orgID, userID := tenantActor(ctx)
	if tenantID == "" || userID == "" {
		return nil, domain.ErrInvalidInput
	}
	reason := strings.TrimSpace(input.Reason)
	if reason == "" {
		return nil, domain.ErrReasonRequired
	}
	if utf8.RuneCountInString(reason) > maxReasonLength {
		return nil, domain.ErrInvalidInput
	}
	if input.AdjustmentDate.IsZero() || len(input.Lines) == 0 {
		return nil, domain.ErrAdjustmentInvalid
	}
	if len(input.Lines) > maxLineCount {
		return nil, domain.ErrInvalidInput
	}

	date := input.AdjustmentDate
	adjustmentDate := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC)
	nowFn := s.now
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	if adjustmentDate.After(today) {
		return nil, domain.ErrInvalidInput
	}

	seen := make(map[string]struct{}, len(input.Lines))
	lines := make([]*domain.CostAdjustmentLine, 0, len(input.Lines))
	for i, item := range input.Lines {
		warehouseID := strings.TrimSpace(item.WarehouseID)
		materialID := strings.TrimSpace(item.MaterialID)
		if warehouseID == "" || materialID == "" || item.NewAvgCost.IsNegative() {
			return nil, domain.ErrLineInvalid
		}
		if !item.NewAvgCost.Equal(item.NewAvgCost.Round(6)) {
			return nil, domain.ErrLineInvalid
		}
		key := warehouseID + ":" + materialID
		if _, exists := seen[key]; exists {
			return nil, domain.ErrDuplicateLine
		}
		seen[key] = struct{}{}
		lines = append(lines, &domain.CostAdjustmentLine{
			LineNo:      i + 1,
			WarehouseID: warehouseID,
			MaterialID:  materialID,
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
		OrgID:          orgID,
		Code:           code,
		AdjustmentDate: adjustmentDate,
		Reason:         reason,
		VoucherCode:    voucherCode,
		CreatedBy:      userID,
		LineCount:      len(lines),
		Lines:          lines,
	}
	filter := scope.FromActor(ctx, tenantID)
	if err := s.repo.CreateCostAdjustment(ctx, filter, tenantID, userID, adjustment, voucherCode); err != nil {
		return nil, err
	}
	return adjustment, nil
}

func (s *CostService) Get(ctx context.Context, id string) (*domain.CostAdjustment, error) {
	tenantID, err := requireTenant(ctx)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(id) == "" {
		return nil, domain.ErrInvalidInput
	}
	return s.repo.GetCostAdjustment(ctx, scope.FromActor(ctx, tenantID), tenantID, id)
}

func (s *CostService) List(ctx context.Context, dateFrom, dateTo time.Time, keyword string, page, pageSize int) ([]*domain.CostAdjustment, int, error) {
	tenantID, err := requireTenant(ctx)
	if err != nil {
		return nil, 0, err
	}
	if !dateFrom.IsZero() && !dateTo.IsZero() && dateFrom.After(dateTo) {
		return nil, 0, domain.ErrInvalidInput
	}
	page, pageSize = normalizePage(page, pageSize)
	return s.repo.ListCostAdjustments(ctx, scope.FromActor(ctx, tenantID), tenantID, dateFrom, dateTo, keyword, (page-1)*pageSize, pageSize)
}

func (s *CostService) Valuation(ctx context.Context, warehouseID, materialID, keyword string, page, pageSize int) ([]*domain.ValuationRow, int, decimal.Decimal, error) {
	tenantID, err := requireTenant(ctx)
	if err != nil {
		return nil, 0, decimal.Zero, err
	}
	page, pageSize = normalizePage(page, pageSize)
	return s.repo.ListValuation(ctx, scope.FromActor(ctx, tenantID), tenantID, warehouseID, materialID, keyword, (page-1)*pageSize, pageSize)
}

func (s *CostService) COGS(ctx context.Context, dateFrom, dateTo time.Time, warehouseID, materialID, keyword string, page, pageSize int) ([]*domain.COGSRow, int, decimal.Decimal, error) {
	tenantID, err := requireTenant(ctx)
	if err != nil {
		return nil, 0, decimal.Zero, err
	}
	if !dateFrom.IsZero() && !dateTo.IsZero() && dateFrom.After(dateTo) {
		return nil, 0, decimal.Zero, domain.ErrInvalidInput
	}
	page, pageSize = normalizePage(page, pageSize)
	return s.repo.ListCOGS(ctx, scope.FromActor(ctx, tenantID), tenantID, dateFrom, dateTo, warehouseID, materialID, keyword, (page-1)*pageSize, pageSize)
}

func (s *CostService) Reconciliation(ctx context.Context) (*domain.Reconciliation, error) {
	tenantID, err := requireTenant(ctx)
	if err != nil {
		return nil, err
	}
	return s.repo.Reconciliation(ctx, scope.FromActor(ctx, tenantID), tenantID, time.Now())
}

func requireTenant(ctx context.Context) (string, error) {
	tenantID := tenantIDFrom(ctx)
	if tenantID == "" {
		return "", domain.ErrInvalidInput
	}
	return tenantID, nil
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
