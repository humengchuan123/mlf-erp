package app

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/mlf-erp/mlf-erp/internal/modules/system/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/fieldperm"
)

type FieldPolicyService struct {
	policies    domain.FieldPolicyRepository
	users       domain.UserRepository
	roles       domain.RoleRepository
	orgs        domain.OrgRepository
	permissions domain.PermissionRepository
}

func NewFieldPolicyService(
	policies domain.FieldPolicyRepository,
	users domain.UserRepository,
	roles domain.RoleRepository,
	orgs domain.OrgRepository,
	permissions domain.PermissionRepository,
) *FieldPolicyService {
	return &FieldPolicyService{
		policies:    policies,
		users:       users,
		roles:       roles,
		orgs:        orgs,
		permissions: permissions,
	}
}

func (s *FieldPolicyService) Catalog() []fieldperm.CatalogItem {
	return fieldperm.Catalog()
}

func (s *FieldPolicyService) List(ctx context.Context, tenantID string) ([]*domain.FieldPolicy, error) {
	return s.policies.List(ctx, tenantID)
}

type UpsertFieldPolicyInput struct {
	TenantID     string
	SubjectType  string
	SubjectID    string
	Resource     string
	Field        string
	ReadMode     string
	WriteAllowed bool
	ActorID      string
}

func (s *FieldPolicyService) Upsert(
	ctx context.Context, input UpsertFieldPolicyInput,
) (*domain.FieldPolicy, *domain.FieldPolicy, error) {
	subjectType := strings.TrimSpace(input.SubjectType)
	subjectID := strings.TrimSpace(input.SubjectID)
	resource := strings.TrimSpace(input.Resource)
	field := strings.TrimSpace(input.Field)
	readMode := strings.TrimSpace(input.ReadMode)

	if !domain.ValidSubjectType(subjectType) || !domain.ValidFieldReadMode(readMode) {
		return nil, nil, domain.ErrInvalidInput
	}
	if _, ok := fieldperm.Lookup(resource, field); !ok {
		return nil, nil, domain.ErrInvalidInput
	}
	if err := validateSubjectReference(ctx, input.TenantID, subjectType, subjectID, s.users, s.roles, s.orgs); err != nil {
		return nil, nil, err
	}

	before, err := s.policies.FindBySubjectField(ctx, input.TenantID, subjectType, subjectID, resource, field)
	if errors.Is(err, domain.ErrNotFound) {
		before = nil
	} else if err != nil {
		return nil, nil, err
	}

	after, err := s.policies.Upsert(ctx, &domain.FieldPolicy{
		ID:           uuid.NewString(),
		TenantID:     input.TenantID,
		SubjectType:  subjectType,
		SubjectID:    subjectID,
		Resource:     resource,
		Field:        field,
		ReadMode:     readMode,
		WriteAllowed: input.WriteAllowed,
		UpdatedBy:    strings.TrimSpace(input.ActorID),
	})
	if err != nil {
		return nil, nil, err
	}
	if err := bumpPermissionVersion(ctx, s.permissions, input.TenantID); err != nil {
		return nil, nil, err
	}
	return before, after, nil
}

func (s *FieldPolicyService) Delete(ctx context.Context, tenantID, id, actorID string) (*domain.FieldPolicy, error) {
	before, err := s.policies.FindByID(ctx, tenantID, strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}
	if err := s.policies.Delete(ctx, tenantID, before.ID); err != nil {
		return nil, err
	}
	if err := bumpPermissionVersion(ctx, s.permissions, tenantID); err != nil {
		return nil, err
	}
	return before, nil
}

func validateSubjectID(subjectID string) error {
	if _, err := uuid.Parse(strings.TrimSpace(subjectID)); err != nil {
		return domain.ErrInvalidInput
	}
	return nil
}

func validateSubjectReference(
	ctx context.Context,
	tenantID, subjectType, subjectID string,
	users domain.UserRepository,
	roles domain.RoleRepository,
	orgs domain.OrgRepository,
) error {
	if err := validateSubjectID(subjectID); err != nil {
		return err
	}
	switch subjectType {
	case domain.SubjectTypeRole:
		_, err := roles.FindByID(ctx, tenantID, subjectID)
		return err
	case domain.SubjectTypeUser:
		_, err := users.FindByID(ctx, tenantID, subjectID)
		return err
	case domain.SubjectTypeOrg:
		_, err := orgs.FindByID(ctx, tenantID, subjectID)
		return err
	default:
		return domain.ErrInvalidInput
	}
}
