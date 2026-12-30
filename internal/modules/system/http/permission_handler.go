package systemhttp

import (
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/mlf-erp/mlf-erp/internal/modules/system/app"
	"github.com/mlf-erp/mlf-erp/internal/platform/authmw"
	"github.com/mlf-erp/mlf-erp/internal/platform/httpx"
)

type PermissionHandler struct {
	service *app.PermissionService
	audit   *app.AuditService
	log     *slog.Logger
}

func NewPermissionHandler(service *app.PermissionService, audit *app.AuditService, log *slog.Logger) *PermissionHandler {
	return &PermissionHandler{service: service, audit: audit, log: log}
}

func (h *PermissionHandler) Register(group *gin.RouterGroup) {
	system := group.Group("/system")
	system.POST("/permissions", authmw.RequirePermission("system.permission.write"), h.create)
	system.PUT("/permissions/:code", authmw.RequirePermission("system.permission.write"), h.update)
	system.DELETE("/permissions/:code", authmw.RequirePermission("system.permission.write"), h.delete)
}

type permissionRequest struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	Module      string `json:"module"`
	Type        string `json:"type"`
	Description string `json:"description"`
}

func (h *PermissionHandler) create(c *gin.Context) {
	var request permissionRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid request body")
		return
	}

	permission, err := h.service.Create(c.Request.Context(), tenantIDFrom(c), app.PermissionInput{
		Code:        request.Code,
		Name:        request.Name,
		Module:      request.Module,
		Type:        request.Type,
		Description: request.Description,
	})
	if err != nil {
		handleError(c, h.log, err)
		return
	}

	response := toPermissionResponse(permission)
	recordAudit(c, h.audit, "permission.create", "permission", permission.Code, nil, response)
	httpx.Created(c, response)
}

func (h *PermissionHandler) update(c *gin.Context) {
	var request permissionRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		httpx.Error(c, http.StatusBadRequest, httpx.CodeBadRequest, "invalid request body")
		return
	}

	before, after, err := h.service.Update(c.Request.Context(), tenantIDFrom(c), c.Param("code"), app.PermissionInput{
		Code:        c.Param("code"),
		Name:        request.Name,
		Module:      request.Module,
		Type:        request.Type,
		Description: request.Description,
	})
	if err != nil {
		handleError(c, h.log, err)
		return
	}

	response := toPermissionResponse(after)
	recordAudit(c, h.audit, "permission.update", "permission", after.Code, toPermissionResponse(before), response)
	httpx.OK(c, response)
}

func (h *PermissionHandler) delete(c *gin.Context) {
	code := c.Param("code")
	before, err := h.service.Delete(c.Request.Context(), tenantIDFrom(c), code)
	if err != nil {
		handleError(c, h.log, err)
		return
	}

	recordAudit(c, h.audit, "permission.delete", "permission", code, toPermissionResponse(before), nil)
	httpx.OK(c, gin.H{"code": code, "deleted": true})
}
