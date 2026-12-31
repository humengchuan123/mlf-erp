package postgres

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
)

type reportQueries struct {
	count  string
	totals string // empty when the report has no totals query
	rows   string // does not include LIMIT/OFFSET
}

// normalizeUTCTime converts PostgreSQL timestamptz values (which pgx decodes
// into the process local zone) back to UTC so reporting operations APIs always
// emit RFC3339 UTC timestamps as required by the design spec.
func normalizeUTCTime(value time.Time) time.Time {
	return value.UTC()
}

func normalizeUTCTimePtr(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	converted := value.UTC()
	return &converted
}

func (r *ReportRepository) runReport(
	ctx context.Context,
	query reportQueries,
	args []any,
	limit, offset int,
) (*domain.ReportData, error) {
	// Count, totals and rows share one read-only snapshot so concurrent
	// postings cannot make the page disagree with its total or totals.
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return nil, fmt.Errorf("begin report transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	var total int
	if err := tx.QueryRow(ctx, query.count, args...).Scan(&total); err != nil {
		return nil, fmt.Errorf("count report rows: %w", err)
	}
	totals := map[string]any{}
	if query.totals != "" {
		rows, err := tx.Query(ctx, query.totals, args...)
		if err != nil {
			return nil, fmt.Errorf("aggregate report totals: %w", err)
		}
		maps, scanErr := scanMapRows(rows)
		rows.Close()
		if scanErr != nil {
			return nil, fmt.Errorf("scan report totals: %w", scanErr)
		}
		if len(maps) > 0 {
			totals = maps[0]
		}
	}
	pageArgs := append(append([]any{}, args...), limit, offset)
	pageSQL := fmt.Sprintf("%s LIMIT $%d OFFSET $%d", query.rows, len(args)+1, len(args)+2)
	rows, err := tx.Query(ctx, pageSQL, pageArgs...)
	if err != nil {
		return nil, fmt.Errorf("query report rows: %w", err)
	}
	maps, scanErr := scanMapRows(rows)
	rows.Close()
	if scanErr != nil {
		return nil, fmt.Errorf("scan report rows: %w", scanErr)
	}
	resultRows := make([]domain.ReportRow, 0, len(maps))
	for _, item := range maps {
		resultRows = append(resultRows, domain.ReportRow{Values: item})
	}
	return &domain.ReportData{Rows: resultRows, Total: total, Totals: totals}, nil
}

func scanMapRows(rows pgx.Rows) ([]map[string]any, error) {
	fields := rows.FieldDescriptions()
	result := make([]map[string]any, 0)
	for rows.Next() {
		values, err := rows.Values()
		if err != nil {
			return nil, err
		}
		item := make(map[string]any, len(fields))
		for i, field := range fields {
			switch v := values[i].(type) {
			case nil:
				item[field.Name] = ""
			case string:
				item[field.Name] = v
			case []byte:
				item[field.Name] = string(v)
			case int16:
				item[field.Name] = int(v)
			case int32:
				item[field.Name] = int(v)
			case int64:
				item[field.Name] = int(v)
			default:
				item[field.Name] = fmt.Sprint(v)
			}
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func addArg(args []any, value any) ([]any, string) {
	args = append(args, value)
	return args, fmt.Sprintf("$%d", len(args))
}

func appendDateLower(where string, args []any, column string, value *time.Time) (string, []any) {
	if value == nil {
		return where, args
	}
	var ph string
	args, ph = addArg(args, value.Format("2006-01-02"))
	return where + fmt.Sprintf(" AND %s >= %s::date", column, ph), args
}

func appendDateUpper(where string, args []any, column string, value *time.Time) (string, []any) {
	if value == nil {
		return where, args
	}
	var ph string
	args, ph = addArg(args, value.Format("2006-01-02"))
	return where + fmt.Sprintf(" AND %s <= %s::date", column, ph), args
}

// appendTimestampLower filters a timestamptz column by the start of a
// YYYY-MM-DD date in the database session timezone. The column stays
// unmodified so btree indexes on it remain usable.
func appendTimestampLower(where string, args []any, column string, value *time.Time) (string, []any) {
	if value == nil {
		return where, args
	}
	var ph string
	args, ph = addArg(args, value.Format("2006-01-02"))
	return where + fmt.Sprintf(" AND %s >= %s::date", column, ph), args
}

// appendTimestampUpper filters a timestamptz column up to and including a
// YYYY-MM-DD date in the database session timezone using an exclusive
// next-day boundary. The column stays unmodified so btree indexes remain usable.
func appendTimestampUpper(where string, args []any, column string, value *time.Time) (string, []any) {
	if value == nil {
		return where, args
	}
	var ph string
	args, ph = addArg(args, value.Format("2006-01-02"))
	return where + fmt.Sprintf(" AND %s < (%s::date + 1)", column, ph), args
}

func appendEqual(where string, args []any, column, value string) (string, []any) {
	if value == "" {
		return where, args
	}
	var ph string
	args, ph = addArg(args, value)
	return where + fmt.Sprintf(" AND %s = %s", column, ph), args
}

func appendKeyword(where string, args []any, keyword string, columns ...string) (string, []any) {
	if keyword == "" {
		return where, args
	}
	var ph string
	args, ph = addArg(args, "%"+keyword+"%")
	parts := make([]string, 0, len(columns))
	for _, column := range columns {
		parts = append(parts, fmt.Sprintf("%s ILIKE %s", column, ph))
	}
	return where + " AND (" + strings.Join(parts, " OR ") + ")", args
}

func monthRange(month string) (string, string, bool) {
	parsed, err := time.Parse("2006-01", month)
	if err != nil {
		return "", "", false
	}
	start := time.Date(parsed.Year(), parsed.Month(), 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 1, -1)
	return start.Format("2006-01-02"), end.Format("2006-01-02"), true
}

func asOfDate(value *time.Time) string {
	if value == nil {
		return time.Now().UTC().Format("2006-01-02")
	}
	return value.Format("2006-01-02")
}

func sliceRows(rows []domain.ReportRow, limit, offset int) []domain.ReportRow {
	if limit <= 0 || offset >= len(rows) {
		return []domain.ReportRow{}
	}
	if offset < 0 {
		offset = 0
	}
	end := len(rows)
	if limit < end-offset {
		end = offset + limit
	}
	result := make([]domain.ReportRow, end-offset)
	copy(result, rows[offset:end])
	return result
}

// detailReportQueries builds the shared count/totals/rows queries for
// line-level sales and purchase detail reports. The CTE must expose a
// "filtered" relation with numeric quantity, unit_price, base_net, base_tax,
// base_gross, unit_cost, cost_amount and a hidden line_id column.
// partnerColumns is one of the package's constant column lists; docType is
// always bound through a placeholder.
func detailReportQueries(
	cteSQL string,
	args []any,
	docType, partnerColumns string,
) (reportQueries, []any) {
	docTypeCond := ""
	if docType != "" {
		args = append(args, docType)
		docTypeCond = fmt.Sprintf(" AND doc_type = $%d", len(args))
	}

	rows := fmt.Sprintf(`
SELECT date, doc_type, doc_code, order_code, %s,
       warehouse_code, warehouse_name, material_code, material_name,
       round(quantity, 6)::text AS quantity,
       round(unit_price, 4)::text AS unit_price,
       round(base_net, 4)::text AS base_net,
       round(base_tax, 4)::text AS base_tax,
       round(base_gross, 4)::text AS base_gross,
       round(unit_cost, 6)::text AS unit_cost,
       round(cost_amount, 4)::text AS cost_amount
FROM filtered
WHERE 1 = 1%s
ORDER BY date DESC, doc_code DESC, material_code ASC, line_id ASC`, partnerColumns, docTypeCond)
	count := cteSQL + `
SELECT count(*)::int
FROM filtered
WHERE 1 = 1` + docTypeCond
	totals := cteSQL + `
SELECT round(COALESCE(SUM(quantity), 0), 6)::text AS quantity,
       round(COALESCE(SUM(base_net), 0), 4)::text AS base_net,
       round(COALESCE(SUM(base_tax), 0), 4)::text AS base_tax,
       round(COALESCE(SUM(base_gross), 0), 4)::text AS base_gross,
       round(COALESCE(SUM(cost_amount), 0), 4)::text AS cost_amount
FROM filtered
WHERE 1 = 1` + docTypeCond

	return reportQueries{count: count, totals: totals, rows: cteSQL + rows}, args
}
