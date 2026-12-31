package app

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
)

const (
	defaultPage       = 1
	defaultPageSize   = 20
	maxPageSize       = 200
	maxTextParamRunes = 100
)

var defaultSummaryDateReports = map[string]bool{
	"sales-summary": true, "sales-gross-profit": true, "purchase-summary": true,
}

func invalidInput(param string) error {
	return fmt.Errorf("%w: %s", domain.ErrInvalidInput, param)
}

func resolveParams(def domain.ReportDefinition, raw map[string]string, now time.Time) (map[string]string, domain.Query, error) {
	now = now.UTC()
	today := now.Format("2006-01-02")
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")

	page, pageSize := defaultPage, defaultPageSize
	if value := strings.TrimSpace(raw["page"]); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 1 {
			return nil, domain.Query{}, invalidInput("page")
		}
		page = parsed
	}
	if value := strings.TrimSpace(raw["page_size"]); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 1 || parsed > maxPageSize {
			return nil, domain.Query{}, invalidInput("page_size")
		}
		pageSize = parsed
	}
	// Reject pages whose offset (page-1)*page_size would overflow int so
	// downstream SQL offset computation cannot wrap negative.
	if page > 1 && page-1 > math.MaxInt/pageSize {
		return nil, domain.Query{}, invalidInput("page")
	}

	normalized := make(map[string]string, len(def.Params)+2)
	normalized["page"] = strconv.Itoa(page)
	normalized["page_size"] = strconv.Itoa(pageSize)

	for _, param := range def.Params {
		value := strings.TrimSpace(raw[param.Name])
		switch param.Name {
		case "start_date", "end_date", "as_of":
			if value == "" {
				switch {
				case param.Name == "as_of":
					value = today
				case defaultSummaryDateReports[def.Key] && param.Name == "start_date":
					value = monthStart
				case defaultSummaryDateReports[def.Key] && param.Name == "end_date":
					value = today
				}
			}
			if value != "" {
				if _, err := time.Parse("2006-01-02", value); err != nil {
					return nil, domain.Query{}, invalidInput(param.Name)
				}
			}
			normalized[param.Name] = value
		case "customer_id", "supplier_id", "partner_id", "warehouse_id", "material_id":
			if value != "" {
				parsed, err := uuid.Parse(value)
				if err != nil {
					return nil, domain.Query{}, invalidInput(param.Name)
				}
				value = parsed.String()
			}
			normalized[param.Name] = value
		case "doc_type":
			if value != "" {
				allowed := (def.Key == "sales-detail" && (value == "shipment" || value == "return")) ||
					(def.Key == "purchase-detail" && (value == "receipt" || value == "return"))
				if !allowed {
					return nil, domain.Query{}, invalidInput(param.Name)
				}
			}
			normalized[param.Name] = value
		case "direction":
			if value != "" && value != "in" && value != "out" {
				return nil, domain.Query{}, invalidInput(param.Name)
			}
			normalized[param.Name] = value
		case "keyword", "biz_type":
			if utf8.RuneCountInString(value) > maxTextParamRunes {
				return nil, domain.Query{}, invalidInput(param.Name)
			}
			normalized[param.Name] = value
		default:
			normalized[param.Name] = value
		}
	}

	start, err := parseOptionalDate(normalized["start_date"])
	if err != nil {
		return nil, domain.Query{}, invalidInput("start_date")
	}
	end, err := parseOptionalDate(normalized["end_date"])
	if err != nil {
		return nil, domain.Query{}, invalidInput("end_date")
	}
	if start != nil && end != nil && start.After(*end) {
		return nil, domain.Query{}, invalidInput("start_date must not be after end_date")
	}
	asOf, err := parseOptionalDate(normalized["as_of"])
	if err != nil {
		return nil, domain.Query{}, invalidInput("as_of")
	}

	query := domain.Query{
		StartDate: start, EndDate: end, AsOf: asOf,
		CustomerID: normalized["customer_id"], SupplierID: normalized["supplier_id"],
		PartnerID: normalized["partner_id"], WarehouseID: normalized["warehouse_id"],
		MaterialID: normalized["material_id"], DocType: normalized["doc_type"],
		Direction: normalized["direction"], BizType: normalized["biz_type"],
		Keyword: normalized["keyword"], Page: page, PageSize: pageSize,
	}
	return normalized, query, nil
}

func parseOptionalDate(value string) (*time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	parsed, err := time.Parse("2006-01-02", value)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}
