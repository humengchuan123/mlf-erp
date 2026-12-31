package app

import (
	"context"

	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/fieldperm"
)

func requestAccess(ctx context.Context) fieldperm.Access {
	if access, ok := fieldperm.AccessFrom(ctx); ok {
		return access
	}
	return fieldperm.BuildAccess(nil, fieldperm.Subject{})
}

func visibleColumns(access fieldperm.Access, def domain.ReportDefinition) []domain.ColumnDef {
	result := make([]domain.ColumnDef, 0, len(def.Columns))
	for _, col := range def.Columns {
		if columnVisible(access, col) {
			result = append(result, col)
		}
	}
	return result
}

func columnVisible(access fieldperm.Access, col domain.ColumnDef) bool {
	if col.ProtectedBy != nil {
		return access.ReadMode(col.ProtectedBy.Resource, col.ProtectedBy.Field) != fieldperm.ReadDeny
	}
	if len(col.RowFields) > 0 {
		for _, ref := range col.RowFields {
			if access.ReadMode(ref.Resource, ref.Field) != fieldperm.ReadDeny {
				return true
			}
		}
		return false
	}
	return true
}

func rowGroupKey(row domain.ReportRow) string {
	value, _ := row.Values["account"].(string)
	return value
}

func columnFieldRef(col domain.ColumnDef, rowKey string) (domain.FieldRef, bool) {
	if col.ProtectedBy != nil {
		return *col.ProtectedBy, true
	}
	if len(col.RowFields) > 0 {
		ref, ok := col.RowFields[rowKey]
		if !ok {
			// Unknown row groups default to deny so protected row-level
			// values are never emitted without an explicit mapping.
			return domain.FieldRef{}, true
		}
		return ref, true
	}
	return domain.FieldRef{}, false
}

func buildItem(access fieldperm.Access, columns []domain.ColumnDef, row domain.ReportRow) map[string]any {
	item := make(map[string]any, len(columns)+1)
	rowKey := rowGroupKey(row)
	for _, col := range columns {
		value, ok := row.Values[col.Key]
		if !ok {
			continue
		}
		ref, protected := columnFieldRef(col, rowKey)
		if protected {
			switch access.ReadMode(ref.Resource, ref.Field) {
			case fieldperm.ReadAllow:
				item[col.Key] = value
			case fieldperm.ReadMask:
				item[col.Key] = fieldperm.MaskedValue
			default:
				// ReadDeny and any unexpected mode omit the value.
			}
			continue
		}
		item[col.Key] = value
	}
	if row.Drilldown != nil {
		item["drilldown"] = row.Drilldown
	}
	return item
}

func filterTotals(access fieldperm.Access, columns []domain.ColumnDef, totals map[string]any) map[string]any {
	result := make(map[string]any)
	for _, col := range columns {
		if !col.Summable {
			continue
		}
		value, ok := totals[col.Key]
		if !ok {
			continue
		}
		if col.ProtectedBy != nil {
			switch access.ReadMode(col.ProtectedBy.Resource, col.ProtectedBy.Field) {
			case fieldperm.ReadAllow:
				result[col.Key] = value
			case fieldperm.ReadMask:
				result[col.Key] = fieldperm.MaskedValue
			}
			continue
		}
		if len(col.RowFields) > 0 {
			anyDeny, anyMask := false, false
			for _, ref := range col.RowFields {
				switch access.ReadMode(ref.Resource, ref.Field) {
				case fieldperm.ReadDeny:
					anyDeny = true
				case fieldperm.ReadMask:
					anyMask = true
				}
			}
			if anyDeny {
				continue
			}
			if anyMask {
				result[col.Key] = fieldperm.MaskedValue
				continue
			}
		}
		result[col.Key] = value
	}
	return result
}
