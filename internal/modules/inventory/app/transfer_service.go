package app

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/mlf-erp/mlf-erp/internal/modules/inventory/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/scope"
)

type TransferService struct {
	repo  domain.TransferRepository
	codes CodeGenerator
	now   func() time.Time
}

func NewTransferService(repo domain.TransferRepository, codes CodeGenerator) *TransferService {
	return &TransferService{repo: repo, codes: codes, now: time.Now}
}

func (s *TransferService) Create(ctx context.Context, input domain.TransferInput) (*domain.Transfer, error) {
	tenantID, _, userID := tenantActor(ctx)
	if tenantID == "" || userID == "" {
		return nil, domain.ErrInvalidInput
	}
	reason := strings.TrimSpace(input.Reason)
	if reason == "" {
		return nil, domain.ErrReasonRequired
	}
	if utf8.RuneCountInString(reason) > maxReasonLength {
		return nil, domain.ErrInvalidInput
	}
	transferDate, ok := normalizeNotFutureDate(input.TransferDate, s.nowFn())
	if !ok {
		return nil, domain.ErrInvalidInput
	}
	fromWarehouseID := strings.TrimSpace(input.FromWarehouseID)
	toWarehouseID := strings.TrimSpace(input.ToWarehouseID)
	if fromWarehouseID == "" || toWarehouseID == "" || fromWarehouseID == toWarehouseID {
		return nil, domain.ErrTransferInvalid
	}
	if len(input.Lines) == 0 || len(input.Lines) > maxLineCount {
		return nil, domain.ErrTransferInvalid
	}

	seen := make(map[string]struct{}, len(input.Lines))
	lines := make([]*domain.TransferLine, 0, len(input.Lines))
	for i, item := range input.Lines {
		materialID := strings.TrimSpace(item.MaterialID)
		if materialID == "" || !item.Quantity.IsPositive() ||
			!item.Quantity.Equal(item.Quantity.Round(6)) {
			return nil, domain.ErrTransferInvalid
		}
		if _, exists := seen[materialID]; exists {
			return nil, domain.ErrTransferInvalid
		}
		seen[materialID] = struct{}{}
		lines = append(lines, &domain.TransferLine{
			LineNo:     i + 1,
			MaterialID: materialID,
			Quantity:   item.Quantity,
			Remark:     strings.TrimSpace(item.Remark),
		})
	}

	code, err := s.codes.Next(ctx, tenantID, "inventory_transfer")
	if err != nil {
		return nil, err
	}
	transfer := &domain.Transfer{
		ID:              uuid.NewString(),
		TenantID:        tenantID,
		Code:            code,
		TransferDate:    transferDate,
		FromWarehouseID: fromWarehouseID,
		ToWarehouseID:   toWarehouseID,
		Status:          domain.TransferStatusPosted,
		Reason:          reason,
		Remark:          strings.TrimSpace(input.Remark),
		CreatedBy:       userID,
		LineCount:       len(lines),
		Lines:           lines,
	}
	if err := s.repo.CreateTransfer(ctx, scope.FromActor(ctx, tenantID), tenantID, userID, transfer); err != nil {
		return nil, err
	}
	return transfer, nil
}

func (s *TransferService) Get(ctx context.Context, id string) (*domain.Transfer, error) {
	tenantID, err := requireTenant(ctx)
	if err != nil {
		return nil, err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, domain.ErrInvalidInput
	}
	return s.repo.GetTransfer(ctx, scope.FromActor(ctx, tenantID), tenantID, id)
}

func (s *TransferService) List(
	ctx context.Context,
	warehouseID, materialID, keyword string,
	dateFrom, dateTo time.Time,
	page, pageSize int,
) ([]*domain.Transfer, int, error) {
	tenantID, err := requireTenant(ctx)
	if err != nil {
		return nil, 0, err
	}
	if !dateFrom.IsZero() && !dateTo.IsZero() && dateFrom.After(dateTo) {
		return nil, 0, domain.ErrInvalidInput
	}
	page, pageSize = normalizePage(page, pageSize)
	return s.repo.ListTransfers(
		ctx, scope.FromActor(ctx, tenantID), tenantID,
		strings.TrimSpace(warehouseID), strings.TrimSpace(materialID), strings.TrimSpace(keyword),
		dateFrom, dateTo, (page-1)*pageSize, pageSize,
	)
}

func (s *TransferService) nowFn() time.Time {
	if s.now != nil {
		return s.now().UTC()
	}
	return time.Now().UTC()
}

// normalizeNotFutureDate normalizes a calendar date to UTC midnight and rejects
// zero values or dates after the current UTC day.
func normalizeNotFutureDate(date, now time.Time) (time.Time, bool) {
	if date.IsZero() {
		return time.Time{}, false
	}
	normalized := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	if normalized.After(today) {
		return time.Time{}, false
	}
	return normalized, true
}
