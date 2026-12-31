package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/fieldperm"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
)

// DashboardService assembles the permission-aware dashboard summary.
type DashboardService struct {
	repo domain.DashboardRepository
	now  func() time.Time
}

func NewDashboardService(repo domain.DashboardRepository) *DashboardService {
	return &DashboardService{repo: repo, now: time.Now}
}

func (s *DashboardService) currentTime() time.Time {
	if s.now == nil {
		return time.Now()
	}
	return s.now()
}

// Summary returns the dashboard sections the current actor may read. Sections
// without module read permission are omitted (nil). Protected amounts follow
// the field access snapshot on ctx: allow returns the value, mask returns
// "***" and deny (or a missing field access context) omits the key. Counts are
// never affected by field access policies.
func (s *DashboardService) Summary(ctx context.Context) (*domain.DashboardSummary, error) {
	actor, ok := auth.ActorFrom(ctx)
	if !ok || strings.TrimSpace(actor.TenantID) == "" || strings.TrimSpace(actor.UserID) == "" {
		return nil, domain.ErrInvalidInput
	}

	now := s.currentTime().UTC()
	summary := &domain.DashboardSummary{
		GeneratedAt: now,
		Month:       now.Format("2006-01"),
	}

	perm := func(code string) bool {
		return actor.IsSuperAdmin || actor.HasPermission(code)
	}
	query := domain.DashboardQuery{
		SalesOrders:     perm("sales.order.read"),
		PurchaseOrders:  perm("purchase.order.read"),
		Inventory:       perm("inventory.balance.read"),
		InventoryAlerts: perm("inventory.alert.read"),
		Invoices:        perm("finance.invoice.read"),
		Payments:        perm("finance.payment.read"),
	}
	if !query.SalesOrders && !query.PurchaseOrders && !query.Inventory &&
		!query.InventoryAlerts && !query.Invoices && !query.Payments {
		return summary, nil
	}

	metrics, err := s.repo.DashboardMetrics(ctx, scope.FromActor(ctx, actor.TenantID), actor.TenantID, query, now)
	if err != nil {
		return nil, fmt.Errorf("dashboard summary: %w", err)
	}
	if metrics == nil {
		metrics = &domain.DashboardMetrics{}
	}

	access := requestAccess(ctx)
	if query.SalesOrders {
		summary.SalesOrders = &domain.SalesOrderMetric{
			Count:     metrics.SalesOrderCount,
			BaseTotal: metrics.SalesOrderBaseTotal,
		}
	}
	if query.PurchaseOrders {
		summary.PurchaseOrders = &domain.PurchaseOrderMetric{
			Count:     metrics.PurchaseOrderCount,
			BaseTotal: metrics.PurchaseOrderBaseTotal,
		}
	}
	if query.Inventory {
		metric := &domain.InventoryMetric{MaterialCount: metrics.InventoryMaterialCount}
		switch access.ReadMode("inventory.balance", "avg_cost") {
		case fieldperm.ReadAllow:
			value := metrics.InventoryTotalValue
			metric.TotalValue = &value
		case fieldperm.ReadMask:
			value := fieldperm.MaskedValue
			metric.TotalValue = &value
		}
		summary.Inventory = metric
	}
	if query.InventoryAlerts {
		summary.InventoryAlerts = &domain.InventoryAlertMetric{OpenCount: metrics.AlertOpenCount}
	}
	if query.Invoices || query.Payments {
		finance := &domain.FinanceMetric{}
		if query.Invoices {
			switch access.ReadMode("finance.invoice", "total_amount") {
			case fieldperm.ReadAllow:
				ar, ap := metrics.AROutstanding, metrics.APOutstanding
				finance.AROutstanding = &ar
				finance.APOutstanding = &ap
			case fieldperm.ReadMask:
				ar, ap := fieldperm.MaskedValue, fieldperm.MaskedValue
				finance.AROutstanding = &ar
				finance.APOutstanding = &ap
			}
		}
		if query.Payments {
			receiptCount, paymentCount := metrics.ReceiptCount, metrics.PaymentCount
			finance.ReceiptCount = &receiptCount
			finance.PaymentCount = &paymentCount
			switch access.ReadMode("finance.payment", "amount") {
			case fieldperm.ReadAllow:
				receipts, payments := metrics.ReceiptsBase, metrics.PaymentsBase
				finance.ReceiptsBase = &receipts
				finance.PaymentsBase = &payments
			case fieldperm.ReadMask:
				receipts, payments := fieldperm.MaskedValue, fieldperm.MaskedValue
				finance.ReceiptsBase = &receipts
				finance.PaymentsBase = &payments
			}
		}
		summary.Finance = finance
	}
	return summary, nil
}
