package app

import (
	"context"
	"errors"
	"testing"

	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
)

type stubReservationRepo struct {
	last       *domain.Reservation
	lastTenant string
	lastUser   string
	lastID     string
	err        error
	items      []*domain.Reservation
}

func (r *stubReservationRepo) CreateReservation(_ context.Context, _ scope.Filter, tenantID, userID string, reservation *domain.Reservation) error {
	r.last = reservation
	r.lastTenant = tenantID
	r.lastUser = userID
	if r.err != nil {
		return r.err
	}
	reservation.Status = domain.ReservationStatusActive
	reservation.OrderCode = "SO-1"
	reservation.WarehouseID = "wh-1"
	reservation.WarehouseName = "Main"
	reservation.LineCount = 1
	return nil
}

func (r *stubReservationRepo) GetReservation(context.Context, scope.Filter, string, string) (*domain.Reservation, error) {
	if len(r.items) > 0 {
		return r.items[0], nil
	}
	return nil, domain.ErrNotFound
}

func (r *stubReservationRepo) ListReservations(context.Context, scope.Filter, string, string, string, string, string, int, int) ([]*domain.Reservation, int, error) {
	return r.items, len(r.items), nil
}

func (r *stubReservationRepo) ReleaseReservation(_ context.Context, _ scope.Filter, _, userID, id string) (*domain.Reservation, error) {
	r.lastUser = userID
	r.lastID = id
	if r.err != nil {
		return nil, r.err
	}
	return &domain.Reservation{ID: id, Status: domain.ReservationStatusReleased}, nil
}

func TestReservationServiceCreate(t *testing.T) {
	repo := &stubReservationRepo{}
	codes := &sequenceCodeGen{nextCode: "RS-1"}
	svc := NewReservationService(repo, codes)
	ctx := inventoryOpsTestContext()

	if _, err := svc.Create(ctx, " "); !errors.Is(err, domain.ErrReservationInvalid) {
		t.Fatalf("Create() blank order error = %v, want ErrReservationInvalid", err)
	}
	if len(codes.entities) != 0 {
		t.Fatalf("code generator should not run for invalid input")
	}
	reservation, err := svc.Create(ctx, " order-1 ")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if len(codes.entities) != 1 || codes.entities[0] != "inventory_reservation" {
		t.Fatalf("code entities = %v", codes.entities)
	}
	if reservation.Code != "RS-1" || reservation.OrderID != "order-1" ||
		reservation.Status != domain.ReservationStatusActive ||
		reservation.CreatedBy != "user-1" || reservation.ID == "" ||
		repo.lastTenant != "tenant-1" || repo.lastUser != "user-1" {
		t.Fatalf("reservation = %+v, repo = %+v", reservation, repo)
	}
}

func TestReservationServiceRelease(t *testing.T) {
	repo := &stubReservationRepo{}
	svc := NewReservationService(repo, &sequenceCodeGen{})
	ctx := inventoryOpsTestContext()
	result, err := svc.Release(ctx, " res-1 ")
	if err != nil {
		t.Fatalf("Release() error = %v", err)
	}
	if result.Status != domain.ReservationStatusReleased || repo.lastID != "res-1" || repo.lastUser != "user-1" {
		t.Fatalf("result = %+v, repo = %+v", result, repo)
	}
	repo.err = domain.ErrInvalidStatus
	if _, err := svc.Release(ctx, "res-1"); !errors.Is(err, domain.ErrInvalidStatus) {
		t.Fatalf("Release() error = %v, want ErrInvalidStatus", err)
	}
}

func TestReservationServiceListStatusValidation(t *testing.T) {
	svc := NewReservationService(&stubReservationRepo{}, &sequenceCodeGen{})
	if _, _, err := svc.List(inventoryOpsTestContext(), "", "bogus", "", "", 1, 20); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("List() error = %v, want ErrInvalidInput", err)
	}
	items, total, err := svc.List(inventoryOpsTestContext(), "", "", "", "", 1, 20)
	if err != nil || total != 0 || len(items) != 0 {
		t.Fatalf("List() = %v, %d, %v", items, total, err)
	}
}
