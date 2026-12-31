package domain

import (
	"context"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
)

// DashboardQuery reports which summary sections the actor may read.
type DashboardQuery struct {
	SalesOrders     bool
	PurchaseOrders  bool
	Inventory       bool
	InventoryAlerts bool
	Invoices        bool
	Payments        bool
}

// DashboardMetrics holds the raw aggregated values loaded by the repository.
type DashboardMetrics struct {
	SalesOrderCount        int
	SalesOrderBaseTotal    string
	PurchaseOrderCount     int
	PurchaseOrderBaseTotal string
	InventoryMaterialCount int
	InventoryTotalValue    string
	AlertOpenCount         int
	AROutstanding          string
	APOutstanding          string
	ReceiptCount           int
	ReceiptsBase           string
	PaymentCount           int
	PaymentsBase           string
}

type SalesOrderMetric struct {
	Count     int    `json:"count"`
	BaseTotal string `json:"base_total"`
}

type PurchaseOrderMetric struct {
	Count     int    `json:"count"`
	BaseTotal string `json:"base_total"`
}

type InventoryMetric struct {
	MaterialCount int     `json:"material_count"`
	TotalValue    *string `json:"total_value,omitempty"`
}

type InventoryAlertMetric struct {
	OpenCount int `json:"open_count"`
}

type FinanceMetric struct {
	AROutstanding *string `json:"ar_outstanding,omitempty"`
	APOutstanding *string `json:"ap_outstanding,omitempty"`
	ReceiptCount  *int    `json:"receipt_count,omitempty"`
	ReceiptsBase  *string `json:"receipts_base,omitempty"`
	PaymentCount  *int    `json:"payment_count,omitempty"`
	PaymentsBase  *string `json:"payments_base,omitempty"`
}

type DashboardSummary struct {
	GeneratedAt     time.Time             `json:"generated_at"`
	Month           string                `json:"month"`
	SalesOrders     *SalesOrderMetric     `json:"sales_orders"`
	PurchaseOrders  *PurchaseOrderMetric  `json:"purchase_orders"`
	Inventory       *InventoryMetric      `json:"inventory"`
	InventoryAlerts *InventoryAlertMetric `json:"inventory_alerts"`
	Finance         *FinanceMetric        `json:"finance"`
}

type DashboardRepository interface {
	DashboardMetrics(ctx context.Context, filter scope.Filter, tenantID string, query DashboardQuery, now time.Time) (*DashboardMetrics, error)
}
