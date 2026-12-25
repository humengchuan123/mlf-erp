package app

import (
	"context"
	"strings"

	"github.com/mlf-erp/mlf-erp/internal/modules/gl/domain"
)

type PeriodService struct {
	periods domain.PeriodRepository
	codes   CodeGenerator
}

func NewPeriodService(periods domain.PeriodRepository, codes CodeGenerator) *PeriodService {
	return &PeriodService{periods: periods, codes: codes}
}

func (s *PeriodService) List(ctx context.Context, year int) ([]*domain.Period, error) {
	tenantID, _, _ := tenantActor(ctx)
	return s.periods.List(ctx, tenantID, year)
}

func (s *PeriodService) EnsureYear(ctx context.Context, year int) error {
	tenantID, _, _ := tenantActor(ctx)
	return s.periods.EnsureYear(ctx, tenantID, year)
}

func (s *PeriodService) Close(ctx context.Context, id string) error {
	tenantID, orgID, userID := tenantActor(ctx)
	codes, err := s.nextVoucherCodes(ctx, tenantID, 3)
	if err != nil {
		return err
	}
	return s.periods.Close(ctx, tenantID, orgID, id, userID, codes[0], codes[1], codes[2])
}

// PrepareReopen loads a period for the reopen flow without consuming voucher
// codes or mutating the period.
func (s *PeriodService) PrepareReopen(ctx context.Context, id string) (*domain.Period, error) {
	tenantID, _, _ := tenantActor(ctx)
	return s.periods.Get(ctx, tenantID, strings.TrimSpace(id))
}

func (s *PeriodService) Reopen(ctx context.Context, id string) error {
	return s.reopen(ctx, id, "")
}

// ReopenForApproval reopens the period and records the approval intent as
// executed inside the reopen transaction.
func (s *PeriodService) ReopenForApproval(ctx context.Context, id, intentID string) error {
	intentID = strings.TrimSpace(intentID)
	if intentID == "" {
		return domain.ErrInvalidInput
	}
	return s.reopen(ctx, strings.TrimSpace(id), intentID)
}

func (s *PeriodService) reopen(ctx context.Context, id, approvalRequestID string) error {
	tenantID, orgID, userID := tenantActor(ctx)
	codes, err := s.nextVoucherCodes(ctx, tenantID, 3)
	if err != nil {
		return err
	}
	return s.periods.Reopen(ctx, tenantID, orgID, id, userID, codes[0], codes[1], codes[2], approvalRequestID)
}

func (s *PeriodService) CloseYear(ctx context.Context, year int) error {
	tenantID, orgID, userID := tenantActor(ctx)
	code, err := s.codes.Next(ctx, tenantID, "gl_voucher")
	if err != nil {
		return err
	}
	return s.periods.CloseYear(ctx, tenantID, orgID, year, userID, code)
}

func (s *PeriodService) YearCloseStatus(ctx context.Context, year int) (*domain.YearClose, error) {
	tenantID, _, _ := tenantActor(ctx)
	return s.periods.YearCloseStatus(ctx, tenantID, year)
}

func (s *PeriodService) nextVoucherCodes(ctx context.Context, tenantID string, count int) ([]string, error) {
	codes := make([]string, 0, count)
	for i := 0; i < count; i++ {
		code, err := s.codes.Next(ctx, tenantID, "gl_voucher")
		if err != nil {
			return nil, err
		}
		codes = append(codes, code)
	}
	return codes, nil
}
