package postgres

import (
	"context"
	"fmt"

	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
)

func (r *ReportRepository) Options(ctx context.Context, tenantID, keyword string) (*domain.ReportOptions, error) {
	args := []any{tenantID}
	keywordCond := ""
	if keyword != "" {
		args = append(args, "%"+keyword+"%")
		keywordCond = " AND (code ILIKE $2 OR name ILIKE $2)"
	}

	customers, err := r.queryOptions(ctx, `
SELECT id::text, code, name
FROM erp.partners
WHERE tenant_id = $1 AND status = 'active' AND type IN ('customer', 'both')`+keywordCond+`
ORDER BY code ASC, id ASC`, args...)
	if err != nil {
		return nil, fmt.Errorf("query customer options: %w", err)
	}
	suppliers, err := r.queryOptions(ctx, `
SELECT id::text, code, name
FROM erp.partners
WHERE tenant_id = $1 AND status = 'active' AND type IN ('supplier', 'both')`+keywordCond+`
ORDER BY code ASC, id ASC`, args...)
	if err != nil {
		return nil, fmt.Errorf("query supplier options: %w", err)
	}
	warehouses, err := r.queryOptions(ctx, `
SELECT id::text, code, name
FROM erp.warehouses
WHERE tenant_id = $1 AND status = 'active'`+keywordCond+`
ORDER BY code ASC, id ASC`, args...)
	if err != nil {
		return nil, fmt.Errorf("query warehouse options: %w", err)
	}
	materials, err := r.queryOptions(ctx, `
SELECT id::text, code, name
FROM erp.materials
WHERE tenant_id = $1 AND status = 'active'`+keywordCond+`
ORDER BY code ASC, id ASC`, args...)
	if err != nil {
		return nil, fmt.Errorf("query material options: %w", err)
	}

	return &domain.ReportOptions{
		Customers:  customers,
		Suppliers:  suppliers,
		Warehouses: warehouses,
		Materials:  materials,
	}, nil
}

func (r *ReportRepository) queryOptions(ctx context.Context, query string, args ...any) ([]domain.OptionItem, error) {
	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]domain.OptionItem, 0)
	for rows.Next() {
		var item domain.OptionItem
		if err := rows.Scan(&item.ID, &item.Code, &item.Name); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}
