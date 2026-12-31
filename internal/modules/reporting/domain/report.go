package domain

import (
	"context"
	"errors"
	"time"

	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
	"github.com/shopspring/decimal"
)

var (
	ErrReportNotFound = errors.New("report not found")
	ErrInvalidInput   = errors.New("invalid report input")
	ErrExportTooLarge = errors.New("report export too large")
	ErrNotFound       = errors.New("report resource not found")
	ErrForbidden      = errors.New("report resource forbidden")
	ErrConflict       = errors.New("report conflict")
)

const (
	ReconciliationTolerance = "0.01"
	ExportRowLimit          = 50000
)

type ParamType string

const (
	ParamTypeDate   ParamType = "date"
	ParamTypeUUID   ParamType = "uuid"
	ParamTypeString ParamType = "string"
	ParamTypeEnum   ParamType = "enum"
)

type ParamOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type ReportParam struct {
	Name         string        `json:"name"`
	Label        string        `json:"label"`
	Type         ParamType     `json:"type"`
	Required     bool          `json:"required"`
	DefaultValue string        `json:"default_value,omitempty"`
	Options      []ParamOption `json:"options,omitempty"`
}

type ColumnType string

const (
	ColumnTypeString   ColumnType = "string"
	ColumnTypeDate     ColumnType = "date"
	ColumnTypeDateTime ColumnType = "datetime"
	ColumnTypeInt      ColumnType = "int"
	ColumnTypeDecimal  ColumnType = "decimal"
	ColumnTypePercent  ColumnType = "percent"
	ColumnTypeStatus   ColumnType = "status"
)

type FieldRef struct {
	Resource string
	Field    string
}

type ColumnDef struct {
	Key         string              `json:"key"`
	Title       string              `json:"title"`
	Type        ColumnType          `json:"type"`
	Align       string              `json:"align"`
	Format      string              `json:"format,omitempty"`
	ProtectedBy *FieldRef           `json:"-"`
	RowFields   map[string]FieldRef `json:"-"`
	// Summable reports whether the column is included in totals. It may be
	// aggregate-derived (for example a margin percent) rather than a row sum.
	Summable bool `json:"-"`
}

type Drilldown struct {
	ReportKey string            `json:"report_key"`
	Params    map[string]string `json:"params"`
}

type ReportRow struct {
	Values    map[string]any
	Drilldown *Drilldown
}

type ReportData struct {
	Rows   []ReportRow
	Total  int
	Totals map[string]any
}

type ReportDefinition struct {
	Key         string
	Title       string
	Category    string
	Description string
	Params      []ReportParam
	Columns     []ColumnDef
}

type Query struct {
	StartDate   *time.Time
	EndDate     *time.Time
	AsOf        *time.Time
	CustomerID  string
	SupplierID  string
	PartnerID   string
	WarehouseID string
	MaterialID  string
	DocType     string
	Direction   string
	BizType     string
	Keyword     string
	Page        int
	PageSize    int
}

type OptionItem struct {
	ID   string `json:"id"`
	Code string `json:"code"`
	Name string `json:"name"`
}

type ReportOptions struct {
	Customers  []OptionItem `json:"customers"`
	Suppliers  []OptionItem `json:"suppliers"`
	Warehouses []OptionItem `json:"warehouses"`
	Materials  []OptionItem `json:"materials"`
}

type Repository interface {
	Query(ctx context.Context, filter scope.Filter, tenantID, key string, q Query, limit, offset int) (*ReportData, error)
	Options(ctx context.Context, tenantID, keyword string) (*ReportOptions, error)
}

var reconciliationTolerance = decimal.RequireFromString(ReconciliationTolerance)

// AgeBucket returns non-negative age days and the aging bucket label for date
// relative to asOf.
func AgeBucket(asOf, date time.Time) (int, string) {
	asOfDate := time.Date(asOf.Year(), asOf.Month(), asOf.Day(), 0, 0, 0, 0, time.UTC)
	startDate := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC)
	days := int(asOfDate.Sub(startDate).Hours() / 24)
	if days < 0 {
		days = 0
	}
	switch {
	case days <= 30:
		return days, "0-30"
	case days <= 60:
		return days, "31-60"
	case days <= 90:
		return days, "61-90"
	default:
		return days, "90+"
	}
}

// MarginPercent formats gross margin percent with 2 decimals using a single
// rounding step; zero revenue returns "0.00".
func MarginPercent(revenue, profit decimal.Decimal) string {
	if revenue.IsZero() {
		return "0.00"
	}
	return profit.Mul(decimal.NewFromInt(100)).DivRound(revenue, 2).StringFixed(2)
}

func ReconciliationStatus(difference decimal.Decimal) string {
	if difference.Abs().LessThanOrEqual(reconciliationTolerance) {
		return "balanced"
	}
	return "mismatch"
}
