package postgres

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
)

type ReportRepository struct {
	db *pgxpool.Pool
}

var _ domain.Repository = (*ReportRepository)(nil)

func NewReportRepository(db *pgxpool.Pool) *ReportRepository {
	return &ReportRepository{db: db}
}

func (r *ReportRepository) Query(
	ctx context.Context,
	filter scope.Filter,
	tenantID, key string,
	q domain.Query,
	limit, offset int,
) (*domain.ReportData, error) {
	switch key {
	case "sales-summary":
		return r.salesSummary(ctx, filter, tenantID, q, limit, offset)
	case "sales-detail":
		return r.salesDetail(ctx, filter, tenantID, q, limit, offset)
	case "sales-gross-profit":
		return r.salesGrossProfit(ctx, filter, tenantID, q, limit, offset)
	case "purchase-summary":
		return r.purchaseSummary(ctx, filter, tenantID, q, limit, offset)
	case "purchase-detail":
		return r.purchaseDetail(ctx, filter, tenantID, q, limit, offset)
	case "inventory-balance":
		return r.inventoryBalance(ctx, filter, tenantID, q, limit, offset)
	case "inventory-transactions":
		return r.inventoryTransactions(ctx, filter, tenantID, q, limit, offset)
	case "inventory-aging":
		return r.inventoryAging(ctx, filter, tenantID, q, limit, offset)
	case "ar-aging":
		return r.invoiceAging(ctx, filter, tenantID, "receivable", q, limit, offset)
	case "ap-aging":
		return r.invoiceAging(ctx, filter, tenantID, "payable", q, limit, offset)
	case "subledger-gl-reconciliation":
		return r.reconciliation(ctx, filter, tenantID, q, limit, offset)
	default:
		return nil, domain.ErrReportNotFound
	}
}
