package domain

import (
	"context"
	"errors"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/shopspring/decimal"
)

var ErrAlertRuleInvalid = errors.New("invalid alert rule")

type AlertRule struct {
	ID            string           `json:"id"`
	TenantID      string           `json:"tenant_id"`
	OrgID         string           `json:"org_id"`
	WarehouseID   string           `json:"warehouse_id"`
	WarehouseName string           `json:"warehouse_name"`
	MaterialID    string           `json:"material_id"`
	MaterialCode  string           `json:"material_code"`
	MaterialName  string           `json:"material_name"`
	MinQty        decimal.Decimal  `json:"min_qty"`
	MaxQty        *decimal.Decimal `json:"max_qty"`
	Active        bool             `json:"active"`
	CreatedBy     string           `json:"created_by"`
	UpdatedBy     string           `json:"updated_by"`
	CreatedAt     time.Time        `json:"created_at"`
	UpdatedAt     time.Time        `json:"updated_at"`
}

type AlertRuleInput struct {
	WarehouseID string
	MaterialID  string
	MinQty      decimal.Decimal
	MaxQty      *decimal.Decimal
	Active      *bool
}

type StockAlert struct {
	ID            string           `json:"id"`
	TenantID      string           `json:"tenant_id"`
	RuleID        string           `json:"rule_id"`
	WarehouseID   string           `json:"warehouse_id"`
	WarehouseName string           `json:"warehouse_name"`
	MaterialID    string           `json:"material_id"`
	MaterialCode  string           `json:"material_code"`
	MaterialName  string           `json:"material_name"`
	AlertType     string           `json:"alert_type"`
	Status        string           `json:"status"`
	AvailableQty  decimal.Decimal  `json:"available_qty"`
	MinQty        decimal.Decimal  `json:"min_qty"`
	MaxQty        *decimal.Decimal `json:"max_qty"`
	TriggeredAt   time.Time        `json:"triggered_at"`
	ResolvedAt    *time.Time       `json:"resolved_at"`
	UpdatedAt     time.Time        `json:"updated_at"`
}

type AlertRepository interface {
	SaveAlertRule(ctx context.Context, filter scope.Filter, tenantID, userID string, rule *AlertRule) error
	ListAlertRules(
		ctx context.Context,
		filter scope.Filter,
		tenantID, warehouseID, materialID string,
		active *bool,
		offset, limit int,
	) ([]*AlertRule, int, error)
	ListAlerts(
		ctx context.Context,
		filter scope.Filter,
		tenantID, status, alertType, warehouseID, materialID string,
		offset, limit int,
	) ([]*StockAlert, int, error)
}
