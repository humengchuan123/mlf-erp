package app

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/mlf-erp/mlf-erp/internal/modules/system/domain"
)

type DataScopeService struct {
	dataScopes  domain.DataScopeRepository
	users       domain.UserRepository
	roles       domain.RoleRepository
	orgs        domain.OrgRepository
	permissions domain.PermissionRepository
}

func NewDataScopeService(
	dataScopes domain.DataScopeRepository,
	users domain.UserRepository,
	roles domain.RoleRepository,
	orgs domain.OrgRepository,
	permissions domain.PermissionRepository,
) *DataScopeService {
	return &DataScopeService{
		dataScopes:  dataScopes,
		users:       users,
		roles:       roles,
		orgs:        orgs,
		permissions: permissions,
	}
}

type UpsertDataScopeRuleInput struct {
	TenantID    string
	SubjectType string
	SubjectID   string
	DataScope   string
	ActorID     string
}

type DataScopePreviewUser struct {
	UserID        string
	Username      string
	DisplayName   string
	OrgID         string
	CurrentScope  string
	CurrentSource string
	PreviewScope  string
	PreviewSource string
}

type DataScopePreview struct {
	SubjectType   string
	SubjectID     string
	DataScope     string
	AffectedUsers []DataScopePreviewUser
	Total         int
}

type DataScopeEffective struct {
	UserID                  string
	Username                string
	DisplayName             string
	OrgID                   string
	PrimaryOrgID            string
	PrimaryOrg              *domain.Org
	Roles                   []string
	IsSuperAdmin            bool
	EffectiveScope          string
	EffectiveSource         string
	AccessibleOrganizations []*domain.Org
}

func (s *DataScopeService) ListRules(ctx context.Context, tenantID string) ([]*domain.DataScopeRule, error) {
	return s.dataScopes.ListRules(ctx, tenantID)
}

func (s *DataScopeService) UpsertRule(
	ctx context.Context, input UpsertDataScopeRuleInput,
) (*domain.DataScopeRule, *domain.DataScopeRule, error) {
	subjectType := strings.TrimSpace(input.SubjectType)
	dataScope := strings.TrimSpace(input.DataScope)
	if !domain.ValidSubjectType(subjectType) || !domain.ValidDataScope(dataScope) {
		return nil, nil, domain.ErrInvalidInput
	}
	subjectID, err := normalizeSubjectID(input.SubjectID)
	if err != nil {
		return nil, nil, err
	}
	if err := validateSubjectReference(ctx, input.TenantID, subjectType, subjectID, s.users, s.roles, s.orgs); err != nil {
		return nil, nil, err
	}

	before, err := s.dataScopes.FindRule(ctx, input.TenantID, subjectType, subjectID)
	if errors.Is(err, domain.ErrNotFound) {
		before = nil
	} else if err != nil {
		return nil, nil, err
	}

	after, err := s.dataScopes.UpsertRule(ctx, &domain.DataScopeRule{
		TenantID:    input.TenantID,
		SubjectType: subjectType,
		SubjectID:   subjectID,
		DataScope:   dataScope,
		UpdatedBy:   strings.TrimSpace(input.ActorID),
	})
	if err != nil {
		return nil, nil, err
	}
	if err := bumpPermissionVersion(ctx, s.permissions, input.TenantID); err != nil {
		return nil, nil, err
	}
	return before, after, nil
}

func (s *DataScopeService) DeleteRule(
	ctx context.Context, tenantID, subjectType, subjectID string,
) (*domain.DataScopeRule, error) {
	subjectType = strings.TrimSpace(subjectType)
	if !domain.ValidSubjectType(subjectType) {
		return nil, domain.ErrInvalidInput
	}
	canonicalID, err := normalizeSubjectID(subjectID)
	if err != nil {
		return nil, err
	}
	subjectID = canonicalID
	before, err := s.dataScopes.FindRule(ctx, tenantID, subjectType, subjectID)
	if err != nil {
		return nil, err
	}
	if err := s.dataScopes.DeleteRule(ctx, tenantID, subjectType, subjectID); err != nil {
		return nil, err
	}
	if err := bumpPermissionVersion(ctx, s.permissions, tenantID); err != nil {
		return nil, err
	}
	return before, nil
}

