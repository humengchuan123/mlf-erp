package systemhttp

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mlf-erp/mlf-erp/internal/modules/system/app"
	"github.com/mlf-erp/mlf-erp/internal/modules/system/domain"
	"github.com/mlf-erp/mlf-erp/internal/platform/auth"
	"github.com/mlf-erp/mlf-erp/internal/platform/authmw"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpx"
)

type DataScopeHandler struct {
	service *app.DataScopeService
	audit   *app.AuditService
	log     *slog.Logger
}

func NewDataScopeHandler(service *app.DataScopeService, audit *app.AuditService, log *slog.Logger) *DataScopeHandler {
	return &DataScopeHandler{service: service, audit: audit, log: log}
}

func (h *DataScopeHandler) Register(group *gin.RouterGroup) {
	system := group.Group("/system")
	system.GET("/data-scope/rules", authmw.RequirePermission("system.data_scope.read"), h.listRules)
	system.PUT("/data-scope/rules", authmw.RequirePermission("system.data_scope.write"), h.upsertRule)
	system.DELETE("/data-scope/rules/:subject_type/:subject_id", authmw.RequirePermission("system.data_scope.write"), h.deleteRule)
	system.POST("/data-scope/preview", authmw.RequirePermission("system.data_scope.read"), h.preview)
	system.GET("/data-scope/users/:id", authmw.RequirePermission("system.data_scope.read"), h.userEffective)
}

