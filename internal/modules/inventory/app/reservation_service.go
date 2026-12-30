package app

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
)

type ReservationService struct {
	repo  domain.ReservationRepository
	codes CodeGenerator
	now   func() time.Time
}

func NewReservationService(repo domain.ReservationRepository, codes CodeGenerator) *ReservationService {
	return &ReservationService{repo: repo, codes: codes, now: time.Now}
}

func (s *ReservationService) Create(ctx context.Context, orderID string) (*domain.Reservation, error) {
	tenantID, _, userID := tenantActor(ctx)
	if tenantID == "" || userID == "" {
		return nil, domain.ErrInvalidInput
	}
	orderID = strings.TrimSpace(orderID)
	if orderID == "" {
		return nil, domain.ErrReservationInvalid
	}
	code, err := s.codes.Next(ctx, tenantID, "inventory_reservation")
	if err != nil {
		return nil, err
	}
	reservation := &domain.Reservation{
		ID:        uuid.NewString(),
		TenantID:  tenantID,
		Code:      code,
		OrderID:   orderID,
		Status:    domain.ReservationStatusActive,
		CreatedBy: userID,
	}
	if err := s.repo.CreateReservation(ctx, scope.FromActor(ctx, tenantID), tenantID, userID, reservation); err != nil {
		return nil, err
	}
	return reservation, nil
}

func (s *ReservationService) Get(ctx context.Context, id string) (*domain.Reservation, error) {
	tenantID, err := requireTenant(ctx)
	if err != nil {
		return nil, err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, domain.ErrInvalidInput
	}
	return s.repo.GetReservation(ctx, scope.FromActor(ctx, tenantID), tenantID, id)
}

func (s *ReservationService) List(
	ctx context.Context,
	orderID, status, warehouseID, keyword string,
	page, pageSize int,
) ([]*domain.Reservation, int, error) {
	tenantID, err := requireTenant(ctx)
	if err != nil {
		return nil, 0, err
	}
	status = strings.TrimSpace(status)
	if status != "" && status != domain.ReservationStatusActive &&
		status != domain.ReservationStatusConsumed && status != domain.ReservationStatusReleased {
		return nil, 0, domain.ErrInvalidInput
	}
	page, pageSize = normalizePage(page, pageSize)
	return s.repo.ListReservations(
		ctx, scope.FromActor(ctx, tenantID), tenantID,
		strings.TrimSpace(orderID), status, strings.TrimSpace(warehouseID), strings.TrimSpace(keyword),
		(page-1)*pageSize, pageSize,
	)
}

func (s *ReservationService) Release(ctx context.Context, id string) (*domain.Reservation, error) {
	tenantID, _, userID := tenantActor(ctx)
	if tenantID == "" || userID == "" {
		return nil, domain.ErrInvalidInput
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, domain.ErrInvalidInput
	}
	return s.repo.ReleaseReservation(ctx, scope.FromActor(ctx, tenantID), tenantID, userID, id)
}
