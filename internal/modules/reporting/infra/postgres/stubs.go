package postgres

import (
	"context"

	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
)

func (r *ReportRepository) inventoryBalance(context.Context, scope.Filter, string, domain.Query, int, int) (*domain.ReportData, error) {
	return nil, domain.ErrReportNotFound
}

func (r *ReportRepository) inventoryTransactions(context.Context, scope.Filter, string, domain.Query, int, int) (*domain.ReportData, error) {
	return nil, domain.ErrReportNotFound
}

func (r *ReportRepository) inventoryAging(context.Context, scope.Filter, string, domain.Query, int, int) (*domain.ReportData, error) {
	return nil, domain.ErrReportNotFound
}

func (r *ReportRepository) invoiceAging(context.Context, scope.Filter, string, string, domain.Query, int, int) (*domain.ReportData, error) {
	return nil, domain.ErrReportNotFound
}

func (r *ReportRepository) reconciliation(context.Context, scope.Filter, string, domain.Query, int, int) (*domain.ReportData, error) {
	return nil, domain.ErrReportNotFound
}

func (r *ReportRepository) Options(context.Context, string, string) (*domain.ReportOptions, error) {
	return nil, domain.ErrReportNotFound
}
