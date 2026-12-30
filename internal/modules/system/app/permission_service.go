package app

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/mlf-erp/mlf-erp/internal/modules/system/domain"
)

var permissionCodePattern = regexp.MustCompile(`^[a-z][a-z0-9_.-]{1,99}$`)

type PermissionService struct {
	permissions domain.PermissionRepository
}

func NewPermissionService(permissions domain.PermissionRepository) *PermissionService {
	return &PermissionService{permissions: permissions}
}

type PermissionInput struct {
	Code        string
	Name        string
	Module      string
	Type        string
	Description string
}

func (s *PermissionService) List(ctx context.Context, tenantID string) ([]*domain.Permission, error) {
	return s.permissions.List(ctx, tenantID)
}

func (s *PermissionService) Create(ctx context.Context, tenantID string, input PermissionInput) (*domain.Permission, error) {
	code := strings.TrimSpace(input.Code)
	if !permissionCodePattern.MatchString(code) {
		return nil, domain.ErrInvalidInput
	}
	name, module, permissionType, description, err := normalizePermissionFields(input)
	if err != nil {
		return nil, err
	}
	permission := &domain.Permission{
		Code:          code,
		Name:          name,
		Module:        module,
		Type:          permissionType,
		Description:   description,
		IsSystem:      false,
		OwnerTenantID: tenantID,
	}
	if err := s.permissions.Create(ctx, permission); err != nil {
		return nil, err
	}
	if err := bumpPermissionVersion(ctx, s.permissions, tenantID); err != nil {
		return nil, err
	}
	return permission, nil
}

func (s *PermissionService) Update(ctx context.Context, tenantID, code string, input PermissionInput) (*domain.Permission, *domain.Permission, error) {
	existing, err := s.permissions.FindByCode(ctx, tenantID, strings.TrimSpace(code))
	if err != nil {
		return nil, nil, err
	}
	if existing.IsSystem {
		return nil, nil, domain.ErrSystemPermission
	}
	if strings.TrimSpace(input.Type) == "" {
		input.Type = existing.Type
	}
	name, module, permissionType, description, err := normalizePermissionFields(input)
	if err != nil {
		return nil, nil, err
	}
	before := *existing
	updated := *existing
	updated.Name = name
	updated.Module = module
	updated.Type = permissionType
	updated.Description = description
	if err := s.permissions.Update(ctx, tenantID, &updated); err != nil {
		return nil, nil, err
	}
	if err := bumpPermissionVersion(ctx, s.permissions, tenantID); err != nil {
		return nil, nil, err
	}
	return &before, &updated, nil
}

func (s *PermissionService) Delete(ctx context.Context, tenantID, code string) (*domain.Permission, error) {
	existing, err := s.permissions.FindByCode(ctx, tenantID, strings.TrimSpace(code))
	if err != nil {
		return nil, err
	}
	if existing.IsSystem {
		return nil, domain.ErrSystemPermission
	}
	assigned, err := s.permissions.AssignedRoleCount(ctx, tenantID, existing.Code)
	if err != nil {
		return nil, err
	}
	if assigned > 0 {
		return nil, domain.ErrPermissionInUse
	}
	if err := s.permissions.Delete(ctx, tenantID, existing.Code); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	if err := bumpPermissionVersion(ctx, s.permissions, tenantID); err != nil {
		return nil, err
	}
	return existing, nil
}

func normalizePermissionFields(input PermissionInput) (string, string, string, string, error) {
	name := strings.TrimSpace(input.Name)
	module := strings.TrimSpace(input.Module)
	permissionType := strings.TrimSpace(input.Type)
	description := strings.TrimSpace(input.Description)
	if name == "" || module == "" {
		return "", "", "", "", domain.ErrInvalidInput
	}
	if permissionType == "" {
		permissionType = domain.PermissionTypeAPI
	}
	if !domain.ValidPermissionType(permissionType) {
		return "", "", "", "", domain.ErrInvalidInput
	}
	return name, module, permissionType, description, nil
}
