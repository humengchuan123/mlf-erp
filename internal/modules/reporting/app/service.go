package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/mlf-erp/mlf-erp/internal/platform/tabular"
)

const (
	ContentTypeCSV  = "text/csv; charset=utf-8"
	ContentTypeXLSX = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
)

type CatalogItem struct {
	Key         string `json:"key"`
	Title       string `json:"title"`
	Category    string `json:"category"`
	Description string `json:"description"`
}

type Metadata struct {
	Key         string               `json:"key"`
	Title       string               `json:"title"`
	Category    string               `json:"category"`
	Description string               `json:"description"`
	Params      []domain.ReportParam `json:"params"`
	Columns     []domain.ColumnDef   `json:"columns"`
	Exportable  bool                 `json:"exportable"`
}

type DataResponse struct {
	ReportKey   string             `json:"report_key"`
	Columns     []domain.ColumnDef `json:"columns"`
	Items       []map[string]any   `json:"items"`
	Total       int                `json:"total"`
	Page        int                `json:"page"`
	PageSize    int                `json:"page_size"`
	Totals      map[string]any     `json:"totals"`
	GeneratedAt time.Time          `json:"generated_at"`
}

type ExportFile struct {
	Filename    string
	ContentType string
	Body        []byte
	RowCount    int
	Params      map[string]string
	Format      string
}

type ReportService struct {
	repo domain.Repository
	now  func() time.Time
}

func NewReportService(repo domain.Repository) *ReportService {
	return &ReportService{repo: repo, now: time.Now}
}

func (s *ReportService) currentTime() time.Time {
	if s.now == nil {
		return time.Now()
	}
	return s.now()
}

func (s *ReportService) Catalog() []CatalogItem {
	defs := domain.Catalog()
	items := make([]CatalogItem, 0, len(defs))
	for _, def := range defs {
		items = append(items, CatalogItem{
			Key: def.Key, Title: def.Title, Category: def.Category, Description: def.Description,
		})
	}
	return items
}

func (s *ReportService) Metadata(ctx context.Context, key string) (*Metadata, error) {
	actor, ok := auth.ActorFrom(ctx)
	if !ok || actor.TenantID == "" {
		return nil, domain.ErrInvalidInput
	}
	def, ok := domain.Lookup(key)
	if !ok {
		return nil, domain.ErrReportNotFound
	}
	normalized, _, err := resolveParams(def, nil, s.currentTime())
	if err != nil {
		return nil, err
	}
	params := make([]domain.ReportParam, len(def.Params))
	for i, param := range def.Params {
		if param.Options != nil {
			options := make([]domain.ParamOption, len(param.Options))
			copy(options, param.Options)
			param.Options = options
		}
		param.DefaultValue = normalized[param.Name]
		params[i] = param
	}
	access := requestAccess(ctx)
	exportable := actor.IsSuperAdmin || actor.HasPermission("report.export")
	return &Metadata{
		Key: def.Key, Title: def.Title, Category: def.Category, Description: def.Description,
		Params: params, Columns: visibleColumns(access, def), Exportable: exportable,
	}, nil
}

func (s *ReportService) Data(ctx context.Context, key string, raw map[string]string) (*DataResponse, error) {
	actor, ok := auth.ActorFrom(ctx)
	if !ok || actor.TenantID == "" {
		return nil, domain.ErrInvalidInput
	}
	def, ok := domain.Lookup(key)
	if !ok {
		return nil, domain.ErrReportNotFound
	}
	now := s.currentTime().UTC()
	_, query, err := resolveParams(def, raw, now)
	if err != nil {
		return nil, err
	}
	data, err := s.repo.Query(ctx, scope.FromActor(ctx, actor.TenantID), actor.TenantID, key, query, query.PageSize, (query.Page-1)*query.PageSize)
	if err != nil {
		return nil, err
	}
	if data == nil {
		data = &domain.ReportData{}
	}
	access := requestAccess(ctx)
	columns := visibleColumns(access, def)
	items := make([]map[string]any, 0, len(data.Rows))
	for _, row := range data.Rows {
		items = append(items, buildItem(access, columns, row))
	}
	totals := filterTotals(access, columns, data.Totals)
	if totals == nil {
		totals = map[string]any{}
	}
	return &DataResponse{
		ReportKey: key, Columns: columns, Items: items, Total: data.Total,
		Page: query.Page, PageSize: query.PageSize, Totals: totals, GeneratedAt: now,
	}, nil
}

func (s *ReportService) Export(ctx context.Context, key, format string, raw map[string]string) (*ExportFile, error) {
	actor, ok := auth.ActorFrom(ctx)
	if !ok || actor.TenantID == "" {
		return nil, domain.ErrInvalidInput
	}
	def, ok := domain.Lookup(key)
	if !ok {
		return nil, domain.ErrReportNotFound
	}
	format = strings.ToLower(strings.TrimSpace(format))
	if format != "csv" && format != "xlsx" {
		return nil, invalidInput("format")
	}
	now := s.currentTime().UTC()
	normalized, query, err := resolveParams(def, raw, now)
	if err != nil {
		return nil, err
	}
	data, err := s.repo.Query(ctx, scope.FromActor(ctx, actor.TenantID), actor.TenantID, key, query, domain.ExportRowLimit+1, 0)
	if err != nil {
		return nil, err
	}
	if data == nil {
		data = &domain.ReportData{}
	}
	if data.Total > domain.ExportRowLimit || len(data.Rows) > domain.ExportRowLimit {
		return nil, domain.ErrExportTooLarge
	}
	access := requestAccess(ctx)
	columns := visibleColumns(access, def)
	items := make([]map[string]any, 0, len(data.Rows))
	for _, row := range data.Rows {
		items = append(items, buildItem(access, columns, row))
	}
	headers := make([]string, len(columns))
	for i, col := range columns {
		headers[i] = col.Title
	}
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		row := make([]string, len(columns))
		for i, col := range columns {
			if value, ok := item[col.Key]; ok {
				row[i] = fmt.Sprint(value)
			}
		}
		rows = append(rows, row)
	}
	totalsMap := filterTotals(access, columns, data.Totals)
	totalsRow := make([]string, len(columns))
	for i, col := range columns {
		if i == 0 {
			totalsRow[i] = "合计"
			continue
		}
		if !col.Summable {
			continue
		}
		if value, ok := totalsMap[col.Key]; ok {
			totalsRow[i] = fmt.Sprint(value)
		}
	}
	table := tabular.Table{Headers: headers, Rows: rows, Totals: totalsRow}
	var body []byte
	var contentType string
	if format == "csv" {
		body, err = tabular.WriteCSV(table)
		contentType = ContentTypeCSV
	} else {
		body, err = tabular.WriteXLSX(table)
		contentType = ContentTypeXLSX
	}
	if err != nil {
		return nil, err
	}
	params := make(map[string]string, len(def.Params))
	for _, param := range def.Params {
		params[param.Name] = normalized[param.Name]
	}
	filename := fmt.Sprintf("report-%s-%s.%s", key, now.Format("20060102-150405"), format)
	return &ExportFile{
		Filename: filename, ContentType: contentType, Body: body,
		RowCount: len(rows), Params: params, Format: format,
	}, nil
}

func (s *ReportService) Options(ctx context.Context, keyword string) (*domain.ReportOptions, error) {
	actor, ok := auth.ActorFrom(ctx)
	if !ok || actor.TenantID == "" {
		return nil, domain.ErrInvalidInput
	}
	return s.repo.Options(ctx, actor.TenantID, strings.TrimSpace(keyword))
}