func (s *DataScopeService) Preview(
	ctx context.Context, tenantID, subjectType, subjectID, dataScope string,
) (*DataScopePreview, error) {
	subjectType = strings.TrimSpace(subjectType)
	dataScope = strings.TrimSpace(dataScope)
	if !domain.ValidSubjectType(subjectType) || !domain.ValidDataScope(dataScope) {
		return nil, domain.ErrInvalidInput
	}
	canonicalID, err := normalizeSubjectID(subjectID)
	if err != nil {
		return nil, err
	}
	subjectID = canonicalID
	if err := validateSubjectReference(ctx, tenantID, subjectType, subjectID, s.users, s.roles, s.orgs); err != nil {
		return nil, err
	}

	affected, err := s.dataScopes.UsersForSubject(ctx, tenantID, subjectType, subjectID)
	if err != nil {
		return nil, err
	}
	orgs, err := s.orgs.List(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	orgIndex := indexOrganizations(orgs)

	preview := &DataScopePreview{
		SubjectType:   subjectType,
		SubjectID:     subjectID,
		DataScope:     dataScope,
		AffectedUsers: make([]DataScopePreviewUser, 0, len(affected)),
	}
	for _, user := range affected {
		roleIDs, err := s.users.GetRoleIDs(ctx, user.TenantID, user.ID)
		if err != nil {
			return nil, err
		}
		inputs, err := s.dataScopes.LoadInputs(ctx, user.TenantID, user.ID, user.OrgID, roleIDs)
		if err != nil {
			return nil, err
		}
		current := applyDataScopeOrgFallback(
			domain.ResolveDataScope(inputs, user.IsSuperAdmin), user.OrgID, orgIndex,
		)

		previewInputs := cloneDataScopeInputs(inputs)
		switch subjectType {
		case domain.SubjectTypeUser:
			previewInputs.UserRule = &dataScope
		case domain.SubjectTypeRole:
			previewInputs.RoleRules[subjectID] = dataScope
		case domain.SubjectTypeOrg:
			if user.OrgID == subjectID {
				previewInputs.OrgRule = &dataScope
			}
		}
		proposed := applyDataScopeOrgFallback(
			domain.ResolveDataScope(previewInputs, user.IsSuperAdmin), user.OrgID, orgIndex,
		)

		preview.AffectedUsers = append(preview.AffectedUsers, DataScopePreviewUser{
			UserID:        user.ID,
			Username:      user.Username,
			DisplayName:   user.DisplayName,
			OrgID:         user.OrgID,
			CurrentScope:  current.DataScope,
			CurrentSource: current.Source,
			PreviewScope:  proposed.DataScope,
			PreviewSource: proposed.Source,
		})
	}
	sort.SliceStable(preview.AffectedUsers, func(i, j int) bool {
		return preview.AffectedUsers[i].Username < preview.AffectedUsers[j].Username
	})
	preview.Total = len(preview.AffectedUsers)
	return preview, nil
}

func (s *DataScopeService) EffectiveForUser(ctx context.Context, tenantID, userID string) (*DataScopeEffective, error) {
	canonicalUserID, err := normalizeSubjectID(userID)
	if err != nil {
		return nil, err
	}
	user, err := s.users.FindByID(ctx, tenantID, canonicalUserID)
	if err != nil {
		return nil, err
	}
	roleIDs, err := s.users.GetRoleIDs(ctx, tenantID, user.ID)
	if err != nil {
		return nil, err
	}
	roleCodes, err := s.roles.RoleCodesByUserID(ctx, tenantID, user.ID)
	if err != nil {
		return nil, err
	}
	inputs, err := s.dataScopes.LoadInputs(ctx, tenantID, user.ID, user.OrgID, roleIDs)
	if err != nil {
		return nil, err
	}
	orgs, err := s.orgs.List(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	resolved := applyDataScopeOrgFallback(
		domain.ResolveDataScope(inputs, user.IsSuperAdmin), user.OrgID, indexOrganizations(orgs),
	)
	var primaryOrg *domain.Org
	for _, org := range orgs {
		if org.ID == user.OrgID {
			primaryOrg = org
			break
		}
	}

	return &DataScopeEffective{
		UserID:                  user.ID,
		Username:                user.Username,
		DisplayName:             user.DisplayName,
		OrgID:                   user.OrgID,
		PrimaryOrgID:            user.OrgID,
		PrimaryOrg:              primaryOrg,
		Roles:                   roleCodes,
		IsSuperAdmin:            user.IsSuperAdmin,
		EffectiveScope:          resolved.DataScope,
		EffectiveSource:         resolved.Source,
		AccessibleOrganizations: accessibleOrganizations(orgs, user.OrgID, resolved.DataScope),
	}, nil
}

func cloneDataScopeInputs(inputs domain.DataScopeInputs) domain.DataScopeInputs {
	cloned := domain.DataScopeInputs{
		Membership: inputs.Membership,
		RoleRules:  make(map[string]string, len(inputs.RoleRules)),
	}
	if inputs.UserRule != nil {
		value := *inputs.UserRule
		cloned.UserRule = &value
	}
	if inputs.OrgRule != nil {
		value := *inputs.OrgRule
		cloned.OrgRule = &value
	}
	for roleID, scope := range inputs.RoleRules {
		cloned.RoleRules[roleID] = scope
	}
	return cloned
}

func indexOrganizations(orgs []*domain.Org) map[string]*domain.Org {
	index := make(map[string]*domain.Org, len(orgs))
	for _, org := range orgs {
		index[org.ID] = org
	}
	return index
}

// applyDataScopeOrgFallback mirrors authmw enforcement: when the user has no
// primary organization (or the primary org / company ancestor cannot be
// resolved), dept/company fall back to self; an explicit all remains all.
func applyDataScopeOrgFallback(
	resolved domain.DataScopeResolution, primaryOrgID string, orgsByID map[string]*domain.Org,
) domain.DataScopeResolution {
	if resolved.DataScope == domain.DataScopeAll {
		return resolved
	}
	if primaryOrgID == "" {
		resolved.DataScope = domain.DataScopeSelf
		return resolved
	}
	primary := orgsByID[primaryOrgID]
	if primary == nil {
		resolved.DataScope = domain.DataScopeSelf
		return resolved
	}
	if resolved.DataScope == domain.DataScopeCompany {
		company := primary
		for company != nil && company.Type != domain.OrgTypeCompany {
			company = orgsByID[company.ParentID]
		}
		if company == nil {
			resolved.DataScope = domain.DataScopeSelf
		}
	}
	return resolved
}

func accessibleOrganizations(orgs []*domain.Org, primaryOrgID, dataScope string) []*domain.Org {
	result := make([]*domain.Org, 0)
	if len(orgs) == 0 {
		return result
	}
	byID := make(map[string]*domain.Org, len(orgs))
	for _, org := range orgs {
		byID[org.ID] = org
	}
	if dataScope == domain.DataScopeAll {
		result = append(result, orgs...)
		sortOrganizations(result)
		return result
	}
	primary := byID[primaryOrgID]
	if primary == nil {
		return result
	}
	if dataScope == domain.DataScopeSelf {
		return []*domain.Org{primary}
	}

	path := primary.Path
	if dataScope == domain.DataScopeCompany {
		company := primary
		for company != nil && company.Type != domain.OrgTypeCompany {
			company = byID[company.ParentID]
		}
		if company == nil {
			return result
		}
		path = company.Path
	}
	for _, org := range orgs {
		if org.Path == path || strings.HasPrefix(org.Path, path+"/") {
			result = append(result, org)
		}
	}
	sortOrganizations(result)
	return result
}

func sortOrganizations(orgs []*domain.Org) {
	sort.SliceStable(orgs, func(i, j int) bool {
		if orgs[i].Path == orgs[j].Path {
			return orgs[i].Code < orgs[j].Code
		}
		return orgs[i].Path < orgs[j].Path
	})
}
