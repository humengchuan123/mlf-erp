package app

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
)

// CostPeriodService validates and coordinates monthly inventory cost snapshots.
type CostPeriodService struct {
	repo domain.CostPeriodRepository
	now  func() time.Time
}

func NewCostPeriodService(repo domain.CostPeriodRepository) *CostPeriodService {
	return &CostPeriodService{repo: repo, now: time.Now}
}

func (s *CostPeriodService) List(ctx context.Context, year int, status string) ([]*domain.CostPeriod, int, error) {
	tenantID, err := requireTenant(ctx)
	if err != nil {
		return nil, 0, err
	}
	if year != 0 && (year < 2000 || year > 2100) {
		return nil, 0, domain.ErrInvalidInput
	}
	status = strings.TrimSpace(status)
	if status != "" && status != domain.CostPeriodStatusOpen && status != domain.CostPeriodStatusClosed {
		return nil, 0, domain.ErrInvalidInput
	}
	return s.repo.List(ctx, scope.FromActor(ctx, tenantID), tenantID, year, status)
}

func (s *CostPeriodService) Get(ctx context.Context, id string) (*domain.CostPeriod, error) {
	tenantID, err := requireTenant(ctx)
	if err != nil {
		return nil, err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, domain.ErrInvalidInput
	}
	return s.repo.Get(ctx, scope.FromActor(ctx, tenantID), tenantID, id)
}

func (s *CostPeriodService) Close(ctx context.Context, year, month int) (*domain.CostPeriod, error) {
	tenantID, _, userID := tenantActor(ctx)
	if tenantID == "" || userID == "" {
		return nil, domain.ErrInvalidInput
	}
	if year < 2000 || year > 2100 || month < 1 || month > 12 {
		return nil, domain.ErrInvalidInput
	}
	nowFn := s.now
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn().UTC()
	if year > now.Year() || (year == now.Year() && month > int(now.Month())) {
		return nil, domain.ErrInvalidInput
	}
	return s.repo.Close(ctx, scope.FromActor(ctx, tenantID), tenantID, userID, year, month)
}

func (s *CostPeriodService) Reopen(ctx context.Context, id, reason string) (*domain.CostPeriod, error) {
	return s.reopen(ctx, id, reason, "")
}

// PrepareReopen validates the reopen request and loads a closed cost period
// without consuming codes or writing data.
func (s *CostPeriodService) PrepareReopen(ctx context.Context, id, reason string) (*domain.CostPeriod, error) {
	tenantID, _, userID := tenantActor(ctx)
	if tenantID == "" || userID == "" {
		return nil, domain.ErrInvalidInput
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, domain.ErrInvalidInput
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, domain.ErrReasonRequired
	}
	if utf8.RuneCountInString(reason) > maxReasonLength {
		return nil, domain.ErrInvalidInput
	}
	item, err := s.repo.Get(ctx, scope.FromActor(ctx, tenantID), tenantID, id)
	if err != nil {
		return nil, err
	}
	if item.Status != domain.CostPeriodStatusClosed {
		return nil, domain.ErrConflict
	}
	return item, nil
}

// ReopenForApproval reopens the cost period and records the approval intent as
// executed inside the reopen transaction.
func (s *CostPeriodService) ReopenForApproval(ctx context.Context, id, reason, intentID string) error {
	intentID = strings.TrimSpace(intentID)
	if intentID == "" {
		return domain.ErrInvalidInput
	}
	_, err := s.reopen(ctx, id, reason, intentID)
	return err
}

func (s *CostPeriodService) reopen(ctx context.Context, id, reason, approvalRequestID string) (*domain.CostPeriod, error) {
	tenantID, _, userID := tenantActor(ctx)
	if tenantID == "" || userID == "" {
		return nil, domain.ErrInvalidInput
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, domain.ErrInvalidInput
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, domain.ErrReasonRequired
	}
	if utf8.RuneCountInString(reason) > maxReasonLength {
		return nil, domain.ErrInvalidInput
	}
	return s.repo.Reopen(ctx, scope.FromActor(ctx, tenantID), tenantID, id, userID, reason, approvalRequestID)
}
