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

type FieldPolicyHandler struct {
	service *app.FieldPolicyService
	audit   *app.AuditService
	log     *slog.Logger
}

func NewFieldPolicyHandler(service *app.FieldPolicyService, audit *app.AuditService, log *slog.Logger) *FieldPolicyHandler {
	return &FieldPolicyHandler{service: service, audit: audit, log: log}
}

func (h *FieldPolicyHandler) Register(group *gin.RouterGroup) {
	system := group.Group("/system")
	system.GET("/field-policies/catalog", authmw.RequirePermission("system.field_policy.read"), h.catalog)
	system.GET("/field-policies", authmw.RequirePermission("system.field_policy.read"), h.list)
	system.PUT("/field-policies", authmw.RequirePermission("system.field_policy.write"), h.upsert)
	system.DELETE("/field-policies/:id", authmw.RequirePermission("system.field_policy.write"), h.delete)
}

type fieldPolicyResponse struct {
	ID           string    `json:"id"`
	SubjectType  string    `json:"subject_type"`
	SubjectID    string    `json:"subject_id"`
	SubjectCode  string    `json:"subject_code"`
	SubjectName  string    `json:"subject_name"`
	Resource     string    `json:"resource"`
	Field        string    `json:"field"`
	ReadMode     string    `json:"read_mode"`
	WriteAllowed bool      `json:"write_allowed"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type upsertFieldPolicyRequest struct {
	SubjectType  string `json:"subject_type"`
	SubjectID    string `json:"subject_id"`
	Resource     string `json:"resource"`
	Field        string `json:"field"`
	ReadMode     string `json:"read_mode"`
	WriteAllowed bool   `json:"write_allowed"`
}

func toFieldPolicyResponse(policy *domain.FieldPolicy) fieldPolicyResponse {
	if policy == nil {
		return fieldPolicyResponse{}
	}
	return fieldPolicyResponse{
		ID:           policy.ID,
		SubjectType:  policy.SubjectType,
		SubjectID:    policy.SubjectID,
		SubjectCode:  policy.SubjectCode,
		SubjectName:  policy.SubjectName,
		Resource:     policy.Resource,
		Field:        policy.Field,
		ReadMode:     policy.ReadMode,
		WriteAllowed: policy.WriteAllowed,
		UpdatedAt:    policy.UpdatedAt,
	}
}

func (h *FieldPolicyHandler) catalog(c *gin.Context) {
	httpx.OK(c, h.service.Catalog())
}

func (h *FieldPolicyHandler) list(c *gin.Context) {
	policies, err := h.service.List(c.Request.Context(), tenantIDFrom(c))
	if err != nil {
		handleError(c, h.log, err)
		return
	}
	items := make([]fieldPolicyResponse, 0, len(policies))
	for _, policy := range policies {
		items = append(items, toFieldPolicyResponse(policy))
	}
	httpx.OK(c, items)
}

func (h *FieldPolicyHandler) upsert(c *gin.Context) {
	var request upsertFieldPolicyRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid request body")
		return
	}

	actor, _ := auth.ActorFrom(c.Request.Context())
	before, after, err := h.service.Upsert(c.Request.Context(), app.UpsertFieldPolicyInput{
		TenantID:     tenantIDFrom(c),
		SubjectType:  request.SubjectType,
		SubjectID:    request.SubjectID,
		Resource:     request.Resource,
		Field:        request.Field,
		ReadMode:     request.ReadMode,
		WriteAllowed: request.WriteAllowed,
		ActorID:      actor.UserID,
	})
	if err != nil {
		handleError(c, h.log, err)
		return
	}

	var beforeResponse any
	if before != nil {
		beforeResponse = toFieldPolicyResponse(before)
	}
	afterResponse := toFieldPolicyResponse(after)
	recordAudit(c, h.audit, "field_policy.upsert", "field_policy", after.ID, beforeResponse, afterResponse)
	httpx.OK(c, afterResponse)
}

func (h *FieldPolicyHandler) delete(c *gin.Context) {
	actor, _ := auth.ActorFrom(c.Request.Context())
	before, err := h.service.Delete(c.Request.Context(), tenantIDFrom(c), c.Param("id"), actor.UserID)
	if err != nil {
		handleError(c, h.log, err)
		return
	}
	recordAudit(c, h.audit, "field_policy.delete", "field_policy", before.ID, toFieldPolicyResponse(before), nil)
	httpx.OK(c, gin.H{"id": before.ID, "deleted": true})
}
