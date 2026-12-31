package app

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/mlf-erp/mlf-erp/internal/modules/reporting/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
)

const maxNameRunes = 100

type ViewInput struct {
	Name      string
	ReportKey string
	Params    map[string]string
	IsShared  bool
}

type ViewService struct {
	repo domain.ViewRepository
	now  func() time.Time
}

func NewViewService(repo domain.ViewRepository) *ViewService {
	return &ViewService{repo: repo, now: time.Now}
}

func (s *ViewService) currentTime() time.Time {
	if s.now == nil {
		return time.Now()
	}
	return s.now()
}

func actorOrInvalid(ctx context.Context) (auth.Actor, error) {
	actor, ok := auth.ActorFrom(ctx)
	if !ok || strings.TrimSpace(actor.TenantID) == "" || strings.TrimSpace(actor.UserID) == "" {
		return auth.Actor{}, domain.ErrInvalidInput
	}
	return actor, nil
}

func validateOpsName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if n := utf8.RuneCountInString(name); n < 1 || n > maxNameRunes {
		return "", invalidInput("name")
	}
	return name, nil
}

func lookupReportDefinition(reportKey string) (domain.ReportDefinition, string, error) {
	key := strings.TrimSpace(reportKey)
	def, ok := domain.Lookup(key)
	if !ok {
		return domain.ReportDefinition{}, "", invalidInput("report_key")
	}
	return def, key, nil
}

func validateViewInput(input ViewInput, now time.Time) (ViewInput, error) {
	name, err := validateOpsName(input.Name)
	if err != nil {
		return ViewInput{}, err
	}
	def, reportKey, err := lookupReportDefinition(input.ReportKey)
	if err != nil {
		return ViewInput{}, err
	}
	params, err := validateStoredParams(def, input.Params, now)
	if err != nil {
		return ViewInput{}, err
	}
	return ViewInput{
		Name:      name,
		ReportKey: reportKey,
		Params:    params,
		IsShared:  input.IsShared,
	}, nil
}

func (s *ViewService) List(ctx context.Context, reportKey string) ([]*domain.ReportView, error) {
	actor, err := actorOrInvalid(ctx)
	if err != nil {
		return nil, err
	}
	views, err := s.repo.ListAccessible(ctx, actor.TenantID, actor.UserID, actor.IsSuperAdmin, strings.TrimSpace(reportKey))
	if err != nil {
		return nil, err
	}
	if views == nil {
		views = make([]*domain.ReportView, 0)
	}
	for _, view := range views {
		if view == nil {
			continue
		}
		view.IsOwner = view.OwnerID == actor.UserID
		if view.Params == nil {
			view.Params = map[string]string{}
		}
	}
	return views, nil
}

func (s *ViewService) Create(ctx context.Context, input ViewInput) (*domain.ReportView, error) {
	actor, err := actorOrInvalid(ctx)
	if err != nil {
		return nil, err
	}
	now := s.currentTime().UTC()
	normalized, err := validateViewInput(input, now)
	if err != nil {
		return nil, err
	}
	view := &domain.ReportView{
		ID:        uuid.NewString(),
		TenantID:  actor.TenantID,
		OwnerID:   actor.UserID,
		Name:      normalized.Name,
		ReportKey: normalized.ReportKey,
		Params:    normalized.Params,
		IsShared:  normalized.IsShared,
		IsOwner:   true,
		CreatedAt: now,
		UpdatedAt: now,
	}
	created, err := s.repo.Create(ctx, view)
	if err != nil {
		return nil, err
	}
	if created == nil {
		created = view
	}
	created.IsOwner = true
	if created.Params == nil {
		created.Params = view.Params
	}
	return created, nil
}

func (s *ViewService) Update(ctx context.Context, id string, input ViewInput) (*domain.ReportView, error) {
	actor, err := actorOrInvalid(ctx)
	if err != nil {
		return nil, err
	}
	view, err := s.repo.FindByID(ctx, actor.TenantID, id)
	if err != nil {
		return nil, err
	}
	if view == nil {
		return nil, domain.ErrNotFound
	}
	if !actor.IsSuperAdmin && view.OwnerID != actor.UserID {
		if view.IsShared {
			return nil, domain.ErrForbidden
		}
		return nil, domain.ErrNotFound
	}
	now := s.currentTime().UTC()
	normalized, err := validateViewInput(input, now)
	if err != nil {
		return nil, err
	}
	next := *view
	if next.ID == "" {
		next.ID = id
	}
	if next.TenantID == "" {
		next.TenantID = actor.TenantID
	}
	next.Name = normalized.Name
	next.ReportKey = normalized.ReportKey
	next.Params = normalized.Params
	next.IsShared = normalized.IsShared
	next.UpdatedAt = now
	next.IsOwner = next.OwnerID == actor.UserID
	updated, err := s.repo.Update(ctx, &next)
	if err != nil {
		return nil, err
	}
	if updated == nil {
		updated = &next
	}
	if updated.Params == nil {
		updated.Params = normalized.Params
	}
	updated.IsOwner = updated.OwnerID == actor.UserID
	return updated, nil
}

func (s *ViewService) Delete(ctx context.Context, id string) error {
	actor, err := actorOrInvalid(ctx)
	if err != nil {
		return err
	}
	view, err := s.repo.FindByID(ctx, actor.TenantID, id)
	if err != nil {
		return err
	}
	if view == nil {
		return domain.ErrNotFound
	}
	if !actor.IsSuperAdmin && view.OwnerID != actor.UserID {
		if view.IsShared {
			return domain.ErrForbidden
		}
		return domain.ErrNotFound
	}
	deleteID := view.ID
	if deleteID == "" {
		deleteID = id
	}
	return s.repo.Delete(ctx, actor.TenantID, deleteID)
}
