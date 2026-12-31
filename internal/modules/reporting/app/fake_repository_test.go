package app

import (
	"context"

	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
)

type fakeReportRepo struct {
	data       *domain.ReportData
	options    *domain.ReportOptions
	queryErr   error
	optionsErr error

	lastKey    string
	lastFilter scope.Filter
	lastTenant string
	lastQ      domain.Query
	lastLim    int
	lastOff    int

	optionsCalls       int
	lastOptionsTenant  string
	lastOptionsKeyword string
}

func (f *fakeReportRepo) Query(_ context.Context, filter scope.Filter, tenantID, key string, q domain.Query, limit, offset int) (*domain.ReportData, error) {
	f.lastKey, f.lastQ, f.lastLim, f.lastOff = key, q, limit, offset
	f.lastFilter = filter
	f.lastTenant = tenantID
	if f.queryErr != nil {
		return nil, f.queryErr
	}
	if f.data == nil {
		return &domain.ReportData{}, nil
	}
	return f.data, nil
}

func (f *fakeReportRepo) Options(_ context.Context, tenantID, keyword string) (*domain.ReportOptions, error) {
	f.optionsCalls++
	f.lastOptionsTenant = tenantID
	f.lastOptionsKeyword = keyword
	if f.optionsErr != nil {
		return nil, f.optionsErr
	}
	if f.options == nil {
		return &domain.ReportOptions{}, nil
	}
	return f.options, nil
}