type dataScopeRuleResponse struct {
	SubjectType string    `json:"subject_type"`
	SubjectID   string    `json:"subject_id"`
	SubjectCode string    `json:"subject_code"`
	SubjectName string    `json:"subject_name"`
	DataScope   string    `json:"data_scope"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type upsertDataScopeRuleRequest struct {
	SubjectType string `json:"subject_type"`
	SubjectID   string `json:"subject_id"`
	DataScope   string `json:"data_scope"`
}

type dataScopePreviewRequest struct {
	SubjectType string `json:"subject_type"`
	SubjectID   string `json:"subject_id"`
	DataScope   string `json:"data_scope"`
}

type dataScopePreviewUserResponse struct {
	UserID        string `json:"user_id"`
	Username      string `json:"username"`
	DisplayName   string `json:"display_name"`
	OrgID         string `json:"org_id"`
	CurrentScope  string `json:"current_scope"`
	CurrentSource string `json:"current_source"`
	PreviewScope  string `json:"preview_scope"`
	PreviewSource string `json:"preview_source"`
}

type dataScopePreviewResponse struct {
	SubjectType   string                         `json:"subject_type"`
	SubjectID     string                         `json:"subject_id"`
	DataScope     string                         `json:"data_scope"`
	AffectedUsers []dataScopePreviewUserResponse `json:"affected_users"`
	Total         int                            `json:"total"`
}

type dataScopeOrgResponse struct {
	ID   string `json:"id"`
	Code string `json:"code"`
	Name string `json:"name"`
	Type string `json:"type"`
	Path string `json:"path"`
}

type dataScopeEffectiveResponse struct {
	UserID                  string                 `json:"user_id"`
	Username                string                 `json:"username"`
	DisplayName             string                 `json:"display_name"`
	OrgID                   string                 `json:"org_id"`
	PrimaryOrgID            string                 `json:"primary_org_id"`
	PrimaryOrg              *dataScopeOrgResponse  `json:"primary_org"`
	Roles                   []string               `json:"roles"`
	IsSuperAdmin            bool                   `json:"is_super_admin"`
	EffectiveScope          string                 `json:"effective_scope"`
	EffectiveSource         string                 `json:"effective_source"`
	AccessibleOrganizations []dataScopeOrgResponse `json:"accessible_organizations"`
}

func toDataScopeRuleResponse(rule *domain.DataScopeRule) dataScopeRuleResponse {
	if rule == nil {
		return dataScopeRuleResponse{}
	}
	return dataScopeRuleResponse{
		SubjectType: rule.SubjectType,
		SubjectID:   rule.SubjectID,
		SubjectCode: rule.SubjectCode,
		SubjectName: rule.SubjectName,
		DataScope:   rule.DataScope,
		UpdatedAt:   rule.UpdatedAt,
	}
}

func (h *DataScopeHandler) listRules(c *gin.Context) {
	rules, err := h.service.ListRules(c.Request.Context(), tenantIDFrom(c))
	if err != nil {
		handleError(c, h.log, err)
		return
	}
	items := make([]dataScopeRuleResponse, 0, len(rules))
	for _, rule := range rules {
		items = append(items, toDataScopeRuleResponse(rule))
	}
	httpx.OK(c, items)
}

func (h *DataScopeHandler) upsertRule(c *gin.Context) {
	var request upsertDataScopeRuleRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid request body")
		return
	}

	actor, _ := auth.ActorFrom(c.Request.Context())
	before, after, err := h.service.UpsertRule(c.Request.Context(), app.UpsertDataScopeRuleInput{
		TenantID:    tenantIDFrom(c),
		SubjectType: request.SubjectType,
		SubjectID:   request.SubjectID,
		DataScope:   request.DataScope,
		ActorID:     actor.UserID,
	})
	if err != nil {
		handleError(c, h.log, err)
		return
	}

	var beforeResponse any
	if before != nil {
		beforeResponse = toDataScopeRuleResponse(before)
	}
	afterResponse := toDataScopeRuleResponse(after)
	resourceID := after.SubjectType + ":" + after.SubjectID
	recordAudit(c, h.audit, "data_scope.rule.upsert", "data_scope_rule", resourceID, beforeResponse, afterResponse)
	httpx.OK(c, afterResponse)
}

func (h *DataScopeHandler) deleteRule(c *gin.Context) {
	subjectType := c.Param("subject_type")
	subjectID := c.Param("subject_id")
	before, err := h.service.DeleteRule(c.Request.Context(), tenantIDFrom(c), subjectType, subjectID)
	if err != nil {
		handleError(c, h.log, err)
		return
	}
	resourceID := before.SubjectType + ":" + before.SubjectID
	recordAudit(c, h.audit, "data_scope.rule.delete", "data_scope_rule", resourceID, toDataScopeRuleResponse(before), nil)
	httpx.OK(c, gin.H{"subject_type": subjectType, "subject_id": subjectID, "deleted": true})
}

func (h *DataScopeHandler) preview(c *gin.Context) {
	var request dataScopePreviewRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid request body")
		return
	}
	preview, err := h.service.Preview(c.Request.Context(), tenantIDFrom(c), request.SubjectType, request.SubjectID, request.DataScope)
	if err != nil {
		handleError(c, h.log, err)
		return
	}
	users := make([]dataScopePreviewUserResponse, 0, len(preview.AffectedUsers))
	for _, user := range preview.AffectedUsers {
		users = append(users, dataScopePreviewUserResponse{
			UserID:        user.UserID,
			Username:      user.Username,
			DisplayName:   user.DisplayName,
			OrgID:         user.OrgID,
			CurrentScope:  user.CurrentScope,
			CurrentSource: user.CurrentSource,
			PreviewScope:  user.PreviewScope,
			PreviewSource: user.PreviewSource,
		})
	}
	httpx.OK(c, dataScopePreviewResponse{
		SubjectType:   preview.SubjectType,
		SubjectID:     preview.SubjectID,
		DataScope:     preview.DataScope,
		AffectedUsers: users,
		Total:         preview.Total,
	})
}

func (h *DataScopeHandler) userEffective(c *gin.Context) {
	effective, err := h.service.EffectiveForUser(c.Request.Context(), tenantIDFrom(c), c.Param("id"))
	if err != nil {
		handleError(c, h.log, err)
		return
	}
	orgs := make([]dataScopeOrgResponse, 0, len(effective.AccessibleOrganizations))
	for _, org := range effective.AccessibleOrganizations {
		orgs = append(orgs, dataScopeOrgResponse{
			ID:   org.ID,
			Code: org.Code,
			Name: org.Name,
			Type: org.Type,
			Path: org.Path,
		})
	}
	var primaryOrg *dataScopeOrgResponse
	if effective.PrimaryOrg != nil {
		primaryOrg = &dataScopeOrgResponse{
			ID:   effective.PrimaryOrg.ID,
			Code: effective.PrimaryOrg.Code,
			Name: effective.PrimaryOrg.Name,
			Type: effective.PrimaryOrg.Type,
			Path: effective.PrimaryOrg.Path,
		}
	}
	roles := effective.Roles
	if roles == nil {
		roles = []string{}
	}
	httpx.OK(c, dataScopeEffectiveResponse{
		UserID:                  effective.UserID,
		Username:                effective.Username,
		DisplayName:             effective.DisplayName,
		OrgID:                   effective.OrgID,
		PrimaryOrgID:            effective.PrimaryOrgID,
		PrimaryOrg:              primaryOrg,
		Roles:                   roles,
		IsSuperAdmin:            effective.IsSuperAdmin,
		EffectiveScope:          effective.EffectiveScope,
		EffectiveSource:         effective.EffectiveSource,
		AccessibleOrganizations: orgs,
	})
}
