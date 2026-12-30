package app

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
)

type AlertService struct {
	repo domain.AlertRepository
	now  func() time.Time
}

func NewAlertService(repo domain.AlertRepository) *AlertService {
	return &AlertService{repo: repo, now: time.Now}
}

func (s *AlertService) SaveRule(ctx context.Context, input domain.AlertRuleInput) (*domain.AlertRule, error) {
	tenantID, _, userID := tenantActor(ctx)
	if tenantID == "" || userID == "" {
		return nil, domain.ErrInvalidInput
	}
	warehouseID := strings.TrimSpace(input.WarehouseID)
	materialID := strings.TrimSpace(input.MaterialID)
	if warehouseID == "" || materialID == "" {
		return nil, domain.ErrAlertRuleInvalid
	}
	if input.MinQty.IsNegative() || !input.MinQty.Equal(input.MinQty.Round(6)) {
		return nil, domain.ErrAlertRuleInvalid
	}
	if input.MaxQty != nil {
		if input.MaxQty.IsNegative() || input.MaxQty.LessThan(input.MinQty) ||
			!input.MaxQty.Equal(input.MaxQty.Round(6)) {
			return nil, domain.ErrAlertRuleInvalid
		}
	}
	active := true
	if input.Active != nil {
		active = *input.Active
	}
	rule := &domain.AlertRule{
		ID:          uuid.NewString(),
		TenantID:    tenantID,
		WarehouseID: warehouseID,
		MaterialID:  materialID,
		MinQty:      input.MinQty,
		MaxQty:      input.MaxQty,
		Active:      active,
		CreatedBy:   userID,
		UpdatedBy:   userID,
	}
	if err := s.repo.SaveAlertRule(ctx, scope.FromActor(ctx, tenantID), tenantID, userID, rule); err != nil {
		return nil, err
	}
	return rule, nil
}

func (s *AlertService) ListRules(
	ctx context.Context,
	warehouseID, materialID string,
	active *bool,
	page, pageSize int,
) ([]*domain.AlertRule, int, error) {
	tenantID, err := requireTenant(ctx)
	if err != nil {
		return nil, 0, err
	}
	page, pageSize = normalizePage(page, pageSize)
	return s.repo.ListAlertRules(
		ctx, scope.FromActor(ctx, tenantID), tenantID,
		strings.TrimSpace(warehouseID), strings.TrimSpace(materialID), active,
		(page-1)*pageSize, pageSize,
	)
}

func (s *AlertService) ListAlerts(
	ctx context.Context,
	status, alertType, warehouseID, materialID string,
	page, pageSize int,
) ([]*domain.StockAlert, int, error) {
	tenantID, err := requireTenant(ctx)
	if err != nil {
		return nil, 0, err
	}
	status = strings.TrimSpace(status)
	if status != "" && status != "active" && status != "resolved" {
		return nil, 0, domain.ErrInvalidInput
	}
	alertType = strings.TrimSpace(alertType)
	if alertType != "" && alertType != "low" && alertType != "high" {
		return nil, 0, domain.ErrInvalidInput
	}
	page, pageSize = normalizePage(page, pageSize)
	return s.repo.ListAlerts(
		ctx, scope.FromActor(ctx, tenantID), tenantID,
		status, alertType, strings.TrimSpace(warehouseID), strings.TrimSpace(materialID),
		(page-1)*pageSize, pageSize,
	)
}
